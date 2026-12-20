package tgbot

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
)

const (
	btnMatches = "📋 Matchlar"
	btnPhone   = "📱 Telefon raqamni yuborish"
)

var removeKeyboard = map[string]bool{"remove_keyboard": true}

func askPhoneKeyboard(ctx context.Context) replyKeyboard {
	return replyKeyboard{Keyboard: [][]keyButton{{{Text: tr(ctx, btnPhone), RequestContact: true}}}, ResizeKeyboard: true, OneTime: true}
}

func menuKeyboard(ctx context.Context) replyKeyboard {
	return replyKeyboard{Keyboard: [][]keyButton{{{Text: tr(ctx, btnMatches)}}}, ResizeKeyboard: true, IsPersistent: true}
}

const (
	textGreeting  = "Assalomu alaykum! Bu <b>United MFL Live-pult</b> boti — faqat match operatorlari uchun.\n\nKirish uchun pastdagi tugma orqali telefon raqamingizni yuboring."
	textNoAccess  = "⛔ <b>Ruxsat yo‘q.</b>\n\nBu bot faqat United MFL match operatorlari uchun. Raqamingiz ro‘yxatda bo‘lmasa, administratorga murojaat qiling."
	textNotOwn    = "Iltimos, pastdagi tugma orqali <b>o‘z</b> raqamingizni yuboring."
	textAddedHint = "\n\nRaqamingiz qo‘shilgan bo‘lsa, uni pastdagi tugma orqali yuboring."
	textLoggedOut = "Siz botdan chiqdingiz. Qayta kirish uchun /start ni bosing."
)

// ---------- messages ----------

func (b *Bot) onMessage(ctx context.Context, m *tgMessage) {
	if m.From == nil || m.Chat.Type != "private" {
		return
	}
	chatID := m.Chat.ID
	if strings.HasPrefix(strings.TrimSpace(m.Text), "/start") {
		b.noteStart(ctx, m.From)
		if _, picked := b.chatLang(ctx, chatID); !picked {
			b.askLang(ctx, chatID) // the first /start: language first, then the usual greeting
			return
		}
	}
	if t := strings.TrimSpace(m.Text); t == "/lang" || t == "/til" {
		b.askLang(ctx, chatID)
		return
	}
	if b.mode == ModeMedia {
		b.onMediaBotMessage(ctx, m)
		return
	}

	if m.Contact != nil {
		b.onContact(ctx, m)
		return
	}

	op, err := b.operatorFor(ctx, m.From.ID)
	if err != nil {
		slog.Error("telegram bot: access check", "err", err)
		b.sendText(ctx, chatID, tr(ctx, "Ichki xato. Birozdan so‘ng urinib ko‘ring."), nil)
		return
	}
	text := strings.TrimSpace(m.Text)
	if op == nil {
		b.unlink(ctx, m.From.ID) // stale link: blocked, phone changed, role changed
		b.dropSession(chatID)
		if strings.HasPrefix(text, "/start") {
			b.sendText(ctx, chatID, tr(ctx, textGreeting), askPhoneKeyboard(ctx))
		} else {
			b.sendText(ctx, chatID, tr(ctx, textNoAccess)+tr(ctx, textAddedHint), askPhoneKeyboard(ctx))
		}
		return
	}

	s := b.sess(chatID)
	switch {
	case text == "/logout":
		b.unlink(ctx, m.From.ID)
		b.dropSession(chatID)
		b.sendText(ctx, chatID, tr(ctx, textLoggedOut), removeKeyboard)
	default: // /start, /matches, «📋 Matchlar» or anything else: the match list
		if s.pending != nil {
			s.pending = nil
		}
		b.showList(ctx, op, chatID, 0)
	}
}

