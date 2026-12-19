package api

// Season 2 match rules on top of the live clock:
//
//   - Halves last matches.half_minutes (20).
//   - Secret cards: at matches.card_minute (7:00) of each half the clock stops
//     by itself (sc_stage 'pick'). The operator picks one card for each team,
//     shows the card videos on the big screen ('show') and resumes the clock.
//     The match has one deck: a card picked in one half (by either team) never
//     comes up in the other half.
//   - Red ball: in the last matches.red_ball_minutes (3) of each half a red ball
//     is thrown onto the pitch and every goal counts twice (match_events.value).
//
// RunMatchRules ticks once a second: it stops the clock at the card minute and
// raises signals for the Telegram Live-pult (card soon, pick cards, red ball).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
)

// Secret cards.
var cardKinds = []string{"plus", "freeze", "penalty", "blank"}

// Signal kinds sent to OnSignal.
const (
	SignalCardSoon = "card_soon" // 20 s before the card minute
	SignalCardPick = "card_pick" // the clock stopped: pick the cards
	SignalRedSoon  = "red_soon"  // 20 s before the red ball
	SignalRedNow   = "red_now"   // throw the red ball
)

// MatchSignal tells the Live-pult bot that something has to be done now.
type MatchSignal struct {
	MatchID int64
	Half    int
	Kind    string
}

// signalLead: how early the «soon» signals come.
const signalLead = 20

type signalLog struct {
	mu   sync.Mutex
	sent map[string]time.Time
}

// once reports whether key has not been sent yet and marks it sent.
func (l *signalLog) once(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sent == nil {
		l.sent = map[string]time.Time{}
	}
	if _, ok := l.sent[key]; ok {
		return false
	}
	for k, t := range l.sent { // matches end within hours
		if now.Sub(t) > 12*time.Hour {
			delete(l.sent, k)
		}
	}
	l.sent[key] = now
	return true
}

// halfOfPeriod: 1H and the break after it belong to the first half.
func halfOfPeriod(period string) int {
	switch period {
	case "", "1H", "HT":
		return 1
	}
	return 2
}

// goalValue is how many goals an event counts for:
//   - red ball: a goal in the last redMin minutes of a half counts twice;
//   - media person: a goal (not a penalty, not an own goal) by a media person
//     counts twice, three times in the red ball window.
//
// minute is the clock minute (1-based, cumulative: the second half of
// 20-minute halves runs 21…40); added time belongs to the end of its half.
func goalValue(typ string, minute, extra, half, redMin int, media bool) int {
	if typ != "goal" && typ != "penalty_goal" && typ != "own_goal" {
		return 1
	}
	bonus := 0
	if media && typ == "goal" {
		bonus = 1
	}
	return redBallValue(typ, minute, extra, half, redMin) + bonus
}

func redBallValue(typ string, minute, extra, half, redMin int) int {
	if redMin <= 0 || half <= 0 {
		return 1
	}
	h := 1
	if minute > half {
		h = 2
	}
	if minute > 2*half { // extra time: no red ball
		return 1
	}
	in := minute - (h-1)*half
	if extra > 0 || in > half-redMin {
		return 2
	}
	return 1
}

// eventValue picks the value of an event — the operator's choice or the rules
// (red ball, media person) — and whether it is a media person's goal: the
// «Media gol» button (in.Media), a player marked as a media person, or, when an
// existing event is edited without saying, what it was before (eventID > 0).
func (s *Server) eventValue(ctx context.Context, matchID, eventID int64, in *eventInput) (int, bool, error) {
	var half, red int
	var bonus, isMedia, was bool
	err := s.DB.QueryRowContext(ctx, `SELECT m.half_minutes, m.red_ball_minutes, m.media_goal_bonus,
		coalesce((SELECT p.is_media FROM players p WHERE p.id = $2), false),
		coalesce((SELECT e.media FROM match_events e WHERE e.id = $3 AND e.match_id = m.id), false)
		FROM matches m WHERE m.id=$1`, matchID, in.PlayerID, eventID).Scan(&half, &red, &bonus, &isMedia, &was)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, httpx.ErrNotFound
	}
	if err != nil {
		return 0, false, err
	}
	media := isMedia
	switch {
	case in.Media != nil:
		media = *in.Media
	case was:
		media = true
	}
	media = media && in.Type == "goal" // a media person's penalty or own goal is an ordinary one
	if in.Value != nil {
		if in.Type != "goal" && in.Type != "penalty_goal" && in.Type != "own_goal" {
			return 1, media, nil
		}
		return *in.Value, media, nil
	}
	return goalValue(in.Type, in.Minute, in.ExtraMinute, half, red, bonus && media), media, nil
}

// ---------- clock: pause / resume ----------

