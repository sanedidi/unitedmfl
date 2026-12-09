package social

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Scopes asked for at connection.
var (
	igScopes     = []string{"instagram_business_basic", "instagram_business_content_publish"}
	googleScopes = []string{"https://www.googleapis.com/auth/youtube.upload", "https://www.googleapis.com/auth/youtube"}
	tiktokScopes = []string{"user.info.basic", "video.publish", "video.upload"}
)

const igVersion = "/v23.0"

// AuthURL is the platform's consent page; the platform comes back to redirect
// with ?code=…&state=….
func (c *Client) AuthURL(platform, redirect, state string) (string, error) {
	if !c.Creds.Configured(platform) {
		return "", errors.New("ilova kalitlari sozlanmagan")
	}
	switch platform {
	case Instagram:
		q := url.Values{"client_id": {c.Creds.IGAppID}, "redirect_uri": {redirect}, "response_type": {"code"},
			"scope": {strings.Join(igScopes, ",")}, "state": {state}}
		return c.Hosts.IGAuth + "/oauth/authorize?" + q.Encode(), nil
	case YouTube:
		q := url.Values{"client_id": {c.Creds.GoogleID}, "redirect_uri": {redirect}, "response_type": {"code"},
			"scope": {strings.Join(googleScopes, " ")}, "access_type": {"offline"}, "prompt": {"consent"},
			"include_granted_scopes": {"true"}, "state": {state}}
		return c.Hosts.GoogleAuth + "/o/oauth2/v2/auth?" + q.Encode(), nil
	case TikTok:
		q := url.Values{"client_key": {c.Creds.TikTokKey}, "redirect_uri": {redirect}, "response_type": {"code"},
			"scope": {strings.Join(tiktokScopes, ",")}, "state": {state}}
		return c.Hosts.TikTokAuth + "/v2/auth/authorize/?" + q.Encode(), nil
	}
	return "", errors.New("noma’lum platforma")
}

// Exchange turns the code from the consent page into tokens and the account.
func (c *Client) Exchange(ctx context.Context, platform, code, redirect string) (Token, Profile, error) {
	switch platform {
	case Instagram:
		return c.igExchange(ctx, code, redirect)
	case YouTube:
		return c.ytExchange(ctx, code, redirect)
	case TikTok:
		return c.ttExchange(ctx, code, redirect)
	}
	return Token{}, Profile{}, errors.New("noma’lum platforma")
}

// Refresh renews tok when it is due; changed = the stored token must be replaced.
func (c *Client) Refresh(ctx context.Context, platform string, tok Token) (Token, bool, error) {
	switch platform {
	case Instagram:
		// Instagram Login tokens live 60 days and may be extended once a day;
		// Facebook (system user) tokens do not expire.
		if tok.API != "instagram" || tok.Expires.IsZero() || time.Until(tok.Expires) > 20*24*time.Hour {
			return tok, false, nil
		}
		var out struct {
			AccessToken string `json:"access_token"`
			ExpiresIn   int64  `json:"expires_in"`
		}
		q := url.Values{"grant_type": {"ig_refresh_token"}, "access_token": {tok.Access}}
		if _, err := c.do(ctx, Instagram, http.MethodGet, c.Hosts.IGGraph+"/refresh_access_token?"+q.Encode(), reqOpt{}, &out); err != nil {
			return tok, false, err
		}
		if out.AccessToken == "" {
			return tok, false, &Error{Platform: Instagram, Msg: "yangilangan token bo‘sh", Retry: true}
		}
		tok.Access, tok.Expires = out.AccessToken, expiresIn(max(out.ExpiresIn, 60*86400))
		return tok, true, nil
	case YouTube, TikTok:
		if !tok.Expires.IsZero() && time.Until(tok.Expires) > 5*time.Minute {
			return tok, false, nil
		}
		if tok.Refresh == "" {
			return tok, false, &Error{Platform: platform, Msg: "refresh token yo‘q — akkauntni qayta ulang", Auth: true}
		}
		var out struct {
			AccessToken      string `json:"access_token"`
			ExpiresIn        int64  `json:"expires_in"`
			RefreshToken     string `json:"refresh_token"`
			RefreshExpiresIn int64  `json:"refresh_expires_in"`
			Scope            string `json:"scope"`
		}
		var err error
		if platform == YouTube {
			_, err = c.do(ctx, YouTube, http.MethodPost, c.Hosts.GoogleToken+"/token", reqOpt{form: url.Values{
				"client_id": {c.Creds.GoogleID}, "client_secret": {c.Creds.GoogleSecret},
				"refresh_token": {tok.Refresh}, "grant_type": {"refresh_token"}}}, &out)
		} else {
			_, err = c.do(ctx, TikTok, http.MethodPost, c.Hosts.TikTokAPI+"/v2/oauth/token/", reqOpt{form: url.Values{
				"client_key": {c.Creds.TikTokKey}, "client_secret": {c.Creds.TikTokSecret},
				"refresh_token": {tok.Refresh}, "grant_type": {"refresh_token"}}}, &out)
		}
		if err != nil {
			return tok, false, err
		}
		if out.AccessToken == "" {
			return tok, false, &Error{Platform: platform, Msg: "token yangilanmadi — akkauntni qayta ulang", Auth: true}
		}
		tok.Access, tok.Expires = out.AccessToken, expiresIn(out.ExpiresIn)
		if out.RefreshToken != "" {
			tok.Refresh = out.RefreshToken
		}
		if out.RefreshExpiresIn > 0 {
			tok.RefreshExpires = expiresIn(out.RefreshExpiresIn)
		}
		if out.Scope != "" {
			tok.Scopes = scopesOf(out.Scope)
		}
		return tok, true, nil
	}
	return tok, false, nil
}