func (b *Bot) onContact(ctx context.Context, m *tgMessage) {
	chatID := m.Chat.ID
	if m.Contact.UserID != m.From.ID {
		// a forwarded or picked contact of someone else proves nothing
		b.sendText(ctx, chatID, tr(ctx, textNotOwn), askPhoneKeyboard(ctx))
		return
	}
	op, err := b.link(ctx, m.From, chatID, m.Contact.PhoneNumber)
	if err != nil {
		slog.Error("telegram bot: link", "err", err)
		b.sendText(ctx, chatID, tr(ctx, "Ichki xato. Birozdan so‘ng urinib ko‘ring."), nil)
		return
	}
	if op == nil {
		slog.Info("telegram bot: access denied", "tg_user_id", m.From.ID, "username", m.From.Username)
		b.sendText(ctx, chatID, tr(ctx, textNoAccess), removeKeyboard)
		return
	}
	slog.Info("telegram bot: operator linked", "user_id", op.UserID, "tg_user_id", m.From.ID)
	b.sendText(ctx, chatID, trf(ctx, "✅ Xush kelibsiz, <b>%s</b>!\n\nMatchni tanlang — hisob, voqealar va taymlar shu yerdan boshqariladi. Sayt darhol yangilanadi.", html.EscapeString(op.Name)), menuKeyboard(ctx))
	b.showList(ctx, op, chatID, 0)
}

// ---------- callbacks ----------

func (b *Bot) onCallback(ctx context.Context, q *tgCallback) {
	if q.Message == nil || q.Message.Chat.Type != "private" {
		_ = b.tg.answer(ctx, q.ID, "", false)
		return
	}
	if strings.HasPrefix(q.Data, cbLang) {
		b.onLangCallback(ctx, q)
		return
	}
	if b.mode == ModeMedia {
		b.onMediaCallback(ctx, q)
		return
	}
	chatID, msgID := q.Message.Chat.ID, q.Message.MessageID
	op, err := b.operatorFor(ctx, q.From.ID)
	if err != nil {
		slog.Error("telegram bot: access check", "err", err)
		_ = b.tg.answer(ctx, q.ID, tr(ctx, "Ichki xato"), true)
		return
	}
	if op == nil {
		b.unlink(ctx, q.From.ID)
		b.dropSession(chatID)
		_ = b.tg.answer(ctx, q.ID, tr(ctx, "⛔ Ruxsat yo‘q"), true)
		_ = b.tg.edit(ctx, chatID, msgID, tr(ctx, textNoAccess), &inlineKeyboard{Rows: [][]button{}})
		return
	}
	toast, alert, err := b.dispatch(ctx, op, chatID, msgID, q.Data)
	if err != nil {
		var ce *callError
		if !errors.As(err, &ce) {
			slog.Warn("telegram bot: action failed", "data", q.Data, "err", err)
		}
		toast, alert = "⚠️ "+err.Error(), true
	}
	if len([]rune(toast)) > 190 {
		toast = string([]rune(toast)[:190]) + "…"
	}
	_ = b.tg.answer(ctx, q.ID, toast, alert)
}

