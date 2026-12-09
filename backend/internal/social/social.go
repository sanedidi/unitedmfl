// Package social publishes posts to the league's Instagram, YouTube and TikTok
// accounts: OAuth connection, token refresh and the publishing steps of each
// platform. It knows nothing about the database; internal/api stores tokens,
// posts and progress and drives the steps.
package social

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	Instagram = "instagram"
	YouTube   = "youtube"
	TikTok    = "tiktok"
)

// Platforms in display order.
var Platforms = []string{Instagram, YouTube, TikTok}

// Formats each platform accepts.
var Formats = map[string][]string{
	Instagram: {"reels", "post", "stories", "carousel"},
	YouTube:   {"shorts", "video"},
	TikTok:    {"video", "photo"},
}

// ValidFormat tells whether format belongs to platform.
func ValidFormat(platform, format string) bool {
	for _, f := range Formats[platform] {
		if f == format {
			return true
		}
	}
	return false
}

// Hosts are the API origins; tests point all of them at one fake server.
type Hosts struct {
	IGGraph     string // graph.instagram.com (Instagram Login tokens)
	FBGraph     string // graph.facebook.com (Facebook Login / system-user tokens)
	IGAuth      string // www.instagram.com (authorize page)
	IGToken     string // api.instagram.com (code exchange)
	GoogleAuth  string
	GoogleToken string
	YouTube     string // www.googleapis.com (data + upload)
	TikTokAuth  string
	TikTokAPI   string
}

func DefaultHosts() Hosts {
	return Hosts{
		IGGraph:     "https://graph.instagram.com",
		FBGraph:     "https://graph.facebook.com",
		IGAuth:      "https://www.instagram.com",
		IGToken:     "https://api.instagram.com",
		GoogleAuth:  "https://accounts.google.com",
		GoogleToken: "https://oauth2.googleapis.com",
		YouTube:     "https://www.googleapis.com",
		TikTokAuth:  "https://www.tiktok.com",
		TikTokAPI:   "https://open.tiktokapis.com",
	}
}

// HostsFrom points every host at base (tests).
func HostsFrom(base string) Hosts {
	b := strings.TrimRight(base, "/")
	return Hosts{IGGraph: b + "/ig", FBGraph: b + "/fb", IGAuth: b + "/igauth", IGToken: b + "/igtoken",
		GoogleAuth: b + "/gauth", GoogleToken: b + "/gtoken", YouTube: b + "/yt", TikTokAuth: b + "/ttauth", TikTokAPI: b + "/tt"}
}

// Creds are the app credentials from the developer consoles.
type Creds struct {
	IGAppID, IGAppSecret    string
	GoogleID, GoogleSecret  string
	TikTokKey, TikTokSecret string
}

// Configured tells whether the app credentials of platform are set.
func (c Creds) Configured(platform string) bool {
	switch platform {
	case Instagram:
		return c.IGAppID != "" && c.IGAppSecret != ""
	case YouTube:
		return c.GoogleID != "" && c.GoogleSecret != ""
	case TikTok:
		return c.TikTokKey != "" && c.TikTokSecret != ""
	}
	return false
}

// Client talks to the platforms.
type Client struct {
	Hosts Hosts
	Creds Creds
	HTTP  *http.Client // API calls (short)
	Up    *http.Client // file uploads (bounded by the context only)
	Sleep func(ctx context.Context, d time.Duration) error
}

func New(h Hosts, c Creds) *Client {
	return &Client{Hosts: h, Creds: c, HTTP: &http.Client{Timeout: 60 * time.Second}, Up: &http.Client{}, Sleep: sleepCtx}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Token is an OAuth token pair.
type Token struct {
	Access         string    `json:"-"`
	Refresh        string    `json:"-"`
	Expires        time.Time `json:"expires"`         // zero = does not expire
	RefreshExpires time.Time `json:"refresh_expires"` // zero = unknown / does not expire
	Scopes         []string  `json:"scopes"`
	API            string    `json:"api"` // Instagram: "instagram" (Instagram Login) or "facebook"
}

// Profile is the connected account.
type Profile struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Avatar   string `json:"avatar"`
}

