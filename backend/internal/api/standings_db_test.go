package api

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/config"
	"github.com/sanedidi/unitedmfl/backend/internal/db"
)

// A finished match left without a stage counts in the table when both teams are
// in one group; a stageless match between groups (a friendly) does not.
func TestStandingsWithoutStage(t *testing.T) {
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
	var season, a1, a2, b1 int64
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(conn.QueryRow(`INSERT INTO seasons (name, slug) VALUES ('St '||$1, 'st-'||$1) RETURNING id`, sfx).Scan(&season))
	defer conn.Exec(`DELETE FROM seasons WHERE id = $1`, season)
	// group_label mirrors the team's group (teams_group_mirror)
	var gA, gB int64
	must(conn.QueryRow(`INSERT INTO team_groups (season_id, name, code) VALUES ($1, 'Guruh Q', 'Q') RETURNING id`, season).Scan(&gA))
	must(conn.QueryRow(`INSERT INTO team_groups (season_id, name, code) VALUES ($1, 'Guruh W', 'W') RETURNING id`, season).Scan(&gB))
	defer conn.Exec(`DELETE FROM team_groups WHERE id IN ($1, $2)`, gA, gB)
	for _, x := range []struct {
		id  *int64
		key string
		g   int64
	}{{&a1, "a1", gA}, {&a2, "a2", gA}, {&b1, "b1", gB}} {
		must(conn.QueryRow(`INSERT INTO teams (slug, name, group_id) VALUES ($1||'-'||$2, $1||' '||$2, $3) RETURNING id`, x.key, sfx, x.g).Scan(x.id))
		defer conn.Exec(`DELETE FROM teams WHERE id = $1`, *x.id)
	}
	_, err = conn.Exec(`INSERT INTO matches (season_id, home_team_id, away_team_id, kickoff_at, status, home_score, away_score) VALUES
		($1, $2, $3, now(), 'finished', 5, 5), ($1, $3, $2, now(), 'finished', 2, 1), ($1, $2, $4, now(), 'finished', 9, 0)`, season, a1, a2, b1)
	must(err)
	s := New(conn, &config.Config{UploadDir: t.TempDir(), JWTSecret: []byte("test-secret-test-secret-test-secret!!"), PointsWin: 3, PointsDraw: 1})
	tables, err := s.computeStandings(ctx, season)
	must(err)
	got := map[int64][2]int{}
	for _, rows := range tables {
		for _, r := range rows {
			got[r.TeamID] = [2]int{r.Played, r.Points}
		}
	}
	if got[a1] != [2]int{2, 1} || got[a2] != [2]int{2, 4} || got[b1] != [2]int{0, 0} {
		t.Fatalf("table: a1 %v a2 %v b1 %v", got[a1], got[a2], got[b1])
	}
}
