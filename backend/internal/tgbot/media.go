package tgbot

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/auth"
	"github.com/sanedidi/unitedmfl/backend/internal/botlang"
	"github.com/sanedidi/unitedmfl/backend/internal/media"
)

// The Media reja bot (Mode: ModeMedia) — a separate bot from the Live-pult.
//
// Team managers: the admin writes the manager's phone on the Media reja page;
// the manager shares the contact and gets the team's plan, reminders the
// evening before and the morning of each task, and sends the post links back.
//
// Moderators: admin users with «Media reja — tahrirlash» and a phone on their
// user card get every new link with «Tasdiqlash / Qaytarish», overdue
// escalations, a daily report and a note when a group's final moves.
//
// Observers (the league's management): admin users whose role opens Media reja
// for viewing only («ko‘rish» without «tahrirlash»). They get the team report
// at the daily report time and on «Hisobot» — no links to check, no escalations,
// and they cannot approve anything.
//
// Callback data of this part starts with Q.

const (
	btnPlan   = "📋 Mening rejam"
	btnReport = "📊 Hisobot"

	mediaGreeting = "Assalomu alaykum! Bu <b>United MFL Media</b> boti — jamoa menejerlari va media moderatorlari uchun.\n\nKirish uchun pastdagi tugma orqali telefon raqamingizni yuboring."
	mediaNoAccess = "⛔ <b>Ruxsat yo‘q.</b>\n\nBu bot faqat United MFL jamoa menejerlari va media moderatorlari uchun. Raqamingiz ro‘yxatda bo‘lmasa, administratorga murojaat qiling."
)

func managerKeyboard(ctx context.Context) replyKeyboard {
	return replyKeyboard{Keyboard: [][]keyButton{{{Text: tr(ctx, btnPlan)}}}, ResizeKeyboard: true, IsPersistent: true}
}

func observerKeyboard(ctx context.Context) replyKeyboard {
	return replyKeyboard{Keyboard: [][]keyButton{{{Text: tr(ctx, btnReport)}}}, ResizeKeyboard: true, IsPersistent: true}
}

// a team manager who also follows the league's report
func managerObserverKeyboard(ctx context.Context) replyKeyboard {
	return replyKeyboard{Keyboard: [][]keyButton{{{Text: tr(ctx, btnPlan)}, {Text: tr(ctx, btnReport)}}}, ResizeKeyboard: true, IsPersistent: true}
}

// awaiting is free text the chat is expected to send next.
type awaiting struct {
	kind   string // link, shot, late, cannot, return
	taskID int64
}

type managerTeam struct {
	TeamID int64
	Name   string
}

