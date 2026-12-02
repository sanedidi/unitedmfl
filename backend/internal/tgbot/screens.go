package tgbot

import (
	"context"
	"fmt"
	"html"
	"sort"
	"strings"
	"time"
)

func esc(s string) string { return html.EscapeString(s) }

func header(ctx context.Context, m *match, now time.Time) string {
	var sb strings.Builder
	var tags []string
	if m.Stage != nil && m.Stage.Name != "" {
		tags = append(tags, m.Stage.Name)
	}
	if m.Round != "" {
		tags = append(tags, m.Round)
	}
	if len(tags) > 0 {
		sb.WriteString("🏆 " + esc(strings.Join(tags, " · ")) + "\n")
	}
	status := tr(ctx, statusLabel[m.Status])
	if status == "" {
		status = m.Status
	}
	switch {
	case isLive(m):
		_, _, c := clock(ctx, m, now)
		line := status
		if pl := tr(ctx, periodLabel[m.Period]); pl != "" && m.Period != "HT" {
			line += " · " + pl
		}
		if c != "" && m.Period != "HT" && m.Period != "PEN" {
			line += " · <b>" + c + "</b>"
		}
		sb.WriteString(line + "\n")
	case m.Status == "scheduled":
		sb.WriteString(status + " · " + fmtKickoff(ctx, m.KickoffAt) + "\n")
	default:
		sb.WriteString(status + "\n")
	}
	sb.WriteString(fmt.Sprintf("\n<b>%s</b>   <b>%d : %d</b>   <b>%s</b>\n", esc(m.teamName(ctx, "home")), score(m.HomeScore), score(m.AwayScore), esc(m.teamName(ctx, "away"))))
	if m.HomePen != nil && m.AwayPen != nil {
		sb.WriteString(trf(ctx, "Penaltilar: <b>%d:%d</b>\n", *m.HomePen, *m.AwayPen))
	}
	if m.Venue != "" && !isLive(m) {
		sb.WriteString("📍 " + esc(m.Venue) + "\n")
	}
	return sb.String()
}

// newestFirst returns events newest first.
func newestFirst(evs []event) []event {
	out := append([]event(nil), evs...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Minute != b.Minute {
			return a.Minute > b.Minute
		}
		if a.ExtraMinute != b.ExtraMinute {
			return a.ExtraMinute > b.ExtraMinute
		}
		return a.ID > b.ID
	})
	return out
}

func consoleScreen(ctx context.Context, d *matchDetail, side string, now func() time.Time) (string, *inlineKeyboard) {
	m := &d.Match
	var sb strings.Builder
	sb.WriteString(header(ctx, m, now()))

	evs := newestFirst(d.Events)
	if len(evs) > 0 {
		sb.WriteString(tr(ctx, "\n<b>So‘nggi voqealar</b>\n"))
		for i, e := range evs {
			if i == 6 {
				sb.WriteString(trf(ctx, "… yana %d ta\n", len(evs)-6))
				break
			}
			sb.WriteString(eventLine(ctx, m, e) + "\n")
		}
	}

	rows := [][]button{}
	if isLive(m) && m.Period != "HT" {
		sb.WriteString(trf(ctx, "\nHodisa qaysi jamoaga: <b>%s</b>", esc(m.teamName(ctx, side))))
		mark := func(s string) string {
			if s == side {
				return "✅ " + m.teamName(ctx, s)
			}
			return m.teamName(ctx, s)
		}
		rows = append(rows, []button{
			{Text: mark("home"), Data: fmt.Sprintf("S:%d:h", m.ID)},
			{Text: mark("away"), Data: fmt.Sprintf("S:%d:a", m.ID)},
		})
		list := kinds
		if m.Period == "PEN" {
			list = shootoutKinds
		}
		for i := 0; i < len(list); i += 2 {
			row := []button{{Text: tr(ctx, list[i].label), Data: fmt.Sprintf("E:%d:%s", m.ID, list[i].code)}}
			if i+1 < len(list) {
				row = append(row, button{Text: tr(ctx, list[i+1].label), Data: fmt.Sprintf("E:%d:%s", m.ID, list[i+1].code)})
			}
			rows = append(rows, row)
		}
	}
	if m.Status != "finished" && m.Status != "cancelled" && m.Status != "postponed" {
		for _, st := range nextPeriods[m.Period] {
			rows = append(rows, []button{{Text: tr(ctx, st.label), Data: fmt.Sprintf("R:%d:%s", m.ID, st.period)}})
		}
	}
	rows = append(rows,
		[]button{{Text: tr(ctx, "📜 Voqealar"), Data: fmt.Sprintf("G:%d", m.ID)}, {Text: tr(ctx, "🔄 Yangilash"), Data: fmt.Sprintf("M:%d", m.ID)}},
		[]button{{Text: tr(ctx, "⬅️ Matchlar"), Data: "L"}},
	)
	return sb.String(), &inlineKeyboard{Rows: rows}
}

