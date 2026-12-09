package api

// Ijtimoiy tarmoqlar — posts: files, create / edit / schedule, list, retry.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"
	_ "golang.org/x/image/webp"

	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
	"github.com/sanedidi/unitedmfl/backend/internal/social"
)

const socialURLPrefix = "/uploads/social/"

var reSocialFile = regexp.MustCompile(`^[0-9a-f]{32}\.(mp4|mov|jpg)$`)

var socialMIME = map[string]string{".mp4": "video/mp4", ".mov": "video/quicktime", ".jpg": "image/jpeg"}

func (s *Server) socialDir() string { return filepath.Join(s.Cfg.UploadDir, "social") }

// serveSocial serves post files publicly: Instagram and TikTok download them.
func (s *Server) serveSocial() http.Handler {
	fs := http.StripPrefix(socialURLPrefix, http.FileServer(http.Dir(s.socialDir())))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, socialURLPrefix)
		if !reSocialFile.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", socialMIME[filepath.Ext(name)])
		w.Header().Set("Cache-Control", "public, max-age=86400")
		fs.ServeHTTP(w, r)
	})
}

// socialFile returns the stored name of a post file URL.
func socialFile(u string) (string, bool) {
	i := strings.LastIndex(u, socialURLPrefix)
	if i < 0 {
		return "", false
	}
	name := u[i+len(socialURLPrefix):]
	return name, reSocialFile.MatchString(name)
}

// socialUpload stores one photo (as JPEG — Instagram takes only JPEG) or video.
// The browser sends the video's width, height and duration (it reads them
// from the file); photos are measured here.
func (s *Server) socialUpload(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(3 * time.Hour))
	limit := s.Cfg.MaxVideoBytes
	if limit <= 0 {
		limit = 2 << 30
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		httpx.Fail(w, r, httpx.BadRequest("Fayl yuborilmadi"))
		return
	}
	fields := map[string]string{}
	var part *multipart.Part
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			httpx.Fail(w, r, httpx.BadRequest("Faylni o‘qib bo‘lmadi"))
			return
		}
		if p.FormName() == "file" {
			part = p
			break
		}
		b, _ := io.ReadAll(io.LimitReader(p, 64))
		fields[p.FormName()] = string(b)
		_ = p.Close()
	}
	if part == nil {
		httpx.Fail(w, r, httpx.BadRequest("«file» maydoni topilmadi"))
		return
	}
	defer part.Close()
	if err := os.MkdirAll(s.socialDir(), 0o755); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(part, head)
	head = head[:n]
	orig := sanitizeFilename(part.FileName())
	m := social.Media{Name: orig}

	if ext, ok := videoExt(head); ok {
		if ext == ".webm" {
			httpx.Fail(w, r, httpx.BadRequest("WebM’ni Instagram qabul qilmaydi — MP4 yoki MOV yuklang"))
			return
		}
		name := randomName(ext)
		final := filepath.Join(s.socialDir(), name)
		size, err := writeFileFrom(final, io.MultiReader(bytes.NewReader(head), part))
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				httpx.Fail(w, r, httpx.BadRequest(fmt.Sprintf("Video %d MB dan katta bo‘lmasligi kerak", limit>>20)))
			} else {
				httpx.Fail(w, r, httpx.BadRequest("Yuklash uzildi, qaytadan urinib ko‘ring"))
			}
			return
		}
		m.Kind, m.URL, m.Mime, m.Size = "video", socialURLPrefix+name, socialMIME[ext], size
		m.Width, _ = strconv.Atoi(fields["width"])
		m.Height, _ = strconv.Atoi(fields["height"])
		m.Duration, _ = strconv.ParseFloat(fields["duration"], 64)
	} else {
		kind := photoKind(head)
		if kind != "jpg" && kind != "png" && kind != "webp" {
			httpx.Fail(w, r, httpx.BadRequest("Faqat MP4/MOV video yoki JPG, PNG, WebP rasm"))
			return
		}
		imgMax := s.Cfg.MaxUploadBytes
		if imgMax <= 0 {
			imgMax = 20 << 20
		}
		raw, err := io.ReadAll(io.LimitReader(io.MultiReader(bytes.NewReader(head), part), imgMax+1))
		if err != nil || int64(len(raw)) > imgMax {
			httpx.Fail(w, r, httpx.BadRequest(fmt.Sprintf("Rasm %d MB dan katta bo‘lmasligi kerak", imgMax>>20)))
			return
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			httpx.Fail(w, r, httpx.BadRequest("Rasm o‘qilmadi — fayl buzilgan"))
			return
		}
		if kind != "jpg" {
			img, _, err := image.Decode(bytes.NewReader(raw))
			if err != nil {
				httpx.Fail(w, r, httpx.BadRequest("Rasm o‘qilmadi — fayl buzilgan"))
				return
			}
			var b bytes.Buffer
			if err := jpeg.Encode(&b, flatten(img), &jpeg.Options{Quality: 92}); err != nil {
				httpx.Fail(w, r, err)
				return
			}
			raw = b.Bytes()
		}
		name := randomName(".jpg")
		if err := os.WriteFile(filepath.Join(s.socialDir(), name), raw, 0o644); err != nil {
			httpx.Fail(w, r, err)
			return
		}
		m.Kind, m.URL, m.Mime, m.Size, m.Width, m.Height = "image", socialURLPrefix+name, "image/jpeg", int64(len(raw)), cfg.Width, cfg.Height
	}
	s.audit(r, "upload", "social_media", 0, map[string]any{"name": orig, "url": m.URL, "size": m.Size})
	httpx.JSON(w, http.StatusCreated, m)
}

