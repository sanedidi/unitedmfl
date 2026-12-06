package tgbot

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"time"
)

// Notify tells operators that a Secret card break or the red ball is coming
// (signals of api.RunMatchRules). The message goes to the chats that opened
// this match's console; when none did — to every linked operator.
func (b *Bot) Notify(ctx context.Context, matchID int64, half int, kind string) {
	if b.mode != ModeLive || b.db == nil {
		return
	}
	nctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rows, err := b.db.QueryContext(nctx, `SELECT tg_user_id, chat_id FROM telegram_links WHERE chat_id IS NOT NULL`)
	if err != nil {
		slog.Warn("telegram notify", "err", err)
		return
	}
	type target struct{ user, chat int64 }
	var all, watching []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.user, &t.chat) != nil {
			continue
		}
		all = append(all, t)
		b.mu.Lock()
		if s := b.sessions[t.chat]; s != nil && s.watch == matchID {
			watching = append(watching, t)
		}
		b.mu.Unlock()
	}
	rows.Close()
	if len(watching) > 0 {
		all = watching
	}
	for _, t := range all {
		op, err := b.operatorFor(nctx, t.user)
		if err != nil || op == nil {
			continue
		}
		l, _ := b.chatLang(nctx, t.chat)
		lctx := withLang(nctx, l)
		d, err := b.loadMatch(lctx, op, matchID)
		if err != nil {
			slog.Warn("telegram notify: load match", "match", matchID, "err", err)
			continue
		}
		text, kb := notifyScreen(lctx, d, half, kind, b.now())
		if text == "" {
			continue
		}
		if _, err := b.tg.send(lctx, t.chat, text, kb); err != nil {
			slog.Warn("telegram notify: send", "chat", t.chat, "err", err)
		}
	}
}

func notifyScreen(ctx context.Context, d *matchDetail, half int, kind string, now time.Time) (string, *inlineKeyboard) {
	m := &d.Match
	teams := fmt.Sprintf("%s %d:%d %s", html.EscapeString(m.teamName(ctx, "home")), score(m.HomeScore), score(m.AwayScore), html.EscapeString(m.teamName(ctx, "away")))
	console := button{Text: tr(ctx, "📟 Pult"), Data: fmt.Sprintf("M:%d", m.ID)}
	switch kind {
	case "card_soon":
		return trf(ctx, "🃏 <b>Secret card 20 soniyadan keyin</b>\n%s · %d-taym\n\n%d:00 da taymer o‘zi to‘xtaydi va katta ekranda «Secret card» chiqadi. Kartalarni tayyorlang.", teams, half, m.CardMinute),
			&inlineKeyboard{Rows: [][]button{{{Text: tr(ctx, "🃏 Kartalar"), Data: fmt.Sprintf("K:%d", m.ID)}, console}}}
	case "card_pick":
		return cardsScreen(ctx, d, now)
	case "red_soon":
		return trf(ctx, "🔴 <b>Power ball 20 soniyadan keyin</b>\n%s · %d-taym\n\nPower ballni tayyorlang.", teams, half),
			&inlineKeyboard{Rows: [][]button{{console}}}
	case "red_now":
		return trf(ctx, "🔴 <b>Power ballni maydonga tashlang!</b>\n%s · %d-taym\n\n⏸ Taymer to‘xtatildi. To‘p o‘yinga kirgach «To‘p o‘yinga kirdi»ni bosing — taymer yana yuradi.\nOxirgi %d daqiqa: har bir gol 2 gol bo‘lib hisoblanadi.", teams, half, m.RedBallMinutes),
			&inlineKeyboard{Rows: [][]button{{{Text: tr(ctx, "⚽ To‘p o‘yinga kirdi"), Data: fmt.Sprintf("B:%d", m.ID)}}, {console}}}
	}
	return "", nil
}
