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
	if m.inHalfPlay() {
		sb.WriteString("⏱ <b>" + mmss(m, now) + "</b>")
		if m.ClockStartedAt == nil {
			sb.WriteString(tr(ctx, " · ⏸ taymer to‘xtatilgan"))
		}
		sb.WriteString("\n")
		if m.redBall(now) {
			sb.WriteString(tr(ctx, "🔴 <b>CLICK BALL</b> · har bir gol = 2 gol\n"))
		}
	}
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

// cardsLine lists the Secret cards of the match: «🃏 1-taym: A1 — +1 O‘yinchi · …».
// seriesLine: a kick series — kicks of each team and the result.
func seriesLine(ctx context.Context, d *matchDetail, code string) string {
	m := &d.Match
	k := d.series(code)
	if k.stage == "" {
		return ""
	}
	_, hg, hm := k.tally("home")
	_, ag, am := k.tally("away")
	var sb strings.Builder
	if code == "W" {
		sb.WriteString(tr(ctx, "\n🥅 <b>Bullitality</b>\n"))
	} else {
		sb.WriteString(tr(ctx, "\n🎯 <b>Media penalti</b>\n"))
	}
	sb.WriteString(fmt.Sprintf("%s %s <b>%d</b>\n", hm, esc(m.teamName(ctx, "home")), hg))
	sb.WriteString(fmt.Sprintf("%s %s <b>%d</b>\n", am, esc(m.teamName(ctx, "away")), ag))
	if k.stage == "done" {
		sb.WriteString(seriesResult(ctx, m, code) + "\n")
	}
	return sb.String()
}

func mpLine(ctx context.Context, d *matchDetail) string { return seriesLine(ctx, d, "Q") }

func seriesResult(ctx context.Context, m *match, code string) string {
	if code == "W" {
		switch m.BpWinner {
		case "home", "away":
			return trf(ctx, "🏆 <b>%s</b> yutdi — o‘yin uning foydasiga 1:0 dan boshlanadi", esc(m.teamName(ctx, m.BpWinner)))
		}
		return tr(ctx, "🤝 Durang — o‘yin 0:0 dan boshlanadi")
	}
	switch m.MpWinner {
	case "home", "away":
		return trf(ctx, "🏆 <b>%s</b> yutdi — asosiy hisobga +1 gol", esc(m.teamName(ctx, m.MpWinner)))
	}
	return tr(ctx, "🤝 Durang — hech kimga gol qo‘shilmaydi")
}

func mpResult(ctx context.Context, m *match) string { return seriesResult(ctx, m, "Q") }

// seriesRows: the buttons of a kick series.
func seriesRows(ctx context.Context, d *matchDetail, code string) [][]button {
	m := &d.Match
	k := d.series(code)
	var rows [][]button
	switch k.stage {
	case "":
		if code == "W" {
			rows = append(rows, []button{{Text: tr(ctx, "🥅 Bullitality boshlash"), Data: fmt.Sprintf("W:%d:s", m.ID)}})
		} else {
			rows = append(rows, []button{{Text: tr(ctx, "🎯 Media penaltini boshlash"), Data: fmt.Sprintf("Q:%d:s", m.ID)}})
		}
	case "on":
		for _, side := range []string{"home", "away"} {
			if kicks, _, _ := k.tally(side); kicks < k.kicks {
				c := side[:1]
				rows = append(rows, []button{
					{Text: trf(ctx, "✅ %s urdi", m.teamName(ctx, side)), Data: fmt.Sprintf("%s:%d:%s1", code, m.ID, c)},
					{Text: trf(ctx, "❌ %s o‘tkazdi", m.teamName(ctx, side)), Data: fmt.Sprintf("%s:%d:%s0", code, m.ID, c)},
				})
			}
		}
		row := []button{{Text: tr(ctx, "🏁 Yakunlash"), Data: fmt.Sprintf("%s:%d:f", code, m.ID)}}
		if len(k.list) > 0 {
			row = append([]button{{Text: tr(ctx, "↩️ Oxirgisini bekor qilish"), Data: fmt.Sprintf("%s:%d:u", code, m.ID)}}, row...)
		}
		rows = append(rows, row)
	case "done":
		if len(k.list) > 0 {
			rows = append(rows, []button{{Text: tr(ctx, "↩️ Oxirgi zarbani bekor qilish"), Data: fmt.Sprintf("%s:%d:u", code, m.ID)}})
		}
	}
	return rows
}