func pickerScreen(ctx context.Context, d *matchDetail, p *pending, now time.Time) (string, *inlineKeyboard) {
	m := &d.Match
	prompt := tr(ctx, p.kind.prompt)
	if p.kind.typ == "sub" && p.out != nil {
		prompt = tr(ctx, "↑ Kim maydonga tushadi?")
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("%s · <b>%s</b>", tr(ctx, p.kind.label), esc(m.teamName(ctx, p.side))))
	if p.kind.typ != "shootout_scored" && p.kind.typ != "shootout_missed" {
		if _, _, c := clock(ctx, m, now); c != "" {
			sb.WriteString(" · " + c)
		}
	}
	sb.WriteString("\n")
	if p.out != nil {
		sb.WriteString(trf(ctx, "↓ Chiqadi: <b>%s</b>\n", esc(p.out.Name)))
	}
	if p.kind.typ == "own_goal" {
		sb.WriteString(tr(ctx, "<i>Gol raqib jamoasi hisobiga yoziladi.</i>\n"))
	}
	sb.WriteString("\n" + prompt)
	if len(p.people) == 0 {
		sb.WriteString(tr(ctx, "\n\n<i>Jamoada o‘yinchilar yo‘q — admin panelda tarkib yoki o‘yinchilarni qo‘shing.</i>"))
	}
	if p.kind.typ != "shootout_scored" && p.kind.typ != "shootout_missed" {
		sb.WriteString(tr(ctx, "\n\n<i>Daqiqa match soati bo‘yicha avtomatik yoziladi.</i>"))
	}

	rows := [][]button{}
	for i := 0; i < len(p.people); i += 2 {
		row := []button{{Text: p.people[i].label(), Data: fmt.Sprintf("P:%d", i)}}
		if i+1 < len(p.people) {
			row = append(row, button{Text: p.people[i+1].label(), Data: fmt.Sprintf("P:%d", i+1)})
		}
		rows = append(rows, row)
	}
	if p.kind.typ != "sub" {
		rows = append(rows, []button{{Text: tr(ctx, "👤 O‘yinchi ko‘rsatilmasin"), Data: "P:-1"}})
	}
	rows = append(rows, []button{{Text: tr(ctx, "✖️ Bekor qilish"), Data: fmt.Sprintf("M:%d", p.matchID)}})
	return sb.String(), &inlineKeyboard{Rows: rows}
}

func logScreen(ctx context.Context, d *matchDetail) (string, *inlineKeyboard) {
	m := &d.Match
	evs := newestFirst(d.Events)
	var sb strings.Builder
	sb.WriteString(trf(ctx, "📜 <b>Voqealar</b> · %s %d:%d %s\n", esc(m.teamName(ctx, "home")), score(m.HomeScore), score(m.AwayScore), esc(m.teamName(ctx, "away"))))
	rows := [][]button{}
	if len(evs) == 0 {
		sb.WriteString(tr(ctx, "\nHali voqealar yo‘q."))
	} else {
		sb.WriteString(tr(ctx, "\nXato kiritilgan voqeani o‘chirish uchun uni bosing.\n"))
	}
	for i, e := range evs {
		if i == 25 {
			sb.WriteString(trf(ctx, "\nEng so‘nggi 25 tasi ko‘rsatildi (jami %d).", len(evs)))
			break
		}
		who := e.PlayerName
		if e.Type == "formation" {
			who = e.Note
		}
		if who == "" {
			who = m.teamName(ctx, e.Side)
		}
		label := fmt.Sprintf("🗑 %s %s %s", minuteLabel(e.Minute, e.ExtraMinute), eventIcon[e.Type], surname(who))
		rows = append(rows, []button{{Text: label, Data: fmt.Sprintf("D:%d:%d", m.ID, e.ID)}})
	}
	rows = append(rows, []button{{Text: tr(ctx, "⬅️ Pultga qaytish"), Data: fmt.Sprintf("M:%d", m.ID)}})
	return sb.String(), &inlineKeyboard{Rows: rows}
}