// flatten puts a transparent image on white (JPEG has no alpha).
func flatten(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := src.At(x, y).RGBA()
			if a == 0xffff {
				dst.Set(x, y, src.At(x, y))
				continue
			}
			// over white
			k := 0xffff - a
			dst.SetRGBA(x, y, rgba8(r+k, g+k, bl+k))
		}
	}
	return dst
}

func rgba8(r, g, b uint32) color.RGBA {
	return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 0xff}
}

func writeFileFrom(final string, src io.Reader) (int64, error) {
	tmp := final + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, src)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, final)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return n, err
}

// ---------- posts ----------

type socialTargetIn struct {
	Platform string         `json:"platform"`
	Format   string         `json:"format"`
	Caption  *string        `json:"caption"` // nil = the post's caption
	Title    string         `json:"title"`
	Options  map[string]any `json:"options"`
}

type socialPostIn struct {
	Caption     string           `json:"caption"`
	Media       []social.Media   `json:"media"`
	CoverMS     int              `json:"cover_ms"`
	MatchID     *int64           `json:"match_id"`
	TeamID      *int64           `json:"team_id"`
	Action      string           `json:"action"` // draft | now | schedule
	ScheduledAt *time.Time       `json:"scheduled_at"`
	Targets     []socialTargetIn `json:"targets"`
}

type socialTargetOut struct {
	Platform    string         `json:"platform"`
	Format      string         `json:"format"`
	Caption     *string        `json:"caption"`
	Title       string         `json:"title"`
	Options     map[string]any `json:"options"`
	State       string         `json:"state"`
	Attempts    int            `json:"attempts"`
	NextTryAt   *time.Time     `json:"next_try_at"`
	RemoteURL   string         `json:"remote_url"`
	Error       string         `json:"error"`
	Note        string         `json:"note"`
	Percent     int            `json:"percent"`
	PublishedAt *time.Time     `json:"published_at"`
}

type socialRef struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}

type socialLogItem struct {
	Platform string    `json:"platform"`
	Level    string    `json:"level"`
	Text     string    `json:"text"`
	At       time.Time `json:"at"`
}