func (b *Bot) dispatch(ctx context.Context, op *operator, chatID int64, msgID int, data string) (toast string, alert bool, err error) {
	parts := strings.Split(data, ":")
	arg := func(i int) string {
		if i < len(parts) {
			return parts[i]
		}
		return ""
	}
	id, _ := strconv.ParseInt(arg(1), 10, 64)
	s := b.sess(chatID)

	switch parts[0] {
	case "L":
		s.pending = nil
		return "", false, b.showList(ctx, op, chatID, msgID)

	case "M":
		s.pending = nil
		return "", false, b.showConsole(ctx, op, chatID, msgID, id, nil)

	case "S":
		s.pending = nil
		if arg(2) == "a" {
			s.side[id] = "away"
		} else {
			s.side[id] = "home"
		}
		return "", false, b.showConsole(ctx, op, chatID, msgID, id, nil)

	case "E":
		return b.startEvent(ctx, op, chatID, msgID, s, id, arg(2))

	case "P":
		return b.pickPlayer(ctx, op, chatID, msgID, s, arg(1))

	case "T": // minute button of older bot versions: the minute is automatic now
		return tr(ctx, "Daqiqa avtomatik — match soati bo‘yicha"), false, nil

	case "R":
		return b.period(ctx, op, chatID, msgID, s, id, arg(2))

	case "G":
		s.pending = nil
		d, err := b.loadMatch(ctx, op, id)
		if err != nil {
			return "", false, err
		}
		text, kb := logScreen(ctx, d)
		return "", false, b.tg.edit(ctx, chatID, msgID, text, kb)

	case "D":
		eid, _ := strconv.ParseInt(arg(2), 10, 64)
		d, err := b.loadMatch(ctx, op, id)
		if err != nil {
			return "", false, err
		}
		for _, e := range d.Events {
			if e.ID == eid {
				text := trf(ctx, "🗑 <b>Voqeani o‘chirish?</b>\n\n%s\n\nHisob va saytdagi lenta avtomatik yangilanadi.", eventLine(ctx, &d.Match, e))
				kb := &inlineKeyboard{Rows: [][]button{
					{{Text: tr(ctx, "✅ Ha, o‘chirish"), Data: fmt.Sprintf("X:%d:%d", id, eid)}},
					{{Text: tr(ctx, "⬅️ Orqaga"), Data: fmt.Sprintf("G:%d", id)}},
				}}
				return "", false, b.tg.edit(ctx, chatID, msgID, text, kb)
			}
		}
		text, kb := logScreen(ctx, d)
		return tr(ctx, "Voqea allaqachon o‘chirilgan"), false, b.tg.edit(ctx, chatID, msgID, text, kb)

	case "O": // reload the page of the stadium screens; the message stays as it is
		var res struct {
			Online bool `json:"online"`
		}
		if err := b.call(ctx, op, http.MethodPost, "/api/v1/admin/board/reload", map[string]any{}, "", &res); err != nil {
			return "", false, err
		}
		if !res.Online {
			return tr(ctx, "⚠️ Ochiq tablo topilmadi. Monitorda sahifa ochiqligini va internetni tekshiring."), true, nil
		}
		return tr(ctx, "🖥 Tablo bir necha soniyada qayta yuklanadi"), false, nil

	case "N": // a label button
		return "", false, nil

	case "K": // Secret cards
		s.pending = nil
		return "", false, b.showCards(ctx, op, chatID, msgID, id, nil)

	case "C": // C:<match>:<h|a>:<card> — the card a team got; tapping it again clears it
		side := "home"
		if arg(2) == "a" {
			side = "away"
		}
		d, err := b.loadMatch(ctx, op, id)
		if err != nil {
			return "", false, err
		}
		body := map[string]any{"side": side, "card": arg(3), "half": d.Match.halfNo()}
		if c := d.cardOf(d.Match.halfNo(), side); c != nil && c.Card == arg(3) {
			body["card"] = ""
		}
		var nd matchDetail
		if err := b.call(ctx, op, http.MethodPut, fmt.Sprintf("/api/v1/admin/matches/%d/cards", id), body, "", &nd); err != nil {
			return "", false, err
		}
		toast := "✅ " + d.Match.teamName(ctx, side) + ": " + tr(ctx, cardLabel[arg(3)])
		if body["card"] == "" {
			toast = tr(ctx, "Karta olib tashlandi")
		}
		return toast, false, b.showCards(ctx, op, chatID, msgID, id, &nd)

	case "V": // videos on the big screen
		var nd matchDetail
		if err := b.call(ctx, op, http.MethodPost, fmt.Sprintf("/api/v1/admin/matches/%d/cards/show", id), map[string]any{}, "", &nd); err != nil {
			return "", false, err
		}
		return tr(ctx, "📺 Videolar katta ekranda"), false, b.showCards(ctx, op, chatID, msgID, id, &nd)

	case "Y": // Y:<match>:<h|a><1|0|u> — how a «Penalti» card ended: 1 goal (+1), 0 missed, u undo
		a := arg(2)
		if len(a) != 2 || (a[0] != 'h' && a[0] != 'a') || !strings.ContainsRune("10u", rune(a[1])) {
			return tr(ctx, "Noma’lum tugma"), false, nil
		}
		d, err := b.loadMatch(ctx, op, id)
		if err != nil {
			return "", false, err
		}
		side := map[byte]string{'h': "home", 'a': "away"}[a[0]]
		body := map[string]any{"side": side, "half": d.Match.halfNo(), "scored": nil}
		toast := tr(ctx, "↩️ Penalti natijasi bekor qilindi")
		switch a[1] {
		case '1':
			body["scored"] = true
			toast = "⚽ " + d.Match.teamName(ctx, side) + tr(ctx, ": penalti gol, +1")
		case '0':
			body["scored"] = false
			toast = "❌ " + d.Match.teamName(ctx, side) + tr(ctx, ": penalti o‘tmadi")
		}
		var nd matchDetail
		if err := b.call(ctx, op, http.MethodPost, fmt.Sprintf("/api/v1/admin/matches/%d/cards/penalty", id), body, "", &nd); err != nil {
			return "", false, err
		}
		return toast, false, b.showCards(ctx, op, chatID, msgID, id, &nd)

	case "H": // H:<match>:<h|a><+|-> — a goal given before kick-off (the other team was fined)
		a := arg(2)
		if len(a) != 2 || (a[0] != 'h' && a[0] != 'a') || (a[1] != '+' && a[1] != '-') {
			return tr(ctx, "Noma’lum tugma"), false, nil
		}
		d, err := b.loadMatch(ctx, op, id)
		if err != nil {
			return "", false, err
		}
		m := &d.Match
		side := map[byte]string{'h': "home", 'a': "away"}[a[0]]
		home, away := m.HomeStartGoals, m.AwayStartGoals
		step := 1
		if a[1] == '-' {
			step = -1
		}
		if side == "home" {
			home = min(9, max(-9, home+step))
		} else {
			away = min(9, max(-9, away+step))
		}
		var nd matchDetail
		if err := b.call(ctx, op, http.MethodPost, fmt.Sprintf("/api/v1/admin/matches/%d/start-goals", id), map[string]any{"home": home, "away": away}, "", &nd); err != nil {
			return "", false, err
		}
		toast := trf(ctx, "⚖️ Boshlang‘ich hisob %d:%d", home, away)
		if nm := &nd.Match; isLive(nm) { // a manual fix during the match: the score the board shows
			toast = trf(ctx, "⚖️ Hisob o‘zgartirildi: %d:%d", score(nm.HomeScore), score(nm.AwayScore))
		}
		s.pending = nil
		return toast, false, b.showConsole(ctx, op, chatID, msgID, id, &nd)

	case "U", "Z": // resume / pause the clock
		action, done := "resume", tr(ctx, "▶️ Taymer yoqildi")
		if parts[0] == "Z" {
			action, done = "pause", tr(ctx, "⏸ Taymer to‘xtatildi")
		}
		var nd matchDetail
		if err := b.call(ctx, op, http.MethodPost, fmt.Sprintf("/api/v1/admin/matches/%d/clock", id), map[string]string{"action": action}, "", &nd); err != nil {
			return "", false, err
		}
		s.pending = nil
		return done, false, b.showConsole(ctx, op, chatID, msgID, id, &nd)

	case "B": // the red ball is on the pitch
		var nd matchDetail
		if err := b.call(ctx, op, http.MethodPost, fmt.Sprintf("/api/v1/admin/matches/%d/red-ball", id), map[string]any{}, "", &nd); err != nil {
			return "", false, err
		}
		return tr(ctx, "⚽ To‘p o‘yinda — taymer yurdi, gollar ×2"), false, b.showConsole(ctx, op, chatID, msgID, id, &nd)

	case "Q", "W": // kick series (Q media penalty, W Bullitality): s start, h1/h0/a1/a0 a kick, u undo, f finish
		api := "media-penalty"
		if parts[0] == "W" {
			api = "bullitality"
		}
		var path string
		var body any = map[string]any{}
		switch a := arg(2); a {
		case "s":
			path = "start"
		case "u":
			path = "undo"
		case "f":
			path = "finish"
		case "h1", "h0", "a1", "a0":
			side := map[byte]string{'h': "home", 'a': "away"}[a[0]]
			path, body = "kick", map[string]any{"side": side, "scored": a[1] == '1'}
		default:
			return tr(ctx, "Noma’lum tugma"), false, nil
		}
		var nd matchDetail
		if err := b.call(ctx, op, http.MethodPost, fmt.Sprintf("/api/v1/admin/matches/%d/%s/%s", id, api, path), body, "", &nd); err != nil {
			return "", false, err
		}
		toast := tr(ctx, "🎯 Media penalti boshlandi")
		if parts[0] == "W" {
			toast = tr(ctx, "🥅 Bullitality boshlandi")
		}
		switch {
		case nd.series(parts[0]).stage == "done" && path != "undo":
			toast = seriesResult(ctx, &nd.Match, parts[0])
			toast = strings.NewReplacer("<b>", "", "</b>", "").Replace(toast)
		case path == "undo":
			toast = tr(ctx, "↩️ Oxirgi zarba bekor qilindi")
		case path == "kick":
			toast = tr(ctx, "✅ Gol")
			if arg(2)[1] == '0' {
				toast = tr(ctx, "❌ O‘tkazdi")
			}
		}
		return toast, false, b.showConsole(ctx, op, chatID, msgID, id, &nd)

	case "X":
		eid, _ := strconv.ParseInt(arg(2), 10, 64)
		err := b.call(ctx, op, http.MethodDelete, fmt.Sprintf("/api/v1/admin/matches/%d/events/%d", id, eid), nil, "", nil)
		var ce *callError
		if err != nil && !(errors.As(err, &ce) && ce.Status == http.StatusNotFound) {
			return "", false, err
		}
		d, err := b.loadMatch(ctx, op, id)
		if err != nil {
			return "", false, err
		}
		text, kb := logScreen(ctx, d)
		return tr(ctx, "🗑 O‘chirildi"), false, b.tg.edit(ctx, chatID, msgID, text, kb)
	}
	return tr(ctx, "Noma’lum tugma"), false, nil
}

