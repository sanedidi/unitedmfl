package tgbot

import (
	"context"
	"fmt"
	"html"
	"sort"
	"strings"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/jersey"
)

// Shapes of GET /api/v1/admin/matches and /admin/matches/{id}.

type team struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	ShortName string `json:"short_name"`
}

type match struct {
	ID             int64      `json:"id"`
	Round          string     `json:"round"`
	KickoffAt      *time.Time `json:"kickoff_at"`
	Venue          string     `json:"venue"`
	Status         string     `json:"status"`
	Period         string     `json:"period"`
	ClockStartedAt *time.Time `json:"clock_started_at"`
	ClockOffsetSec int        `json:"clock_offset_sec"`
	HomeScore      *int       `json:"home_score"`
	AwayScore      *int       `json:"away_score"`
	HomePen        *int       `json:"home_pen"`
	AwayPen        *int       `json:"away_pen"`
	Stage          *struct {
		Name string `json:"name"`
	} `json:"stage"`
	Home *team `json:"home"`
	Away *team `json:"away"`

	// season 2 rules
	HalfMinutes    int    `json:"half_minutes"`
	CardMinute     int    `json:"card_minute"`
	RedBallMinutes int    `json:"red_ball_minutes"`
	MediaGoalBonus bool   `json:"media_goal_bonus"`
	MpStage        string `json:"mp_stage"`  // media penalty: "", "on", "done"
	BpStage        string `json:"bp_stage"`  // Bullitality before the 1st half
	BpWinner       string `json:"bp_winner"` // "home", "away", "draw"
	MpWinner       string `json:"mp_winner"` // "home", "away", "draw"
	ClockPaused    bool   `json:"clock_paused"`
	// goals given before kick-off (the other team was fined)
	HomeStartGoals int    `json:"home_start_goals"`
	AwayStartGoals int    `json:"away_start_goals"`
	StartGoalsNote string `json:"start_goals_note"`
	ScStage        string `json:"sc_stage"` // "", "pick", "show"
	ScHalf         int    `json:"sc_half"`
	RedBallAckHalf int    `json:"red_ball_ack_half"`
}

// half is the length of a half in minutes (45 for matches without the field).
func (m *match) half() int {
	if m.HalfMinutes <= 0 {
		return 45
	}
	return m.HalfMinutes
}

// halfNo: the first half and the break after it are 1, the rest 2.
func (m *match) halfNo() int {
	switch m.Period {
	case "", "1H", "HT":
		return 1
	}
	return 2
}

// inHalf is the running time of the current half in seconds.
func (m *match) inHalf(now time.Time) float64 {
	total := float64(m.ClockOffsetSec)
	if m.ClockStartedAt != nil {
		total += max(0, now.Sub(*m.ClockStartedAt).Seconds())
	}
	return total - float64((m.halfNo()-1)*m.half()*60)
}

// inHalfPlay: a half is being played (the clock may be stopped for Secret cards).
func (m *match) inHalfPlay() bool {
	return m.Status == "live" && (m.Period == "1H" || m.Period == "2H")
}

// redBall: the last minutes of a half, when every goal counts twice.
func (m *match) redBall(now time.Time) bool {
	if !m.inHalfPlay() || m.RedBallMinutes <= 0 || m.RedBallMinutes >= m.half() {
		return false
	}
	in := m.inHalf(now)
	return in >= float64((m.half()-m.RedBallMinutes)*60)
}

type card struct {
	Half int    `json:"half"`
	Side string `json:"side"`
	Card string `json:"card"`
	Used bool   `json:"used"`
	// «Penalti» card: nil — not answered yet, true — scored (+1), false — missed
	PenaltyScored *bool `json:"penalty_scored"`
}

// penaltyResult: how a «Penalti» card ended, "" while unanswered.
func (c *card) penaltyResult(ctx context.Context) string {
	if c == nil || c.Card != "penalty" || c.PenaltyScored == nil {
		return ""
	}
	if *c.PenaltyScored {
		return tr(ctx, "✅ gol (+1)")
	}
	return tr(ctx, "❌ o‘tmadi")
}

// Secret cards: code → label (callback data uses the code).
var cardCodes = []string{"plus", "freeze", "penalty", "blank"}

