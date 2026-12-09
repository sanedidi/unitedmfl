package api

// Ijtimoiy tarmoqlar — the league's Instagram, YouTube and TikTok accounts.
//
// An administrator connects each account once through the platform's own
// consent page (OAuth); the tokens are kept AES-GCM encrypted. Posts are
// published by the worker in social_worker.go. YouTube and TikTok publish
// privately until the league's developer apps pass their audits; an
// administrator ticks «Audit o‘tdi» on the account once that happens.

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lib/pq"

	"github.com/sanedidi/unitedmfl/backend/internal/auth"
	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
	"github.com/sanedidi/unitedmfl/backend/internal/social"
)

type socialSvc struct {
	aead   cipher.AEAD
	client *social.Client
	wake   map[string]chan struct{}
	tokMu  sync.Mutex // token refresh, one at a time

	creatorMu sync.Mutex // TikTok creator info, cached briefly
	creator   *social.CreatorInfo
	creatorAt time.Time
}

func newSocialSvc(secret []byte, creds social.Creds, apiURL string) *socialSvc {
	key := sha256.Sum256(append([]byte("social:"), secret...))
	block, _ := aes.NewCipher(key[:])
	aead, _ := cipher.NewGCM(block)
	hosts := social.DefaultHosts()
	if apiURL != "" {
		hosts = social.HostsFrom(apiURL)
	}
	k := &socialSvc{aead: aead, client: social.New(hosts, creds), wake: map[string]chan struct{}{}}
	for _, p := range social.Platforms {
		k.wake[p] = make(chan struct{}, 1)
	}
	return k
}

func (k *socialSvc) poke(platform string) {
	if ch := k.wake[platform]; ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (k *socialSvc) seal(plain string) ([]byte, error) {
	if plain == "" {
		return nil, nil
	}
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return k.aead.Seal(nonce, nonce, []byte(plain), nil), nil
}

func (k *socialSvc) open(box []byte) (string, error) {
	if len(box) == 0 {
		return "", nil
	}
	n := k.aead.NonceSize()
	if len(box) < n {
		return "", errors.New("bad ciphertext")
	}
	out, err := k.aead.Open(nil, box[:n], box[n:], nil)
	return string(out), err
}

// ---------- accounts ----------

type socialAccount struct {
	Platform       string     `json:"platform"`
	Configured     bool       `json:"configured"` // app keys are set on the server
	Connected      bool       `json:"connected"`
	API            string     `json:"api,omitempty"`
	AccountID      string     `json:"account_id"`
	Username       string     `json:"username"`
	DisplayName    string     `json:"display_name"`
	Avatar         string     `json:"avatar"`
	Scopes         []string   `json:"scopes"`
	Audited        bool       `json:"audited"`
	Problem        string     `json:"problem"`
	LastError      string     `json:"last_error"`
	ExpiresAt      *time.Time `json:"expires_at"`
	RefreshExpires *time.Time `json:"refresh_expires_at"`
	ConnectedAt    *time.Time `json:"connected_at"`
	ConnectedBy    string     `json:"connected_by"`

	tok social.Token
}

func (a *socialAccount) profile() social.Profile {
	return social.Profile{ID: a.AccountID, Username: a.Username, Name: a.DisplayName, Avatar: a.Avatar}
}

// needsAudit: posts come out private until the platform audits the app.
func (a *socialAccount) private() bool { return a.Platform != social.Instagram && !a.Audited }

func (s *Server) socialAccount(ctx context.Context, platform string) (*socialAccount, error) {
	a := &socialAccount{Platform: platform, Configured: s.soc.client.Creds.Configured(platform), Scopes: []string{}}
	var access, refresh []byte
	var by sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT a.api, a.account_id, a.username, a.display_name, a.avatar_url, a.access_enc, a.refresh_enc,
			a.access_expires_at, a.refresh_expires_at, a.scopes, a.audited, a.problem, a.last_error, a.connected_at, u.name
		FROM social_accounts a LEFT JOIN users u ON u.id = a.connected_by WHERE a.platform = $1`, platform).
		Scan(&a.API, &a.AccountID, &a.Username, &a.DisplayName, &a.Avatar, &access, &refresh,
			&a.ExpiresAt, &a.RefreshExpires, pq.Array(&a.Scopes), &a.Audited, &a.Problem, &a.LastError, &a.ConnectedAt, &by)
	if errors.Is(err, sql.ErrNoRows) {
		return a, nil
	}
	if err != nil {
		return nil, err
	}
	a.ConnectedBy = by.String
	if a.tok.Access, err = s.soc.open(access); err != nil {
		a.Problem = "token_invalid"
	}
	a.tok.Refresh, _ = s.soc.open(refresh)
	a.tok.API = a.API
	if a.ExpiresAt != nil {
		a.tok.Expires = *a.ExpiresAt
	}
	if a.RefreshExpires != nil {
		a.tok.RefreshExpires = *a.RefreshExpires
	}
	a.tok.Scopes = a.Scopes
	a.Connected = a.tok.Access != ""
	return a, nil
}

// saveSocialToken stores tokens and, when p is given, the account.
func (s *Server) saveSocialToken(ctx context.Context, platform string, tok social.Token, p *social.Profile, by *int64) error {
	access, err := s.soc.seal(tok.Access)
	if err != nil {
		return err
	}
	refresh, err := s.soc.seal(tok.Refresh)
	if err != nil {
		return err
	}
	exp, rexp := zeroNil(tok.Expires), zeroNil(tok.RefreshExpires)
	scopes := tok.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	if p == nil {
		_, err = s.DB.ExecContext(ctx, `UPDATE social_accounts SET access_enc = $2, refresh_enc = $3, access_expires_at = $4,
			refresh_expires_at = coalesce($5, refresh_expires_at), problem = '', last_error = '', updated_at = now() WHERE platform = $1`,
			platform, access, refresh, exp, rexp)
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO social_accounts (platform, api, account_id, username, display_name, avatar_url,
			access_enc, refresh_enc, access_expires_at, refresh_expires_at, scopes, problem, last_error, connected_by, connected_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, '', '', $12, now(), now())
		ON CONFLICT (platform) DO UPDATE SET api = EXCLUDED.api, account_id = EXCLUDED.account_id, username = EXCLUDED.username,
			display_name = EXCLUDED.display_name, avatar_url = EXCLUDED.avatar_url, access_enc = EXCLUDED.access_enc,
			refresh_enc = EXCLUDED.refresh_enc, access_expires_at = EXCLUDED.access_expires_at,
			refresh_expires_at = EXCLUDED.refresh_expires_at, scopes = EXCLUDED.scopes, problem = '', last_error = '',
			connected_by = EXCLUDED.connected_by, connected_at = now(), updated_at = now()`,
		platform, tok.API, p.ID, p.Username, p.Name, p.Avatar, access, refresh, exp, rexp, pq.Array(scopes), by)
	return err
}

