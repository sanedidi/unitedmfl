package media

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/botlang"
)

// Stories tasks: the team posts an Instagram story instead of a post. The
// manager sends the story link when it is up, and StoryWait later a screenshot
// of the story (with its views) through the bot; the moderator checks it.

// StoryWait is how long after the story link the screenshot is asked for.
const StoryWait = 18 * time.Hour

// Errors of Stories tasks, shown as they are.
var (
	ErrNotStory = errors.New("bu topshiriq stories uchun — Instagram stories havolasini yuboring")
	ErrNoStory  = errors.New("avval stories havolasini yuboring")
	ErrTooEarly = errors.New("skrinshotni stories joylanganidan 18 soat o‘tgach yuboring")
	ErrNoShot   = errors.New("bu topshiriq skrinshot kutmayapti")
)

// ClockAt: "08.12 13:40" in Tashkent.
func ClockAt(t time.Time) string { return t.In(TZ).Format("02.01 15:04") }

// WaitsShot reports whether the task takes a screenshot now: the story link
// came StoryWait ago or more, and the task is waiting for it or was returned.
func WaitsShot(t *Task, now time.Time) bool {
	return t.Story && t.StoryAt != nil && (t.Status == "story" || t.Status == "returned") && !now.Before(t.StoryAt.Add(StoryWait))
}

// SubmitShot stores the story screenshot: url is the copy on our server, file
// the Telegram file id moderators get it by. With «moderator tasdig‘i» off it is
// approved at once (unless the story link was from another account).
func SubmitShot(ctx context.Context, q Q, taskID int64, url, file, by string, now time.Time) (*Task, error) {
	t, err := GetTask(ctx, q, taskID, now)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrNoTask
	}
	switch {
	case t.Status == "done":
		return t, ErrDone
	case !t.Story:
		return t, ErrNoShot
	case t.StoryAt == nil || (t.Status != "story" && t.Status != "returned"):
		return t, ErrNoStory
	case now.Before(t.StoryAt.Add(StoryWait)):
		return t, ErrTooEarly
	}
	s, err := LoadSettings(ctx, q)
	if err != nil {
		return nil, err
	}
	status := "review"
	if !s.RequireReview && t.Checks.Account != "mismatch" {
		status = "done"
	}
	if _, err := q.ExecContext(ctx, `UPDATE media_tasks SET status=$2, shot_url=$3, shot_file=$4, shot_at=$5, comment='',
		reviewed_at = CASE WHEN $2 = 'done' THEN $5::timestamptz END, reviewed_by = NULL, updated_at=now() WHERE id=$1`,
		taskID, status, url, file, now); err != nil {
		return nil, err
	}
	Event(ctx, q, t.PlanID, &t.ID, "submitted", by, fmt.Sprintf("%s «%s» stories skrinshotini yubordi", t.TeamName, t.Label))
	t, err = GetTask(ctx, q, taskID, now)
	if err != nil {
		return nil, err
	}
	if status == "review" {
		_ = OutboxPhoto(ctx, q, nil, true, file, func(l string) (string, [][]Button) { return ReviewText(l, t), ReviewButtons(l, t) })
	}
	return t, nil
}

// storyLine marks a Stories task in the bot's texts.
func storyLine(l string) string {
	return botlang.T(l, "📱 <b>Stories</b> (post emas) — joylagach stories havolasini yuboring, 18 soatdan keyin esa skrinshotini.\n")
}

// StoryNote is storyLine for the bot's own texts.
func StoryNote(l string) string { return storyLine(l) }

// ShotAskText asks the manager for the screenshot when StoryWait has passed.
func ShotAskText(l string, t *Task) string {
	return botlang.F(l, "📸 <b>Stories skrinshoti vaqti keldi:</b> %s\n\nStories joylanganiga 18 soat bo‘ldi. Stories’ni oching, ko‘rishlar soni ko‘rinadigan qilib skrinshot oling va shu yerga rasm qilib yuboring.",
		Esc(t.Label))
}

// ShotButtons is the button under ShotAskText.
func ShotButtons(l string, t *Task) [][]Button {
	return [][]Button{{{Text: botlang.T(l, "📸 Skrinshot yuborish"), Data: fmt.Sprintf("QG:%d", t.ID)}}}
}

// ShotReceivedText answers the manager after a screenshot.
func ShotReceivedText(l string, t *Task) string {
	if t.Status == "done" {
		return botlang.F(l, "🎉 <b>Skrinshot qabul qilindi va tasdiqlandi:</b> %s", Esc(t.Label))
	}
	return botlang.F(l, "✅ <b>Skrinshot qabul qilindi:</b> %s\n\nModerator tekshiradi — natijani shu yerga yozaman.", Esc(t.Label))
}