// Error is a platform failure.
type Error struct {
	Platform string
	Status   int
	Code     string
	Msg      string
	Auth     bool // the token is refused: reconnect the account
	Retry    bool // temporary: try again later
}

func (e *Error) Error() string {
	m := e.Msg
	if m == "" {
		m = e.Code
	}
	if e.Code != "" && e.Msg != "" && !strings.Contains(e.Msg, e.Code) {
		m = e.Code + ": " + e.Msg
	}
	return fmt.Sprintf("%s: %s", e.Platform, m)
}

// IsAuth tells whether err means the account must be reconnected.
func IsAuth(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Auth
}

// IsRetry tells whether err is temporary.
func IsRetry(err error) bool {
	var e *Error
	if errors.As(err, &e) {
		return e.Retry
	}
	// network failures, timeouts
	return err != nil && !errors.Is(err, context.Canceled)
}

// Media is one file of a post. URL is public (Instagram and TikTok photos fetch
// it themselves); Open reads the local copy (YouTube and TikTok video uploads).
type Media struct {
	Kind     string                            `json:"kind"` // image or video
	URL      string                            `json:"url"`
	Mime     string                            `json:"mime"`
	Size     int64                             `json:"size"`
	Width    int                               `json:"width"`
	Height   int                               `json:"height"`
	Duration float64                           `json:"duration"` // seconds, videos
	Name     string                            `json:"name"`
	Open     func() (io.ReadSeekCloser, error) `json:"-"`
}

// Job is what one platform publishes.
type Job struct {
	Format  string
	Caption string
	Title   string // YouTube
	Media   []Media
	CoverMS int
	Options map[string]any
	Private bool // the app is not audited: the post comes out private
}

func (j Job) optBool(k string, def bool) bool {
	if v, ok := j.Options[k].(bool); ok {
		return v
	}
	return def
}

func (j Job) optString(k, def string) string {
	if v, ok := j.Options[k].(string); ok && v != "" {
		return v
	}
	return def
}

// Progress is the persisted state of a publication between steps.
type Progress struct {
	Stage     string   `json:"stage,omitempty"`
	Container string   `json:"container,omitempty"` // IG container / TikTok publish_id
	Children  []string `json:"children,omitempty"`  // IG carousel items
	RemoteID  string   `json:"remote_id,omitempty"`
	URL       string   `json:"url,omitempty"`
	Percent   int      `json:"percent,omitempty"`
	Polls     int      `json:"polls,omitempty"`
	Private   bool     `json:"private,omitempty"`
}

// Step advances a publication. done = published (p.URL / p.RemoteID set);
// wait > 0 = call again after wait (the platform is processing).
type Step func(ctx context.Context, tok Token, acct Profile, j Job, p *Progress, onPercent func(int)) (done bool, wait time.Duration, err error)

// ---------- HTTP helpers ----------

type reqOpt struct {
	form    url.Values
	json    any
	body    io.Reader
	headers map[string]string
	bearer  string
	client  *http.Client
}

func (c *Client) do(ctx context.Context, platform, method, u string, o reqOpt, out any) (*http.Response, error) {
	var body io.Reader
	ctype := ""
	switch {
	case o.form != nil:
		body, ctype = strings.NewReader(o.form.Encode()), "application/x-www-form-urlencoded"
	case o.json != nil:
		b, _ := json.Marshal(o.json)
		body, ctype = bytes.NewReader(b), "application/json; charset=UTF-8"
	case o.body != nil:
		body = o.body
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if o.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+o.bearer)
	}
	for k, v := range o.headers {
		req.Header.Set(k, v)
	}
	if cl, ok := body.(interface{ Len() int }); ok && o.body != nil {
		req.ContentLength = int64(cl.Len())
	}
	hc := c.HTTP
	if o.client != nil {
		hc = o.client
	}
	res, err := hc.Do(req)
	if err != nil {
		return nil, &Error{Platform: platform, Msg: err.Error(), Retry: true}
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode >= 300 && res.StatusCode != http.StatusPermanentRedirect {
		return res, parseErr(platform, res.StatusCode, raw)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return res, &Error{Platform: platform, Status: res.StatusCode, Msg: "javob o‘qilmadi: " + err.Error(), Retry: true}
		}
	}
	return res, nil
}