var cardLabel = map[string]string{
	"plus": "+1 O‘yinchi", "freeze": "O‘yinchini muzlatish", "penalty": "Penalti", "blank": "Bo‘sh karta",
}

var cardShort = map[string]string{
	"plus": "+1", "freeze": "🧊 Muzlatish", "penalty": "🎯 Penalti", "blank": "⬜ Bo‘sh",
}

// cardTaken: the card came up in the other half (for either team). The match has
// one deck, so it is not offered again.
func (d *matchDetail) cardTaken(half int, code string) bool {
	for i := range d.Cards {
		if d.Cards[i].Half != half && d.Cards[i].Card == code {
			return true
		}
	}
	return false
}

// cardOf is the card a team got in a half.
func (d *matchDetail) cardOf(half int, side string) *card {
	for i := range d.Cards {
		if d.Cards[i].Half == half && d.Cards[i].Side == side {
			return &d.Cards[i]
		}
	}
	return nil
}

type event struct {
	ID                int64  `json:"id"`
	Side              string `json:"side"`
	Type              string `json:"type"`
	Minute            int    `json:"minute"`
	ExtraMinute       int    `json:"extra_minute"`
	PlayerID          *int64 `json:"player_id"`
	PlayerName        string `json:"player_name"`
	RelatedPlayerID   *int64 `json:"related_player_id"`
	RelatedPlayerName string `json:"related_player_name"`
	Note              string `json:"note"`
	Value             int    `json:"value"` // 2: red ball or media person, 3: both
	Media             bool   `json:"media"` // a media person's goal
}

type lineupRow struct {
	Side       string        `json:"side"`
	PlayerID   *int64        `json:"player_id"`
	PlayerName string        `json:"player_name"`
	Number     jersey.Number `json:"number"`
	IsStarter  bool          `json:"is_starter"`
}

type matchDetail struct {
	Match   match       `json:"match"`
	Events  []event     `json:"events"`
	Lineups []lineupRow `json:"lineups"`
	Cards   []card      `json:"cards"`
	// the media penalty series at half time, in order
	MediaPenalties []mpKick `json:"media_penalties"`
	// Bullitality before the 1st half: one kick each
	BulletPenalties []mpKick `json:"bullet_penalties"`
}

type mpKick struct {
	Side   string `json:"side"`
	Scored bool   `json:"scored"`
}

// kickSeries is one of the kick series of a match: the media penalty at half
// time (callback Q, 3 kicks) or Bullitality before the 1st half (W, 1 kick).
type kickSeries struct {
	code   string // callback prefix
	api    string // /api/v1/admin/matches/{id}/<api>/…
	kicks  int
	stage  string
	winner string
	list   []mpKick
}

func (d *matchDetail) series(code string) kickSeries {
	if code == "W" {
		return kickSeries{"W", "bullitality", 1, d.Match.BpStage, d.Match.BpWinner, d.BulletPenalties}
	}
	return kickSeries{"Q", "media-penalty", 3, d.Match.MpStage, d.Match.MpWinner, d.MediaPenalties}
}

// tally: kicks taken and goals of a side in the series.
func (k kickSeries) tally(side string) (kicks, goals int, marks string) {
	for _, kick := range k.list {
		if kick.Side != side {
			continue
		}
		kicks++
		if kick.Scored {
			goals++
			marks += "✅"
		} else {
			marks += "❌"
		}
	}
	for i := kicks; i < k.kicks; i++ {
		marks += "⬜"
	}
	return
}

// mpTally: the media penalty series.
func (d *matchDetail) mpTally(side string) (kicks, goals int, marks string) {
	return d.series("Q").tally(side)
}

type squadPlayer struct {
	ID       int64         `json:"id"`
	FullName string        `json:"full_name"`
	Number   jersey.Number `json:"number"`
}

// person is one choice in the player picker.
type person struct {
	ID     *int64
	Name   string
	Number jersey.Number
	Bench  bool
}

func (p person) same(id *int64, name string) bool {
	if id != nil && p.ID != nil {
		return *p.ID == *id
	}
	return name != "" && p.Name == name
}