func (b *Bot) startEvent(ctx context.Context, op *operator, chatID int64, msgID int, s *session, id int64, code string) (string, bool, error) {
	k, ok := kindByCode(code)
	if !ok {
		return tr(ctx, "Noma’lum hodisa"), true, nil
	}
	d, err := b.loadMatch(ctx, op, id)
	if err != nil {
		return "", false, err
	}
	m := &d.Match
	shootout := k.typ == "shootout_scored" || k.typ == "shootout_missed"
	if !isLive(m) || m.Period == "HT" || shootout != (m.Period == "PEN") {
		_ = b.showConsole(ctx, op, chatID, msgID, id, d)
		return tr(ctx, "Hozir bu hodisani kiritib bo‘lmaydi — pult yangilandi"), true, nil
	}
	side := s.side[id]
	if side == "" {
		side = "home"
	}
	p := &pending{matchID: id, side: side, kind: k, key: newKey(), msgID: msgID}
	on, bench := currentLineup(d, side)
	if len(on)+len(bench) == 0 {
		t := m.Home
		if side == "away" {
			t = m.Away
		}
		if t != nil {
			on = b.squad(ctx, t.ID)
		}
	}
	if k.typ == "sub" {
		p.people = on
	} else {
		p.people = append(append([]person(nil), on...), bench...)
	}
	s.pending = p
	text, kb := pickerScreen(ctx, d, p, b.now())
	return "", false, b.tg.edit(ctx, chatID, msgID, text, kb)
}

