package social

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// TikTok Content Posting API (Direct Post). Videos are sent from the server
// (FILE_UPLOAD in chunks); photos are pulled by TikTok from their public URLs
// (PULL_FROM_URL — the domain must be verified in the TikTok developer portal).
// Until the app passes TikTok's audit every post must be SELF_ONLY.

const (
	ttChunk      = 10 << 20 // 10 MB (TikTok: 5–64 MB, the last chunk may be larger)
	ttPollEvery  = 10 * time.Second
	ttMaxPolls   = 180
	ttPhotoTitle = 90
)

// CreatorInfo is what TikTok allows for the connected account right now.
type CreatorInfo struct {
	Username        string   `json:"username"`
	Nickname        string   `json:"nickname"`
	Avatar          string   `json:"avatar"`
	PrivacyOptions  []string `json:"privacy_options"`
	CommentDisabled bool     `json:"comment_disabled"`
	DuetDisabled    bool     `json:"duet_disabled"`
	StitchDisabled  bool     `json:"stitch_disabled"`
	MaxDurationSec  int      `json:"max_duration_sec"`
}

// ttCall posts JSON and unwraps {"data":…, "error":{"code":"ok"}}.
func (c *Client) ttCall(ctx context.Context, tok Token, path string, body any, out any) error {
	var env struct {
		Data  json.RawMessage `json:"data"`
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if body == nil {
		body = map[string]any{}
	}
	if _, err := c.do(ctx, TikTok, http.MethodPost, c.Hosts.TikTokAPI+path, reqOpt{json: body, bearer: tok.Access}, &env); err != nil {
		return err
	}
	if env.Error.Code != "" && env.Error.Code != "ok" {
		return parseErr(TikTok, 400, mustJSON(map[string]any{"error": map[string]any{"code": env.Error.Code, "message": env.Error.Message}}))
	}
	if out != nil && len(env.Data) > 0 {
		return json.Unmarshal(env.Data, out)
	}
	return nil
}

// TTCreator asks TikTok what the account may post.
func (c *Client) TTCreator(ctx context.Context, tok Token) (CreatorInfo, error) {
	var d struct {
		Avatar   string   `json:"creator_avatar_url"`
		Username string   `json:"creator_username"`
		Nickname string   `json:"creator_nickname"`
		Privacy  []string `json:"privacy_level_options"`
		NoCmt    bool     `json:"comment_disabled"`
		NoDuet   bool     `json:"duet_disabled"`
		NoStitch bool     `json:"stitch_disabled"`
		MaxDur   int      `json:"max_video_post_duration_sec"`
	}
	if err := c.ttCall(ctx, tok, "/v2/post/publish/creator_info/query/", nil, &d); err != nil {
		return CreatorInfo{}, err
	}
	return CreatorInfo{Username: d.Username, Nickname: d.Nickname, Avatar: d.Avatar, PrivacyOptions: d.Privacy,
		CommentDisabled: d.NoCmt, DuetDisabled: d.NoDuet, StitchDisabled: d.NoStitch, MaxDurationSec: d.MaxDur}, nil
}

// TTChunks splits size the way TikTok wants: chunk size and count.
func TTChunks(size int64) (chunk int64, count int64) {
	if size < 5<<20 {
		return size, 1
	}
	if size <= 64<<20 {
		return size, 1
	}
	chunk = ttChunk
	count = size / chunk
	return chunk, count
}

// TTStep publishes j on TikTok.
func (c *Client) TTStep(ctx context.Context, tok Token, acct Profile, j Job, p *Progress, onPercent func(int)) (bool, time.Duration, error) {
	switch p.Stage {
	case "":
		if len(j.Media) == 0 {
			return false, 0, &Error{Platform: TikTok, Msg: "media yo‘q"}
		}
		ci, err := c.TTCreator(ctx, tok)
		if err != nil {
			return false, 0, err
		}
		privacy := j.optString("privacy", "")
		if j.Private {
			privacy = "SELF_ONLY"
		}
		if privacy == "" {
			return false, 0, &Error{Platform: TikTok, Msg: "«Kim ko‘radi» tanlanmagan"}
		}
		if !has(ci.PrivacyOptions, privacy) {
			return false, 0, &Error{Platform: TikTok, Code: "privacy_level_option_mismatch",
				Msg: fmt.Sprintf("TikTok hozir «%s» ga ruxsat bermaydi (mumkin: %s)", privacy, strings.Join(ci.PrivacyOptions, ", "))}
		}
		postInfo := map[string]any{
			"privacy_level":        privacy,
			"disable_comment":      ci.CommentDisabled || !j.optBool("allow_comment", true),
			"brand_content_toggle": j.optBool("brand_content", false),
			"brand_organic_toggle": j.optBool("brand_organic", false),
		}
		if j.Format == "photo" {
			urls := []string{}
			for _, m := range j.Media {
				if m.Kind != "image" {
					return false, 0, &Error{Platform: TikTok, Msg: "«Foto» uchun faqat rasmlar"}
				}
				urls = append(urls, m.URL)
			}
			if len(urls) > 35 {
				return false, 0, &Error{Platform: TikTok, Msg: "ko‘pi bilan 35 ta rasm"}
			}
			title := []rune(firstLine(j.Caption))
			if len(title) > ttPhotoTitle {
				title = title[:ttPhotoTitle]
			}
			postInfo["title"] = string(title)
			postInfo["description"] = j.Caption
			postInfo["auto_add_music"] = true
			var d struct {
				PublishID string `json:"publish_id"`
			}
			if err := c.ttCall(ctx, tok, "/v2/post/publish/content/init/", map[string]any{
				"post_info":   postInfo,
				"source_info": map[string]any{"source": "PULL_FROM_URL", "photo_cover_index": 0, "photo_images": urls},
				"post_mode":   "DIRECT_POST", "media_type": "PHOTO",
			}, &d); err != nil {
				return false, 0, err
			}
			p.Container, p.Stage, p.Polls, p.Private = d.PublishID, "status", 0, privacy == "SELF_ONLY"
			return false, ttPollEvery, nil
		}
		m := j.Media[0]
		if m.Kind != "video" || m.Open == nil {
			return false, 0, &Error{Platform: TikTok, Msg: "video kerak"}
		}
		if ci.MaxDurationSec > 0 && m.Duration > float64(ci.MaxDurationSec) {
			return false, 0, &Error{Platform: TikTok, Msg: fmt.Sprintf("video juda uzun: TikTok bu akkauntga %d soniyagacha ruxsat beradi", ci.MaxDurationSec)}
		}
		postInfo["title"] = j.Caption
		postInfo["disable_duet"] = ci.DuetDisabled || !j.optBool("allow_duet", true)
		postInfo["disable_stitch"] = ci.StitchDisabled || !j.optBool("allow_stitch", true)
		if j.CoverMS > 0 {
			postInfo["video_cover_timestamp_ms"] = j.CoverMS
		}
		chunk, count := TTChunks(m.Size)
		var d struct {
			PublishID string `json:"publish_id"`
			UploadURL string `json:"upload_url"`
		}
		if err := c.ttCall(ctx, tok, "/v2/post/publish/video/init/", map[string]any{
			"post_info":   postInfo,
			"source_info": map[string]any{"source": "FILE_UPLOAD", "video_size": m.Size, "chunk_size": chunk, "total_chunk_count": count},
		}, &d); err != nil {
			return false, 0, err
		}
		if d.UploadURL == "" || d.PublishID == "" {
			return false, 0, &Error{Platform: TikTok, Msg: "yuklash manzili qaytmadi", Retry: true}
		}
		if err := c.ttUpload(ctx, d.UploadURL, m, chunk, count, onPercent); err != nil {
			return false, 0, err
		}
		p.Container, p.Stage, p.Polls, p.Percent, p.Private = d.PublishID, "status", 0, 100, privacy == "SELF_ONLY"
		return false, ttPollEvery, nil

	case "status":
		var d struct {
			Status     string  `json:"status"`
			FailReason string  `json:"fail_reason"`
			PostIDs    []int64 `json:"publicaly_available_post_id"`
		}
		if err := c.ttCall(ctx, tok, "/v2/post/publish/status/fetch/", map[string]any{"publish_id": p.Container}, &d); err != nil {
			return false, 0, err
		}
		switch d.Status {
		case "PUBLISH_COMPLETE":
			kind := "video"
			if j.Format == "photo" {
				kind = "photo"
			}
			if len(d.PostIDs) > 0 {
				p.RemoteID = fmt.Sprint(d.PostIDs[0])
				p.URL = fmt.Sprintf("https://www.tiktok.com/@%s/%s/%s", acct.Username, kind, p.RemoteID)
			} else {
				p.RemoteID = p.Container
				p.URL = "https://www.tiktok.com/@" + acct.Username
			}
			return true, 0, nil
		case "FAILED":
			p.Stage, p.Container = "", ""
			return false, 0, &Error{Platform: TikTok, Code: d.FailReason, Msg: ttFailText(d.FailReason), Retry: d.FailReason == "internal"}
		}
		p.Polls++
		if p.Polls > ttMaxPolls {
			return false, 0, &Error{Platform: TikTok, Msg: "TikTok postni juda uzoq qayta ishlamoqda"}
		}
		return false, ttPollEvery, nil
	}
	return false, 0, &Error{Platform: TikTok, Msg: "noma’lum bosqich: " + p.Stage}
}

func (c *Client) ttUpload(ctx context.Context, uploadURL string, m Media, chunk, count int64, onPercent func(int)) error {
	f, err := m.Open()
	if err != nil {
		return &Error{Platform: TikTok, Msg: "fayl ochilmadi: " + err.Error()}
	}
	defer f.Close()
	ct := m.Mime
	if ct == "" {
		ct = "video/mp4"
	}
	for i := int64(0); i < count; i++ {
		start := i * chunk
		end := start + chunk - 1
		if i == count-1 {
			end = m.Size - 1
		}
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return err
		}
		n := end - start + 1
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL, io.LimitReader(f, n))
		if err != nil {
			return err
		}
		req.ContentLength = n
		req.Header.Set("Content-Type", ct)
		req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, m.Size))
		res, err := c.Up.Do(req)
		if err != nil {
			return &Error{Platform: TikTok, Msg: "yuklash uzildi: " + err.Error(), Retry: true}
		}
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		res.Body.Close()
		if res.StatusCode != http.StatusCreated && res.StatusCode != http.StatusPartialContent && res.StatusCode != http.StatusOK {
			e := parseErr(TikTok, res.StatusCode, raw).(*Error)
			e.Retry = true // a new upload_url on the next try
			return e
		}
		if onPercent != nil {
			onPercent(int((end + 1) * 100 / m.Size))
		}
	}
	return nil
}

func ttFailText(r string) string {
	switch r {
	case "file_format_check_failed":
		return "TikTok video formatini qabul qilmadi"
	case "duration_check_failed":
		return "video davomiyligi TikTok talabiga mos emas"
	case "frame_rate_check_failed":
		return "kadr tezligi TikTok talabiga mos emas"
	case "picture_size_check_failed":
		return "rasm o‘lchami TikTok talabiga mos emas"
	case "video_pull_failed", "photo_pull_failed":
		return "TikTok faylni yuklab ololmadi (domen tasdiqlanmagan bo‘lishi mumkin)"
	case "auth_removed":
		return "akkaunt ruxsatni olib tashlagan — qayta ulang"
	case "spam_risk_too_many_posts":
		return "kunlik post limiti tugadi"
	case "spam_risk_user_banned_from_posting":
		return "akkauntga post qilish taqiqlangan"
	case "spam_risk_text", "spam_risk":
		return "TikTok postni spam deb hisobladi"
	case "internal":
		return "TikTok ichki xatosi"
	}
	if r == "" {
		return "TikTok postni rad etdi"
	}
	return r
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }
