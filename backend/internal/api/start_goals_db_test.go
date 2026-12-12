package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/config"
	"github.com/sanedidi/unitedmfl/backend/internal/db"
)

// A team is fined before kick-off: the other team starts 1:0, goals add on top.
func TestStartGoals(t *testing.T) {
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
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	sfx := fmt.Sprint(time.Now().UnixNano())
	var uid, home, away, matchID int64
	must(conn.QueryRow(`INSERT INTO users (name, email, password_hash, role) VALUES ('Op', 'start-'||$1||'@x.uz', 'x', 'admin') RETURNING id`, sfx).Scan(&uid))
	must(conn.QueryRow(`INSERT INTO teams (slug, name, short_name) VALUES ('start-a-'||$1, 'Start A', 'SA') RETURNING id`, sfx).Scan(&home))
	must(conn.QueryRow(`INSERT INTO teams (slug, name, short_name) VALUES ('start-b-'||$1, 'Start B', 'SB') RETURNING id`, sfx).Scan(&away))
	must(conn.QueryRow(`INSERT INTO matches (home_team_id, away_team_id, kickoff_at, venue, status) VALUES ($1, $2, now(), 'Start arena '||$3, 'scheduled') RETURNING id`,
		home, away, sfx).Scan(&matchID))

	s := New(conn, &config.Config{UploadDir: t.TempDir(), JWTSecret: []byte("test-secret-test-secret-test-secret!!"), AccessTTL: time.Hour})
	h := s.Routes()
	tok, _, _ := s.Tokens.Sign(uid, "admin", "Op")
	call := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "/api/v1/admin/matches/"+fmt.Sprint(matchID)+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	score := func() (int, int) {
		t.Helper()
		var a, b int
		must(conn.QueryRow(`SELECT coalesce(home_score,0), coalesce(away_score,0) FROM matches WHERE id=$1`, matchID).Scan(&a, &b))
		return a, b
	}

	if c, _ := call("POST", "/start-goals", map[string]any{"home": 0, "away": 10}); c != 422 && c != 400 {
		t.Fatalf("10 start goals: %d", c)
	}
	if c, _ := call("POST", "/start-goals", map[string]any{"home": -10, "away": 0}); c != 422 && c != 400 {
		t.Fatalf("-10 start goals: %d", c)
	}
	// home is fined: away starts 1:0
	c, out := call("POST", "/start-goals", map[string]any{"home": 0, "away": 1, "note": " Kechikdi "})
	if c != 200 {
		t.Fatalf("start goals: %d %v", c, out)
	}
	if m, _ := out["match"].(map[string]any); m["away_start_goals"] != float64(1) || m["start_goals_note"] != "Kechikdi" {
		t.Fatalf("match detail: %v", out["match"])
	}
	if c, out := call("POST", "/period", map[string]string{"period": "1H"}); c != 200 {
		t.Fatalf("1H: %d %v", c, out)
	}
	if a, b := score(); a != 0 || b != 1 {
		t.Fatalf("kick-off: %d:%d, want 0:1", a, b)
	}
	call("POST", "/events", map[string]any{"side": "home", "type": "goal", "minute": 3})
	if a, b := score(); a != 1 || b != 1 {
		t.Fatalf("after a goal: %d:%d, want 1:1", a, b)
	}
	// a mistake fixed during the match: recounted at once, the note goes with the goals
	// the home team itself is fined: a negative start, 1 goal − 1 = 0:0
	if c, out := call("POST", "/start-goals", map[string]any{"home": -1, "away": 0}); c != 200 {
		t.Fatalf("negative start goals: %d %v", c, out)
	}
	if a, b := score(); a != 0 || b != 0 {
		t.Fatalf("negative start: %d:%d, want 0:0", a, b)
	}
	call("POST", "/start-goals", map[string]any{"home": 0, "away": 0})
	var note string
	must(conn.QueryRow(`SELECT start_goals_note FROM matches WHERE id=$1`, matchID).Scan(&note))
	if a, b := score(); a != 1 || b != 0 || note != "" {
		t.Fatalf("start goals removed: %d:%d note %q", a, b, note)
	}
	call("POST", "/period", map[string]string{"period": "FT"})
	if c, _ := call("POST", "/start-goals", map[string]any{"home": 1, "away": 0}); c != 409 {
		t.Fatalf("after the final whistle: %d", c)
	}
}
