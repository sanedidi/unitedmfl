package social

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Instagram Content Publishing: create a media container (Instagram downloads
// the file from its public URL), wait until it is FINISHED, publish it.
// Carousels: one container per item first, then the carousel container.

const igPollEvery = 15 * time.Second
const igMaxPolls = 160 // ≈ 40 minutes of processing

func (c *Client) igBase(tok Token) string {
	if tok.API == "facebook" {
		return c.Hosts.FBGraph + igVersion
	}
	return c.Hosts.IGGraph + igVersion
}

func (c *Client) igPost(ctx context.Context, tok Token, path string, form url.Values, out any) error {
	form.Set("access_token", tok.Access)
	_, err := c.do(ctx, Instagram, http.MethodPost, c.igBase(tok)+path, reqOpt{form: form}, out)
	return err
}

func (c *Client) igGetJSON(ctx context.Context, tok Token, path string, q url.Values, out any) error {
	q.Set("access_token", tok.Access)
	_, err := c.do(ctx, Instagram, http.MethodGet, c.igBase(tok)+path+"?"+q.Encode(), reqOpt{}, out)
	return err
}

func (c *Client) igContainer(ctx context.Context, tok Token, acct Profile, form url.Values) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	if err := c.igPost(ctx, tok, "/"+acct.ID+"/media", form, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", &Error{Platform: Instagram, Msg: "konteyner yaratilmadi", Retry: true}
	}
	return out.ID, nil
}

// igStatus: FINISHED, IN_PROGRESS, ERROR, EXPIRED, PUBLISHED.
func (c *Client) igStatus(ctx context.Context, tok Token, id string) (string, string, error) {
	var out struct {
		StatusCode string `json:"status_code"`
		Status     string `json:"status"`
	}
	err := c.igGetJSON(ctx, tok, "/"+id, url.Values{"fields": {"status_code,status"}}, &out)
	return out.StatusCode, out.Status, err
}

// IGPublishLimit returns how many posts the account published in the last 24h and the limit.
func (c *Client) IGPublishLimit(ctx context.Context, tok Token, acct Profile) (used, total int, err error) {
	var out struct {
		Data []struct {
			QuotaUsage int `json:"quota_usage"`
			Config     struct {
				QuotaTotal int `json:"quota_total"`
			} `json:"config"`
		} `json:"data"`
	}
	if err := c.igGetJSON(ctx, tok, "/"+acct.ID+"/content_publishing_limit", url.Values{"fields": {"quota_usage,config"}}, &out); err != nil {
		return 0, 0, err
	}
	if len(out.Data) == 0 {
		return 0, 0, nil
	}
	return out.Data[0].QuotaUsage, out.Data[0].Config.QuotaTotal, nil
}

