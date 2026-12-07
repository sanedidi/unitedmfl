package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/config"
	"github.com/sanedidi/unitedmfl/backend/internal/db"
)

type fakeBot struct{}

func (fakeBot) Health() (string, time.Time, string) { return "united_live_bot", time.Now(), "" }

// Boshqaruv markazi: today's match with tickets, the team list with the table,
// media plan and cabinet, overdue media tasks, bots; the server block is for
// those who manage users.
func TestDashboard(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	sfx := idStr(time.Now().UnixNano() % 1e9)
	var uid, seasonID, stageID, gid, home, away, mid, tplID, planID int64
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(conn.QueryRow(`INSERT INTO users (name, email, password_hash, role) VALUES ('Admin', 'dash-'||$1||'@x.uz', 'x', 'admin') RETURNING id`, sfx).Scan(&uid))
	must(conn.QueryRow(`INSERT INTO seasons (name, slug, is_active) VALUES ('Dash '||$1, 'dash-'||$1, false) RETURNING id`, sfx).Scan(&seasonID))
	must(conn.QueryRow(`INSERT INTO stages (season_id, name, kind, status) VALUES ($1, 'Guruh bosqichi', 'group', 'active') RETURNING id`, seasonID).Scan(&stageID))
	must(conn.QueryRow(`INSERT INTO team_groups (season_id, name, code) VALUES ($1, 'Guruh Z', 'Z') RETURNING id`, seasonID).Scan(&gid))
	must(conn.QueryRow(`INSERT INTO teams (slug, name, group_label, group_id) VALUES ('dh-'||$1, 'Dash Home '||$1, 'Z', $2) RETURNING id`, sfx, gid).Scan(&home))
	must(conn.QueryRow(`INSERT INTO teams (slug, name, group_label, group_id) VALUES ('da-'||$1, 'Dash Away '||$1, 'Z', $2) RETURNING id`, sfx, gid).Scan(&away))
	defer conn.Exec(`DELETE FROM teams WHERE id IN ($1, $2)`, home, away)
	defer conn.Exec(`DELETE FROM seasons WHERE id = $1`, seasonID)
	defer conn.Exec(`DELETE FROM team_groups WHERE id = $1`, gid)
	_, err = conn.Exec(`INSERT INTO players (team_id, full_name) VALUES ($1, 'A'), ($1, 'B'), ($2, 'C')`, home, away)
	must(err)
	// a finished group match and one today
	_, err = conn.Exec(`INSERT INTO matches (season_id, stage_id, home_team_id, away_team_id, kickoff_at, status, home_score, away_score)
		VALUES ($1, $2, $3, $4, now() - interval '7 days', 'finished', 3, 1)`, seasonID, stageID, home, away)
	must(err)
	today := time.Now().In(tashkent)
	kick := time.Date(today.Year(), today.Month(), today.Day(), 23, 30, 0, 0, tashkent)
	must(conn.QueryRow(`INSERT INTO matches (season_id, stage_id, home_team_id, away_team_id, kickoff_at) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		seasonID, stageID, away, home, kick).Scan(&mid))
	// cabinet: open for home, a change request waits for away
	_, err = conn.Exec(`INSERT INTO team_accounts (team_id, login, password_hash) VALUES ($1, 'dash-'||$2, 'x')`, home, sfx)
	must(err)
	_, err = conn.Exec(`INSERT INTO team_change_requests (team_id, status) VALUES ($1, 'submitted')`, away)
	must(err)
	// media plan: home did 2 of 2, away 0 of 2 (both overdue)
	must(conn.QueryRow(`INSERT INTO media_templates (name, cycle_days) VALUES ('Dash '||$1, 7) RETURNING id`, sfx).Scan(&tplID))
	defer conn.Exec(`DELETE FROM media_templates WHERE id = $1`, tplID)
	must(conn.QueryRow(`INSERT INTO media_plans (group_id, final_date, template_id, team_ids) VALUES ($1, current_date + 5, $2, ARRAY[$3, $4]::bigint[]) RETURNING id`, gid, tplID, home, away).Scan(&planID))
	_, err = conn.Exec(`INSERT INTO media_tasks (plan_id, team_id, title, day_offset, due_date, status) VALUES
		($1, $2, 'Post', -3, current_date - 3, 'done'), ($1, $2, 'Stories', -2, current_date - 2, 'review'),
		($1, $3, 'Post', -3, current_date - 3, 'todo'), ($1, $3, 'Stories', -2, current_date - 2, 'returned'),
		($1, $3, 'Kelajak', 3, current_date + 3, 'todo')`, planID, home, away)
	must(err)

	s := New(conn, &config.Config{UploadDir: t.TempDir(), BackupDir: t.TempDir(), JWTSecret: []byte("test-secret-test-secret-test-secret!!"), AccessTTL: time.Hour, TelegramToken: "x", PointsWin: 3, PointsDraw: 1})
	s.SetBot("live", fakeBot{})
	s.sampleCPU()
	s.sampleSlow(ctx)
	h := s.Routes()
	var opID int64
	must(conn.QueryRow(`INSERT INTO users (name, email, password_hash, role) VALUES ('Op', 'dash-op-'||$1||'@x.uz', 'x', 'operator') RETURNING id`, sfx).Scan(&opID))
	defer conn.Exec(`DELETE FROM users WHERE id = $1`, opID)
	get := func(role, path string, out any) int {
		id := uid
		if role == "operator" {
			id = opID
		}
		tok, _, _ := s.Tokens.Sign(id, role, "Admin")
		req := httptest.NewRequest("GET", "/api/v1/admin"+path, bytes.NewReader(nil))
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if out != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
				t.Fatalf("%s: %v %s", path, err, rec.Body.String())
			}
		}
		if rec.Code != 200 {
			t.Logf("%s → %d %s", path, rec.Code, rec.Body.String())
		}
		return rec.Code
	}

	var d struct {
		Season   struct{ Name, Stage string }
		Matchday struct {
			Date    string `json:"date"`
			IsToday bool   `json:"is_today"`
			Matches []struct {
				ID int64 `json:"id"`
			} `json:"matches"`
		} `json:"matchday"`
		Teams []struct {
			ID           int64  `json:"id"`
			Group        string `json:"group"`
			Players      int    `json:"players"`
			MediaDue     int    `json:"media_due"`
			MediaDone    int    `json:"media_done"`
			MediaOverdue int    `json:"media_overdue"`
			Cabinet      string `json:"cabinet"`
			Standing     *struct {
				Played, Points int
			} `json:"standing"`
		} `json:"teams"`
		Media struct {
			Groups []struct {
				Code string `json:"code"`
				Due  int    `json:"due"`
				Done int    `json:"done"`
			} `json:"groups"`
			Late []struct {
				Days int `json:"days"`
				Team struct {
					ID int64 `json:"id"`
				} `json:"team"`
			} `json:"late"`
			ReportTime string `json:"report_time"`
		} `json:"media"`
		Integrations []struct{ Key, State, Detail string } `json:"integrations"`
	}
	if c := get("admin", "/dashboard?season="+idStr(seasonID), &d); c != 200 {
		t.Fatal(c)
	}
	inDay := false // friendlies (no season) of other tests may share the day
	for _, m := range d.Matchday.Matches {
		inDay = inDay || m.ID == mid
	}
	if d.Season.Stage != "Guruh bosqichi" || !d.Matchday.IsToday || !inDay {
		t.Fatalf("season / match day: %+v %+v", d.Season, d.Matchday)
	}
	seen := 0
	for _, tm := range d.Teams {
		switch tm.ID {
		case home:
			seen++
			if tm.Group != "Z" || tm.Players != 2 || tm.MediaDue != 2 || tm.MediaDone != 2 || tm.MediaOverdue != 0 || tm.Cabinet != "open" || tm.Standing == nil || tm.Standing.Points != 3 {
				t.Fatalf("home: %+v %+v", tm, tm.Standing)
			}
		case away:
			seen++
			if tm.MediaDue != 2 || tm.MediaDone != 0 || tm.MediaOverdue != 2 || tm.Cabinet != "review" || tm.Standing == nil || tm.Standing.Played != 1 {
				t.Fatalf("away: %+v", tm)
			}
		}
	}
	if seen != 2 {
		t.Fatalf("teams missing: %d", seen)
	}
	var grp bool
	for _, g := range d.Media.Groups {
		grp = grp || (g.Code == "Z" && g.Due == 4 && g.Done == 2)
	}
	if !grp || len(d.Media.Late) == 0 || d.Media.ReportTime == "" {
		t.Fatalf("media: %+v", d.Media)
	}
	states := map[string]string{}
	for _, it := range d.Integrations {
		states[it.Key] = it.State
	}
	if states["live"] != "ok" || states["media"] != "off" || states["wb"] == "" || states["site"] != "ok" {
		t.Fatalf("integrations: %+v", d.Integrations)
	}

	var sys struct {
		Disk *struct {
			Total int64            `json:"total"`
			Used  int64            `json:"used"`
			Parts map[string]int64 `json:"parts"`
		} `json:"disk"`
		Services []struct {
			Key string `json:"key"`
			OK  bool   `json:"ok"`
		} `json:"services"`
		Backup *struct {
			Files int `json:"files"`
		} `json:"backup"`
	}
	if c := get("admin", "/dashboard/system", &sys); c != 200 {
		t.Fatal(c)
	}
	if sys.Disk == nil || sys.Disk.Total <= 0 || sys.Disk.Parts["db"] <= 0 || sys.Backup == nil {
		t.Fatalf("system: %+v", sys)
	}
	dbOK := false
	for _, sv := range sys.Services {
		dbOK = dbOK || (sv.Key == "db" && sv.OK)
	}
	if !dbOK {
		t.Fatalf("services: %+v", sys.Services)
	}
	// an operator sees the dashboard but not the server
	if c := get("operator", "/dashboard", nil); c != 200 {
		t.Fatalf("operator dashboard: %d", c)
	}
	if c := get("operator", "/dashboard/system", nil); c != 403 {
		t.Fatalf("operator system: %d", c)
	}
}
