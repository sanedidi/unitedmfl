package tgbot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/api"
	"github.com/sanedidi/unitedmfl/backend/internal/auth"
	"github.com/sanedidi/unitedmfl/backend/internal/config"
	"github.com/sanedidi/unitedmfl/backend/internal/db"
	"github.com/sanedidi/unitedmfl/backend/internal/media"
)

// sentTo returns the texts and keyboards of messages sent to a chat.
func sentTo(calls []tgCall, chat int64) (texts []string, kbs []string) {
	for _, c := range calls {
		if c.Method != "sendMessage" && c.Method != "editMessageText" {
			continue
		}
		if id, _ := c.Params["chat_id"].(float64); int64(id) != chat {
			continue
		}
		txt, _ := c.Params["text"].(string)
		kb, _ := json.Marshal(c.Params["reply_markup"])
		texts = append(texts, txt)
		kbs = append(kbs, string(kb))
	}
	return
}

func has(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// The whole Media reja flow in the bot against a real database:
//
//	TEST_DATABASE_URL=postgres://... go test -mod=vendor -run TestMediaBot ./internal/tgbot/
func TestMediaBot(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	must := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	must(`DELETE FROM media_outbox`)
	must(`DELETE FROM telegram_links`)
	must(`DELETE FROM media_manager_links`)
	must(`DELETE FROM media_moderator_links`)
	must(`DELETE FROM tg_bot_lang`)
	must(`DELETE FROM users WHERE email LIKE '%@media-bot.test'`)
	must(`UPDATE media_settings SET last_report_on = NULL`)

	sfx := strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
	var groupID int64
	if err := conn.QueryRowContext(ctx, `INSERT INTO team_groups (season_id, name, code, ord) VALUES (NULL, 'Bot '||$1, upper(substr($1,1,4)), 98) RETURNING id`, sfx).Scan(&groupID); err != nil {
		t.Fatal(err)
	}
	team := func(name, insta string) int64 {
		var id int64
		if err := conn.QueryRowContext(ctx, `INSERT INTO teams (slug, name, instagram, group_id) VALUES ($1,$2,$3,$4) RETURNING id`,
			"mb-"+strings.ToLower(strings.ReplaceAll(name, " ", "-"))+"-"+sfx, name, insta, groupID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	alf, ben, pxi := team("Alfraganus", ""), team("Benom", ""), team("Prime XI", "@primexi.uz")
	defer func() {
		conn.ExecContext(ctx, `DELETE FROM teams WHERE id IN ($1,$2,$3)`, alf, ben, pxi)
		conn.ExecContext(ctx, `DELETE FROM team_groups WHERE id = $1`, groupID)
	}()
	_ = ben
	must(`UPDATE teams SET manager_name = 'Aziz', manager_phone = '998971113310' WHERE id = $1`, pxi)

	// a moderator role: Media reja only
	var roleSlug string
	if err := conn.QueryRowContext(ctx, `INSERT INTO roles (name, description) VALUES ('Media moderator '||$1, '') RETURNING slug`, sfx).Scan(&roleSlug); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(ctx, `DELETE FROM roles WHERE slug = $1`, roleSlug)
	must(`INSERT INTO role_permissions (role_id, perm) SELECT id, p FROM roles, unnest(ARRAY['media:view','media:edit']) p WHERE slug = $1`, roleSlug)
	hash, _ := auth.HashPassword("password-123")
	must(`INSERT INTO users (name, email, password_hash, role, phone) VALUES ('Moder Bot','mod@media-bot.test',$1,$2,'998909998877')`, hash, roleSlug)
	// an observer role (the league's president): Media reja for viewing only
	var obsRole string
	if err := conn.QueryRowContext(ctx, `INSERT INTO roles (name, description) VALUES ('Media kuzatuvchi '||$1, '') RETURNING slug`, sfx).Scan(&obsRole); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(ctx, `DELETE FROM roles WHERE slug = $1`, obsRole)
	must(`INSERT INTO role_permissions (role_id, perm) SELECT id, 'media:view' FROM roles WHERE slug = $1`, obsRole)
	must(`INSERT INTO users (name, email, password_hash, role, phone) VALUES ('Prezident Bot','president@media-bot.test',$1,$2,'998773330011')`, hash, obsRole)

	// the plan, made before the cycle started (so every task may be reminded)
	start := time.Date(2026, 11, 20, 10, 0, 0, 0, media.TZ)
	planID, err := media.CreatePlan(ctx, conn, groupID, 0, nil, "2026-12-05", "test", start)
	if err != nil {
		t.Fatal(err)
	}
	must(`UPDATE media_tasks SET created_at = $2 WHERE plan_id = $1`, planID, start)
	taskID := func(teamID int64, title string) int64 {
		var id int64
		if err := conn.QueryRowContext(ctx, `SELECT id FROM media_tasks WHERE plan_id=$1 AND team_id=$2 AND title=$3`, planID, teamID, title).Scan(&id); err != nil {
			t.Fatalf("task %s: %v", title, err)
		}
		return id
	}
	chaq := taskID(pxi, "Chaqiruv — guruhga") // 27.11
	var click int64
	_ = conn.QueryRowContext(ctx, `SELECT id FROM media_tasks WHERE plan_id=$1 AND team_id=$2 AND sponsor='CLICK'`, planID, pxi).Scan(&click) // 28.11

	cfg, _ := config.Load()
	server := api.New(conn, cfg)
	fake := &fakeTelegram{}
	tgSrv := httptest.NewServer(fake)
	defer tgSrv.Close()
	b := New(Options{Mode: ModeMedia, Token: "TEST", APIURL: tgSrv.URL, DB: conn, Tokens: server.Tokens, API: server.Routes()})
	live := New(Options{Token: "LIVE", APIURL: tgSrv.URL, DB: conn, Tokens: server.Tokens, API: server.Routes()})
	clock := time.Date(2026, 11, 28, 8, 0, 0, 0, media.TZ)
	b.now = func() time.Time { return clock }

	const mgrTG, mgrChat, modTG, modChat, obsTG, obsChat = 701, 7001, 702, 7002, 703, 7003
	msg := func(from, chat int64, text string, contact *tgContact) []tgCall {
		b.safeHandle(ctx, tgUpdate{Message: &tgMessage{MessageID: 1, From: &tgUser{ID: from, Username: "u" + strconv.FormatInt(from, 10), FirstName: "Test"},
			Chat: tgChat{ID: chat, Type: "private"}, Text: text, Contact: contact}})
		return fake.take()
	}
	cb := func(from, chat int64, data string) []tgCall {
		b.safeHandle(ctx, tgUpdate{CallbackQuery: &tgCallback{ID: "q", From: tgUser{ID: from}, Data: data,
			Message: &tgMessage{MessageID: 77, Chat: tgChat{ID: chat, Type: "private"}}}})
		return fake.take()
	}
	deliver := func() []tgCall {
		b.deliverOutbox(ctx)
		return fake.take()
	}
	// the observer's chat stays silent through everything that is the moderators' business
	silent := func(what string, calls []tgCall) {
		t.Helper()
		if got, _ := sentTo(calls, obsChat); len(got) != 0 {
			t.Fatalf("the observer got %s: %v", what, got)
		}
	}

	// --- the manager links with the phone from the Media reja page ---
	texts, kbs := sentTo(msg(mgrTG, mgrChat, "", &tgContact{PhoneNumber: "+998 97 111 33 10", UserID: mgrTG}), mgrChat)
	if !has(texts, "Prime XI</b> jamoasi menejerisiz") || !has(texts, "Prime XI — Guruh") || !has(kbs, "QL:"+fmt.Sprint(click)) {
		t.Fatalf("manager welcome: %v %v", texts, kbs)
	}
	// the Live-pult is another bot: it lets in neither the manager nor the moderator
	for _, c := range []struct {
		tg    int64
		phone string
	}{{mgrTG, "+998971113310"}, {modTG, "998909998877"}, {obsTG, "998773330011"}} {
		live.safeHandle(ctx, tgUpdate{Message: &tgMessage{MessageID: 1, From: &tgUser{ID: c.tg}, Chat: tgChat{ID: c.tg, Type: "private"},
			Contact: &tgContact{PhoneNumber: c.phone, UserID: c.tg}}})
		if txt, _ := lastText(t, fake.take(), "sendMessage"); !strings.Contains(txt, "Ruxsat yo‘q") {
			t.Fatalf("live bot lets in %d: %s", c.tg, txt)
		}
	}
	// and the media bot has no Live-pult
	if texts, _ = sentTo(msg(mgrTG, mgrChat, "/matches", nil), mgrChat); has(texts, "Faol matchlar") {
		t.Fatalf("live menu in the media bot: %v", texts)
	}
	// a stranger: the language first, then the greeting in it
	if texts, _ = sentTo(msg(999, 9999, "/start", nil), 9999); !has(texts, "Tilni tanlang") {
		t.Fatalf("language picker: %v", texts)
	}
	if texts, kbs = sentTo(cb(999, 9999, "LANG:ru"), 9999); !has(texts, "Здравствуйте! Это бот <b>United MFL Media</b>") || !has(kbs, "Отправить номер телефона") {
		t.Fatalf("media greeting in Russian: %v %v", texts, kbs)
	}
	// the moderator links too
	texts, _ = sentTo(msg(modTG, modChat, "", &tgContact{PhoneNumber: "998909998877", UserID: modTG}), modChat)
	if !has(texts, "Xush kelibsiz") || !has(texts, "/tekshiruv") {
		t.Fatalf("moderator welcome: %v", texts)
	}

	// --- the observer links with the phone on the user card: a welcome, the
	// report button and the report as it stands (27.11 of Prime XI is overdue) ---
	texts, kbs = sentTo(msg(obsTG, obsChat, "", &tgContact{PhoneNumber: "+998 77 333 00 11", UserID: obsTG}), obsChat)
	if !has(texts, "Xush kelibsiz, <b>Prezident Bot</b>") || has(texts, "/tekshiruv") || has(texts, "Tasdiqlash") || !has(kbs, btnReport) ||
		!has(texts, "jamoalar hisoboti, 28.11") || !has(texts, "⚠️ Prime XI — <b>0 / 7</b> · 1 kechikdi") || !has(texts, "final 05.12") {
		t.Fatalf("observer welcome: %v %v", texts, kbs)
	}

	// --- 08:00: nothing yet; 09:05: the morning reminder of today's task ---
	b.mediaTick(ctx)
	if texts, _ = sentTo(fake.take(), mgrChat); len(texts) != 0 {
		t.Fatalf("no reminder before 09:00: %v", texts)
	}
	clock = time.Date(2026, 11, 28, 9, 5, 0, 0, media.TZ)
	b.mediaTick(ctx)
	texts, kbs = sentTo(fake.take(), mgrChat)
	if len(texts) != 1 || !strings.Contains(texts[0], "Bugun: <b>Homiy post (CLICK)</b>") || !has(kbs, "QL:"+fmt.Sprint(click)) {
		t.Fatalf("morning reminder: %v %v", texts, kbs)
	}
	b.mediaTick(ctx) // once per task
	if texts, _ = sentTo(fake.take(), mgrChat); len(texts) != 0 {
		t.Fatalf("reminder repeated: %v", texts)
	}

	// --- «👀 Ko‘rdik»: the card shows who saw it, the button goes, the feed gets a line ---
	if !has(kbs, fmt.Sprintf("QY:%d:morning", click)) {
		t.Fatalf("no seen button: %v", kbs)
	}
	texts, kbs = sentTo(cb(mgrTG, mgrChat, fmt.Sprintf("QY:%d:morning", click)), mgrChat)
	if len(texts) != 1 || !has(texts, "Ko‘rildi</b> — ") || !has(texts, "Bugun: <b>Homiy post (CLICK)</b>") || has(kbs, "QY:") || !has(kbs, "QL:"+fmt.Sprint(click)) {
		t.Fatalf("seen: %v %v", texts, kbs)
	}
	var seen int
	_ = conn.QueryRowContext(ctx, `SELECT count(*) FROM media_task_events WHERE task_id = $1 AND kind = 'seen'`, click).Scan(&seen)
	cb(mgrTG, mgrChat, fmt.Sprintf("QY:%d:morning", click)) // pressed twice: one line in the feed
	var seen2 int
	_ = conn.QueryRowContext(ctx, `SELECT count(*) FROM media_task_events WHERE task_id = $1 AND kind = 'seen'`, click).Scan(&seen2)
	if seen != 1 || seen2 != 1 {
		t.Fatalf("seen events: %d %d", seen, seen2)
	}

	// --- the manager presses «Joyladim» and sends the link ---
	cb(mgrTG, mgrChat, fmt.Sprintf("QL:%d", click))
	texts, _ = sentTo(msg(mgrTG, mgrChat, "salom", nil), mgrChat)
	if !has(texts, "o‘xshamaydi") {
		t.Fatalf("not a link: %v", texts)
	}
	texts, _ = sentTo(msg(mgrTG, mgrChat, "https://www.instagram.com/primexi.uz/reel/DCz4Pq123/", nil), mgrChat)
	if !has(texts, "Qabul qilindi") || !has(texts, "✓ Akkaunt @primexi.uz") {
		t.Fatalf("received: %v", texts)
	}
	dc := deliver()
	texts, kbs = sentTo(dc, modChat)
	if !has(texts, "Tekshiruv: Prime XI") || !has(kbs, fmt.Sprintf("QA:%d", click)) {
		t.Fatalf("moderator card: %v %v", texts, kbs)
	}
	silent("a link to check", dc)

	// --- the moderator returns it with a comment ---
	cb(modTG, modChat, fmt.Sprintf("QR:%d", click))
	texts, _ = sentTo(msg(modTG, modChat, "Click logotipi yo‘q", nil), modChat)
	if !has(texts, "Qaytarildi") {
		t.Fatalf("return: %v", texts)
	}
	texts, kbs = sentTo(deliver(), mgrChat)
	if !has(texts, "Click logotipi yo‘q") || !has(kbs, fmt.Sprintf("QL:%d", click)) {
		t.Fatalf("manager gets the comment: %v %v", texts, kbs)
	}

	// --- a bare link with two open tasks: the manager picks one ---
	texts, kbs = sentTo(msg(mgrTG, mgrChat, "instagram.com/p/NewPost123/", nil), mgrChat)
	if !has(texts, "qaysi topshiriq") || !has(kbs, fmt.Sprintf("QS:%d", click)) || !has(kbs, fmt.Sprintf("QS:%d", chaq)) {
		t.Fatalf("pick a task: %v %v", texts, kbs)
	}
	texts, _ = sentTo(cb(mgrTG, mgrChat, fmt.Sprintf("QS:%d", click)), mgrChat)
	if !has(texts, "Qabul qilindi") || !has(texts, "havolada ko‘rinmaydi") {
		t.Fatalf("picked: %v", texts)
	}
	deliver()
	// a manager cannot approve
	if a := answers(cb(mgrTG, mgrChat, fmt.Sprintf("QA:%d", click))); !strings.Contains(a, "Ruxsat yo‘q") {
		t.Fatalf("manager approves: %s", a)
	}
	// neither can the observer: no approving, no queue — «/tekshiruv» just shows the report
	if a := answers(cb(obsTG, obsChat, fmt.Sprintf("QA:%d", click))); !strings.Contains(a, "Ruxsat yo‘q") {
		t.Fatalf("observer approves: %s", a)
	}
	if a := answers(cb(obsTG, obsChat, "QQ")); !strings.Contains(a, "Ruxsat yo‘q") {
		t.Fatalf("observer opens the queue: %s", a)
	}
	if texts, _ = sentTo(msg(obsTG, obsChat, "/tekshiruv", nil), obsChat); has(texts, "Media reja — tekshiruv") || !has(texts, "jamoalar hisoboti") {
		t.Fatalf("observer /tekshiruv: %v", texts)
	}
	c := cb(modTG, modChat, fmt.Sprintf("QA:%d", click))
	if !strings.Contains(answers(c), "Tasdiqlandi") {
		t.Fatalf("approve: %v", c)
	}
	texts, _ = sentTo(deliver(), mgrChat)
	if !has(texts, "Tasdiqlandi") || !has(texts, "1 / 7") {
		t.Fatalf("manager gets the approval: %v", texts)
	}
	// «Hisobot» shows the approved post at once; a moderator may ask for the report too
	texts, kbs = sentTo(msg(obsTG, obsChat, btnReport, nil), obsChat)
	if !has(texts, "⚠️ Prime XI — <b>1 / 7</b> · 1 kechikdi") || !has(kbs, btnReport) {
		t.Fatalf("report on demand: %v %v", texts, kbs)
	}
	if texts, _ = sentTo(msg(modTG, modChat, "/hisobot", nil), modChat); !has(texts, "jamoalar hisoboti") {
		t.Fatalf("moderator /hisobot: %v", texts)
	}

	// --- next day 10:05: the overdue reminder; 12:05: moderators get the list ---
	clock = time.Date(2026, 11, 29, 10, 5, 0, 0, media.TZ)
	b.mediaTick(ctx)
	calls := fake.take()
	texts, kbs = sentTo(calls, mgrChat)
	if !has(texts, "Muddat o‘tdi: Chaqiruv — guruhga") || !has(kbs, fmt.Sprintf("QN:%d", chaq)) {
		t.Fatalf("overdue: %v %v", texts, kbs)
	}
	cb(mgrTG, mgrChat, fmt.Sprintf("QN:%d", chaq))
	msg(mgrTG, mgrChat, "Bloger kasal bo‘lib qoldi", nil)
	dc = deliver()
	texts, _ = sentTo(dc, modChat)
	if !has(texts, "Qila olmaydi") || !has(texts, "Bloger kasal") {
		t.Fatalf("note to moderators: %v", texts)
	}
	silent("a manager's note", append(calls, dc...))
	clock = time.Date(2026, 11, 29, 12, 5, 0, 0, media.TZ)
	b.mediaTick(ctx)
	dc = fake.take()
	texts, _ = sentTo(dc, modChat)
	if !has(texts, "muddati o‘tgan") || !has(texts, "Prime XI") || !has(texts, "Benom") || !has(texts, "bot ulanmagan") {
		t.Fatalf("escalation: %v", texts)
	}
	silent("the overdue list", dc)

	// --- /reja and the daily report ---
	texts, _ = sentTo(msg(mgrTG, mgrChat, "/reja", nil), mgrChat)
	if !has(texts, "✅ 28.11") || !has(texts, "Bajarildi: 1 / 7") {
		t.Fatalf("/reja: %v", texts)
	}
	clock = time.Date(2026, 11, 29, 23, 5, 0, 0, media.TZ)
	b.mediaTick(ctx)
	dc = fake.take()
	texts, _ = sentTo(dc, modChat)
	if !has(texts, "kunlik hisobot, 29.11") || has(texts, "jamoalar hisoboti") {
		t.Fatalf("daily report: %v", texts)
	}
	// the observer gets the report by team instead, without buttons. The day's deadline
	// (23:59) has not passed yet, so today's open tasks are not overdue: Alfraganus 25, 26, 28.11
	texts, kbs = sentTo(dc, obsChat)
	if !has(texts, "jamoalar hisoboti, 29.11") || !has(texts, "⚠️ Prime XI — <b>1 / 7</b> · 1 kechikdi") || !has(texts, "⚠️ Alfraganus — <b>0 / 7</b> · 3 kechikdi") ||
		has(texts, "kunlik hisobot") || has(kbs, "QQ") {
		t.Fatalf("observer's daily report: %v %v", texts, kbs)
	}
	// once the deadline has passed, today's open task (29.11) is late as well
	must(`UPDATE media_settings SET deadline_time = '23:00'`)
	texts, _ = sentTo(msg(obsTG, obsChat, "/hisobot", nil), obsChat)
	must(`UPDATE media_settings SET deadline_time = '23:59'`)
	if !has(texts, "⚠️ Alfraganus — <b>0 / 7</b> · 4 kechikdi") || !has(texts, "⚠️ Benom — <b>0 / 7</b> · 3 kechikdi") {
		t.Fatalf("report after the deadline: %v", texts)
	}
	b.mediaTick(ctx)
	dc = fake.take()
	if texts, _ = sentTo(dc, modChat); has(texts, "kunlik hisobot") {
		t.Fatal("report twice")
	}
	silent("the report twice", dc)

	// --- Russian: the manager and the moderator switch; the observer stays in Uzbek ---
	cb(mgrTG, mgrChat, "LANG:ru")
	cb(modTG, modChat, "LANG:ru")
	texts, kbs = sentTo(msg(mgrTG, mgrChat, "📋 Мой план", nil), mgrChat)
	if !has(texts, "Prime XI — Группа") || !has(texts, "Выполнено: 1 / 7") || !has(kbs, "📄 Брифы") {
		t.Fatalf("/reja in Russian: %v %v", texts, kbs)
	}
	cb(mgrTG, mgrChat, fmt.Sprintf("QK:%d", chaq))
	if texts, _ = sentTo(msg(mgrTG, mgrChat, "Ertaga joylaymiz", nil), mgrChat); !has(texts, "Спасибо, передано администратору") {
		t.Fatalf("note in Russian: %v", texts)
	}
	dc = deliver()
	if texts, _ = sentTo(dc, modChat); !has(texts, "⏰ Задержится · <b>Prime XI</b> · Группа") {
		t.Fatalf("outbox in Russian: %v", texts)
	}
	silent("a manager's note", dc)
	texts, _ = sentTo(msg(obsTG, obsChat, "/hisobot", nil), obsChat)
	if !has(texts, "jamoalar hisoboti") {
		t.Fatalf("observer stays in Uzbek: %v", texts)
	}

	// --- a team without tasks: a bare link is taken as a post without a task ---
	free := team("Free FC", "@freefc")
	defer conn.ExecContext(ctx, `DELETE FROM teams WHERE id = $1`, free)
	must(`UPDATE teams SET manager_name = 'Ali', manager_phone = '998971110000' WHERE id = $1`, free)
	const freeTG, freeChat = 704, 7004
	if texts, _ = sentTo(msg(freeTG, freeChat, "", &tgContact{PhoneNumber: "998971110000", UserID: freeTG}), freeChat); !has(texts, "Media reja hali tuzilmagan") {
		t.Fatalf("free team welcome: %v", texts)
	}
	texts, _ = sentTo(msg(freeTG, freeChat, "https://www.instagram.com/freefc/p/FreePost01/", nil), freeChat)
	if !has(texts, "topshiriqsiz post") || !has(texts, "✓ Akkaunt @freefc") {
		t.Fatalf("free link: %v", texts)
	}
	dc = deliver()
	if texts, _ = sentTo(dc, modChat); !has(texts, "Пост без задания: Free FC") || !has(texts, "instagram.com/p/FreePost01/") {
		t.Fatalf("free link to moderators: %v", texts)
	}
	silent("a free link", dc)
	if texts, _ = sentTo(msg(freeTG, freeChat, "instagram.com/p/FreePost01/", nil), freeChat); !has(texts, "allaqachon qabul qilingan") {
		t.Fatalf("free link twice: %v", texts)
	}
	var freeLinks int
	_ = conn.QueryRowContext(ctx, `SELECT count(*) FROM media_free_links WHERE team_id = $1`, free).Scan(&freeLinks)
	if freeLinks != 1 {
		t.Fatalf("free links stored: %d", freeLinks)
	}

	// --- the same team with one task: the link waits for the task to be picked ---
	must(`UPDATE media_plans SET team_ids = team_ids || $2::bigint WHERE id = $1`, planID, free)
	added, err := media.AddTasks(ctx, conn, planID, []int64{free}, media.TaskInput{Title: "Maxsus post", DueDate: "2026-11-30"}, "test", false, clock)
	if err != nil || len(added) != 1 {
		t.Fatalf("add task: %v %v", added, err)
	}
	texts, kbs = sentTo(msg(freeTG, freeChat, "https://www.instagram.com/freefc/reel/FreeReel02/", nil), freeChat)
	if !has(texts, "Topshiriqni tanlang") || has(texts, "Qabul qilindi") || strings.Count(strings.Join(kbs, ""), "QS:") != 1 || !has(kbs, fmt.Sprintf("QS:%d", added[0].ID)) {
		t.Fatalf("one task must be picked: %v %v", texts, kbs)
	}
	if texts, _ = sentTo(cb(freeTG, freeChat, fmt.Sprintf("QS:%d", added[0].ID)), freeChat); !has(texts, "Qabul qilindi:</b> Maxsus post") {
		t.Fatalf("picked the only task: %v", texts)
	}

	// --- a Stories task: the story link first, the screenshot 18 hours later ---
	deliver()
	story, err := media.AddTasks(ctx, conn, planID, []int64{free}, media.TaskInput{Title: "Stories", DueDate: "2026-11-29", Story: true}, "test", false, clock)
	if err != nil || len(story) != 1 || !story[0].Story {
		t.Fatalf("add story task: %v %v", story, err)
	}
	st := story[0].ID
	if texts, _ = sentTo(cb(freeTG, freeChat, fmt.Sprintf("QL:%d", st)), freeChat); !has(texts, "<b>stories</b> havolasini") {
		t.Fatalf("story link prompt: %v", texts)
	}
	if texts, _ = sentTo(msg(freeTG, freeChat, "https://www.instagram.com/freefc/p/NotAStory1/", nil), freeChat); !has(texts, "stories havolasi emas") {
		t.Fatalf("a post for a story task: %v", texts)
	}
	texts, _ = sentTo(msg(freeTG, freeChat, "https://www.instagram.com/stories/freefc/3456789012345678/", nil), freeChat)
	if !has(texts, "Stories qabul qilindi") || !has(texts, "<b>30.11 17:05</b> dan keyin") {
		t.Fatalf("story received: %v", texts)
	}
	var stStatus string
	if err := conn.QueryRowContext(ctx, `SELECT status FROM media_tasks WHERE id = $1 AND story_at IS NOT NULL`, st).Scan(&stStatus); err != nil || stStatus != "story" {
		t.Fatalf("story status: %q %v", stStatus, err)
	}
	if texts, _ = sentTo(deliver(), modChat); len(texts) != 0 {
		t.Fatalf("moderators get the story before the screenshot: %v", texts)
	}
	photo := func(from, chat int64, file string) []tgCall {
		b.safeHandle(ctx, tgUpdate{Message: &tgMessage{MessageID: 1, From: &tgUser{ID: from, FirstName: "Test"}, Chat: tgChat{ID: chat, Type: "private"},
			Photo: []tgPhotoSize{{FileID: file + "-small"}, {FileID: file}}}})
		return fake.take()
	}
	if texts, _ = sentTo(photo(freeTG, freeChat, "SHOT-EARLY"), freeChat); !has(texts, "Hali erta") || !has(texts, "30.11 17:05") {
		t.Fatalf("screenshot too early: %v", texts)
	}
	if a := answers(cb(freeTG, freeChat, fmt.Sprintf("QG:%d", st))); !strings.Contains(a, "Hali erta") {
		t.Fatalf("screenshot button too early: %s", a)
	}
	clock = time.Date(2026, 11, 30, 17, 6, 0, 0, media.TZ)
	b.mediaTick(ctx)
	texts, kbs = sentTo(fake.take(), freeChat)
	if !has(texts, "Stories skrinshoti vaqti keldi") || !has(kbs, fmt.Sprintf("QG:%d", st)) {
		t.Fatalf("screenshot asked: %v %v", texts, kbs)
	}
	b.mediaTick(ctx)
	if texts, _ = sentTo(fake.take(), freeChat); has(texts, "skrinshoti vaqti keldi") {
		t.Fatalf("screenshot asked twice: %v", texts)
	}
	cb(freeTG, freeChat, fmt.Sprintf("QG:%d", st))
	if texts, _ = sentTo(photo(freeTG, freeChat, "SHOT-1"), freeChat); !has(texts, "Skrinshot qabul qilindi") {
		t.Fatalf("screenshot received: %v", texts)
	}
	var shotPhoto map[string]any
	for _, c := range deliver() {
		if c.Method == "sendPhoto" {
			if id, _ := c.Params["chat_id"].(float64); int64(id) == modChat {
				shotPhoto = c.Params
			}
		}
	}
	if shotPhoto == nil || shotPhoto["photo"] != "SHOT-1" || !strings.Contains(fmt.Sprint(shotPhoto["caption"]), "Stories опубликована") ||
		!strings.Contains(fmt.Sprint(shotPhoto["reply_markup"]), fmt.Sprintf("QA:%d", st)) {
		t.Fatalf("moderator gets the screenshot: %v", shotPhoto)
	}
	b.safeHandle(ctx, tgUpdate{CallbackQuery: &tgCallback{ID: "q", From: tgUser{ID: modTG}, Data: fmt.Sprintf("QA:%d", st),
		Message: &tgMessage{MessageID: 78, Chat: tgChat{ID: modChat, Type: "private"}, Photo: []tgPhotoSize{{FileID: "SHOT-1"}}}}})
	edited := false
	for _, c := range fake.take() {
		edited = edited || c.Method == "editMessageCaption"
	}
	if !edited {
		t.Fatal("the screenshot card is not updated")
	}
	if done, _ := media.GetTask(ctx, conn, st, clock); done == nil || done.Status != "done" || done.ShotFile != "SHOT-1" {
		t.Fatalf("story task after approval: %+v", done)
	}
	deliver()

	// --- the admin changes the manager's phone: the old link stops working ---
	must(`UPDATE teams SET manager_phone = '998900000000' WHERE id = $1`, pxi)
	if a := answers(cb(mgrTG, mgrChat, "QP")); !strings.Contains(a, "Нет доступа") {
		t.Fatalf("after phone change: %s", a)
	}
}
