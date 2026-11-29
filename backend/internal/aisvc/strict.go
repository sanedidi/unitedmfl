package aisvc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/facedet"
	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
)

// Strict kit mode — the kit is never redrawn per player.
//
//  1. Passport: the text model turns the kit photo upright and lists what is
//     printed on it. Anything it cannot read for certain is flagged, and the
//     admin uploads that logo as a file instead of the model guessing.
//  2. Master («etalon»): one studio picture of the kit on a mannequin, made
//     once per team and approved by the admin. Its head is a flat key colour.
//  3. Head: for each person the image model paints only the head and neck
//     into the master's head zone; this service pastes the result back, so
//     every jersey pixel of every photo is the approved master's pixel.

// ---------- 1. passport ----------

// KitElement is one thing printed on (or lying on) the kit.
type KitElement struct {
	ID       int    `json:"id"`
	Kind     string `json:"kind"`     // crest | league | sponsor | patch | brand | number | other
	Text     string `json:"text"`     // as printed; «…» stands for what cannot be read
	Place    string `json:"place"`    // chest_left | chest_center | chest_right | chest_middle | belly | sleeve_left | sleeve_right | collar | other — from the viewer's side
	Readable string `json:"readable"` // yes | partial | no
	CutOff   bool   `json:"cut_off"`  // partly hidden by a fold, the frame or an object
	Foreign  bool   `json:"foreign"`  // lies on the kit but is not printed on it (hang tag, hanger, hand)
	Note     string `json:"note"`
}

// Unclear reports whether the element must not be reproduced from the photo.
func (e KitElement) Unclear() bool { return e.Readable != "yes" || e.CutOff }

// PassportInput asks for the passport of a kit photo.
type PassportInput struct {
	Kit  AssetIn `json:"kit"` // PNG or JPEG
	Team string  `json:"team"`
}

// PassportResult is the kit as the model read it.
type PassportResult struct {
	Rotation      int          `json:"rotation"`          // degrees the photo was turned clockwise
	Upright       *Output      `json:"upright,omitempty"` // the turned photo; nil when it was already upright
	Base          string       `json:"base"`              // fabric: colours, pattern, collar, cuffs
	Elements      []KitElement `json:"elements"`
	Issues        []string     `json:"issues"` // what is wrong with the photo itself
	NumberVisible bool         `json:"number_visible"`
	NumberStyle   string       `json:"number_style"`
	Provider      string       `json:"provider"`
	Model         string       `json:"model"`
	Usage         Usage        `json:"usage"`
	MS            int64        `json:"ms"`
}

var orientSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"jersey", "collar_side"},
	"properties": map[string]any{
		"jersey":      map[string]any{"type": "boolean"},
		"collar_side": map[string]any{"type": "string", "enum": []string{"top", "right", "bottom", "left"}},
	},
}

var kitPlaces = []string{"chest_left", "chest_center", "chest_right", "chest_middle", "belly", "sleeve_left", "sleeve_right", "collar", "other"}

var passportSchema = map[string]any{
	"type": "object", "additionalProperties": false,
	"required": []string{"base", "elements", "issues", "number_visible", "number_style"},
	"properties": map[string]any{
		"base":           map[string]any{"type": "string"},
		"issues":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"number_visible": map[string]any{"type": "boolean"},
		"number_style":   map[string]any{"type": "string"},
		"elements": map[string]any{"type": "array", "items": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []string{"kind", "text", "place", "readable", "cut_off", "foreign", "note"},
			"properties": map[string]any{
				"kind":     map[string]any{"type": "string", "enum": []string{"crest", "league", "sponsor", "patch", "brand", "number", "other"}},
				"text":     map[string]any{"type": "string"},
				"place":    map[string]any{"type": "string", "enum": kitPlaces},
				"readable": map[string]any{"type": "string", "enum": []string{"yes", "partial", "no"}},
				"cut_off":  map[string]any{"type": "boolean"},
				"foreign":  map[string]any{"type": "boolean"},
				"note":     map[string]any{"type": "string"},
			},
		}},
	},
}