func cardsLine(ctx context.Context, d *matchDetail) string {
	var sb strings.Builder
	for half := 1; half <= 2; half++ {
		var parts []string
		for _, side := range []string{"home", "away"} {
			if c := d.cardOf(half, side); c != nil {
				p := esc(d.Match.teamName(ctx, side)) + " — " + tr(ctx, cardLabel[c.Card])
				if r := c.penaltyResult(ctx); r != "" {
					p += " " + r
				} else if c.Used {
					p += tr(ctx, " (ishlatildi)")
				}
				parts = append(parts, p)
			}
		}
		if len(parts) > 0 {
			sb.WriteString(trf(ctx, "🃏 %d-taym: %s\n", half, strings.Join(parts, " · ")))
		}
	}
	return sb.String()
}

// boardReloadRow: reload the page on the stadium screens.
func boardReloadRow(ctx context.Context) []button {
	return []button{{Text: tr(ctx, "🖥 Tabloni qayta yuklash"), Data: "O"}}
}

func consoleScreen(ctx context.Context, d *matchDetail, side string, now func() time.Time) (string, *inlineKeyboard) {
	m := &d.Match
	var sb strings.Builder
	sb.WriteString(header(ctx, m, now()))
	sb.WriteString(startGoalsLine(ctx, m))
	sb.WriteString(cardsLine(ctx, d))
	sb.WriteString(seriesLine(ctx, d, "W"))
	sb.WriteString(mpLine(ctx, d))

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
	// Secret cards and the red ball come first: they stop the game
	if m.inHalfPlay() {
		if m.ScStage != "" {
			rows = append(rows, []button{{Text: tr(ctx, "🃏 Secret card — kartalarni tanlash"), Data: fmt.Sprintf("K:%d", m.ID)}})
		}
		redWait := m.redBall(now()) && m.RedBallAckHalf < m.halfNo()
		if redWait { // the clock stopped at the click ball minute: «the ball is in play» starts it again
			rows = append(rows, []button{{Text: tr(ctx, "⚽ To‘p o‘yinga kirdi"), Data: fmt.Sprintf("B:%d", m.ID)}})
		}
		if m.ClockStartedAt == nil && !redWait {
			rows = append(rows, []button{{Text: tr(ctx, "▶️ Davom etish (taymerni yoqish)"), Data: fmt.Sprintf("U:%d", m.ID)}})
		}
	}
	// the kick series: Bullitality before the 1st half, the media penalty at half time
	if m.Status == "scheduled" {
		rows = append(rows, seriesRows(ctx, d, "W")...)
	}
	if m.Period == "HT" {
		rows = append(rows, seriesRows(ctx, d, "Q")...)
	}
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
		} else if m.redBall(now()) {
			list = redBallKinds
		}
		if !m.MediaGoalBonus { // the media rule is off for this match
			var l []kind
			for _, k := range list {
				if k.code != mediaGoal {
					l = append(l, k)
				}
			}
			list = l
		}
		for i := 0; i < len(list); i += 2 {
			row := []button{{Text: tr(ctx, list[i].label), Data: fmt.Sprintf("E:%d:%s", m.ID, list[i].code)}}
			if i+1 < len(list) {
				row = append(row, button{Text: tr(ctx, list[i+1].label), Data: fmt.Sprintf("E:%d:%s", m.ID, list[i+1].code)})
			}
			rows = append(rows, row)
		}
	}
	if m.inHalfPlay() && m.ClockStartedAt != nil {
		rows = append(rows, []button{{Text: tr(ctx, "⏯ Taymerni to‘xtatish"), Data: fmt.Sprintf("Z:%d", m.ID)}})
	}
	if m.Status != "finished" && m.Status != "cancelled" && m.Status != "postponed" {
		for _, st := range nextPeriods[m.Period] {
			rows = append(rows, []button{{Text: tr(ctx, st.label), Data: fmt.Sprintf("R:%d:%s", m.ID, st.period)}})
		}
	}
	if m.Status == "scheduled" || m.Status == "live" || m.Status == "halftime" { // a fine before kick-off, or a manual score fix during the match
		rows = append(rows, startGoalsRows(ctx, m)...)
	}
	rows = append(rows,
		[]button{{Text: tr(ctx, "📜 Voqealar"), Data: fmt.Sprintf("G:%d", m.ID)}, {Text: tr(ctx, "🔄 Yangilash"), Data: fmt.Sprintf("M:%d", m.ID)}},
		boardReloadRow(ctx),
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
	switch {
	case p.kind.code == mediaGoal && m.redBall(now):
		sb.WriteString(tr(ctx, "⭐ <b>Media o‘yinchi goli + click ball:</b> gol 3 gol bo‘lib yoziladi.\n"))
	case p.kind.code == mediaGoal:
		sb.WriteString(tr(ctx, "⭐ <b>Media o‘yinchi goli:</b> gol 2 gol bo‘lib yoziladi.\n"))
	case isGoal(p.kind.typ) && m.redBall(now):
		sb.WriteString(tr(ctx, "🔴 <b>Click ball:</b> gol 2 gol bo‘lib yoziladi.\n"))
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
		x2 := ""
		if e.Media {
			x2 = "⭐ "
		}
		if e.Value > 1 {
			x2 += fmt.Sprintf("×%d ", e.Value)
		}
		label := fmt.Sprintf("🗑 %s %s %s%s", minuteLabel(m.showMin(e.Minute), e.ExtraMinute), eventIcon[e.Type], x2, surname(who))
		rows = append(rows, []button{{Text: label, Data: fmt.Sprintf("D:%d:%d", m.ID, e.ID)}})
	}
	rows = append(rows, []button{{Text: tr(ctx, "⬅️ Pultga qaytish"), Data: fmt.Sprintf("M:%d", m.ID)}})
	return sb.String(), &inlineKeyboard{Rows: rows}
}

