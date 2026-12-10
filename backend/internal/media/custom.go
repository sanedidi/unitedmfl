package media

import (
	"context"
	"errors"
	"fmt"
	"github.com/sanedidi/unitedmfl/backend/internal/botlang"
	"strings"
	"time"
)

// ErrTeamNotInPlan: a task can only go to a team of the plan.
var ErrTeamNotInPlan = errors.New("jamoa bu guruh rejasida yo‘q")

// ErrNotTemplateTask: only a template task can go back to the template.
var ErrNotTemplateTask = errors.New("bu topshiriq shablondan emas")

// TaskInput is a task the admin writes by hand.
type TaskInput struct {
	Title        string `json:"title"`
	Short        string `json:"short"`
	Description  string `json:"description"`
	Stage        int    `json:"stage"`
	WithBloggers bool   `json:"with_bloggers"`
	Sponsor      string `json:"sponsor"`
	DueDate      string `json:"due_date"`
	Story        bool   `json:"story"`
}

// TaskPatch changes some fields of a task; nil fields stay.
type TaskPatch struct {
	Title        *string `json:"title"`
	Short        *string `json:"short"`
	Description  *string `json:"description"`
	Stage        *int    `json:"stage"`
	WithBloggers *bool   `json:"with_bloggers"`
	Sponsor      *string `json:"sponsor"`
	DueDate      *string `json:"due_date"` // "" puts a template task back on its template day
	Story        *bool   `json:"story"`
}

func inPlan(p *Plan, team int64) bool {
	for _, id := range p.TeamIDs {
		if id == team {
			return true
		}
	}
	return false
}

// AddTasks gives each of teams a task of its own («maxsus»). It follows the
// final when the final moves, like a template task. It returns the new tasks.
func AddTasks(ctx context.Context, q Q, planID int64, teams []int64, in TaskInput, actor string, notify bool, now time.Time) ([]*Task, error) {
	p, err := LoadPlan(ctx, q, planID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, ErrNoTask
	}
	if !ValidDay(in.DueDate) {
		return nil, ErrBadDay
	}
	if len(teams) == 0 {
		return nil, ErrNoTeams
	}
	for _, team := range teams {
		if !inPlan(p, team) {
			return nil, ErrTeamNotInPlan
		}
	}
	off := DaysBetween(p.FinalDate, in.DueDate)
	out := []*Task{}
	names := []string{}
	for _, team := range teams {
		var id int64
		if err := q.QueryRowContext(ctx, `INSERT INTO media_tasks (plan_id, team_id, item_id, custom, ord, title, short, description, stage,
			with_bloggers, sponsor, day_offset, due_date, story) VALUES ($1,$2,NULL,true,
			coalesce((SELECT max(ord) FROM media_tasks WHERE plan_id = $1), 0) + 1, $3,$4,$5,$6,$7,$8,$9,$10::date,$11) RETURNING id`,
			planID, team, in.Title, in.Short, in.Description, in.Stage, in.WithBloggers, in.Sponsor, off, in.DueDate, in.Story).Scan(&id); err != nil {
			return nil, err
		}
		t, err := GetTask(ctx, q, id, now)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
		names = append(names, t.TeamName)
		if notify {
			notifyNew(ctx, q, t, now)
		}
	}
	Event(ctx, q, planID, nil, "custom", actor, fmt.Sprintf("«%s» qo‘shildi (maxsus, %s): %s", in.Title, ShortDay(in.DueDate), strings.Join(names, ", ")))
	return out, nil
}

// notifyNew tells the team's manager about a task added by hand.
func notifyNew(ctx context.Context, q Q, t *Task, now time.Time) {
	team := t.TeamID
	_ = Outbox(ctx, q, &team, false, func(l string) (string, [][]Button) {
		return NewTaskText(l, t), NewTaskButtons(l, t, now)
	})
}