// managerTeams are the teams whose manager this Telegram account is (the link is
// valid while the team card keeps the same phone).
func (b *Bot) managerTeams(ctx context.Context, tgUserID int64) ([]managerTeam, error) {
	rows, err := b.db.QueryContext(ctx, `SELECT t.id, t.name FROM media_manager_links l JOIN teams t ON t.id = l.team_id
		WHERE l.tg_user_id = $1 AND t.is_active AND t.manager_phone <> '' AND t.manager_phone = l.phone ORDER BY t.name`, tgUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []managerTeam
	for rows.Next() {
		var m managerTeam
		if err := rows.Scan(&m.TeamID, &m.Name); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// linkManager connects a Telegram account to every team that has this manager phone.
func (b *Bot) linkManager(ctx context.Context, from *tgUser, chatID int64, rawPhone string) ([]managerTeam, error) {
	phone, ok := auth.NormalizePhone(rawPhone)
	if !ok || phone == "" {
		return nil, nil
	}
	rows, err := b.db.QueryContext(ctx, `SELECT id, name FROM teams WHERE manager_phone = $1 AND is_active ORDER BY name`, phone)
	if err != nil {
		return nil, err
	}
	var teams []managerTeam
	for rows.Next() {
		var m managerTeam
		if err := rows.Scan(&m.TeamID, &m.Name); err != nil {
			rows.Close()
			return nil, err
		}
		teams = append(teams, m)
	}
	rows.Close()
	name := strings.TrimSpace(from.FirstName)
	for _, t := range teams {
		if _, err := b.db.ExecContext(ctx, `INSERT INTO media_manager_links (tg_user_id, team_id, phone, chat_id, username, name) VALUES ($1,$2,$3,$4,$5,$6)
			ON CONFLICT (tg_user_id, team_id) DO UPDATE SET phone = EXCLUDED.phone, chat_id = EXCLUDED.chat_id, username = EXCLUDED.username,
			name = EXCLUDED.name, created_at = now()`, from.ID, t.TeamID, phone, chatID, from.Username, name); err != nil {
			return nil, err
		}
	}
	return teams, nil
}

// mediaRights says what a role may do in Media reja: edit makes a moderator,
// view without edit an observer who only gets the team report.
func (b *Bot) mediaRights(ctx context.Context, role string) (edit, view bool) {
	edit = b.roles.Can(ctx, role, auth.Key(auth.PermMedia, auth.ActEdit))
	view = edit || b.roles.Can(ctx, role, auth.Key(auth.PermMedia, auth.ActView))
	return edit, view
}

// linkedUser is the admin user linked to this Telegram account whose role opens
// Media reja (nil otherwise); edit tells a moderator from an observer.
func (b *Bot) linkedUser(ctx context.Context, tgUserID int64) (*operator, bool, error) {
	var op operator
	err := b.db.QueryRowContext(ctx, `SELECT u.id, u.name, u.role FROM media_moderator_links t JOIN users u ON u.id = t.user_id
		WHERE t.tg_user_id = $1 AND u.status = 'active' AND u.phone = t.phone`, tgUserID).Scan(&op.UserID, &op.Name, &op.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	edit, view := b.mediaRights(ctx, op.Role)
	if !view {
		return nil, false, nil
	}
	return &op, edit, nil
}

// moderatorFor returns the linked admin user who may approve posts, or nil.
func (b *Bot) moderatorFor(ctx context.Context, tgUserID int64) (*operator, error) {
	op, edit, err := b.linkedUser(ctx, tgUserID)
	if err != nil || !edit {
		return nil, err
	}
	return op, nil
}

// linkUser connects a Telegram account to the admin user with this phone when
// the user's role opens Media reja: with editing — a moderator, with viewing
// only — an observer. Both live in media_moderator_links; the role decides.
func (b *Bot) linkUser(ctx context.Context, from *tgUser, chatID int64, rawPhone string) (*operator, bool, error) {
	phone, ok := auth.NormalizePhone(rawPhone)
	if !ok || phone == "" {
		return nil, false, nil
	}
	var op operator
	err := b.db.QueryRowContext(ctx, `SELECT id, name, role FROM users WHERE phone = $1 AND status = 'active'`, phone).Scan(&op.UserID, &op.Name, &op.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	edit, view := b.mediaRights(ctx, op.Role)
	if !view {
		return nil, false, nil
	}
	if _, err := b.db.ExecContext(ctx, `INSERT INTO media_moderator_links (tg_user_id, user_id, phone, chat_id, username) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (tg_user_id) DO UPDATE SET user_id = EXCLUDED.user_id, phone = EXCLUDED.phone, chat_id = EXCLUDED.chat_id,
		username = EXCLUDED.username, created_at = now()`, from.ID, op.UserID, phone, chatID, from.Username); err != nil {
		return nil, false, err
	}
	return &op, edit, nil
}

// onMediaBotMessage is every message of the Media reja bot.
func (b *Bot) onMediaBotMessage(ctx context.Context, m *tgMessage) {
	chatID := m.Chat.ID
	if m.Contact != nil {
		b.onMediaContact(ctx, m)
		return
	}
	text := strings.TrimSpace(m.Text)
	if text == "/logout" {
		_, _ = b.db.ExecContext(ctx, `DELETE FROM media_manager_links WHERE tg_user_id = $1`, m.From.ID)
		_, _ = b.db.ExecContext(ctx, `DELETE FROM media_moderator_links WHERE tg_user_id = $1`, m.From.ID)
		b.dropSession(chatID)
		b.sendText(ctx, chatID, tr(ctx, textLoggedOut), removeKeyboard)
		return
	}
	if b.onMediaMessage(ctx, m) {
		return
	}
	if strings.HasPrefix(text, "/start") {
		b.sendText(ctx, chatID, tr(ctx, mediaGreeting), askPhoneKeyboard(ctx))
		return
	}
	b.sendText(ctx, chatID, tr(ctx, mediaNoAccess)+tr(ctx, textAddedHint), askPhoneKeyboard(ctx))
}

func (b *Bot) onMediaContact(ctx context.Context, m *tgMessage) {
	chatID := m.Chat.ID
	if m.Contact.UserID != m.From.ID {
		b.sendText(ctx, chatID, tr(ctx, textNotOwn), askPhoneKeyboard(ctx))
		return
	}
	op, edit, err := b.linkUser(ctx, m.From, chatID, m.Contact.PhoneNumber)
	if err != nil {
		slog.Error("media bot: link user", "err", err)
		b.sendText(ctx, chatID, tr(ctx, "Ichki xato. Birozdan so‘ng urinib ko‘ring."), nil)
		return
	}
	var mod, obs *operator
	if edit {
		mod = op
	} else {
		obs = op
	}
	teams, err := b.linkManager(ctx, m.From, chatID, m.Contact.PhoneNumber)
	if err != nil {
		slog.Error("media bot: link manager", "err", err)
		b.sendText(ctx, chatID, tr(ctx, "Ichki xato. Birozdan so‘ng urinib ko‘ring."), nil)
		return
	}
	if op == nil && len(teams) == 0 {
		slog.Info("media bot: access denied", "tg_user_id", m.From.ID, "username", m.From.Username)
		b.sendText(ctx, chatID, tr(ctx, mediaNoAccess), removeKeyboard)
		return
	}
	if mod != nil {
		slog.Info("media bot: moderator linked", "user_id", mod.UserID, "tg_user_id", m.From.ID)
		var kb any = removeKeyboard
		if len(teams) > 0 {
			kb = nil
		}
		b.sendText(ctx, chatID, trf(ctx, "✅ Xush kelibsiz, <b>%s</b>!\n\nMenejerlar yuborgan Instagram havolalari shu yerga keladi — «Tasdiqlash» yoki «Qaytarish» ni bosing. Ro‘yxat: /tekshiruv", media.Esc(mod.Name)), kb)
	}
	if obs != nil {
		slog.Info("media bot: observer linked", "user_id", obs.UserID, "tg_user_id", m.From.ID)
		when := tr(ctx, "Kunlik hisobot hozircha o‘chirilgan.")
		if s, err := media.LoadSettings(ctx, b.db); err == nil && s.ReportOn {
			when = trf(ctx, "Hisobot har kuni soat %s da shu yerga keladi.", s.ReportTime)
		}
		b.sendText(ctx, chatID, trf(ctx, "✅ Xush kelibsiz, <b>%s</b>!\n\nBu yerda jamoalar media rejasi qanday bajarilayotgani ko‘rinadi. %s Hozirgi holatni istalgan payt «%s» tugmasi bilan ko‘rishingiz mumkin.",
			media.Esc(obs.Name), when, tr(ctx, btnReport)), observerKeyboard(ctx))
		b.showReport(ctx, chatID, nil)
	}
	if len(teams) > 0 {
		names := make([]string, len(teams))
		for i, t := range teams {
			names[i] = "<b>" + media.Esc(t.Name) + "</b>"
		}
		slog.Info("media bot: manager linked", "tg_user_id", m.From.ID, "teams", len(teams))
		b.sendText(ctx, chatID, trf(ctx, "✅ Siz %s jamoasi menejerisiz.\n\nMedia reja topshiriqlarini oldingi kuni kechqurun va o‘sha kuni ertalab shu yerga yuboraman. Post chiqqach, havolasini shu yerga yuboring.", strings.Join(names, ", ")), replyKeyboardFor(ctx, true, obs != nil))
		b.showManagerPlan(ctx, chatID, teams)
	}
}

func (b *Bot) ownsTask(teams []managerTeam, t *media.Task) bool {
	for _, m := range teams {
		if m.TeamID == t.TeamID {
			return true
		}
	}
	return false
}

// replyKeyboardFor is the bottom keyboard of a manager and/or an observer
// (moderators have none: their buttons come with each link).
func replyKeyboardFor(ctx context.Context, manager, observer bool) any {
	switch {
	case manager && observer:
		return managerObserverKeyboard(ctx)
	case manager:
		return managerKeyboard(ctx)
	case observer:
		return observerKeyboard(ctx)
	}
	return nil
}

// onMediaMessage handles a text message of a manager, a moderator or an
// observer. It returns false when the sender is none of them.
func (b *Bot) onMediaMessage(ctx context.Context, m *tgMessage) bool {
	chatID := m.Chat.ID
	text := strings.TrimSpace(m.Text)
	s := b.sess(chatID)
	teams, err := b.managerTeams(ctx, m.From.ID)
	if err != nil {
		slog.Error("telegram bot: manager check", "err", err)
		return false
	}
	op, edit, err := b.linkedUser(ctx, m.From.ID)
	if err != nil {
		slog.Error("telegram bot: moderator check", "err", err)
		return false
	}
	if len(teams) == 0 && op == nil {
		s.await = nil
		return false
	}
	var mod *operator // an observer (op without edit) never gets the moderator's part
	if edit {
		mod = op
	}
	kb := replyKeyboardFor(ctx, len(teams) > 0, op != nil && !edit)

	if len(m.Photo) > 0 && len(teams) > 0 { // a story screenshot
		b.shotPhoto(ctx, m, s, teams)
		return true
	}
	if s.await != nil {
		if strings.HasPrefix(text, "/") || isButton(text, btnPlan) || isButton(text, btnReport) {
			s.await = nil // a command cancels the question
		} else {
			b.answerAwait(ctx, m, s, teams, mod)
			return true
		}
	}

	switch {
	case text == "/tekshiruv" && mod != nil:
		b.showQueue(ctx, chatID)
		return true
	case (text == "/hisobot" || isButton(text, btnReport)) && op != nil:
		b.showReport(ctx, chatID, kb)
		return true
	case (text == "/reja" || isButton(text, btnPlan)) && len(teams) > 0:
		b.showManagerPlan(ctx, chatID, teams)
		return true
	}
	if len(teams) > 0 {
		if _, _, ok := media.ParseLink(text, ""); ok {
			b.linkWithoutTask(ctx, m, s, teams)
			return true
		}
	}
	if len(teams) > 0 {
		b.showManagerPlan(ctx, chatID, teams)
		return true
	}
	if mod != nil {
		b.showQueue(ctx, chatID)
		return true
	}
	b.showReport(ctx, chatID, kb)
	return true
}

func (b *Bot) answerAwait(ctx context.Context, m *tgMessage, s *session, teams []managerTeam, mod *operator) {
	chatID := m.Chat.ID
	text := strings.TrimSpace(m.Text)
	a := s.await
	now := b.now()
	switch a.kind {
	case "link":
		t, err := media.GetTask(ctx, b.db, a.taskID, now)
		if err != nil || t == nil || !b.ownsTask(teams, t) {
			s.await = nil
			b.sendText(ctx, chatID, tr(ctx, "Topshiriq topilmadi. /reja"), nil)
			return
		}
		t, err = media.Submit(ctx, b.db, a.taskID, text, managerName(m.From), now)
		switch {
		case errors.Is(err, media.ErrNoLink) && t != nil && t.Story, errors.Is(err, media.ErrNotStory):
			b.sendText(ctx, chatID, tr(ctx, "Bu stories havolasi emas. Stories’ni oching → «…» → «Havolani nusxalash» va shu yerga yuboring: instagram.com/stories/…"), nil)
			return
		case errors.Is(err, media.ErrNoLink):
			b.sendText(ctx, chatID, tr(ctx, "Bu Instagram havolasiga o‘xshamaydi. Post yoki Reels havolasini yuboring: instagram.com/p/… yoki instagram.com/reel/…"), nil)
			return
		case errors.Is(err, media.ErrDone):
			s.await = nil
			b.sendText(ctx, chatID, tr(ctx, "Bu topshiriq allaqachon tasdiqlangan ✅"), nil)
			return
		case err != nil:
			slog.Error("media: submit", "err", err)
			b.sendText(ctx, chatID, tr(ctx, "Ichki xato. Birozdan so‘ng urinib ko‘ring."), nil)
			return
		}
		s.await = nil
		b.sendText(ctx, chatID, media.ReceivedText(langOf(ctx), t), nil)
	case "shot":
		b.sendText(ctx, chatID, tr(ctx, "📸 Skrinshotni rasm qilib yuboring (fayl emas, oddiy rasm)."), nil)
	case "late", "cannot":
		t, err := media.GetTask(ctx, b.db, a.taskID, now)
		s.await = nil
		if err != nil || t == nil || !b.ownsTask(teams, t) {
			b.sendText(ctx, chatID, tr(ctx, "Topshiriq topilmadi. /reja"), nil)
			return
		}
		if _, err := media.Note(ctx, b.db, a.taskID, managerName(m.From), a.kind, text, now); err != nil {
			slog.Error("media: note", "err", err)
		}
		b.sendText(ctx, chatID, tr(ctx, "Rahmat, adminga yetkazildi."), nil)
	case "return":
		s.await = nil
		if mod == nil {
			b.sendText(ctx, chatID, tr(ctx, mediaNoAccess), nil)
			return
		}
		uid := mod.UserID
		if _, err := media.Return(ctx, b.db, a.taskID, &uid, mod.Name, text, now); err != nil {
			b.sendText(ctx, chatID, "⚠️ "+media.Esc(tr(ctx, err.Error())), nil)
			return
		}
		b.sendText(ctx, chatID, tr(ctx, "↩️ Qaytarildi — menejerga yuborildi."), nil)
	}
}

func managerName(u *tgUser) string {
	n := strings.TrimSpace(u.FirstName)
	if u.Username != "" {
		if n != "" {
			n += " "
		}
		n += "@" + u.Username
	}
	if n == "" {
		n = "menejer"
	}
	return n + " (bot)"
}

// linkWithoutTask: the manager sent a link without pressing a task button.
// With open tasks (late, today's or coming) the manager picks the task — even
// when there is only one; with none the link is taken as a post without a task.
func (b *Bot) linkWithoutTask(ctx context.Context, m *tgMessage, s *session, teams []managerTeam) {
	now := b.now()
	ids := make([]int64, len(teams))
	for i, t := range teams {
		ids[i] = t.TeamID
	}
	open, err := media.Tasks(ctx, b.db, `t.team_id = ANY($1::bigint[]) AND t.status IN ('todo','returned') AND t.due_date <= $2::date
		AND p.final_date >= $2::date - 14 ORDER BY t.due_date DESC, t.ord LIMIT 6`, now, int64List(ids), media.Today(now))
	if err != nil {
		slog.Error("media: open tasks", "err", err)
		b.sendText(ctx, m.Chat.ID, tr(ctx, "Ichki xato. Birozdan so‘ng urinib ko‘ring."), nil)
		return
	}
	if len(open) < 6 {
		next, err := media.Tasks(ctx, b.db, `t.team_id = ANY($1::bigint[]) AND t.status IN ('todo','returned') AND t.due_date > $2::date
			ORDER BY t.due_date, t.ord LIMIT $3`, now, int64List(ids), media.Today(now), 6-len(open))
		if err == nil {
			open = append(open, next...)
		}
	}
	s.pendingLink = strings.TrimSpace(m.Text)
	if len(open) == 0 {
		if len(teams) == 1 {
			b.submitFree(ctx, m.Chat.ID, s, teams[0].TeamID, managerName(m.From))
			return
		}
		rows := [][]button{}
		for _, t := range teams {
			rows = append(rows, []button{{Text: t.Name, Data: fmt.Sprintf("QT:%d", t.TeamID)}})
		}
		_, _ = b.tg.send(ctx, m.Chat.ID, tr(ctx, "Bu havola qaysi jamoa uchun?"), &inlineKeyboard{Rows: rows})
		return
	}
	rows := [][]button{}
	for _, t := range open {
		label := fmt.Sprintf("%s · %s", media.ShortDay(t.DueDate), t.Label)
		if len(teams) > 1 {
			label = t.TeamName + " · " + label
		}
		rows = append(rows, []button{{Text: label, Data: fmt.Sprintf("QS:%d", t.ID)}})
	}
	_, _ = b.tg.send(ctx, m.Chat.ID, tr(ctx, "Bu havola qaysi topshiriq uchun? Topshiriqni tanlang:"), &inlineKeyboard{Rows: rows})
}

// submitFree takes the pending link as a post without a task.
func (b *Bot) submitFree(ctx context.Context, chatID int64, s *session, teamID int64, by string) {
	link := s.pendingLink
	s.pendingLink = ""
	f, err := media.SubmitFree(ctx, b.db, teamID, link, by)
	switch {
	case errors.Is(err, media.ErrDuplicate):
		b.sendText(ctx, chatID, tr(ctx, "Bu havola allaqachon qabul qilingan ✅"), nil)
	case errors.Is(err, media.ErrNoLink):
		b.sendText(ctx, chatID, tr(ctx, "Bu Instagram havolasiga o‘xshamaydi. Post yoki Reels havolasini yuboring: instagram.com/p/… yoki instagram.com/reel/…"), nil)
	case err != nil:
		slog.Error("media: free link", "err", err)
		b.sendText(ctx, chatID, tr(ctx, "Ichki xato. Birozdan so‘ng urinib ko‘ring."), nil)
	default:
		b.sendText(ctx, chatID, media.FreeReceivedText(langOf(ctx), f), nil)
	}
}

func int64List(v []int64) string {
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = strconv.FormatInt(x, 10)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// teamPlan is the team's tasks in its latest plan.
func (b *Bot) teamPlan(ctx context.Context, teamID int64) (code, final string, tasks []*media.Task, err error) {
	var planID int64
	err = b.db.QueryRowContext(ctx, `SELECT t.plan_id FROM media_tasks t JOIN media_plans p ON p.id = t.plan_id WHERE t.team_id = $1
		ORDER BY p.final_date DESC LIMIT 1`, teamID).Scan(&planID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil, nil
	}
	if err != nil {
		return
	}
	tasks, err = media.Tasks(ctx, b.db, `t.plan_id = $1 AND t.team_id = $2 ORDER BY t.due_date, t.ord`, b.now(), planID, teamID)
	if err != nil || len(tasks) == 0 {
		return
	}
	return tasks[0].GroupCode, tasks[0].FinalDate, tasks, nil
}

func (b *Bot) showManagerPlan(ctx context.Context, chatID int64, teams []managerTeam) {
	for _, mt := range teams {
		code, final, tasks, err := b.teamPlan(ctx, mt.TeamID)
		if err != nil {
			slog.Error("media: plan", "err", err)
			b.sendText(ctx, chatID, tr(ctx, "Ichki xato. Birozdan so‘ng urinib ko‘ring."), nil)
			return
		}
		if len(tasks) == 0 {
			b.sendText(ctx, chatID, trf(ctx, "📋 <b>%s</b>\n\nMedia reja hali tuzilmagan. Reja tuzilgach, har bir topshiriqni shu yerga yuboraman.", media.Esc(mt.Name)), managerKeyboard(ctx))
			continue
		}
		rows := [][]button{}
		now := b.now()
		for _, t := range tasks {
			if media.WaitsShot(t, now) {
				rows = append(rows, []button{{Text: tr(ctx, "📸 Skrinshot: ") + t.Label, Data: fmt.Sprintf("QG:%d", t.ID)}})
			} else if (t.Status == "todo" || t.Status == "returned") && t.State != "upcoming" {
				rows = append(rows, []button{{Text: tr(ctx, "🔗 Havola: ") + t.Label, Data: fmt.Sprintf("QL:%d", t.ID)}})
			} else {
				continue
			}
			if len(rows) == 3 {
				break
			}
		}
		rows = append(rows, []button{{Text: tr(ctx, "📄 Brieflar"), Data: fmt.Sprintf("QF:%d", mt.TeamID)}, {Text: tr(ctx, "🔄 Yangilash"), Data: "QP"}})
		_, err = b.tg.send(ctx, chatID, media.PlanText(langOf(ctx), mt.Name, code, final, tasks), &inlineKeyboard{Rows: rows})
		if err != nil {
			slog.Warn("telegram send", "err", err)
		}
	}
}

// showQueue lists the links waiting for a moderator.
func (b *Bot) showQueue(ctx context.Context, chatID int64) {
	tasks, err := media.Tasks(ctx, b.db, `t.status = 'review' ORDER BY t.submitted_at NULLS LAST LIMIT 20`, b.now())
	if err != nil {
		slog.Error("media: queue", "err", err)
		return
	}
	if len(tasks) == 0 {
		b.sendText(ctx, chatID, tr(ctx, "🗂 <b>Media reja — tekshiruv</b>\n\nTekshiruvda havola yo‘q."), nil)
		return
	}
	rows := [][]button{}
	for _, t := range tasks {
		rows = append(rows, []button{{Text: fmt.Sprintf("%s · %s", t.TeamName, t.Label), Data: fmt.Sprintf("QV:%d", t.ID)}})
	}
	_, _ = b.tg.send(ctx, chatID, trf(ctx, "🗂 <b>Media reja — tekshiruv</b>\n\nTekshiruvda: %d ta havola. Ochish uchun tanlang:", len(tasks)), &inlineKeyboard{Rows: rows})
}

// onMediaCallback handles buttons whose data starts with Q.
func (b *Bot) onMediaCallback(ctx context.Context, q *tgCallback) {
	chatID := q.Message.Chat.ID
	parts := strings.Split(q.Data, ":")
	id, _ := strconv.ParseInt(func() string {
		if len(parts) > 1 {
			return parts[1]
		}
		return ""
	}(), 10, 64)
	now := b.now()
	s := b.sess(chatID)
	answer := func(text string, alert bool) { _ = b.tg.answer(ctx, q.ID, tr(ctx, text), alert) }

	switch parts[0] {
	case "QA", "QR", "QQ", "QV": // moderator
		mod, err := b.moderatorFor(ctx, q.From.ID)
		if err != nil || mod == nil {
			answer("⛔ Ruxsat yo‘q", true)
			return
		}
		switch parts[0] {
		case "QQ":
			answer("", false)
			b.showQueue(ctx, chatID)
		case "QV":
			t, err := media.GetTask(ctx, b.db, id, now)
			if err != nil || t == nil {
				answer("Topshiriq topilmadi", true)
				return
			}
			answer("", false)
			var kb *inlineKeyboard
			if t.Status == "review" {
				kb = keyboardOf(media.ReviewButtons(langOf(ctx), t))
			}
			if t.ShotFile != "" {
				var markup any
				if kb != nil {
					markup = kb
				}
				if _, err := b.tg.sendPhoto(ctx, chatID, t.ShotFile, media.ReviewText(langOf(ctx), t), markup); err == nil {
					return
				}
			}
			_, _ = b.tg.send(ctx, chatID, media.ReviewText(langOf(ctx), t), kb)
		case "QA":
			uid := mod.UserID
			t, err := media.Approve(ctx, b.db, id, &uid, mod.Name, now)
			if errors.Is(err, media.ErrDone) {
				answer("Allaqachon tasdiqlangan", false)
				_ = b.editCard(ctx, q.Message, media.ReviewText(langOf(ctx), t)+tr(ctx, "\n\n✅ <b>Tasdiqlangan</b>"))
				return
			}
			if err != nil || t == nil {
				answer("⚠️ Topshiriq topilmadi", true)
				return
			}
			answer("✅ Tasdiqlandi", false)
			_ = b.editCard(ctx, q.Message, media.ReviewText(langOf(ctx), t)+tr(ctx, "\n\n✅ <b>Tasdiqlandi</b> — ")+media.Esc(mod.Name))
		case "QR":
			t, err := media.GetTask(ctx, b.db, id, now)
			if err != nil || t == nil {
				answer("Topshiriq topilmadi", true)
				return
			}
			if t.Status == "done" {
				answer("Allaqachon tasdiqlangan", true)
				return
			}
			s.await = &awaiting{kind: "return", taskID: id}
			answer("", false)
			b.sendText(ctx, chatID, trf(ctx, "↩️ <b>%s · %s</b>\nMenejerga izoh yozing — nimani tuzatish kerak:", media.Esc(t.TeamName), media.Esc(t.Label)), nil)
		}
		return
	}

	teams, err := b.managerTeams(ctx, q.From.ID)
	if err != nil || len(teams) == 0 {
		answer("⛔ Ruxsat yo‘q", true)
		return
	}
	if parts[0] == "QP" {
		answer("", false)
		b.showManagerPlan(ctx, chatID, teams)
		return
	}
	if parts[0] == "QT" { // a link without a task: the team it is for
		owns := false
		for _, mt := range teams {
			owns = owns || mt.TeamID == id
		}
		if !owns {
			answer("⛔ Ruxsat yo‘q", true)
			return
		}
		if s.pendingLink == "" {
			answer("Havolani qayta yuboring", true)
			return
		}
		answer("", false)
		b.submitFree(ctx, chatID, s, id, managerName(&q.From))
		return
	}
	if parts[0] == "QF" { // all briefs of the team
		answer("", false)
		for _, mt := range teams {
			if mt.TeamID != id {
				continue
			}
			_, _, tasks, err := b.teamPlan(ctx, id)
			if err != nil {
				return
			}
			var sb strings.Builder
			sb.WriteString(trf(ctx, "📄 <b>Brieflar — %s</b>\n", media.Esc(mt.Name)))
			for _, t := range tasks {
				fmt.Fprintf(&sb, "\n<b>%s · %s</b>\n%s\n", media.ShortDay(t.DueDate), media.Esc(t.Label), media.Esc(t.Description))
			}
			b.sendText(ctx, chatID, sb.String(), nil)
		}
		return
	}
	t, err := media.GetTask(ctx, b.db, id, now)
	if err != nil || t == nil || !b.ownsTask(teams, t) {
		answer("Topshiriq topilmadi", true)
		return
	}
	switch parts[0] {
	case "QY": // «👀 Ko‘rdik»: the team saw the notification
		kind := ""
		if len(parts) > 2 {
			kind = parts[2]
		}
		if _, ok := media.SeenKinds[kind]; !ok {
			answer("Noma’lum tugma", false)
			return
		}
		by := managerName(&q.From)
		if _, err := media.MarkSeen(ctx, b.db, t, kind, q.From.ID, by); err != nil {
			slog.Error("media: seen", "err", err)
			answer("Ichki xato", true)
			return
		}
		answer("👀 Rahmat! Ko‘rganingiz belgilandi", false)
		l := langOf(ctx)
		var text string
		var rows [][]media.Button
		if kind == "new" {
			text, rows = media.NewTaskText(l, t), media.NewTaskButtons(l, t, now)
		} else {
			settings, _ := media.LoadSettings(ctx, b.db)
			text, rows = media.ReminderText(l, t, settings, kind), media.ReminderButtons(l, t, kind)
		}
		text += trf(ctx, "\n\n👀 <b>Ko‘rildi</b> — %s, %s", media.Esc(by), media.ClockAt(now))
		if err := b.tg.edit(ctx, chatID, q.Message.MessageID, text, keyboardOf(media.WithoutSeen(rows))); err != nil && !isNotModified(err) {
			slog.Warn("media: seen edit", "err", err)
		}
	case "QL":
		if t.Status == "done" {
			answer("Bu topshiriq allaqachon tasdiqlangan ✅", true)
			return
		}
		s.await = &awaiting{kind: "link", taskID: id}
		answer("", false)
		if t.Story {
			b.sendText(ctx, chatID, trf(ctx, "🔗 <b>%s</b>\nInstagram <b>stories</b> havolasini yuboring: stories’ni oching → «…» → «Havolani nusxalash» (instagram.com/stories/…).", media.Esc(t.Label)), nil)
			return
		}
		b.sendText(ctx, chatID, trf(ctx, "🔗 <b>%s</b>\nInstagram post yoki Reels havolasini yuboring.", media.Esc(t.Label)), nil)
	case "QG": // the story screenshot
		switch {
		case t.Status == "done":
			answer("Bu topshiriq allaqachon tasdiqlangan ✅", true)
			return
		case !t.Story || t.StoryAt == nil:
			answer("Avval stories havolasini yuboring", true)
			return
		case !media.WaitsShot(t, now):
			_ = b.tg.answer(ctx, q.ID, trf(ctx, "⏳ Hali erta: skrinshotni %s dan keyin yuboring.", media.ClockAt(*t.ShotDue)), true)
			return
		}
		answer("", false)
		if file := s.pendingShot; file != "" {
			s.pendingShot = ""
			b.submitShot(ctx, chatID, s, teams, id, file, managerName(&q.From))
			return
		}
		s.await = &awaiting{kind: "shot", taskID: id}
		b.sendText(ctx, chatID, trf(ctx, "📸 <b>%s</b>\nStories skrinshotini rasm qilib yuboring — ko‘rishlar soni ko‘rinib tursin.", media.Esc(t.Label)), nil)
	case "QS":
		link := s.pendingLink
		s.pendingLink = ""
		if link == "" {
			answer("Havolani qayta yuboring", true)
			return
		}
		answer("", false)
		s.await = &awaiting{kind: "link", taskID: id}
		b.answerAwait(ctx, &tgMessage{From: &q.From, Chat: q.Message.Chat, Text: link}, s, teams, nil)
	case "QK", "QN":
		kind, ask := "late", "⏰ Qachon joylaysiz va nima sababdan kechikadi? Bitta xabar bilan yozing — admin ko‘radi."
		if parts[0] == "QN" {
			kind, ask = "cannot", "❌ Sababini yozing — admin ko‘radi."
		}
		s.await = &awaiting{kind: kind, taskID: id}
		answer("", false)
		b.sendText(ctx, chatID, tr(ctx, ask), nil)
	case "QB":
		answer("", false)
		settings, _ := media.LoadSettings(ctx, b.db)
		text := fmt.Sprintf("📄 <b>%s</b>\n%s\n\n%s", media.Esc(t.Label), media.HumanDayIn(langOf(ctx), t.DueDate), media.Esc(t.Description))
		if t.WithBloggers {
			text += tr(ctx, "\nBlogerlar bilan.")
		}
		if t.Story {
			text += "\n" + strings.TrimSuffix(media.StoryNote(langOf(ctx)), "\n")
		}
		text += trf(ctx, "\n\nMuddat: %s, %s.", media.ShortDay(t.DueDate), settings.DeadlineTime)
		b.sendText(ctx, chatID, text, keyboardOf([][]media.Button{{{Text: tr(ctx, "✅ Joyladim — havola yuborish"), Data: fmt.Sprintf("QL:%d", t.ID)}}}))
	default:
		answer("Noma’lum tugma", false)
	}
}

func keyboardOf(rows [][]media.Button) *inlineKeyboard {
	kb := &inlineKeyboard{Rows: [][]button{}}
	for _, r := range rows {
		row := []button{}
		for _, x := range r {
			row = append(row, button{Text: x.Text, Data: x.Data})
		}
		kb.Rows = append(kb.Rows, row)
	}
	return kb
}

// ---------- delivery and schedule ----------

// managerChats are the chats of a team's linked managers.
func (b *Bot) managerChats(ctx context.Context, teamID int64) []int64 {
	rows, err := b.db.QueryContext(ctx, `SELECT DISTINCT l.chat_id FROM media_manager_links l JOIN teams t ON t.id = l.team_id
		WHERE l.team_id = $1 AND t.manager_phone <> '' AND l.phone = t.manager_phone`, teamID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var c int64
		if rows.Scan(&c) == nil {
			out = append(out, c)
		}
	}
	return out
}

// moderatorChats are the chats of linked users who may approve posts.
func (b *Bot) moderatorChats(ctx context.Context) []int64 { return b.linkedChats(ctx, true) }

// observerChats are the chats of linked users who only follow the plan: the
// role opens Media reja for viewing, not for editing. They get the team report.
func (b *Bot) observerChats(ctx context.Context) []int64 { return b.linkedChats(ctx, false) }

func (b *Bot) linkedChats(ctx context.Context, moderators bool) []int64 {
	rows, err := b.db.QueryContext(ctx, `SELECT DISTINCT t.chat_id, u.role FROM media_moderator_links t JOIN users u ON u.id = t.user_id
		WHERE u.status = 'active' AND u.phone = t.phone`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var c int64
		var role string
		if rows.Scan(&c, &role) != nil {
			continue
		}
		if edit, view := b.mediaRights(ctx, role); view && edit == moderators {
			out = append(out, c)
		}
	}
	return out
}

// sendTo sends a message to many chats, each in its own language: render is
// called with a context carrying the chat's language.
func (b *Bot) sendTo(ctx context.Context, chats []int64, render func(ctx context.Context) (string, *inlineKeyboard)) error {
	return b.sendToPhoto(ctx, chats, "", render)
}

// sendToPhoto is sendTo with a photo (a Telegram file id): the text is its
// caption. When the photo cannot be sent the text goes alone.
func (b *Bot) sendToPhoto(ctx context.Context, chats []int64, photo string, render func(ctx context.Context) (string, *inlineKeyboard)) error {
	var last error
	langs := b.chatsLang(ctx, chats)
	for _, c := range chats {
		text, kb := render(withLang(ctx, langs[c]))
		var markup any
		if kb != nil && len(kb.Rows) > 0 {
			markup = kb
		}
		if photo != "" {
			if _, err := b.tg.sendPhoto(ctx, c, photo, text, markup); err == nil {
				continue
			} else {
				slog.Warn("telegram send photo", "err", err, "chat", c)
			}
		}
		if _, err := b.tg.send(ctx, c, text, markup); err != nil {
			slog.Warn("telegram send", "err", err, "chat", c)
			last = err
		}
	}
	return last
}

// runMedia delivers the outbox every few seconds and runs the reminders.
func (b *Bot) runMedia(ctx context.Context) {
	tick := time.NewTicker(4 * time.Second)
	defer tick.Stop()
	n := 0
	for {
		b.deliverOutbox(ctx)
		if n%8 == 0 {
			b.mediaTick(ctx)
		}
		n++
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (b *Bot) deliverOutbox(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("media outbox panic", "panic", r)
		}
	}()
	rows, err := b.db.QueryContext(ctx, `SELECT id, team_id, to_moderators, text, buttons, text_ru, buttons_ru, photo FROM media_outbox
		WHERE sent_at IS NULL AND attempts < 5 ORDER BY id LIMIT 50`)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("media outbox", "err", err)
		}
		return
	}
	type msg struct {
		id     int64
		team   sql.NullInt64
		mods   bool
		text   string
		button []byte
		textRU string
		btnRU  []byte
		photo  string
	}
	var list []msg
	for rows.Next() {
		var m msg
		if rows.Scan(&m.id, &m.team, &m.mods, &m.text, &m.button, &m.textRU, &m.btnRU, &m.photo) == nil {
			list = append(list, m)
		}
	}
	rows.Close()
	for _, m := range list {
		var mb, mbRU [][]media.Button
		_ = json.Unmarshal(m.button, &mb)
		_ = json.Unmarshal(m.btnRU, &mbRU)
		var chats []int64
		if m.mods {
			chats = b.moderatorChats(ctx)
		}
		if m.team.Valid {
			chats = append(chats, b.managerChats(ctx, m.team.Int64)...)
		}
		if err := b.sendToPhoto(ctx, chats, m.photo, func(ctx context.Context) (string, *inlineKeyboard) {
			if langOf(ctx) == botlang.RU && m.textRU != "" { // older messages have no Russian text
				return m.textRU, keyboardOf(mbRU)
			}
			return m.text, keyboardOf(mb)
		}); err != nil {
			_, _ = b.db.ExecContext(ctx, `UPDATE media_outbox SET attempts = attempts + 1 WHERE id = $1`, m.id)
			continue
		}
		_, _ = b.db.ExecContext(ctx, `UPDATE media_outbox SET sent_at = now() WHERE id = $1`, m.id)
	}
}

// open tasks whose reminder of this kind is due; created before their deadline,
// so a plan made late never floods the managers with old tasks
const remindable = `t.status IN ('todo','returned') AND t.created_at <= (t.due_date + $2::time) AT TIME ZONE 'Asia/Tashkent'`

// mediaTick sends the reminders whose time has come (each task once per kind).
func (b *Bot) mediaTick(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("media tick panic", "panic", r)
		}
	}()
	now := b.now()
	s, err := media.LoadSettings(ctx, b.db)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("media settings", "err", err)
		}
		return
	}
	today := media.Today(now)
	hm := now.In(media.TZ).Format("15:04")

	remind := func(kind, col, where string, args ...any) {
		tasks, err := media.Tasks(ctx, b.db, where+` AND t.`+col+` IS NULL ORDER BY t.due_date, t.ord LIMIT 200`, now, args...)
		if err != nil {
			slog.Warn("media reminders", "kind", kind, "err", err)
			return
		}
		for _, t := range tasks {
			if chats := b.managerChats(ctx, t.TeamID); len(chats) > 0 {
				_ = b.sendTo(ctx, chats, func(ctx context.Context) (string, *inlineKeyboard) {
					l := langOf(ctx)
					return media.ReminderText(l, t, s, kind), keyboardOf(media.ReminderButtons(l, t, kind))
				})
				media.Event(ctx, b.db, t.PlanID, &t.ID, "reminder", "bot", fmt.Sprintf("Bot eslatma yubordi: %s — «%s»", t.TeamName, t.Label))
			}
			_, _ = b.db.ExecContext(ctx, `UPDATE media_tasks SET `+col+` = now() WHERE id = $1`, t.ID)
		}
	}
	if s.EveningOn && hm >= s.EveningTime {
		remind("evening", "evening_sent_at", `t.due_date = $1::date + 1 AND `+remindable, today, s.DeadlineTime)
	}
	if s.MorningOn && hm >= s.MorningTime {
		remind("morning", "morning_sent_at", `t.due_date = $1::date AND `+remindable, today, s.DeadlineTime)
	}
	if s.OverdueOn && hm >= s.OverdueTime {
		remind("overdue", "overdue_sent_at", `t.due_date < $1::date AND t.due_date >= $1::date - 3 AND `+remindable, today, s.DeadlineTime)
	}
	if hm >= s.EscalateTime {
		b.escalate(ctx, now, today, s)
	}
	b.askShots(ctx, now)
	if s.ReportOn && hm >= s.ReportTime && s.LastReportOn != today {
		b.dailyReport(ctx, now, today, s)
	}
	b.notifyMovedFinals(ctx)
}