// matchClock stops or restarts the clock inside a half. Resuming also ends a
// Secret card break.
func (s *Server) matchClock(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var in struct {
		Action string `json:"action"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var q string
	switch in.Action {
	case "pause":
		q = `UPDATE matches SET clock_offset_sec = clock_offset_sec + greatest(0, floor(extract(epoch FROM now() - clock_started_at)))::int,
			clock_started_at=NULL, clock_paused=true, updated_at=now()
			WHERE id=$1 AND status='live' AND period IN ('1H','2H','ET') AND clock_started_at IS NOT NULL`
	case "resume":
		q = `UPDATE matches SET clock_started_at = CASE WHEN clock_started_at IS NULL THEN now() ELSE clock_started_at END,
			clock_paused=false, sc_stage='', updated_at=now()
			WHERE id=$1 AND status='live' AND period IN ('1H','2H','ET')`
	default:
		httpx.Fail(w, r, httpx.Validation(map[string]any{"action": "pause yoki resume"}))
		return
	}
	res, err := s.DB.ExecContext(r.Context(), q, id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "clock", "Taymer hozir ishlamayapti — taym boshlanmagan yoki allaqachon to‘xtatilgan"))
		return
	}
	s.audit(r, "clock_"+in.Action, "match", id, nil)
	s.broadcastMatch(r.Context(), id)
	s.adminMatch(w, r)
}

// ---------- Secret cards ----------

// cardsStart stops the clock and opens the card break of the current half by
// hand (the ticker does it by itself at the card minute).
func (s *Server) cardsStart(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	res, err := s.DB.ExecContext(r.Context(), `UPDATE matches SET
		clock_offset_sec = clock_offset_sec + CASE WHEN clock_started_at IS NULL THEN 0 ELSE greatest(0, floor(extract(epoch FROM now() - clock_started_at)))::int END,
		clock_started_at=NULL, clock_paused=true, sc_stage='pick', sc_half=CASE WHEN period='1H' THEN 1 ELSE 2 END, updated_at=now()
		WHERE id=$1 AND status='live' AND period IN ('1H','2H')`, id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "cards", "Secret card faqat taym davomida"))
		return
	}
	s.audit(r, "cards_start", "match", id, nil)
	s.broadcastMatch(r.Context(), id)
	s.adminMatch(w, r)
}

// putCard records the card a team got in a half (card "" removes it) and
// marks it used.
func (s *Server) putCard(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var in struct {
		Half int    `json:"half"`
		Side string `json:"side"`
		Card string `json:"card"`
		Used *bool  `json:"used"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	errs := map[string]any{}
	if in.Side != "home" && in.Side != "away" {
		errs["side"] = "home yoki away"
	}
	if in.Card != "" && !contains(cardKinds, in.Card) {
		errs["card"] = "plus, freeze, penalty yoki blank"
	}
	if in.Half != 0 && in.Half != 1 && in.Half != 2 {
		errs["half"] = "1 yoki 2"
	}
	if len(errs) > 0 {
		httpx.Fail(w, r, httpx.Validation(errs))
		return
	}
	var period string
	var scHalf int
	err = s.DB.QueryRowContext(r.Context(), `SELECT period, sc_half FROM matches WHERE id=$1`, id).Scan(&period, &scHalf)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Fail(w, r, httpx.ErrNotFound)
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	half := in.Half
	if half == 0 {
		half = halfOfPeriod(period)
	}
	// one deck per match: a card that came up in the other half is gone
	if in.Card != "" {
		var taken bool
		if err := s.DB.QueryRowContext(r.Context(), `SELECT EXISTS (SELECT 1 FROM match_cards WHERE match_id=$1 AND half<>$2 AND card=$3)`,
			id, half, in.Card).Scan(&taken); err != nil {
			httpx.Fail(w, r, err)
			return
		}
		if taken {
			httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "card_taken", "Bu karta boshqa taymda chiqqan — qolgan kartalardan tanlang"))
			return
		}
	}
	// a «Penalti» card that is removed or changed takes its penalty answer
	// (and the goal it added) with it
	var dropped int64
	if in.Card != "" || in.Used == nil {
		res, derr := s.DB.ExecContext(r.Context(), `DELETE FROM match_events WHERE id = (SELECT penalty_event_id FROM match_cards
			WHERE match_id=$1 AND half=$2 AND side=$3 AND card <> $4)`, id, half, in.Side, in.Card)
		if derr != nil {
			httpx.Fail(w, r, dbError(derr))
			return
		}
		dropped, _ = res.RowsAffected()
	}
	switch {
	case in.Card == "" && in.Used == nil:
		_, err = s.DB.ExecContext(r.Context(), `DELETE FROM match_cards WHERE match_id=$1 AND half=$2 AND side=$3`, id, half, in.Side)
	case in.Card == "":
		var res sql.Result
		res, err = s.DB.ExecContext(r.Context(), `UPDATE match_cards SET used=$4, updated_at=now() WHERE match_id=$1 AND half=$2 AND side=$3`, id, half, in.Side, *in.Used)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				httpx.Fail(w, r, httpx.ErrNotFound)
				return
			}
		}
	default:
		used := false
		if in.Used != nil {
			used = *in.Used
		}
		_, err = s.DB.ExecContext(r.Context(), `INSERT INTO match_cards (match_id, half, side, card, used) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (match_id, half, side) DO UPDATE SET card=EXCLUDED.card, used=EXCLUDED.used,
				penalty_scored = CASE WHEN match_cards.card = EXCLUDED.card THEN match_cards.penalty_scored END,
				penalty_event_id = CASE WHEN match_cards.card = EXCLUDED.card THEN match_cards.penalty_event_id END,
				updated_at=now()`, id, half, in.Side, in.Card, used)
	}
	if err != nil {
		httpx.Fail(w, r, dbError(err))
		return
	}
	if dropped > 0 {
		if err := s.syncLiveScore(r.Context(), id); err != nil {
			httpx.Fail(w, r, err)
			return
		}
	}
	s.audit(r, "card", "match", id, map[string]any{"half": half, "side": in.Side, "card": in.Card, "used": in.Used})
	s.broadcastMatch(r.Context(), id)
	s.adminMatch(w, r)
}

