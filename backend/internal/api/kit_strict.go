package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
)

// Strict kit mode (AI-servis → Forma kiyintirish → «Qat‘iy»): the kit is never
// redrawn per player. Three steps, the first two once per team:
//
//	passport — the AI lists what is printed on the kit; what it cannot read
//	           for certain it does not guess: the admin uploads that logo;
//	master   — one studio picture of the kit («etalon»), approved by the admin;
//	head     — per person the AI paints only the head onto the master.

type kitElement struct {
	ID       int    `json:"id"`
	Kind     string `json:"kind"`
	Text     string `json:"text"`
	Place    string `json:"place"`
	Readable string `json:"readable"`
	CutOff   bool   `json:"cut_off"`
	Foreign  bool   `json:"foreign"`
	Note     string `json:"note"`
	LogoURL  string `json:"logo_url"` // the file the admin uploaded for this element
	Decision string `json:"decision"` // foreign objects: "" (not answered) | remove | keep
}

// onKit: the element belongs on the master.
func (e kitElement) onKit() bool { return !e.Foreign || e.Decision == "keep" }

// needsFile: the photo does not show it well enough and no file was given yet.
func (e kitElement) needsFile() bool {
	return e.onKit() && (e.Readable != "yes" || e.CutOff) && e.LogoURL == "" && e.Kind != "number"
}

// needsAnswer: something lies on the kit and the admin has not said whether it belongs to it.
func (e kitElement) needsAnswer() bool { return e.Foreign && e.Decision == "" }

type kitPassport struct {
	Rotation      int          `json:"rotation"`
	Base          string       `json:"base"`
	Elements      []kitElement `json:"elements"`
	Issues        []string     `json:"issues"`
	NumberVisible bool         `json:"number_visible"`
	NumberStyle   string       `json:"number_style"`
	Model         string       `json:"model"`
	At            time.Time    `json:"at"`
}

func (p *kitPassport) open() (files, answers int) {
	for _, e := range p.Elements {
		if e.needsFile() {
			files++
		}
		if e.needsAnswer() {
			answers++
		}
	}
	return
}

type aiUsage struct {
	Calls  int `json:"calls"`
	Input  int `json:"input_tokens"`
	Output int `json:"output_tokens"`
	Total  int `json:"total_tokens"`
	Text   int `json:"text_tokens"`
	Image  int `json:"image_tokens"`
}

func (u *aiUsage) add(v aiUsage) {
	u.Calls, u.Input, u.Output, u.Total, u.Text, u.Image = u.Calls+v.Calls, u.Input+v.Input, u.Output+v.Output, u.Total+v.Total, u.Text+v.Text, u.Image+v.Image
}

// teamUsageAdd adds tokens to the team's passport + master total.
func (s *Server) teamUsageAdd(ctx context.Context, team int64, u aiUsage) {
	if u.Calls == 0 {
		return
	}
	var raw []byte
	_ = s.DB.QueryRowContext(ctx, `SELECT kit_usage FROM teams WHERE id=$1`, team).Scan(&raw)
	var cur aiUsage
	_ = json.Unmarshal(raw, &cur)
	cur.add(u)
	b, _ := json.Marshal(cur)
	_, _ = s.DB.ExecContext(ctx, `UPDATE teams SET kit_usage=$2 WHERE id=$1`, team, b)
}