func zeroNil(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func (s *Server) setSocialProblem(ctx context.Context, platform, problem, msg string) {
	_, _ = s.DB.ExecContext(ctx, `UPDATE social_accounts SET problem = $2, last_error = $3, updated_at = now() WHERE platform = $1`, platform, problem, msg)
}

// freshSocialToken refreshes the account's token when it is due.
func (s *Server) freshSocialToken(ctx context.Context, a *socialAccount) error {
	s.soc.tokMu.Lock()
	defer s.soc.tokMu.Unlock()
	tok, changed, err := s.soc.client.Refresh(ctx, a.Platform, a.tok)
	if err != nil {
		if social.IsAuth(err) {
			s.setSocialProblem(ctx, a.Platform, "token_invalid", socialErrText(err))
			a.Problem = "token_invalid"
		}
		return err
	}
	if changed {
		if err := s.saveSocialToken(ctx, a.Platform, tok, nil, nil); err != nil {
			return err
		}
		a.tok = tok
		if !tok.Expires.IsZero() {
			a.ExpiresAt = &tok.Expires
		}
	}
	return nil
}

func validPlatform(p string) bool {
	for _, x := range social.Platforms {
		if x == p {
			return true
		}
	}
	return false
}

func (s *Server) socialRedirect(platform string) string {
	return s.Cfg.AdminURL + "/api/v1/social/oauth/" + platform + "/callback"
}

// httpsURL: the platforms call back and download over https (localhost is fine for a local run).
func httpsURL(u string) bool {
	return strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://localhost") || strings.HasPrefix(u, "http://127.0.0.1")
}

// adminOnly: connecting accounts is for the administrator role.
func adminOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c := claimsFrom(r.Context()); c == nil || c.Role != auth.RoleAdmin {
			httpx.Fail(w, r, httpx.NewError(http.StatusForbidden, "forbidden", "Akkauntlarni faqat administrator ulaydi"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) mountSocial(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(s.can(auth.Key(auth.PermSocial, auth.ActView)))
		r.Get("/social/accounts", s.socialAccounts)
		r.Get("/social/instagram/limit", s.socialIGLimit)
		r.Get("/social/youtube/playlists", s.socialYTPlaylists)
		r.Get("/social/tiktok/creator", s.socialTTCreator)
		r.Get("/social/posts", s.socialPosts)
		r.Get("/social/posts/{id}", s.socialPost)
		r.Get("/social/options", s.socialOptions)
	})
	r.Group(func(r chi.Router) {
		r.Use(adminOnly)
		r.Post("/social/accounts/{platform}/connect", s.socialConnect)
		r.Post("/social/accounts/instagram/use-feed", s.socialUseFeed)
		r.Patch("/social/accounts/{platform}", s.socialPatchAccount)
		r.Delete("/social/accounts/{platform}", s.socialDisconnect)
	})
	create := auth.Key(auth.PermSocial, auth.ActCreate)
	change := auth.Key(auth.PermSocial, auth.ActEdit)
	r.With(s.canAny(create, change)).Post("/social/media", s.socialUpload)
	r.With(s.can(create)).Post("/social/posts", s.socialCreatePost)
	r.With(s.can(change)).Put("/social/posts/{id}", s.socialUpdatePost)
	r.With(s.can(change)).Post("/social/posts/{id}/cancel", s.socialCancelPost)
	r.With(s.can(change)).Post("/social/posts/{id}/retry", s.socialRetryPost)
	r.With(s.can(auth.Key(auth.PermSocial, auth.ActDelete))).Delete("/social/posts/{id}", s.socialDeletePost)
}

type socialSetup struct {
	AdminURL  string            `json:"admin_url"`
	MediaURL  string            `json:"media_url"`
	AdminOK   bool              `json:"admin_ok"`
	MediaOK   bool              `json:"media_ok"`
	Redirects map[string]string `json:"redirects"`
}

func (s *Server) socialSetup() socialSetup {
	st := socialSetup{AdminURL: s.Cfg.AdminURL, MediaURL: s.Cfg.SocialMediaURL, AdminOK: httpsURL(s.Cfg.AdminURL),
		MediaOK: httpsURL(s.Cfg.SocialMediaURL), Redirects: map[string]string{}}
	for _, p := range social.Platforms {
		if s.Cfg.AdminURL != "" {
			st.Redirects[p] = s.socialRedirect(p)
		}
	}
	return st
}

func (s *Server) socialAccounts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list := []*socialAccount{}
	for _, p := range social.Platforms {
		a, err := s.socialAccount(ctx, p)
		if err != nil {
			httpx.Fail(w, r, err)
			return
		}
		list = append(list, a)
	}
	// the Instagram feed (Instagram page) may already hold a token of the same account
	feed := map[string]any{"available": false}
	var tok, user string
	if err := s.DB.QueryRowContext(ctx, `SELECT access_token, username FROM instagram_account WHERE id = 1`).Scan(&tok, &user); err == nil && tok != "" {
		feed = map[string]any{"available": true, "username": user}
	}
	// uploads in the last 24 hours (YouTube: 100 videos.insert calls a day by default)
	used := map[string]int{}
	rows, err := s.DB.QueryContext(ctx, `SELECT platform, count(*) FROM social_targets
		WHERE published_at > now() - interval '24 hours' GROUP BY platform`)
	if err == nil {
		for rows.Next() {
			var p string
			var n int
			if rows.Scan(&p, &n) == nil {
				used[p] = n
			}
		}
		rows.Close()
	}
	c := claimsFrom(ctx)
	httpx.JSON(w, 200, map[string]any{"accounts": list, "setup": s.socialSetup(), "instagram_feed": feed,
		"used_24h": used, "can_connect": c != nil && c.Role == auth.RoleAdmin})
}

