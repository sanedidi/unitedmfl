package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sanedidi/unitedmfl/backend/internal/botlang"
	"log/slog"
	"strings"
	"time"
)

// Button is a Telegram inline button (same JSON as the bot's).
type Button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}

// Event records something that happened to a plan or a task (the activity feed).
func Event(ctx context.Context, q Q, planID int64, taskID *int64, kind, actor, text string) {
	if _, err := q.ExecContext(ctx, `INSERT INTO media_task_events (plan_id, task_id, kind, actor, text) VALUES ($1,$2,$3,$4,$5)`,
		planID, taskID, kind, actor, text); err != nil {
		slog.Warn("media: event", "err", err)
	}
}

// Msg renders an outbox message in a language ("uz" or "ru").
type Msg func(lang string) (string, [][]Button)

// Outbox asks the bot to deliver a message to a team's manager (teamID) or to
// every moderator. The message is stored in both languages: each chat gets the
// one it picked.
func Outbox(ctx context.Context, q Q, teamID *int64, moderators bool, msg Msg) error {
	return OutboxPhoto(ctx, q, teamID, moderators, "", msg)
}

// OutboxPhoto is Outbox with a photo (a Telegram file id of the media bot):
// the text goes as its caption.
func OutboxPhoto(ctx context.Context, q Q, teamID *int64, moderators bool, photo string, msg Msg) error {
	enc := func(rows [][]Button) []byte {
		if rows == nil {
			rows = [][]Button{}
		}
		b, _ := json.Marshal(rows)
		return b
	}
	uz, uzRows := msg(botlang.UZ)
	ru, ruRows := msg(botlang.RU)
	_, err := q.ExecContext(ctx, `INSERT INTO media_outbox (team_id, to_moderators, text, buttons, text_ru, buttons_ru, photo) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		teamID, moderators, uz, enc(uzRows), ru, enc(ruRows), photo)
	return err
}

// Errors shown to the manager or the moderator as they are.
var (
	ErrDone     = errors.New("bu topshiriq allaqachon tasdiqlangan")
	ErrNoTask   = errors.New("topshiriq topilmadi")
	ErrNoLink   = errors.New("Instagram post yoki Reels havolasini yuboring")
	ErrComment  = errors.New("qaytarish uchun izoh yozing")
	ErrBadDay   = errors.New("sana noto‘g‘ri")
	ErrNotReady = errors.New("havola hali yuborilmagan")
)

// deadline is the moment a task's day ends.
func deadline(due, at string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", due+" "+at, TZ)
	if err != nil {
		return time.Time{}
	}
	return t.Add(59 * time.Second)
}

// Submit stores the post link of a task. With «moderator tasdig‘i» off a link
// whose account is not wrong is approved at once. A Stories task takes only a
// story link: it waits for the screenshot (status story), see SubmitShot. It
// returns the task after.
func Submit(ctx context.Context, q Q, taskID int64, text, by string, now time.Time) (*Task, error) {
	t, err := GetTask(ctx, q, taskID, now)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrNoTask
	}
	if t.Status == "done" {
		return t, ErrDone
	}
	var insta string
	_ = q.QueryRowContext(ctx, `SELECT instagram FROM teams WHERE id = $1`, t.TeamID).Scan(&insta)
	link, checks, ok := ParseLink(text, insta)
	if !ok {
		return t, ErrNoLink
	}
	if t.Story && checks.Kind != "story" {
		return t, ErrNotStory
	}
	s, err := LoadSettings(ctx, q)
	if err != nil {
		return nil, err
	}
	checks.OnTime = !now.After(deadline(t.DueDate, s.DeadlineTime))
	checks.Checked = s.AutoCheck
	if !s.AutoCheck {
		checks.Account = "unknown"
	}
	status := "review"
	if !s.RequireReview && checks.Account != "mismatch" {
		status = "done"
	}
	cj, _ := json.Marshal(checks)
	if t.Story {
		// the story is up: the screenshot comes StoryWait later
		if _, err := q.ExecContext(ctx, `UPDATE media_tasks SET status='story', link=$2, checks=$3, submitted_at=$4, submitted_by=$5, comment='',
			story_at=$4, shot_url='', shot_file='', shot_at=NULL, shot_asked_at=NULL, reviewed_at=NULL, reviewed_by=NULL, updated_at=now() WHERE id=$1`,
			taskID, link, cj, now, by); err != nil {
			return nil, err
		}
		Event(ctx, q, t.PlanID, &t.ID, "submitted", by, fmt.Sprintf("%s «%s» stories havolasini yubordi", t.TeamName, t.Label))
		return GetTask(ctx, q, taskID, now)
	}
	if _, err := q.ExecContext(ctx, `UPDATE media_tasks SET status=$2, link=$3, checks=$4, submitted_at=$5, submitted_by=$6, comment='',
		reviewed_at = CASE WHEN $2 = 'done' THEN $5::timestamptz END, reviewed_by = NULL, updated_at=now() WHERE id=$1`,
		taskID, status, link, cj, now, by); err != nil {
		return nil, err
	}
	Event(ctx, q, t.PlanID, &t.ID, "submitted", by, fmt.Sprintf("%s «%s» havolasini yubordi", t.TeamName, t.Label))
	t, err = GetTask(ctx, q, taskID, now)
	if err != nil {
		return nil, err
	}
	if status == "review" {
		_ = Outbox(ctx, q, nil, true, func(l string) (string, [][]Button) { return ReviewText(l, t), ReviewButtons(l, t) })
	}
	return t, nil
}

// Approve marks a task done (with or without a link: a moderator may check the
// post on Instagram by hand) and tells the manager.
func Approve(ctx context.Context, q Q, taskID int64, userID *int64, actor string, now time.Time) (*Task, error) {
	t, err := GetTask(ctx, q, taskID, now)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrNoTask
	}
	if t.Status == "done" {
		return t, ErrDone
	}
	if _, err := q.ExecContext(ctx, `UPDATE media_tasks SET status='done', reviewed_at=$2, reviewed_by=$3, comment='', updated_at=now() WHERE id=$1`,
		taskID, now, userID); err != nil {
		return nil, err
	}
	Event(ctx, q, t.PlanID, &t.ID, "approved", actor, fmt.Sprintf("%s «%s» postini tasdiqladi", actor, t.Label))
	t, err = GetTask(ctx, q, taskID, now)
	if err != nil {
		return nil, err
	}
	done, total := Progress(ctx, q, t.PlanID, t.TeamID)
	next := NextTask(ctx, q, t.PlanID, t.TeamID, now)
	_ = Outbox(ctx, q, &t.TeamID, false, func(l string) (string, [][]Button) {
		text := botlang.F(l, "🎉 <b>Tasdiqlandi:</b> %s\n\n%s: %d / %d bajarildi.", Esc(t.Label), Esc(t.TeamName), done, total)
		if next != nil {
			text += botlang.F(l, "\nKeyingisi: %s — %s.", ShortDay(next.DueDate), Esc(next.Label))
		}
		return text, nil
	})
	return t, nil
}

// Return sends a task back to the manager with a comment.
func Return(ctx context.Context, q Q, taskID int64, userID *int64, actor, comment string, now time.Time) (*Task, error) {
	comment = strings.TrimSpace(comment)
	if comment == "" {
		return nil, ErrComment
	}
	t, err := GetTask(ctx, q, taskID, now)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrNoTask
	}
	if _, err := q.ExecContext(ctx, `UPDATE media_tasks SET status='returned', reviewed_at=$2, reviewed_by=$3, comment=$4, updated_at=now() WHERE id=$1`,
		taskID, now, userID, comment); err != nil {
		return nil, err
	}
	Event(ctx, q, t.PlanID, &t.ID, "returned", actor, fmt.Sprintf("%s «%s» ni qaytardi: %s", actor, t.Label, comment))
	t, err = GetTask(ctx, q, taskID, now)
	if err != nil {
		return nil, err
	}
	_ = Outbox(ctx, q, &t.TeamID, false, func(l string) (string, [][]Button) {
		if t.Story {
			rows := [][]Button{{{Text: botlang.T(l, "🔗 Stories havolasini qayta yuborish"), Data: fmt.Sprintf("QL:%d", t.ID)}}}
			if t.StoryAt != nil {
				rows = append(rows, []Button{{Text: botlang.T(l, "📸 Skrinshotni qayta yuborish"), Data: fmt.Sprintf("QG:%d", t.ID)}})
			}
			return botlang.F(l, "↩️ <b>Qaytarildi:</b> %s\n\nModerator izohi: «%s».\nTuzating: yangi stories joylasangiz — havolasini, faqat skrinshot kerak bo‘lsa — skrinshotni qayta yuboring.", Esc(t.Label), Esc(comment)), rows
		}
		return botlang.F(l, "↩️ <b>Qaytarildi:</b> %s\n\nModerator izohi: «%s».\nPostni tuzatib, havolani qayta yuboring.", Esc(t.Label), Esc(comment)),
			[][]Button{{{Text: botlang.T(l, "🔗 Havolani qayta yuborish"), Data: fmt.Sprintf("QL:%d", t.ID)}}}
	})
	return t, nil
}

// Note stores what the manager wrote (late, cannot do it) and tells moderators.
func Note(ctx context.Context, q Q, taskID int64, by, kind, text string, now time.Time) (*Task, error) {
	text = strings.TrimSpace(text)
	t, err := GetTask(ctx, q, taskID, now)
	if err != nil || t == nil {
		if t == nil && err == nil {
			err = ErrNoTask
		}
		return nil, err
	}
	head := "⏰ Kechikadi"
	if kind == "cannot" {
		head = "❌ Qila olmaydi"
	}
	if _, err := q.ExecContext(ctx, `UPDATE media_tasks SET note=$2, updated_at=now() WHERE id=$1`, taskID, head+": "+text); err != nil {
		return nil, err
	}
	Event(ctx, q, t.PlanID, &t.ID, "note", by, fmt.Sprintf("%s — «%s»: %s. %s", t.TeamName, t.Label, strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(head, "⏰ "), "❌ ")), text))
	_ = Outbox(ctx, q, nil, true, func(l string) (string, [][]Button) {
		return botlang.F(l, "%s · <b>%s</b> · Guruh %s\n%s (%s)\n\n«%s»", botlang.T(l, head), Esc(t.TeamName), Esc(t.GroupCode),
			Esc(t.Label), ShortDay(t.DueDate), Esc(text)), nil
	})
	return t, nil
}

// SetDue dates a task by hand (it stops following the final) or, with day "",
// puts it back on the template day.
func SetDue(ctx context.Context, q Q, taskID int64, day, actor string, now time.Time) (*Task, error) {
	t, err := GetTask(ctx, q, taskID, now)
	if err != nil || t == nil {
		if t == nil && err == nil {
			err = ErrNoTask
		}
		return nil, err
	}
	if day == "" {
		day = AddDays(t.FinalDate, t.DayOffset)
		_, err = q.ExecContext(ctx, `UPDATE media_tasks SET due_date=$2::date, locked=false, evening_sent_at=NULL, morning_sent_at=NULL,
			overdue_sent_at=NULL, escalated_at=NULL, updated_at=now() WHERE id=$1`, taskID, day)
	} else {
		if !ValidDay(day) {
			return nil, ErrBadDay
		}
		_, err = q.ExecContext(ctx, `UPDATE media_tasks SET due_date=$2::date, locked=true, evening_sent_at=NULL, morning_sent_at=NULL,
			overdue_sent_at=NULL, escalated_at=NULL, updated_at=now() WHERE id=$1`, taskID, day)
	}
	if err != nil {
		return nil, err
	}
	Event(ctx, q, t.PlanID, &t.ID, "date", actor, fmt.Sprintf("«%s» (%s) sanasi: %s → %s", t.Label, t.TeamName, ShortDay(t.DueDate), ShortDay(day)))
	return GetTask(ctx, q, taskID, now)
}

// Progress is how many of a team's tasks in the plan are done.
func Progress(ctx context.Context, q Q, planID, teamID int64) (done, total int) {
	_ = q.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE status='done'), count(*) FROM media_tasks WHERE plan_id=$1 AND team_id=$2`, planID, teamID).Scan(&done, &total)
	return
}