func isGoal(typ string) bool { return typ == "goal" || typ == "penalty_goal" || typ == "own_goal" }

// cardsScreen: pick the Secret card of each team, show the videos on the big
// screen, resume the clock.
func cardsScreen(ctx context.Context, d *matchDetail, now time.Time) (string, *inlineKeyboard) {
	m := &d.Match
	half := m.halfNo()
	var sb strings.Builder
	sb.WriteString(trf(ctx, "🃏 <b>Secret card · %d-taym</b>\n", half))
	sb.WriteString(fmt.Sprintf("<b>%s</b>   <b>%d : %d</b>   <b>%s</b>\n", esc(m.teamName(ctx, "home")), score(m.HomeScore), score(m.AwayScore), esc(m.teamName(ctx, "away"))))
	if m.ClockStartedAt == nil {
		sb.WriteString(trf(ctx, "⏸ Taymer <b>%s</b> da to‘xtatilgan.\n", mmss(m, now)))
	} else {
		sb.WriteString(trf(ctx, "⏱ Taymer ishlayapti: <b>%s</b>\n", mmss(m, now)))
	}
	sb.WriteString("\n")
	both := true
	for _, side := range []string{"home", "away"} {
		c := d.cardOf(half, side)
		name := "—"
		if c != nil {
			name = tr(ctx, cardLabel[c.Card])
			if r := c.penaltyResult(ctx); r != "" {
				name += " — " + r
			}
		} else {
			both = false
		}
		sb.WriteString(fmt.Sprintf("<b>%s</b>: %s\n", esc(m.teamName(ctx, side)), name))
	}
	switch {
	case m.ScStage == "show":
		sb.WriteString(tr(ctx, "\n📺 Videolar katta ekranda. Penalti bo‘lsa — natijasini pastda belgilang, keyin «Davom etish»."))
	case both:
		sb.WriteString(tr(ctx, "\nKartalar tanlandi — «Ekranga chiqarish» ni bosing."))
	default:
		sb.WriteString(tr(ctx, "\nHar bir jamoa qaysi kartani olganini tanlang."))
		if half == 2 {
			sb.WriteString(tr(ctx, "\n1-taymda chiqqan kartalar ko‘rsatilmaydi."))
		}
	}

	rows := [][]button{}
	for _, side := range []string{"home", "away"} {
		sc := "h"
		if side == "away" {
			sc = "a"
		}
		rows = append(rows, []button{{Text: "⬇️ " + m.teamName(ctx, side), Data: "N"}})
		c := d.cardOf(half, side)
		var row []button
		for _, code := range cardCodes {
			if d.cardTaken(half, code) {
				continue
			}
			t := tr(ctx, cardShort[code])
			if c != nil && c.Card == code {
				t = "✅ " + t
			}
			row = append(row, button{Text: t, Data: fmt.Sprintf("C:%d:%s:%s", m.ID, sc, code)})
		}
		for len(row) > 2 {
			rows = append(rows, row[:2])
			row = row[2:]
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	// a «Penalti» card: the operator answers whether it went in (a goal is +1)
	for _, side := range []string{"home", "away"} {
		c := d.cardOf(half, side)
		if c == nil || c.Card != "penalty" {
			continue
		}
		sc := side[:1]
		if c.PenaltyScored == nil {
			sb.WriteString(trf(ctx, "\n🎯 <b>%s</b> penaltisi: gol bo‘ldimi?", esc(m.teamName(ctx, side))))
			rows = append(rows, []button{
				{Text: trf(ctx, "✅ %s: gol", m.teamName(ctx, side)), Data: fmt.Sprintf("Y:%d:%s1", m.ID, sc)},
				{Text: tr(ctx, "❌ O‘tmadi"), Data: fmt.Sprintf("Y:%d:%s0", m.ID, sc)},
			})
		} else {
			rows = append(rows, []button{{Text: trf(ctx, "↩️ %s: penalti natijasini bekor qilish", m.teamName(ctx, side)), Data: fmt.Sprintf("Y:%d:%su", m.ID, sc)}})
		}
	}
	if both {
		label := tr(ctx, "📺 Ekranga chiqarish (2 video)")
		if m.ScStage == "show" {
			label = tr(ctx, "🔁 Videolarni qayta ko‘rsatish")
		}
		rows = append(rows, []button{{Text: label, Data: fmt.Sprintf("V:%d", m.ID)}})
	}
	if m.inHalfPlay() && m.ClockStartedAt == nil {
		rows = append(rows, []button{{Text: tr(ctx, "▶️ Davom etish (taymerni yoqish)"), Data: fmt.Sprintf("U:%d", m.ID)}})
	}
	rows = append(rows, []button{{Text: tr(ctx, "🔄 Yangilash"), Data: fmt.Sprintf("K:%d", m.ID)}, {Text: tr(ctx, "⬅️ Pultga qaytish"), Data: fmt.Sprintf("M:%d", m.ID)}})
	return sb.String(), &inlineKeyboard{Rows: rows}
}

// startGoalsLine: goals a team got before kick-off (the other team was fined).
func startGoalsLine(ctx context.Context, m *match) string {
	var parts []string
	for _, side := range []string{"home", "away"} {
		if n := m.startGoals(side); n != 0 {
			parts = append(parts, fmt.Sprintf("%s %+d", esc(m.teamName(ctx, side)), n))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	line := trf(ctx, "⚖️ Boshlang‘ich hisob: %s", strings.Join(parts, " · "))
	if isLive(m) {
		line = trf(ctx, "⚖️ Hisob qo‘lda tuzatilgan: %s", strings.Join(parts, " · "))
	}
	if m.StartGoalsNote != "" {
		line += " (" + esc(m.StartGoalsNote) + ")"
	}
	return line + "\n"
}

// startGoalsRows: before kick-off a team can be given goals (H:<match>:<h|a><+|->).
func startGoalsRows(ctx context.Context, m *match) [][]button {
	rows := [][]button{{
		{Text: trf(ctx, "⚖️ %s +1", m.teamName(ctx, "home")), Data: fmt.Sprintf("H:%d:h+", m.ID)},
		{Text: trf(ctx, "⚖️ %s +1", m.teamName(ctx, "away")), Data: fmt.Sprintf("H:%d:a+", m.ID)},
	}}
	var minus []button
	for _, side := range []string{"home", "away"} {
		if m.startGoals(side) > -9 {
			minus = append(minus, button{Text: trf(ctx, "➖ %s −1", m.teamName(ctx, side)), Data: fmt.Sprintf("H:%d:%s-", m.ID, side[:1])})
		}
	}
	if len(minus) > 0 {
		rows = append(rows, minus)
	}
	return rows
}
