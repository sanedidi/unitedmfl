package api

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sanedidi/unitedmfl/backend/internal/social"
	"net/http"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
	"github.com/sanedidi/unitedmfl/backend/internal/standings"
)

// dashboard feeds «Boshqaruv markazi»: the whole league on one page — the match
// day, all teams (table, players, media plan, cabinet), matches, media plans,
// tickets, bots and integrations. Server resources come separately
// (/admin/dashboard/system, dashboard_system.go).
func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	seasonID, err := s.activeSeasonID(ctx, r)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	today := time.Now().In(tashkent).Format("2006-01-02")
	out := map[string]any{"today": today}

	// the original blocks (KPI, upcoming, results, activity)
	base, err := s.queryJSON(ctx, `SELECT json_build_object(
		'season', (SELECT json_build_object('id', se.id, 'name', se.name,
			'stage', (SELECT st.name FROM stages st WHERE st.season_id = se.id ORDER BY (st.status = 'active') DESC, (st.status = 'finished'), st.ord LIMIT 1))
			FROM seasons se WHERE se.id = $1),
		'kpi', json_build_object(
			'matches_total', (SELECT count(*) FROM matches WHERE season_id=$1),
			'matches_planned', (SELECT matches_planned FROM seasons WHERE id=$1),
			'results_entered', (SELECT count(*) FROM matches WHERE season_id=$1 AND status='finished'),
			'teams', (SELECT count(*) FROM teams WHERE is_active),
			'players', (SELECT count(*) FROM players p JOIN teams t ON t.id = p.team_id WHERE p.is_active AND t.is_active),
			'groups', (SELECT count(DISTINCT coalesce(g.code, t.group_label)) FROM teams t LEFT JOIN team_groups g ON g.id = t.group_id
				WHERE t.is_active AND coalesce(g.code, t.group_label) <> ''),
			'news_published', (SELECT count(*) FROM news WHERE status='published'),
			'news_drafts', (SELECT count(*) FROM news WHERE status='draft'),
			'requests_new', (SELECT count(*) FROM contact_requests WHERE status='new'),
			'protocols_review', (SELECT count(*) FROM protocols WHERE status='review'),
			'applications_new', (SELECT count(*) FROM team_applications WHERE status='submitted')
				+ (SELECT count(*) FROM team_change_requests WHERE status='submitted'),
			'tickets_sold', (SELECT count(*) FROM tickets t JOIN ticket_sales ts ON ts.id = t.sale_id JOIN matches m ON m.id = ts.match_id
				WHERE m.season_id = $1 AND t.status IN ('active','used'))),
		'upcoming', (SELECT coalesce(json_agg(x ORDER BY x.kickoff_at), '[]') FROM (`+matchSelect+`
			WHERE (m.season_id=$1 OR m.season_id IS NULL) AND m.status IN ('scheduled','live','halftime') ORDER BY m.kickoff_at NULLS LAST LIMIT 6) x),
		'recent_results', (SELECT coalesce(json_agg(x ORDER BY x.kickoff_at DESC), '[]') FROM (`+matchSelect+`
			WHERE (m.season_id=$1 OR m.season_id IS NULL) AND m.status='finished' ORDER BY m.kickoff_at DESC LIMIT 6) x),
		'protocols', (SELECT coalesce(json_agg(x ORDER BY x.created_at DESC), '[]') FROM (SELECT p.id, p.file_name, p.status, p.created_at,
			(SELECT row_to_json(mm) FROM (`+matchSelect+` WHERE m.id = p.match_id) mm) AS match
			FROM protocols p WHERE p.status IN ('review','processing','uploaded','failed') ORDER BY p.created_at DESC LIMIT 6) x),
		'activity', (SELECT coalesce(json_agg(a), '[]') FROM (SELECT l.action, l.entity, l.entity_id, l.created_at, u.name AS user_name
			FROM audit_log l LEFT JOIN users u ON u.id=l.user_id ORDER BY l.id DESC LIMIT 8) a))`, seasonID)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var baseMap map[string]json.RawMessage
	if err := json.Unmarshal(base, &baseMap); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	for k, v := range baseMap {
		out[k] = v
	}

	// the match day: today, or the next day with games
	day, err := s.queryJSON(ctx, `WITH d AS (SELECT coalesce(
			(SELECT min((m.kickoff_at AT TIME ZONE 'Asia/Tashkent')::date) FROM matches m
				WHERE (m.season_id=$1 OR m.season_id IS NULL) AND (m.kickoff_at AT TIME ZONE 'Asia/Tashkent')::date = $2::date),
			(SELECT min((m.kickoff_at AT TIME ZONE 'Asia/Tashkent')::date) FROM matches m
				WHERE (m.season_id=$1 OR m.season_id IS NULL) AND (m.kickoff_at AT TIME ZONE 'Asia/Tashkent')::date > $2::date
				AND m.status NOT IN ('cancelled','postponed'))) AS day)
		SELECT json_build_object('date', d.day, 'is_today', coalesce(d.day = $2::date, false),
			'matches', (SELECT coalesce(json_agg(x ORDER BY x.kickoff_at), '[]') FROM (
				SELECT mm.*, (SELECT json_build_object('status', ts.status, 'capacity', coalesce(vl.seats, 0),
						'sold', (SELECT count(*) FROM tickets t WHERE t.sale_id = ts.id AND t.status IN ('active','used')))
					FROM ticket_sales ts LEFT JOIN venue_layouts vl ON vl.id = ts.layout_id WHERE ts.match_id = mm.id) AS tickets
				FROM (`+matchSelect+` WHERE (m.season_id=$1 OR m.season_id IS NULL) AND d.day IS NOT NULL
					AND (m.kickoff_at AT TIME ZONE 'Asia/Tashkent')::date = d.day) mm) x))
		FROM d`, seasonID, today)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	out["matchday"] = json.RawMessage(day)

	teams, err := s.dashboardTeams(ctx, seasonID, today)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	out["teams"] = teams

	media, err := s.queryJSON(ctx, `SELECT json_build_object(
		'total', count(*),
		'due', count(*) FILTER (WHERE due_date <= $1::date),
		'done', count(*) FILTER (WHERE due_date <= $1::date AND status IN ('review','done','story')),
		'review', count(*) FILTER (WHERE status = 'review'),
		'overdue', count(*) FILTER (WHERE due_date < $1::date AND status IN ('todo','returned')),
		'groups', (SELECT coalesce(json_agg(y ORDER BY y.ord, y.code), '[]') FROM (
			SELECT g.id, g.code, g.name, g.ord, tp.cycle_days, mp.final_date,
				count(mt.id) FILTER (WHERE mt.due_date <= $1::date) AS due,
				count(mt.id) FILTER (WHERE mt.due_date <= $1::date AND mt.status IN ('review','done','story')) AS done,
				count(mt.id) FILTER (WHERE mt.due_date < $1::date AND mt.status IN ('todo','returned')) AS overdue
			FROM media_plans mp JOIN team_groups g ON g.id = mp.group_id JOIN media_templates tp ON tp.id = mp.template_id
			LEFT JOIN media_tasks mt ON mt.plan_id = mp.id
			GROUP BY g.id, tp.cycle_days, mp.final_date) y),
		'late', (SELECT coalesce(json_agg(z), '[]') FROM (
			SELECT mt.id, mt.title, mt.short, mt.story, mt.due_date, ($1::date - mt.due_date) AS days,
				json_build_object('id', t.id, 'name', t.name, 'short_name', t.short_name, 'crest_url', t.crest_url, 'colors', t.colors) AS team
			FROM media_tasks mt JOIN teams t ON t.id = mt.team_id
			WHERE mt.due_date < $1::date AND mt.status IN ('todo','returned')
			ORDER BY mt.due_date, t.name LIMIT 5) z),
		'report_on', (SELECT report_on FROM media_settings WHERE id = 1),
		'report_time', (SELECT to_char(report_time, 'HH24:MI') FROM media_settings WHERE id = 1))
		FROM media_tasks`, today)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	out["media"] = json.RawMessage(media)

	out["integrations"] = s.dashboardIntegrations(ctx)
	httpx.JSON(w, http.StatusOK, out)
}