// Passport reads the kit photo: orientation first (on a small copy), then the elements.
func (s *Service) Passport(ctx context.Context, in PassportInput) (PassportResult, error) {
	if len(in.Kit.Data) == 0 {
		return PassportResult{}, httpx.Validation(map[string]any{"kit": "Forma rasmi kerak"})
	}
	img, err := decodeRGBA(in.Kit.Data)
	if err != nil {
		return PassportResult{}, httpx.BadRequest(err.Error())
	}
	st, err := s.st.settings(ctx)
	if err != nil {
		return PassportResult{}, err
	}
	order, err := s.order(ctx, st)
	if err != nil {
		return PassportResult{}, err
	}
	start := time.Now()
	ctx, used := withUsage(ctx)
	pr := st.Kit.Prompts.withDefaults()
	small := Ref{Label: "kit", Mime: "image/jpeg", Data: encodeJPEG(fitWithin(img, 512), 82)}
	var lastErr error
	for _, name := range order {
		c, _, err := s.st.credentials(ctx, name)
		if err != nil {
			return PassportResult{}, err
		}
		model := st.TextModel[name]
		res := PassportResult{Provider: name, Model: model, Elements: []KitElement{}, Issues: []string{}}
		raw, err := s.provs[name].Ask(ctx, c, model, pr.OrientSystem, pr.OrientUser, []Ref{small}, "kit_orientation", orientSchema)
		if err == nil {
			var o struct {
				Jersey bool   `json:"jersey"`
				Side   string `json:"collar_side"`
			}
			if json.Unmarshal(raw, &o) != nil {
				err = &ProviderError{Status: 502, Message: "Matn modeli forma yo‘nalishini qaytarmadi"}
			} else if !o.Jersey {
				return PassportResult{}, httpx.Validation(map[string]any{"kit": "Rasmda forma ko‘rinmayapti — formaning old tomonini yuklang"})
			} else {
				res.Rotation = map[string]int{"top": 0, "left": 90, "bottom": 180, "right": 270}[o.Side]
			}
		}
		if err == nil {
			up := img
			if res.Rotation != 0 {
				up = rotateCW(img, res.Rotation)
				b := up.Bounds()
				res.Upright = &Output{Mime: "image/jpeg", Data: encodeJPEG(up, 92), Width: b.Dx(), Height: b.Dy()}
			}
			big := Ref{Label: "kit", Mime: "image/jpeg", Data: encodeJPEG(fitWithin(up, 2048), 90)}
			raw, err = s.provs[name].Ask(ctx, c, model, pr.PassportSystem, fill(pr.PassportUser, map[string]string{"team_name": strings.TrimSpace(in.Team)}), []Ref{big}, "kit_passport", passportSchema)
			if err == nil {
				var p struct {
					Base          string       `json:"base"`
					Elements      []KitElement `json:"elements"`
					Issues        []string     `json:"issues"`
					NumberVisible bool         `json:"number_visible"`
					NumberStyle   string       `json:"number_style"`
				}
				if json.Unmarshal(raw, &p) != nil {
					err = &ProviderError{Status: 502, Message: "Matn modeli forma pasportini qaytarmadi"}
				} else {
					for i := range p.Elements {
						p.Elements[i].ID = i + 1
						p.Elements[i].Text = strings.TrimSpace(p.Elements[i].Text)
					}
					if p.Elements != nil {
						res.Elements = p.Elements
					}
					if p.Issues != nil {
						res.Issues = p.Issues
					}
					res.Base, res.NumberVisible, res.NumberStyle = strings.TrimSpace(p.Base), p.NumberVisible, strings.TrimSpace(p.NumberStyle)
					res.Usage, res.MS = used(), time.Since(start).Milliseconds()
					return res, nil
				}
			}
		}
		lastErr = err
		slog.Warn("kit passport failed", "provider", name, "err", err)
		if ctx.Err() != nil {
			break
		}
	}
	return PassportResult{}, lastErr
}

// ---------- 2. master ----------

// EtalonElement is a passport element the master must show, with its logo file when the admin gave one.
type EtalonElement struct {
	ID    int      `json:"id"`
	Kind  string   `json:"kind"`
	Text  string   `json:"text"`
	Place string   `json:"place"`
	Logo  *AssetIn `json:"logo,omitempty"` // PNG or JPEG
}

// EtalonInput asks for the kit master.
type EtalonInput struct {
	Kit      AssetIn         `json:"kit"` // upright, PNG or JPEG
	Team     string          `json:"team"`
	Base     string          `json:"base"`
	Elements []EtalonElement `json:"elements"`
}

