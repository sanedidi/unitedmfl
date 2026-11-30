package aisvc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/sanedidi/unitedmfl/backend/internal/db"
)

func TestEraseGeometry(t *testing.T) {
	b := image.Rect(0, 0, 1200, 1600)
	edit, paint, err := eraseGeometry(b, Zone{X: 330, Y: 700, W: 140, H: 140})
	if err != nil {
		t.Fatal(err)
	}
	if !edit.In(paint.rect()) || paint.W != paint.H || paint.W%16 != 0 || !paint.rect().In(b) {
		t.Fatalf("edit %v paint %+v", edit, paint)
	}
	if paint.W < 1024 { // the models refuse small sizes
		t.Fatalf("square too small for the model: %+v", paint)
	}
	if edit.Min.X >= 330 || edit.Max.X <= 470 { // a margin around the crest
		t.Fatalf("edit box without margin: %v", edit)
	}
	// near the edge the square is shifted inside the picture
	if _, p, err := eraseGeometry(b, Zone{X: 0, Y: 0, W: 100, H: 100}); err != nil || p.X != 0 || p.Y != 0 {
		t.Fatalf("corner: %+v %v", p, err)
	}
	if _, _, err := eraseGeometry(b, Zone{X: 1150, Y: 0, W: 100, H: 100}); err == nil {
		t.Fatal("a box outside the picture must be refused")
	}
}

// Only the crest box changes; every other pixel stays the sample's.
func TestEraseKeepsOutside(t *testing.T) {
	svc := newEraseService(t)
	plate := image.NewRGBA(image.Rect(0, 0, 600, 800))
	for y := 0; y < 800; y++ {
		for x := 0; x < 600; x++ {
			plate.SetRGBA(x, y, color.RGBA{uint8(x % 251), uint8(y % 241), 90, 0xFF})
		}
	}
	box := Zone{X: 160, Y: 350, W: 70, H: 70}
	res, err := svc.Erase(context.Background(), EraseInput{Image: AssetIn{Mime: "image/png", Data: encodePNG(plate)}, Box: box})
	if err != nil {
		t.Fatal(err)
	}
	out, err := decodeRGBA(res.Image.Data)
	if err != nil || out.Bounds() != plate.Bounds() {
		t.Fatalf("result: %v %v", out.Bounds(), err)
	}
	edit, _, _ := eraseGeometry(plate.Bounds(), box)
	changedIn, changedOut := 0, 0
	for y := 0; y < 800; y++ {
		for x := 0; x < 600; x++ {
			if out.RGBAAt(x, y) != plate.RGBAAt(x, y) {
				if image.Pt(x, y).In(edit) {
					changedIn++
				} else {
					changedOut++
				}
			}
		}
	}
	if changedOut != 0 || changedIn < box.W*box.H {
		t.Fatalf("changed inside %d, outside %d", changedIn, changedOut)
	}
	if res.Usage.Total == 0 {
		t.Fatalf("usage not counted: %+v", res.Usage)
	}
}

func newEraseService(t *testing.T) *Service {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	conn.Exec(`DELETE FROM ai_providers; DELETE FROM ai_settings`)
	oa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			io.WriteString(w, `{"data":[{"id":"gpt-image-2.6-sunburst"},{"id":"gpt-6-luna"}]}`)
		case "/images/edits":
			r.ParseMultipartForm(80 << 20)
			var ww, hh int
			fmtSscan(r.MultipartForm.Value["size"][0], &ww, &hh)
			if ww*hh < 1024*1024 { // as the live model answers
				w.WriteHeader(400)
				fmt.Fprintf(w, `{"error":{"message":"Invalid size '%dx%d'. Requested resolution is below the current minimum pixel budget."}}`, ww, hh)
				return
			}
			img := image.NewRGBA(image.Rect(0, 0, ww, hh))
			for i := 0; i < len(img.Pix); i += 4 {
				img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 0xF0, 0x20, 0xA0, 0xFF
			}
			json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]string{"b64_json": base64.StdEncoding.EncodeToString(encodePNG(img))}},
				"usage": map[string]any{"input_tokens": 700, "output_tokens": 1800, "total_tokens": 2500}})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(oa.Close)
	svc, err := New(Options{DB: conn, MasterKey: "test-master-key-1234567890", Token: "internal-token-123456", OpenAIURL: oa.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveProvider(ctx, "openai", ProviderInput{APIKey: "sk-test-openai-key-123"}); err != nil {
		t.Fatal(err)
	}
	st := DefaultSettings()
	st.ImageModel["openai"] = "gpt-image-2.6-sunburst"
	if _, err := svc.SaveSettings(ctx, st); err != nil {
		t.Fatal(err)
	}
	return svc
}
