package api

// Ijtimoiy tarmoqlar — the publishing worker. One loop per platform takes the
// due platform rows of posts (scheduled → publishing) and runs the platform's
// steps (internal/social). A platform's failure does not stop the others.
// Temporary failures are retried after 1, 5 and 15 minutes; then «Xato», a
// notice in Telegram and the dashboard. A refused token stops that platform
// until an administrator reconnects the account.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/auth"
	"github.com/sanedidi/unitedmfl/backend/internal/social"
)

var socialRetryDelays = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

const (
	socialKeepFiles  = 30 * 24 * time.Hour
	socialOrphanAge  = 48 * time.Hour
	socialTickEvery  = 20 * time.Second
	socialHousekeep  = time.Hour
	socialUploadTime = 3 * time.Hour
)

var platformName = map[string]string{social.Instagram: "Instagram", social.YouTube: "YouTube", social.TikTok: "TikTok"}

// StartSocialWorker runs the publishing loops (no-op work until accounts are connected).
func (s *Server) StartSocialWorker(ctx context.Context) {
	for _, p := range social.Platforms {
		go s.socialLoop(ctx, p)
	}
	go func() {
		t := time.NewTicker(socialHousekeep)
		defer t.Stop()
		for {
			s.socialHousekeeping(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (s *Server) socialLoop(ctx context.Context, platform string) {
	for {
		for i := 0; i < 20 && ctx.Err() == nil && s.socialTick(ctx, platform); i++ {
		}
		// sleep until the next row of this platform is due (at most socialTickEvery)
		wait := socialTickEvery
		var next sql.NullTime
		if err := s.DB.QueryRowContext(ctx, `SELECT min(next_try_at) FROM social_targets
			WHERE platform = $1 AND state IN ('scheduled', 'publishing')`, platform).Scan(&next); err == nil && next.Valid {
			wait = min(max(time.Until(next.Time)+200*time.Millisecond, time.Second), socialTickEvery)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-s.soc.wake[platform]:
		case <-t.C:
		}
		t.Stop()
	}
}

// socialTick handles one due row of platform; false = nothing was due.
func (s *Server) socialTick(ctx context.Context, platform string) (did bool) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("social worker panic", "platform", platform, "panic", r)
			did = false
		}
	}()
	var tid, pid int64
	err := s.DB.QueryRowContext(ctx, `SELECT id, post_id FROM social_targets
		WHERE platform = $1 AND state IN ('scheduled', 'publishing') AND next_try_at <= now()
		ORDER BY next_try_at, id LIMIT 1`, platform).Scan(&tid, &pid)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if err != nil {
		slog.Warn("social queue", "platform", platform, "err", err)
		return false
	}
	s.socialProcess(ctx, platform, tid, pid)
	return true
}

type socialRow struct {
	format, title, state string
	caption              sql.NullString
	options              map[string]any
	attempts             int
	progress             social.Progress
	postCaption          string
	media                []social.Media
	coverMS              int
}

func (s *Server) socialProcess(ctx context.Context, platform string, tid, pid int64) {
	var r socialRow
	var opts, prog, media []byte
	if err := s.DB.QueryRowContext(ctx, `SELECT t.format, t.caption, t.title, t.options, t.state, t.attempts, t.progress,
			p.caption, p.media, p.cover_ms
		FROM social_targets t JOIN social_posts p ON p.id = t.post_id WHERE t.id = $1`, tid).
		Scan(&r.format, &r.caption, &r.title, &opts, &r.state, &r.attempts, &prog, &r.postCaption, &media, &r.coverMS); err != nil {
		slog.Warn("social load", "target", tid, "err", err)
		return
	}
	_ = json.Unmarshal(opts, &r.options)
	_ = json.Unmarshal(prog, &r.progress)
	_ = json.Unmarshal(media, &r.media)
	name := platformName[platform]

	a, err := s.socialAccount(ctx, platform)
	if err != nil {
		s.socialDelay(ctx, tid, time.Minute)
		return
	}
	switch {
	case !a.Connected:
		s.socialFail(ctx, tid, pid, platform, name+" akkaunti ulanmagan", false)
		return
	case a.Problem == "token_invalid":
		s.socialFail(ctx, tid, pid, platform, name+": akkauntni qayta ulang (token yaroqsiz)", false)
		return
	}
	if err := s.freshSocialToken(ctx, a); err != nil {
		s.socialError(ctx, tid, pid, platform, &r, err)
		return
	}
	if r.state == "scheduled" {
		_, _ = s.DB.ExecContext(ctx, `UPDATE social_targets SET state = 'publishing', updated_at = now() WHERE id = $1`, tid)
		s.socialLog(ctx, pid, platform, "info", name+": joylanmoqda")
	}

	job := social.Job{Format: r.format, Caption: r.postCaption, Title: r.title, CoverMS: r.coverMS, Options: r.options, Private: a.private()}
	if r.caption.Valid {
		job.Caption = r.caption.String
	}
	base := strings.TrimRight(s.Cfg.SocialMediaURL, "/")
	for _, m := range r.media {
		fname, ok := socialFile(m.URL)
		if !ok {
			continue
		}
		path := filepath.Join(s.socialDir(), fname)
		m.URL = base + socialURLPrefix + fname
		m.Open = func() (io.ReadSeekCloser, error) { return os.Open(path) }
		if st, err := os.Stat(path); err == nil {
			m.Size = st.Size()
		}
		job.Media = append(job.Media, m)
	}
	if len(job.Media) == 0 {
		s.socialFail(ctx, tid, pid, platform, "Post fayllari topilmadi", false)
		return
	}

	limit := 5 * time.Minute
	if platform == social.YouTube || (platform == social.TikTok && r.format == "video" && r.progress.Stage == "") {
		limit = socialUploadTime
	}
	sctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	onPercent := func(p int) {
		_, _ = s.DB.ExecContext(ctx, `UPDATE social_targets SET progress = jsonb_set(progress, '{percent}', to_jsonb($2::int)), updated_at = now() WHERE id = $1`, tid, p)
	}
	step := s.soc.client.StepFor(platform)
	p := r.progress
	done, wait, err := step(sctx, a.tok, a.profile(), job, &p, onPercent)
	pb, _ := json.Marshal(p)
	_, _ = s.DB.ExecContext(ctx, `UPDATE social_targets SET progress = $2, updated_at = now() WHERE id = $1`, tid, pb)

	var partial *social.PartialError
	if errors.As(err, &partial) {
		_, _ = s.DB.ExecContext(ctx, `UPDATE social_targets SET note = $2 WHERE id = $1`, tid, partial.Msg)
		s.socialLog(ctx, pid, platform, "warn", name+": "+partial.Msg)
		err = nil
	}
	switch {
	case err != nil:
		if ctx.Err() != nil { // the server is stopping: try again after the restart
			s.socialDelay(context.Background(), tid, time.Minute)
			return
		}
		s.socialError(ctx, tid, pid, platform, &r, err)
	case done:
		state, text := "published", name+": chiqdi"
		if p.Private {
			state, text = "private", name+": chiqdi (shaxsiy — ilova audit o‘tmagan)"
		}
		_, _ = s.DB.ExecContext(ctx, `UPDATE social_targets SET state = $2, remote_id = $3, remote_url = $4, error = '',
			published_at = now(), next_try_at = NULL, updated_at = now() WHERE id = $1`, tid, state, p.RemoteID, p.URL)
		s.socialLog(ctx, pid, platform, "ok", text)
		s.web.notify()
	default:
		if wait <= 0 {
			wait = 10 * time.Second
		}
		s.socialDelay(ctx, tid, wait)
	}
}

func (s *Server) socialDelay(ctx context.Context, tid int64, d time.Duration) {
	_, _ = s.DB.ExecContext(ctx, `UPDATE social_targets SET next_try_at = now() + $2 * interval '1 millisecond', updated_at = now() WHERE id = $1`,
		tid, d.Milliseconds())
}

// socialError retries temporary failures and fails the rest.
func (s *Server) socialError(ctx context.Context, tid, pid int64, platform string, r *socialRow, err error) {
	msg := socialErrText(err)
	if social.IsAuth(err) {
		s.setSocialProblem(ctx, platform, "token_invalid", msg)
		s.socialFail(ctx, tid, pid, platform, msg, true)
		return
	}
	if social.IsRetry(err) && r.attempts < len(socialRetryDelays) {
		n := r.attempts + 1
		_, _ = s.DB.ExecContext(ctx, `UPDATE social_targets SET attempts = $2, error = $3,
			next_try_at = now() + $4 * interval '1 second', updated_at = now() WHERE id = $1`,
			tid, n, msg, int(socialRetryDelays[n-1].Seconds()))
		s.socialLog(ctx, pid, platform, "warn", fmt.Sprintf("%s — qayta urinish (%d/%d)", msg, n, len(socialRetryDelays)))
		return
	}
	s.socialFail(ctx, tid, pid, platform, msg, true)
}

// socialFail marks a platform row failed and tells the people who post.
func (s *Server) socialFail(ctx context.Context, tid, pid int64, platform, msg string, notify bool) {
	_, _ = s.DB.ExecContext(ctx, `UPDATE social_targets SET state = 'failed', error = $2, next_try_at = NULL, updated_at = now() WHERE id = $1`, tid, msg)
	s.socialLog(ctx, pid, platform, "error", msg)
	var caption string
	_ = s.DB.QueryRowContext(ctx, `SELECT caption FROM social_posts WHERE id = $1`, pid).Scan(&caption)
	if s.StaffNotice != nil {
		title := firstLineOf(caption, 60)
		if title == "" {
			title = fmt.Sprintf("Post #%d", pid)
		}
		text := fmt.Sprintf("⚠️ Ijtimoiy tarmoqlar: «%s» — %s chiqmadi.\n%s", title, platformName[platform], msg)
		if s.Cfg.AdminURL != "" {
			text += fmt.Sprintf("\n%s/social/%d", s.Cfg.AdminURL, pid)
		}
		go s.StaffNotice(context.Background(), auth.PermSocial, text)
	}
}

func firstLineOf(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > n {
		s = string(r[:n]) + "…"
	}
	return s
}

// socialHousekeeping keeps tokens alive and removes old files.
func (s *Server) socialHousekeeping(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("social housekeeping panic", "panic", r)
		}
	}()
	for _, p := range social.Platforms {
		a, err := s.socialAccount(ctx, p)
		if err != nil || !a.Connected || a.Problem == "token_invalid" {
			continue
		}
		if err := s.freshSocialToken(ctx, a); err != nil {
			slog.Warn("social token refresh", "platform", p, "err", err)
			if social.IsAuth(err) && s.StaffNotice != nil {
				go s.StaffNotice(context.Background(), auth.PermSocial,
					fmt.Sprintf("⚠️ Ijtimoiy tarmoqlar: %s akkauntini qayta ulash kerak — %s", platformName[p], socialErrText(err)))
			}
		}
	}
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM social_oauth_states WHERE created_at < now() - interval '1 hour'`)

	// files of posts finished more than 30 days ago
	rows, err := s.DB.QueryContext(ctx, `SELECT p.id, p.media FROM social_posts p
		WHERE NOT p.files_removed AND EXISTS (SELECT 1 FROM social_targets t WHERE t.post_id = p.id)
		  AND NOT EXISTS (SELECT 1 FROM social_targets t WHERE t.post_id = p.id AND t.state NOT IN ('published', 'private', 'failed'))
		  AND (SELECT max(t.updated_at) FROM social_targets t WHERE t.post_id = p.id) < now() - $1 * interval '1 second'
		LIMIT 200`, int(socialKeepFiles.Seconds()))
	if err == nil {
		type old struct {
			id    int64
			media []social.Media
		}
		var list []old
		for rows.Next() {
			var o old
			var raw []byte
			if rows.Scan(&o.id, &raw) == nil {
				_ = json.Unmarshal(raw, &o.media)
				list = append(list, o)
			}
		}
		rows.Close()
		for _, o := range list {
			if _, err := s.DB.ExecContext(ctx, `UPDATE social_posts SET files_removed = true WHERE id = $1`, o.id); err != nil {
				continue
			}
			for _, m := range o.media {
				s.removeSocialFile(ctx, m.URL)
			}
		}
	}

	// uploads never saved in a post
	entries, err := os.ReadDir(s.socialDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) < socialOrphanAge {
			continue
		}
		if strings.HasSuffix(e.Name(), ".part") {
			_ = os.Remove(filepath.Join(s.socialDir(), e.Name()))
			continue
		}
		if reSocialFile.MatchString(e.Name()) {
			s.removeSocialFile(ctx, socialURLPrefix+e.Name())
		}
	}
}