// assetAs reads a picture and converts it to JPEG ("jpg") or PNG ("png"), at
// most maxSide px on the long side. The AI service decodes only these two;
// uploads are stored as WebP, so libvips does the conversion (and the shrink
// that keeps the image tokens low).
func (s *Server) assetAs(ctx context.Context, url, label string, maxSide int, ext string) (aiAssetData, error) {
	data, err := s.readAsset(ctx, aiAsset{Kind: "url", URL: url, Label: label})
	if err != nil {
		return aiAssetData{}, fmt.Errorf("«%s»: %w", label, err)
	}
	mime := map[string]string{"jpg": "image/jpeg", "png": "image/png"}[ext]
	tmp, err := os.CreateTemp(s.imagesDir(), tmpUpPrefix+"*")
	if err != nil {
		return aiAssetData{}, err
	}
	src := tmp.Name()
	dst := src + "." + ext
	defer os.Remove(src)
	defer os.Remove(dst)
	_, err = tmp.Write(data)
	tmp.Close()
	if err != nil {
		return aiAssetData{}, err
	}
	opts := ""
	if ext == "jpg" {
		opts = "[Q=92,strip]"
	}
	c, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(c, "vipsthumbnail", src, "--size", fmt.Sprintf("%dx%d>", maxSide, maxSide), "-o", dst+opts).CombinedOutput()
	if err == nil {
		if b, rerr := os.ReadFile(dst); rerr == nil && len(b) > 0 {
			return aiAssetData{Label: label, Mime: mime, Data: b}, nil
		}
	}
	// no libvips (dev machine): PNG and JPEG can go as they are
	if kind := photoKind(data[:min(len(data), 512)]); kind == "jpg" || kind == "png" {
		return aiAssetData{Label: label, Mime: map[string]string{"jpg": "image/jpeg", "png": "image/png"}[kind], Data: data}, nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return aiAssetData{}, fmt.Errorf("«%s»: serverda libvips yo‘q — rasmni JPG yoki PNG qilib yuklang", label)
	}
	return aiAssetData{}, fmt.Errorf("«%s» ni o‘qib bo‘lmadi: %s", label, strings.TrimSpace(string(out)))
}

// saveRaw stores bytes as they are (no WebP conversion): the master and its alpha must stay lossless.
func (s *Server) saveRaw(data []byte, prefix, ext string) (string, error) {
	name := prefix + randomName(ext)
	if err := os.WriteFile(filepath.Join(s.imagesDir(), name), data, 0o644); err != nil {
		return "", err
	}
	return s.Cfg.PublicBaseURL + "/uploads/images/" + name, nil
}

var errLeagueKit = httpx.NewError(http.StatusConflict, "league_kit", "Jamoa liga formasida — etalon avtomatik yig‘iladi. O‘z formasini yuklang yoki AI-servis → Liga formasi")

// kitIsLeague: the team's master comes from the league kit and is not edited here.
func (s *Server) kitIsLeague(ctx context.Context, team int64) bool {
	var league bool
	_ = s.DB.QueryRowContext(ctx, `SELECT kit_league AND kit_url='' FROM teams WHERE id=$1`, team).Scan(&league)
	return league
}

// kitResetStrict forgets passport and master: they belong to the previous kit photo.
func (s *Server) kitResetStrict(ctx context.Context, team int64) {
	_, _ = s.DB.ExecContext(ctx, `UPDATE teams SET kit_upright_url='', kit_passport=NULL, kit_passport_status='', kit_passport_error='', kit_league=false,
		kit_etalon_url='', kit_etalon_alpha_url='', kit_etalon_zone=NULL, kit_etalon_status='', kit_etalon_error='', kit_etalon_meta=NULL WHERE id=$1`, team)
}

func (s *Server) loadPassport(ctx context.Context, team int64) (name, kit, upright string, p *kitPassport, err error) {
	var raw []byte
	err = s.DB.QueryRowContext(ctx, `SELECT name, kit_url, kit_upright_url, kit_passport FROM teams WHERE id=$1`, team).Scan(&name, &kit, &upright, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", nil, httpx.ErrNotFound
	}
	if err != nil {
		return
	}
	if len(raw) > 0 {
		p = &kitPassport{}
		if json.Unmarshal(raw, p) != nil {
			p = nil
		}
	}
	return
}