type socialPostOut struct {
	ID          int64             `json:"id"`
	Caption     string            `json:"caption"`
	Media       []social.Media    `json:"media"`
	CoverMS     int               `json:"cover_ms"`
	Match       *socialRef        `json:"match"`
	Team        *socialRef        `json:"team"`
	ScheduledAt *time.Time        `json:"scheduled_at"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
	CreatedBy   string            `json:"created_by"`
	State       string            `json:"state"`
	Targets     []socialTargetOut `json:"targets"`
	Log         []socialLogItem   `json:"log,omitempty"`
}

// postState sums up the targets: draft, failed, publishing, scheduled, published.
func postState(ts []socialTargetOut) string {
	if len(ts) == 0 {
		return "draft"
	}
	all := func(st string) bool {
		for _, t := range ts {
			if t.State != st {
				return false
			}
		}
		return true
	}
	any := func(st string) bool {
		for _, t := range ts {
			if t.State == st {
				return true
			}
		}
		return false
	}
	switch {
	case all("draft"):
		return "draft"
	case any("failed"):
		return "failed"
	case any("publishing"):
		return "publishing"
	case any("scheduled"):
		return "scheduled"
	}
	return "published"
}

const socialStateSQL = `CASE
	WHEN bool_and(t.state = 'draft') OR count(t.id) = 0 THEN 'draft'
	WHEN bool_or(t.state = 'failed') THEN 'failed'
	WHEN bool_or(t.state = 'publishing') THEN 'publishing'
	WHEN bool_or(t.state = 'scheduled') THEN 'scheduled'
	ELSE 'published' END`

const socialMatchLabel = `(SELECT coalesce(nullif(h.short_name, ''), h.name) || ' – ' || coalesce(nullif(a.short_name, ''), a.name)
		|| coalesce(' · ' || to_char(m.kickoff_at AT TIME ZONE 'Asia/Tashkent', 'DD.MM'), '')
	FROM matches m JOIN teams h ON h.id = m.home_team_id JOIN teams a ON a.id = m.away_team_id WHERE m.id = p.match_id)`

// loadSocialPosts reads posts with their targets; ids nil = by the filter.
func (s *Server) loadSocialPosts(ctx context.Context, where string, args []any, order string) ([]socialPostOut, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT p.id, p.caption, p.media, p.cover_ms, p.match_id, `+socialMatchLabel+`,
			p.team_id, (SELECT name FROM teams WHERE id = p.team_id), p.scheduled_at, p.created_at, p.updated_at,
			coalesce((SELECT name FROM users WHERE id = p.created_by), '')
		FROM social_posts p WHERE `+where+` `+order, args...)
	if err != nil {
		return nil, err
	}
	list := []socialPostOut{}
	byID := map[int64]int{}
	for rows.Next() {
		var p socialPostOut
		var media []byte
		var matchID, teamID sql.NullInt64
		var matchLabel, teamName sql.NullString
		if err := rows.Scan(&p.ID, &p.Caption, &media, &p.CoverMS, &matchID, &matchLabel, &teamID, &teamName,
			&p.ScheduledAt, &p.CreatedAt, &p.UpdatedAt, &p.CreatedBy); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(media, &p.Media)
		if p.Media == nil {
			p.Media = []social.Media{}
		}
		if matchID.Valid {
			p.Match = &socialRef{ID: matchID.Int64, Label: matchLabel.String}
		}
		if teamID.Valid {
			p.Team = &socialRef{ID: teamID.Int64, Label: teamName.String}
		}
		p.Targets = []socialTargetOut{}
		byID[p.ID] = len(list)
		list = append(list, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(list) == 0 {
		return list, err
	}
	ids := make([]int64, 0, len(list))
	for _, p := range list {
		ids = append(ids, p.ID)
	}
	trows, err := s.DB.QueryContext(ctx, `SELECT post_id, platform, format, caption, title, options, state, attempts, next_try_at,
			remote_url, error, note, coalesce((progress->>'percent')::int, 0), published_at
		FROM social_targets WHERE post_id = ANY($1)
		ORDER BY post_id, array_position(ARRAY['instagram','youtube','tiktok'], platform)`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer trows.Close()
	for trows.Next() {
		var pid int64
		var t socialTargetOut
		var opts []byte
		if err := trows.Scan(&pid, &t.Platform, &t.Format, &t.Caption, &t.Title, &opts, &t.State, &t.Attempts, &t.NextTryAt,
			&t.RemoteURL, &t.Error, &t.Note, &t.Percent, &t.PublishedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(opts, &t.Options)
		if t.Options == nil {
			t.Options = map[string]any{}
		}
		i := byID[pid]
		list[i].Targets = append(list[i].Targets, t)
	}
	for i := range list {
		list[i].State = postState(list[i].Targets)
	}
	return list, trows.Err()
}

func (s *Server) socialPosts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	state := q.Get("state")
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	limit := 20
	conds := []string{"true"}
	args := []any{}
	if v := strings.TrimSpace(q.Get("q")); v != "" {
		args = append(args, "%"+v+"%")
		conds = append(conds, fmt.Sprintf("(p.caption ILIKE $%d OR %s ILIKE $%d)", len(args), socialMatchLabel, len(args)))
	}
	if v := q.Get("platform"); validPlatform(v) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf("EXISTS (SELECT 1 FROM social_targets x WHERE x.post_id = p.id AND x.platform = $%d)", len(args)))
	}
	if v, err := strconv.ParseInt(q.Get("match_id"), 10, 64); err == nil {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf("p.match_id = $%d", len(args)))
	}
	base := strings.Join(conds, " AND ")
	agg := `(SELECT ` + socialStateSQL + ` FROM social_targets t WHERE t.post_id = p.id)`
	counts := map[string]int{"all": 0, "draft": 0, "scheduled": 0, "publishing": 0, "published": 0, "failed": 0}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+agg+` AS st, count(*) FROM social_posts p WHERE `+base+` GROUP BY st`, args...)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	for rows.Next() {
		var st string
		var n int
		if rows.Scan(&st, &n) == nil {
			counts[st] += n
			counts["all"] += n
		}
	}
	rows.Close()
	where := base
	if _, ok := counts[state]; ok && state != "all" {
		args = append(args, state)
		where += fmt.Sprintf(" AND %s = $%d", agg, len(args))
	}
	total := counts["all"]
	if state != "" && state != "all" {
		total = counts[state]
	}
	items, err := s.loadSocialPosts(ctx, where, args, fmt.Sprintf(`ORDER BY coalesce(p.scheduled_at, p.updated_at) DESC, p.id DESC LIMIT %d OFFSET %d`, limit, (page-1)*limit))
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	// KPI and the queue on the right
	var kpi struct {
		Month      int `json:"published_month"`
		Scheduled  int `json:"scheduled"`
		Publishing int `json:"publishing"`
		Failed     int `json:"failed"`
	}
	_ = s.DB.QueryRowContext(ctx, `SELECT
			count(DISTINCT post_id) FILTER (WHERE state IN ('published','private') AND published_at >= date_trunc('month', now() AT TIME ZONE 'Asia/Tashkent') AT TIME ZONE 'Asia/Tashkent'),
			count(DISTINCT post_id) FILTER (WHERE state = 'scheduled'),
			count(DISTINCT post_id) FILTER (WHERE state = 'publishing'),
			count(DISTINCT post_id) FILTER (WHERE state = 'failed')
		FROM social_targets`).Scan(&kpi.Month, &kpi.Scheduled, &kpi.Publishing, &kpi.Failed)
	upcoming, err := s.loadSocialPosts(ctx, `EXISTS (SELECT 1 FROM social_targets t WHERE t.post_id = p.id AND t.state = 'scheduled')`, nil,
		`ORDER BY p.scheduled_at NULLS LAST, p.id LIMIT 5`)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "limit": limit, "counts": counts, "kpi": kpi, "upcoming": upcoming})
}

