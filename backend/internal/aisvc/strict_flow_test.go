package aisvc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/sanedidi/unitedmfl/backend/internal/db"
)

// The whole strict flow against a fake OpenAI: passport → master → head.
// Runs only with TEST_DATABASE_URL pointing at a throwaway Postgres database.
func TestStrictFlow(t *testing.T) {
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
	if err := Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	conn.Exec(`DELETE FROM ai_providers; DELETE FROM ai_settings`)

	type edit struct {
		fields map[string]string
		images int
		mask   []byte
	}
	var mu sync.Mutex
	var asks []string
	var edits []edit
	refuseComplexity := true
	green := color.RGBA{0x08, 0xF0, 0x10, 0xFF}
	master, jersey := fakeMaster(EtalonW, EtalonH, green, true)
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
			mu.Lock()
			asks = append(asks, b.Text.Format.Name)
			mu.Unlock()
			text := map[string]string{
				"kit_orientation": `{"jersey":true,"collar_side":"left"}`,
				"kit_passport":    `{"base":"Oq-kulrang kollaj","elements":[{"kind":"crest","text":"","place":"chest_left","readable":"yes","cut_off":false,"foreign":false,"note":""},{"kind":"sponsor","text":"wildberries","place":"chest_middle","readable":"yes","cut_off":false,"foreign":false,"note":""},{"kind":"patch","text":"…EKISTAN …IA SPORT …OCIATION","place":"sleeve_left","readable":"partial","cut_off":true,"foreign":false,"note":"Yeng bukilgan"},{"kind":"brand","text":"","place":"collar","readable":"yes","cut_off":false,"foreign":true,"note":"Karton yorliq"}],"issues":["Yenglar bukilgan"],"number_visible":false,"number_style":""}`,
				"photo_analysis":  `{"people":1,"face_visible":true,"graphic":false,"wearing_jersey":false,"framing":"half","notes":""}`,
			}[b.Text.Format.Name]
			json.NewEncoder(w).Encode(map[string]any{"output_text": text, "usage": map[string]int{"input_tokens": 900, "output_tokens": 100, "total_tokens": 1000}})
		case "/images/edits":
			r.ParseMultipartForm(80 << 20)
			e := edit{fields: map[string]string{}, images: len(r.MultipartForm.File["image[]"])}
			for k, v := range r.MultipartForm.Value {
				e.fields[k] = v[0]
			}
			if fh := r.MultipartForm.File["mask"]; len(fh) > 0 {
				f, _ := fh[0].Open()
				e.mask, _ = io.ReadAll(f)
				f.Close()
			}
			mu.Lock()
			edits = append(edits, e)
			refuse := refuseComplexity && e.fields["complexity"] != ""
			mu.Unlock()
			if refuse { // an account without the parameter: the service must drop it and go on
				w.WriteHeader(400)
				io.WriteString(w, `{"error":{"message":"Unknown parameter: 'complexity'."}}`)
				return
			}
			var out []byte
			if e.fields["background"] == "transparent" {
				out = encodePNG(master)
			} else { // the head: an orange «face» everywhere, so every editable pixel changes
				var ww, hh int
				fmtSscan(e.fields["size"], &ww, &hh)
				img := image.NewRGBA(image.Rect(0, 0, ww, hh))
				for i := 0; i < len(img.Pix); i += 4 {
					img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 0xE0, 0x90, 0x40, 0xFF
				}
				out = encodeJPEG(img, 95)
			}
			json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]string{"b64_json": base64.StdEncoding.EncodeToString(out)}},
				"usage": map[string]any{"input_tokens": 700, "output_tokens": 1800, "total_tokens": 2500, "input_tokens_details": map[string]int{"text_tokens": 150, "image_tokens": 550}}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer oa.Close()
	svc, err := New(Options{DB: conn, MasterKey: "test-master-key-1234567890", Token: "internal-token-123456", OpenAIURL: oa.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveProvider(ctx, "openai", ProviderInput{APIKey: "sk-test-openai-key-123"}); err != nil {
		t.Fatal(err)
	}
	st := DefaultSettings()
	st.ImageModel["openai"], st.FileFormat = "gpt-image-2.6-sunburst", "png"
	if st.Kit.Mode != "strict" || st.Kit.HeadQuality != "high" || st.Kit.EtalonQuality != "max" || st.Kit.Complexity != "low" {
		t.Fatalf("strict defaults: %+v", st.Kit)
	}
	if _, err := svc.SaveSettings(ctx, st); err != nil {
		t.Fatal(err)
	}

	// 1. passport: a sideways kit photo (collar on the left) is turned upright
	kitPhoto := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for i := 0; i < len(kitPhoto.Pix); i += 4 {
		kitPhoto.Pix[i], kitPhoto.Pix[i+1], kitPhoto.Pix[i+2], kitPhoto.Pix[i+3] = 0xB4, 0x23, 0x9C, 0xFF // magenta kit → green key
	}
	pass, err := svc.Passport(ctx, PassportInput{Kit: AssetIn{Mime: "image/jpeg", Data: encodeJPEG(kitPhoto, 90)}, Team: "XORAZMIY MFC"})
	if err != nil {
		t.Fatal(err)
	}
	if pass.Rotation != 90 || pass.Upright == nil || pass.Upright.Width != 300 || pass.Upright.Height != 400 {
		t.Fatalf("rotation %d, upright %+v", pass.Rotation, pass.Upright)
	}
	if len(pass.Elements) != 4 || pass.Elements[2].ID != 3 || !pass.Elements[2].Unclear() || pass.Elements[1].Unclear() || !pass.Elements[3].Foreign {
		t.Fatalf("elements: %+v", pass.Elements)
	}
	if pass.Usage.Calls != 2 || pass.Usage.Total != 2000 {
		t.Fatalf("passport usage: %+v", pass.Usage)
	}
	if strings.Join(asks, ",") != "kit_orientation,kit_passport" {
		t.Fatalf("asks: %v", asks)
	}

	// 2. master: max quality, transparent background, logo file as an extra reference
	logo := AssetIn{Mime: "image/png", Data: pngOf(64, 64)}
	et, err := svc.Etalon(ctx, EtalonInput{Kit: AssetIn{Mime: "image/jpeg", Data: pass.Upright.Data}, Team: "XORAZMIY MFC", Base: pass.Base, Elements: []EtalonElement{
		{ID: 1, Kind: "crest", Place: "chest_left"}, {ID: 2, Kind: "sponsor", Text: "wildberries", Place: "chest_middle"},
		{ID: 3, Kind: "patch", Text: "UZBEKISTAN MEDIA SPORT ASSOCIATION", Place: "sleeve_left", Logo: &logo}}})
	if err != nil {
		t.Fatal(err)
	}
	e := edits[0]
	if e.fields["quality"] != "max" || e.fields["background"] != "transparent" || e.fields["size"] != "1200x1600" || e.images != 2 || e.mask != nil || e.fields["complexity"] != "" {
		t.Fatalf("master request: %+v images=%d", e.fields, e.images)
	}
	p := e.fields["prompt"]
	for _, want := range []string{"pure green #00FF00", "football jersey of XORAZMIY MFC", "sleeve on the viewer's LEFT", "Image 2 is the authoritative complete artwork", "Image 2 is the official artwork of element 3 (sleeve patch)", "Element 2:\nSponsor logo.", "Do not introduce elements absent from the inventory"} {
		if !strings.Contains(p, want) {
			t.Errorf("master prompt lacks %q", want)
		}
	}
	if !strings.Contains(p, "Its lettering, spelled exactly: «wildberries».") {
		t.Error("a completely read element must carry its exact lettering")
	}
	if strings.Contains(p, "UZBEKISTAN") || strings.Contains(p, "…") || strings.Contains(p, "{") {
		t.Error("an element with a logo file carries no transcription; no unfilled placeholders")
	}
	if strings.Contains(p, "Karton") || strings.Contains(p, "4. ") {
		t.Error("the foreign object must not be in the master prompt")
	}
	if !et.Exact || et.Key != "green" || et.Plate.Width != EtalonW || et.Zone.W != et.Zone.H || et.Usage.Output != 1800 {
		t.Fatalf("master: exact=%v key=%s zone=%+v usage=%+v", et.Exact, et.Key, et.Zone, et.Usage)
	}

	// 3. head: one edit with a mask, the zone painted 1:1; the first try is refused over «complexity»
	photo := image.NewRGBA(image.Rect(0, 0, 900, 1200)) // no detectable face → one analysis call, the whole photo is sent
	head, err := svc.Head(ctx, HeadInput{Photo: AssetIn{Mime: "image/jpeg", Data: encodeJPEG(photo, 90)},
		Plate: AssetIn{Mime: "image/png", Data: et.Plate.Data}, Alpha: AssetIn{Mime: "image/png", Data: et.Alpha.Data}, Zone: et.Zone})
	if err != nil {
		t.Fatal(err)
	}
	if head.Status != "done" || head.Image == nil || head.Image.Width != EtalonW || head.Image.Height != EtalonH {
		t.Fatalf("head: %+v", head)
	}
	// refused once (complexity), then generated; the fake face fails the face check → one retry
	if len(edits) != 4 {
		t.Fatalf("%d edit calls, want 4 (master, refused, head, retry)", len(edits))
	}
	if edits[1].fields["complexity"] != "low" || edits[2].fields["complexity"] != "" {
		t.Fatalf("complexity: first %q, after the refusal %q", edits[1].fields["complexity"], edits[2].fields["complexity"])
	}
	h := edits[2]
	// body scope (default): the model paints the whole frame 1:1
	if h.fields["quality"] != "high" || h.fields["output_format"] != "jpeg" || h.images != 2 || h.fields["background"] != "opaque" ||
		h.fields["size"] != itoa(EtalonW)+"x"+itoa(EtalonH) {
		t.Fatalf("head request: %+v images=%d (zone %+v)", h.fields, h.images, et.Zone)
	}
	// the fake master has no arm placeholders: the head-and-neck prompt is used
	if !strings.HasPrefix(h.fields["prompt"], "TASK: PAINT A REAL PERSON'S HEAD AND NECK INTO") || strings.Contains(h.fields["prompt"], "wildberries") {
		t.Fatalf("head prompt: %.80q", h.fields["prompt"])
	}
	mask, err := decodeNRGBA(h.mask)
	if err != nil || mask.Bounds().Dx() != EtalonW || mask.Bounds().Dy() != EtalonH {
		t.Fatalf("mask: %v %v", err, mask.Bounds())
	}
	if head.Usage.Calls != 3 || head.Usage.Output != 3700 || head.Usage.Text != 300 { // analysis + 2 pictures; the refused call costs nothing
		t.Fatalf("head usage: %+v", head.Usage)
	}
	// the fake paints orange everywhere: no face, and the backdrop is not the studio grey
	if len(head.Warnings) != 2 || !strings.Contains(head.Warnings[0], "Yuz zonada") || !strings.Contains(head.Warnings[1], "fonni noto‘g‘ri") {
		t.Fatalf("warnings: %v", head.Warnings)
	}
	// every jersey pixel of the finished picture is the master's pixel
	final, err := decodeRGBA(head.Image.Data)
	if err != nil {
		t.Fatal(err)
	}
	plate, _ := decodeRGBA(et.Plate.Data)
	neckX0, neckX1 := EtalonW/2-EtalonW*7/100-4, EtalonW/2+EtalonW*7/100+4
	changed := 0
	for y := jersey.Min.Y + 3; y < jersey.Max.Y; y++ { // the 2 px outline rim is blended
		for x := jersey.Min.X + 3; x < jersey.Max.X-3; x++ {
			if x >= neckX0 && x <= neckX1 && y < jersey.Min.Y+EtalonH*3/100+6 {
				continue
			}
			if final.RGBAAt(x, y) != plate.RGBAAt(x, y) {
				changed++
			}
		}
	}
	if changed != 0 {
		t.Fatalf("%d jersey pixels differ from the master", changed)
	}
	if c := final.RGBAAt(EtalonW/2, EtalonH*28/100); c.R < 180 || c.B > 120 {
		t.Fatalf("head centre = %v, want the generated pixel", c)
	}

	// 4. free mode: the whole portrait is generated, the approved master is the jersey reference
	n := len(edits)
	dress, err := svc.Dress(ctx, DressInput{Photo: AssetIn{Mime: "image/jpeg", Data: encodeJPEG(photo, 90)},
		Etalon: &AssetIn{Mime: "image/png", Data: et.Plate.Data}, EtalonAlpha: &AssetIn{Mime: "image/png", Data: et.Alpha.Data},
		Team: "XORAZMIY MFC", Player: "Oddiy Odam", Base: pass.Base, Elements: []EtalonElement{
			{ID: 2, Kind: "sponsor", Text: "wildberries", Place: "chest_middle"}, {ID: 3, Kind: "patch", Text: "…EKISTAN …IA SPORT", Place: "sleeve_left"}}})
	if err != nil {
		t.Fatal(err)
	}
	if dress.Status != "done" || dress.Image == nil || dress.Usage.Calls == 0 || len(edits) != n+1 {
		t.Fatalf("dress: status=%s usage=%+v edits=%d", dress.Status, dress.Usage, len(edits)-n)
	}
	d := edits[n]
	dp := d.fields["prompt"]
	if d.images != 2 || d.mask != nil || !strings.Contains(dp, "IMAGE 2 is the approved master of this jersey") ||
		!strings.Contains(dp, "sponsor logo «wildberries» — across the middle of the chest") || !strings.Contains(dp, "sleeve patch — sleeve on the viewer's LEFT") ||
		strings.Contains(dp, "EKISTAN") || strings.Contains(dp, "{forma_tavsifi}") {
		t.Fatalf("dress request: images=%d prompt=%.300q", d.images, dp)
	}
}

func TestJerseyReference(t *testing.T) {
	const w, h = 600, 800
	master, jersey := fakeMaster(w, h, color.RGBA{0x08, 0xF0, 0x10, 0xFF}, true)
	plate, alpha, _, _, err := buildPlate(master, keyByName("green"))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := jerseyReference(encodePNG(plate), &AssetIn{Mime: "image/png", Data: encodePNG(alpha)})
	if err != nil {
		t.Fatal(err)
	}
	img, err := decodeRGBA(ref)
	if err != nil {
		t.Fatal(err)
	}
	if c := img.RGBAAt(w/2, h*15/100); c != studioGrey { // the mannequin's head is gone
		t.Fatalf("placeholder still in the reference: %v", c)
	}
	if p := image.Pt(jersey.Min.X+20, jersey.Min.Y+h/5); img.RGBAAt(p.X, p.Y) != plate.RGBAAt(p.X, p.Y) {
		t.Fatal("the jersey must not change")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
