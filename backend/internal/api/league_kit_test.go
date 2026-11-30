package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/config"
	"github.com/sanedidi/unitedmfl/backend/internal/db"
)

func solidPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestLeagueKitCompose(t *testing.T) {
	grey := color.RGBA{200, 200, 200, 255}
	tmpl := solidPNG(t, 120, 160, grey)
	// an emblem: red disc on a white square (the white goes with mode cut)
	logo := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			c := color.RGBA{255, 255, 255, 255}
			if (x-32)*(x-32)+(y-32)*(y-32) < 20*20 {
				c = color.RGBA{220, 20, 30, 255}
			}
			logo.SetRGBA(x, y, c)
		}
	}
	out, err := leagueCompose(tmpl, logo, leagueCrest{X: 30, Y: 40, Size: 40, Mode: "cut"})
	if err != nil {
		t.Fatal(err)
	}
	img, _ := png.Decode(bytes.NewReader(out))
	at := func(x, y int) color.RGBA {
		r, g, b, a := img.At(x, y).RGBA()
		return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
	}
	if c := at(50, 60); c.R < 200 || c.G > 60 { // the centre of the box: the emblem
		t.Fatalf("centre %v", c)
	}
	if c := at(31, 41); c != grey { // the white corner of the emblem was removed
		t.Fatalf("corner %v", c)
	}
	if c := at(5, 5); c != grey { // outside the box: the template
		t.Fatalf("outside %v", c)
	}
	if _, err := leagueCompose(tmpl, logo, leagueCrest{X: 100, Y: 40, Size: 40}); err == nil {
		t.Fatal("a box outside the template must be refused")
	}
}