func (p person) label() string {
	n := surname(p.Name)
	if p.Number != "" {
		n = fmt.Sprintf("%s · %s", p.Number, n)
	}
	if p.Bench {
		n = "🪑 " + n
	}
	return n
}

// surname shortens «Ali Valiyev» to «A. Valiyev» so two buttons fit a row.
func surname(full string) string {
	w := strings.Fields(full)
	if len(w) < 2 {
		return full
	}
	r := []rune(w[0])
	return string(r[0]) + ". " + strings.Join(w[1:], " ")
}

// currentLineup replays substitutions and send-offs over the matchday squad
// (same rules as the admin Live-pult, lib/lineup.ts).
func currentLineup(d *matchDetail, side string) (on, bench []person) {
	type slot struct {
		person
		sentOff bool
	}
	var onS []slot
	for _, l := range d.Lineups {
		if l.Side != side {
			continue
		}
		p := person{ID: l.PlayerID, Name: l.PlayerName, Number: l.Number}
		if l.IsStarter {
			onS = append(onS, slot{person: p})
		} else {
			p.Bench = true
			bench = append(bench, p)
		}
	}
	evs := append([]event(nil), d.Events...)
	sort.SliceStable(evs, func(i, j int) bool {
		a, b := evs[i], evs[j]
		if a.Minute != b.Minute {
			return a.Minute < b.Minute
		}
		if a.ExtraMinute != b.ExtraMinute {
			return a.ExtraMinute < b.ExtraMinute
		}
		return a.ID < b.ID
	})
	for _, e := range evs {
		if e.Side != side {
			continue
		}
		switch e.Type {
		case "sub":
			out := -1
			for i, p := range onS {
				if p.same(e.RelatedPlayerID, e.RelatedPlayerName) {
					out = i
					break
				}
			}
			if out < 0 {
				continue
			}
			in := person{ID: e.PlayerID, Name: e.PlayerName}
			for i, p := range bench {
				if p.same(e.PlayerID, e.PlayerName) {
					in = p
					bench = append(bench[:i:i], bench[i+1:]...)
					break
				}
			}
			in.Bench = false
			onS[out] = slot{person: in}
		case "red", "second_yellow":
			for i := range onS {
				if onS[i].same(e.PlayerID, e.PlayerName) {
					onS[i].sentOff = true
				}
			}
		}
	}
	for _, s := range onS {
		if !s.sentOff {
			on = append(on, s.person)
		}
	}
	byNumber := func(ps []person) {
		sort.SliceStable(ps, func(i, j int) bool { return jersey.Less(ps[i].Number, ps[j].Number) })
	}
	byNumber(on)
	byNumber(bench)
	return on, bench
}

// clock mirrors clockMinute() of the admin Live-pult. A clock stopped inside a
// half (Secret cards) keeps its time and shows ⏸.
func clock(ctx context.Context, m *match, now time.Time) (minute, extra int, label string) {
	limit := 2*m.half() + 10
	switch m.Period {
	case "1H":
		limit = m.half()
	case "2H":
		limit = 2 * m.half()
	}
	total := float64(m.ClockOffsetSec)
	if m.ClockStartedAt == nil {
		base := m.ClockOffsetSec / 60
		switch m.Period {
		case "HT":
			return base, 0, tr(ctx, "Tanaffus")
		case "PEN":
			return 120, 0, tr(ctx, "Penaltilar")
		case "FT":
			return base, 0, tr(ctx, "Yakunlandi")
		}
		if !(m.ClockPaused && isLive(m)) {
			return base, 0, ""
		}
	} else {
		total += max(0, now.Sub(*m.ClockStartedAt).Seconds())
	}
	minute = int(total/60) + 1
	pause := ""
	if m.ClockStartedAt == nil {
		pause = "⏸ "
	}
	if minute > limit {
		return limit, minute - limit, fmt.Sprintf("%s%d+%d′", pause, m.showMin(limit), minute-limit)
	}
	return minute, 0, fmt.Sprintf("%s%d′", pause, m.showMin(minute))
}