// EtalonResult is the master ready for approval.
type EtalonResult struct {
	Plate    Output `json:"plate"` // PNG: the master with a neutral head silhouette
	Alpha    Output `json:"alpha"` // PNG (grey): where a head may replace master pixels
	Zone     Zone   `json:"zone"`
	Key      string `json:"key"`
	Exact    bool   `json:"exact"` // cut out by the picture's own alpha channel (false: by colour — check the edges)
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Quality  string `json:"quality"`
	Usage    Usage  `json:"usage"`
	MS       int64  `json:"ms"`
}

// EtalonW × EtalonH is the size of every kit master and of every finished portrait.
const (
	EtalonW = 1200
	EtalonH = 1600
)

var placeWords = map[string]string{
	"chest_left": "upper chest, on the viewer's LEFT", "chest_center": "upper chest, in the CENTRE", "chest_right": "upper chest, on the viewer's RIGHT",
	"chest_middle": "across the middle of the chest", "belly": "below the chest, on the belly",
	"sleeve_left": "sleeve on the viewer's LEFT", "sleeve_right": "sleeve on the viewer's RIGHT", "collar": "at the collar", "other": "where Image 1 shows it",
}

var kindWords = map[string]string{"crest": "team crest", "league": "league badge", "sponsor": "sponsor logo", "patch": "sleeve patch", "brand": "manufacturer's mark", "number": "player number", "other": "element"}

func etalonPrompt(in EtalonInput, k keyColor, logoImage map[int]int, pr KitPrompts) string {
	var refs, els []string
	for _, e := range in.Elements {
		if e.Kind == "number" { // numbers differ per player: never on the master
			continue
		}
		kind := kindWords[e.Kind]
		if kind == "" {
			kind = kindWords["other"]
		}
		place := placeWords[e.Place]
		if place == "" {
			place = placeWords["other"]
		}
		vars := map[string]string{"id": strconv.Itoa(e.ID), "kind": kind, "Kind": strings.ToUpper(kind[:1]) + kind[1:], "place": place}
		if n, ok := logoImage[e.ID]; ok {
			vars["image"] = strconv.Itoa(n)
			refs = append(refs, fmt.Sprintf("Image %d is the official artwork of element %d (%s).", n, e.ID, kind))
			els = append(els, fill(pr.ElementFile, vars))
		} else {
			// a complete transcription keeps small lettering spelled right; an
			// incomplete one stays out: «…BEKISTAN» would be copied letter by letter
			vars["lettering"] = ""
			if t := strings.Join(strings.Fields(e.Text), " "); t != "" && !strings.ContainsAny(t, "…?") && !strings.Contains(t, "..") {
				vars["lettering"] = "Its lettering, spelled exactly: «" + t + "»."
			}
			els = append(els, fill(pr.ElementPhoto, vars))
		}
	}
	if len(refs) == 0 {
		refs = append(refs, "No additional artwork images are provided.")
	}
	if len(els) == 0 {
		els = append(els, "The jersey has no logos or printed elements.")
	}
	return fill(pr.Etalon, map[string]string{
		"team_name":               strings.TrimSpace(in.Team),
		"reference_image_mapping": strings.Join(refs, "\n"),
		"chroma_name":             k.Name,
		"chroma_hex":              k.Hex,
		"base_description":        strings.TrimSpace(in.Base),
		"element_instructions":    strings.Join(els, "\n\n"),
	})
}