// kitPassportBuild asks the AI service for the kit passport and stores it.
// A new passport makes any earlier master obsolete.
func (s *Server) kitPassportBuild(ctx context.Context, team int64) error {
	name, kit, _, _, err := s.loadPassport(ctx, team)
	if err != nil {
		return err
	}
	if kit == "" {
		return httpx.Validation(map[string]any{"kit_url": "Avval forma rasmini yuklang va saqlang"})
	}
	fail := func(e error) error {
		msg := e.Error()
		var he *httpx.Error
		if errors.As(e, &he) {
			msg = he.Message
		}
		_, _ = s.DB.ExecContext(context.Background(), `UPDATE teams SET kit_passport_status='error', kit_passport_error=$2 WHERE id=$1 AND kit_url=$3`, team, msg, kit)
		return e
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE teams SET kit_passport_status='running', kit_passport_error='' WHERE id=$1`, team)
	asset, err := s.assetAs(ctx, kit, "forma", 2560, "jpg")
	if err != nil {
		return fail(httpx.BadRequest(err.Error()))
	}
	raw, err := s.aiCall(ctx, http.MethodPost, "/v1/kit/passport", map[string]any{"kit": asset, "team": name})
	if err != nil {
		return fail(err)
	}
	var res struct {
		kitPassport
		Upright *aiImagesImage `json:"upright"`
		Usage   aiUsage        `json:"usage"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return fail(errors.New("AI-servis javobi noto‘g‘ri"))
	}
	upright := ""
	if res.Upright != nil && len(res.Upright.Data) > 0 {
		if upright, err = s.saveAIImage(res.Upright.Mime, res.Upright.Data); err != nil {
			return fail(errors.New("to‘g‘rilangan rasmni saqlab bo‘lmadi"))
		}
	}
	p := res.kitPassport
	p.At = time.Now()
	if p.Elements == nil {
		p.Elements = []kitElement{}
	}
	if p.Issues == nil {
		p.Issues = []string{}
	}
	b, _ := json.Marshal(p)
	// the kit may have been replaced while the AI was reading it: then this passport is dropped
	_, err = s.DB.ExecContext(ctx, `UPDATE teams SET kit_passport=$2, kit_upright_url=$3, kit_passport_status='ready', kit_passport_error='',
		kit_has_number=$5, kit_number_style=$6,
		kit_etalon_url='', kit_etalon_alpha_url='', kit_etalon_zone=NULL, kit_etalon_status='', kit_etalon_error='', kit_etalon_meta=NULL, updated_at=now()
		WHERE id=$1 AND kit_url=$4`, team, b, upright, kit, p.NumberVisible, p.NumberStyle)
	s.teamUsageAdd(ctx, team, res.Usage)
	return err
}