// The whole league flow on the database: sample → approve → teams get masters;
// own kit wins; no emblem → no master; switching off takes the masters away.
func TestLeagueKitFlow(t *testing.T) {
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
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "images"), 0o755)
	write := func(name string, b []byte) string {
		os.WriteFile(filepath.Join(dir, "images", name), b, 0o644)
		return "/uploads/images/" + name
	}
	plate := write("plate.png", solidPNG(t, 300, 400, color.RGBA{180, 180, 185, 255}))
	alpha := write("alpha.png", solidPNG(t, 300, 400, color.RGBA{0, 0, 0, 255}))
	draft := write("draft.png", solidPNG(t, 300, 400, color.RGBA{181, 181, 186, 255}))
	crest := write("crest.png", solidPNG(t, 50, 50, color.RGBA{10, 200, 40, 255}))

	sfx := strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
	var uid, source, plain, nocrest int64
	conn.QueryRow(`INSERT INTO users (name, email, password_hash, role) VALUES ('Admin', 'lk-'||$1||'@x.uz', 'x', 'admin') RETURNING id`, sfx).Scan(&uid)
	defer conn.Exec(`DELETE FROM users WHERE id=$1`, uid)
	passport := `{"base":"oq-kulrang","elements":[{"id":1,"kind":"crest","text":"XORAZMIY","place":"chest_left","readable":"yes","logo_url":"/x.png"},{"id":2,"kind":"sponsor","text":"wildberries","place":"chest_middle","readable":"yes"}]}`
	conn.QueryRow(`INSERT INTO teams (slug, name, kit_url, kit_etalon_url, kit_etalon_alpha_url, kit_etalon_zone, kit_etalon_status, kit_passport, kit_has_number)
		VALUES ($1, $2, '/uploads/images/kit.jpg', $3, $4, '{"x":100,"y":20,"w":100,"h":100}', 'approved', $5, true) RETURNING id`,
		"lk-src-"+sfx, "LK Source "+sfx, plate, alpha, passport).Scan(&source)
	conn.QueryRow(`INSERT INTO teams (slug, name, crest_url) VALUES ($1, $2, $3) RETURNING id`, "lk-a-"+sfx, "LK A "+sfx, crest).Scan(&plain)
	conn.QueryRow(`INSERT INTO teams (slug, name) VALUES ($1, $2) RETURNING id`, "lk-b-"+sfx, "LK B "+sfx).Scan(&nocrest)
	defer conn.Exec(`DELETE FROM teams WHERE id = ANY($1)`, fmt.Sprintf("{%d,%d,%d}", source, plain, nocrest))
	defer conn.Exec(`UPDATE league_kit SET enabled=false, source_team_id=NULL, source_url='', draft_url='', draft_status='', active_url='', active_passport=NULL WHERE id=1`)

	s := New(conn, &config.Config{UploadDir: dir, JWTSecret: []byte("test-secret-test-secret-test-secret!!"), AccessTTL: time.Hour})
	h := s.Routes()
	tok, _, _ := s.Tokens.Sign(uid, "admin", "Admin")
	call := func(method, path string, body any, out any) int {
		t.Helper()
		var rd *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		} else {
			rd = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rd)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if out != nil {
			json.Unmarshal(rec.Body.Bytes(), out)
		}
		if rec.Code >= 300 {
			t.Logf("%s %s → %d %s", method, path, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
		return rec.Code
	}
	type view struct {
		Kit     leagueKitRow       `json:"kit"`
		Teams   []leagueTeam       `json:"teams"`
		Sources []leagueSourceTeam `json:"sources"`
	}
	var v view
	if c := call("GET", "/api/v1/admin/league-kit", nil, &v); c != 200 {
		t.Fatalf("view %d", c)
	}
	found := false
	for _, x := range v.Sources {
		found = found || x.ID == source
	}
	if !found {
		t.Fatalf("source team not offered: %+v", v.Sources)
	}
	// switching on without a template is refused
	if c := call("PUT", "/api/v1/admin/league-kit", map[string]any{"enabled": true, "crest": map[string]any{"x": 100, "y": 150, "size": 40}}, nil); c != 422 {
		t.Fatalf("enable without template: %d", c)
	}
	if c := call("POST", "/api/v1/admin/league-kit/source", map[string]any{"team_id": plain}, nil); c != 409 {
		t.Fatalf("a team without its own master as the sample: %d", c)
	}
	if c := call("POST", "/api/v1/admin/league-kit/source", map[string]any{"team_id": source}, &v); c != 200 || v.Kit.SourceURL != plate || v.Kit.Width != 300 {
		t.Fatalf("source: %d %+v", c, v.Kit)
	}
	if c := call("PUT", "/api/v1/admin/league-kit", map[string]any{"enabled": false, "crest": map[string]any{"x": 280, "y": 150, "size": 40}}, nil); c != 422 {
		t.Fatalf("box outside the sample: %d", c)
	}
	// the AI step is the AI service's (tested there): the draft is put in place directly
	conn.Exec(`UPDATE league_kit SET draft_url=$1, draft_status='draft' WHERE id=1`, draft)
	if c := call("POST", "/api/v1/admin/league-kit/approve", nil, &v); c != 200 || v.Kit.ActiveURL != draft || v.Kit.DraftURL != "" {
		t.Fatalf("approve: %d %+v", c, v.Kit)
	}
	if c := call("PUT", "/api/v1/admin/league-kit", map[string]any{"enabled": true, "crest": map[string]any{"x": 100, "y": 150, "size": 40, "mode": "asis"}}, nil); c != 200 {
		t.Fatalf("enable: %d", c)
	}
	s.leagueApplyAll() // the handler started it in the background; this pass waits on the same lock

	var url, alphaURL, st, pass string
	var league, num bool
	conn.QueryRow(`SELECT kit_etalon_url, kit_etalon_alpha_url, kit_etalon_status, kit_league, kit_has_number, kit_passport::text FROM teams WHERE id=$1`, plain).
		Scan(&url, &alphaURL, &st, &league, &num, &pass)
	if !league || st != "approved" || alphaURL != alpha || !num || !strings.HasPrefix(url, "/uploads/images/etalon-l-") {
		t.Fatalf("league team: %v %s %s %s %v", league, st, url, alphaURL, num)
	}
	if strings.Contains(pass, "XORAZMIY") || strings.Contains(pass, "/x.png") || !strings.Contains(pass, "wildberries") {
		t.Fatalf("passport of a league team: %s", pass)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "images", filepath.Base(url)))
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, _, _ := img.At(120, 170).RGBA(); r>>8 > 30 || g>>8 < 180 { // the emblem in the box
		t.Fatalf("emblem not on the master: %d %d", r>>8, g>>8)
	}
	if r, _, _, _ := img.At(10, 10).RGBA(); r>>8 != 181 { // the template elsewhere
		t.Fatalf("template pixel: %d", r>>8)
	}
	// unchanged inputs: the same master stays (no new pictures for the players)
	s.leagueApplyAll()
	var again string
	conn.QueryRow(`SELECT kit_etalon_url FROM teams WHERE id=$1`, plain).Scan(&again)
	if again != url {
		t.Fatalf("rebuilt without a change: %s → %s", url, again)
	}
	conn.QueryRow(`SELECT kit_league, kit_etalon_status FROM teams WHERE id=$1`, nocrest).Scan(&league, &st)
	if !league || st != "" {
		t.Fatalf("team without an emblem: %v %q", league, st)
	}
	conn.QueryRow(`SELECT kit_league, kit_etalon_url FROM teams WHERE id=$1`, source).Scan(&league, &url)
	if league || url != plate {
		t.Fatalf("own kit touched: %v %s", league, url)
	}
	call("GET", "/api/v1/admin/league-kit", nil, &v)
	states := map[int64]string{}
	for _, x := range v.Teams {
		states[x.ID] = x.State
	}
	if states[plain] != "league" || states[source] != "own" || states[nocrest] != "nocrest" {
		t.Fatalf("states: %v", states)
	}
	// the strict-mode buttons are closed for a league team
	if c := call("POST", fmt.Sprintf("/api/v1/admin/teams/%d/kit/etalon", plain), nil, nil); c != 409 {
		t.Fatalf("etalon on a league team: %d", c)
	}
	// its own kit wins; taking it away brings the league kit back
	if c := call("PATCH", fmt.Sprintf("/api/v1/admin/teams/%d", plain), map[string]any{"kit_url": "/uploads/images/own.jpg"}, nil); c != 200 {
		t.Fatalf("own kit: %d", c)
	}
	conn.QueryRow(`SELECT kit_league, kit_etalon_url FROM teams WHERE id=$1`, plain).Scan(&league, &url)
	if league || url != "" {
		t.Fatalf("after own kit: %v %s", league, url)
	}
	call("PATCH", fmt.Sprintf("/api/v1/admin/teams/%d", plain), map[string]any{"kit_url": ""}, nil)
	for i := 0; i < 50; i++ {
		conn.QueryRow(`SELECT kit_league, kit_etalon_status FROM teams WHERE id=$1`, plain).Scan(&league, &st)
		if league && st == "approved" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !league || st != "approved" {
		t.Fatalf("back on the league kit: %v %s", league, st)
	}
	// switched off: league masters go
	call("PUT", "/api/v1/admin/league-kit", map[string]any{"enabled": false, "crest": map[string]any{"x": 100, "y": 150, "size": 40}}, nil)
	s.leagueApplyAll()
	conn.QueryRow(`SELECT kit_league, kit_etalon_url FROM teams WHERE id=$1`, plain).Scan(&league, &url)
	if league || url != "" {
		t.Fatalf("after switching off: %v %s", league, url)
	}
}