// Etalon generates the kit master and finds its head zone.
func (s *Service) Etalon(ctx context.Context, in EtalonInput) (EtalonResult, error) {
	if len(in.Kit.Data) == 0 {
		return EtalonResult{}, httpx.Validation(map[string]any{"kit": "Forma rasmi kerak"})
	}
	kit, err := decodeRGBA(in.Kit.Data)
	if err != nil {
		return EtalonResult{}, httpx.BadRequest(err.Error())
	}
	st, err := s.st.settings(ctx)
	if err != nil {
		return EtalonResult{}, err
	}
	order, err := s.order(ctx, st)
	if err != nil {
		return EtalonResult{}, err
	}
	k := pickKey(kit)
	refs := []Ref{{Label: "kit", Mime: "image/jpeg", Data: encodeJPEG(fitWithin(kit, 2048), 92)}}
	logoImage := map[int]int{}
	for _, e := range in.Elements {
		if e.Logo == nil || len(e.Logo.Data) == 0 || len(refs) >= 12 {
			continue
		}
		refs = append(refs, Ref{Label: fmt.Sprintf("logo %d", e.ID), Mime: e.Logo.Mime, Data: e.Logo.Data})
		logoImage[e.ID] = len(refs)
	}
	prompt := etalonPrompt(in, k, logoImage, st.Kit.Prompts.withDefaults())
	start := time.Now()
	ctx, used := withUsage(ctx)
	var lastErr error
	for _, name := range order {
		c, _, err := s.st.credentials(ctx, name)
		if err != nil {
			return EtalonResult{}, err
		}
		model := st.ImageModel[name]
		raw, err := s.provs[name].Images(ctx, c, ImageJob{Model: model, Prompt: prompt, W: EtalonW, H: EtalonH, N: 1,
			Quality: st.Kit.EtalonQuality, Refs: refs, Moderation: st.Moderation, People: st.People, Background: "transparent"})
		if err == nil {
			var master *image.RGBA
			if master, err = decodeRGBA(raw[0]); err == nil {
				master = coverResize(master, EtalonW, EtalonH)
				plate, alpha, zone, exact, perr := buildPlate(master, k)
				if perr != nil {
					return EtalonResult{}, httpx.NewError(422, "no_head_zone", "Etalonda bosh zonasi topilmadi — «Qayta yaratish»ni bosing")
				}
				return EtalonResult{
					Exact: exact,
					Plate: Output{Mime: "image/png", Data: encodePNG(plate), Width: EtalonW, Height: EtalonH},
					Alpha: Output{Mime: "image/png", Data: encodePNG(alpha), Width: EtalonW, Height: EtalonH},
					Zone:  zone, Key: k.Name, Provider: name, Model: model, Quality: openAIQuality(model, st.Kit.EtalonQuality),
					Usage: used(), MS: time.Since(start).Milliseconds(),
				}, nil
			}
		}
		lastErr = err
		slog.Warn("kit etalon failed", "provider", name, "err", err)
		if ctx.Err() != nil {
			break
		}
	}
	return EtalonResult{}, lastErr
}

// ---------- 3. head ----------

// HeadInput is one person to put onto the kit master.
type HeadInput struct {
	Photo AssetIn `json:"photo"` // PNG or JPEG
	Plate AssetIn `json:"plate"` // the approved master (PNG)
	Alpha AssetIn `json:"alpha"` // its head alpha (PNG)
	Zone  Zone    `json:"zone"`
	Hint  string  `json:"hint"` // which person, when the photo has several
}

// HeadResult: status done (image set), multi (several faces, hint needed) or noface.
type HeadResult struct {
	Status   string         `json:"status"`
	Image    *Output        `json:"image,omitempty"`
	Analysis *PhotoAnalysis `json:"analysis,omitempty"`
	Provider string         `json:"provider"`
	Model    string         `json:"model"`
	Usage    Usage          `json:"usage"`
	MS       int64          `json:"ms"`
	Warnings []string       `json:"warnings"`
}

// hasArms reports whether the alpha marks editable pixels well below the head
// zone — the bare-arm placeholders of a master made with the 29.11 prompt.
func hasArms(alpha *image.Gray, z Zone) bool {
	b := alpha.Bounds()
	n := 0
	for y := max(z.Y+z.H, b.Dy()*55/100); y < b.Dy(); y += 4 {
		for x := 0; x < b.Dx(); x += 4 {
			if alpha.GrayAt(x, y).Y == 255 {
				n++
			}
		}
	}
	return n > 200
}

// faceCrop cuts the person out of the photo: head, neck and the top of the shoulders.
func faceCrop(img *image.RGBA, f facedet.Face) *image.RGBA {
	side := f.Size * 27 / 10
	cx, cy := f.X, f.Y+f.Size/5
	return cropRGBA(img, image.Rect(cx-side/2, cy-side/2, cx+side/2, cy+side/2))
}