// NextTask is the team's next open task after today.
func NextTask(ctx context.Context, q Q, planID, teamID int64, now time.Time) *Task {
	list, err := Tasks(ctx, q, `t.plan_id=$1 AND t.team_id=$2 AND t.status IN ('todo','returned') AND t.due_date > $3::date ORDER BY t.due_date, t.ord LIMIT 1`,
		now, planID, teamID, Today(now))
	if err != nil || len(list) == 0 {
		return nil
	}
	return list[0]
}

// ---------- texts ----------

func checksLines(l string, t *Task) string {
	s := linkLines(l, t.Checks)
	if t.Checks.OnTime {
		return s + botlang.T(l, "✓ Muddatda")
	}
	return s + botlang.T(l, "⚠️ Muddatdan keyin")
}

// ReceivedText answers the manager after a link.
func ReceivedText(l string, t *Task) string {
	if t.Status == "story" && t.ShotDue != nil {
		return botlang.F(l, "✅ <b>Stories qabul qilindi:</b> %s\n\n%s\n\n📸 <b>%s</b> dan keyin (18 soat o‘tgach) shu stories skrinshotini yuboring — vaqti kelganda eslataman.",
			Esc(t.Label), checksLines(l, t), ClockAt(*t.ShotDue))
	}
	if t.Status == "done" {
		return botlang.F(l, "🎉 <b>Qabul qilindi va tasdiqlandi:</b> %s\n\n%s", Esc(t.Label), checksLines(l, t))
	}
	return botlang.F(l, "✅ <b>Qabul qilindi:</b> %s\n\n%s\n\nModerator tekshiradi — natijani shu yerga yozaman.", Esc(t.Label), checksLines(l, t))
}

