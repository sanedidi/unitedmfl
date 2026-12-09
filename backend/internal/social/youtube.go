package social

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// YouTube Data API: a resumable upload (metadata first, then the file in one
// PUT), then the video is added to a playlist when one is chosen.

const ytTitleMax = 100

// Playlist is one of the channel's playlists.
type Playlist struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// YTPlaylists lists the channel's playlists.
func (c *Client) YTPlaylists(ctx context.Context, tok Token) ([]Playlist, error) {
	var out struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title string `json:"title"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if _, err := c.do(ctx, YouTube, http.MethodGet, c.Hosts.YouTube+"/youtube/v3/playlists?part=snippet&mine=true&maxResults=50", reqOpt{bearer: tok.Access}, &out); err != nil {
		return nil, err
	}
	list := []Playlist{}
	for _, it := range out.Items {
		list = append(list, Playlist{ID: it.ID, Title: it.Snippet.Title})
	}
	return list, nil
}

// ShortsTitle adds #Shorts to a Shorts title when it fits.
func ShortsTitle(title string) string {
	t := strings.TrimSpace(title)
	if strings.Contains(strings.ToLower(t), "#shorts") {
		return t
	}
	if len([]rune(t))+8 <= ytTitleMax {
		return t + " #Shorts"
	}
	return t
}

type countReader struct {
	r io.Reader
	n *atomic.Int64
}

func (c countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// YTStep uploads j to YouTube (one blocking step).
func (c *Client) YTStep(ctx context.Context, tok Token, acct Profile, j Job, p *Progress, onPercent func(int)) (bool, time.Duration, error) {
	if p.Stage == "uploaded" {
		return true, 0, nil
	}
	if len(j.Media) != 1 || j.Media[0].Kind != "video" || j.Media[0].Open == nil {
		return false, 0, &Error{Platform: YouTube, Msg: "YouTube uchun bitta video kerak"}
	}
	m := j.Media[0]
	title := strings.TrimSpace(j.Title)
	if title == "" {
		return false, 0, &Error{Platform: YouTube, Msg: "sarlavha bo‘sh"}
	}
	if j.Format == "shorts" {
		title = ShortsTitle(title)
	}
	if r := []rune(title); len(r) > ytTitleMax {
		title = string(r[:ytTitleMax])
	}
	privacy := j.optString("privacy", "public")
	meta := map[string]any{
		"snippet": map[string]any{"title": title, "description": j.Caption, "categoryId": "17"},
		"status": map[string]any{"privacyStatus": privacy, "selfDeclaredMadeForKids": j.optBool("made_for_kids", false),
			"embeddable": true},
	}
	res, err := c.do(ctx, YouTube, http.MethodPost, c.Hosts.YouTube+"/upload/youtube/v3/videos?uploadType=resumable&part=snippet,status",
		reqOpt{json: meta, bearer: tok.Access, headers: map[string]string{
			"X-Upload-Content-Length": strconv.FormatInt(m.Size, 10), "X-Upload-Content-Type": m.Mime}}, nil)
	if err != nil {
		return false, 0, err
	}
	loc := res.Header.Get("Location")
	if loc == "" {
		return false, 0, &Error{Platform: YouTube, Msg: "yuklash manzili qaytmadi", Retry: true}
	}
	f, err := m.Open()
	if err != nil {
		return false, 0, &Error{Platform: YouTube, Msg: "fayl ochilmadi: " + err.Error()}
	}
	defer f.Close()
	var sent atomic.Int64
	stop := make(chan struct{})
	defer close(stop)
	if onPercent != nil && m.Size > 0 {
		go func() {
			t := time.NewTicker(3 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					onPercent(int(sent.Load() * 100 / m.Size))
				}
			}
		}()
	}
	var video struct {
		ID     string `json:"id"`
		Status struct {
			PrivacyStatus string `json:"privacyStatus"`
			UploadStatus  string `json:"uploadStatus"`
		} `json:"status"`
	}
	ct := m.Mime
	if ct == "" {
		ct = "video/mp4"
	}
	body := io.Reader(countReader{r: f, n: &sent})
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, loc, body)
	if err != nil {
		return false, 0, err
	}
	req.ContentLength = m.Size
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", "Bearer "+tok.Access)
	resp, err := c.Up.Do(req)
	if err != nil {
		return false, 0, &Error{Platform: YouTube, Msg: "yuklash uzildi: " + err.Error(), Retry: true}
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return false, 0, parseErr(YouTube, resp.StatusCode, raw)
	}
	if err := jsonUnmarshal(raw, &video); err != nil || video.ID == "" {
		return false, 0, &Error{Platform: YouTube, Msg: "video ID qaytmadi", Retry: true}
	}
	p.RemoteID, p.Stage, p.Percent = video.ID, "uploaded", 100
	if j.Format == "shorts" {
		p.URL = "https://youtube.com/shorts/" + video.ID
	} else {
		p.URL = "https://www.youtube.com/watch?v=" + video.ID
	}
	p.Private = j.Private || (privacy != "private" && video.Status.PrivacyStatus == "private")
	if pl := j.optString("playlist_id", ""); pl != "" {
		body := map[string]any{"snippet": map[string]any{"playlistId": pl,
			"resourceId": map[string]any{"kind": "youtube#video", "videoId": video.ID}}}
		if _, err := c.do(ctx, YouTube, http.MethodPost, c.Hosts.YouTube+"/youtube/v3/playlistItems?part=snippet", reqOpt{json: body, bearer: tok.Access}, nil); err != nil {
			// the video is out; a failed playlist add does not undo it
			return true, 0, &PartialError{Msg: fmt.Sprintf("pleylistga qo‘shilmadi: %v", err)}
		}
	}
	return true, 0, nil
}

// PartialError: the post is out, but a secondary action failed.
type PartialError struct{ Msg string }

func (e *PartialError) Error() string { return e.Msg }
