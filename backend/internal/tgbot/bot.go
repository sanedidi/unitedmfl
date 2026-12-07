// Package tgbot is the Telegram Live-pult: match operators record a match from
// Telegram instead of the web console.
//
// The same package runs the separate Media reja bot (Mode: ModeMedia, media.go)
// for team managers and moderators; the two bots have their own tokens and
// never share chats or links.
//
// Access: an administrator writes the operator's phone number on the user card
// (Foydalanuvchilar). The bot asks for the Telegram contact and lets in only an
// account whose own number matches an active user with the «live» permission;
// everybody else gets «Ruxsat yo‘q».
//
// Every action goes through the regular admin API handlers in-process, signed as
// that user, so validation, audit log, SSE broadcast and site revalidation behave
// exactly as in the web Live-pult.
package tgbot

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/auth"
	"github.com/sanedidi/unitedmfl/backend/internal/botlang"
)

// Modes: the Live-pult bot (default) and the Media reja bot.
const (
	ModeLive  = "live"
	ModeMedia = "media"
)

type Options struct {
	Mode   string // ModeLive (default) or ModeMedia
	Token  string
	APIURL string // https://api.telegram.org
	DB     *sql.DB
	Tokens *auth.Issuer
	Roles  *auth.Roles  // who may use the Live-pult (role pages); nil → read from DB
	API    http.Handler // the API router (server.Routes())

	// Media bot: where story screenshots are copied (UPLOAD_DIR/images) and
	// the prefix of their URLs. Empty ImagesDir keeps only the Telegram file.
	ImagesDir     string
	PublicBaseURL string
}

type Bot struct {
	mode   string
	tg     *client
	botID  int64 // the number before ":" in the token
	db     *sql.DB
	tokens *auth.Issuer
	roles  *auth.Roles
	api    http.Handler
	now    func() time.Time

	imagesDir, publicBase string

	// health for the admin dashboard
	hMu      sync.Mutex
	username string
	lastOK   time.Time
	lastErr  string

	mu       sync.Mutex
	sessions map[int64]*session // by chat id; lost on restart, which only resets the picker
	langs    map[int64]string   // chat id → picked language ("" — never picked), cache of tg_bot_lang
}

// session is the per-chat console state.
type session struct {
	side    map[int64]string // match id → selected side
	pending *pending
	watch   int64 // the match whose console this chat opened last: Secret card and red ball alerts go here

	// Media reja bot
	await       *awaiting // the text this chat is asked for (a link, a reason, a comment)
	pendingLink string    // a link sent without a task, while the manager picks one
	pendingShot string    // a screenshot (file id) sent without a task, while the manager picks one
}

// pending is an event being assembled in the player picker.
type pending struct {
	matchID int64
	side    string
	kind    kind
	people  []person
	out     *person // substitution: the player leaving, chosen first
	key     string  // Idempotency-Key: a double tap records the event once
	msgID   int     // the picker message
}

type operator struct {
	UserID int64
	Name   string
	Role   string
}

func New(o Options) *Bot {
	if o.Roles == nil {
		o.Roles = auth.NewRoles(o.DB)
	}
	mode := o.Mode
	if mode != ModeMedia {
		mode = ModeLive
	}
	return &Bot{
		mode: mode,
		tg:   newClient(o.APIURL, o.Token), botID: botIDFromToken(o.Token), db: o.DB, tokens: o.Tokens, roles: o.Roles, api: o.API,
		now: time.Now, sessions: map[int64]*session{}, langs: map[int64]string{},
		imagesDir: o.ImagesDir, publicBase: o.PublicBaseURL,
	}
}

// Run long-polls Telegram until ctx is cancelled. Updates are handled one by one,
// so two taps never race each other.
func (b *Bot) Run(ctx context.Context) {
	// polling does not work while a webhook is set
	if err := b.tg.call(ctx, "deleteWebhook", map[string]any{}, nil); err != nil {
		slog.Warn("telegram deleteWebhook", "err", err)
	}
	if b.mode == ModeMedia {
		go b.runMedia(ctx) // outbox and reminders
	}
	// the default menu, and the Russian one for Telegram clients in Russian
	// (a chat that picked a language gets its own menu, see setLang)
	_ = b.tg.call(ctx, "setMyCommands", map[string]any{"commands": b.commands(botlang.UZ)}, nil)
	_ = b.tg.call(ctx, "setMyCommands", map[string]any{"commands": b.commands(botlang.RU), "language_code": "ru"}, nil)
	var me tgUser
	if err := b.tg.call(ctx, "getMe", map[string]any{}, &me); err != nil {
		slog.Error("telegram bot: getMe failed, check TELEGRAM_BOT_TOKEN", "err", err)
		b.setHealth("", err)
	} else {
		slog.Info("telegram bot started", "username", me.Username, "mode", b.mode)
		b.hMu.Lock()
		b.username = me.Username
		b.hMu.Unlock()
	}

	var offset int64
	backoff := time.Second
	for ctx.Err() == nil {
		updates, err := b.tg.getUpdates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Warn("telegram getUpdates", "err", err)
			b.setHealth("", err)
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return
			}
			backoff = min(backoff*2, time.Minute)
			continue
		}
		backoff = time.Second
		b.setHealth("ok", nil)
		for _, u := range updates {
			offset = u.UpdateID + 1
			b.safeHandle(ctx, u)
		}
	}
}