func (s *Server) socialPostByID(ctx context.Context, id int64, withLog bool) (*socialPostOut, error) {
	list, err := s.loadSocialPosts(ctx, "p.id = $1", []any{id}, "")
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, httpx.ErrNotFound
	}
	p := &list[0]
	if withLog {
		p.Log = []socialLogItem{}
		rows, err := s.DB.QueryContext(ctx, `SELECT platform, level, text, at FROM social_log WHERE post_id = $1 ORDER BY id DESC LIMIT 100`, id)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var l socialLogItem
			if err := rows.Scan(&l.Platform, &l.Level, &l.Text, &l.At); err != nil {
				return nil, err
			}
			p.Log = append(p.Log, l)
		}
	}
	return p, nil
}

func (s *Server) socialPost(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	p, err := s.socialPostByID(r.Context(), id, true)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, 200, p)
}

// socialOptions: matches and teams for the composer's pickers.
func (s *Server) socialOptions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	matches := []socialRef{}
	rows, err := s.DB.QueryContext(ctx, `SELECT m.id, coalesce(nullif(h.short_name, ''), h.name) || ' – ' || coalesce(nullif(a.short_name, ''), a.name)
			|| coalesce(' · ' || nullif(m.round, ''), '') || coalesce(' · ' || to_char(m.kickoff_at AT TIME ZONE 'Asia/Tashkent', 'DD.MM'), '')
		FROM matches m JOIN teams h ON h.id = m.home_team_id JOIN teams a ON a.id = m.away_team_id
		WHERE m.kickoff_at IS NULL OR m.kickoff_at BETWEEN now() - interval '60 days' AND now() + interval '30 days'
		ORDER BY abs(extract(epoch FROM (coalesce(m.kickoff_at, now()) - now()))) LIMIT 80`)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	for rows.Next() {
		var m socialRef
		if rows.Scan(&m.ID, &m.Label) == nil {
			matches = append(matches, m)
		}
	}
	rows.Close()
	teams := []socialRef{}
	rows, err = s.DB.QueryContext(ctx, `SELECT id, name FROM teams ORDER BY name`)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	for rows.Next() {
		var t socialRef
		if rows.Scan(&t.ID, &t.Label) == nil {
			teams = append(teams, t)
		}
	}
	rows.Close()
	httpx.JSON(w, 200, map[string]any{"matches": matches, "teams": teams})
}

