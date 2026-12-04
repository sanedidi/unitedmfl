"use client";
import { useEffect, useMemo, useRef, useState } from "react";
import type { Match, MatchCard, MatchDetail, MatchEvent, TeamRef } from "@/lib/types";

/**
 * /tablo?demo=1 — every screen of the board in one loop on a made-up match
 * (&t=<seconds> starts it at that moment):
 * nothing is read from or written to a real match. → / Space skips to the next
 * step, ← goes back.
 */

type Step = {
  at: number; // seconds from the start of the loop
  label: string;
  kind: "pre" | "live" | "ft";
  // the match at this step; `start` is the wall time the step began
  build: (base: Match, start: number) => Partial<Match>;
  goals?: number; // how many of the demo goals are already scored
  cards?: boolean; // the cards are chosen
  used?: boolean; // the home card is used
  mp?: number; // media penalty kicks taken (of MP_KICKS)
};

const H = 20; // half, minutes
const run = (sec: number) => (start: number) => ({ clock_started_at: new Date(start - sec * 1000).toISOString(), clock_offset_sec: 0 });

const STEPS: Step[] = [
  { at: 0, label: "O‘yin oldidan", kind: "pre", build: (_, s) => ({ status: "scheduled", period: "", kickoff_at: new Date(s + 9 * 60e3 + 30e3).toISOString() }) },
  { at: 8, label: "1-taym · Secret card yaqinlashmoqda", kind: "live", build: (_, s) => ({ period: "1H", ...run(6 * 60 + 35)(s) }) },
  { at: 33, label: "07:00 · taymer to‘xtadi", kind: "live", build: () => ({ period: "1H", clock_started_at: null, clock_offset_sec: 420, sc_stage: "pick", sc_half: 1 }) },
  { at: 37, label: "Kartalar tanlandi", kind: "live", cards: true, build: () => ({ period: "1H", clock_started_at: null, clock_offset_sec: 420, sc_stage: "pick", sc_half: 1 }) },
  { at: 40, label: "Kartalar ekranda", kind: "live", cards: true, build: (_, s) => ({ period: "1H", clock_started_at: null, clock_offset_sec: 420, sc_stage: "show", sc_half: 1, sc_show_at: new Date(s).toISOString() }) },
  { at: 72, label: "O‘yin davom etmoqda", kind: "live", cards: true, build: (_, s) => ({ period: "1H", sc_half: 1, ...run(7 * 60)(s) }) },
  { at: 76, label: "Media persona goli ×2", kind: "live", cards: true, goals: 1, build: (_, s) => ({ period: "1H", sc_half: 1, ...run(7 * 60 + 4)(s) }) },
  { at: 88, label: "Power ball yaqinlashmoqda", kind: "live", cards: true, used: true, goals: 1, build: (_, s) => ({ period: "1H", sc_half: 1, ...run(16 * 60 + 42)(s) }) },
  { at: 116, label: "Power ball + media persona · GOL ×3", kind: "live", cards: true, used: true, goals: 2, build: (_, s) => ({ period: "1H", sc_half: 1, ...run(17 * 60 + 10)(s) }) },
  { at: 130, label: "Tanaffus", kind: "live", cards: true, used: true, goals: 2, build: () => ({ status: "halftime", period: "HT", clock_started_at: null, clock_offset_sec: H * 60, sc_half: 1 }) },
  { at: 134, label: "Media penalti boshlandi", kind: "live", cards: true, used: true, goals: 2, mp: 0, build: ht("on") },
  { at: 138, label: "Media penalti · 1-zarba", kind: "live", cards: true, used: true, goals: 2, mp: 1, build: ht("on") },
  { at: 141, label: "Media penalti · 2-zarba", kind: "live", cards: true, used: true, goals: 2, mp: 2, build: ht("on") },
  { at: 144, label: "Media penalti · 3-zarba", kind: "live", cards: true, used: true, goals: 2, mp: 3, build: ht("on") },
  { at: 147, label: "Media penalti · g‘olib +1 gol", kind: "live", cards: true, used: true, goals: 2, mp: 4, build: ht("done") },
  { at: 163, label: "Tanaffus · media penalti natijasi", kind: "live", cards: true, used: true, goals: 2, mp: 4, build: (b, s) => ({ ...ht("done")(b, s), mp_done_at: new Date(s - 60e3).toISOString() }) },
  { at: 168, label: "Yakunlandi", kind: "ft", cards: true, used: true, goals: 2, mp: 4, build: () => ({ status: "finished", period: "FT", clock_started_at: null, clock_offset_sec: 2 * H * 60, sc_half: 2, mp_stage: "done", mp_winner: "home" }) },
];
const LOOP = 178;
// the media penalty kicks of the demo: 2:0 after two kicks each — decided, home +1
const MP_KICKS: { side: "home" | "away"; scored: boolean }[] = [
  { side: "home", scored: true }, { side: "away", scored: false }, { side: "home", scored: true }, { side: "away", scored: false },
];
function ht(stage: "on" | "done") {
  return (_: Match, s: number): Partial<Match> => ({
    status: "halftime", period: "HT", clock_started_at: null, clock_offset_sec: H * 60, sc_half: 1,
    mp_stage: stage, mp_winner: stage === "done" ? "home" : "", mp_done_at: stage === "done" ? new Date(s).toISOString() : null,
  });
}
const stepAt = (t: number) => {
  let i = 0;
  while (i + 1 < STEPS.length && STEPS[i + 1].at <= t) i++;
  return i;
};

