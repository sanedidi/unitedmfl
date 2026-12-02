package media

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/sanedidi/unitedmfl/backend/internal/botlang"
)

// A free link is a post link a team manager sent while the team had no open
// task: it is accepted as it is and the moderators are told.

// ErrDuplicate: the team already sent this link.
var ErrDuplicate = errors.New("bu havola allaqachon qabul qilingan")

type FreeLink struct {
	ID       int64  `json:"id"`
	TeamID   int64  `json:"team_id"`
	TeamName string `json:"team_name"`
	Link     string `json:"link"`
	Checks   Checks `json:"checks"`
}

// SubmitFree stores a link without a task and tells the moderators.
func SubmitFree(ctx context.Context, q Q, teamID int64, text, by string) (*FreeLink, error) {
	f := &FreeLink{TeamID: teamID}
	var insta string
	err := q.QueryRowContext(ctx, `SELECT name, instagram FROM teams WHERE id = $1`, teamID).Scan(&f.TeamName, &insta)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoTask
	}
	if err != nil {
		return nil, err
	}
	link, checks, ok := ParseLink(text, insta)
	if !ok {
		return nil, ErrNoLink
	}
	s, err := LoadSettings(ctx, q)
	if err != nil {
		return nil, err
	}
	checks.OnTime = true
	checks.Checked = s.AutoCheck
	if !s.AutoCheck {
		checks.Account = "unknown"
	}
	f.Link, f.Checks = link, checks
	cj, _ := json.Marshal(checks)
	err = q.QueryRowContext(ctx, `INSERT INTO media_free_links (team_id, link, checks, submitted_by) VALUES ($1,$2,$3,$4)
		ON CONFLICT (team_id, link) DO NOTHING RETURNING id`, teamID, link, cj, by).Scan(&f.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrDuplicate
	}
	if err != nil {
		return nil, err
	}
	_ = Outbox(ctx, q, nil, true, func(l string) (string, [][]Button) { return FreeReviewText(l, f), nil })
	return f, nil
}

// linkLines are the kind and the account of a link.
func linkLines(l string, c Checks) string {
	var b strings.Builder
	switch c.Kind {
	case "reel":
		b.WriteString("✓ Instagram Reels\n")
	case "story":
		b.WriteString("✓ Instagram stories\n")
	default:
		b.WriteString("✓ Instagram post\n")
	}
	switch c.Account {
	case "match":
		b.WriteString(botlang.F(l, "✓ Akkaunt @%s\n", Esc(c.Handle)))
	case "mismatch":
		b.WriteString(botlang.F(l, "⚠️ Akkaunt @%s — jamoa akkaunti @%s emas\n", Esc(c.Handle), Esc(c.Team)))
	default:
		b.WriteString(botlang.T(l, "• Akkaunt havolada ko‘rinmaydi — moderator tekshiradi\n"))
	}
	return b.String()
}

// FreeReceivedText answers the manager after a link without a task.
func FreeReceivedText(l string, f *FreeLink) string {
	return botlang.F(l, "✅ <b>Qabul qilindi:</b> topshiriqsiz post\n\n%s\nModeratorlarga yuborildi.", linkLines(l, f.Checks))
}

// FreeReviewText is what moderators get for a link without a task.
func FreeReviewText(l string, f *FreeLink) string {
	return botlang.F(l, "📎 <b>Topshiriqsiz post: %s</b>\n\n%s\n%s", Esc(f.TeamName), Esc(f.Link), strings.TrimSuffix(linkLines(l, f.Checks), "\n"))
}