// ReviewText is the card a moderator gets for a new link.
func ReviewText(l string, t *Task) string {
	s := botlang.F(l, "🆕 <b>Tekshiruv: %s · Guruh %s</b>\n%s (%s)\n\n%s\n%s", Esc(t.TeamName), Esc(t.GroupCode), Esc(t.Label),
		ShortDay(t.DueDate), Esc(t.Link), checksLines(l, t))
	if t.Story && t.StoryAt != nil {
		s += botlang.F(l, "\n📱 Stories joylangan: %s", ClockAt(*t.StoryAt))
		if t.ShotAt != nil {
			s += botlang.F(l, "\n📸 Skrinshot: %s", ClockAt(*t.ShotAt))
		} else {
			s += botlang.T(l, "\n📸 Skrinshot hali yuborilmagan")
		}
	}
	return s
}

func ReviewButtons(l string, t *Task) [][]Button {
	return [][]Button{{{Text: botlang.T(l, "✅ Tasdiqlash"), Data: fmt.Sprintf("QA:%d", t.ID)}, {Text: botlang.T(l, "↩️ Qaytarish"), Data: fmt.Sprintf("QR:%d", t.ID)}}}
}

// ReminderText is the manager's reminder: kind evening (tomorrow), morning
// (today), overdue or remind (sent by the admin button).
func ReminderText(l string, t *Task, s Settings, kind string) string {
	var b strings.Builder
	switch kind {
	case "evening":
		b.WriteString(botlang.F(l, "🔔 Ertaga, %s — <b>%s</b>\n\n", ShortDay(t.DueDate), Esc(t.Label)))
	case "overdue":
		b.WriteString(botlang.F(l, "⚠️ <b>Muddat o‘tdi: %s</b>\n\nMuddat %s, %s edi. Postni joylang va havolasini yuboring — «kechikib bajarildi» deb belgilanadi.", Esc(t.Label), ShortDay(t.DueDate), s.DeadlineTime))
		return b.String()
	default:
		b.WriteString(botlang.F(l, "☀️ Bugun: <b>%s</b>\n\n", Esc(t.Label)))
	}
	if t.Description != "" {
		b.WriteString(Esc(t.Description) + "\n")
	}
	if t.WithBloggers {
		b.WriteString(botlang.T(l, "Blogerlar bilan.\n"))
	}
	if t.Story {
		b.WriteString(storyLine(l))
	}
	if t.Status == "returned" && t.Comment != "" {
		b.WriteString(botlang.F(l, "Moderator izohi: «%s»\n", Esc(t.Comment)))
	}
	if kind == "evening" {
		b.WriteString(botlang.F(l, "Muddat: %s, %s.", ShortDay(t.DueDate), s.DeadlineTime))
	} else if t.Story {
		b.WriteString(botlang.F(l, "\nStories chiqqach, stories havolasini shu yerga yuboring. Muddat: bugun %s.", s.DeadlineTime))
	} else {
		b.WriteString(botlang.F(l, "\nPost Instagram’da chiqqach, havolasini shu yerga yuboring. Muddat: bugun %s.", s.DeadlineTime))
	}
	return b.String()
}