// escalate tells moderators about tasks still open the day after their deadline.
func (b *Bot) escalate(ctx context.Context, now time.Time, today string, s media.Settings) {
	tasks, err := media.Tasks(ctx, b.db, `t.due_date < $1::date AND t.due_date >= $1::date - 3 AND `+remindable+` AND t.escalated_at IS NULL
		ORDER BY t.due_date, g.code, t.team_id LIMIT 100`, now, today, s.DeadlineTime)
	if err != nil || len(tasks) == 0 {
		return
	}
	noBot := map[int64]bool{}
	for _, t := range tasks {
		noBot[t.TeamID] = len(b.managerChats(ctx, t.TeamID)) == 0
	}
	if err := b.sendTo(ctx, b.moderatorChats(ctx), func(ctx context.Context) (string, *inlineKeyboard) {
		var sb strings.Builder
		sb.WriteString(tr(ctx, "⚠️ <b>Media reja — muddati o‘tgan topshiriqlar</b>\n"))
		for _, t := range tasks {
			bot := ""
			if noBot[t.TeamID] {
				bot = tr(ctx, " · bot ulanmagan")
			}
			note := ""
			if t.Note != "" {
				note = "\n   " + media.Esc(t.Note)
			}
			sb.WriteString(trf(ctx, "\n• Guruh %s · <b>%s</b> — %s (%s)%s%s", media.Esc(t.GroupCode), media.Esc(t.TeamName), media.Esc(t.Label), media.ShortDay(t.DueDate), bot, note))
		}
		return sb.String(), nil
	}); err != nil {
		return
	}
	for _, t := range tasks {
		_, _ = b.db.ExecContext(ctx, `UPDATE media_tasks SET escalated_at = now() WHERE id = $1`, t.ID)
	}
}

