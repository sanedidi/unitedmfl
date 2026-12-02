package media

import (
	"context"
	"fmt"
	"github.com/sanedidi/unitedmfl/backend/internal/botlang"
	"strings"
)

// TeamProgress is one team's line in the report for people who only follow the
// plan (the league's management): how much of it is done and what is late.
type TeamProgress struct {
	PlanID    int64
	GroupCode string
	FinalDate string
	Team      string
	Done      int
	Total     int
	Overdue   int  // open and past its day
	Review    int  // the link waits for a moderator
	Started   bool // the team's first task is due today or earlier
}

// TeamReport loads every team of every plan: plans by their final, teams in the
// plan's own order. lateToday counts today's open tasks as overdue too (the
// day's deadline has passed).
func TeamReport(ctx context.Context, q Q, today string, lateToday bool) ([]TeamProgress, error) {
	rows, err := q.QueryContext(ctx, `SELECT p.id, g.code, to_char(p.final_date,'YYYY-MM-DD'), tm.name,
		count(*) FILTER (WHERE t.status = 'done'), count(*),
		count(*) FILTER (WHERE t.status IN ('todo','returned') AND (t.due_date < $1::date OR ($2::boolean AND t.due_date = $1::date))),
		count(*) FILTER (WHERE t.status = 'review'), min(t.due_date) <= $1::date
		FROM media_tasks t JOIN media_plans p ON p.id = t.plan_id JOIN team_groups g ON g.id = p.group_id JOIN teams tm ON tm.id = t.team_id
		GROUP BY p.id, g.code, tm.id
		ORDER BY p.final_date, p.id, array_position(p.team_ids, tm.id) NULLS LAST, tm.name`, today, lateToday)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TeamProgress
	for rows.Next() {
		var r TeamProgress
		if err := rows.Scan(&r.PlanID, &r.GroupCode, &r.FinalDate, &r.Team, &r.Done, &r.Total, &r.Overdue, &r.Review, &r.Started); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// reportPart keeps every message well under Telegram's 4096 characters.
const reportPart = 3500

// ReportTexts is the team report as Telegram HTML: the season's total, then a
// block per group that has started, then the groups still ahead. It is split
// into several messages when it grows long; no plans — no text.
func ReportTexts(l string, rows []TeamProgress, today string) []string {
	if len(rows) == 0 {
		return nil
	}
	var done, total, overdue, review int
	for _, r := range rows {
		done, total, overdue, review = done+r.Done, total+r.Total, overdue+r.Overdue, review+r.Review
	}
	pct := 0
	if total > 0 {
		pct = done * 100 / total
	}
	head := botlang.F(l, "📊 <b>Media reja — jamoalar hisoboti, %s</b>\n\nMavsum bo‘yicha: <b>%d / %d</b> bajarildi (%d%%)", ShortDay(today), done, total, pct)
	if overdue > 0 {
		head += botlang.F(l, "\nKechikkan: %d", overdue)
	}
	if review > 0 {
		head += botlang.F(l, "\nTekshiruvda: %d", review)
	}

	var blocks, ahead []string
	for i := 0; i < len(rows); {
		j := i
		started := false
		for j < len(rows) && rows[j].PlanID == rows[i].PlanID {
			started = started || rows[j].Started
			j++
		}
		g := rows[i:j]
		i = j
		if !started {
			ahead = append(ahead, botlang.F(l, "Guruh %s (final %s)", Esc(g[0].GroupCode), ShortDay(g[0].FinalDate)))
			continue
		}
		var sb strings.Builder
		sb.WriteString(botlang.F(l, "<b>Guruh %s</b> · final %s", Esc(g[0].GroupCode), ShortDay(g[0].FinalDate)))
		for _, r := range g {
			mark := "•"
			switch {
			case r.Total > 0 && r.Done == r.Total:
				mark = "✅"
			case r.Overdue > 0:
				mark = "⚠️"
			}
			fmt.Fprintf(&sb, "\n%s %s — <b>%d / %d</b>", mark, Esc(r.Team), r.Done, r.Total)
			if r.Overdue > 0 {
				sb.WriteString(botlang.F(l, " · %d kechikdi", r.Overdue))
			}
			if r.Review > 0 {
				sb.WriteString(botlang.F(l, " · %d tekshiruvda", r.Review))
			}
		}
		blocks = append(blocks, sb.String())
	}
	if len(ahead) > 0 {
		blocks = append(blocks, botlang.T(l, "Hali boshlanmagan: ")+strings.Join(ahead, ", "))
	}

	parts := []string{head}
	for _, b := range blocks {
		if last := len(parts) - 1; len(parts[last])+2+len(b) <= reportPart {
			parts[last] += "\n\n" + b
		} else {
			parts = append(parts, b)
		}
	}
	return parts
}