func (s *Server) socialConnect(w http.ResponseWriter, r *http.Request) {
	platform := chi.URLParam(r, "platform")
	if !validPlatform(platform) {
		httpx.Fail(w, r, httpx.ErrNotFound)
		return
	}
	if !s.soc.client.Creds.Configured(platform) {
		httpx.Fail(w, r, httpx.BadRequest("Serverda bu platforma ilovasining kalitlari kiritilmagan (.env)"))
		return
	}
	if !httpsURL(s.Cfg.AdminURL) {
		httpx.Fail(w, r, httpx.BadRequest("ADMIN_PUBLIC_URL https:// manzil bo‘lishi kerak"))
		return
	}
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	state := hex.EncodeToString(b)
	c := claimsFrom(r.Context())
	_, _ = s.DB.ExecContext(r.Context(), `DELETE FROM social_oauth_states WHERE created_at < now() - interval '1 hour'`)
	if _, err := s.DB.ExecContext(r.Context(), `INSERT INTO social_oauth_states (state, platform, user_id) VALUES ($1, $2, $3)`, state, platform, c.UserID); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	u, err := s.soc.client.AuthURL(platform, s.socialRedirect(platform), state)
	if err != nil {
		httpx.Fail(w, r, httpx.BadRequest(err.Error()))
		return
	}
	httpx.JSON(w, 200, map[string]string{"url": u})
}