func ReminderButtons(l string, t *Task, kind string) [][]Button {
	send := Button{Text: botlang.T(l, "✅ Joyladim — havola yuborish"), Data: fmt.Sprintf("QL:%d", t.ID)}
	brief := Button{Text: botlang.T(l, "📄 Brief"), Data: fmt.Sprintf("QB:%d", t.ID)}
	seen := []Button{SeenButton(l, t.ID, kind)}
	if kind == "overdue" {
		return [][]Button{seen, {send}, {{Text: botlang.T(l, "❌ Qila olmaymiz"), Data: fmt.Sprintf("QN:%d", t.ID)}}}
	}
	if kind == "evening" {
		return [][]Button{seen, {brief}}
	}
	return [][]Button{seen, {send}, {{Text: botlang.T(l, "⏰ Kechikadi"), Data: fmt.Sprintf("QK:%d", t.ID)}, brief}}
}

// SeenKinds are the notifications the team confirms with «👀 Ko‘rdik», with
// the words the activity feed uses for them.
var SeenKinds = map[string]string{
	"evening": "kechki eslatma",
	"morning": "ertalabki eslatma",
	"overdue": "muddat o‘tgani haqida eslatma",
	"new":     "yangi topshiriq",
}

// SeenButton is «👀 Ko‘rdik» — the team confirms it saw this notification.
func SeenButton(l string, taskID int64, kind string) Button {
	return Button{Text: botlang.T(l, "👀 Ko‘rdik"), Data: fmt.Sprintf("QY:%d:%s", taskID, kind)}
}