// ---------- validation ----------

const (
	captionMaxIG = 2200
	captionMaxTT = 2200
	captionMaxYT = 5000
	ytTitleMax   = 100
	shortsMaxSec = 180
	reelsMaxSec  = 15 * 60
	storyMaxSec  = 60
	ttPrivacyKey = "privacy"
	carouselMin  = 2
	carouselMax  = 10
	ttPhotosMax  = 35
)

var ytPrivacy = map[string]bool{"public": true, "unlisted": true, "private": true}
var ttPrivacy = map[string]bool{"PUBLIC_TO_EVERYONE": true, "MUTUAL_FOLLOW_FRIENDS": true, "FOLLOWER_OF_CREATOR": true, "SELF_ONLY": true}

func runes(s string) int { return utf8.RuneCountInString(s) }

// checkSocial validates a post; final = it is about to be scheduled.
func (s *Server) checkSocial(ctx context.Context, in *socialPostIn, final bool) error {
	errs := map[string]any{}
	in.Caption = strings.TrimSpace(in.Caption)
	if runes(in.Caption) > captionMaxYT {
		errs["caption"] = fmt.Sprintf("Matn %d belgidan oshmasin", captionMaxYT)
	}
	videos, images := 0, 0
	for i := range in.Media {
		m := &in.Media[i]
		name, ok := socialFile(m.URL)
		if !ok {
			errs["media"] = "Faylni qaytadan yuklang"
			continue
		}
		st, err := os.Stat(filepath.Join(s.socialDir(), name))
		if err != nil {
			errs["media"] = "Fayl serverda topilmadi — qaytadan yuklang"
			continue
		}
		m.URL, m.Size, m.Mime = socialURLPrefix+name, st.Size(), socialMIME[filepath.Ext(name)]
		if strings.HasPrefix(m.Mime, "video/") {
			m.Kind = "video"
			videos++
		} else {
			m.Kind = "image"
			images++
		}
	}
	if len(in.Media) > carouselMax && len(in.Media) > ttPhotosMax {
		errs["media"] = "Juda ko‘p fayl"
	}
	if in.CoverMS < 0 {
		in.CoverMS = 0
	}
	seen := map[string]bool{}
	for i := range in.Targets {
		t := &in.Targets[i]
		key := "targets." + t.Platform
		if !validPlatform(t.Platform) || seen[t.Platform] {
			errs["targets"] = "Platformalar noto‘g‘ri"
			continue
		}
		seen[t.Platform] = true
		if !social.ValidFormat(t.Platform, t.Format) {
			errs[key] = "Formatni tanlang"
			continue
		}
		if t.Options == nil {
			t.Options = map[string]any{}
		}
		caption := in.Caption
		if t.Caption != nil {
			c := strings.TrimSpace(*t.Caption)
			t.Caption = &c
			caption = c
		}
		t.Title = strings.TrimSpace(t.Title)
		if msg := checkTarget(t, caption, in.Media, videos, images, final); msg != "" {
			errs[key] = msg
		}
	}
	if final {
		if len(in.Targets) == 0 {
			errs["targets"] = "Kamida bitta platformani yoqing"
		}
		if len(in.Media) == 0 {
			errs["media"] = "Video yoki rasm yuklang"
		}
		for _, t := range in.Targets {
			key := "targets." + t.Platform
			if _, bad := errs[key]; bad || !validPlatform(t.Platform) {
				continue
			}
			a, err := s.socialAccount(ctx, t.Platform)
			if err != nil {
				return err
			}
			switch {
			case !a.Connected:
				errs[key] = "Akkaunt ulanmagan — Akkauntlar sahifasida ulang"
			case a.Problem == "token_invalid":
				errs[key] = "Akkauntni qayta ulang"
			case t.Platform == social.TikTok && !a.private() && t.Options[ttPrivacyKey] == nil:
				errs[key] = "TikTok: «Kim ko‘radi»ni tanlang"
			}
		}
	}
	if len(errs) > 0 {
		return httpx.Validation(errs)
	}
	return nil
}