// cardsShow puts the card videos on the big screen. Both teams need a card.
func (s *Server) cardsShow(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	var in struct {
		Half int `json:"half"`
	}
	_ = httpx.Decode(r, &in) // the body is optional
	var period string
	var scHalf int
	err = s.DB.QueryRowContext(r.Context(), `SELECT period, sc_half FROM matches WHERE id=$1`, id).Scan(&period, &scHalf)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Fail(w, r, httpx.ErrNotFound)
		return
	}
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	half := in.Half
	if half != 1 && half != 2 {
		half = halfOfPeriod(period)
	}
	var n int
	if err := s.DB.QueryRowContext(r.Context(), `SELECT count(*) FROM match_cards WHERE match_id=$1 AND half=$2`, id, half).Scan(&n); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if n < 2 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "cards_missing", "Avval ikkala jamoaga karta tanlang"))
		return
	}
	if _, err := s.DB.ExecContext(r.Context(), `UPDATE matches SET sc_stage='show', sc_show_at=now(), sc_half=greatest(sc_half, $2), updated_at=now() WHERE id=$1`, id, half); err != nil {
		httpx.Fail(w, r, err)
		return
	}
	s.audit(r, "cards_show", "match", id, map[string]any{"half": half})
	s.broadcastMatch(r.Context(), id)
	s.adminMatch(w, r)
}

// redBall: the operator confirms the red ball is on the pitch.
func (s *Server) redBall(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, "id")
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	// «the ball is in play»: the CLICK BALL pause (if any) ends and the clock runs again
	res, err := s.DB.ExecContext(r.Context(), `UPDATE matches SET
		red_ball_ack_half = CASE WHEN period='1H' THEN 1 ELSE 2 END,
		red_pause_half = CASE WHEN period='1H' THEN 1 ELSE 2 END,
		clock_started_at = CASE WHEN clock_started_at IS NULL AND sc_stage='' THEN now() ELSE clock_started_at END,
		clock_paused = CASE WHEN clock_started_at IS NULL AND sc_stage='' THEN false ELSE clock_paused END,
		updated_at=now()
		WHERE id=$1 AND status='live' AND period IN ('1H','2H')`, id)
	if err != nil {
		httpx.Fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.Fail(w, r, httpx.NewError(http.StatusConflict, "red_ball", "Click ball faqat taym davomida"))
		return
	}
	s.audit(r, "red_ball", "match", id, nil)
	s.broadcastMatch(r.Context(), id)
	s.adminMatch(w, r)
}

// ---------- ticker ----------

// RunMatchRules stops the clock at the card minute and at the CLICK BALL
// minute, and raises Live-pult signals.
func (s *Server) RunMatchRules(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.matchRulesTick(ctx, time.Now())
		}
	}
}