// faceOK checks that the finished picture has one face of a sensible size in the head zone.
func faceOK(final *image.RGBA, z Zone) bool {
	faces, err := facedet.Detect(cropRGBA(final, z.rect()))
	if err != nil || len(faces) == 0 {
		return false
	}
	f := faces[0]
	if z.Face > 0 && (f.Size*100 < z.Face*50 || f.Size*100 > z.Face*190) {
		return false
	}
	return f.X > z.W/5 && f.X < z.W*4/5
}

// Head paints one person's head onto the approved kit master.
func (s *Service) Head(ctx context.Context, in HeadInput) (HeadResult, error) {
	if len(in.Photo.Data) == 0 || len(in.Plate.Data) == 0 || len(in.Alpha.Data) == 0 {
		return HeadResult{}, httpx.Validation(map[string]any{"photo": "Rasm va tasdiqlangan etalon kerak"})
	}
	photo, err := decodeRGBA(in.Photo.Data)
	if err != nil {
		return HeadResult{}, httpx.BadRequest("O‘yinchi rasmi: " + err.Error())
	}
	plate, err := decodeRGBA(in.Plate.Data)
	if err != nil {
		return HeadResult{}, httpx.BadRequest("Etalon: " + err.Error())
	}
	alphaImg, _, err := image.Decode(bytes.NewReader(in.Alpha.Data))
	if err != nil {
		return HeadResult{}, httpx.BadRequest("etalon maskasini o‘qib bo‘lmadi")
	}
	alpha := toGray(alphaImg)
	z := in.Zone
	if z.W < 64 || z.H < 64 || !z.rect().In(plate.Bounds()) || alpha.Bounds() != plate.Bounds() {
		return HeadResult{}, httpx.BadRequest("etalon zonasi noto‘g‘ri — etalonni qayta yarating")
	}
	st, err := s.st.settings(ctx)
	if err != nil {
		return HeadResult{}, err
	}
	order, err := s.order(ctx, st)
	if err != nil {
		return HeadResult{}, err
	}
	k := st.Kit
	res := HeadResult{Warnings: []string{}}
	start := time.Now()
	ctx, used := withUsage(ctx)
	hint := strings.TrimSpace(in.Hint)

	// who is in the photo — found on the server, no tokens
	faces, _ := facedet.Detect(photo)
	a := &PhotoAnalysis{People: len(faces), FaceVisible: len(faces) > 0, Framing: "half", Front: true, Studio: true, HeadShoulders: true}
	pr := k.Prompts.withDefaults()
	if len(faces) == 0 && k.Analyze { // posters and unusual shots: ask the text model once
		if ai, aerr := s.analyzeWith(ctx, st, order, AssetIn{Mime: "image/jpeg", Data: encodeJPEG(fitWithin(photo, 768), 85)}, pr.AnalyzeSystem, pr.AnalyzeUser, identitySchema); aerr == nil {
			ai.Front, ai.Studio, ai.HeadShoulders = true, true, true
			a = ai
			if a.Suitable != nil && !*a.Suitable {
				res.Warnings = append(res.Warnings, "AI: rasm yuzni aniq qayta yaratish uchun yetarli emas — "+a.Notes)
			}
		} else {
			res.Warnings = append(res.Warnings, "Rasm tahlili bajarilmadi: "+aerr.Error())
			a.People, a.FaceVisible = 1, true
		}
	}
	res.Analysis = a
	switch {
	case a.People == 0 || !a.FaceVisible:
		res.Status, res.Usage, res.MS = "noface", used(), time.Since(start).Milliseconds()
		return res, nil
	case a.People > 1 && hint == "":
		res.Status, res.Usage, res.MS = "multi", used(), time.Since(start).Milliseconds()
		return res, nil
	}
	person := fitWithin(photo, 1024)
	if len(faces) == 1 && k.Shrink {
		person = fitWithin(faceCrop(photo, faces[0]), 768)
	}
	// anatomy: the whole frame is sent, the mask is the master's own placeholders
	// (head and neck with room for hair, arms when the master has them);
	// frame: everything but the jersey is editable; head: the square around the head
	full, tone := k.Scope != "head", true
	paint, palpha, src, prompt := Zone{W: plate.Bounds().Dx(), H: plate.Bounds().Dy()}, alpha, plate, pr.Player
	switch k.Scope {
	case "head":
		paint, prompt = z, pr.PlayerHead
	case "frame":
		if ba, t, ok := bodyAlpha(plate, alpha); ok {
			palpha, src, tone = ba, t, false
		} else {
			res.Warnings = append(res.Warnings, "Etalon foni tekis emas — faqat etalondagi bosh va qo‘llar zonasi chizildi")
		}
	}
	if !hasArms(alpha, z) && k.Scope != "frame" {
		prompt = pr.PlayerHead // older masters have no arm placeholders: nothing to paint there
	}
	if hint != "" && len(faces) != 1 {
		prompt += "\n\n" + fill(pr.PlayerMulti, map[string]string{"admin_person_description": hint})
	}
	complexity := k.Complexity
	if complexity == "auto" {
		complexity = ""
	}
	var lastErr error
	for _, name := range order {
		c, _, err := s.st.credentials(ctx, name)
		if err != nil {
			return HeadResult{}, err
		}
		model := st.ImageModel[name]
		old := name != "openai" || strings.HasPrefix(model, "gpt-image-1") || strings.HasPrefix(model, "chatgpt-image")
		var w, h int
		switch {
		case full && old:
			w, h = 1024, 1536
		case full: // GPT Image 2+ paints the frame 1:1 (sides are multiples of 16)
			w, h = paint.W/16*16, paint.H/16*16
		case old:
			w, h = 1024, 1024
		default:
			w = min(z.W, 1024) / 16 * 16
			h = w
		}
		tmpl := cropRGBA(src, paint.rect())
		if w != paint.W || h != paint.H {
			tmpl = stretch(tmpl, w, h)
		}
		// opaque: with «auto» the model may leave the editable area transparent, which a JPEG shows as black
		job := ImageJob{Model: model, Prompt: prompt, W: w, H: h, N: 1, Quality: k.HeadQuality, Complexity: complexity, OutputFormat: "jpeg", Background: "opaque",
			Moderation: st.Moderation, People: st.People, Mask: maskRect(palpha, paint, w, h),
			Refs: []Ref{{Label: "template", Mime: "image/png", Data: encodePNG(tmpl)}, {Label: "person", Mime: "image/jpeg", Data: encodeJPEG(person, 92)}}}
		var final *image.RGBA
		for attempt := 0; attempt <= k.Retry; attempt++ {
			var raw [][]byte
			if raw, err = s.provs[name].Images(ctx, c, job); err != nil {
				break
			}
			var gen *image.RGBA
			if gen, err = decodeRGBA(raw[0]); err != nil {
				err = fmt.Errorf("model javobi: %w", err)
				break
			}
			if gen.Bounds().Dx() != paint.W || gen.Bounds().Dy() != paint.H {
				gen = stretch(gen, paint.W, paint.H)
			}
			final = composite(plate, palpha, paint, gen, tone)
			face, bg := faceOK(final, z), !tone || backdropOK(plate, palpha, paint, gen)
			if face && bg {
				break
			}
			if attempt == k.Retry {
				if !face {
					res.Warnings = append(res.Warnings, "Yuz zonada aniqlanmadi — rasmni tekshiring")
				}
				if !bg {
					res.Warnings = append(res.Warnings, "Model fonni noto‘g‘ri chizdi (qora yoki boshqa rang) — rasmni qayta yarating")
				}
			}
		}
		if err == nil && final != nil {
			out, ferr := encodeOut(final, st.FileFormat, st.Compression, s.cwebp)
			if ferr != nil {
				return HeadResult{}, ferr
			}
			if st.FileFormat == "webp" && out.Mime != "image/webp" {
				res.Warnings = append(res.Warnings, "WebP kodlovchi topilmadi — JPEG saqlandi")
			}
			res.Status, res.Image, res.Provider, res.Model = "done", &out, name, model
			res.Usage, res.MS = used(), time.Since(start).Milliseconds()
			return res, nil
		}
		lastErr = err
		slog.Warn("kit head failed", "provider", name, "err", err)
		if ctx.Err() != nil {
			break
		}
	}
	return HeadResult{}, lastErr
}

func toGray(img image.Image) *image.Gray {
	if g, ok := img.(*image.Gray); ok && g.Bounds().Min == (image.Point{}) {
		return g
	}
	b := img.Bounds()
	g := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			g.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return g
}