// checkTarget checks one platform; "" = fine.
func checkTarget(t *socialTargetIn, caption string, media []social.Media, videos, images int, final bool) string {
	one := len(media) == 1
	var v *social.Media
	if videos > 0 {
		for i := range media {
			if media[i].Kind == "video" {
				v = &media[i]
				break
			}
		}
	}
	switch t.Platform {
	case social.Instagram:
		if runes(caption) > captionMaxIG {
			return fmt.Sprintf("Instagram: matn %d belgidan oshmasin", captionMaxIG)
		}
		if !final {
			return ""
		}
		switch t.Format {
		case "reels":
			if !one || videos != 1 {
				return "Reels uchun bitta video kerak"
			}
			if v.Duration > reelsMaxSec {
				return "Reels 15 daqiqadan oshmasin"
			}
		case "post":
			if !one || images != 1 {
				return "Post uchun bitta rasm kerak (video Reels bo‘lib chiqadi)"
			}
		case "stories":
			if !one {
				return "Stories uchun bitta rasm yoki video"
			}
			if v != nil && v.Duration > storyMaxSec {
				return "Stories videosi 60 soniyadan oshmasin"
			}
		case "carousel":
			if len(media) < carouselMin || len(media) > carouselMax {
				return "Karusel uchun 2–10 ta rasm yoki video"
			}
		}
	case social.YouTube:
		if runes(caption) > captionMaxYT {
			return fmt.Sprintf("YouTube: tavsif %d belgidan oshmasin", captionMaxYT)
		}
		if runes(t.Title) > ytTitleMax {
			return fmt.Sprintf("YouTube: sarlavha %d belgidan oshmasin", ytTitleMax)
		}
		if strings.ContainsAny(t.Title, "<>") {
			return "YouTube: sarlavhada < va > bo‘lmasin"
		}
		if p, ok := t.Options["privacy"].(string); ok && !ytPrivacy[p] {
			return "YouTube: ko‘rinish noto‘g‘ri"
		}
		if !final {
			return ""
		}
		if t.Title == "" {
			return "YouTube: sarlavha majburiy"
		}
		if !one || videos != 1 {
			return "YouTube uchun bitta video kerak"
		}
		if t.Format == "shorts" {
			if v.Duration > shortsMaxSec {
				return "Shorts 3 daqiqadan oshmasin — «Video» formatini tanlang"
			}
			if v.Width > 0 && v.Height > 0 && v.Width > v.Height {
				return "Shorts vertikal yoki kvadrat bo‘lishi kerak — «Video» formatini tanlang"
			}
		}
	case social.TikTok:
		if runes(caption) > captionMaxTT {
			return fmt.Sprintf("TikTok: matn %d belgidan oshmasin", captionMaxTT)
		}
		if p, ok := t.Options[ttPrivacyKey].(string); ok && !ttPrivacy[p] {
			return "TikTok: «Kim ko‘radi» noto‘g‘ri"
		}
		if !final {
			return ""
		}
		switch t.Format {
		case "video":
			if !one || videos != 1 {
				return "TikTok video uchun bitta video kerak"
			}
		case "photo":
			if images == 0 || videos > 0 || len(media) > ttPhotosMax {
				return "TikTok foto uchun 1–35 ta rasm (video bo‘lmasin)"
			}
		}
	}
	return ""
}

// ---------- create / update ----------

func (s *Server) socialCreatePost(w http.ResponseWriter, r *http.Request) {
	var in socialPostIn
	if err := httpx.Decode(r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	id, err := s.saveSocialPost(r, 0, &in)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	p, err := s.socialPostByID(r.Context(), id, true)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, p)
}

