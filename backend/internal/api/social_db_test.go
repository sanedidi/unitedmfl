package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/sanedidi/unitedmfl/backend/internal/config"
	"github.com/sanedidi/unitedmfl/backend/internal/db"
	"github.com/sanedidi/unitedmfl/backend/internal/social"
)

// fakeSocial stands in for Instagram, Google/YouTube and TikTok.
type fakeSocial struct {
	mu       sync.Mutex
	srv      *httptest.Server
	calls    []string
	igForms  []url.Values
	igPolls  int
	ytMeta   map[string]any
	ytBytes  int
	ttInit   map[string]any
	ttRanges []string
	ttFail   string // next video/init answers this error code
	refresh  int
}

func (f *fakeSocial) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	js := func(v any) { w.Header().Set("Content-Type", "application/json"); json.NewEncoder(w).Encode(v) }
	readJSON := func() map[string]any {
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		return m
	}
	p := r.URL.Path
	switch {
	// ---- Instagram
	case p == "/igtoken/oauth/access_token":
		r.ParseForm()
		if r.Form.Get("code") != "igcode" {
			w.WriteHeader(400)
			js(map[string]any{"error_type": "OAuthException", "code": 400, "error_message": "bad code"})
			return
		}
		js(map[string]any{"access_token": "IGshort", "user_id": 1789, "permissions": []string{"instagram_business_basic", "instagram_business_content_publish"}})
	case p == "/ig/access_token":
		js(map[string]any{"access_token": "IGlong", "token_type": "bearer", "expires_in": 5184000})
	case p == "/ig/v23.0/me":
		js(map[string]any{"user_id": "1789", "username": "unitedmfl", "name": "United MFL"})
	case p == "/ig/v23.0/1789/media" && r.Method == http.MethodPost:
		r.ParseForm()
		f.igForms = append(f.igForms, r.PostForm)
		js(map[string]any{"id": fmt.Sprintf("c%d", len(f.igForms))})
	case p == "/ig/v23.0/1789/media_publish":
		js(map[string]any{"id": "m1"})
	case p == "/ig/v23.0/m1":
		js(map[string]any{"permalink": "https://www.instagram.com/reel/XYZ/"})
	case strings.HasPrefix(p, "/ig/v23.0/c"):
		f.igPolls++
		st := "IN_PROGRESS"
		if f.igPolls > 1 {
			st = "FINISHED"
		}
		js(map[string]any{"status_code": st})
	// ---- Google / YouTube
	case p == "/gtoken/token":
		r.ParseForm()
		if r.Form.Get("grant_type") == "refresh_token" {
			f.refresh++
			js(map[string]any{"access_token": "ya29.new", "expires_in": 3599})
			return
		}
		js(map[string]any{"access_token": "ya29.a", "expires_in": 3599, "refresh_token": "1//ref", "scope": "https://www.googleapis.com/auth/youtube.upload https://www.googleapis.com/auth/youtube"})
	case p == "/yt/youtube/v3/channels":
		js(map[string]any{"items": []any{map[string]any{"id": "UC1", "snippet": map[string]any{"title": "United MFL", "customUrl": "@unitedmfl"}}}})
	case p == "/yt/youtube/v3/playlists":
		js(map[string]any{"items": []any{map[string]any{"id": "PL1", "snippet": map[string]any{"title": "3-tur lahzalari"}}}})
	case p == "/yt/upload/youtube/v3/videos":
		f.ytMeta = readJSON()
		w.Header().Set("Location", f.srv.URL+"/yt-session/1")
		w.WriteHeader(200)
	case p == "/yt-session/1":
		b, _ := io.ReadAll(r.Body)
		f.ytBytes = len(b)
		js(map[string]any{"id": "vid1", "status": map[string]any{"privacyStatus": "private", "uploadStatus": "uploaded"}})
	case p == "/yt/youtube/v3/playlistItems":
		js(map[string]any{"id": "pi1"})
	// ---- TikTok
	case p == "/tt/v2/oauth/token/":
		r.ParseForm()
		js(map[string]any{"access_token": "act.1", "expires_in": 86400, "open_id": "open1", "refresh_token": "rft.1",
			"refresh_expires_in": 31536000, "scope": "user.info.basic,video.publish,video.upload", "token_type": "Bearer"})
	case p == "/tt/v2/post/publish/creator_info/query/":
		if r.Header.Get("Authorization") != "Bearer act.1" {
			w.WriteHeader(401)
			js(map[string]any{"error": map[string]any{"code": "access_token_invalid", "message": "The access token is invalid"}})
			return
		}
		js(map[string]any{"data": map[string]any{"creator_username": "unitedmfl", "creator_nickname": "United MFL",
			"privacy_level_options": []string{"PUBLIC_TO_EVERYONE", "SELF_ONLY"}, "max_video_post_duration_sec": 600}, "error": map[string]any{"code": "ok"}})
	case p == "/tt/v2/post/publish/video/init/":
		if f.ttFail != "" {
			code := f.ttFail
			f.ttFail = ""
			w.WriteHeader(500)
			js(map[string]any{"error": map[string]any{"code": code, "message": "try later"}})
			return
		}
		f.ttInit = readJSON()
		js(map[string]any{"data": map[string]any{"publish_id": "v_pub_1", "upload_url": f.srv.URL + "/tt-upload/1"}, "error": map[string]any{"code": "ok"}})
	case p == "/tt-upload/1":
		io.Copy(io.Discard, r.Body)
		f.ttRanges = append(f.ttRanges, r.Header.Get("Content-Range"))
		w.WriteHeader(201)
	case p == "/tt/v2/post/publish/status/fetch/":
		js(map[string]any{"data": map[string]any{"status": "PUBLISH_COMPLETE", "publicaly_available_post_id": []int64{}}, "error": map[string]any{"code": "ok"}})
	default:
		w.WriteHeader(404)
		js(map[string]any{"error": map[string]any{"message": "unknown " + p}})
	}
}

