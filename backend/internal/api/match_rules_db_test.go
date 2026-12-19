package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/config"
	"github.com/sanedidi/unitedmfl/backend/internal/db"
)

func TestMediaPenaltyDecide(t *testing.T) {
	cases := []struct {
		hk, hg, ak, ag int
		done           bool
		winner         string
	}{
		{1, 1, 1, 0, false, ""},
		{2, 2, 2, 0, true, "home"}, // away can reach 1 at most
		{3, 3, 2, 1, true, "home"},
		{2, 0, 2, 2, true, "away"},
		{3, 2, 3, 2, true, "draw"},
		{3, 1, 3, 2, true, "away"},
		{3, 2, 2, 1, false, ""}, // away can still make it 2:2
	}
	for _, c := range cases {
		done, w := mpDecide(c.hk, c.hg, c.ak, c.ag)
		if done != c.done || w != c.winner {
			t.Errorf("mpDecide(%d/%d, %d/%d) = %v %q, want %v %q", c.hg, c.hk, c.ag, c.ak, done, w, c.done, c.winner)
		}
	}
}

func TestGoalValue(t *testing.T) {
	cases := []struct {
		typ                   string
		minute, extra, h, red int
		want                  int
	}{
		{"goal", 17, 0, 20, 3, 1},         // 16:xx
		{"goal", 18, 0, 20, 3, 2},         // 17:xx — red ball
		{"goal", 20, 0, 20, 3, 2},         // 19:xx
		{"goal", 20, 1, 20, 3, 2},         // added time
		{"own_goal", 19, 0, 20, 3, 2},     // own goals too
		{"penalty_goal", 38, 0, 20, 3, 2}, // second half 37:xx
		{"goal", 37, 0, 20, 3, 1},         // second half 36:xx
		{"goal", 21, 0, 20, 3, 1},         // second half start
		{"goal", 45, 0, 20, 3, 1},         // extra time
		{"yellow", 19, 0, 20, 3, 1},       // not a goal
		{"goal", 19, 0, 20, 0, 1},         // red ball off
		{"goal", 44, 0, 45, 0, 1},         // old matches
	}
	for _, c := range cases {
		if got := goalValue(c.typ, c.minute, c.extra, c.h, c.red, false); got != c.want {
			t.Errorf("goalValue(%s, %d+%d, half %d, red %d) = %d, want %d", c.typ, c.minute, c.extra, c.h, c.red, got, c.want)
		}
	}
	// a media person: a goal ×2, ×3 with the red ball; penalties and own goals as usual
	media := []struct {
		typ          string
		minute, want int
	}{
		{"goal", 5, 2}, {"goal", 18, 3}, {"goal", 39, 3}, {"goal", 45, 2},
		{"penalty_goal", 5, 1}, {"penalty_goal", 18, 2}, {"own_goal", 5, 1}, {"own_goal", 19, 2}, {"yellow", 5, 1},
	}
	for _, c := range media {
		if got := goalValue(c.typ, c.minute, 0, 20, 3, true); got != c.want {
			t.Errorf("media goalValue(%s, %d) = %d, want %d", c.typ, c.minute, got, c.want)
		}
	}
}

