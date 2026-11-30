package api

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/config"
	"github.com/sanedidi/unitedmfl/backend/internal/db"
)

// The team's photos zip: photos named «number - name», kit photos apart, inactive players out, the names list.
func TestTeamPhotosZip(t *testing.T) {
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
	os.WriteFile(filepath.Join(dir, "images", "a.webp"), []byte("A"), 0o644)
	os.WriteFile(filepath.Join(dir, "images", "b.png"), []byte("B"), 0o644)
	os.WriteFile(filepath.Join(dir, "images", "k.png"), []byte("K"), 0o644)
	sfx := strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
	var uid, team int64
	conn.QueryRow(`INSERT INTO users (name, email, password_hash, role) VALUES ('Admin', 'ph-'||$1||'@x.uz', 'x', 'admin') RETURNING id`, sfx).Scan(&uid)
	defer conn.Exec(`DELETE FROM users WHERE id = $1`, uid)
	conn.QueryRow(`INSERT INTO teams (slug, name, short_name) VALUES ($1, $2, 'PHT') RETURNING id`, "ph-"+sfx, "Photo FC "+sfx).Scan(&team)
	defer conn.Exec(`DELETE FROM teams WHERE id = $1`, team)
	defer conn.Exec(`DELETE FROM players WHERE team_id = $1`, team)
	base := "http://site.test"
	for _, q := range []string{
		fmt.Sprintf(`INSERT INTO players (team_id, full_name, number, position, photo_url, kit_approved_url) VALUES (%d, 'Karimov Ali', 10, 'FW', '%s/uploads/images/a.webp', '%s/uploads/images/k.png')`, team, base, base),
		fmt.Sprintf(`INSERT INTO players (team_id, full_name, number, position, photo_url) VALUES (%d, 'Toshev/Bek', 1, 'GK', '%s/uploads/images/b.png?v=2')`, team, base),
		fmt.Sprintf(`INSERT INTO players (team_id, full_name, number) VALUES (%d, 'Rasmsiz Vali', 5)`, team),
		fmt.Sprintf(`INSERT INTO players (team_id, full_name, is_media, photo_url) VALUES (%d, 'Bloger Aziz', true, '%s/uploads/images/b.png')`, team, base),
		fmt.Sprintf(`INSERT INTO players (team_id, full_name, number, is_active, photo_url) VALUES (%d, 'Ketgan Odam', 9, false, '%s/uploads/images/a.webp')`, team, base),
	} {
		if _, err := conn.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s := New(conn, &config.Config{UploadDir: dir, PublicBaseURL: base, JWTSecret: []byte("test-secret-test-secret-test-secret!!"), AccessTTL: time.Hour})
	tok, _, _ := s.Tokens.Sign(uid, "admin", "Admin")
	get := func(lang string) (*zip.Reader, map[string]string) {
		req := httptest.NewRequest("GET", fmt.Sprintf("/api/v1/admin/teams/%d/photos.zip", team), nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-Lang", lang)
		rec := httptest.NewRecorder()
		s.Routes().ServeHTTP(rec, req)
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/zip" {
			t.Fatalf("photos.zip: %d %s", rec.Code, rec.Body.String())
		}
		zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
		if err != nil {
			t.Fatal(err)
		}
		files := map[string]string{}
		for _, f := range zr.File {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			files[f.Name] = string(b)
		}
		return zr, files
	}
	_, files := get("uz")
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	want := []string{"Formada/10 - Karimov Ali.png", "Rasmlar/1 - Toshev Bek.png", "Rasmlar/10 - Karimov Ali.webp", "Rasmlar/Media - Bloger Aziz.png", "Ro'yxat.txt"}
	if strings.Join(names, "|") != strings.Join(want, "|") {
		t.Fatalf("zip files:\n%v\nwant\n%v", names, want)
	}
	if files["Rasmlar/10 - Karimov Ali.webp"] != "A" || files["Formada/10 - Karimov Ali.png"] != "K" {
		t.Fatalf("contents: %+v", files)
	}
	list := files["Ro'yxat.txt"]
	for _, s := range []string{"Jamoa: Photo FC", "O‘YINCHILAR (3)", "1. №1  Toshev/Bek — Darvozabon", "2. №5  Rasmsiz Vali", "3. №10  Karimov Ali — Hujumchi",
		"MEDIA SHAXSLAR (1)", "1. Bloger Aziz", "Rasmi yo‘q: Rasmsiz Vali", "Formada"} {
		if !strings.Contains(list, s) {
			t.Fatalf("list misses %q:\n%s", s, list)
		}
	}
	if strings.Contains(list, "Ketgan") {
		t.Fatalf("inactive player in the list:\n%s", list)
	}
	_, ru := get("ru")
	if _, ok := ru["Фото/10 - Karimov Ali.webp"]; !ok || !strings.Contains(ru["Список.txt"], "ИГРОКИ (3)") {
		t.Fatalf("russian zip: %v", ru)
	}
}