// socialCallback is where the platform sends the administrator back.
func (s *Server) socialCallback(w http.ResponseWriter, r *http.Request) {
	platform := chi.URLParam(r, "platform")
	back := func(q url.Values) {
		http.Redirect(w, r, s.Cfg.AdminURL+"/social/accounts?"+q.Encode(), http.StatusFound)
	}
	if !validPlatform(platform) || s.Cfg.AdminURL == "" {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	state := q.Get("state")
	var userID int64
	var saved string
	err := s.DB.QueryRowContext(r.Context(), `DELETE FROM social_oauth_states WHERE state = $1 AND created_at > now() - interval '1 hour'
		RETURNING user_id, platform`, state).Scan(&userID, &saved)
	if err != nil || saved != platform {
		back(url.Values{"platform": {platform}, "error": {"Havola eskirgan — «Ulash»ni qaytadan bosing"}})
		return
	}
	if e := q.Get("error"); e != "" {
		msg := q.Get("error_description")
		if msg == "" {
			msg = q.Get("error_reason")
		}
		if msg == "" {
			msg = e
		}
		back(url.Values{"platform": {platform}, "error": {"Ruxsat berilmadi: " + msg}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	tok, prof, err := s.soc.client.Exchange(ctx, platform, q.Get("code"), s.socialRedirect(platform))
	if err != nil {
		slog.Warn("social connect", "platform", platform, "err", err)
		back(url.Values{"platform": {platform}, "error": {socialErrText(err)}})
		return
	}
	if err := s.saveSocialToken(ctx, platform, tok, &prof, &userID); err != nil {
		back(url.Values{"platform": {platform}, "error": {"Saqlab bo‘lmadi"}})
		return
	}
	s.soc.creatorMu.Lock()
	s.soc.creator = nil
	s.soc.creatorMu.Unlock()
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO audit_log(user_id, action, entity, entity_id, data) VALUES ($1, 'connect', 'social_account', 0, $2)`,
		userID, `{"platform":"`+platform+`","username":"`+strings.ReplaceAll(prof.Username, `"`, ``)+`"}`)
	s.soc.poke(platform)
	back(url.Values{"connected": {platform}})
}

// socialUseFeed takes the token of the Instagram feed (Instagram page).
func (s *Server) socialUseFeed(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var api, token, igID string
	var exp sql.NullTime
	if err := s.DB.QueryRowContext(ctx, `SELECT api, access_token, ig_user_id, token_expires_at FROM instagram_account WHERE id = 1`).
		Scan(&api, &token, &igID, &exp); err != nil || token == "" {
		httpx.Fail(w, r, httpx.BadRequest("Instagram lentasi ulanmagan"))
		return
	}
	tok := social.Token{Access: token, API: api}
	if exp.Valid {
		tok.Expires = exp.Time
	}
	prof, err := s.soc.client.IGProfile(ctx, tok, igID)
	if err != nil {
		httpx.Fail(w, r, httpx.BadRequest(socialErrText(err)))
		return
	}
	c := claimsFrom(ctx)
	if err := s.saveSocialToken(ctx, social.Instagram, tok, &prof, &c.UserID); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.audit(r, "connect", "social_account", 0, map[string]any{"platform": social.Instagram, "from": "feed", "username": prof.Username})
	s.socialAccounts(w, r)
}

func (s *Server) socialPatchAccount(w http.ResponseWriter, r *http.Request) {
	platform := chi.URLParam(r, "platform")
	var body struct {
		Audited *bool `json:"audited"`
	}
	if err := httpx.Decode(r, &body); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if !validPlatform(platform) || body.Audited == nil {
		httpx.Fail(w, r, httpx.BadRequest("audited kerak"))
		return
	}
	res, err := s.DB.ExecContext(r.Context(), `UPDATE social_accounts SET audited = $2, updated_at = now() WHERE platform = $1`, platform, *body.Audited)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.Fail(w, r, httpx.BadRequest("Akkaunt ulanmagan"))
		return
	}
	s.audit(r, "update", "social_account", 0, map[string]any{"platform": platform, "audited": *body.Audited})
	s.socialAccounts(w, r)
}

func (s *Server) socialDisconnect(w http.ResponseWriter, r *http.Request) {
	platform := chi.URLParam(r, "platform")
	if !validPlatform(platform) {
		httpx.Fail(w, r, httpx.ErrNotFound)
		return
	}
	if _, err := s.DB.ExecContext(r.Context(), `DELETE FROM social_accounts WHERE platform = $1`, platform); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.audit(r, "disconnect", "social_account", 0, map[string]any{"platform": platform})
	s.socialAccounts(w, r)
}

// connected loads a connected account or answers an error.
func (s *Server) socialConnected(ctx context.Context, platform string) (*socialAccount, error) {
	a, err := s.socialAccount(ctx, platform)
	if err != nil {
		return nil, err
	}
	if !a.Connected {
		return nil, httpx.BadRequest("Akkaunt ulanmagan")
	}
	if err := s.freshSocialToken(ctx, a); err != nil {
		return nil, httpx.BadRequest(socialErrText(err))
	}
	return a, nil
}

func (s *Server) socialIGLimit(w http.ResponseWriter, r *http.Request) {
	a, err := s.socialConnected(r.Context(), social.Instagram)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	used, total, err := s.soc.client.IGPublishLimit(r.Context(), a.tok, a.profile())
	if err != nil {
		httpx.Fail(w, r, httpx.BadRequest(socialErrText(err)))
		return
	}
	httpx.JSON(w, 200, map[string]int{"used": used, "total": total})
}

func (s *Server) socialYTPlaylists(w http.ResponseWriter, r *http.Request) {
	a, err := s.socialConnected(r.Context(), social.YouTube)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	list, err := s.soc.client.YTPlaylists(r.Context(), a.tok)
	if err != nil {
		httpx.Fail(w, r, httpx.BadRequest(socialErrText(err)))
		return
	}
	httpx.JSON(w, 200, list)
}

// socialTTCreator: TikTok requires the composer to show the creator's current
// options (privacy levels, disabled interactions, max duration).
func (s *Server) socialTTCreator(w http.ResponseWriter, r *http.Request) {
	s.soc.creatorMu.Lock()
	if s.soc.creator != nil && time.Since(s.soc.creatorAt) < time.Minute {
		ci := *s.soc.creator
		s.soc.creatorMu.Unlock()
		httpx.JSON(w, 200, ci)
		return
	}
	s.soc.creatorMu.Unlock()
	a, err := s.socialConnected(r.Context(), social.TikTok)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	ci, err := s.soc.client.TTCreator(r.Context(), a.tok)
	if err != nil {
		if social.IsAuth(err) {
			s.setSocialProblem(r.Context(), social.TikTok, "token_invalid", socialErrText(err))
		}
		httpx.Fail(w, r, httpx.BadRequest(socialErrText(err)))
		return
	}
	s.soc.creatorMu.Lock()
	s.soc.creator, s.soc.creatorAt = &ci, time.Now()
	s.soc.creatorMu.Unlock()
	httpx.JSON(w, 200, ci)
}

// socialErrText is a platform error for people.
func socialErrText(err error) string {
	var e *social.Error
	if errors.As(err, &e) {
		name := map[string]string{social.Instagram: "Instagram", social.YouTube: "YouTube", social.TikTok: "TikTok"}[e.Platform]
		msg := e.Msg
		switch {
		case e.Auth:
			msg = "token yaroqsiz yoki muddati tugagan — akkauntni qayta ulang"
			if e.Msg != "" {
				msg += " (" + e.Msg + ")"
			}
		case e.Code == "quotaExceeded" || e.Code == "uploadLimitExceeded":
			msg = "YouTube kunlik kvotasi tugadi — ertaga qayta urinib ko‘ring"
		case msg == "":
			msg = e.Code
		}
		return name + ": " + msg
	}
	if err == nil {
		return ""
	}
	return err.Error()
}
