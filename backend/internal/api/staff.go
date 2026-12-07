package api

// Liga jamoasi («Kontent» → «Liga jamoasi»): the league's own people —
// leadership, organisers, media team — grouped by staff_groups and shown on
// the site's /jamoamiz page from GET /staff. Groups and people each have an
// order and a «Saytda ko‘rsatish» switch; roles, bios and group names are
// stored in Uzbek and Russian.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/sanedidi/unitedmfl/backend/internal/auth"
	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
)

const staffBioMax = 400

var leagueStaffGroupsRes = &resource{table: "staff_groups", entity: "staff_group", touch: true, order: "ord, id",
	search: []string{"name"}, filters: map[string]string{"active": "is_active"},
	fields: map[string]field{
		"name": reqTxt(60), "name_ru": txt(60), "card_size": enum("large", "normal"),
		"is_active": boolean, "ord": {kind: kInt},
	},
	prepare: func(ctx context.Context, s *Server, body map[string]any, creating bool) error {
		return s.nextOrd(ctx, body, creating, `SELECT coalesce(max(ord), 0) + 1 FROM staff_groups`)
	}}

var leagueStaffRes = &resource{table: "league_staff", entity: "league_staff", touch: true, order: "ord, id",
	search: []string{"full_name", "role", "role_ru"}, filters: map[string]string{"group_id": "group_id", "active": "is_active"},
	fields: map[string]field{
		"group_id": reqInt, "full_name": reqTxt(80), "role": txt(80), "role_ru": txt(80),
		"bio": txt(staffBioMax), "bio_ru": txt(staffBioMax), "photo_url": txt(500),
		"instagram": txt(200), "telegram": txt(200), "is_active": boolean, "ord": {kind: kInt},
	},
	prepare: prepareStaff}

func (s *Server) mountStaff(r chi.Router) {
	s.mountCRUD(r, auth.PermStaff, "/staff-groups", leagueStaffGroupsRes)
	s.mountCRUD(r, auth.PermStaff, "/staff", leagueStaffRes)
	r.Group(func(r chi.Router) {
		r.Use(s.canEdit(auth.PermStaff))
		r.Put("/staff-order", s.reorder("league_staff", "league_staff"))
		r.Put("/staff-groups-order", s.reorder("staff_groups", "staff_group"))
	})
}

// nextOrd puts a new row at the end of its list unless an order was given.
func (s *Server) nextOrd(ctx context.Context, body map[string]any, creating bool, q string, args ...any) error {
	if v, ok := body["ord"]; !creating || (ok && v != nil && v != "") {
		return nil
	}
	var next int64
	if err := s.DB.QueryRowContext(ctx, q, args...).Scan(&next); err != nil {
		return err
	}
	body["ord"] = json.Number(strconv.FormatInt(next, 10))
	return nil
}

var (
	reInstagramUser = regexp.MustCompile(`^[A-Za-z0-9._]{1,30}$`)
	reTelegramUser  = regexp.MustCompile(`^[A-Za-z0-9_]{4,32}$`)
	reInstagramURL  = regexp.MustCompile(`(?i)^(?:https?://)?(?:www\.|m\.)?instagram\.com/`)
	reTelegramURL   = regexp.MustCompile(`(?i)^(?:https?://)?(?:www\.)?(?:t\.me|telegram\.me)/`)
)

// socialHandle turns «@name», «name» or a profile link into «name»;
// ok is false when what is left is not a valid username.
func socialHandle(v string, link *regexp.Regexp, user *regexp.Regexp) (string, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", true
	}
	v = link.ReplaceAllString(v, "")
	if i := strings.IndexAny(v, "/?#"); i >= 0 {
		v = v[:i]
	}
	v = strings.TrimPrefix(v, "@")
	return v, user.MatchString(v)
}

func prepareStaff(ctx context.Context, s *Server, body map[string]any, creating bool) error {
	errs := map[string]any{}
	if v, ok := body["instagram"].(string); ok {
		if h, ok := socialHandle(v, reInstagramURL, reInstagramUser); ok {
			body["instagram"] = h
		} else {
			errs["instagram"] = "Instagram username yoki havolasini kiriting"
		}
	}
	if v, ok := body["telegram"].(string); ok {
		if h, ok := socialHandle(v, reTelegramURL, reTelegramUser); ok {
			body["telegram"] = h
		} else {
			errs["telegram"] = "Telegram username (@ bilan) yoki t.me havolasini kiriting"
		}
	}
	if u, ok := body["photo_url"].(string); ok {
		if u = strings.TrimSpace(u); u != "" && !isWebURL(u) && !strings.HasPrefix(u, "/uploads/images/") {
			errs["photo_url"] = "Fotoni yuklang"
		}
	}
	for _, k := range []string{"bio", "bio_ru"} {
		if v, ok := body[k].(string); ok {
			body[k] = strings.TrimSpace(v)
		}
	}
	if len(errs) > 0 {
		return httpx.Validation(errs)
	}
	gid, err := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(body["group_id"])), 10, 64)
	if err != nil || gid <= 0 {
		return nil // required-field validation reports it
	}
	return s.nextOrd(ctx, body, creating, `SELECT coalesce(max(ord), 0) + 1 FROM league_staff WHERE group_id = $1`, gid)
}

// reorder saves the order of a list: the body is the ids in their new order.
func (s *Server) reorder(table, entity string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var ids []int64
		if err := httpx.Decode(r, &ids); err != nil {
			httpx.Fail(w, r, err)
			return
		}
		tx, err := s.DB.BeginTx(r.Context(), nil)
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		defer tx.Rollback()
		for i, id := range ids {
			if _, err := tx.ExecContext(r.Context(), fmt.Sprintf(`UPDATE %s SET ord=$1, updated_at=now() WHERE id=$2`, table), i+1, id); err != nil {
				httpx.Fail(w, r, err)
				return
			}
		}
		if err := tx.Commit(); err != nil {
			httpx.Fail(w, r, err)
			return
		}
		s.audit(r, "reorder", entity, 0, map[string]any{"ids": ids})
		w.WriteHeader(http.StatusNoContent)
	}
}

// publicStaff: switched-on groups that have switched-on people, in order.
func (s *Server) publicStaff(w http.ResponseWriter, r *http.Request) {
	s.respondQuery(w, r, `SELECT coalesce(json_agg(g ORDER BY g.ord, g.id), '[]') FROM (
		SELECT sg.id, sg.name, sg.name_ru, sg.card_size, sg.ord,
		       (SELECT json_agg(p ORDER BY p.ord, p.id) FROM (
		           SELECT id, full_name, role, role_ru, bio, bio_ru, photo_url, instagram, telegram, ord
		           FROM league_staff WHERE group_id = sg.id AND is_active) p) AS members
		FROM staff_groups sg
		WHERE sg.is_active AND EXISTS (SELECT 1 FROM league_staff WHERE group_id = sg.id AND is_active)) g`)
}
