package api

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
)

// cardPenalty records how a Secret card «Penalti» ended. scored true adds a
// penalty_goal event (+1 on the score), false a penalty_missed event, null
// undoes the answer (the event goes away, the card is unused again). Answering
// again replaces the previous answer.
func (s *Server) cardPenalty(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var in struct {
		Half   int    `json:"half"`
		Side   string `json:"side"`
		Scored *bool  `json:"scored"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if in.Side != "home" && in.Side != "away" {
		httpx.Fail(w, r, httpx.Validation(map[string]any{"side": "home yoki away"}))
		return
	}
	var period string
	var minute int
	err = s.DB.QueryRowContext(r.Context(), `SELECT period,
		floor((clock_offset_sec + coalesce(extract(epoch FROM now() - clock_started_at), 0)) / 60)::int + 1
		FROM matches WHERE id=$1`, id).Scan(&period, &minute)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Fail(w, r, httpx.ErrNotFound)
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	half := in.Half
	if half != 1 && half != 2 {
		half = halfOfPeriod(period)
	}
	var card string
	var oldEvent sql.NullInt64
	err = s.DB.QueryRowContext(r.Context(), `SELECT card, penalty_event_id FROM match_cards WHERE match_id=$1 AND half=$2 AND side=$3`,
		id, half, in.Side).Scan(&card, &oldEvent)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && card != "penalty") {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "card_penalty", "Bu jamoada «Penalti» kartasi yo‘q"))
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if in.Scored != nil && (period != "1H" && period != "2H") {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "card_penalty", "Penalti natijasi faqat taym davomida kiritiladi"))
		return
	}

	tx, err := s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	defer tx.Rollback()
	if oldEvent.Valid {
		if _, err := tx.ExecContext(r.Context(), `DELETE FROM match_events WHERE id=$1 AND match_id=$2`, oldEvent.Int64, id); err != nil {
			httpx.Fail(w, r, dbError(err))
			return
		}
	}
	var eventID *int64
	if in.Scored != nil {
		ev := eventInput{Side: in.Side, Type: "penalty_missed", Minute: min(max(minute, 1), 130), Note: "Secret card"}
		if *in.Scored {
			ev.Type = "penalty_goal"
		}
		value, _, err := s.eventValue(r.Context(), id, 0, &ev)
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		var eid int64
		err = tx.QueryRowContext(r.Context(), `INSERT INTO match_events(match_id, team_id, side, type, minute, extra_minute, player_name, related_player_name, note, source, created_by, value, media)
			SELECT m.id, CASE WHEN $2='home' THEN m.home_team_id ELSE m.away_team_id END, $2, $3, $4, 0, '', '', $5, 'live', $6, $7, false
			FROM matches m WHERE m.id=$1 RETURNING id`, id, in.Side, ev.Type, ev.Minute, ev.Note, claimsFrom(r.Context()).UserID, value).Scan(&eid)
		if err != nil {
			httpx.Fail(w, r, dbError(err))
			return
		}
		eventID = &eid
	}
	if _, err := tx.ExecContext(r.Context(), `UPDATE match_cards SET penalty_scored=$4::boolean, penalty_event_id=$5::bigint, used=($4::boolean IS NOT NULL), updated_at=now()
		WHERE match_id=$1 AND half=$2 AND side=$3`, id, half, in.Side, in.Scored, eventID); err != nil {
		httpx.Fail(w, r, dbError(err))
		return
	}
	if err := tx.Commit(); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if err := s.syncLiveScore(r.Context(), id); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.audit(r, "card_penalty", "match", id, map[string]any{"half": half, "side": in.Side, "scored": in.Scored})
	s.broadcastMatch(r.Context(), id)
	s.adminMatch(w, r)
}