// kitEtalonRun generates the master (several minutes at the highest quality); runs in the background.
func (s *Server) kitEtalonRun(team int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	fail := func(msg string) {
		_, _ = s.DB.ExecContext(context.Background(), `UPDATE teams SET kit_etalon_status='error', kit_etalon_error=$2 WHERE id=$1 AND kit_etalon_status='running'`, team, msg)
	}
	name, kit, upright, p, err := s.loadPassport(ctx, team)
	if err != nil || p == nil {
		fail("Forma pasporti topilmadi")
		return
	}
	src := kit
	if upright != "" {
		src = upright
	}
	asset, err := s.assetAs(ctx, src, "forma", 2048, "jpg")
	if err != nil {
		fail(err.Error())
		return
	}
	type el struct {
		ID    int          `json:"id"`
		Kind  string       `json:"kind"`
		Text  string       `json:"text"`
		Place string       `json:"place"`
		Logo  *aiAssetData `json:"logo,omitempty"`
	}
	var els []el
	for _, e := range p.Elements {
		if !e.onKit() || e.Kind == "number" {
			continue
		}
		x := el{ID: e.ID, Kind: e.Kind, Text: e.Text, Place: e.Place}
		if e.LogoURL != "" {
			logo, lerr := s.assetAs(ctx, e.LogoURL, fmt.Sprintf("logotip %d", e.ID), 1024, "png")
			if lerr != nil {
				fail(lerr.Error())
				return
			}
			x.Logo = &logo
		}
		els = append(els, x)
	}
	raw, err := s.aiCall(ctx, http.MethodPost, "/v1/kit/etalon", map[string]any{"kit": asset, "team": name, "base": p.Base, "elements": els})
	if err != nil {
		var he *httpx.Error
		if errors.As(err, &he) {
			fail(he.Message)
		} else if errors.Is(err, context.DeadlineExceeded) {
			fail("Vaqt tugadi — qayta urinib ko‘ring")
		} else {
			fail(err.Error())
		}
		return
	}
	var res struct {
		Plate    aiImagesImage   `json:"plate"`
		Alpha    aiImagesImage   `json:"alpha"`
		Zone     json.RawMessage `json:"zone"`
		Exact    bool            `json:"exact"`
		Provider string          `json:"provider"`
		Model    string          `json:"model"`
		Quality  string          `json:"quality"`
		Usage    aiUsage         `json:"usage"`
		MS       int64           `json:"ms"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || len(res.Plate.Data) == 0 || len(res.Alpha.Data) == 0 {
		fail("AI-servis javobi noto‘g‘ri")
		return
	}
	plateURL, err1 := s.saveRaw(res.Plate.Data, "etalon-", ".png")
	alphaURL, err2 := s.saveRaw(res.Alpha.Data, "etalon-a-", ".png")
	if err1 != nil || err2 != nil {
		fail("Etalonni saqlab bo‘lmadi")
		return
	}
	meta, _ := json.Marshal(map[string]any{"model": res.Model, "quality": res.Quality, "exact": res.Exact, "ms": res.MS, "usage": res.Usage, "created_at": time.Now()})
	_, err = s.DB.ExecContext(ctx, `UPDATE teams SET kit_etalon_url=$2, kit_etalon_alpha_url=$3, kit_etalon_zone=$4, kit_etalon_status='draft', kit_etalon_error='', kit_etalon_meta=$5, updated_at=now()
		WHERE id=$1 AND kit_etalon_status='running' AND kit_url=$6`, team, plateURL, alphaURL, []byte(res.Zone), meta, kit)
	if err != nil {
		slog.Warn("kit etalon save failed", "team", team, "err", err)
	}
	s.teamUsageAdd(ctx, team, res.Usage)
}

// kitProcessStrict paints one person's head onto the team's approved master.
func (s *Server) kitProcessStrict(ctx context.Context, j kitJob) kitResult {
	if j.etalonStatus != "approved" || j.etalonURL == "" || j.etalonAlpha == "" {
		return kitResult{status: "error", errMsg: "Etalon tasdiqlanmagan — jamoa sahifasida forma etalonini tasdiqlang"}
	}
	photo, err := s.assetAs(ctx, j.photo, "rasm", 1600, "jpg")
	if err != nil {
		return kitResult{status: "error", errMsg: "Rasmni o‘qib bo‘lmadi: " + err.Error()}
	}
	assets, warnings := s.loadAssets(ctx, []aiAsset{{Kind: "url", URL: j.etalonURL, Label: "etalon"}, {Kind: "url", URL: j.etalonAlpha, Label: "etalon maskasi"}})
	if len(assets) != 2 {
		return kitResult{status: "error", errMsg: "Etalonni o‘qib bo‘lmadi: " + strings.Join(warnings, "; ")}
	}
	raw, err := s.aiCall(ctx, http.MethodPost, "/v1/kit/head", map[string]any{"photo": photo, "plate": assets[0], "alpha": assets[1], "zone": json.RawMessage(j.etalonZone), "hint": j.hint})
	if err != nil {
		var he *httpx.Error
		if errors.As(err, &he) {
			return kitResult{status: "error", errMsg: he.Message}
		}
		return kitResult{status: "error", errMsg: err.Error()}
	}
	var res struct {
		Status   string          `json:"status"`
		Image    *aiImagesImage  `json:"image"`
		Analysis json.RawMessage `json:"analysis"`
		Model    string          `json:"model"`
		Usage    json.RawMessage `json:"usage"`
		Warnings []string        `json:"warnings"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return kitResult{status: "error", errMsg: "AI-servis javobi noto‘g‘ri"}
	}
	out := kitResult{analysis: res.Analysis, usage: res.Usage}
	switch res.Status {
	case "multi":
		out.status, out.errMsg = "multi", "Rasmda bir nechta odam — kim ekanini belgilang"
		return out
	case "noface":
		out.status, out.errMsg = "error", "Yuz ko‘rinmaydi yoki juda kichik — boshqa rasm yuklang"
		return out
	}
	if res.Image == nil || len(res.Image.Data) == 0 {
		out.status, out.errMsg = "error", "AI-servis rasm qaytarmadi"
		return out
	}
	u, err := s.saveAIImage(res.Image.Mime, res.Image.Data)
	if err != nil {
		out.status, out.errMsg = "error", "Rasmni saqlab bo‘lmadi"
		return out
	}
	out.status, out.url, out.model, out.src = "review", u, res.Model, kitSrc(j.etalonURL, j.photo, "v2")
	if len(res.Warnings) > 0 { // shown as the badge tooltip; the picture still goes to review
		out.errMsg = strings.Join(res.Warnings, "; ")
	}
	return out
}

