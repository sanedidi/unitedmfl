package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/config"
	"github.com/sanedidi/unitedmfl/backend/internal/db"
)

// The operator reloads the stadium screens: the stamp the screens poll moves,
// and the answer tells whether any screen is open.
func TestBoardReload(t *testing.T) {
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
	s := New(conn, &config.Config{UploadDir: t.TempDir(), JWTSecret: []byte("test-secret-test-secret-test-secret!!"), AccessTTL: time.Hour})
	h := s.Routes()
	token := func(role string) string {
		var id int64
		if err := conn.QueryRow(`INSERT INTO users (name, email, password_hash, role) VALUES ('Op', $1, 'x', $2) RETURNING id`,
			fmt.Sprintf("reload-%s-%d@x.uz", role, time.Now().UnixNano()), role).Scan(&id); err != nil {
			t.Fatal(err)
		}
		tok, _, _ := s.Tokens.Sign(id, role, "Op")
		return tok
	}
	post := func(tok string) (int, bool) {
		req := httptest.NewRequest("POST", "/api/v1/admin/board/reload", strings.NewReader("{}"))
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out struct{ Online bool }
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out.Online
	}
	poll := func() int64 {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/board/reload", nil))
		var out struct{ Reload int64 }
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 {
			t.Fatalf("poll: %d %s", rec.Code, rec.Body)
		}
		return out.Reload
	}

	op := token("operator")
	if code, online := post(op); code != 200 || online {
		t.Fatalf("no screen yet: %d online=%v", code, online)
	}
	before := poll()
	if code, _ := post(""); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	if code, _ := post(token("editor")); code != 403 {
		t.Fatalf("editor has no Live right: %d", code)
	}
	if got := poll(); got != before {
		t.Fatalf("a refused request moved the stamp: %d → %d", before, got)
	}
	time.Sleep(2 * time.Millisecond)
	if code, online := post(op); code != 200 || !online {
		t.Fatalf("a screen is open: %d online=%v", code, online)
	}
	if got := poll(); got <= before {
		t.Fatalf("the stamp did not move: %d → %d", before, got)
	}
}
