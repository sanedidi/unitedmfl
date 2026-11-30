package api

import (
	"bytes"
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/sanedidi/unitedmfl/backend/internal/auth"
	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
	"github.com/sanedidi/unitedmfl/backend/internal/sticker"
)

// League kit (AI-servis → Liga formasi). Every team without a kit of its own
// gets a master built from one approved template: the template is the master
// of a sample team with its crest removed once by the AI; the team's emblem is
// put into the crest box by code (no tokens, the sponsors never change). The
// result is approved automatically and the squad is dressed as usual.

type leagueCrest struct {
	X    int    `json:"x"`
	Y    int    `json:"y"`
	Size int    `json:"size"`
	Mode string `json:"mode"` // cut: a plain emblem background is removed | asis
}

type leagueKitRow struct {
	Enabled         bool            `json:"enabled"`
	SourceTeamID    *int64          `json:"source_team_id"`
	SourceTeam      string          `json:"source_team"`
	SourceURL       string          `json:"source_url"`
	sourceAlpha     string          //
	sourceZone      json.RawMessage //
	sourcePassport  json.RawMessage //
	sourceHasNumber bool            //
	sourceNumStyle  string          //
	DraftURL        string          `json:"draft_url"`
	DraftStatus     string          `json:"draft_status"`
	DraftError      string          `json:"draft_error"`
	ActiveURL       string          `json:"active_url"`
	activeAlpha     string          //
	activeZone      json.RawMessage //
	activePassport  json.RawMessage //
	activeHasNumber bool            //
	activeNumStyle  string          //
	ApprovedAt      *time.Time      `json:"approved_at"`
	ApprovedBy      string          `json:"approved_by"`
	Crest           leagueCrest     `json:"crest"`
	Usage           json.RawMessage `json:"usage"`
	Width           int             `json:"width"`  // of the sample / template
	Height          int             `json:"height"` //
}

// on: the league kit is switched on and has an approved template.
func (l *leagueKitRow) on() bool { return l.Enabled && l.ActiveURL != "" }