type dashTeam struct {
	ID           int64           `json:"id"`
	Name         string          `json:"name"`
	ShortName    string          `json:"short_name"`
	Slug         string          `json:"slug"`
	CrestURL     string          `json:"crest_url"`
	Colors       json.RawMessage `json:"colors"`
	Group        string          `json:"group"`
	Players      int             `json:"players"`
	MediaDue     int             `json:"media_due"`
	MediaDone    int             `json:"media_done"`
	MediaOverdue int             `json:"media_overdue"`
	Cabinet      string          `json:"cabinet"` // none, open, closed, review (a change request waits)
	Row          *standings.Row  `json:"standing"`
}

func (s *Server) dashboardTeams(ctx context.Context, seasonID int64, today string) ([]dashTeam, error) {
	raw, err := s.queryJSON(ctx, `SELECT coalesce(json_agg(x), '[]') FROM (
		SELECT t.id, t.name, t.short_name, t.slug, t.crest_url, t.colors, coalesce(g.code, t.group_label) AS "group",
			(SELECT count(*) FROM players p WHERE p.team_id = t.id AND p.is_active) AS players,
			(SELECT count(*) FROM media_tasks mt WHERE mt.team_id = t.id AND mt.due_date <= $1::date) AS media_due,
			(SELECT count(*) FROM media_tasks mt WHERE mt.team_id = t.id AND mt.due_date <= $1::date AND mt.status IN ('review','done','story')) AS media_done,
			(SELECT count(*) FROM media_tasks mt WHERE mt.team_id = t.id AND mt.due_date < $1::date AND mt.status IN ('todo','returned')) AS media_overdue,
			CASE WHEN EXISTS (SELECT 1 FROM team_change_requests c WHERE c.team_id = t.id AND c.status = 'submitted') THEN 'review'
				WHEN a.team_id IS NULL THEN 'none' WHEN a.enabled THEN 'open' ELSE 'closed' END AS cabinet
		FROM teams t LEFT JOIN team_groups g ON g.id = t.group_id LEFT JOIN team_accounts a ON a.team_id = t.id
		WHERE t.is_active) x`, today)
	if err != nil {
		return nil, err
	}
	var list []dashTeam
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	tables, err := s.computeStandings(ctx, seasonID)
	if err != nil {
		return nil, err
	}
	byID := map[int64]*standings.Row{}
	for _, rows := range tables {
		for i := range rows {
			byID[rows[i].TeamID] = &rows[i]
		}
	}
	for i := range list {
		list[i].Row = byID[list[i].ID]
	}
	return list, nil
}

