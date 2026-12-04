package api

// The media penalty series (season 2): at half time each team takes 3 kicks;
// the team that scores more gets one goal on the main score, a draw gives
// nobody anything. The series ends by itself once the result is decided
// (3:1 after two kicks of the other team), or when the operator ends it, or
// when the second half starts.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
)

const mpKicks = 3

// mpDecide tells whether the series is over and who won ("home", "away", "draw").
func mpDecide(homeKicks, homeGoals, awayKicks, awayGoals int) (bool, string) {
	switch {
	case homeGoals+(mpKicks-homeKicks) < awayGoals:
		return true, "away"
	case awayGoals+(mpKicks-awayKicks) < homeGoals:
		return true, "home"
	case homeKicks >= mpKicks && awayKicks >= mpKicks:
		if homeGoals == awayGoals {
			return true, "draw"
		}
		if homeGoals > awayGoals {
			return true, "home"
		}
		return true, "away"
	}
	return false, ""
}

// mpWinner is who leads on the kicks taken so far (an early end by the operator).
func mpWinner(homeGoals, awayGoals int) string {
	switch {
	case homeGoals > awayGoals:
		return "home"
	case awayGoals > homeGoals:
		return "away"
	}
	return "draw"
}

type mpTally struct{ homeKicks, homeGoals, awayKicks, awayGoals int }

func mpCount(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, matchID int64) (mpTally, error) {
	var t mpTally
	err := q.QueryRowContext(ctx, `SELECT
		count(*) FILTER (WHERE side='home'), count(*) FILTER (WHERE side='home' AND scored),
		count(*) FILTER (WHERE side='away'), count(*) FILTER (WHERE side='away' AND scored)
		FROM media_penalties WHERE match_id=$1`, matchID).Scan(&t.homeKicks, &t.homeGoals, &t.awayKicks, &t.awayGoals)
	return t, err
}

// mpClose ends a running series with the current tally (the operator's «Yakunlash»,
// or the second half starting).
func (s *Server) mpClose(ctx context.Context, matchID int64) error {
	t, err := mpCount(ctx, s.DB, matchID)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE matches SET mp_stage='done', mp_winner=$2, mp_done_at=now(), updated_at=now()
		WHERE id=$1 AND mp_stage='on'`, matchID, mpWinner(t.homeGoals, t.awayGoals))
	return err
}

func (s *Server) mpDone(w http.ResponseWriter, r *http.Request, id int64, action string, details map[string]any) {
	if err := s.syncLiveScore(r.Context(), id); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.audit(r, action, "match", id, details)
	s.broadcastMatch(r.Context(), id)
	s.adminMatch(w, r)
}

// mpStart opens the series at half time (again: the kicks so far are dropped).
func (s *Server) mpStart(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	tx, err := s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(r.Context(), `UPDATE matches SET mp_stage='on', mp_winner='', mp_done_at=NULL, updated_at=now()
		WHERE id=$1 AND status='halftime'`, id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "media_penalty", "Media penalti faqat tanaffusda boshlanadi"))
		return
	}
	if _, err := tx.ExecContext(r.Context(), `DELETE FROM media_penalties WHERE match_id=$1`, id); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if err := tx.Commit(); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.mpDone(w, r, id, "media_penalty_start", nil)
}

// mpKick records one kick: {"side": "home"|"away", "scored": true|false}.
func (s *Server) mpKick(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var in struct {
		Side   string `json:"side"`
		Scored *bool  `json:"scored"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if (in.Side != "home" && in.Side != "away") || in.Scored == nil {
		httpx.Fail(w, r, httpx.Validation(map[string]any{"side": "home yoki away", "scored": "true yoki false"}))
		return
	}
	tx, err := s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	defer tx.Rollback()
	var stage string
	err = tx.QueryRowContext(r.Context(), `SELECT mp_stage FROM matches WHERE id=$1 FOR UPDATE`, id).Scan(&stage)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Fail(w, r, httpx.ErrNotFound)
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if stage != "on" {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "media_penalty", "Media penalti boshlanmagan yoki tugagan"))
		return
	}
	t, err := mpCount(r.Context(), tx, id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if (in.Side == "home" && t.homeKicks >= mpKicks) || (in.Side == "away" && t.awayKicks >= mpKicks) {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "media_penalty", "Bu jamoa 3 ta zarbani urib bo‘ldi"))
		return
	}
	if _, err := tx.ExecContext(r.Context(), `INSERT INTO media_penalties (match_id, side, scored) VALUES ($1, $2, $3)`, id, in.Side, *in.Scored); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if t, err = mpCount(r.Context(), tx, id); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if done, winner := mpDecide(t.homeKicks, t.homeGoals, t.awayKicks, t.awayGoals); done {
		if _, err := tx.ExecContext(r.Context(), `UPDATE matches SET mp_stage='done', mp_winner=$2, mp_done_at=now(), updated_at=now() WHERE id=$1`, id, winner); err != nil {
			httpx.Fail(w, r, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.mpDone(w, r, id, "media_penalty_kick", map[string]any{"side": in.Side, "scored": *in.Scored})
}

// mpUndo takes the last kick back (an operator's mistake); a finished series opens again.
func (s *Server) mpUndo(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	res, err := s.DB.ExecContext(r.Context(), `DELETE FROM media_penalties WHERE id = (
		SELECT p.id FROM media_penalties p JOIN matches m ON m.id = p.match_id
		WHERE p.match_id=$1 AND m.status='halftime' AND m.mp_stage <> '' ORDER BY p.id DESC LIMIT 1)`, id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "media_penalty", "Bekor qiladigan zarba yo‘q"))
		return
	}
	if _, err := s.DB.ExecContext(r.Context(), `UPDATE matches SET mp_stage='on', mp_winner='', mp_done_at=NULL, updated_at=now() WHERE id=$1`, id); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.mpDone(w, r, id, "media_penalty_undo", nil)
}

// mpFinish ends the series now with the current tally.
func (s *Server) mpFinish(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var stage string
	if err := s.DB.QueryRowContext(r.Context(), `SELECT mp_stage FROM matches WHERE id=$1`, id).Scan(&stage); err != nil {
		httpx.Fail(w, r, httpx.ErrNotFound)
		return
	}
	if stage != "on" {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "media_penalty", "Media penalti boshlanmagan yoki tugagan"))
		return
	}
	if err := s.mpClose(r.Context(), id); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.mpDone(w, r, id, "media_penalty_finish", nil)
}