func (s *Server) leagueLoad(ctx context.Context) (*leagueKitRow, error) {
	l := &leagueKitRow{}
	var crest, usage, sz, az, sp, ap []byte
	var src sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT k.enabled, k.source_team_id, coalesce(t.name, ''), k.source_url, k.source_alpha_url, k.source_zone, k.source_passport,
		k.source_has_number, k.source_number_style, k.draft_url, k.draft_status, k.draft_error,
		k.active_url, k.active_alpha_url, k.active_zone, k.active_passport, k.active_has_number, k.active_number_style,
		k.approved_at, k.approved_by, k.crest, k.usage
		FROM league_kit k LEFT JOIN teams t ON t.id = k.source_team_id WHERE k.id = 1`).
		Scan(&l.Enabled, &src, &l.SourceTeam, &l.SourceURL, &l.sourceAlpha, &sz, &sp, &l.sourceHasNumber, &l.sourceNumStyle,
			&l.DraftURL, &l.DraftStatus, &l.DraftError, &l.ActiveURL, &l.activeAlpha, &az, &ap, &l.activeHasNumber, &l.activeNumStyle,
			&l.ApprovedAt, &l.ApprovedBy, &crest, &usage)
	if errors.Is(err, sql.ErrNoRows) { // the migration inserts the row; a wiped table gets it back
		if _, err = s.DB.ExecContext(ctx, `INSERT INTO league_kit (id) VALUES (1) ON CONFLICT DO NOTHING`); err != nil {
			return nil, err
		}
		return s.leagueLoad(ctx)
	}
	if err != nil {
		return nil, err
	}
	if src.Valid {
		l.SourceTeamID = &src.Int64
	}
	l.sourceZone, l.sourcePassport, l.activeZone, l.activePassport, l.Usage = nullRaw(sz), nullRaw(sp), nullRaw(az), nullRaw(ap), nullRaw(usage)
	_ = json.Unmarshal(crest, &l.Crest)
	if l.Crest.Mode == "" {
		l.Crest.Mode = "cut"
	}
	return l, nil
}

// leaguePassport is the sample's passport for a league team: the crest belongs to
// each team, so its text and file are dropped (the master shows the right one).
func leaguePassport(raw json.RawMessage) json.RawMessage {
	var p kitPassport
	if len(raw) == 0 || json.Unmarshal(raw, &p) != nil {
		return nil
	}
	for i := range p.Elements {
		if p.Elements[i].Kind == "crest" {
			p.Elements[i].Text, p.Elements[i].LogoURL = "", ""
		}
	}
	b, _ := json.Marshal(p)
	return b
}

// leagueCompose puts the emblem into the crest box of the template.
func leagueCompose(template []byte, emblem image.Image, c leagueCrest) ([]byte, error) {
	base, _, err := image.Decode(bytes.NewReader(template))
	if err != nil {
		return nil, errors.New("liga formasi shablonini o‘qib bo‘lmadi")
	}
	b := base.Bounds()
	box := image.Rect(b.Min.X+c.X, b.Min.Y+c.Y, b.Min.X+c.X+c.Size, b.Min.Y+c.Y+c.Size)
	if c.Size < 16 || !box.In(b) {
		return nil, errors.New("gerb ramkasi shablondan tashqarida")
	}
	logo, err := sticker.Emblem(emblem, c.Size, c.Mode != "asis")
	if err != nil {
		return nil, errors.New("emblemada tasvir topilmadi")
	}
	out := image.NewRGBA(b)
	draw.Draw(out, b, base, b.Min, draw.Src)
	draw.Draw(out, box, logo, image.Point{}, draw.Over)
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// leagueSrc identifies what a league master was built from: an unchanged
// template, emblem and box need no new master (and no new player pictures).
func leagueSrc(l *leagueKitRow, crest string) string {
	c, _ := json.Marshal(l.Crest)
	h := sha1.Sum([]byte(l.ActiveURL + "|" + crest + "|" + string(c)))
	return hex.EncodeToString(h[:8])
}

// leagueApplyTeam brings one team in line with the league kit: a team with its
// own kit is left alone; otherwise its master is (re)built, or taken away when
// the league kit is off or the team has no emblem.
func (s *Server) leagueApplyTeam(ctx context.Context, team int64, l *leagueKitRow) error {
	var kit, crest, etalonStatus, src string
	var league bool
	err := s.DB.QueryRowContext(ctx, `SELECT kit_url, crest_url, kit_league, kit_etalon_status, coalesce(kit_etalon_meta->>'league_src', '')
		FROM teams WHERE id=$1`, team).Scan(&kit, &crest, &league, &etalonStatus, &src)
	if err != nil || kit != "" {
		return err
	}
	clear := func(keepLeague bool, msg string) error {
		if !league && !keepLeague {
			return nil
		}
		s.kit.cancel(s.kitStopTeam(ctx, team))
		_, err := s.DB.ExecContext(ctx, `UPDATE teams SET kit_league=$2, kit_passport=NULL, kit_passport_status='', kit_passport_error='',
			kit_etalon_url='', kit_etalon_alpha_url='', kit_etalon_zone=NULL, kit_etalon_status=$3, kit_etalon_error=$4, kit_etalon_meta=NULL
			WHERE id=$1 AND kit_url=''`, team, keepLeague, map[bool]string{true: "error", false: ""}[msg != ""], msg)
		return err
	}
	if !l.on() {
		return clear(false, "")
	}
	if crest == "" {
		if league && etalonStatus == "" {
			return nil
		}
		return clear(true, "")
	}
	want := leagueSrc(l, crest)
	if league && etalonStatus == "approved" && src == want {
		return nil
	}
	tmpl, err := s.readAsset(ctx, aiAsset{Kind: "url", URL: l.ActiveURL})
	if err != nil {
		return clear(true, "Liga formasi shablonini o‘qib bo‘lmadi")
	}
	logo, err := s.assetAs(ctx, crest, "emblema", 1024, "png")
	var img image.Image
	if err == nil {
		img, _, err = image.Decode(bytes.NewReader(logo.Data))
	}
	if err != nil {
		return clear(true, "Emblemani o‘qib bo‘lmadi — PNG, JPG yoki WebP yuklang")
	}
	plate, err := leagueCompose(tmpl, img, l.Crest)
	if err != nil {
		return clear(true, err.Error())
	}
	url, err := s.saveRaw(plate, "etalon-l-", ".png")
	if err != nil {
		return err
	}
	meta, _ := json.Marshal(map[string]any{"league": true, "league_src": want, "created_at": time.Now(), "approved_at": time.Now(), "approved_by": "Liga formasi"})
	s.kit.cancel(s.kitStopTeam(ctx, team)) // queued against the old master
	res, err := s.DB.ExecContext(ctx, `UPDATE teams SET kit_league=true, kit_upright_url='', kit_passport=$2, kit_passport_status='ready', kit_passport_error='',
		kit_has_number=$3, kit_number_style=$4, kit_etalon_url=$5, kit_etalon_alpha_url=$6, kit_etalon_zone=$7, kit_etalon_status='approved',
		kit_etalon_error='', kit_etalon_meta=$8, updated_at=now() WHERE id=$1 AND kit_url=''`,
		team, nullJSON(leaguePassport(l.activePassport)), l.activeHasNumber, l.activeNumStyle, url, l.activeAlpha, nullJSON(l.activeZone), meta)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 { // got a kit of its own meanwhile
		return nil
	}
	if cfg, _, ok := s.kitConfig(ctx); ok && cfg.AutoOnKit {
		if _, err := s.kitQueueTeam(ctx, team, false); err != nil {
			slog.Warn("league kit: queue failed", "team", team, "err", err)
		}
	}
	return nil
}

// leagueApplyTeamBG runs leagueApplyTeam for one team in the background (team hooks).
func (s *Server) leagueApplyTeamBG(team int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	l, err := s.leagueLoad(ctx)
	if err == nil {
		err = s.leagueApplyTeam(ctx, team, l)
	}
	if err != nil {
		slog.Warn("league kit: team failed", "team", team, "err", err)
	}
}

// leagueApplyAll re-checks every team (after a change of the league kit, and at start).
func (s *Server) leagueApplyAll() {
	s.leagueMu.Lock()
	defer s.leagueMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	l, err := s.leagueLoad(ctx)
	if err != nil {
		slog.Warn("league kit: load failed", "err", err)
		return
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM teams WHERE kit_url='' ORDER BY id`)
	if err != nil {
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err := s.leagueApplyTeam(ctx, id, l); err != nil {
			slog.Warn("league kit: team failed", "team", id, "err", err)
		}
	}
}

