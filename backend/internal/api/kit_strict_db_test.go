package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/aisvc"
	"github.com/sanedidi/unitedmfl/backend/internal/config"
	"github.com/sanedidi/unitedmfl/backend/internal/db"
)

func testPNG(w, h int, fill func(x, y int) color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, fill(x, y))
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// strictMaster: a transparent 1200×1600 kit master with a green head, as the image model returns it.
func strictMaster() []byte {
	const w, h = 1200, 1600
	return testPNG(w, h, func(x, y int) color.RGBA {
		dx, dy := float64(x-w/2)/float64(w*16/100), float64(y-h*28/100)/float64(h*15/100)
		neck := x > w/2-w*7/100 && x < w/2+w*7/100 && y >= h*28/100 && y < h/2+h*3/100
		switch {
		case dx*dx+dy*dy <= 1 || neck:
			return color.RGBA{0x08, 0xF0, 0x10, 0xFF}
		case y >= h/2 && x >= w/10 && x < w*9/10:
			return color.RGBA{0xF4, 0xF3, 0xF0, 0xFF}
		}
		return color.RGBA{}
	})
}

// TEST_DATABASE_URL=postgres://... go test -mod=vendor -run TestKitStrict ./internal/api/
//
// The strict kit flow end to end: API → AI service → (fake) OpenAI and back.
func TestKitStrict(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	if err := aisvc.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	conn.Exec(`DELETE FROM ai_providers; DELETE FROM ai_settings`)

	var mu sync.Mutex
	var headPrompts []string
	headCalls, masterCalls := 0, 0
	oa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			io.WriteString(w, `{"data":[{"id":"gpt-image-2.6-sunburst"},{"id":"gpt-6-luna"}]}`)
		case "/responses":
			var b struct {
				Text struct {
					Format struct {
						Name string `json:"name"`
					} `json:"format"`
				} `json:"text"`
			}
			json.NewDecoder(r.Body).Decode(&b)
			text := map[string]string{
				"kit_orientation": `{"jersey":true,"collar_side":"left"}`,
				"kit_passport":    `{"base":"Oq-kulrang","elements":[{"kind":"sponsor","text":"wildberries","place":"chest_middle","readable":"yes","cut_off":false,"foreign":false,"note":""},{"kind":"patch","text":"…EKISTAN","place":"sleeve_left","readable":"partial","cut_off":true,"foreign":false,"note":"Yeng bukilgan"},{"kind":"brand","text":"","place":"collar","readable":"yes","cut_off":false,"foreign":true,"note":"Karton yorliq"}],"issues":["Yenglar bukilgan"],"number_visible":false,"number_style":""}`,
				"photo_analysis":  `{"people":1,"face_visible":true,"graphic":false,"wearing_jersey":false,"framing":"half","notes":""}`,
			}[b.Text.Format.Name]
			json.NewEncoder(w).Encode(map[string]any{"output_text": text, "usage": map[string]int{"input_tokens": 400, "output_tokens": 100, "total_tokens": 500}})
		case "/images/edits":
			r.ParseMultipartForm(80 << 20)
			var out []byte
			mu.Lock()
			if r.FormValue("background") == "transparent" {
				masterCalls++
				out = strictMaster()
			} else {
				headCalls++
				headPrompts = append(headPrompts, r.FormValue("prompt"))
				side, _ := strconv.Atoi(strings.Split(r.FormValue("size"), "x")[0])
				img := image.NewRGBA(image.Rect(0, 0, side, side))
				for i := 0; i < len(img.Pix); i += 4 {
					img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 0xE0, 0x90, 0x40, 0xFF
				}
				var b bytes.Buffer
				_ = jpeg.Encode(&b, img, &jpeg.Options{Quality: 95})
				out = b.Bytes()
			}
			mu.Unlock()
			json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]string{"b64_json": base64.StdEncoding.EncodeToString(out)}},
				"usage": map[string]any{"input_tokens": 700, "output_tokens": 1800, "total_tokens": 2500, "input_tokens_details": map[string]int{"text_tokens": 150, "image_tokens": 550}}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer oa.Close()
	ai, err := aisvc.New(aisvc.Options{DB: conn, MasterKey: "test-master-key-1234567890", Token: "internal-token-123456", OpenAIURL: oa.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ai.SaveProvider(ctx, "openai", aisvc.ProviderInput{APIKey: "sk-test-openai-key-123"}); err != nil {
		t.Fatal(err)
	}
	st := aisvc.DefaultSettings()
	st.ImageModel["openai"], st.FileFormat = "gpt-image-2.6-sunburst", "png"
	st.Kit.Retry = 0 // the fake head has no face: one attempt is enough here
	if _, err := ai.SaveSettings(ctx, st); err != nil {
		t.Fatal(err)
	}
	aiSrv := httptest.NewServer(ai.Routes())
	defer aiSrv.Close()

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	put := func(name string, data []byte) string {
		if err := os.WriteFile(filepath.Join(dir, "images", name), data, 0o644); err != nil {
			t.Fatal(err)
		}
		return "/uploads/images/" + name
	}
	grey := func(int, int) color.RGBA { return color.RGBA{0x90, 0x90, 0x90, 0xFF} }
	kitURL := put("kit.png", testPNG(400, 300, func(int, int) color.RGBA { return color.RGBA{0xB4, 0x23, 0x9C, 0xFF} }))
	logoURL := put("logo.png", testPNG(64, 64, grey))

	s := New(conn, &config.Config{UploadDir: dir, JWTSecret: []byte("test-secret-test-secret-test-secret!!"), AccessTTL: time.Hour,
		AIServiceURL: aiSrv.URL, AIInternalToken: "internal-token-123456"})
	h := s.Routes()
	s.StartKitWorker(ctx)
	sfx := strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
	var adminID, teamID int64
	if err := conn.QueryRow(`INSERT INTO users (name, email, password_hash, role) VALUES ('Kit Admin', 'kit-admin-'||$1||'@x.uz', 'x', 'admin') RETURNING id`, sfx).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(`INSERT INTO teams (slug, name, kit_url) VALUES ('kit-strict-'||$1, 'Kit Strict '||$1, $2) RETURNING id`, sfx, kitURL).Scan(&teamID); err != nil {
		t.Fatal(err)
	}
	var players []int64
	for i := 1; i <= 4; i++ {
		var id int64
		photo := put("p"+strconv.Itoa(i)+"-"+sfx+".png", testPNG(300, 400, grey))
		if err := conn.QueryRow(`INSERT INTO players (team_id, full_name, number, photo_url) VALUES ($1, $2, $3, $4) RETURNING id`, teamID, "Player "+strconv.Itoa(i), strconv.Itoa(i), photo).Scan(&id); err != nil {
			t.Fatal(err)
		}
		players = append(players, id)
	}
	tok, _, _ := s.Tokens.Sign(adminID, "admin", "Kit Admin")
	type view struct {
		Team struct {
			Upright        string `json:"kit_upright_url"`
			PassportStatus string `json:"kit_passport_status"`
			Passport       *struct {
				Rotation int          `json:"rotation"`
				Elements []kitElement `json:"elements"`
			} `json:"kit_passport"`
			EtalonURL    string `json:"kit_etalon_url"`
			EtalonStatus string `json:"kit_etalon_status"`
			EtalonError  string `json:"kit_etalon_error"`
			EtalonMeta   *struct {
				Exact      bool   `json:"exact"`
				ApprovedBy string `json:"approved_by"`
			} `json:"kit_etalon_meta"`
		} `json:"team"`
		Players []struct {
			ID     int64            `json:"id"`
			Status string           `json:"kit_status"`
			Photo  string           `json:"kit_photo_url"`
			Error  string           `json:"kit_error"`
			Strict bool             `json:"kit_strict"`
			Usage  *json.RawMessage `json:"kit_usage"`
		} `json:"players"`
		Tokens struct{ People, Count, Team int }
		Open   struct{ Files, Answers int }
		AI     struct {
			Mode string `json:"mode"`
		} `json:"ai"`
	}
	call := func(method, path string, body any, out any) (int, string) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, "/api/v1/admin"+path, rd)
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if out != nil && w.Code < 300 {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatalf("%s %s: %v: %s", method, path, err, w.Body.String())
			}
		}
		return w.Code, w.Body.String()
	}
	base := "/teams/" + strconv.FormatInt(teamID, 10) + "/kit"
	var v view
	if c, b := call("GET", base, nil, &v); c != 200 || v.AI.Mode != "strict" {
		t.Fatalf("view: %d mode=%q %s", c, v.AI.Mode, b)
	}
	// nothing can be dressed before the master is approved
	if c, _ := call("POST", base+"/run", nil, nil); c != http.StatusConflict {
		t.Fatalf("run without a master: %d", c)
	}
	if c, _ := call("POST", base+"/test", nil, nil); c != http.StatusConflict {
		t.Fatalf("test without a master: %d", c)
	}

	// 1. passport
	if c, b := call("POST", base+"/passport", nil, &v); c != 200 {
		t.Fatalf("passport: %d %s", c, b)
	}
	if v.Team.PassportStatus != "ready" || v.Team.Passport == nil || v.Team.Passport.Rotation != 90 || len(v.Team.Passport.Elements) != 3 || v.Team.Upright == "" {
		t.Fatalf("passport: %+v", v.Team)
	}
	if v.Open.Files != 1 || v.Open.Answers != 1 {
		t.Fatalf("open: %+v", v.Open)
	}
	// the unclear patch needs a file and the hang tag needs an answer: no master yet
	if c, b := call("POST", base+"/etalon", nil, nil); c != http.StatusConflict || !strings.Contains(b, "passport_open") {
		t.Fatalf("etalon with an open passport: %d %s", c, b)
	}
	if c, b := call("PATCH", base+"/passport/2", map[string]any{"logo_url": "https://evil.example/logo.png"}, nil); c != http.StatusUnprocessableEntity && c != http.StatusBadRequest {
		t.Fatalf("foreign logo url: %d %s", c, b)
	}
	if c, b := call("PATCH", base+"/passport/2", map[string]any{"logo_url": logoURL, "text": "UZBEKISTAN MEDIA SPORT ASSOCIATION"}, &v); c != 200 || v.Open.Files != 0 {
		t.Fatalf("logo: %d %+v %s", c, v.Open, b)
	}
	if c, b := call("PATCH", base+"/passport/3", map[string]any{"decision": "remove"}, &v); c != 200 || v.Open.Answers != 0 {
		t.Fatalf("decision: %d %+v %s", c, v.Open, b)
	}

	// 2. master
	if c, b := call("POST", base+"/etalon", nil, &v); c != 200 || v.Team.EtalonStatus != "running" {
		t.Fatalf("etalon start: %d %s", c, b)
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 200; i++ {
			call("GET", base, nil, &v)
			if ok() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s: %+v", what, v.Team)
	}
	wait("the master", func() bool { return v.Team.EtalonStatus != "running" })
	if v.Team.EtalonStatus != "draft" || v.Team.EtalonURL == "" || v.Team.EtalonMeta == nil || !v.Team.EtalonMeta.Exact {
		t.Fatalf("master: %+v", v.Team)
	}
	if c, _ := call("POST", base+"/test", nil, nil); c != http.StatusConflict {
		t.Fatalf("test with an unapproved master: %d", c)
	}
	if c, b := call("POST", base+"/etalon/approve", nil, &v); c != 200 || v.Team.EtalonStatus != "approved" || v.Team.EtalonMeta.ApprovedBy != "Kit Admin" {
		t.Fatalf("approve: %d %+v %s", c, v.Team.EtalonMeta, b)
	}

	// 3. three players first
	var n struct{ Players int }
	if c, b := call("POST", base+"/test", nil, &n); c != 200 || n.Players != 3 {
		t.Fatalf("test: %d %s", c, b)
	}
	done := func() int {
		k := 0
		for _, p := range v.Players {
			if p.Status == "review" {
				k++
			}
		}
		return k
	}
	wait("three players", func() bool { return done() == 3 })
	for _, p := range v.Players {
		if p.Status == "review" && (!p.Strict || p.Photo == "" || p.Usage == nil) {
			t.Fatalf("player: %+v", p)
		}
		if p.Status != "review" && p.Status != "" {
			t.Fatalf("the fourth player must stay untouched: %+v", p)
		}
	}
	if v.Tokens.Count != 3 || v.Tokens.People != 3*(2500+500) || v.Tokens.Team != 2*500+2500 {
		t.Fatalf("tokens: %+v", v.Tokens)
	}
	mu.Lock()
	if masterCalls != 1 || headCalls != 3 || strings.Contains(headPrompts[0], "wildberries") {
		t.Fatalf("calls: master %d, head %d", masterCalls, headCalls)
	}
	mu.Unlock()

	// 4. «re-dress all» sends only the one that was not made from this master
	if c, b := call("POST", base+"/run", nil, &n); c != 200 || n.Players != 1 {
		t.Fatalf("run: %d %s", c, b)
	}
	wait("the fourth player", func() bool { return done() == 4 })
	mu.Lock()
	if headCalls != 4 {
		t.Fatalf("head calls after re-dress = %d, want 4", headCalls)
	}
	mu.Unlock()

	// 5. a new kit photo forgets passport and master
	if c, b := call("PATCH", "/teams/"+strconv.FormatInt(teamID, 10), map[string]any{"kit_url": put("kit2.png", testPNG(300, 400, grey))}, nil); c != 200 {
		t.Fatalf("new kit: %d %s", c, b)
	}
	wait("the reset", func() bool { return v.Team.EtalonStatus == "" && v.Team.EtalonURL == "" })
	_ = players
}
