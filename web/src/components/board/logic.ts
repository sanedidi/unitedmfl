import { halfStartSec } from "@/lib/format";
import type { Match, MatchCard, MatchDetail, MatchEvent, SecretCard } from "@/lib/types";

/** What the big screen shows. Pure functions: easy to reason about and to test. */

export const CARD_LABEL: Record<SecretCard, string> = {
  plus: "+1 O‘yinchi",
  freeze: "O‘yinchini muzlatish",
  penalty: "Penalti",
  blank: "Bo‘sh karta",
};

export const CARD_VIDEO = (c: SecretCard) => `/tablo/card-${c}.mp4`;
export const CARD_POSTER = (c: SecretCard) => `/tablo/card-${c}.jpg`;

/** «soon» banners start this many seconds before the moment; the full-screen countdown — 5 s. */
export const BANNER_LEAD = 20;
export const COUNTDOWN_LEAD = 5;
/** the red «POWER BALL!» screen lasts this long */
export const RED_FLASH = 6;
/** after this many seconds since «Ekranga chiqarish» the videos are over on every screen */
export const SHOW_WINDOW = 30;

export const halfLen = (m: Pick<Match, "half_minutes">) => m.half_minutes || 45;
export const halfNo = (m: Pick<Match, "period">) => (m.period === "" || m.period === "1H" || m.period === "HT" ? 1 : 2);
export const inPlay = (m: Pick<Match, "status" | "period">) => m.status === "live" && (m.period === "1H" || m.period === "2H");

/** Match time in seconds (cumulative: the second half of 20-minute halves runs 20:00…40:00). */
export function clockSec(m: Pick<Match, "clock_started_at" | "clock_offset_sec">, now: number) {
  if (!m.clock_started_at) return m.clock_offset_sec;
  return m.clock_offset_sec + Math.max(0, (now - new Date(m.clock_started_at).getTime()) / 1000);
}

/** the clock as the board shows it: each short half from 00:00 (see perHalf) */
export function shownSec(m: Pick<Match, "clock_started_at" | "clock_offset_sec" | "period" | "half_minutes">, now: number) {
  return Math.max(0, clockSec(m, now) - halfStartSec(m));
}

export const mmss = (sec: number) => {
  const s = Math.max(0, Math.floor(sec));
  return `${String(Math.floor(s / 60)).padStart(2, "0")}:${String(s % 60).padStart(2, "0")}`;
};

/** Seconds into the current half. */
export function inHalf(m: Match, now: number) {
  return clockSec(m, now) - (halfNo(m) - 1) * halfLen(m) * 60;
}

export type LivePhase =
  | { kind: "play" }
  | { kind: "card-soon"; left: number }
  | { kind: "card-count"; left: number }
  | { kind: "card-pick" }
  | { kind: "card-show" }
  | { kind: "red-soon"; left: number }
  | { kind: "red-flash" }
  | { kind: "red" };

/** The phase of a match being played: Secret card break, red ball, or normal play. */
export function livePhase(m: Match, now: number): LivePhase {
  if (m.sc_stage === "pick") return { kind: "card-pick" };
  if (m.sc_stage === "show") return { kind: "card-show" };
  if (!inPlay(m)) return { kind: "play" };
  const t = inHalf(m, now);
  const half = halfLen(m) * 60;
  const card = (m.card_minute || 0) * 60;
  if (card > 0 && (m.sc_half || 0) < halfNo(m) && m.clock_started_at) {
    if (t >= card - COUNTDOWN_LEAD && t < card) return { kind: "card-count", left: Math.ceil(card - t) };
    if (t >= card - BANNER_LEAD && t < card) return { kind: "card-soon", left: card - t };
  }
  const red = m.red_ball_minutes || 0;
  if (red > 0 && red < halfLen(m)) {
    const start = half - red * 60;
    if (t >= start - BANNER_LEAD && t < start) return { kind: "red-soon", left: start - t };
    if (t >= start && t < start + RED_FLASH) return { kind: "red-flash" };
    if (t >= start) return { kind: "red" };
  }
  return { kind: "play" };
}

export const cardOf = (d: Pick<MatchDetail, "cards">, half: number, side: "home" | "away"): MatchCard | undefined =>
  (d.cards || []).find((c) => c.half === half && c.side === side);

const GOALS = ["goal", "penalty_goal", "own_goal"];
export const isGoal = (e: MatchEvent) => GOALS.includes(e.type);
/** the side that gets the goal (an own goal counts for the other team) */
export const goalSide = (e: MatchEvent): "home" | "away" => (e.type === "own_goal" ? (e.side === "home" ? "away" : "home") : e.side);

export const SHOWN_EVENTS = ["goal", "penalty_goal", "own_goal", "yellow", "second_yellow", "red"];

export type BoardMode =
  | { kind: "live"; id: number }
  | { kind: "pre"; id: number }
  | { kind: "ft"; id: number }
  | { kind: "day" }
  | { kind: "idle" };

/**
 * Which match the stadium screen follows: the one being played; else the next
 * one from 30 minutes before kickoff; else the last result for 90 minutes after
 * its kickoff (until the next match comes close); else the schedule of the day.
 */
export function boardMode(list: Match[], now: number): BoardMode {
  // a running Bullitality (before the kick-off) is shown like a live match
  const live = list.find((m) => m.status === "live" || m.status === "halftime" || m.bp_stage === "on");
  if (live) return { kind: "live", id: live.id };
  const at = (m: Match) => (m.kickoff_at ? new Date(m.kickoff_at).getTime() : Infinity);
  const next = list.filter((m) => m.status === "scheduled" && at(m) > now - 2 * 3600e3).sort((a, b) => at(a) - at(b))[0];
  if (next && at(next) - now <= 30 * 60e3) return { kind: "pre", id: next.id };
  const done = list.filter((m) => m.status === "finished").sort((a, b) => at(b) - at(a))[0];
  if (done && now - at(done) < 90 * 60e3) return { kind: "ft", id: done.id };
  if (list.length) return { kind: "day" };
  return { kind: "idle" };
}

// The card videos are loaded into memory when the board opens: at the card
// break they play at once and never wait for the network (the stadium link
// can be slow). Until a video is in memory the board plays it from the server.
const loaded: Partial<Record<SecretCard, string>> = {};
let preloading = false;
export function preloadCardVideos() {
  if (preloading || typeof window === "undefined") return;
  preloading = true;
  (async () => {
    for (const c of Object.keys(CARD_LABEL) as SecretCard[]) {
      if (loaded[c]) continue;
      try {
        const r = await fetch(CARD_VIDEO(c));
        if (r.ok) loaded[c] = URL.createObjectURL(await r.blob());
      } catch {
        /* the next attempt is in a minute */
      }
    }
    preloading = false;
    if (Object.keys(loaded).length < Object.keys(CARD_LABEL).length) setTimeout(preloadCardVideos, 60_000);
  })();
}
export const cardVideoSrc = (c: SecretCard) => loaded[c] || CARD_VIDEO(c);