// IGStep publishes j on Instagram, one call at a time.
func (c *Client) IGStep(ctx context.Context, tok Token, acct Profile, j Job, p *Progress, _ func(int)) (bool, time.Duration, error) {
	switch p.Stage {
	case "":
		if len(j.Media) == 0 {
			return false, 0, &Error{Platform: Instagram, Msg: "media yo‘q"}
		}
		if j.Format == "carousel" {
			if len(j.Media) < 2 || len(j.Media) > 10 {
				return false, 0, &Error{Platform: Instagram, Msg: "karuselda 2–10 ta rasm yoki video bo‘lishi kerak"}
			}
			p.Children = p.Children[:0]
			for _, m := range j.Media {
				f := url.Values{"is_carousel_item": {"true"}}
				if m.Kind == "video" {
					f.Set("media_type", "VIDEO")
					f.Set("video_url", m.URL)
				} else {
					f.Set("image_url", m.URL)
				}
				id, err := c.igContainer(ctx, tok, acct, f)
				if err != nil {
					return false, 0, err
				}
				p.Children = append(p.Children, id)
			}
			p.Stage = "children"
			return false, igPollEvery, nil
		}
		m := j.Media[0]
		f := url.Values{}
		switch j.Format {
		case "reels":
			f.Set("media_type", "REELS")
			f.Set("video_url", m.URL)
			f.Set("caption", j.Caption)
			f.Set("share_to_feed", strconv.FormatBool(j.optBool("share_to_feed", true)))
			if j.CoverMS > 0 {
				f.Set("thumb_offset", strconv.Itoa(j.CoverMS))
			}
		case "post":
			if m.Kind != "image" {
				return false, 0, &Error{Platform: Instagram, Msg: "«Post» uchun rasm kerak (video Reels bo‘lib chiqadi)"}
			}
			f.Set("image_url", m.URL)
			f.Set("caption", j.Caption)
		case "stories":
			f.Set("media_type", "STORIES")
			if m.Kind == "video" {
				f.Set("video_url", m.URL)
			} else {
				f.Set("image_url", m.URL)
			}
		default:
			return false, 0, &Error{Platform: Instagram, Msg: "noma’lum format: " + j.Format}
		}
		id, err := c.igContainer(ctx, tok, acct, f)
		if err != nil {
			return false, 0, err
		}
		p.Container, p.Stage, p.Polls = id, "wait", 0
		return false, 5 * time.Second, nil

	case "children":
		for _, id := range p.Children {
			st, msg, err := c.igStatus(ctx, tok, id)
			if err != nil {
				return false, 0, err
			}
			if done, wait, err := c.igCheck(p, st, msg); !done {
				return false, wait, err
			}
		}
		f := url.Values{"media_type": {"CAROUSEL"}, "children": {strings.Join(p.Children, ",")}, "caption": {j.Caption}}
		id, err := c.igContainer(ctx, tok, acct, f)
		if err != nil {
			return false, 0, err
		}
		p.Container, p.Stage, p.Polls = id, "wait", 0
		return false, 5 * time.Second, nil

	case "wait":
		st, msg, err := c.igStatus(ctx, tok, p.Container)
		if err != nil {
			return false, 0, err
		}
		if done, wait, err := c.igCheck(p, st, msg); !done {
			return false, wait, err
		}
		var pub struct {
			ID string `json:"id"`
		}
		if err := c.igPost(ctx, tok, "/"+acct.ID+"/media_publish", url.Values{"creation_id": {p.Container}}, &pub); err != nil {
			return false, 0, err
		}
		if pub.ID == "" {
			return false, 0, &Error{Platform: Instagram, Msg: "post ID qaytmadi", Retry: true}
		}
		p.RemoteID, p.Stage = pub.ID, "published"
		fallthrough

	case "published":
		var m struct {
			Permalink string `json:"permalink"`
		}
		if err := c.igGetJSON(ctx, tok, "/"+p.RemoteID, url.Values{"fields": {"permalink"}}, &m); err == nil && m.Permalink != "" {
			p.URL = m.Permalink
		} else if p.URL == "" {
			p.URL = "https://www.instagram.com/" + acct.Username + "/"
		}
		return true, 0, nil
	}
	return false, 0, &Error{Platform: Instagram, Msg: "noma’lum bosqich: " + p.Stage}
}

// igCheck reads a container status: done = FINISHED.
func (c *Client) igCheck(p *Progress, st, msg string) (bool, time.Duration, error) {
	switch st {
	case "FINISHED", "PUBLISHED":
		return true, 0, nil
	case "ERROR":
		p.Stage, p.Container, p.Children = "", "", nil
		if msg == "" {
			msg = "Instagram faylni qabul qilmadi (format, o‘lcham yoki davomiylik)"
		}
		return false, 0, &Error{Platform: Instagram, Code: "container_error", Msg: msg}
	case "EXPIRED":
		p.Stage, p.Container, p.Children = "", "", nil
		return false, 0, &Error{Platform: Instagram, Msg: "konteyner muddati o‘tdi", Retry: true}
	}
	p.Polls++
	if p.Polls > igMaxPolls {
		p.Stage, p.Container, p.Children = "", "", nil
		return false, 0, &Error{Platform: Instagram, Msg: "Instagram faylni juda uzoq qayta ishlamoqda", Retry: true}
	}
	return false, igPollEvery, nil
}