// teamReport is the report by team for observers (and for «Hisobot»).
func (b *Bot) teamReport(ctx context.Context, now time.Time, s media.Settings) []string {
	today := media.Today(now)
	rows, err := media.TeamReport(ctx, b.db, today, now.In(media.TZ).Format("15:04") >= s.DeadlineTime)
	if err != nil {
		slog.Warn("media report", "err", err)
		return nil
	}
	return media.ReportTexts(langOf(ctx), rows, today)
}

// showReport sends the team report as it stands now.
func (b *Bot) showReport(ctx context.Context, chatID int64, kb any) {
	s, err := media.LoadSettings(ctx, b.db)
	if err != nil {
		slog.Warn("media settings", "err", err)
		b.sendText(ctx, chatID, tr(ctx, "Ichki xato. Birozdan so‘ng urinib ko‘ring."), kb)
		return
	}
	parts := b.teamReport(ctx, b.now(), s)
	if len(parts) == 0 {
		b.sendText(ctx, chatID, tr(ctx, "📊 <b>Media reja</b>\n\nHozircha media reja tuzilmagan."), kb)
		return
	}
	for _, part := range parts {
		b.sendText(ctx, chatID, part, kb)
	}
}

// dailyReport: moderators get the day's numbers with the queue, observers the
// report by team. Nothing is sent on a day with no tasks and nothing open.
func (b *Bot) dailyReport(ctx context.Context, now time.Time, today string, s media.Settings) {
	// mark first: a failed send must not repeat the report every tick
	if _, err := b.db.ExecContext(ctx, `UPDATE media_settings SET last_report_on = $1::date WHERE id = 1`, today); err != nil {
		return
	}
	var total, done, review, overdue int
	if err := b.db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE due_date = $1::date), count(*) FILTER (WHERE due_date = $1::date AND status = 'done'),
		count(*) FILTER (WHERE status = 'review'), count(*) FILTER (WHERE status IN ('todo','returned') AND due_date <= $1::date AND due_date >= $1::date - 3)
		FROM media_tasks`, today).Scan(&total, &done, &review, &overdue); err != nil {
		return
	}
	if total == 0 && review == 0 && overdue == 0 {
		return
	}
	open, _ := media.Tasks(ctx, b.db, `t.status IN ('todo','returned') AND t.due_date <= $1::date AND t.due_date >= $1::date - 3
		ORDER BY t.due_date, g.code LIMIT 10`, now, today)
	_ = b.sendTo(ctx, b.moderatorChats(ctx), func(ctx context.Context) (string, *inlineKeyboard) {
		var sb strings.Builder
		sb.WriteString(trf(ctx, "📊 <b>Media reja — kunlik hisobot, %s</b>\n\nBugungi topshiriqlar: %d / %d bajarildi\nTekshiruvda: %d", media.ShortDay(today), done, total, review))
		if len(open) > 0 {
			sb.WriteString(tr(ctx, "\n\nBajarilmagan:"))
			for _, t := range open {
				fmt.Fprintf(&sb, "\n• %s — %s (%s)", media.Esc(t.TeamName), media.Esc(t.Label), media.ShortDay(t.DueDate))
			}
		}
		kb := &inlineKeyboard{Rows: [][]button{}}
		if review > 0 {
			kb.Rows = append(kb.Rows, []button{{Text: tr(ctx, "🗂 Tekshiruv"), Data: "QQ"}})
		}
		return sb.String(), kb
	})
	// observers: the report by team, each chat in its language
	for _, c := range b.observerChats(ctx) {
		cctx := withLang(ctx, b.lang(ctx, c))
		for _, part := range b.teamReport(cctx, now, s) {
			b.sendText(cctx, c, part, nil)
		}
	}
}

// notifyMovedFinals tells moderators once when a group's final match moved and
// the plan waits for a decision in the admin.
func (b *Bot) notifyMovedFinals(ctx context.Context) {
	plans, err := media.Plans(ctx, b.db)
	if err != nil {
		return
	}
	for _, p := range plans {
		if p.PendingDate == "" || p.PendingNotif == p.PendingDate {
			continue
		}
		var code string
		_ = b.db.QueryRowContext(ctx, `SELECT code FROM team_groups WHERE id = $1`, p.GroupID).Scan(&code)
		_ = b.sendTo(ctx, b.moderatorChats(ctx), func(ctx context.Context) (string, *inlineKeyboard) {
			return trf(ctx, "📅 <b>Guruh %s finali ko‘chirildi:</b> %s → %s\n\nMedia rejani surish yoki o‘zgartirmaslikni admin paneldagi «Media reja» bo‘limida tanlang.",
				media.Esc(code), media.ShortDay(p.FinalDate), media.ShortDay(p.PendingDate)), nil
		})
		_, _ = b.db.ExecContext(ctx, `UPDATE media_plans SET pending_notified = $2::date WHERE id = $1`, p.ID, p.PendingDate)
	}
}

// ---------- Stories screenshots ----------

// editCard replaces the text of a moderator's card: the caption when the card
// is the screenshot, and drops its buttons.
func (b *Bot) editCard(ctx context.Context, m *tgMessage, text string) error {
	kb := &inlineKeyboard{Rows: [][]button{}}
	if len(m.Photo) > 0 {
		return b.tg.editCaption(ctx, m.Chat.ID, m.MessageID, text, kb)
	}
	return b.tg.edit(ctx, m.Chat.ID, m.MessageID, text, kb)
}

// shotPhoto takes a photo of a manager as a story screenshot: for the task the
// manager pressed «Skrinshot yuborish» for, or the only one waiting for it;
// with several the manager picks the task.
func (b *Bot) shotPhoto(ctx context.Context, m *tgMessage, s *session, teams []managerTeam) {
	chatID := m.Chat.ID
	file := m.Photo[len(m.Photo)-1].FileID // the largest size
	by := managerName(m.From)
	if s.await != nil && s.await.kind == "shot" {
		b.submitShot(ctx, chatID, s, teams, s.await.taskID, file, by)
		return
	}
	now := b.now()
	ids := make([]int64, len(teams))
	for i, t := range teams {
		ids[i] = t.TeamID
	}
	list, err := media.Tasks(ctx, b.db, `t.team_id = ANY($1::bigint[]) AND t.story AND t.story_at IS NOT NULL AND t.status IN ('story','returned')
		ORDER BY t.story_at LIMIT 10`, now, int64List(ids))
	if err != nil {
		slog.Error("media: story tasks", "err", err)
		b.sendText(ctx, chatID, tr(ctx, "Ichki xato. Birozdan so‘ng urinib ko‘ring."), nil)
		return
	}
	var ready []*media.Task
	for _, t := range list {
		if media.WaitsShot(t, now) {
			ready = append(ready, t)
		}
	}
	switch {
	case len(ready) == 1:
		b.submitShot(ctx, chatID, s, teams, ready[0].ID, file, by)
	case len(ready) > 1:
		s.pendingShot = file
		rows := [][]button{}
		for _, t := range ready {
			label := t.Label
			if len(teams) > 1 {
				label = t.TeamName + " · " + label
			}
			rows = append(rows, []button{{Text: "📸 " + label, Data: fmt.Sprintf("QG:%d", t.ID)}})
		}
		_, _ = b.tg.send(ctx, chatID, tr(ctx, "Bu skrinshot qaysi stories uchun? Topshiriqni tanlang:"), &inlineKeyboard{Rows: rows})
	case len(list) > 0:
		b.sendText(ctx, chatID, trf(ctx, "⏳ Hali erta: «%s» skrinshotini %s dan keyin yuboring (stories joylanganidan 18 soat o‘tgach). Vaqti kelganda eslataman.",
			media.Esc(list[0].Label), media.ClockAt(*list[0].ShotDue)), nil)
	default:
		b.sendText(ctx, chatID, tr(ctx, "Hozir skrinshot kutilayotgan stories topshirig‘i yo‘q. Post yoki stories havolasini matn qilib yuboring."), nil)
	}
}

// submitShot stores a screenshot for a task of the manager.
func (b *Bot) submitShot(ctx context.Context, chatID int64, s *session, teams []managerTeam, taskID int64, file, by string) {
	now := b.now()
	t, err := media.GetTask(ctx, b.db, taskID, now)
	if err != nil || t == nil || !b.ownsTask(teams, t) {
		s.await = nil
		b.sendText(ctx, chatID, tr(ctx, "Topshiriq topilmadi. /reja"), nil)
		return
	}
	if media.WaitsShot(t, now) {
		// a copy on our server for the admin; the bot keeps the Telegram file id
		url, err := b.saveShot(ctx, file)
		if err != nil {
			slog.Warn("media: save screenshot", "err", err)
		}
		t, err = media.SubmitShot(ctx, b.db, taskID, url, file, by, now)
		if err == nil {
			s.await = nil
			b.sendText(ctx, chatID, media.ShotReceivedText(langOf(ctx), t), nil)
			return
		}
		if !errors.Is(err, media.ErrDone) {
			slog.Error("media: screenshot", "err", err)
			b.sendText(ctx, chatID, tr(ctx, "Ichki xato. Birozdan so‘ng urinib ko‘ring."), nil)
			return
		}
	}
	s.await = nil
	switch {
	case t.Status == "done":
		b.sendText(ctx, chatID, tr(ctx, "Bu topshiriq allaqachon tasdiqlangan ✅"), nil)
	case !t.Story:
		b.sendText(ctx, chatID, tr(ctx, "Bu topshiriq skrinshot kutmayapti — post havolasini yuboring."), nil)
	case t.StoryAt == nil || t.ShotDue == nil:
		b.sendText(ctx, chatID, tr(ctx, "Avval stories havolasini yuboring, skrinshot 18 soatdan keyin."), nil)
	default:
		b.sendText(ctx, chatID, trf(ctx, "⏳ Hali erta: skrinshotni %s dan keyin yuboring.", media.ClockAt(*t.ShotDue)), nil)
	}
}

// saveShot copies a photo sent to the bot into the uploaded images and
// returns its URL ("" when the bot has no images folder).
func (b *Bot) saveShot(ctx context.Context, fileID string) (string, error) {
	if b.imagesDir == "" {
		return "", nil
	}
	data, path, err := b.tg.download(ctx, fileID, 20<<20)
	if err != nil {
		return "", err
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp":
	default:
		ext = ".jpg"
	}
	rnd := make([]byte, 12)
	if _, err := rand.Read(rnd); err != nil {
		return "", err
	}
	if err := os.MkdirAll(b.imagesDir, 0o755); err != nil {
		return "", err
	}
	name := "story-" + hex.EncodeToString(rnd) + ext
	if err := os.WriteFile(filepath.Join(b.imagesDir, name), data, 0o644); err != nil {
		return "", err
	}
	return b.publicBase + "/uploads/images/" + name, nil
}

// askShots asks managers for the screenshot of stories posted StoryWait ago.
func (b *Bot) askShots(ctx context.Context, now time.Time) {
	tasks, err := media.Tasks(ctx, b.db, `t.status = 'story' AND t.story AND t.story_at <= $1 AND t.shot_asked_at IS NULL
		ORDER BY t.story_at LIMIT 100`, now, now.Add(-media.StoryWait))
	if err != nil {
		slog.Warn("media: screenshot reminders", "err", err)
		return
	}
	for _, t := range tasks {
		if chats := b.managerChats(ctx, t.TeamID); len(chats) > 0 {
			_ = b.sendTo(ctx, chats, func(ctx context.Context) (string, *inlineKeyboard) {
				l := langOf(ctx)
				return media.ShotAskText(l, t), keyboardOf(media.ShotButtons(l, t))
			})
			media.Event(ctx, b.db, t.PlanID, &t.ID, "reminder", "bot", fmt.Sprintf("Bot stories skrinshotini so‘radi: %s — «%s»", t.TeamName, t.Label))
		}
		_, _ = b.db.ExecContext(ctx, `UPDATE media_tasks SET shot_asked_at = now() WHERE id = $1`, t.ID)
	}
}