// kitSrc identifies what a picture was made from: the master, the original photo
// and the step that made it (kitSettings.srcTag). Pictures from another master,
// photo or mode count as outdated and are made again.
func kitSrc(etalon, photo, tag string) string { return etalon + "|" + photo + "|" + tag }

// ---------- HTTP ----------

func (s *Server) mountKitStrict(r chi.Router) {
	r.Post("/teams/{id}/kit/passport", s.kitPassportHandler)
	r.Patch("/teams/{id}/kit/passport/{el}", s.kitElementHandler)
	r.Post("/teams/{id}/kit/etalon", s.kitEtalonAction("start"))
	r.Post("/teams/{id}/kit/etalon/approve", s.kitEtalonAction("approve"))
	r.Post("/teams/{id}/kit/etalon/discard", s.kitEtalonAction("discard"))
	r.Post("/teams/{id}/kit/test", s.kitTestHandler)
}

func (s *Server) kitPassportHandler(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if s.kitIsLeague(r.Context(), id) {
		httpx.Fail(w, r, errLeagueKit)
		return
	}
	if s.Cfg.AIServiceURL == "" {
		httpx.Fail(w, r, errAIOff)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
	defer cancel()
	s.kit.cancel(s.kitStopTeam(ctx, id)) // people queued against the old master wait for the new one
	if err := s.kitPassportBuild(ctx, id); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.audit(r, "kit_passport", "team", id, nil)
	s.kitTeamView(w, r)
}

// kitElementHandler: the admin gives a logo file, answers «is this part of the kit?» or corrects the text.
func (s *Server) kitElementHandler(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if s.kitIsLeague(r.Context(), id) {
		httpx.Fail(w, r, errLeagueKit)
		return
	}
	el, err := idParam(r, "el")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var in struct {
		LogoURL  *string `json:"logo_url"`
		Decision *string `json:"decision"`
		Text     *string `json:"text"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	_, _, _, p, err := s.loadPassport(r.Context(), id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if p == nil {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "no_passport", "Avval forma pasportini tuzing"))
		return
	}
	found := false
	for i := range p.Elements {
		e := &p.Elements[i]
		if int64(e.ID) != el {
			continue
		}
		found = true
		if in.LogoURL != nil {
			u := strings.TrimSpace(*in.LogoURL)
			if u != "" && !strings.HasPrefix(strings.TrimPrefix(u, s.Cfg.PublicBaseURL), "/uploads/") {
				httpx.Fail(w, r, httpx.Validation(map[string]any{"logo_url": "Faylni shu yerda yuklang"}))
				return
			}
			e.LogoURL = u
		}
		if in.Decision != nil {
			if !e.Foreign || (*in.Decision != "" && *in.Decision != "remove" && *in.Decision != "keep") {
				httpx.Fail(w, r, httpx.Validation(map[string]any{"decision": "remove yoki keep"}))
				return
			}
			e.Decision = *in.Decision
		}
		if in.Text != nil {
			t := strings.TrimSpace(*in.Text)
			if len([]rune(t)) > 120 {
				httpx.Fail(w, r, httpx.Validation(map[string]any{"text": "120 belgidan oshmasin"}))
				return
			}
			e.Text = t
		}
	}
	if !found {
		httpx.Fail(w, r, httpx.ErrNotFound)
		return
	}
	b, _ := json.Marshal(p)
	if _, err := s.DB.ExecContext(r.Context(), `UPDATE teams SET kit_passport=$2, updated_at=now() WHERE id=$1`, id, b); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.audit(r, "kit_passport_element", "team", id, map[string]any{"element": el})
	s.kitTeamView(w, r)
}

func (s *Server) kitEtalonAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := idParam(r, "id")
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		ctx := r.Context()
		if s.kitIsLeague(ctx, id) {
			httpx.Fail(w, r, errLeagueKit)
			return
		}
		switch action {
		case "start":
			if s.Cfg.AIServiceURL == "" {
				httpx.Fail(w, r, errAIOff)
				return
			}
			_, _, _, p, err := s.loadPassport(ctx, id)
			if err != nil {
				httpx.Fail(w, r, err)
				return
			}
			if p == nil {
				httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "no_passport", "Avval forma pasportini tuzing"))
				return
			}
			if files, answers := p.open(); files+answers > 0 {
				httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "passport_open", fmt.Sprintf("Pasport yopilmagan: %d ta logotip fayli va %d ta javob kerak", files, answers)))
				return
			}
			res, err := s.DB.ExecContext(ctx, `UPDATE teams SET kit_etalon_status='running', kit_etalon_error='' WHERE id=$1 AND kit_etalon_status<>'running'`, id)
			if err != nil {
				httpx.Fail(w, r, err)
				return
			}
			if n, _ := res.RowsAffected(); n == 0 {
				httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "running", "Etalon hozir yaratilmoqda"))
				return
			}
			s.kit.cancel(s.kitStopTeam(ctx, id))
			go s.kitEtalonRun(id)
		case "approve":
			who := ""
			if c := claimsFrom(ctx); c != nil {
				who = c.Name
			}
			res, err := s.DB.ExecContext(ctx, `UPDATE teams SET kit_etalon_status='approved',
				kit_etalon_meta = coalesce(kit_etalon_meta, '{}'::jsonb) || jsonb_build_object('approved_by', $2::text, 'approved_at', now())
				WHERE id=$1 AND kit_etalon_status='draft' AND kit_etalon_url<>''`, id, who)
			if err != nil {
				httpx.Fail(w, r, err)
				return
			}
			if n, _ := res.RowsAffected(); n == 0 {
				httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "not_ready", "Tasdiqlash uchun tayyor etalon yo‘q"))
				return
			}
		case "discard":
			s.kit.cancel(s.kitStopTeam(ctx, id))
			if _, err := s.DB.ExecContext(ctx, `UPDATE teams SET kit_etalon_url='', kit_etalon_alpha_url='', kit_etalon_zone=NULL, kit_etalon_status='', kit_etalon_error='', kit_etalon_meta=NULL
				WHERE id=$1 AND kit_etalon_status<>'running'`, id); err != nil {
				httpx.Fail(w, r, err)
				return
			}
		}
		s.audit(r, "kit_etalon_"+action, "team", id, nil)
		s.kitTeamView(w, r)
	}
}

// kitTestHandler dresses only the first three players: a cheap look at the result before the whole squad.
func (s *Server) kitTestHandler(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if s.Cfg.AIServiceURL == "" {
		httpx.Fail(w, r, errAIOff)
		return
	}
	cfg, _, _ := s.kitConfig(r.Context())
	// people not yet made from this master in this mode come first
	res, err := s.DB.ExecContext(r.Context(), `UPDATE players SET kit_status='queued', kit_error='', kit_updated_at=now()
		WHERE id IN (SELECT p.id FROM players p JOIN teams t ON t.id=p.team_id
			WHERE p.team_id=$1 AND p.photo_url<>'' AND p.kit_status<>'running' AND t.kit_etalon_status='approved'
			ORDER BY (p.kit_src = t.kit_etalon_url || '|' || p.photo_url || '|' || $2), jersey_ord(p.number) NULLS LAST, p.number NULLS LAST, p.full_name LIMIT 3)`, id, cfg.srcTag())
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "nothing", "Sinov uchun tasdiqlangan etalon va rasmli o‘yinchi kerak"))
		return
	}
	s.kit.kick()
	s.audit(r, "kit_test", "team", id, map[string]any{"people": n})
	httpx.JSON(w, http.StatusOK, map[string]int64{"players": n})
}