// WithoutSeen drops the «👀 Ko‘rdik» button (once it was pressed).
func WithoutSeen(rows [][]Button) [][]Button {
	out := [][]Button{}
	for _, r := range rows {
		row := []Button{}
		for _, x := range r {
			if !strings.HasPrefix(x.Data, "QY:") {
				row = append(row, x)
			}
		}
		if len(row) > 0 {
			out = append(out, row)
		}
	}
	return out
}

// MarkSeen records that a team manager saw a notification; first is false when
// this account had already confirmed it.
func MarkSeen(ctx context.Context, q Q, t *Task, kind string, tgUserID int64, name string) (first bool, err error) {
	res, err := q.ExecContext(ctx, `INSERT INTO media_task_seen (task_id, kind, tg_user_id, name) VALUES ($1,$2,$3,$4)
		ON CONFLICT (task_id, kind, tg_user_id) DO NOTHING`, t.ID, kind, tgUserID, name)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	Event(ctx, q, t.PlanID, &t.ID, "seen", name, fmt.Sprintf("👀 Jamoa ko‘rdi (%s): %s — «%s»", SeenKinds[kind], t.TeamName, t.Label))
	return true, nil
}

// Reminder is a reminder as an outbox message.
func Reminder(t *Task, s Settings, kind string) Msg {
	return func(l string) (string, [][]Button) { return ReminderText(l, t, s, kind), ReminderButtons(l, t, kind) }
}

var stateIcon = map[string]string{"done": "✅", "review": "🟡", "story": "📸", "returned": "↩️", "overdue": "⚠️", "today": "⏰", "upcoming": "⬜"}
var stateNote = map[string]string{"review": " — tekshiruvda", "story": " — stories joylandi, skrinshot kutilmoqda", "returned": " — qaytarildi, qayta yuboring", "overdue": " — muddat o‘tdi", "today": " — bugun"}

// PlanText is the manager's /reja.
func PlanText(l, teamName, groupCode, finalDate string, tasks []*Task) string {
	var b strings.Builder
	b.WriteString(botlang.F(l, "📋 <b>%s — Guruh %s</b>\nFinal: %s\n\n", Esc(teamName), Esc(groupCode), HumanDayIn(l, finalDate)))
	done := 0
	for _, t := range tasks {
		if t.Status == "done" {
			done++
		}
		line := ShortDay(t.DueDate) + "  " + Esc(t.Label)
		if t.DueDate == finalDate && t.DayOffset == 0 {
			line += " · FINAL"
		}
		fmt.Fprintf(&b, "%s %s%s\n", stateIcon[t.State], line, botlang.T(l, stateNote[t.State]))
	}
	b.WriteString(botlang.F(l, "\n<b>Bajarildi: %d / %d</b>", done, len(tasks)))
	return b.String()
}