// NewTaskText is the manager's note about a task added by hand.
func NewTaskText(l string, t *Task) string {
	var b strings.Builder
	b.WriteString(botlang.F(l, "🆕 <b>Yangi topshiriq:</b> %s\nSana: %s\n", Esc(t.Label), HumanDayIn(l, t.DueDate)))
	if t.Description != "" {
		b.WriteString("\n" + Esc(t.Description) + "\n")
	}
	if t.WithBloggers {
		b.WriteString(botlang.T(l, "Blogerlar bilan.\n"))
	}
	if t.Story {
		b.WriteString(storyLine(l))
	}
	return b.String()
}

// NewTaskButtons are the buttons of NewTaskText: «Ko‘rdik» first, then the
// morning reminder's buttons when the task is due today or earlier.
func NewTaskButtons(l string, t *Task, now time.Time) [][]Button {
	seen := []Button{SeenButton(l, t.ID, "new")}
	if t.DueDate <= Today(now) {
		rows := WithoutSeen(ReminderButtons(l, t, "morning"))
		return append([][]Button{seen}, rows...)
	}
	return [][]Button{seen, {{Text: botlang.T(l, "📄 Brief"), Data: fmt.Sprintf("QB:%d", t.ID)}, {Text: botlang.T(l, "📋 Mening rejam"), Data: "QP"}}}
}

// UpdateTask changes the fields of a task. A template task remembers which
// fields were changed by hand: template updates leave them.
func UpdateTask(ctx context.Context, q Q, id int64, pt TaskPatch, actor string, now time.Time) (*Task, error) {
	t, err := GetTask(ctx, q, id, now)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrNoTask
	}
	edited := map[string]bool{}
	for _, f := range t.Edited {
		edited[f] = true
	}
	changed := []string{}
	sets := []string{}
	args := []any{id}
	set := func(field string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", field, len(args)))
		changed = append(changed, field)
		edited[field] = true
	}
	if pt.Title != nil && *pt.Title != t.Title {
		set("title", *pt.Title)
	}
	if pt.Short != nil && *pt.Short != t.Short {
		set("short", *pt.Short)
	}
	if pt.Description != nil && *pt.Description != t.Description {
		set("description", *pt.Description)
	}
	if pt.Stage != nil && *pt.Stage != t.Stage {
		set("stage", *pt.Stage)
	}
	if pt.WithBloggers != nil && *pt.WithBloggers != t.WithBloggers {
		set("with_bloggers", *pt.WithBloggers)
	}
	if pt.Sponsor != nil && *pt.Sponsor != t.Sponsor {
		set("sponsor", *pt.Sponsor)
	}
	if pt.Story != nil && *pt.Story != t.Story {
		set("story", *pt.Story)
	}
	if len(sets) > 0 {
		if !t.Custom {
			list := make([]string, 0, len(edited))
			for _, f := range editable {
				if edited[f] {
					list = append(list, f)
				}
			}
			args = append(args, pqStrings(list))
			sets = append(sets, fmt.Sprintf("edited = $%d", len(args)))
		}
		if _, err := q.ExecContext(ctx, `UPDATE media_tasks SET `+strings.Join(sets, ", ")+`, updated_at = now() WHERE id = $1`, args...); err != nil {
			return nil, err
		}
		Event(ctx, q, t.PlanID, &t.ID, "edit", actor, fmt.Sprintf("«%s» (%s) o‘zgartirildi", t.Label, t.TeamName))
	}
	if pt.DueDate != nil && *pt.DueDate != t.DueDate {
		day := *pt.DueDate
		if t.Custom {
			if !ValidDay(day) {
				return nil, ErrBadDay
			}
			// a custom task keeps following the final from its new day
			if _, err := q.ExecContext(ctx, `UPDATE media_tasks SET due_date=$2::date, day_offset=$3, evening_sent_at=NULL, morning_sent_at=NULL,
				overdue_sent_at=NULL, escalated_at=NULL, updated_at=now() WHERE id=$1`, id, day, DaysBetween(t.FinalDate, day)); err != nil {
				return nil, err
			}
			Event(ctx, q, t.PlanID, &t.ID, "date", actor, fmt.Sprintf("«%s» (%s) sanasi: %s → %s", t.Label, t.TeamName, ShortDay(t.DueDate), ShortDay(day)))
		} else if day != "" || t.Locked {
			if _, err := SetDue(ctx, q, id, day, actor, now); err != nil {
				return nil, err
			}
		}
	}
	return GetTask(ctx, q, id, now)
}