// perHalf: the short halves of season 2 count from 0 in each half (the 2nd half
// runs 0–20, not 20–40). Minutes are stored counted from the kick-off; only
// what is shown changes. The 45-minute halves keep the usual 46′–90′.
func (m *match) perHalf() bool { return m.HalfMinutes > 0 && m.HalfMinutes < 45 }

// showMin is a stored minute as it is shown.
func (m *match) showMin(min int) int {
	if !m.perHalf() {
		return min
	}
	switch h := m.HalfMinutes; {
	case min > 2*h:
		return min - 2*h
	case min > h:
		return min - h
	}
	return min
}

// halfStartSec: where the shown clock of the current part of the match starts.
func (m *match) halfStartSec() int {
	if !m.perHalf() {
		return 0
	}
	switch m.Period {
	case "2H":
		return m.HalfMinutes * 60
	case "ET":
		return 2 * m.HalfMinutes * 60
	}
	return 0
}

// mmss is the running time of the half, as on the big screen.
func mmss(m *match, now time.Time) string {
	total := float64(m.ClockOffsetSec)
	if m.ClockStartedAt != nil {
		total += max(0, now.Sub(*m.ClockStartedAt).Seconds())
	}
	t := max(0, int(total)-m.halfStartSec())
	return fmt.Sprintf("%02d:%02d", t/60, t%60)
}

func isLive(m *match) bool { return m.Status == "live" || m.Status == "halftime" }

func (m *match) teamName(ctx context.Context, side string) string {
	t := m.Home
	if side == "away" {
		t = m.Away
	}
	if t == nil {
		return tr(ctx, "Aniqlanmagan")
	}
	return t.Name
}