const FALLBACK: TeamRef[] = [
  { id: 1, name: "Sherdor", slug: "sherdor", short_name: "SH", colors: ["#1F6FEB"] },
  { id: 2, name: "Galaxy", slug: "galaxy", short_name: "GX", colors: ["#D7263D"] },
];

export type DemoFrame = { d: MatchDetail; kind: Step["kind"]; label: string };

export function useDemo(now: number): DemoFrame {
  const [teams, setTeams] = useState<TeamRef[]>(FALLBACK);
  const [players, setPlayers] = useState<[string, string]>(["Jasur Karimov", "Bobur Aliyev"]);
  // ?demo=1&t=134 starts the loop at that second (here: the media penalty)
  const origin = useRef(Date.now() - (typeof window === "undefined" ? 0 : Number(new URLSearchParams(window.location.search).get("t")) || 0) * 1000);

  // the league's real teams look better than made-up ones
  useEffect(() => {
    fetch("/api/v1/teams", { cache: "no-store" })
      .then((r) => (r.ok ? r.json() : null))
      .then(async (list: TeamRef[] | null) => {
        if (!list || list.length < 2) return;
        const pick = [...list].sort((a, b) => Number(!!b.crest_url) - Number(!!a.crest_url)).slice(0, 2);
        setTeams(pick);
        const name = async (t: TeamRef) => {
          const r = await fetch(`/api/v1/players?team=${encodeURIComponent(t.slug)}&limit=1`).catch(() => null);
          const p = r && r.ok ? ((await r.json()) as { full_name?: string }[]) : [];
          return p?.[0]?.full_name || "";
        };
        const [a, b] = await Promise.all(pick.map(name));
        setPlayers((x) => [a || x[0], b || x[1]]);
      })
      .catch(() => {});
  }, []);

  // → / Space: the next step, ←: the previous one
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      const t = (((Date.now() - origin.current) / 1000) % LOOP + LOOP) % LOOP;
      const i = stepAt(t);
      let to: number | null = null;
      if (e.key === "ArrowRight" || e.key === " ") to = i + 1 < STEPS.length ? STEPS[i + 1].at : LOOP;
      if (e.key === "ArrowLeft") to = STEPS[Math.max(0, t - STEPS[i].at < 2 ? i - 1 : i)].at;
      if (to == null) return;
      e.preventDefault();
      origin.current = Date.now() - to * 1000;
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, []);

  const t = (((now - origin.current) / 1000) % LOOP + LOOP) % LOOP;
  const i = stepAt(t);
  const step = STEPS[i];
  const loopStart = now - t * 1000;
  const start = loopStart + step.at * 1000;
  // a step must keep its start between renders (the videos are keyed by it)
  const stable = Math.round(start / 1000) * 1000;

  return useMemo(() => {
    const [home, away] = teams;
    const goals = step.goals || 0;
    const events: MatchEvent[] = [
      ev(1, "home", "goal", 3, players[0]),
      ev(2, "away", "yellow", 5, players[1]),
      ...(goals >= 1 ? [{ ...ev(3, "home", "goal", 8, players[0]), value: 2, media: true }] : []), // a media person
      ...(goals >= 2 ? [{ ...ev(4, "away", "goal", 18, players[1]), value: 3, media: true }] : []), // a media person, power ball
    ];
    const cards: MatchCard[] = step.cards
      ? [
          { half: 1, side: "home", card: "freeze", used: !!step.used },
          { half: 1, side: "away", card: "blank", used: false },
        ]
      : [];
    const base: Match = {
      id: -1, season_id: null, round: "DEMO", kickoff_at: new Date(stable - 8 * 60e3).toISOString(), venue: "Jar stadioni", ticket_url: "",
      status: "live", period: "1H", clock_started_at: null, clock_offset_sec: 0,
      home_score: 1 + (goals >= 1 ? 2 : 0) + ((step.mp || 0) >= MP_KICKS.length ? 1 : 0), away_score: goals >= 2 ? 3 : 0,
      home_ht: null, away_ht: null, home_et: null, away_et: null, home_pen: null, away_pen: null, attendance: null,
      banner_url: "", video_url: "", show_in_hero: false, stage: { id: 0, name: "Guruh bosqichi", kind: "group" } as Match["stage"],
      home, away, half_minutes: H, card_minute: 7, red_ball_minutes: 3, sc_stage: "", sc_half: 0, sc_show_at: null, red_ball_ack_half: 0,
    };
    const m: Match = { ...base, ...step.build(base, stable) };
    if (step.kind === "pre") Object.assign(m, { home_score: null, away_score: null });
    const media_penalties = MP_KICKS.slice(0, step.mp || 0).map((k, n) => ({ id: n + 1, ...k }));
    const d = { match: m, events: step.kind === "pre" ? [] : events, cards, media_penalties, lineups: [], officials: [], videos: [], news: [], protocol_pdf: null, server_time: new Date(now).toISOString() } as MatchDetail;
    return { d, kind: step.kind, label: step.label };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [teams, players, i, stable]);
}

function ev(id: number, side: "home" | "away", type: string, minute: number, player: string): MatchEvent {
  return { id, side, type, minute, extra_minute: 0, player_id: null, player_name: player, related_player_id: null, related_player_name: "", note: "", value: 1 };
}