type integration struct {
	Key    string     `json:"key"`
	Name   string     `json:"name"`
	State  string     `json:"state"` // ok, warn, error, off
	Detail string     `json:"detail"`
	At     *time.Time `json:"at,omitempty"`
}

func (s *Server) dashboardIntegrations(ctx context.Context) []integration {
	var out []integration
	s.sys.mu.Lock()
	bots := map[string]BotHealth{}
	for k, b := range s.sys.bots {
		bots[k] = b
	}
	s.sys.mu.Unlock()
	for _, b := range []struct{ key, name, token string }{
		{"live", "United MFL Live", s.Cfg.TelegramToken},
		{"media", "United MFL Media Control", s.Cfg.MediaBotToken},
	} {
		it := integration{Key: b.key, Name: b.name, State: "off", Detail: "Token kiritilmagan"}
		if h := bots[b.key]; h != nil {
			user, lastOK, lastErr := h.Health()
			it.Detail = "Telegram"
			if user != "" {
				it.Detail = "@" + user
			}
			switch {
			case !lastOK.IsZero() && time.Since(lastOK) < 2*time.Minute:
				it.State = "ok"
			case lastErr != "":
				it.State, it.Detail = "error", lastErr
			default:
				it.State = "warn"
			}
			if !lastOK.IsZero() {
				it.At = &lastOK
			}
		} else if b.token != "" {
			it.State, it.Detail = "error", "Bot ishga tushmagan"
		}
		out = append(out, it)
	}

	// Wildberries
	{
		it := integration{Key: "wb", Name: "Wildberries", State: "off", Detail: "Ulanmagan"}
		var hasToken bool
		var problem, lastErr string
		var pull, sync, exp *time.Time
		err := s.DB.QueryRowContext(ctx, `SELECT token_enc IS NOT NULL, problem, last_error, last_pull_at, last_sync_at, token_expires_at FROM wb_settings WHERE id = 1`).
			Scan(&hasToken, &problem, &lastErr, &pull, &sync, &exp)
		if err == nil && hasToken {
			it.State, it.Detail = "ok", "Ulangan"
			if pull != nil {
				it.At = pull
			} else if sync != nil {
				it.At = sync
			}
			switch {
			case problem == "token_invalid":
				it.State, it.Detail = "error", "Token yaroqsiz"
			case problem == "wb_down":
				it.State, it.Detail = "warn", "WB javob bermayapti"
			case exp != nil && time.Until(*exp) < 14*24*time.Hour:
				it.State, it.Detail = "warn", "Token muddati tugayapti"
				it.At = exp
			}
		}
		out = append(out, it)
	}

	// Instagram
	{
		it := integration{Key: "instagram", Name: "Instagram", State: "off", Detail: "Ulanmagan"}
		var token, user, lastErr string
		var exp, sync *time.Time
		err := s.DB.QueryRowContext(ctx, `SELECT access_token, username, last_error, token_expires_at, last_sync_at FROM instagram_account WHERE id = 1`).
			Scan(&token, &user, &lastErr, &exp, &sync)
		if err == nil && token != "" {
			it.State, it.Detail, it.At = "ok", "@"+user, sync
			switch {
			case exp != nil && time.Until(*exp) < 0:
				it.State, it.Detail, it.At = "error", "Token muddati tugagan", exp
			case exp != nil && time.Until(*exp) < 14*24*time.Hour:
				it.State, it.Detail, it.At = "warn", "Token muddati tugayapti", exp
			case lastErr != "":
				it.State, it.Detail = "warn", lastErr
			}
		}
		out = append(out, it)
	}

	// Ijtimoiy tarmoqlar: connected accounts and posts that did not come out
	for _, p := range social.Platforms {
		a, err := s.socialAccount(ctx, p)
		if err != nil || !a.Connected {
			continue
		}
		it := integration{Key: "social_" + p, Name: platformName[p] + " (postlar)", State: "ok", Detail: a.Username}
		if a.Username != "" && p != social.YouTube {
			it.Detail = "@" + a.Username
		} else if a.DisplayName != "" {
			it.Detail = a.DisplayName
		}
		var failed int
		_ = s.DB.QueryRowContext(ctx, `SELECT count(*) FROM social_targets WHERE platform = $1 AND state = 'failed'
			AND updated_at > now() - interval '7 days'`, p).Scan(&failed)
		switch {
		case a.Problem == "token_invalid":
			it.State, it.Detail = "error", "Qayta ulash kerak"
		case failed > 0:
			it.State, it.Detail = "warn", fmt.Sprintf("%d ta post chiqmadi", failed)
		case a.RefreshExpires != nil && time.Until(*a.RefreshExpires) < 14*24*time.Hour:
			it.State, it.Detail, it.At = "warn", "Token muddati tugayapti", a.RefreshExpires
		case a.ExpiresAt != nil && p == social.Instagram && time.Until(*a.ExpiresAt) < 7*24*time.Hour:
			it.State, it.Detail, it.At = "warn", "Token muddati tugayapti", a.ExpiresAt
		case a.private():
			it.State, it.Detail = "warn", "Audit kutilmoqda — postlar shaxsiy"
		}
		out = append(out, it)
	}

	// the site
	{
		it := integration{Key: "site", Name: "Sayt", State: "ok"}
		if o, err := s.onlineCount(ctx); err == nil {
			it.Detail = itoa(o.Total)
		}
		out = append(out, it)
	}
	return out
}
