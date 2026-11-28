package aisvc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"log/slog"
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

const orientSystem = `You look at a photo that should show a football jersey (shirt) lying flat, hanging or worn.
jersey — true if the picture shows a jersey or shirt.
collar_side — on which side of the IMAGE the collar (neck opening) of the jersey is: top, right, bottom or left. A jersey photographed upright has its collar at the top. Use the direction of the printed text as a second cue: on an upright jersey the sponsor text reads left to right.`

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

const passportSystem = `You inspect a photo of a football jersey so that it can later be reproduced with NO changes. The photo is upright (collar at the top). Be strict: when you are not sure, say so — never guess.

base — one or two sentences: base colours, fabric pattern, collar and sleeve cuffs.

elements — every separate thing on the FRONT of the jersey and on the sleeves: team crest, league badge, each sponsor logo or word, sleeve patches, the manufacturer's mark, a player number. One element per logo. Order: top to bottom, left to right. For each:
- kind: crest (team emblem), league (league or competition badge), sponsor, patch (sleeve patch), brand (kit manufacturer's mark printed or stitched on the jersey), number, other.
- text: the text exactly as printed, same letter case and spelling. Write only letters you can actually see. Put … where letters are hidden or illegible. Empty for a picture-only logo. For a number write only "number", never its digits.
- place: chest_left, chest_center, chest_right (small logos in the row across the upper chest), chest_middle (large print across the chest), belly, sleeve_left, sleeve_right, collar, other. LEFT and RIGHT are from the VIEWER's side, as they appear in the image.
- readable: yes — every letter and the whole shape are sharp and complete; partial — you can make out most of it but some letters or parts are uncertain; no — it cannot be read or recognised.
- cut_off: true if any part of the element is hidden by a fold, by the edge of the image or by an object lying on it.
- foreign: true for something that lies on the jersey but is not part of it: a cardboard hang tag, a price label, a hanger, a hand, a belt. Such things are listed too (kind other or brand) so the admin can confirm they must be left out.
- note: one short sentence in Uzbek (Latin script) for the admin, e.g. what is hidden. Empty if nothing to add.

issues — short sentences in Uzbek (Latin script) about the photo itself that reduce accuracy: sleeves folded, strong wrinkles, dark or busy background, glare, blur, low resolution, the jersey not fully in the frame. Empty array if the photo is good.

number_visible — true if a player number is printed on the FRONT. number_style — its font, colours and position without the digits; empty otherwise.`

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
	small := Ref{Label: "kit", Mime: "image/jpeg", Data: encodeJPEG(fitWithin(img, 512), 82)}
	var lastErr error
	for _, name := range order {
		c, _, err := s.st.credentials(ctx, name)
		if err != nil {
			return PassportResult{}, err
		}
		model := st.TextModel[name]
		res := PassportResult{Provider: name, Model: model, Elements: []KitElement{}, Issues: []string{}}
		raw, err := s.provs[name].Ask(ctx, c, model, orientSystem, "Where is the collar?", []Ref{small}, "kit_orientation", orientSchema)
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
			raw, err = s.provs[name].Ask(ctx, c, model, passportSystem, fmt.Sprintf("Team: %s. Inspect the jersey.", strings.TrimSpace(in.Team)), []Ref{big}, "kit_passport", passportSchema)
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

func etalonPrompt(in EtalonInput, k keyColor, logoImage map[int]int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Image 1 is a photo of the football jersey of %s lying flat.", strings.TrimSpace(in.Team))
	for _, e := range in.Elements {
		if n, ok := logoImage[e.ID]; ok {
			fmt.Fprintf(&b, " Image %d is the exact artwork of element %d.", n, e.ID)
		}
	}
	fmt.Fprintf(&b, `

Create a photorealistic studio photo of this exact jersey worn by a mannequin. Front view, straight on: shoulders square and level, arms down at the sides. Vertical 3:4 chest-up framing: the top of the mannequin's head about 6%% below the top edge, the picture ends at mid-torso below the chest logos, both sleeves with their patches inside the frame.

The mannequin's head and neck are ONE solid flat pure %s (%s) silhouette: no face, no features, no shading, no outline. The neck comes out of the collar naturally. No hands and no other skin anywhere.

Background: fully transparent (if transparency is not possible: plain seamless light grey #D3D3D6). Soft even frontal studio light, no coloured light, no shadow on the background.

The jersey must be an exact copy of Image 1`, k.Name, k.Hex)
	if base := strings.TrimSpace(in.Base); base != "" {
		fmt.Fprintf(&b, " (%s)", base)
	}
	b.WriteString(": same fabric pattern, colours, collar and cuffs. It shows exactly these elements and nothing else (left and right are the viewer's):\n")
	for _, e := range in.Elements {
		kind := kindWords[e.Kind]
		if kind == "" {
			kind = kindWords["other"]
		}
		place := placeWords[e.Place]
		if place == "" {
			place = placeWords["other"]
		}
		fmt.Fprintf(&b, "%d. %s", e.ID, kind)
		if e.Text != "" && e.Kind != "number" {
			fmt.Fprintf(&b, " «%s»", e.Text)
		}
		fmt.Fprintf(&b, " — %s", place)
		if n, ok := logoImage[e.ID]; ok {
			fmt.Fprintf(&b, "; copy it precisely from Image %d", n)
		}
		b.WriteString(".\n")
	}
	fmt.Fprintf(&b, `
Spell every text exactly as written above, letter by letter. Keep each element's size, colours and position relative to the others as in Image 1. Do not add anything that is not in the list: no manufacturer marks, no hang tags, no player numbers, no extra badges or text. Do not use %s anywhere except the head and neck silhouette.`, k.Name)
	return b.String()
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
	prompt := etalonPrompt(in, k, logoImage)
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

const headPrompt = `Image 1 is a studio portrait template: a football jersey on a mannequin whose head and neck are a plain grey silhouette. Image 2 is a reference photo of a person.
Replace the grey silhouette with the head and neck of the person from Image 2: identical face, hair, facial hair, skin tone and age; natural expression; no retouching or beautifying.
Head upright, facing the camera straight on, eyes into the lens, centred on the silhouette and about its size; the neck continues naturally into the collar.
Soft even frontal studio light; keep the plain background of Image 1.
Paint only inside the masked area. Do not change the jersey, its logos or anything else. Photorealistic photo.`

const bodyPrompt = `Image 1 is a studio photo template: a football jersey on an invisible body against a plain light grey background. Image 2 is a reference photo of a real person.
Turn Image 1 into a natural chest-up photo of the person from Image 2 wearing this jersey, like an official team roster photo taken in a studio:
- head and face exactly as in Image 2: identical facial features, hair, facial hair, skin tone and age; natural skin texture; no retouching, no beautifying;
- the neck comes out of the collar with natural width and shape (throat, collarbone line); the head is life-size and in natural proportion to these shoulders;
- both bare arms come out of the sleeves and hang relaxed along the body, same skin tone as the face;
- head upright, facing the camera, eyes into the lens, calm natural expression;
- one consistent soft frontal studio light on the face, neck, arms and jersey — the face must not look pasted in;
- keep the plain light grey background of Image 1.
Paint only the masked area. The jersey, its fabric pattern and every logo stay exactly as in Image 1. Photorealistic photograph.`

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
	if len(faces) == 0 && k.Analyze { // posters and unusual shots: ask the text model once
		if ai, aerr := s.analyze(ctx, st, order, AssetIn{Mime: "image/jpeg", Data: encodeJPEG(fitWithin(photo, 768), 85)}); aerr == nil {
			ai.Front, ai.Studio, ai.HeadShoulders = true, true, true
			a = ai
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
	// body: the model paints head, neck, arms and backdrop over the whole frame;
	// head: only the square around the head (earlier behaviour)
	body := k.Scope != "head"
	paint, palpha, src, prompt := z, alpha, plate, headPrompt
	if body {
		if ba, t, ok := bodyAlpha(plate, alpha); ok {
			palpha, paint, src, prompt = ba, Zone{W: plate.Bounds().Dx(), H: plate.Bounds().Dy()}, t, bodyPrompt
		} else {
			body = false
			res.Warnings = append(res.Warnings, "Etalon foni tekis emas — faqat bosh zonasi chizildi")
		}
	}
	if hint != "" && len(faces) != 1 {
		prompt += "\nSeveral people are in Image 2: use ONLY the person described as: " + hint + "."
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
		case body && old:
			w, h = 1024, 1536
		case body: // GPT Image 2+ paints the frame 1:1 (sides are multiples of 16)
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
		job := ImageJob{Model: model, Prompt: prompt, W: w, H: h, N: 1, Quality: k.HeadQuality, Complexity: complexity, OutputFormat: "jpeg",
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
			final = composite(plate, palpha, paint, gen)
			if faceOK(final, z) {
				break
			}
			if attempt == k.Retry {
				res.Warnings = append(res.Warnings, "Yuz zonada aniqlanmadi — rasmni tekshiring")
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