// ---------- Instagram (Instagram API with Instagram Login) ----------

func (c *Client) igExchange(ctx context.Context, code, redirect string) (Token, Profile, error) {
	var short struct {
		AccessToken string `json:"access_token"`
		UserID      any    `json:"user_id"`
		Permissions any    `json:"permissions"`
		Data        []struct {
			AccessToken string `json:"access_token"`
			Permissions string `json:"permissions"`
		} `json:"data"`
	}
	_, err := c.do(ctx, Instagram, http.MethodPost, c.Hosts.IGToken+"/oauth/access_token", reqOpt{form: url.Values{
		"client_id": {c.Creds.IGAppID}, "client_secret": {c.Creds.IGAppSecret}, "grant_type": {"authorization_code"},
		"redirect_uri": {redirect}, "code": {strings.TrimSuffix(code, "#_")}}}, &short)
	if err != nil {
		return Token{}, Profile{}, err
	}
	access := short.AccessToken
	var perms []string
	switch p := short.Permissions.(type) {
	case string:
		perms = scopesOf(p)
	case []any:
		for _, x := range p {
			if s, ok := x.(string); ok {
				perms = append(perms, s)
			}
		}
	}
	if access == "" && len(short.Data) > 0 {
		access, perms = short.Data[0].AccessToken, scopesOf(short.Data[0].Permissions)
	}
	if access == "" {
		return Token{}, Profile{}, &Error{Platform: Instagram, Msg: "token olinmadi"}
	}
	// short-lived (1 hour) → long-lived (60 days)
	var long struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	q := url.Values{"grant_type": {"ig_exchange_token"}, "client_secret": {c.Creds.IGAppSecret}, "access_token": {access}}
	if _, err := c.do(ctx, Instagram, http.MethodGet, c.Hosts.IGGraph+"/access_token?"+q.Encode(), reqOpt{}, &long); err != nil {
		return Token{}, Profile{}, err
	}
	tok := Token{Access: long.AccessToken, Expires: expiresIn(max(long.ExpiresIn, 60*86400)), Scopes: perms, API: "instagram"}
	if tok.Access == "" {
		return Token{}, Profile{}, &Error{Platform: Instagram, Msg: "uzoq muddatli token olinmadi"}
	}
	if len(tok.Scopes) > 0 && !has(tok.Scopes, "instagram_business_content_publish") {
		return Token{}, Profile{}, &Error{Platform: Instagram, Msg: "«instagram_business_content_publish» ruxsati berilmadi"}
	}
	p, err := c.IGProfile(ctx, tok, "")
	return tok, p, err
}

// IGProfile reads the professional account. Facebook tokens need the account id.
func (c *Client) IGProfile(ctx context.Context, tok Token, igUserID string) (Profile, error) {
	var me struct {
		UserID   string `json:"user_id"`
		ID       string `json:"id"`
		Username string `json:"username"`
		Name     string `json:"name"`
		Picture  string `json:"profile_picture_url"`
	}
	base, path := c.Hosts.IGGraph, igVersion+"/me"
	if tok.API == "facebook" {
		base, path = c.Hosts.FBGraph, igVersion+"/"+igUserID
	}
	q := url.Values{"fields": {"user_id,username,name,profile_picture_url"}, "access_token": {tok.Access}}
	if tok.API == "facebook" {
		q.Set("fields", "id,username,name,profile_picture_url")
	}
	if _, err := c.do(ctx, Instagram, http.MethodGet, base+path+"?"+q.Encode(), reqOpt{}, &me); err != nil {
		return Profile{}, err
	}
	id := me.UserID
	if id == "" {
		id = me.ID
	}
	if id == "" || me.Username == "" {
		return Profile{}, &Error{Platform: Instagram, Msg: "akkaunt ma’lumotlari olinmadi"}
	}
	return Profile{ID: id, Username: me.Username, Name: me.Name, Avatar: me.Picture}, nil
}

