package api

// Kick series of season 2, both scored by the operator kick by kick:
//
//   - the media penalty at half time: 3 kicks each, the team that scores more
//     gets one goal on the main score, a draw gives nobody anything;
//   - Bullitality before the 1st half: 1 kick each, the same rule — the match
//     starts 1:0 for the only team that scored, 0:0 otherwise.
//
// A series ends by itself once the result is decided, or when the operator
// ends it, or when the next part of the match starts.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
)

type kickSeries struct {
	name   string // match_penalties.series
	col    string // column prefix on matches: mp_ / bp_
	kicks  int
	status string // the match status the series is played in
	wrong  string // the error when the match is elsewhere
	audit  string
}

var (
	mediaSeries  = kickSeries{"media", "mp", 3, "halftime", "Media penalti faqat tanaffusda boshlanadi", "media_penalty"}
	bulletSeries = kickSeries{"bullet", "bp", 1, "scheduled", "Bullitality faqat o‘yin boshlanishidan oldin o‘tkaziladi", "bullitality"}
)

const mpKicks = 3 // the media penalty

// decide tells whether the series is over and who won ("home", "away", "draw").
func (k kickSeries) decide(homeKicks, homeGoals, awayKicks, awayGoals int) (bool, string) {
	switch {
	case homeGoals+(k.kicks-homeKicks) < awayGoals:
		return true, "away"
	case awayGoals+(k.kicks-awayKicks) < homeGoals:
		return true, "home"
	case homeKicks >= k.kicks && awayKicks >= k.kicks:
		return true, mpWinner(homeGoals, awayGoals)
	}
	return false, ""
}

// mpDecide: the media penalty rule (kept for the tests and the bot texts).
func mpDecide(homeKicks, homeGoals, awayKicks, awayGoals int) (bool, string) {
	return mediaSeries.decide(homeKicks, homeGoals, awayKicks, awayGoals)
}

// mpWinner is who leads on the kicks taken so far.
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

func (k kickSeries) count(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, matchID int64) (mpTally, error) {
	var t mpTally
	err := q.QueryRowContext(ctx, `SELECT
		count(*) FILTER (WHERE side='home'), count(*) FILTER (WHERE side='home' AND scored),
		count(*) FILTER (WHERE side='away'), count(*) FILTER (WHERE side='away' AND scored)
		FROM media_penalties WHERE match_id=$1 AND series=$2`, matchID, k.name).Scan(&t.homeKicks, &t.homeGoals, &t.awayKicks, &t.awayGoals)
	return t, err
}

// close ends a running series with the current tally (the operator's
// «Yakunlash», or the next part of the match starting).
func (k kickSeries) close(ctx context.Context, db *sql.DB, matchID int64) error {
	t, err := k.count(ctx, db, matchID)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, fmt.Sprintf(`UPDATE matches SET %[1]s_stage='done', %[1]s_winner=$2, %[1]s_done_at=now(), updated_at=now()
		WHERE id=$1 AND %[1]s_stage='on'`, k.col), matchID, mpWinner(t.homeGoals, t.awayGoals))
	return err
}

func (s *Server) mpClose(ctx context.Context, matchID int64) error {
	return mediaSeries.close(ctx, s.DB, matchID)
}

func (s *Server) seriesDone(w http.ResponseWriter, r *http.Request, id int64, action string, details map[string]any) {
	if err := s.syncLiveScore(r.Context(), id); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.audit(r, action, "match", id, details)
	s.broadcastMatch(r.Context(), id)
	s.adminMatch(w, r)
}

func (s *Server) mpStart(w http.ResponseWriter, r *http.Request)  { s.seriesStart(w, r, mediaSeries) }
func (s *Server) mpKick(w http.ResponseWriter, r *http.Request)   { s.seriesKick(w, r, mediaSeries) }
func (s *Server) mpUndo(w http.ResponseWriter, r *http.Request)   { s.seriesUndo(w, r, mediaSeries) }
func (s *Server) mpFinish(w http.ResponseWriter, r *http.Request) { s.seriesFinish(w, r, mediaSeries) }
func (s *Server) bpStart(w http.ResponseWriter, r *http.Request)  { s.seriesStart(w, r, bulletSeries) }
func (s *Server) bpKick(w http.ResponseWriter, r *http.Request)   { s.seriesKick(w, r, bulletSeries) }
func (s *Server) bpUndo(w http.ResponseWriter, r *http.Request)   { s.seriesUndo(w, r, bulletSeries) }
func (s *Server) bpFinish(w http.ResponseWriter, r *http.Request) { s.seriesFinish(w, r, bulletSeries) }