func (b *Bot) pickPlayer(ctx context.Context, op *operator, chatID int64, msgID int, s *session, raw string) (string, bool, error) {
	p := s.pending
	if p == nil || p.msgID != msgID {
		return tr(ctx, "Bu tugma eskirgan — pultni qayta oching"), true, nil
	}
	idx, err := strconv.Atoi(raw)
	if err != nil || idx < -1 || idx >= len(p.people) {
		return tr(ctx, "Bu tugma eskirgan"), true, nil
	}
	var chosen *person
	if idx >= 0 {
		c := p.people[idx]
		chosen = &c
	}
	d, err := b.loadMatch(ctx, op, p.matchID)
	if err != nil {
		return "", false, err
	}

	if p.kind.typ == "sub" && p.out == nil {
		if chosen == nil {
			return tr(ctx, "Kim chiqishini tanlang"), true, nil
		}
		// step 2: who comes on — the bench, or the rest of the roster without a lineup
		p.out = chosen
		on, bench := currentLineup(d, p.side)
		if len(on)+len(bench) == 0 {
			var rest []person
			for _, x := range p.people {
				if !x.same(chosen.ID, chosen.Name) {
					rest = append(rest, x)
				}
			}
			bench = rest
		}
		p.people = bench
		text, kb := pickerScreen(ctx, d, p, b.now())
		return "", false, b.tg.edit(ctx, chatID, msgID, text, kb)
	}
	if p.kind.typ == "sub" && chosen == nil {
		return tr(ctx, "Kim kirishini tanlang"), true, nil
	}

	// the minute comes from the match clock at the moment the event is recorded
	m := &d.Match
	shootout := p.kind.typ == "shootout_scored" || p.kind.typ == "shootout_missed"
	if !isLive(m) || m.Period == "HT" || shootout != (m.Period == "PEN") {
		s.pending = nil
		_ = b.showConsole(ctx, op, chatID, msgID, p.matchID, d)
		return tr(ctx, "Hozir bu hodisani kiritib bo‘lmaydi — pult yangilandi"), true, nil
	}
	minute, extra, _ := clock(ctx, m, b.now())
	if shootout {
		minute, extra = 120, 0
	}
	body := map[string]any{
		"side": p.side, "type": p.kind.typ, "minute": minute, "extra_minute": extra,
		"player_id": nil, "player_name": "", "related_player_id": nil, "related_player_name": "", "source": "live",
	}
	if chosen != nil {
		body["player_id"], body["player_name"] = chosen.ID, chosen.Name
	}
	if p.out != nil { // substitution: player = coming on, related = going off
		body["related_player_id"], body["related_player_name"] = p.out.ID, p.out.Name
	}
	if p.kind.code == mediaGoal {
		body["media"] = true
	}
	if err := b.call(ctx, op, http.MethodPost, fmt.Sprintf("/api/v1/admin/matches/%d/events", p.matchID), body, p.key, nil); err != nil {
		return "", false, err
	}
	s.pending = nil
	label := tr(ctx, eventLabel[p.kind.typ])
	if p.kind.code == mediaGoal {
		label = tr(ctx, "⭐ Media o‘yinchi goli")
	}
	toast := fmt.Sprintf("✅ %s · %s · %s", minuteLabel(d.Match.showMin(minute), extra), label, d.Match.teamName(ctx, p.side))
	if chosen != nil {
		toast += " · " + chosen.Name
	}
	return toast, false, b.showConsole(ctx, op, chatID, msgID, p.matchID, nil)
}

