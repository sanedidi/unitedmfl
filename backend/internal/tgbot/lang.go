package tgbot

import (
	"context"
	"log/slog"
	"strings"

	"github.com/sanedidi/unitedmfl/backend/internal/botlang"
)

// Interface language. Each chat picks Uzbek or Russian at its first /start
// (and may change it with /lang); the choice lives in tg_bot_lang per bot.
// While an update is handled the chat's language rides in the context: texts,
// keyboards and API calls (X-Lang) take it from there.

const cbLang = "LANG:" // callback data: LANG:uz, LANG:ru

const textPickLang = "🌐 Tilni tanlang\n🌐 Выберите язык"

type langKey struct{}

func withLang(ctx context.Context, l string) context.Context {
	return context.WithValue(ctx, langKey{}, botlang.Norm(l))
}

// langOf is the language of the chat whose update is being handled.
func langOf(ctx context.Context) string {
	if l, ok := ctx.Value(langKey{}).(string); ok {
		return l
	}
	return botlang.UZ
}

func tr(ctx context.Context, s string) string { return botlang.T(langOf(ctx), s) }

func trf(ctx context.Context, format string, a ...any) string {
	return botlang.F(langOf(ctx), format, a...)
}

// isButton matches a reply-keyboard button in either language.
func isButton(text, uz string) bool {
	return text == uz || text == botlang.T(botlang.RU, uz)
}

// chatLang is the language the chat picked; ok is false when it never picked.
func (b *Bot) chatLang(ctx context.Context, chatID int64) (lang string, ok bool) {
	b.mu.Lock()
	l, cached := b.langs[chatID]
	b.mu.Unlock()
	if cached {
		return botlang.Norm(l), l != ""
	}
	if b.db == nil {
		return botlang.UZ, false
	}
	err := b.db.QueryRowContext(ctx, `SELECT lang FROM tg_bot_lang WHERE bot_id = $1 AND chat_id = $2`, b.botID, chatID).Scan(&l)
	if err != nil {
		l = "" // no row (or a failed read): Uzbek, asked again at /start
	}
	b.mu.Lock()
	b.langs[chatID] = l
	b.mu.Unlock()
	return botlang.Norm(l), l != ""
}

func (b *Bot) setLang(ctx context.Context, chatID int64, l string) {
	l = botlang.Norm(l)
	b.mu.Lock()
	b.langs[chatID] = l
	b.mu.Unlock()
	if b.db == nil {
		return
	}
	if _, err := b.db.ExecContext(ctx, `INSERT INTO tg_bot_lang (bot_id, chat_id, lang) VALUES ($1, $2, $3)
		ON CONFLICT (bot_id, chat_id) DO UPDATE SET lang = EXCLUDED.lang, updated_at = now()`, b.botID, chatID, l); err != nil {
		slog.Warn("telegram bot: save language", "err", err)
	}
	// the command menu of this chat in its language
	_ = b.tg.call(ctx, "setMyCommands", map[string]any{
		"commands": b.commands(l),
		"scope":    map[string]any{"type": "chat", "chat_id": chatID},
	}, nil)
}

// chatsLang returns the language of each chat (for messages sent to many chats).
func (b *Bot) chatsLang(ctx context.Context, chats []int64) map[int64]string {
	out := make(map[int64]string, len(chats))
	for _, c := range chats {
		out[c], _ = b.chatLang(ctx, c)
	}
	return out
}

func langKeyboard() *inlineKeyboard {
	return &inlineKeyboard{Rows: [][]button{{
		{Text: "🇺🇿 O‘zbekcha", Data: cbLang + botlang.UZ},
		{Text: "🇷🇺 Русский", Data: cbLang + botlang.RU},
	}}}
}

func (b *Bot) askLang(ctx context.Context, chatID int64) {
	b.sendText(ctx, chatID, textPickLang, langKeyboard())
}

// onLangCallback stores the picked language and carries on with /start.
func (b *Bot) onLangCallback(ctx context.Context, q *tgCallback) {
	chatID, msgID := q.Message.Chat.ID, q.Message.MessageID
	l := botlang.Norm(strings.TrimPrefix(q.Data, cbLang))
	b.setLang(ctx, chatID, l)
	ctx = withLang(ctx, l)
	_ = b.tg.answer(ctx, q.ID, "", false)
	_ = b.tg.edit(ctx, chatID, msgID, tr(ctx, "✅ Til: o‘zbekcha"), &inlineKeyboard{Rows: [][]button{}})
	b.onMessage(ctx, &tgMessage{From: &q.From, Chat: q.Message.Chat, Text: "/start"})
}

// commands is the bot's command menu in a language.
func (b *Bot) commands(l string) []map[string]string {
	t := func(s string) string { return botlang.T(l, s) }
	if b.mode == ModeMedia {
		return []map[string]string{
			{"command": "reja", "description": t("Jamoa media rejasi")},
			{"command": "tekshiruv", "description": t("Tekshiruv (moderator)")},
			{"command": "start", "description": t("Boshlash")},
			{"command": "lang", "description": t("Tilni o‘zgartirish")},
			{"command": "logout", "description": t("Botdan chiqish")},
		}
	}
	return []map[string]string{
		{"command": "matches", "description": t("Faol matchlar")},
		{"command": "start", "description": t("Boshlash")},
		{"command": "lang", "description": t("Tilni o‘zgartirish")},
		{"command": "logout", "description": t("Botdan chiqish")},
	}
}

// lang is the chat's language (Uzbek when it never picked).
func (b *Bot) lang(ctx context.Context, chatID int64) string {
	l, _ := b.chatLang(ctx, chatID)
	return l
}