// A 20-minute match with Secret cards and the red ball: the clock stops at
// 7:00 of each half, cards are picked and shown, the clock resumes, goals in
// the last 3 minutes count twice, the Live-pult gets its signals.
func TestMatchRules(t *testing.T) {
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
	sfx := fmt.Sprint(time.Now().UnixNano())
	var uid, home, away, matchID int64
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(conn.QueryRow(`INSERT INTO users (name, email, password_hash, role) VALUES ('Op', 'rules-'||$1||'@x.uz', 'x', 'admin') RETURNING id`, sfx).Scan(&uid))
	must(conn.QueryRow(`INSERT INTO teams (slug, name, short_name) VALUES ('rules-a-'||$1, 'Rules A', 'RA') RETURNING id`, sfx).Scan(&home))
	must(conn.QueryRow(`INSERT INTO teams (slug, name, short_name) VALUES ('rules-b-'||$1, 'Rules B', 'RB') RETURNING id`, sfx).Scan(&away))
	must(conn.QueryRow(`INSERT INTO matches (home_team_id, away_team_id, kickoff_at, venue, status) VALUES ($1, $2, now(), 'Rules arena '||$3, 'scheduled') RETURNING id`,
		home, away, sfx).Scan(&matchID))

	s := New(conn, &config.Config{UploadDir: t.TempDir(), JWTSecret: []byte("test-secret-test-secret-test-secret!!"), AccessTTL: time.Hour})
	sigs := make(chan MatchSignal, 20)
	s.OnSignal = func(m MatchSignal) {
		if m.MatchID == matchID {
			sigs <- m
		}
	}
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
	type state struct {
		Status, Period, ScStage string
		Offset, ScHalf          int
		Running, Paused         bool
		Home, Away              int
	}
	get := func() state {
		t.Helper()
		var st state
		must(conn.QueryRow(`SELECT status, period, sc_stage, clock_offset_sec, sc_half, clock_started_at IS NOT NULL, clock_paused,
			coalesce(home_score,0), coalesce(away_score,0) FROM matches WHERE id=$1`, matchID).
			Scan(&st.Status, &st.Period, &st.ScStage, &st.Offset, &st.ScHalf, &st.Running, &st.Paused, &st.Home, &st.Away))
		return st
	}
	// at moves the running clock to sec seconds of match time
	at := func(sec int) {
		t.Helper()
		_, err := conn.Exec(`UPDATE matches SET clock_started_at = now() - make_interval(secs => $2 - clock_offset_sec) WHERE id=$1`, matchID, sec)
		must(err)
	}
	expectSignal := func(kind string) {
		t.Helper()
		select {
		case sg := <-sigs:
			if sg.Kind != kind {
				t.Fatalf("signal %q, want %q", sg.Kind, kind)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no %q signal", kind)
		}
	}
	tick := func() { s.matchRulesTick(ctx, time.Now()) }

	// Bullitality before the 1st half: one kick each
	bp := func() (string, string) {
		var st, w string
		must(conn.QueryRow(`SELECT bp_stage, bp_winner FROM matches WHERE id=$1`, matchID).Scan(&st, &w))
		return st, w
	}
	if c, _ := call("POST", "/bullitality/start", nil); c != 200 {
		t.Fatalf("bullitality start: %d", c)
	}
	call("POST", "/bullitality/kick", map[string]any{"side": "home", "scored": true})
	if st, _ := bp(); st != "on" {
		t.Fatalf("one kick is not a result yet: %s", st)
	}
	call("POST", "/bullitality/kick", map[string]any{"side": "away", "scored": false})
	if st, w := bp(); st != "done" || w != "home" {
		t.Fatalf("home scored, away missed: %s %s", st, w)
	}
	if c, _ := call("POST", "/bullitality/kick", map[string]any{"side": "away", "scored": true}); c != 409 {
		t.Fatalf("a kick after the end: %d", c)
	}
	// the away kick was a goal after all: 1:1 — the match starts 0:0
	call("POST", "/bullitality/undo", nil)
	call("POST", "/bullitality/kick", map[string]any{"side": "away", "scored": true})
	if st, w := bp(); st != "done" || w != "draw" {
		t.Fatalf("both scored: %s %s", st, w)
	}
	if c, out := call("POST", "/period", map[string]string{"period": "1H"}); c != 200 {
		t.Fatalf("1H: %d %v", c, out)
	}
	// 6:45 — «card soon»
	at(405)
	tick()
	expectSignal(SignalCardSoon)
	if st := get(); !st.Running || st.ScStage != "" {
		t.Fatalf("stopped too early: %+v", st)
	}
	// 7:01 — the clock stops at exactly 7:00
	at(421)
	tick()
	expectSignal(SignalCardPick)
	if st := get(); st.Running || !st.Paused || st.Offset != 420 || st.ScStage != "pick" || st.ScHalf != 1 {
		t.Fatalf("card break: %+v", st)
	}
	// a penalty during the break
	if c, out := call("POST", "/events", map[string]any{"side": "away", "type": "penalty_goal", "minute": 8}); c != 201 {
		t.Fatalf("event: %d %v", c, out)
	}
	if st := get(); st.Away != 1 {
		t.Fatalf("score %+v", st)
	}
	// both teams need a card before the videos
	if c, _ := call("PUT", "/cards", map[string]any{"side": "home", "card": "plus"}); c != 200 {
		t.Fatalf("card: %d", c)
	}
	if c, _ := call("POST", "/cards/show", nil); c != 409 {
		t.Fatalf("show with one card: %d", c)
	}
	if c, _ := call("PUT", "/cards", map[string]any{"side": "away", "card": "dragon"}); c != 422 && c != 400 {
		t.Fatalf("bad card accepted: %d", c)
	}
	if c, _ := call("PUT", "/cards", map[string]any{"side": "away", "card": "penalty"}); c != 200 {
		t.Fatalf("card: %d", c)
	}
	c, out := call("POST", "/cards/show", nil)
	if c != 200 {
		t.Fatalf("show: %d %v", c, out)
	}
	if cards, _ := out["cards"].([]any); len(cards) != 2 {
		t.Fatalf("cards in the match detail: %v", out["cards"])
	}
	if st := get(); st.ScStage != "show" || st.Running {
		t.Fatalf("show: %+v", st)
	}
	// the «Penalti» card: the operator answers whether it went in
	sc0 := get()
	pen := func(side string, scored any) int {
		t.Helper()
		c, out := call("POST", "/cards/penalty", map[string]any{"side": side, "scored": scored})
		if c != 200 && c != 409 {
			t.Fatalf("card penalty %s %v: %d %v", side, scored, c, out)
		}
		return c
	}
	penEvents := func() (goals, missed int) {
		t.Helper()
		must(conn.QueryRow(`SELECT count(*) FILTER (WHERE type='penalty_goal'), count(*) FILTER (WHERE type='penalty_missed')
			FROM match_events WHERE match_id=$1 AND side='away' AND note='Secret card'`, matchID).Scan(&goals, &missed))
		return
	}
	if pen("home", true) != 409 {
		t.Fatal("a «+1» card has no penalty to answer")
	}
	pen("away", true) // scored: +1
	if st := get(); st.Away != sc0.Away+1 || st.Home != sc0.Home {
		t.Fatalf("penalty goal: %d:%d, was %d:%d", st.Home, st.Away, sc0.Home, sc0.Away)
	}
	var minute int
	must(conn.QueryRow(`SELECT minute FROM match_events WHERE match_id=$1 AND type='penalty_goal' AND note='Secret card'`, matchID).Scan(&minute))
	if minute != 8 {
		t.Fatalf("penalty at 7:00 is in minute %d", minute)
	}
	pen("away", false) // a mistake: it was missed — the goal goes away
	if g, m := penEvents(); g != 0 || m != 1 || get().Away != sc0.Away {
		t.Fatalf("changed to missed: goals %d missed %d score %+v", g, m, get())
	}
	pen("away", true)
	// the card itself was wrong: changing it takes the goal with it
	call("PUT", "/cards", map[string]any{"side": "away", "card": "blank"})
	if g, m := penEvents(); g+m != 0 || get().Away != sc0.Away {
		t.Fatalf("card changed: goals %d missed %d score %+v", g, m, get())
	}
	call("PUT", "/cards", map[string]any{"side": "away", "card": "penalty"})
	pen("away", true)
	pen("away", nil) // undo
	var scored sql.NullBool
	must(conn.QueryRow(`SELECT penalty_scored, used FROM match_cards WHERE match_id=$1 AND half=1 AND side='away'`, matchID).Scan(&scored, new(bool)))
	if g, m := penEvents(); g+m != 0 || scored.Valid || get().Away != sc0.Away {
		t.Fatalf("undo: goals %d missed %d scored %v", g, m, scored)
	}
	// mark the penalty card used
	if c, _ := call("PUT", "/cards", map[string]any{"side": "away", "used": true}); c != 200 {
		t.Fatalf("used: %d", c)
	}
	var used bool
	must(conn.QueryRow(`SELECT used FROM match_cards WHERE match_id=$1 AND half=1 AND side='away'`, matchID).Scan(&used))
	if !used {
		t.Fatal("card not marked used")
	}
	// resume: the clock runs on from 7:00 and the break is over
	if c, out := call("POST", "/clock", map[string]string{"action": "resume"}); c != 200 {
		t.Fatalf("resume: %d %v", c, out)
	}
	if st := get(); !st.Running || st.Paused || st.ScStage != "" || st.Offset != 420 {
		t.Fatalf("resumed: %+v", st)
	}
	// the break does not come back in the same half
	at(450)
	tick()
	if st := get(); !st.Running {
		t.Fatalf("stopped again: %+v", st)
	}
	// 16:45 — «red ball soon», 17:05 — «throw the red ball»
	at(1005)
	tick()
	expectSignal(SignalRedSoon)
	at(1025)
	tick()
	expectSignal(SignalRedNow)
	// the clock stopped at 17:00 until «the ball is in play»
	if st := get(); st.Running || !st.Paused || st.Offset != 1020 {
		t.Fatalf("click ball pause: %+v", st)
	}
	tick()
	if st := get(); st.Running {
		t.Fatalf("click ball pause ended by itself: %+v", st)
	}
	if c, _ := call("POST", "/red-ball", nil); c != 200 {
		t.Fatalf("red ball ack: %d", c)
	}
	if st := get(); !st.Running || st.Paused || st.Offset != 1020 {
		t.Fatalf("the ball is in play — the clock runs: %+v", st)
	}
	tick()
	if st := get(); !st.Running {
		t.Fatalf("the pause came back: %+v", st)
	}
	// a goal at 18′ counts twice
	c, out = call("POST", "/events", map[string]any{"side": "home", "type": "goal", "minute": 18})
	if c != 201 {
		t.Fatalf("goal: %d %v", c, out)
	}
	if st := get(); st.Home != 2 {
		t.Fatalf("red ball goal: %+v", st)
	}
	// the operator takes the ×2 back
	eid := int64(out["id"].(float64))
	if c, _ := call("PATCH", fmt.Sprintf("/events/%d", eid), map[string]any{"side": "home", "type": "goal", "minute": 18, "value": 1}); c != 204 {
		t.Fatalf("patch: %d", c)
	}
	if st := get(); st.Home != 1 {
		t.Fatalf("×2 taken back: %+v", st)
	}
	// a media person's goal: ×3 in the red ball window, their penalty ×2
	var media int64
	must(conn.QueryRow(`INSERT INTO players (team_id, full_name, number, is_media) VALUES ($1, 'Media Person', 77, true) RETURNING id`, home).Scan(&media))
	if c, out = call("POST", "/events", map[string]any{"side": "home", "type": "goal", "minute": 19, "player_id": media}); c != 201 {
		t.Fatalf("media goal: %d %v", c, out)
	}
	if st := get(); st.Home != 4 {
		t.Fatalf("media goal in the red ball window: %+v", st)
	}
	if c, out = call("POST", "/events", map[string]any{"side": "home", "type": "penalty_goal", "minute": 19, "player_id": media}); c != 201 {
		t.Fatalf("media penalty: %d %v", c, out)
	}
	if st := get(); st.Home != 6 {
		t.Fatalf("media penalty in the red ball window: %+v", st)
	}
	// pause and resume by hand
	if c, _ := call("POST", "/clock", map[string]string{"action": "pause"}); c != 200 {
		t.Fatalf("pause: %d", c)
	}
	if c, _ := call("POST", "/clock", map[string]string{"action": "pause"}); c != 409 {
		t.Fatalf("second pause: %d", c)
	}
	if c, _ := call("POST", "/clock", map[string]string{"action": "resume"}); c != 200 {
		t.Fatalf("resume: %d", c)
	}
	// half time at 20:00, the second half from 20:00
	if c, _ := call("POST", "/period", map[string]string{"period": "HT"}); c != 200 {
		t.Fatal("HT")
	}
	if st := get(); st.Offset != 1200 {
		t.Fatalf("HT offset: %+v", st)
	}
	// the media penalty at half time: 2:0 after two kicks each — decided, home +1
	before := get().Home
	if c, _ := call("POST", "/media-penalty/kick", map[string]any{"side": "home", "scored": true}); c != 409 {
		t.Fatalf("kick before start: %d", c)
	}
	if c, _ := call("POST", "/media-penalty/start", nil); c != 200 {
		t.Fatalf("media penalty start: %d", c)
	}
	for _, k := range []struct {
		side   string
		scored bool
	}{{"home", true}, {"away", false}, {"home", true}, {"away", false}} {
		if c, out := call("POST", "/media-penalty/kick", map[string]any{"side": k.side, "scored": k.scored}); c != 200 {
			t.Fatalf("kick %v: %d %v", k, c, out)
		}
	}
	var mpStage, mpWinner string
	must(conn.QueryRow(`SELECT mp_stage, mp_winner FROM matches WHERE id=$1`, matchID).Scan(&mpStage, &mpWinner))
	if mpStage != "done" || mpWinner != "home" || get().Home != before+1 {
		t.Fatalf("media penalty decided early: %s %s %+v", mpStage, mpWinner, get())
	}
	// a mistake: the last kick back — the series is open again, the point goes
	if c, _ := call("POST", "/media-penalty/undo", nil); c != 200 {
		t.Fatalf("undo: %d", c)
	}
	must(conn.QueryRow(`SELECT mp_stage, mp_winner FROM matches WHERE id=$1`, matchID).Scan(&mpStage, &mpWinner))
	if mpStage != "on" || get().Home != before {
		t.Fatalf("undo: %s %+v", mpStage, get())
	}
	// the away team scores now: 2:1, one kick each left — the 2nd half ends the series: home leads
	if c, _ := call("POST", "/media-penalty/kick", map[string]any{"side": "away", "scored": true}); c != 200 {
		t.Fatal("away kick")
	}
	if c, _ := call("POST", "/period", map[string]string{"period": "2H"}); c != 200 {
		t.Fatal("2H")
	}
	must(conn.QueryRow(`SELECT mp_stage, mp_winner FROM matches WHERE id=$1`, matchID).Scan(&mpStage, &mpWinner))
	if mpStage != "done" || mpWinner != "home" || get().Home != before+1 {
		t.Fatalf("2H closes the media penalty: %s %s %+v", mpStage, mpWinner, get())
	}
	at(1200 + 421)
	tick()
	expectSignal(SignalCardPick)
	if st := get(); st.Running || st.Offset != 1620 || st.ScStage != "pick" || st.ScHalf != 2 {
		t.Fatalf("second half break: %+v", st)
	}
	// one deck per match: the 1st half cards («+1», «Penalti») are gone for both teams
	for _, side := range []string{"home", "away"} {
		for _, k := range []string{"plus", "penalty"} {
			if c, _ := call("PUT", "/cards", map[string]any{"side": side, "card": k}); c != 409 {
				t.Fatalf("a 1st half card came up again: %s %s: %d", side, k, c)
			}
		}
	}
	for side, k := range map[string]string{"home": "freeze", "away": "blank"} {
		if c, out := call("PUT", "/cards", map[string]any{"side": side, "card": k}); c != 200 {
			t.Fatalf("a card that is left: %s %s: %d %v", side, k, c, out)
		}
	}

	// the stadium screen lists the match of the day
	req := httptest.NewRequest("GET", "/api/v1/board?venue=Rules+arena+"+sfx, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var board struct {
		Matches []struct {
			ID          int64  `json:"id"`
			HalfMinutes int    `json:"half_minutes"`
			ScStage     string `json:"sc_stage"`
		} `json:"matches"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &board)
	if rec.Code != 200 || len(board.Matches) != 1 || board.Matches[0].ID != matchID || board.Matches[0].HalfMinutes != 20 || board.Matches[0].ScStage != "pick" {
		t.Fatalf("board: %d %s", rec.Code, rec.Body.String())
	}
}