func (s *Server) socialUpdatePost(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var in socialPostIn
	if err := httpx.Decode(r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if _, err := s.saveSocialPost(r, id, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	p, err := s.socialPostByID(r.Context(), id, true)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	httpx.JSON(w, 200, p)
}

// saveSocialPost creates (id 0) or replaces a post that has not started.
func (s *Server) saveSocialPost(r *http.Request, id int64, in *socialPostIn) (int64, error) {
	ctx := r.Context()
	final := in.Action == "now" || in.Action == "schedule"
	if in.Action != "draft" && !final {
		return 0, httpx.BadRequest("action: draft, now yoki schedule")
	}
	if err := s.checkSocial(ctx, in, final); err != nil {
		return 0, err
	}
	var when *time.Time
	if final {
		now := time.Now()
		when = &now
		if in.Action == "schedule" {
			if in.ScheduledAt == nil {
				return 0, httpx.Validation(map[string]any{"scheduled_at": "Sana va vaqtni tanlang"})
			}
			if in.ScheduledAt.After(now.AddDate(1, 0, 0)) {
				return 0, httpx.Validation(map[string]any{"scheduled_at": "Bir yildan uzoq bo‘lmasin"})
			}
			if in.ScheduledAt.After(now) {
				when = in.ScheduledAt
			}
		}
	}
	// private posts: TikTok must be SELF_ONLY until the audit
	accts := map[string]*socialAccount{}
	for _, t := range in.Targets {
		a, err := s.socialAccount(ctx, t.Platform)
		if err != nil {
			return 0, err
		}
		accts[t.Platform] = a
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	media, _ := json.Marshal(in.Media)
	uid := claimsFrom(ctx).UserID
	if id == 0 {
		if err := tx.QueryRowContext(ctx, `INSERT INTO social_posts (caption, media, cover_ms, match_id, team_id, scheduled_at, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, in.Caption, media, in.CoverMS, in.MatchID, in.TeamID, when, uid).Scan(&id); err != nil {
			return 0, socialFKErr(err)
		}
	} else {
		var busy bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM social_targets WHERE post_id = $1 AND state NOT IN ('draft', 'scheduled'))
			FROM social_posts WHERE id = $1 FOR UPDATE`, id).Scan(&busy)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, httpx.ErrNotFound
		}
		if err != nil {
			return 0, err
		}
		if busy {
			return 0, httpx.NewError(http.StatusConflict, "conflict", "Post joylanishni boshlagan — uni endi tahrirlab bo‘lmaydi")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE social_posts SET caption = $2, media = $3, cover_ms = $4, match_id = $5, team_id = $6,
			scheduled_at = $7, updated_at = now() WHERE id = $1`, id, in.Caption, media, in.CoverMS, in.MatchID, in.TeamID, when); err != nil {
			return 0, socialFKErr(err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM social_targets WHERE post_id = $1`, id); err != nil {
			return 0, err
		}
	}
	state := "draft"
	if final {
		state = "scheduled"
	}
	for _, t := range in.Targets {
		opts := t.Options
		if t.Platform == social.TikTok && accts[t.Platform].private() {
			opts[ttPrivacyKey] = "SELF_ONLY"
		}
		ob, _ := json.Marshal(opts)
		if _, err := tx.ExecContext(ctx, `INSERT INTO social_targets (post_id, platform, format, caption, title, options, state, next_try_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, id, t.Platform, t.Format, t.Caption, t.Title, ob, state, when); err != nil {
			return 0, err
		}
	}
	if final {
		text := "Navbatga qo‘yildi"
		if when != nil && time.Until(*when) > time.Minute {
			text = "Rejalashtirildi: " + when.In(tashkent).Format("02.01.2006 15:04")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO social_log (post_id, level, text) VALUES ($1, 'info', $2)`, id, text); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	action := "update"
	if in.Action != "draft" {
		action = in.Action
	}
	s.audit(r, action, "social_post", id, map[string]any{"targets": len(in.Targets)})
	if final {
		for _, t := range in.Targets {
			s.soc.poke(t.Platform)
		}
	}
	return id, nil
}

func socialFKErr(err error) error {
	if strings.Contains(err.Error(), "foreign key") {
		return httpx.Validation(map[string]any{"match_id": "Match yoki jamoa topilmadi"})
	}
	return err
}

// socialCancelPost returns scheduled platforms to the draft.
func (s *Server) socialCancelPost(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	res, err := s.DB.ExecContext(r.Context(), `UPDATE social_targets SET state = 'draft', next_try_at = NULL, updated_at = now()
		WHERE post_id = $1 AND state = 'scheduled'`, id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "conflict", "Bekor qiladigan rejalashtirilgan platforma yo‘q"))
		return
	}
	_, _ = s.DB.ExecContext(r.Context(), `UPDATE social_posts SET scheduled_at = NULL, updated_at = now() WHERE id = $1
		AND NOT EXISTS (SELECT 1 FROM social_targets WHERE post_id = $1 AND state <> 'draft')`, id)
	s.socialLog(r.Context(), id, "", "info", "Reja bekor qilindi — qoralamaga qaytdi")
	s.audit(r, "cancel", "social_post", id, nil)
	s.socialPost(w, r)
}

// socialRetryPost queues failed platforms (or one) again.
func (s *Server) socialRetryPost(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var body struct {
		Platform string `json:"platform"`
	}
	_ = httpx.Decode(r, &body)
	rows, err := s.DB.QueryContext(r.Context(), `UPDATE social_targets SET state = 'scheduled', attempts = 0, next_try_at = now(), error = '',
			progress = CASE WHEN progress ? 'remote_id' THEN progress ELSE '{}' END, updated_at = now()
		WHERE post_id = $1 AND state = 'failed' AND ($2 = '' OR platform = $2) RETURNING platform`, id, body.Platform)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var plats []string
	for rows.Next() {
		var p string
		if rows.Scan(&p) == nil {
			plats = append(plats, p)
		}
	}
	rows.Close()
	if len(plats) == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "conflict", "Qayta urinadigan xato yo‘q"))
		return
	}
	for _, p := range plats {
		s.socialLog(r.Context(), id, p, "info", "Qayta urinish so‘raldi")
		s.soc.poke(p)
	}
	s.audit(r, "retry", "social_post", id, map[string]any{"platforms": plats})
	s.socialPost(w, r)
}