func score(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

var tashkent = time.FixedZone("UZT", 5*3600)

func fmtKickoff(ctx context.Context, t *time.Time) string {
	if t == nil {
		return tr(ctx, "sana belgilanmagan")
	}
	return t.In(tashkent).Format("02.01 15:04")
}

var statusLabel = map[string]string{
	"scheduled": "⏳ Boshlanmagan", "live": "🔴 LIVE", "halftime": "⏸ Tanaffus",
	"finished": "🏁 Yakunlandi", "postponed": "Qoldirilgan", "cancelled": "Bekor qilingan",
}

var periodLabel = map[string]string{"1H": "1-taym", "HT": "tanaffus", "2H": "2-taym", "ET": "qo‘shimcha vaqt", "PEN": "penaltilar seriyasi", "FT": "yakunlandi"}

// Event kinds offered by the bot. code is what travels in callback data.
type kind struct {
	code, typ, label, prompt string
}

var kinds = []kind{
	{"g", "goal", "⚽ Gol", "Kim gol urdi?"},
	{"mg", "goal", "⭐ Media gol ×2", "Qaysi media o‘yinchi gol urdi?"},
	{"y", "yellow", "🟨 Sariq", "Kimga sariq kartochka?"},
	{"r", "red", "🟥 Qizil", "Kimga qizil kartochka?"},
	{"s", "sub", "🔁 Almashtirish", "↓ Kim maydonni tark etadi?"},
	{"pg", "penalty_goal", "🎯 Penalti gol", "Kim penaltidan gol urdi?"},
	{"og", "own_goal", "🙈 Avtogol", "Qaysi o‘yinchi o‘z darvozasiga urdi?"},
	{"2y", "second_yellow", "🟨🟥 2-sariq", "Kimga ikkinchi sariq?"},
	{"pm", "penalty_missed", "❌ Penalti o‘tmadi", "Kim penaltini o‘tkazib yubordi?"},
}

// redBallKinds: in the last minutes of a half every goal counts twice.
var redBallKinds = []kind{
	{"g", "goal", "⚽ Gol ×2", "Kim gol urdi?"},
	{"mg", "goal", "⭐ Media gol ×3", "Qaysi media o‘yinchi gol urdi?"},
	{"y", "yellow", "🟨 Sariq", "Kimga sariq kartochka?"},
	{"r", "red", "🟥 Qizil", "Kimga qizil kartochka?"},
	{"s", "sub", "🔁 Almashtirish", "↓ Kim maydonni tark etadi?"},
	{"pg", "penalty_goal", "🎯 Penalti gol ×2", "Kim penaltidan gol urdi?"},
	{"og", "own_goal", "🙈 Avtogol ×2", "Qaysi o‘yinchi o‘z darvozasiga urdi?"},
	{"2y", "second_yellow", "🟨🟥 2-sariq", "Kimga ikkinchi sariq?"},
	{"pm", "penalty_missed", "❌ Penalti o‘tmadi", "Kim penaltini o‘tkazib yubordi?"},
}

var shootoutKinds = []kind{
	{"ss", "shootout_scored", "✅ Urdi", "Kim urdi?"},
	{"sm", "shootout_missed", "❌ O‘tkazdi", "Kim o‘tkazib yubordi?"},
}

// mediaGoal: the «Media gol» button — a goal by a media person (×2, ×3 with the click ball).
const mediaGoal = "mg"

func kindByCode(code string) (kind, bool) {
	for _, k := range append(append([]kind(nil), kinds...), shootoutKinds...) {
		if k.code == code {
			return k, true
		}
	}
	return kind{}, false
}

var eventIcon = map[string]string{
	"goal": "⚽", "own_goal": "🙈", "penalty_goal": "🎯", "penalty_missed": "❌", "yellow": "🟨",
	"second_yellow": "🟨🟥", "red": "🟥", "sub": "🔁", "shootout_scored": "✅", "shootout_missed": "❌",
	"note": "📝", "formation": "📐",
}

var eventLabel = map[string]string{
	"goal": "Gol", "own_goal": "Avtogol", "penalty_goal": "Penalti (gol)", "penalty_missed": "Penalti (o‘tmadi)",
	"yellow": "Sariq", "second_yellow": "Ikkinchi sariq", "red": "Qizil", "sub": "Almashtirish",
	"shootout_scored": "Seriya: gol", "shootout_missed": "Seriya: o‘tmadi", "note": "Izoh", "formation": "Sxema",
}

func minuteLabel(min, extra int) string {
	if extra > 0 {
		return fmt.Sprintf("%d+%d′", min, extra)
	}
	return fmt.Sprintf("%d′", min)
}

// eventLine renders one event, HTML-escaped.
func eventLine(ctx context.Context, m *match, e event) string {
	who := e.PlayerName
	switch {
	case e.Type == "formation":
		who = e.Note
	case e.Type == "sub":
		who = "↑ " + e.PlayerName + "  ↓ " + e.RelatedPlayerName
	case who == "":
		who = "—"
	}
	icon := eventIcon[e.Type]
	if icon == "" {
		icon = "•"
	}
	x2 := ""
	if e.Media {
		x2 = " ⭐"
	}
	if e.Value > 1 {
		x2 += fmt.Sprintf(" ×%d", e.Value)
	}
	return fmt.Sprintf("%s %s%s %s · %s", minuteLabel(m.showMin(e.Minute), e.ExtraMinute), icon, x2, html.EscapeString(m.teamName(ctx, e.Side)), html.EscapeString(who))
}

// Period transitions offered in the console (same as the admin Live-pult).
type step struct{ period, label string }

var nextPeriods = map[string][]step{
	"":    {{"1H", "▶️ Matchni boshlash"}},
	"1H":  {{"HT", "☕ Tanaffus"}},
	"HT":  {{"2H", "▶️ 2-taymni boshlash"}},
	"2H":  {{"FT", "🏁 Matchni yakunlash"}, {"ET", "⏱ Qo‘shimcha vaqt"}, {"PEN", "🥅 Penaltilar seriyasi"}},
	"ET":  {{"FT", "🏁 Matchni yakunlash"}, {"PEN", "🥅 Penaltilar seriyasi"}},
	"PEN": {{"FT", "🏁 Matchni yakunlash"}},
}

var periodDone = map[string]string{
	"1H": "Match boshlandi", "HT": "Tanaffus", "2H": "2-taym boshlandi", "ET": "Qo‘shimcha vaqt boshlandi",
	"PEN": "Penaltilar seriyasi", "FT": "Match yakunlandi",
}

// startGoals: goals the team got before kick-off.
func (m *match) startGoals(side string) int {
	if side == "away" {
		return m.AwayStartGoals
	}
	return m.HomeStartGoals
}