func (s *Server) matchRulesTick(ctx context.Context, now time.Time) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, period, clock_offset_sec + extract(epoch FROM now() - clock_started_at),
		half_minutes, card_minute, red_ball_minutes, sc_half, red_pause_half, red_ball_ack_half
		FROM matches WHERE status='live' AND period IN ('1H','2H') AND clock_started_at IS NOT NULL`)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("match rules", "err", err)
		}
		return
	}
	type liveRow struct {
		id                            int64
		period                        string
		total                         float64
		half, card, red, scHalf, hIdx int
		redPause, redAck              int
	}
	var list []liveRow
	for rows.Next() {
		var x liveRow
		if rows.Scan(&x.id, &x.period, &x.total, &x.half, &x.card, &x.red, &x.scHalf, &x.redPause, &x.redAck) == nil {
			x.hIdx = halfOfPeriod(x.period)
			list = append(list, x)
		}
	}
	rows.Close()
	for _, x := range list {
		base := float64((x.hIdx - 1) * x.half * 60)
		in := x.total - base // seconds into this half
		key := func(kind string) string { return fmt.Sprintf("%d:%d:%s", x.id, x.hIdx, kind) }

		if x.card > 0 && x.scHalf < x.hIdx {
			at := float64(x.card * 60)
			switch {
			case in >= at:
				res, err := s.DB.ExecContext(ctx, `UPDATE matches SET clock_offset_sec=$2, clock_started_at=NULL, clock_paused=true,
					sc_stage='pick', sc_half=$3, updated_at=now()
					WHERE id=$1 AND status='live' AND clock_started_at IS NOT NULL AND sc_half < $3`, x.id, int(base+at), x.hIdx)
				if err != nil {
					slog.Warn("match rules: card break", "match", x.id, "err", err)
					continue
				}
				if n, _ := res.RowsAffected(); n > 0 {
					slog.Info("secret card break", "match", x.id, "half", x.hIdx)
					s.broadcastMatch(ctx, x.id)
					if s.sig.once(key(SignalCardPick), now) {
						s.signal(MatchSignal{MatchID: x.id, Half: x.hIdx, Kind: SignalCardPick})
					}
				}
				continue
			case in >= at-signalLead:
				if s.sig.once(key(SignalCardSoon), now) {
					s.signal(MatchSignal{MatchID: x.id, Half: x.hIdx, Kind: SignalCardSoon})
				}
			}
		}
		if x.red > 0 && x.red < x.half {
			at := float64((x.half - x.red) * 60)
			switch {
			// the window opens: the clock stops at 17:00 until «the ball is in play»
			// (once a half; not when the operator already said so)
			case in >= at && x.redPause < x.hIdx && x.redAck < x.hIdx:
				res, err := s.DB.ExecContext(ctx, `UPDATE matches SET clock_offset_sec=$2, clock_started_at=NULL, clock_paused=true,
					red_pause_half=$3, updated_at=now()
					WHERE id=$1 AND status='live' AND clock_started_at IS NOT NULL AND red_pause_half < $3`, x.id, int(base+at), x.hIdx)
				if err != nil {
					slog.Warn("match rules: click ball pause", "match", x.id, "err", err)
					continue
				}
				if n, _ := res.RowsAffected(); n > 0 {
					slog.Info("click ball pause", "match", x.id, "half", x.hIdx)
					s.broadcastMatch(ctx, x.id)
					if s.sig.once(key(SignalRedNow), now) {
						s.signal(MatchSignal{MatchID: x.id, Half: x.hIdx, Kind: SignalRedNow})
					}
				}
			case in >= at && in < float64(x.half*60):
				if s.sig.once(key(SignalRedNow), now) {
					s.broadcastMatch(ctx, x.id) // boards that missed the moment refresh
					s.signal(MatchSignal{MatchID: x.id, Half: x.hIdx, Kind: SignalRedNow})
				}
			case in >= at-signalLead && in < at:
				if s.sig.once(key(SignalRedSoon), now) {
					s.signal(MatchSignal{MatchID: x.id, Half: x.hIdx, Kind: SignalRedSoon})
				}
			}
		}
	}
}

func (s *Server) signal(sig MatchSignal) {
	if s.OnSignal != nil {
		go s.OnSignal(sig)
	}
}

// ---------- big screen ----------

// publicBoard lists the matches of the day for the stadium screen: from 05:00
// Tashkent time to 05:00 the next day, plus any match still being played.
// ?venue= narrows the list to one stadium (part of the venue text).
func (s *Server) publicBoard(w http.ResponseWriter, r *http.Request) {
	venue := r.URL.Query().Get("venue")
	s.respondQuery(w, r, `WITH day AS (
			SELECT (date_trunc('day', (now() AT TIME ZONE 'Asia/Tashkent') - interval '5 hours') + interval '5 hours') AT TIME ZONE 'Asia/Tashkent' AS start)
		SELECT json_build_object('server_time', now(), 'matches', coalesce((SELECT json_agg(x ORDER BY x.kickoff_at NULLS LAST, x.id) FROM (`+matchSelect+`, day
			WHERE m.published AND m.status <> 'cancelled' AND ($1 = '' OR m.venue ILIKE '%' || $1 || '%')
			  AND ((m.kickoff_at >= day.start AND m.kickoff_at < day.start + interval '1 day') OR m.status IN ('live','halftime'))) x), '[]'))`, venue)
}