// seriesStart opens the series (again: the kicks so far are dropped).
func (s *Server) seriesStart(w http.ResponseWriter, r *http.Request, k kickSeries) {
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
	res, err := tx.ExecContext(r.Context(), fmt.Sprintf(`UPDATE matches SET %[1]s_stage='on', %[1]s_winner='', %[1]s_done_at=NULL, updated_at=now()
		WHERE id=$1 AND status=$2`, k.col), id, k.status)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "kick_series", k.wrong))
		return
	}
	if _, err := tx.ExecContext(r.Context(), `DELETE FROM media_penalties WHERE match_id=$1 AND series=$2`, id, k.name); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if err := tx.Commit(); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.seriesDone(w, r, id, k.audit+"_start", nil)
}

// seriesKick records one kick: {"side": "home"|"away", "scored": true|false}.
func (s *Server) seriesKick(w http.ResponseWriter, r *http.Request, k kickSeries) {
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
	err = tx.QueryRowContext(r.Context(), fmt.Sprintf(`SELECT %s_stage FROM matches WHERE id=$1 FOR UPDATE`, k.col), id).Scan(&stage)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Fail(w, r, httpx.ErrNotFound)
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if stage != "on" {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "kick_series", "Seriya boshlanmagan yoki tugagan"))
		return
	}
	t, err := k.count(r.Context(), tx, id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if (in.Side == "home" && t.homeKicks >= k.kicks) || (in.Side == "away" && t.awayKicks >= k.kicks) {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "kick_series", "Bu jamoa zarbalarini urib bo‘ldi"))
		return
	}
	if _, err := tx.ExecContext(r.Context(), `INSERT INTO media_penalties (match_id, side, scored, series) VALUES ($1, $2, $3, $4)`,
		id, in.Side, *in.Scored, k.name); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if t, err = k.count(r.Context(), tx, id); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if done, winner := k.decide(t.homeKicks, t.homeGoals, t.awayKicks, t.awayGoals); done {
		if _, err := tx.ExecContext(r.Context(), fmt.Sprintf(`UPDATE matches SET %[1]s_stage='done', %[1]s_winner=$2, %[1]s_done_at=now(), updated_at=now() WHERE id=$1`, k.col), id, winner); err != nil {
			httpx.Fail(w, r, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.seriesDone(w, r, id, k.audit+"_kick", map[string]any{"side": in.Side, "scored": *in.Scored})
}

// seriesUndo takes the last kick back (an operator's mistake); a finished series opens again.
func (s *Server) seriesUndo(w http.ResponseWriter, r *http.Request, k kickSeries) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	res, err := s.DB.ExecContext(r.Context(), fmt.Sprintf(`DELETE FROM media_penalties WHERE id = (
		SELECT p.id FROM media_penalties p JOIN matches m ON m.id = p.match_id
		WHERE p.match_id=$1 AND p.series=$2 AND m.status=$3 AND m.%s_stage <> '' ORDER BY p.id DESC LIMIT 1)`, k.col), id, k.name, k.status)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "kick_series", "Bekor qiladigan zarba yo‘q"))
		return
	}
	if _, err := s.DB.ExecContext(r.Context(), fmt.Sprintf(`UPDATE matches SET %[1]s_stage='on', %[1]s_winner='', %[1]s_done_at=NULL, updated_at=now() WHERE id=$1`, k.col), id); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.seriesDone(w, r, id, k.audit+"_undo", nil)
}

// seriesFinish ends the series now with the current tally.
func (s *Server) seriesFinish(w http.ResponseWriter, r *http.Request, k kickSeries) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var stage string
	if err := s.DB.QueryRowContext(r.Context(), fmt.Sprintf(`SELECT %s_stage FROM matches WHERE id=$1`, k.col), id).Scan(&stage); err != nil {
		httpx.Fail(w, r, httpx.ErrNotFound)
		return
	}
	if stage != "on" {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "kick_series", "Seriya boshlanmagan yoki tugagan"))
		return
	}
	if err := k.close(r.Context(), s.DB, id); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.seriesDone(w, r, id, k.audit+"_finish", nil)
}