func (s *Server) socialDeletePost(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var media []byte
	err = s.DB.QueryRowContext(r.Context(), `DELETE FROM social_posts p WHERE id = $1
		AND NOT EXISTS (SELECT 1 FROM social_targets WHERE post_id = p.id AND state = 'publishing') RETURNING media`, id).Scan(&media)
	if errors.Is(err, sql.ErrNoRows) {
		var exists bool
		_ = s.DB.QueryRowContext(r.Context(), `SELECT EXISTS (SELECT 1 FROM social_posts WHERE id = $1)`, id).Scan(&exists)
		if exists {
			httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "conflict", "Post hozir joylanmoqda — tugashini kuting"))
		} else {
			httpx.Fail(w, r, httpx.ErrNotFound)
		}
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var list []social.Media
	_ = json.Unmarshal(media, &list)
	for _, m := range list {
		s.removeSocialFile(r.Context(), m.URL)
	}
	s.audit(r, "delete", "social_post", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

// removeSocialFile deletes a post file no other post uses.
func (s *Server) removeSocialFile(ctx context.Context, u string) {
	name, ok := socialFile(u)
	if !ok {
		return
	}
	var used bool
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM social_posts WHERE NOT files_removed AND media::text LIKE '%' || $1 || '%')`, name).Scan(&used); err != nil || used {
		return
	}
	_ = os.Remove(filepath.Join(s.socialDir(), name))
}

func (s *Server) socialLog(ctx context.Context, postID int64, platform, level, text string) {
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO social_log (post_id, platform, level, text) VALUES ($1, $2, $3, $4)`, postID, platform, level, text)
}

// publicMatchSocial lists the match's public posts (published, not private)
// for the «Ijtimoiy tarmoqlarda» block of the match page.
func (s *Server) publicMatchSocial(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	type item struct {
		Platform    string    `json:"platform"`
		Format      string    `json:"format"`
		URL         string    `json:"url"`
		PublishedAt time.Time `json:"published_at"`
	}
	rows, err := s.DB.QueryContext(r.Context(), `SELECT t.platform, t.format, t.remote_url, t.published_at
		FROM social_targets t JOIN social_posts p ON p.id = t.post_id
		WHERE p.match_id = $1 AND t.state = 'published' AND t.remote_url <> '' AND coalesce(t.options->>'privacy', 'public') IN ('public', 'PUBLIC_TO_EVERYONE')
		ORDER BY t.published_at DESC LIMIT 30`, id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	defer rows.Close()
	list := []item{}
	for rows.Next() {
		var it item
		if rows.Scan(&it.Platform, &it.Format, &it.URL, &it.PublishedAt) == nil {
			list = append(list, it)
		}
	}
	w.Header().Set("Cache-Control", "public, max-age=60")
	httpx.JSON(w, 200, list)
}