func (b *Bot) period(ctx context.Context, op *operator, chatID int64, msgID int, s *session, id int64, to string) (string, bool, error) {
	s.pending = nil
	if to == "FT" { // finishing is final for the standings: ask first
		d, err := b.loadMatch(ctx, op, id)
		if err != nil {
			return "", false, err
		}
		m := &d.Match
		text := trf(ctx, "🏁 <b>Matchni yakunlash?</b>\n\nYakuniy hisob: <b>%s %d:%d %s</b>", html.EscapeString(m.teamName(ctx, "home")),
			score(m.HomeScore), score(m.AwayScore), html.EscapeString(m.teamName(ctx, "away")))
		if m.HomePen != nil && m.AwayPen != nil {
			text += trf(ctx, "\nPenaltilar: %d:%d", *m.HomePen, *m.AwayPen)
		}
		text += tr(ctx, "\n\nYakunlangach, natija turnir jadvaliga tushadi.")
		kb := &inlineKeyboard{Rows: [][]button{
			{{Text: tr(ctx, "🏁 Ha, yakunlash"), Data: fmt.Sprintf("R:%d:FT!", id)}},
			{{Text: tr(ctx, "⬅️ Orqaga"), Data: fmt.Sprintf("M:%d", id)}},
		}}
		return "", false, b.tg.edit(ctx, chatID, msgID, text, kb)
	}
	to = strings.TrimSuffix(to, "!")
	if _, ok := periodDone[to]; !ok {
		return tr(ctx, "Noma’lum davr"), true, nil
	}
	var d matchDetail
	if err := b.call(ctx, op, http.MethodPost, fmt.Sprintf("/api/v1/admin/matches/%d/period", id), map[string]string{"period": to}, "", &d); err != nil {
		return "", false, err
	}
	return "✅ " + tr(ctx, periodDone[to]), false, b.showConsole(ctx, op, chatID, msgID, id, &d)
}

// ---------- screens ----------

func (b *Bot) sendText(ctx context.Context, chatID int64, text string, markup any) {
	parts := splitMessage(text, maxMessageRunes)
	for i, part := range parts {
		var m any // the keyboard goes with the last part only
		if i == len(parts)-1 {
			m = markup
		}
		if _, err := b.tg.send(ctx, chatID, part, m); err != nil {
			slog.Warn("telegram send", "err", err)
			return
		}
	}
}

// maxMessageRunes keeps each part under Telegram's 4096-character limit with
// room for emoji, which count as two characters there.
const maxMessageRunes = 3800

