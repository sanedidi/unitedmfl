package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/config"
	"github.com/sanedidi/unitedmfl/backend/internal/db"
)

func TestSocialHandle(t *testing.T) {
	cases := []struct {
		in, want string
		ig, ok   bool
	}{
		{"@jasur.mfl", "jasur.mfl", true, true},
		{"https://www.instagram.com/jasur.mfl/?igsh=x", "jasur.mfl", true, true},
		{"instagram.com/jasur_t", "jasur_t", true, true},
		{"", "", true, true},
		{"bad name", "bad name", true, false},
		{"@jasur_t", "jasur_t", false, true},
		{"https://t.me/jasur_t", "jasur_t", false, true},
		{"t.me/abc", "abc", false, false}, // too short for Telegram
	}
	for _, c := range cases {
		link, user := reTelegramURL, reTelegramUser
		if c.ig {
			link, user = reInstagramURL, reInstagramUser
		}
		got, ok := socialHandle(c.in, link, user)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("socialHandle(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// Liga jamoasi: default groups exist, people go to the end of their group,
// handles are normalised, hidden people and groups stay off the site, a group
// with people cannot be deleted.
func TestLeagueStaff(t *testing.T) {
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
	var uid int64
	if err := conn.QueryRow(`INSERT INTO users (name, email, password_hash, role) VALUES ('Editor', 'staff-test-'||floor(random()*1e9)::text||'@x.uz', 'x', 'editor') RETURNING id`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	s := New(conn, &config.Config{UploadDir: t.TempDir(), JWTSecret: []byte("test-secret-test-secret-test-secret!!"), AccessTTL: time.Hour})
	h := s.Routes()
	tok, _, _ := s.Tokens.Sign(uid, "editor", "Editor")
	call := func(method, path string, body any, out any) int {
		b, _ := json.Marshal(body)
		if body == nil {
			b = nil
		}
		req := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if out != nil {
			json.Unmarshal(rec.Body.Bytes(), out)
		}
		if rec.Code >= 300 {
			t.Logf("%s %s → %d %s", method, path, rec.Code, rec.Body.String())
		}
		return rec.Code
	}
	type group struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		CardSize string `json:"card_size"`
	}
	var groups struct{ Items []group }
	if c := call("GET", "/admin/staff-groups?limit=200", nil, &groups); c != 200 || len(groups.Items) < 3 {
		t.Fatalf("groups: %d %+v", c, groups)
	}
	var g group
	if c := call("POST", "/admin/staff-groups", map[string]any{"name": "Test guruh", "name_ru": "Тест"}, &g); c != 201 && c != 200 {
		t.Fatalf("create group: %d", c)
	}
	type person struct {
		ID        int64  `json:"id"`
		Ord       int    `json:"ord"`
		Instagram string `json:"instagram"`
		Telegram  string `json:"telegram"`
	}
	var a, b person
	call("POST", "/admin/staff", map[string]any{"group_id": g.ID, "full_name": "Ali Valiyev", "role": "Menejer", "instagram": "https://instagram.com/ali.v/", "telegram": "@ali_valiyev"}, &a)
	call("POST", "/admin/staff", map[string]any{"group_id": g.ID, "full_name": "Hidden Person", "is_active": false}, &b)
	if a.Instagram != "ali.v" || a.Telegram != "ali_valiyev" || b.Ord != a.Ord+1 {
		t.Fatalf("person: %+v %+v", a, b)
	}
	if c := call("POST", "/admin/staff", map[string]any{"group_id": g.ID, "full_name": "X", "telegram": "a b"}, nil); c != 422 && c != 400 {
		t.Fatalf("bad telegram accepted: %d", c)
	}
	if c := call("DELETE", "/admin/staff-groups/"+strconv.FormatInt(g.ID, 10), nil, nil); c != 409 {
		t.Fatalf("group with people deleted: %d", c)
	}
	type pub struct {
		ID      int64 `json:"id"`
		Members []struct {
			FullName string `json:"full_name"`
		} `json:"members"`
	}
	var site []pub
	call("GET", "/staff", nil, &site)
	found := false
	for _, x := range site {
		if x.ID == g.ID {
			found = true
			if len(x.Members) != 1 || x.Members[0].FullName != "Ali Valiyev" {
				t.Fatalf("public members: %+v", x.Members)
			}
		}
	}
	if !found {
		t.Fatal("group not on the site")
	}
	call("PATCH", "/admin/staff-groups/"+strconv.FormatInt(g.ID, 10), map[string]any{"is_active": false}, nil)
	site = nil
	call("GET", "/staff", nil, &site)
	for _, x := range site {
		if x.ID == g.ID {
			t.Fatal("hidden group on the site")
		}
	}
	if c := call("PUT", "/admin/staff-order", []int64{b.ID, a.ID}, nil); c != 204 {
		t.Fatalf("reorder: %d", c)
	}
	call("DELETE", "/admin/staff/"+strconv.FormatInt(a.ID, 10), nil, nil)
	call("DELETE", "/admin/staff/"+strconv.FormatInt(b.ID, 10), nil, nil)
	if c := call("DELETE", "/admin/staff-groups/"+strconv.FormatInt(g.ID, 10), nil, nil); c != 204 {
		t.Fatalf("delete empty group: %d", c)
	}
}