// Health is shown on the admin dashboard: the bot name, the last good poll
// of Telegram (every ~30 s while running) and the last error.
func (b *Bot) Health() (username string, lastOK time.Time, lastErr string) {
	b.hMu.Lock()
	defer b.hMu.Unlock()
	return b.username, b.lastOK, b.lastErr
}

func (b *Bot) setHealth(ok string, err error) {
	b.hMu.Lock()
	defer b.hMu.Unlock()
	if ok != "" {
		b.lastOK, b.lastErr = time.Now(), ""
	} else if err != nil {
		b.lastErr = err.Error()
	}
}

func (b *Bot) safeHandle(ctx context.Context, u tgUpdate) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("telegram bot panic", "panic", r, "stack", string(debug.Stack()))
		}
	}()
	hctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	switch {
	case u.CallbackQuery != nil:
		if m := u.CallbackQuery.Message; m != nil {
			l, _ := b.chatLang(hctx, m.Chat.ID)
			hctx = withLang(hctx, l)
		}
		b.onCallback(hctx, u.CallbackQuery)
	case u.Message != nil:
		l, _ := b.chatLang(hctx, u.Message.Chat.ID)
		b.onMessage(withLang(hctx, l), u.Message)
	}
}

func (b *Bot) sess(chatID int64) *session {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.sessions[chatID]
	if s == nil {
		s = &session{side: map[int64]string{}}
		b.sessions[chatID] = s
	}
	return s
}

func (b *Bot) dropSession(chatID int64) {
	b.mu.Lock()
	delete(b.sessions, chatID)
	b.mu.Unlock()
}

// ---------- access ----------

// operatorFor returns the linked user, or nil when the Telegram account has no
// access (never linked, user blocked, phone changed or removed, role without «live»).
func (b *Bot) operatorFor(ctx context.Context, tgUserID int64) (*operator, error) {
	var op operator
	err := b.db.QueryRowContext(ctx, `SELECT u.id, u.name, u.role FROM telegram_links t JOIN users u ON u.id = t.user_id
		WHERE t.tg_user_id = $1 AND u.status = 'active' AND u.phone = t.phone`, tgUserID).Scan(&op.UserID, &op.Name, &op.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !b.roles.Can(ctx, op.Role, auth.Key(auth.PermLive, auth.ActEdit)) {
		return nil, nil
	}
	return &op, nil
}

// link connects a Telegram account to the user whose phone matches the shared contact.
func (b *Bot) link(ctx context.Context, from *tgUser, chatID int64, rawPhone string) (*operator, error) {
	phone, ok := auth.NormalizePhone(rawPhone)
	if !ok || phone == "" {
		return nil, nil
	}
	var op operator
	err := b.db.QueryRowContext(ctx, `SELECT id, name, role FROM users WHERE phone = $1 AND status = 'active'`, phone).Scan(&op.UserID, &op.Name, &op.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !b.roles.Can(ctx, op.Role, auth.Key(auth.PermLive, auth.ActEdit)) {
		return nil, nil
	}
	if _, err := b.db.ExecContext(ctx, `INSERT INTO telegram_links (tg_user_id, user_id, phone, chat_id, username) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (tg_user_id) DO UPDATE SET user_id = EXCLUDED.user_id, phone = EXCLUDED.phone, chat_id = EXCLUDED.chat_id,
		username = EXCLUDED.username, created_at = now()`, from.ID, op.UserID, phone, chatID, from.Username); err != nil {
		return nil, err
	}
	_, _ = b.db.ExecContext(ctx, `INSERT INTO audit_log (user_id, action, entity, entity_id, data) VALUES ($1, 'telegram_link', 'user', $1,
		jsonb_build_object('tg_user_id', $2::bigint, 'username', $3::text))`, op.UserID, from.ID, from.Username)
	return &op, nil
}

func (b *Bot) unlink(ctx context.Context, tgUserID int64) {
	_, _ = b.db.ExecContext(ctx, `DELETE FROM telegram_links WHERE tg_user_id = $1`, tgUserID)
}

// noteStart records who sent /start: when this bot also keeps the Telegram
// sticker sets, the admin picks the set owner from these accounts.
func (b *Bot) noteStart(ctx context.Context, u *tgUser) {
	if b.db == nil || b.botID == 0 || u == nil {
		return
	}
	name := strings.TrimSpace(u.FirstName)
	if _, err := b.db.ExecContext(ctx, `INSERT INTO tg_bot_starts (bot_id, tg_user_id, username, name) VALUES ($1, $2, $3, $4)
		ON CONFLICT (bot_id, tg_user_id) DO UPDATE SET username = EXCLUDED.username, name = EXCLUDED.name, at = now()`,
		b.botID, u.ID, u.Username, name); err != nil {
		slog.Warn("telegram bot: record /start", "err", err)
	}
}

func botIDFromToken(token string) int64 {
	i := strings.IndexByte(token, ':')
	if i <= 0 {
		return 0
	}
	id, _ := strconv.ParseInt(token[:i], 10, 64)
	return id
}

func newKey() string {
	var x [12]byte
	_, _ = rand.Read(x[:])
	return "tg-" + hex.EncodeToString(x[:])
}