// splitMessage cuts text into parts of at most limit runes, preferring line
// breaks, then spaces. It never cuts inside an HTML entity (&amp;) or tag, so
// every part stays valid for parse_mode=HTML as long as tags do not span lines.
func splitMessage(text string, limit int) []string {
	var parts []string
	r := []rune(text)
	for len(r) > limit {
		cut := -1
		for i := limit; i > limit/2; i-- {
			if r[i] == '\n' {
				cut = i
				break
			}
		}
		if cut < 0 {
			for i := limit; i > limit/2; i-- {
				if r[i] == ' ' {
					cut = i
					break
				}
			}
		}
		if cut < 0 {
			cut = limit
		}
		// step back out of an entity or a tag that the cut would split
		for i := cut - 1; i >= 0 && i > cut-12; i-- {
			if r[i] == ';' || r[i] == '>' || r[i] == ' ' || r[i] == '\n' {
				break
			}
			if r[i] == '&' || r[i] == '<' {
				cut = i
				break
			}
		}
		if p := strings.TrimRight(string(r[:cut]), " \n"); p != "" {
			parts = append(parts, p)
		}
		r = []rune(strings.TrimLeft(string(r[cut:]), " \n"))
	}
	if len(r) > 0 || len(parts) == 0 {
		parts = append(parts, string(r))
	}
	return parts
}

// show edits msgID, or sends a new message when msgID is 0.
func (b *Bot) show(ctx context.Context, chatID int64, msgID int, text string, kb *inlineKeyboard) error {
	if msgID == 0 {
		_, err := b.tg.send(ctx, chatID, text, kb)
		return err
	}
	return b.tg.edit(ctx, chatID, msgID, text, kb)
}

func (b *Bot) showList(ctx context.Context, op *operator, chatID int64, msgID int) error {
	list, err := b.activeMatches(ctx, op)
	if err != nil {
		if msgID == 0 {
			b.sendText(ctx, chatID, "⚠️ "+html.EscapeString(err.Error()), nil)
			return nil
		}
		return err
	}
	text := tr(ctx, "📋 <b>Faol matchlar</b>\nMatchni tanlang:")
	rows := [][]button{}
	if len(list) == 0 {
		text = tr(ctx, "📋 <b>Faol matchlar yo‘q</b>\n\nMatch admin panelning «Matchlar» bo‘limida yaratiladi.")
	}
	for i, m := range list {
		if i == 20 {
			break
		}
		var label string
		if isLive(&m) {
			_, _, c := clock(ctx, &m, b.now())
			if m.Period == "HT" {
				c = tr(ctx, "tanaffus")
			}
			label = fmt.Sprintf("🔴 %s %d:%d %s · %s", m.teamName(ctx, "home"), score(m.HomeScore), score(m.AwayScore), m.teamName(ctx, "away"), c)
		} else {
			label = fmt.Sprintf("%s · %s — %s", fmtKickoff(ctx, m.KickoffAt), m.teamName(ctx, "home"), m.teamName(ctx, "away"))
		}
		rows = append(rows, []button{{Text: label, Data: fmt.Sprintf("M:%d", m.ID)}})
	}
	rows = append(rows, []button{{Text: tr(ctx, "🔄 Yangilash"), Data: "L"}}, boardReloadRow(ctx))
	return b.show(ctx, chatID, msgID, text, &inlineKeyboard{Rows: rows})
}

func (b *Bot) showConsole(ctx context.Context, op *operator, chatID int64, msgID int, id int64, d *matchDetail) error {
	if d == nil {
		var err error
		if d, err = b.loadMatch(ctx, op, id); err != nil {
			return err
		}
	}
	ss := b.sess(chatID)
	b.mu.Lock()
	ss.watch = id
	side := ss.side[id]
	b.mu.Unlock()
	if side == "" {
		side = "home"
	}
	text, kb := consoleScreen(ctx, d, side, b.now)
	return b.show(ctx, chatID, msgID, text, kb)
}

func (b *Bot) showCards(ctx context.Context, op *operator, chatID int64, msgID int, id int64, d *matchDetail) error {
	if d == nil {
		var err error
		if d, err = b.loadMatch(ctx, op, id); err != nil {
			return err
		}
	}
	ss := b.sess(chatID)
	b.mu.Lock()
	ss.watch = id
	b.mu.Unlock()
	text, kb := cardsScreen(ctx, d, b.now())
	return b.show(ctx, chatID, msgID, text, kb)
}