// LeagueKitSync re-checks every team once at start (a master lost with a
// restore, a team changed while the API was down).
func (s *Server) LeagueKitSync() { s.leagueApplyAll() }

// leagueTeamChanged: a new team, a new emblem or a removed kit (crud and cabinet hooks).
func leagueTeamChanged(s *Server, id int64, old, cur map[string]any) {
	if old != nil && str(old, "crest_url") == str(cur, "crest_url") {
		return // kit changes are handled by teamKitChanged
	}
	if str(cur, "kit_url") == "" {
		go s.leagueApplyTeamBG(id)
	}
}

// ---------- HTTP ----------

func (s *Server) mountLeagueKit(r chi.Router) {
	r.Route("/league-kit", func(r chi.Router) {
		r.Use(s.can(auth.PermAI))
		r.Get("/", s.leagueView)
		r.Put("/", s.leagueSave)
		r.Post("/source", s.leagueSource)
		r.Post("/erase", s.leagueErase)
		r.Post("/approve", s.leagueApprove)
		r.Post("/discard", s.leagueDiscard)
	})
}

type leagueTeam struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	CrestURL string `json:"crest_url"`
	State    string `json:"state"` // league | own | nocrest | error | off
	Etalon   string `json:"etalon_url"`
	Error    string `json:"error"`
}

type leagueSourceTeam struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Etalon string `json:"etalon_url"`
}

