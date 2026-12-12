package api

import (
	"net/http"
	"strings"

	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
)

// startGoals sets the goals each team gets before kick-off — a fine for the
// other team makes the match start e.g. 1:0, or a fine for the team itself
// makes it start -1:0 (-9…9). They count in the score like the
// Bullitality point; a live match is recounted at once.
func (s *Server) startGoals(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var in struct {
		Home int     `json:"home"`
		Away int     `json:"away"`
		Note *string `json:"note"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	errs := map[string]any{}
	if in.Home < -9 || in.Home > 9 {
		errs["home"] = "-9…9"
	}
	if in.Away < -9 || in.Away > 9 {
		errs["away"] = "-9…9"
	}
	if in.Note != nil && len([]rune(*in.Note)) > 200 {
		errs["note"] = "200 belgigacha"
	}
	if len(errs) > 0 {
		httpx.Fail(w, r, httpx.Validation(errs))
		return
	}
	var note any
	if in.Note != nil {
		note = strings.TrimSpace(*in.Note)
	}
	res, err := s.DB.ExecContext(r.Context(), `UPDATE matches SET home_start_goals=$2::smallint, away_start_goals=$3::smallint,
		start_goals_note = CASE WHEN $2::smallint = 0 AND $3::smallint = 0 THEN '' ELSE coalesce($4::text, start_goals_note) END, updated_at=now()
		WHERE id=$1 AND status IN ('scheduled', 'live', 'halftime')`, id, in.Home, in.Away, note)
	if err != nil {
		httpx.Fail(w, r, dbError(err))
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "start_goals", "Boshlang‘ich golni faqat tugamagan match uchun berish mumkin"))
		return
	}
	if err := s.syncLiveScore(r.Context(), id); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.audit(r, "start_goals", "match", id, map[string]any{"home": in.Home, "away": in.Away, "note": note})
	s.broadcastMatch(r.Context(), id)
	s.adminMatch(w, r)
}