// TEST_DATABASE_URL=postgres://... go test -run TestSocialPosts ./internal/api/
func TestSocialPosts(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Exec(`DELETE FROM social_accounts`)
	sfx := strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
	var adminID, editorID, smmID int64
	conn.QueryRow(`INSERT INTO users (name, email, password_hash, role) VALUES ('Soc Admin', 'soc-admin-'||$1||'@x.uz', 'x', 'admin') RETURNING id`, sfx).Scan(&adminID)
	conn.QueryRow(`INSERT INTO users (name, email, password_hash, role) VALUES ('Soc Editor', 'soc-ed-'||$1||'@x.uz', 'x', 'editor') RETURNING id`, sfx).Scan(&editorID)
	// a custom role with the new right
	var roleID int64
	if err := conn.QueryRow(`INSERT INTO roles (slug, name, description, is_system) VALUES ('smm-'||$1, 'SMM '||$1, '', false) RETURNING id`, sfx).Scan(&roleID); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"social:view", "social:create", "social:edit", "social:delete"} {
		conn.Exec(`INSERT INTO role_permissions (role_id, perm) VALUES ($1, $2)`, roleID, p)
	}
	conn.QueryRow(`INSERT INTO users (name, email, password_hash, role) VALUES ('Soc SMM', 'soc-smm-'||$1||'@x.uz', 'x', 'smm-'||$1) RETURNING id`, sfx).Scan(&smmID)
	var home, away, matchID int64
	conn.QueryRow(`INSERT INTO teams (slug, name, short_name) VALUES ('soc-a-'||$1, 'Navbahor '||$1, 'NAV') RETURNING id`, sfx).Scan(&home)
	conn.QueryRow(`INSERT INTO teams (slug, name, short_name) VALUES ('soc-b-'||$1, 'Paxtakor '||$1, 'PAX') RETURNING id`, sfx).Scan(&away)
	conn.QueryRow(`INSERT INTO matches (home_team_id, away_team_id, kickoff_at, venue) VALUES ($1, $2, now(), 'x') RETURNING id`, home, away).Scan(&matchID)

	fake := &fakeSocial{}
	fake.srv = httptest.NewServer(fake)
	defer fake.srv.Close()

	s := New(conn, &config.Config{UploadDir: t.TempDir(), JWTSecret: []byte("test-secret-test-secret-test-secret!!"), AccessTTL: time.Hour,
		AdminURL: "https://admin.test", SocialMediaURL: "https://site.test", MaxVideoBytes: 50 << 20, MaxUploadBytes: 10 << 20,
		InstagramAppID: "ig", InstagramAppSecret: "igs", GoogleClientID: "g", GoogleClientSecret: "gs", TikTokClientKey: "tk", TikTokClientSecret: "tks"})
	s.soc.client.Hosts = social.HostsFrom(fake.srv.URL)
	s.soc.client.Up = fake.srv.Client()
	var notices []string
	var nmu sync.Mutex
	s.StaffNotice = func(_ context.Context, perm, text string) {
		nmu.Lock()
		notices = append(notices, perm+"|"+text)
		nmu.Unlock()
	}
	h := s.Routes()
	tok := func(id int64) string { t, _, _ := s.Tokens.Sign(id, "x", "x"); return t }
	admin, editor, smm := tok(adminID), tok(editorID), tok(smmID)
	call := func(tk, method, path string, body, out any) int {
		t.Helper()
		var rd io.Reader = bytes.NewReader(nil)
		ct := "application/json"
		switch b := body.(type) {
		case nil:
		case *multipartBody:
			rd, ct = b.buf, b.ct
		default:
			j, _ := json.Marshal(body)
			rd = bytes.NewReader(j)
		}
		req := httptest.NewRequest(method, "/api/v1"+path, rd)
		req.Header.Set("Content-Type", ct)
		if tk != "" {
			req.Header.Set("Authorization", "Bearer "+tk)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if out != nil {
			json.Unmarshal(rec.Body.Bytes(), out)
		}
		if rec.Code >= 400 && out == nil {
			t.Logf("%s %s → %d %s", method, path, rec.Code, rec.Body.String())
		}
		return rec.Code
	}

	// rights: the editor role does not have the page; the SMM role does but cannot connect
	if c := call(editor, "GET", "/admin/social/accounts", nil, nil); c != 403 {
		t.Fatalf("editor accounts: %d", c)
	}
	if c := call(smm, "POST", "/admin/social/accounts/instagram/connect", nil, nil); c != 403 {
		t.Fatalf("smm connect: %d", c)
	}

	// connect the three accounts through OAuth
	for _, p := range social.Platforms {
		var out struct{ URL string }
		if c := call(admin, "POST", "/admin/social/accounts/"+p+"/connect", nil, &out); c != 200 || out.URL == "" {
			t.Fatalf("connect %s: %d", p, c)
		}
		u, _ := url.Parse(out.URL)
		state := u.Query().Get("state")
		if !strings.Contains(u.Query().Get("redirect_uri"), "https://admin.test/api/v1/social/oauth/"+p+"/callback") {
			t.Fatalf("%s redirect: %s", p, out.URL)
		}
		code := map[string]string{"instagram": "igcode", "youtube": "gcode", "tiktok": "ttcode"}[p]
		req := httptest.NewRequest("GET", "/api/v1/social/oauth/"+p+"/callback?code="+code+"&state="+state, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		loc := rec.Header().Get("Location")
		if rec.Code != 302 || !strings.Contains(loc, "connected="+p) {
			t.Fatalf("callback %s: %d %s", p, rec.Code, loc)
		}
		// a used state is refused
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/social/oauth/"+p+"/callback?code=x&state="+state, nil))
		if !strings.Contains(rec.Header().Get("Location"), "error=") {
			t.Fatalf("reused state %s: %s", p, rec.Header().Get("Location"))
		}
	}
	var accts struct {
		Accounts []socialAccount `json:"accounts"`
	}
	if c := call(smm, "GET", "/admin/social/accounts", nil, &accts); c != 200 || len(accts.Accounts) != 3 {
		t.Fatalf("accounts: %d", c)
	}
	for _, a := range accts.Accounts {
		if !a.Connected || a.Username == "" {
			t.Fatalf("account %+v", a)
		}
	}
	// tokens are stored encrypted
	var raw []byte
	conn.QueryRow(`SELECT access_enc FROM social_accounts WHERE platform = 'instagram'`).Scan(&raw)
	if bytes.Contains(raw, []byte("IGlong")) {
		t.Fatal("token stored in plain text")
	}

	// files: a vertical video and a PNG (stored as JPEG)
	var video, photo social.Media
	vid := append([]byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom"), bytes.Repeat([]byte{7}, 6<<20)...)
	if c := call(smm, "POST", "/admin/social/media", newMultipart(t, map[string]string{"width": "1080", "height": "1920", "duration": "24"}, "gol.mp4", vid), &video); c != 201 || video.Kind != "video" || video.Height != 1920 {
		t.Fatalf("video upload: %d %+v", c, video)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 40, 50))
	img.Set(1, 1, color.NRGBA{255, 0, 0, 128})
	var pb bytes.Buffer
	png.Encode(&pb, img)
	if c := call(smm, "POST", "/admin/social/media", newMultipart(t, nil, "a.png", pb.Bytes()), &photo); c != 201 || photo.Mime != "image/jpeg" || photo.Width != 40 {
		t.Fatalf("photo upload: %d %+v", c, photo)
	}
	// the file is public (Instagram downloads it)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", photo.URL, nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("public file: %d", rec.Code)
	}

	// validation: Shorts must be vertical, YouTube needs a title, Post needs a photo
	wide := video
	wide.Width, wide.Height = 1920, 1080
	var verr struct {
		Error struct {
			Fields map[string]string `json:"fields"`
		} `json:"error"`
	}
	in := map[string]any{"caption": "Gol!", "media": []any{wide}, "action": "now", "targets": []any{
		map[string]any{"platform": "youtube", "format": "shorts", "title": "Gol"},
		map[string]any{"platform": "instagram", "format": "post"},
	}}
	if c := call(smm, "POST", "/admin/social/posts", in, &verr); c != 422 || verr.Error.Fields["targets.youtube"] == "" || verr.Error.Fields["targets.instagram"] == "" {
		t.Fatalf("validation: %d %+v", c, verr)
	}

	// a draft first, then scheduled for now on all three platforms
	in = map[string]any{"caption": "Gol! 3-tur eng chiroyli lahzasi #UnitedMFL", "media": []any{video}, "cover_ms": 3000, "match_id": matchID, "action": "draft",
		"targets": []any{
			map[string]any{"platform": "instagram", "format": "reels", "options": map[string]any{"share_to_feed": true}},
			map[string]any{"platform": "youtube", "format": "shorts", "title": "Gol! NAV – PAX", "caption": "To‘liq o‘yin kanalimizda",
				"options": map[string]any{"privacy": "public", "playlist_id": "PL1"}},
			map[string]any{"platform": "tiktok", "format": "video", "options": map[string]any{"privacy": "PUBLIC_TO_EVERYONE", "allow_comment": true, "allow_duet": false}},
		}}
	var post socialPostOut
	if c := call(smm, "POST", "/admin/social/posts", in, &post); c != 201 || post.State != "draft" || len(post.Targets) != 3 || post.Match == nil || !strings.Contains(post.Match.Label, "NAV – PAX") {
		t.Fatalf("draft: %d %+v", c, post)
	}
	in["action"] = "now"
	if c := call(smm, "PUT", fmt.Sprintf("/admin/social/posts/%d", post.ID), in, &post); c != 200 || post.State != "scheduled" {
		t.Fatalf("schedule: %d %+v", c, post)
	}
	// TikTok: not audited → forced private
	for _, tg := range post.Targets {
		if tg.Platform == "tiktok" && tg.Options["privacy"] != "SELF_ONLY" {
			t.Fatalf("tiktok privacy not forced: %+v", tg.Options)
		}
	}
	// TikTok fails once (temporary) before it works
	fake.mu.Lock()
	fake.ttFail = "internal_error"
	fake.mu.Unlock()

	drain := func(platform string) {
		t.Helper()
		for i := 0; i < 30; i++ {
			if !s.socialTick(ctx, platform) {
				var n int
				conn.QueryRow(`SELECT count(*) FROM social_targets WHERE post_id = $1 AND platform = $2 AND state IN ('scheduled','publishing')`, post.ID, platform).Scan(&n)
				if n == 0 {
					return
				}
				conn.Exec(`UPDATE social_targets SET next_try_at = now() WHERE post_id = $1 AND platform = $2`, post.ID, platform)
			}
		}
		t.Fatalf("%s did not finish", platform)
	}
	for _, p := range social.Platforms {
		drain(p)
	}
	if c := call(smm, "GET", fmt.Sprintf("/admin/social/posts/%d", post.ID), nil, &post); c != 200 {
		t.Fatal(c)
	}
	got := map[string]socialTargetOut{}
	for _, tg := range post.Targets {
		got[tg.Platform] = tg
	}
	if g := got["instagram"]; g.State != "published" || g.RemoteURL != "https://www.instagram.com/reel/XYZ/" {
		t.Fatalf("instagram: %+v", g)
	}
	if g := got["youtube"]; g.State != "private" || g.RemoteURL != "https://youtube.com/shorts/vid1" {
		t.Fatalf("youtube: %+v", g)
	}
	if g := got["tiktok"]; g.State != "private" || g.Attempts != 1 {
		t.Fatalf("tiktok: %+v", g)
	}
	if post.State != "published" || len(post.Log) == 0 {
		t.Fatalf("post: %s log %d", post.State, len(post.Log))
	}
	fake.mu.Lock()
	ig := fake.igForms[0]
	if ig.Get("media_type") != "REELS" || ig.Get("video_url") != "https://site.test"+video.URL || ig.Get("thumb_offset") != "3000" || ig.Get("caption") == "" {
		t.Fatalf("instagram container: %v", ig)
	}
	sn := fake.ytMeta["snippet"].(map[string]any)
	if sn["title"] != "Gol! NAV – PAX #Shorts" || sn["description"] != "To‘liq o‘yin kanalimizda" || fake.ytBytes != len(vid) {
		t.Fatalf("youtube upload: %v bytes %d", sn, fake.ytBytes)
	}
	pi := fake.ttInit["post_info"].(map[string]any)
	si := fake.ttInit["source_info"].(map[string]any)
	if pi["privacy_level"] != "SELF_ONLY" || pi["disable_duet"] != true || pi["disable_comment"] != false || si["source"] != "FILE_UPLOAD" {
		t.Fatalf("tiktok init: %v %v", pi, si)
	}
	if len(fake.ttRanges) != 1 || fake.ttRanges[0] != fmt.Sprintf("bytes 0-%d/%d", len(vid)-1, len(vid)) {
		t.Fatalf("tiktok chunks: %v", fake.ttRanges)
	}
	fake.mu.Unlock()

	// a started post cannot be edited
	if c := call(smm, "PUT", fmt.Sprintf("/admin/social/posts/%d", post.ID), in, nil); c != 409 {
		t.Fatalf("edit after publishing: %d", c)
	}
	// the match page shows public posts only (Instagram)
	var pub []map[string]any
	if c := call("", "GET", fmt.Sprintf("/matches/%d/social", matchID), nil, &pub); c != 200 || len(pub) != 1 || pub[0]["platform"] != "instagram" {
		t.Fatalf("public match social: %d %v", c, pub)
	}

	// a revoked TikTok token: failed at once, account flagged, staff told
	conn.Exec(`UPDATE social_accounts SET audited = true WHERE platform = 'tiktok'`)
	s.saveSocialToken(ctx, "tiktok", social.Token{Access: "act.bad", Refresh: "rft.1", Expires: time.Now().Add(time.Hour)}, nil, nil)
	in2 := map[string]any{"caption": "Penaltilar", "media": []any{video}, "action": "now", "targets": []any{
		map[string]any{"platform": "tiktok", "format": "video", "options": map[string]any{"privacy": "PUBLIC_TO_EVERYONE"}}}}
	var post2 socialPostOut
	if c := call(smm, "POST", "/admin/social/posts", in2, &post2); c != 201 {
		t.Fatalf("post2: %d", c)
	}
	s.socialTick(ctx, "tiktok")
	time.Sleep(50 * time.Millisecond)
	call(smm, "GET", fmt.Sprintf("/admin/social/posts/%d", post2.ID), nil, &post2)
	if post2.State != "failed" || !strings.Contains(post2.Targets[0].Error, "qayta ulang") {
		t.Fatalf("revoked: %+v", post2.Targets)
	}
	var problem string
	conn.QueryRow(`SELECT problem FROM social_accounts WHERE platform = 'tiktok'`).Scan(&problem)
	nmu.Lock()
	if problem != "token_invalid" || len(notices) != 1 || !strings.HasPrefix(notices[0], "social|") {
		t.Fatalf("problem %q notices %v", problem, notices)
	}
	nmu.Unlock()
	// a new post cannot be scheduled to the broken account
	if c := call(smm, "POST", "/admin/social/posts", in2, &verr); c != 422 || verr.Error.Fields["targets.tiktok"] == "" {
		t.Fatalf("broken account: %d %+v", c, verr)
	}
	// reconnect, retry
	s.saveSocialToken(ctx, "tiktok", social.Token{Access: "act.1", Refresh: "rft.1", Expires: time.Now().Add(time.Hour)}, nil, nil)
	if c := call(smm, "POST", fmt.Sprintf("/admin/social/posts/%d/retry", post2.ID), map[string]string{}, &post2); c != 200 || post2.State != "scheduled" {
		t.Fatalf("retry: %d %s", c, post2.State)
	}
	s.socialTick(ctx, "tiktok")
	conn.Exec(`UPDATE social_targets SET next_try_at = now() WHERE post_id = $1`, post2.ID)
	s.socialTick(ctx, "tiktok")
	call(smm, "GET", fmt.Sprintf("/admin/social/posts/%d", post2.ID), nil, &post2)
	if post2.Targets[0].State != "published" { // audited now → public
		t.Fatalf("after retry: %+v", post2.Targets[0])
	}

	// schedule in the future, cancel back to draft, delete
	future := time.Now().Add(48 * time.Hour)
	in3 := map[string]any{"caption": "Dayjest", "media": []any{photo}, "action": "schedule", "scheduled_at": future, "targets": []any{
		map[string]any{"platform": "instagram", "format": "post"}}}
	var post3 socialPostOut
	if c := call(smm, "POST", "/admin/social/posts", in3, &post3); c != 201 || post3.State != "scheduled" {
		t.Fatalf("future: %d %+v", c, post3)
	}
	if s.socialTick(ctx, "instagram") {
		t.Fatal("a future post must wait")
	}
	var list struct {
		Items    []socialPostOut `json:"items"`
		Counts   map[string]int  `json:"counts"`
		Upcoming []socialPostOut `json:"upcoming"`
	}
	if c := call(smm, "GET", "/admin/social/posts?state=scheduled", nil, &list); c != 200 || list.Counts["scheduled"] < 1 || len(list.Items) < 1 || len(list.Upcoming) < 1 {
		t.Fatalf("list: %d %+v", c, list.Counts)
	}
	if c := call(smm, "POST", fmt.Sprintf("/admin/social/posts/%d/cancel", post3.ID), nil, &post3); c != 200 || post3.State != "draft" {
		t.Fatalf("cancel: %d %s", c, post3.State)
	}
	if c := call(smm, "DELETE", fmt.Sprintf("/admin/social/posts/%d", post3.ID), nil, nil); c != 204 {
		t.Fatalf("delete: %d", c)
	}
	// the photo file goes with it; the video stays (other posts use it)
	name, _ := socialFile(photo.URL)
	if _, err := os.Stat(s.socialDir() + "/" + name); !os.IsNotExist(err) {
		t.Fatal("photo file kept")
	}
	vname, _ := socialFile(video.URL)
	if _, err := os.Stat(s.socialDir() + "/" + vname); err != nil {
		t.Fatal("video file removed")
	}
	// audit flag: administrators only
	if c := call(smm, "PATCH", "/admin/social/accounts/youtube", map[string]bool{"audited": true}, nil); c != 403 {
		t.Fatalf("smm audit flag: %d", c)
	}
	if c := call(admin, "PATCH", "/admin/social/accounts/youtube", map[string]bool{"audited": true}, nil); c != 200 {
		t.Fatalf("audit flag: %d", c)
	}
	// dashboard shows the accounts
	its := s.dashboardIntegrations(ctx)
	n := 0
	for _, it := range its {
		if strings.HasPrefix(it.Key, "social_") {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("dashboard integrations: %d", n)
	}
}

type multipartBody struct {
	buf *bytes.Buffer
	ct  string
}

func newMultipart(t *testing.T, fields map[string]string, name string, data []byte) *multipartBody {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for k, v := range fields {
		w.WriteField(k, v)
	}
	fw, _ := w.CreateFormFile("file", name)
	fw.Write(data)
	w.Close()
	return &multipartBody{buf: &b, ct: w.FormDataContentType()}
}

func TestSocialChunksAndTitles(t *testing.T) {
	for _, c := range []struct {
		size, chunk, count int64
	}{{3 << 20, 3 << 20, 1}, {40 << 20, 40 << 20, 1}, {65 << 20, 10 << 20, 6}, {1 << 30, 10 << 20, 102}} {
		ch, n := social.TTChunks(c.size)
		if ch != c.chunk || n != c.count {
			t.Errorf("TTChunks(%d) = %d, %d", c.size, ch, n)
		}
		if last := c.size - (n-1)*ch; last > 128<<20 {
			t.Errorf("last chunk %d too big", last)
		}
	}
	if got := social.ShortsTitle("Gol!"); got != "Gol! #Shorts" {
		t.Error(got)
	}
	if got := social.ShortsTitle("Gol #shorts"); got != "Gol #shorts" {
		t.Error(got)
	}
	if st := postState([]socialTargetOut{{State: "published"}, {State: "private"}}); st != "published" {
		t.Error(st)
	}
	if st := postState([]socialTargetOut{{State: "published"}, {State: "failed"}}); st != "failed" {
		t.Error(st)
	}
}