// ---------- YouTube (Google OAuth) ----------

func (c *Client) ytExchange(ctx context.Context, code, redirect string) (Token, Profile, error) {
	var out struct {
		AccessToken  string `json:"access_token"`
		ExpiresIn    int64  `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
		Scope        string `json:"scope"`
	}
	_, err := c.do(ctx, YouTube, http.MethodPost, c.Hosts.GoogleToken+"/token", reqOpt{form: url.Values{
		"code": {code}, "client_id": {c.Creds.GoogleID}, "client_secret": {c.Creds.GoogleSecret},
		"redirect_uri": {redirect}, "grant_type": {"authorization_code"}}}, &out)
	if err != nil {
		return Token{}, Profile{}, err
	}
	if out.RefreshToken == "" {
		return Token{}, Profile{}, &Error{Platform: YouTube, Msg: "Google refresh token bermadi — myaccount.google.com/permissions’da ilovani o‘chirib, qayta ulang"}
	}
	tok := Token{Access: out.AccessToken, Refresh: out.RefreshToken, Expires: expiresIn(out.ExpiresIn), Scopes: scopesOf(out.Scope)}
	if len(tok.Scopes) > 0 && !has(tok.Scopes, googleScopes[0]) && !has(tok.Scopes, googleScopes[1]) {
		return Token{}, Profile{}, &Error{Platform: YouTube, Msg: "video yuklash ruxsati berilmadi"}
	}
	p, err := c.YTChannel(ctx, tok)
	return tok, p, err
}

// YTChannel reads the channel of the token.
func (c *Client) YTChannel(ctx context.Context, tok Token) (Profile, error) {
	var out struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title      string `json:"title"`
				CustomURL  string `json:"customUrl"`
				Thumbnails map[string]struct {
					URL string `json:"url"`
				} `json:"thumbnails"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if _, err := c.do(ctx, YouTube, http.MethodGet, c.Hosts.YouTube+"/youtube/v3/channels?part=snippet&mine=true", reqOpt{bearer: tok.Access}, &out); err != nil {
		return Profile{}, err
	}
	if len(out.Items) == 0 {
		return Profile{}, &Error{Platform: YouTube, Msg: "bu Google akkauntda YouTube kanal yo‘q"}
	}
	it := out.Items[0]
	return Profile{ID: it.ID, Username: it.Snippet.CustomURL, Name: it.Snippet.Title, Avatar: it.Snippet.Thumbnails["default"].URL}, nil
}

// ---------- TikTok (Login Kit) ----------

func (c *Client) ttExchange(ctx context.Context, code, redirect string) (Token, Profile, error) {
	var out struct {
		AccessToken      string `json:"access_token"`
		ExpiresIn        int64  `json:"expires_in"`
		OpenID           string `json:"open_id"`
		RefreshToken     string `json:"refresh_token"`
		RefreshExpiresIn int64  `json:"refresh_expires_in"`
		Scope            string `json:"scope"`
	}
	_, err := c.do(ctx, TikTok, http.MethodPost, c.Hosts.TikTokAPI+"/v2/oauth/token/", reqOpt{form: url.Values{
		"client_key": {c.Creds.TikTokKey}, "client_secret": {c.Creds.TikTokSecret}, "code": {code},
		"grant_type": {"authorization_code"}, "redirect_uri": {redirect}}}, &out)
	if err != nil {
		return Token{}, Profile{}, err
	}
	if out.AccessToken == "" {
		return Token{}, Profile{}, &Error{Platform: TikTok, Msg: "token olinmadi"}
	}
	tok := Token{Access: out.AccessToken, Refresh: out.RefreshToken, Expires: expiresIn(out.ExpiresIn),
		RefreshExpires: expiresIn(out.RefreshExpiresIn), Scopes: scopesOf(out.Scope)}
	if len(tok.Scopes) > 0 && !has(tok.Scopes, "video.publish") {
		return Token{}, Profile{}, &Error{Platform: TikTok, Msg: "«video.publish» ruxsati berilmadi"}
	}
	ci, err := c.TTCreator(ctx, tok)
	if err != nil {
		return Token{}, Profile{}, err
	}
	return tok, Profile{ID: out.OpenID, Username: ci.Username, Name: ci.Nickname, Avatar: ci.Avatar}, nil
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