// parseErr reads the error shapes of the three platforms.
func parseErr(platform string, status int, raw []byte) error {
	e := &Error{Platform: platform, Status: status, Retry: status == 429 || status >= 500}
	var m struct {
		Error any `json:"error"`
		// Google OAuth / TikTok OAuth
		ErrorDescription string `json:"error_description"`
		Message          string `json:"message"`
	}
	_ = json.Unmarshal(raw, &m)
	switch v := m.Error.(type) {
	case string: // OAuth: {"error":"invalid_grant","error_description":"…"}
		e.Code, e.Msg = v, m.ErrorDescription
		if v == "invalid_grant" || v == "invalid_token" || v == "unauthorized_client" {
			e.Auth = true
		}
	case map[string]any:
		e.Msg, _ = v["message"].(string)
		if code, ok := v["code"]; ok {
			e.Code = fmt.Sprint(code)
		}
		if st, ok := v["status"].(string); ok && e.Code == "" {
			e.Code = st
		}
		// Graph API: code 190 = invalid/expired token, 10/200 = permissions
		if c, ok := v["code"].(float64); ok {
			switch int(c) {
			case 190, 102:
				e.Auth = true
			case 1, 2, 4, 17, 32, 613, 9004, 9007:
				e.Retry = true
			}
			if s, ok := v["error_subcode"].(float64); ok && int(s) == 2207051 { // IG: too many posts
				e.Retry = false
			}
			if t, ok := v["is_transient"].(bool); ok && t {
				e.Retry = true
			}
		}
		// Google: {"error":{"code":401,"status":"UNAUTHENTICATED","errors":[{"reason":"…"}]}}
		if errs, ok := v["errors"].([]any); ok && len(errs) > 0 {
			if r, ok := errs[0].(map[string]any)["reason"].(string); ok {
				e.Code = r
				if r == "quotaExceeded" || r == "uploadLimitExceeded" {
					e.Retry = false
				}
			}
		}
		// TikTok: {"error":{"code":"access_token_invalid","message":"…"}}
		if c, ok := v["code"].(string); ok {
			switch c {
			case "access_token_invalid", "scope_not_authorized", "token_not_authorized_for_specified_open_id":
				e.Auth = true
			case "rate_limit_exceeded", "internal_error":
				e.Retry = true
			}
		}
	}
	if e.Msg == "" {
		e.Msg = m.Message
	}
	if status == 401 {
		e.Auth = true
	}
	if e.Msg == "" && e.Code == "" {
		s := strings.TrimSpace(string(raw))
		if len(s) > 200 {
			s = s[:200]
		}
		e.Msg = fmt.Sprintf("HTTP %d %s", status, s)
	}
	return e
}

func scopesOf(s string) []string {
	var out []string
	for _, x := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		out = append(out, x)
	}
	return out
}

func expiresIn(sec int64) time.Time {
	if sec <= 0 {
		return time.Time{}
	}
	return time.Now().Add(time.Duration(sec) * time.Second)
}

// StepFor returns the publishing step of platform.
func (c *Client) StepFor(platform string) Step {
	switch platform {
	case Instagram:
		return c.IGStep
	case YouTube:
		return c.YTStep
	case TikTok:
		return c.TTStep
	}
	return nil
}