// DeleteTask removes a task. A template task stays deleted for this team: a
// template update does not bring it back.
func DeleteTask(ctx context.Context, q Q, id int64, actor string, now time.Time) (*Task, error) {
	t, err := GetTask(ctx, q, id, now)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrNoTask
	}
	if !t.Custom && t.ItemID != nil {
		if _, err := q.ExecContext(ctx, `INSERT INTO media_task_skips (plan_id, team_id, item_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`,
			t.PlanID, t.TeamID, *t.ItemID); err != nil {
			return nil, err
		}
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM media_tasks WHERE id = $1`, id); err != nil {
		return nil, err
	}
	Event(ctx, q, t.PlanID, nil, "deleted", actor, fmt.Sprintf("«%s» (%s, %s) o‘chirildi", t.Label, t.TeamName, ShortDay(t.DueDate)))
	return t, nil
}

// CopyTask gives other teams of the plan a custom copy of a task on the same day.
func CopyTask(ctx context.Context, q Q, id int64, teams []int64, actor string, notify bool, now time.Time) ([]*Task, error) {
	t, err := GetTask(ctx, q, id, now)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrNoTask
	}
	list := []int64{}
	for _, team := range teams {
		if team != t.TeamID {
			list = append(list, team)
		}
	}
	return AddTasks(ctx, q, t.PlanID, list, TaskInput{Title: t.Title, Short: t.Short, Description: t.Description, Stage: t.Stage,
		WithBloggers: t.WithBloggers, Sponsor: t.Sponsor, DueDate: t.DueDate, Story: t.Story}, actor, notify, now)
}

// ResetTask puts a template task back to the template: texts and day.
func ResetTask(ctx context.Context, q Q, id int64, actor string, now time.Time) (*Task, error) {
	t, err := GetTask(ctx, q, id, now)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, ErrNoTask
	}
	if t.Custom || t.ItemID == nil {
		return nil, ErrNotTemplateTask
	}
	p, err := LoadPlan(ctx, q, t.PlanID)
	if err != nil || p == nil {
		return nil, err
	}
	var it Item
	var offs pqInts
	err = q.QueryRowContext(ctx, `SELECT title, short, description, stage, with_bloggers, sponsor, offsets, story FROM media_template_items WHERE id = $1`, *t.ItemID).
		Scan(&it.Title, &it.Short, &it.Description, &it.Stage, &it.WithBloggers, &it.Sponsor, &offs, &it.Story)
	if err != nil {
		return nil, ErrNotTemplateTask
	}
	pos := 0
	for i, team := range p.TeamIDs {
		if team == t.TeamID {
			pos = i
		}
	}
	for _, o := range offs {
		it.Offsets = append(it.Offsets, int(o))
	}
	off := OffsetFor(it.Offsets, pos)
	due := t.DueDate
	if t.Status == "todo" || t.Status == "returned" {
		due = AddDays(p.FinalDate, off)
	}
	if _, err := q.ExecContext(ctx, `UPDATE media_tasks SET title=$2, short=$3, description=$4, stage=$5, with_bloggers=$6, sponsor=$7,
		day_offset=$8, due_date=$9::date, locked=false, edited='{}', story=$10,
		evening_sent_at = CASE WHEN due_date = $9::date THEN evening_sent_at END,
		morning_sent_at = CASE WHEN due_date = $9::date THEN morning_sent_at END, updated_at=now() WHERE id=$1`,
		id, it.Title, it.Short, it.Description, it.Stage, it.WithBloggers, it.Sponsor, off, due, it.Story); err != nil {
		return nil, err
	}
	Event(ctx, q, t.PlanID, &t.ID, "edit", actor, fmt.Sprintf("«%s» (%s) shablonga qaytarildi", t.Label, t.TeamName))
	return GetTask(ctx, q, id, now)
}