func (s *Server) leagueView(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l, err := s.leagueLoad(ctx)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if u := l.SourceURL; u != "" {
		if b, err := s.readAsset(ctx, aiAsset{Kind: "url", URL: u}); err == nil {
			if c, _, err := image.DecodeConfig(bytes.NewReader(b)); err == nil {
				l.Width, l.Height = c.Width, c.Height
			}
		}
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, crest_url, kit_url<>'', kit_league, kit_etalon_status, kit_etalon_url, kit_etalon_error
		FROM teams WHERE is_active ORDER BY name`)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	teams := []leagueTeam{}
	sources := []leagueSourceTeam{}
	for rows.Next() {
		var t leagueTeam
		var own, league bool
		var st string
		if err := rows.Scan(&t.ID, &t.Name, &t.CrestURL, &own, &league, &st, &t.Etalon, &t.Error); err != nil {
			rows.Close()
			httpx.Fail(w, r, err)
			return
		}
		switch {
		case own:
			t.State = "own"
			if st == "approved" && t.Etalon != "" {
				sources = append(sources, leagueSourceTeam{ID: t.ID, Name: t.Name, Etalon: t.Etalon})
			}
		case league && st == "approved":
			t.State = "league"
		case league && st == "error":
			t.State = "error"
		case t.CrestURL == "" && l.on():
			t.State = "nocrest"
		default:
			t.State = "off"
		}
		if t.State != "league" && t.State != "own" {
			t.Etalon = ""
		}
		teams = append(teams, t)
	}
	rows.Close()
	httpx.JSON(w, http.StatusOK, map[string]any{"kit": l, "teams": teams, "sources": sources, "ai": s.Cfg.AIServiceURL != ""})
}

func (s *Server) leagueSave(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled bool        `json:"enabled"`
		Crest   leagueCrest `json:"crest"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if in.Crest.Mode != "asis" {
		in.Crest.Mode = "cut"
	}
	ctx := r.Context()
	l, err := s.leagueLoad(ctx)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if u := l.SourceURL; u != "" {
		if b, err := s.readAsset(ctx, aiAsset{Kind: "url", URL: u}); err == nil {
			if c, _, err := image.DecodeConfig(bytes.NewReader(b)); err == nil &&
				(in.Crest.Size < 16 || in.Crest.X < 0 || in.Crest.Y < 0 || in.Crest.X+in.Crest.Size > c.Width || in.Crest.Y+in.Crest.Size > c.Height) {
				httpx.Fail(w, r, httpx.Validation(map[string]any{"crest": fmt.Sprintf("Gerb ramkasi rasm ichida bo‘lsin (%d×%d)", c.Width, c.Height)}))
				return
			}
		}
	}
	if in.Enabled && l.ActiveURL == "" {
		httpx.Fail(w, r, httpx.Validation(map[string]any{"enabled": "Avval shablonni tasdiqlang"}))
		return
	}
	crest, _ := json.Marshal(in.Crest)
	if _, err := s.DB.ExecContext(ctx, `UPDATE league_kit SET enabled=$1, crest=$2, updated_at=now() WHERE id=1`, in.Enabled, crest); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.audit(r, "league_kit_save", "league_kit", 1, map[string]any{"enabled": in.Enabled, "crest": in.Crest})
	go s.leagueApplyAll()
	s.leagueView(w, r)
}

// leagueSource takes the approved master of a team with its own kit as the sample.
func (s *Server) leagueSource(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TeamID int64 `json:"team_id"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	res, err := s.DB.ExecContext(r.Context(), `UPDATE league_kit k SET source_team_id=t.id, source_url=t.kit_etalon_url, source_alpha_url=t.kit_etalon_alpha_url,
		source_zone=t.kit_etalon_zone, source_passport=t.kit_passport, source_has_number=t.kit_has_number, source_number_style=t.kit_number_style,
		draft_url='', draft_status='', draft_error='', updated_at=now()
		FROM teams t WHERE k.id=1 AND t.id=$1 AND t.kit_url<>'' AND t.kit_etalon_status='approved' AND t.kit_etalon_url<>'' AND k.draft_status<>'running'`, in.TeamID)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "no_etalon", "Namuna uchun o‘z formasi va tasdiqlangan etaloni bor jamoani tanlang"))
		return
	}
	s.audit(r, "league_kit_source", "team", in.TeamID, nil)
	s.leagueView(w, r)
}

// leagueErase asks the AI to remove the sample's crest (a few minutes, in the background).
func (s *Server) leagueErase(w http.ResponseWriter, r *http.Request) {
	if s.Cfg.AIServiceURL == "" {
		httpx.Fail(w, r, errAIOff)
		return
	}
	res, err := s.DB.ExecContext(r.Context(), `UPDATE league_kit SET draft_status='running', draft_error='', updated_at=now()
		WHERE id=1 AND source_url<>'' AND draft_status<>'running'`)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "not_ready", "Avval namuna jamoani tanlang (yoki shablon hozir tayyorlanmoqda)"))
		return
	}
	go s.leagueEraseRun()
	s.audit(r, "league_kit_erase", "league_kit", 1, nil)
	s.leagueView(w, r)
}

func (s *Server) leagueEraseRun() {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	fail := func(msg string) {
		_, _ = s.DB.ExecContext(context.Background(), `UPDATE league_kit SET draft_status='error', draft_error=$1 WHERE id=1 AND draft_status='running'`, msg)
	}
	l, err := s.leagueLoad(ctx)
	if err != nil {
		fail(err.Error())
		return
	}
	src := l.SourceURL
	img, err := s.assetAs(ctx, src, "namuna", 4096, "png")
	if err != nil {
		fail(err.Error())
		return
	}
	box := map[string]int{"x": l.Crest.X, "y": l.Crest.Y, "w": l.Crest.Size, "h": l.Crest.Size}
	raw, err := s.aiCall(ctx, http.MethodPost, "/v1/kit/erase", map[string]any{"image": img, "box": box})
	if err != nil {
		var he *httpx.Error
		switch {
		case errors.As(err, &he):
			fail(he.Message)
		case errors.Is(err, context.DeadlineExceeded):
			fail("Vaqt tugadi — qayta urinib ko‘ring")
		default:
			fail(err.Error())
		}
		return
	}
	var out struct {
		Image aiImagesImage `json:"image"`
		Model string        `json:"model"`
		Usage aiUsage       `json:"usage"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Image.Data) == 0 {
		fail("AI-servis javobi noto‘g‘ri")
		return
	}
	url, err := s.saveRaw(out.Image.Data, "league-", ".png")
	if err != nil {
		fail("Shablonni saqlab bo‘lmadi")
		return
	}
	var cur aiUsage
	_ = json.Unmarshal(l.Usage, &cur)
	cur.add(out.Usage)
	u, _ := json.Marshal(cur)
	// a new sample chosen meanwhile makes this draft useless
	_, _ = s.DB.ExecContext(ctx, `UPDATE league_kit SET draft_url=$1, draft_status='draft', draft_error='', usage=$2, updated_at=now()
		WHERE id=1 AND draft_status='running' AND source_url=$3`, url, u, src)
}

func (s *Server) leagueApprove(w http.ResponseWriter, r *http.Request) {
	who := ""
	if c := claimsFrom(r.Context()); c != nil {
		who = c.Name
	}
	res, err := s.DB.ExecContext(r.Context(), `UPDATE league_kit SET active_url=draft_url, active_alpha_url=source_alpha_url, active_zone=source_zone,
		active_passport=source_passport, active_has_number=source_has_number, active_number_style=source_number_style,
		approved_at=now(), approved_by=$1, draft_url='', draft_status='', draft_error='', updated_at=now()
		WHERE id=1 AND draft_status='draft' AND draft_url<>''`, who)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "not_ready", "Tasdiqlash uchun tayyor shablon yo‘q"))
		return
	}
	s.audit(r, "league_kit_approve", "league_kit", 1, nil)
	go s.leagueApplyAll()
	s.leagueView(w, r)
}

func (s *Server) leagueDiscard(w http.ResponseWriter, r *http.Request) {
	if _, err := s.DB.ExecContext(r.Context(), `UPDATE league_kit SET draft_url='', draft_status='', draft_error='', updated_at=now()
		WHERE id=1 AND draft_status<>'running'`); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.leagueView(w, r)
}
