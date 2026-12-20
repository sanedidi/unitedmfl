"use client";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { eventMinute, initials, perHalf, teamColor } from "@/lib/format";
import { useT } from "@/lib/i18n";
import { useDemo } from "./Demo";
import type { Match, MatchDetail, MatchEvent, Partner, SecretCard, TeamRef } from "@/lib/types";
import {
  boardMode, CARD_LABEL, CARD_POSTER, cardOf, cardVideoSrc, preloadCardVideos, shownSec, goalSide, halfNo, inPlay, isGoal, livePhase, mmss,
  SHOWN_EVENTS, SHOW_WINDOW, type BoardMode,
} from "./logic";

/**
 * Stadium big screen, drawn on a fixed 1920×1080 stage that is scaled to the
 * monitor. Follows the match of the day (see boardMode) over the live SSE
 * stream; Secret cards and the red ball come from the match clock and the
 * Live-pult (see logic.ts).
 */

type BoardData = { server_time: string; matches: Match[] };

const TZ = "Asia/Tashkent";
const fmtHM = (iso: string | number) => new Intl.DateTimeFormat("ru-RU", { timeZone: TZ, hour: "2-digit", minute: "2-digit" }).format(new Date(iso));

const FALLBACK_SPONSORS = [
  { id: -1, name: "Click", logo_url: "/tablo/sponsor-click.png" },
  { id: -2, name: "Wildberries", logo_url: "/tablo/sponsor-wildberries.png" },
  { id: -3, name: "Kontent markazi", logo_url: "/tablo/sponsor-partner-mark.png" },
];

export function Scoreboard({ venue, matchId, sound, demo }: { venue: string; matchId: number; sound: boolean; demo?: boolean }) {
  // everything here runs on the clock: drawn in the browser only (no SSR mismatch)
  const [ready, setReady] = useState(false);
  useEffect(() => {
    setReady(true);
    preloadCardVideos();
  }, []);
  useRemoteReload();
  if (!ready) return <div className="tb-root" />;
  return demo ? <DemoBoard sound={sound} /> : <LiveBoard venue={venue} matchId={matchId} sound={sound} />;
}

/** Reloads the page when the operator asks for it in the Live-pult bot. */
function useRemoteReload() {
  useEffect(() => {
    let seen = -1; // the stamp at the start; a newer one means «reload»
    let stop = false;
    let t: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const r = await fetch("/api/v1/board/reload", { cache: "no-store", signal: AbortSignal.timeout(8000) });
        if (r.ok) {
          const { reload } = (await r.json()) as { reload: number };
          if (seen < 0) seen = reload;
          else if (reload > seen) {
            // only when the page itself answers: a reload into an error page
            // would leave the monitor dead until someone walks up to it
            const page = await fetch(window.location.href, { cache: "no-store", signal: AbortSignal.timeout(8000) });
            if (page.ok && !stop) {
              window.location.reload();
              return;
            }
          }
        }
      } catch {
        /* offline: the next poll retries */
      }
      if (!stop) t = setTimeout(poll, 3000);
    };
    poll();
    return () => {
      stop = true;
      clearTimeout(t);
    };
  }, []);
}

/** /tablo?demo=1: every screen on a made-up match (see Demo.tsx). */
function DemoBoard({ sound }: { sound: boolean }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 250);
    return () => clearInterval(t);
  }, []);
  const f = useDemo(now);
  let screen: React.ReactNode;
  if (f.kind === "pre") screen = <PreScreen m={f.d.match} now={now} today={[]} />;
  else if (f.kind === "ft") screen = <FullTimeScreen d={f.d} today={[]} now={now} />;
  else screen = <LiveScreen d={f.d} now={now} sound={sound} />;
  return (
    <Stage>
      {screen}
      <Sponsors list={FALLBACK_SPONSORS} />
      <div className="tb-demo">DEMO · {f.label}<small>→ keyingi · ← oldingi</small></div>
    </Stage>
  );
}

function LiveBoard({ venue, matchId, sound }: { venue: string; matchId: number; sound: boolean }) {
  const [board, setBoard] = useState<BoardData | null>(null);
  const [detail, setDetail] = useState<MatchDetail | null>(null);
  const [sponsors, setSponsors] = useState<{ id: number; name: string; logo_url: string }[]>(FALLBACK_SPONSORS);
  const [now, setNow] = useState(() => Date.now());
  const skew = useRef(0); // server clock − our clock

  // the matches of the day, every 30 s
  const loadBoard = useCallback(async () => {
    try {
      const r = await fetch(`/api/v1/board${venue ? `?venue=${encodeURIComponent(venue)}` : ""}`, { cache: "no-store" });
      if (!r.ok) return;
      const b = (await r.json()) as BoardData;
      skew.current = new Date(b.server_time).getTime() - Date.now();
      setBoard(b);
    } catch {
      /* keep the last state; the next poll retries */
    }
  }, [venue]);
  useEffect(() => {
    loadBoard();
    const t = setInterval(loadBoard, 30_000);
    return () => clearInterval(t);
  }, [loadBoard]);

  // partners from the admin («Hamkorlar»); the logos sent with the design otherwise
  useEffect(() => {
    fetch("/api/v1/partners", { cache: "no-store" })
      .then((r) => (r.ok ? r.json() : null))
      .then((d: { items?: Partner[] } | null) => {
        const list = (d?.items || []).filter((p) => p.logo_url).slice(0, 6);
        if (list.length) setSponsors(list);
      })
      .catch(() => {});
  }, []);

  // ticking clock (4× a second: the countdowns show whole seconds)
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 250);
    return () => clearInterval(t);
  }, []);
  const serverNow = now + skew.current;

  const mode: BoardMode = useMemo(() => {
    if (matchId) {
      const m = board?.matches.find((x) => x.id === matchId) || detail?.match;
      if (m && (m.status === "live" || m.status === "halftime" || m.bp_stage === "on")) return { kind: "live", id: matchId };
      if (m && m.status === "finished") return { kind: "ft", id: matchId };
      return { kind: "pre", id: matchId };
    }
    return board ? boardMode(board.matches, serverNow) : { kind: "idle" };
    // re-evaluated with every board poll and every minute is enough
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [board, matchId, detail?.match.status, Math.floor(serverNow / 60_000)]);
  const followId = mode.kind === "live" || mode.kind === "pre" || mode.kind === "ft" ? mode.id : 0;

  // live stream of the followed match: the first frame is the full snapshot
  useEffect(() => {
    if (!followId) {
      setDetail(null);
      return;
    }
    const es = new EventSource(`/api/v1/live/${followId}`);
    es.addEventListener("match", (ev) => {
      try {
        const d = JSON.parse((ev as MessageEvent).data) as MatchDetail;
        if (d.server_time) skew.current = new Date(d.server_time).getTime() - Date.now();
        setDetail(d);
        // a match that just started or ended: the list follows at once
        setBoard((b) => (b ? { ...b, matches: b.matches.map((x) => (x.id === d.match.id ? d.match : x)) } : b));
      } catch {
        /* ignore a broken frame */
      }
    });
    return () => es.close();
  }, [followId]);

  const d = detail && detail.match.id === followId ? detail : null;
  const today = board?.matches || [];

  let screen: React.ReactNode;
  if (d && (mode.kind === "live" || seriesNow(d, serverNow))) screen = <LiveScreen d={d} now={serverNow} sound={sound} />;
  else if (d && mode.kind === "pre") screen = <PreScreen m={d.match} now={serverNow} today={today} />;
  else if (d && mode.kind === "ft") screen = <FullTimeScreen d={d} today={today} now={serverNow} />;
  else if (today.length) screen = <DayScreen today={today} now={serverNow} />;
  else screen = <IdleScreen />;

  return (
    <Stage>
      {screen}
      <Sponsors list={sponsors} />
    </Stage>
  );
}

/** A 1920×1080 stage scaled to fit the window. */
function Stage({ children }: { children: React.ReactNode }) {
  const [scale, setScale] = useState(1);
  useLayoutEffect(() => {
    const fit = () => setScale(Math.min(window.innerWidth / 1920, window.innerHeight / 1080));
    fit();
    window.addEventListener("resize", fit);
    document.documentElement.classList.add("tb-on");
    return () => {
      window.removeEventListener("resize", fit);
      document.documentElement.classList.remove("tb-on");
    };
  }, []);
  return (
    <div className="tb-root">
      <div className="tb-stage" style={{ transform: `translate(-50%, -50%) scale(${scale})` }}>{children}</div>
    </div>
  );
}

// ---------- pieces ----------

/**
 * Some uploaded crests are drawn off-centre on a plain background (e.g. the
 * emblem sits top-left with an empty black corner). Find the drawing on the
 * picture and redraw it in the middle of a square on the same background, so
 * the circle shows it centred. Crests that are already centred stay as they are.
 */
type CrestFit = { src: string; bg: string } | null;
const crestFits = new Map<string, CrestFit | Promise<CrestFit>>();

function fitCrest(url: string): Promise<CrestFit> {
  return new Promise((resolve) => {
    const img = new Image();
    img.crossOrigin = "anonymous";
    img.onerror = () => resolve(null);
    img.onload = () => {
      try {
        const W = img.naturalWidth, H = img.naturalHeight;
        if (!W || !H) return resolve(null);
        const k = Math.min(1, 160 / Math.max(W, H));
        const w = Math.max(1, Math.round(W * k)), h = Math.max(1, Math.round(H * k));
        const c = document.createElement("canvas");
        c.width = w; c.height = h;
        const ctx = c.getContext("2d", { willReadFrequently: true });
        if (!ctx) return resolve(null);
        ctx.drawImage(img, 0, 0, w, h);
        const d = ctx.getImageData(0, 0, w, h).data;
        const px = (x: number, y: number) => { const i = (y * w + x) * 4; return [d[i], d[i + 1], d[i + 2], d[i + 3]]; };
        // the background: the corner most of the four corners agree on
        const corners = [px(0, 0), px(w - 1, 0), px(0, h - 1), px(w - 1, h - 1)];
        const dist = (a: number[], b: number[]) => Math.abs(a[0] - b[0]) + Math.abs(a[1] - b[1]) + Math.abs(a[2] - b[2]) + Math.abs(a[3] - b[3]);
        const bgc = corners.map((a) => ({ a, n: corners.filter((b) => dist(a, b) < 60).length })).sort((x, y) => y.n - x.n)[0].a;
        const clear = bgc[3] < 24;
        let x0 = w, y0 = h, x1 = -1, y1 = -1;
        for (let y = 0; y < h; y++)
          for (let x = 0; x < w; x++) {
            const p = px(x, y);
            if (clear ? p[3] < 24 : dist(p, bgc) < 60) continue;
            if (x < x0) x0 = x; if (x > x1) x1 = x; if (y < y0) y0 = y; if (y > y1) y1 = y;
          }
        if (x1 < 0) return resolve(null);
        const bw = x1 - x0 + 1, bh = y1 - y0 + 1;
        const cx = (x0 + x1 + 1) / 2 / w, cy = (y0 + y1 + 1) / 2 / h;
        const small = Math.max(bw / w, bh / h) < 0.8;
        if (Math.abs(cx - 0.5) < 0.03 && Math.abs(cy - 0.5) < 0.03 && !small) return resolve(null); // already centred
        // redraw: the drawing in the middle, its larger side 92% of the square
        const S = 512, side = Math.max(bw, bh) / k, scale = (S * 0.92) / side;
        const out = document.createElement("canvas");
        out.width = S; out.height = S;
        const o = out.getContext("2d");
        if (!o) return resolve(null);
        const bg = clear ? "#fff" : `rgb(${bgc[0]}, ${bgc[1]}, ${bgc[2]})`;
        if (!clear) { o.fillStyle = bg; o.fillRect(0, 0, S, S); }
        o.drawImage(img, x0 / k, y0 / k, bw / k, bh / k, (S - (bw / k) * scale) / 2, (S - (bh / k) * scale) / 2, (bw / k) * scale, (bh / k) * scale);
        resolve({ src: out.toDataURL("image/png"), bg });
      } catch {
        resolve(null); // e.g. a crest from another site without CORS: shown as is
      }
    };
    img.src = url;
  });
}

function useCrestFit(url: string | undefined): CrestFit {
  const cached = url ? crestFits.get(url) : undefined;
  const [fit, setFit] = useState<CrestFit>(cached && !(cached instanceof Promise) ? cached : null);
  useEffect(() => {
    if (!url) return setFit(null);
    let alive = true;
    let p = crestFits.get(url);
    if (!p) {
      p = fitCrest(url).then((r) => { crestFits.set(url, r); return r; });
      crestFits.set(url, p);
    }
    Promise.resolve(p).then((r) => { if (alive) setFit(r); });
    return () => { alive = false; };
  }, [url]);
  return fit;
}

function TeamCrest({ team, size }: { team: TeamRef | null; size: number }) {
  const fit = useCrestFit(team?.crest_url || undefined);
  if (!team) return <span className="tb-crest" style={{ width: size, height: size, fontSize: size * 0.32, background: "#363B44" }}>?</span>;
  if (team.crest_url)
    return (
      <span className="tb-crest tb-crest-img" style={{ width: size, height: size, ...(fit ? { background: fit.bg } : null) }}>
        <img src={fit?.src || team.crest_url} alt="" />
      </span>
    );
  return (
    <span className="tb-crest" style={{ width: size, height: size, fontSize: size * 0.37, background: teamColor(team) }}>
      {initials(team.name, team.short_name)}
    </span>
  );
}

function stageLine(m: Match) {
  return [m.stage?.name, m.round].filter(Boolean).join("  ·  ");
}

function TopBar({ m, badge, badgeKind = "live" }: { m?: Match | null; badge?: string; badgeKind?: "live" | "upcoming" | "done" | "plain" }) {
  const tx = useT();
  const [clock, setClock] = useState("");
  useEffect(() => {
    const f = () => setClock(fmtHM(Date.now()));
    f();
    const t = setInterval(f, 5000);
    return () => clearInterval(t);
  }, []);
  return (
    <>
      <div className="tb-top">
        <div className="tb-brand">
          <img src="/tablo/league-emblem.png" alt="" />
          <span>United MFL</span>
        </div>
        <div className="tb-stage-line">{m ? stageLine(m) : tx("O‘yin kuni")}</div>
        <div className="tb-top-right">
          {badge && <span className={`tb-badge tb-badge-${badgeKind}`}>{badgeKind === "live" && <i />}{badge}</span>}
          <span className="tb-clock">{clock}</span>
        </div>
      </div>
      <div className="tb-hairline" />
    </>
  );
}

function Sponsors({ list }: { list: { id: number; name: string; logo_url: string }[] }) {
  const tx = useT();
  return (
    <div className="tb-sponsors">
      <span className="tb-sponsors-label">{tx("HAMKORLAR")}</span>
      <span className="tb-sponsors-div" />
      {list.map((p) => (
        <span key={p.id} className="tb-sponsor">
          <img src={p.logo_url} alt={p.name} />
        </span>
      ))}
    </div>
  );
}

function TeamCol({ team, meta, chip }: { team: TeamRef | null; meta?: string; chip?: React.ReactNode }) {
  const tx = useT();
  return (
    <div className="tb-team">
      <TeamCrest team={team} size={280} />
      <div className="tb-team-name" style={(team?.name?.length || 0) > 16 ? { fontSize: 52, whiteSpace: "normal", lineHeight: 1.05 } : (team?.name?.length || 0) > 12 ? { fontSize: 60 } : undefined}>
        {team?.name || tx("Aniqlanmagan")}
      </div>
      {meta && <div className="tb-team-meta">{meta}</div>}
      {chip}
    </div>
  );
}

function CardChip({ card, used }: { card: SecretCard; used: boolean }) {
  const tx = useT();
  return (
    <div className={`tb-chip${used ? " used" : ""}`}>
      <img src={CARD_POSTER(card)} alt="" />
      <div>
        <div className="tb-chip-k">SECRET CARD</div>
        <div className="tb-chip-v">{tx(CARD_LABEL[card])}{used ? tx(" · ishlatildi") : ""}</div>
      </div>
    </div>
  );
}

function EventIcon({ e }: { e: MatchEvent }) {
  if (e.type === "yellow") return <span className="tb-card-y" />;
  if (e.type === "red" || e.type === "second_yellow") return <span className="tb-card-r" />;
  return <span className={`tb-ball${e.type === "own_goal" ? " og" : ""}`} />;
}

const minuteOf = (m: Match, e: MatchEvent) => eventMinute(m, e);

function Events({ d }: { d: MatchDetail }) {
  const tx = useT();
  const list = d.events.filter((e) => SHOWN_EVENTS.includes(e.type));
  // the Bullitality and media penalty points come as goals with no minute
  const bonus = (s: "home" | "away") =>
    [d.match.bp_winner === s ? "Bullitality" : "", d.match.mp_winner === s ? tx("Media penalti") : ""].filter(Boolean).map((label, i) => (
      <div key={`b${i}`} className={`tb-ev${s === "away" ? " rev" : ""}`}>
        <span className="tb-ball" />
        <span className="tb-ev-p">{label}</span>
        <span className="tb-ev-x">+1</span>
      </div>
    ));
  // at most 3 lines a side (the series points, then the latest events); 4 with both points
  const side = (s: "home" | "away") =>
    list.filter((e) => (isGoal(e) ? goalSide(e) : e.side) === s).slice(-Math.max(1, 3 - bonus(s).length));
  const row = (e: MatchEvent, s: "home" | "away") => {
    const note = e.type === "penalty_goal" ? tx("(P)") : e.type === "own_goal" ? tx("(AG)") : "";
    const parts = [
      <EventIcon key="i" e={e} />,
      <span key="p" className="tb-ev-p">{e.player_name || "—"}</span>,
      note ? <span key="n" className="tb-ev-n">{note}</span> : null,
      e.media ? <span key="md" className="tb-ev-media">MEDIA</span> : null,
      (e.value || 1) > 1 ? <span key="x" className="tb-ev-x">×{e.value}</span> : null,
      <span key="m" className="tb-ev-m">{minuteOf(d.match, e)}</span>,
    ];
    return <div key={e.id} className="tb-ev">{s === "home" ? parts : parts.reverse()}</div>;
  };
  return (
    <div className="tb-events">
      <div className="tb-events-col">{bonus("home")}{side("home").map((e) => row(e, "home"))}</div>
      <div className="tb-events-col right">{bonus("away")}{side("away").map((e) => row(e, "away"))}</div>
    </div>
  );
}

function Score({ m }: { m: Match }) {
  return <div className="tb-score">{m.home_score ?? 0} : {m.away_score ?? 0}</div>;
}

// ---------- live ----------

type GoalShow = { id: number; side: "home" | "away"; player: string; minute: string; note: string; x: number; media: boolean };

function LiveScreen({ d, now, sound }: { d: MatchDetail; now: number; sound: boolean }) {
  const tx = useT();
  const m = d.match;
  const phase = livePhase(m, now);
  const half = halfNo(m);

  // a goal that arrives over the stream gets the full screen for 8 seconds
  const seen = useRef<Set<number> | null>(null);
  const [goals, setGoals] = useState<GoalShow[]>([]);
  useEffect(() => {
    const goalsNow = d.events.filter(isGoal);
    if (seen.current === null) { // the first snapshot: goals already scored are not news
      seen.current = new Set(goalsNow.map((e) => e.id));
      return;
    }
    const fresh = goalsNow.filter((e) => !seen.current!.has(e.id));
    fresh.forEach((e) => seen.current!.add(e.id));
    if (fresh.length) {
      setGoals((q) => [
        ...q,
        ...fresh.map((e) => ({
          id: e.id, side: goalSide(e), player: e.player_name, minute: minuteOf(m, e), x: e.value || 1, media: !!e.media,
          note: e.type === "penalty_goal" ? "(P)" : e.type === "own_goal" ? "(AG)" : "",
        })),
      ]);
    }
  }, [d.events]);
  // the queue: each goal 8 s
  const goal = goals[0];
  useEffect(() => {
    if (!goal) return;
    const t = setTimeout(() => setGoals((q) => q.slice(1)), 8500);
    return () => clearTimeout(t);
  }, [goal]);

  if (goal) return <GoalScreen m={m} g={goal} />;

  const series = seriesNow(d, now);
  if (series) return series.result ? <SeriesResult d={d} kind={series.kind} /> : <SeriesScreen d={d} kind={series.kind} />;
  if (m.status === "scheduled") return <PreScreen m={m} now={now} today={[]} />;

  if (m.period === "HT") {
    return (
      <div className="tb-screen">
        <TopBar m={m} badge={tx("TANAFFUS")} badgeKind="plain" />
        <Main
          m={m}
          d={d}
          center={
            <>
              <span className="tb-pill dark">{tx("TANAFFUS")}</span>
              <Score m={m} />
              {m.mp_stage === "done" && <div className="tb-mp-note">{mpNote(m, tx)}</div>}
            </>
          }
        />
        <Events d={d} />
      </div>
    );
  }

  if (phase.kind === "card-show") return <CardsShow d={d} half={m.sc_half || half} now={now} sound={sound} />;

  if (phase.kind === "card-count") {
    return (
      <div className="tb-screen tb-count">
        <div className="tb-count-k">SECRET CARD</div>
        <div className="tb-count-n">{phase.left}</div>
        <div className="tb-count-sub">{tx("Kartalar ochilmoqda…")}</div>
        <MiniScore m={m} extra={mmss(shownSec(m, now))} />
      </div>
    );
  }

  if (phase.kind === "red-flash") {
    return (
      <div className="tb-screen tb-redflash">
        <img className="tb-redball" src="/tablo/ball.png" alt="" />
        <div className="tb-redflash-t">{tx("CLICK BALL!")}</div>
        <div className="tb-redflash-s">{tx("Oxirgi {0} daqiqa  ·  har bir gol = 2 gol", m.red_ball_minutes)}</div>
        <div className="tb-x2">GOL ×2</div>
        {!m.clock_started_at && <div className="tb-red-wait"><i />{tx("Taymer {0} da to‘xtatilgan · to‘p o‘yinga kirishi kutilmoqda", mmss(shownSec(m, now)))}</div>}
      </div>
    );
  }

  const red = phase.kind === "red";
  const paused = !m.clock_started_at;
  const timer = mmss(shownSec(m, now));
  const chip = (side: "home" | "away") => {
    const c = cardOf(d, half, side);
    return c ? <CardChip card={c.card} used={c.used} /> : undefined;
  };
  let pill: React.ReactNode = <span className="tb-pill lime">{half === 1 ? tx("1-TAYM") : m.period === "ET" ? tx("QO‘SHIMCHA VAQT") : tx("2-TAYM")}</span>;
  if (phase.kind === "card-pick") pill = <span className="tb-pill red">{tx("PAUZA · SECRET CARD")}</span>;
  else if (red) pill = <span className="tb-pill red">{tx("CLICK BALL  ·  GOL ×2")}</span>;
  else if (paused && inPlay(m)) pill = <span className="tb-pill dark">{tx("PAUZA")}</span>;

  const pick = phase.kind === "card-pick";
  const wait = (side: "home" | "away") =>
    cardOf(d, half, side) ? undefined : (
      <div className="tb-wait"><b>?</b>{tx("Karta tanlanmoqda…")}</div>
    );

  return (
    <div className={`tb-screen${red ? " tb-redmode" : ""}`}>
      <TopBar m={m} badge={pick || (paused && inPlay(m)) ? tx("PAUZA") : red ? tx("CLICK BALL") : tx("JONLI")} />
      {phase.kind === "card-soon" && (
        <Banner kind="card" title={tx("SECRET CARD yaqinlashmoqda")} sub={tx("{0}-daqiqada taymer to‘xtaydi · har bir jamoa bitta karta oladi", m.card_minute)} left={phase.left} />
      )}
      {phase.kind === "red-soon" && (
        <Banner kind="red" title={tx("CLICK BALL {0}:00 da", (m.half_minutes || 45) * (perHalf(m) ? 1 : half) - (m.red_ball_minutes || 0))} sub={tx("Oxirgi {0} daqiqada har bir gol 2 gol hisoblanadi", m.red_ball_minutes)} left={phase.left} />
      )}
      <Main
        m={m}
        d={d}
        center={
          <>
            {pill}
            <Score m={m} />
            <div className={`tb-timer${red ? " red" : paused ? " paused" : ""}`}>{timer}</div>
            {red && <div className="tb-x2note">{tx("har bir gol = 2 gol")}</div>}
          </>
        }
        homeChip={pick ? wait("home") : chip("home")}
        awayChip={pick ? wait("away") : chip("away")}
      />
      <Events d={d} />
    </div>
  );
}

// ---------- kick series: Bullitality (before the 1st half), media penalty (half time) ----------

/** the result screen stays this long after a series ends */
const MP_RESULT = 15;

type SeriesKind = "bullet" | "media";

function seriesOf(d: MatchDetail, kind: SeriesKind) {
  const m = d.match;
  return kind === "bullet"
    ? { kicks: 1, list: d.bullet_penalties || [], stage: m.bp_stage || "", winner: m.bp_winner || "", doneAt: m.bp_done_at }
    : { kicks: 3, list: d.media_penalties || [], stage: m.mp_stage || "", winner: m.mp_winner || "", doneAt: m.mp_done_at };
}

/** the series the screen shows now: running, or ended less than MP_RESULT seconds ago */
function seriesNow(d: MatchDetail, now: number): { kind: SeriesKind; result: boolean } | null {
  const m = d.match;
  for (const kind of ["bullet", "media"] as SeriesKind[]) {
    const ok = kind === "bullet" ? m.status === "scheduled" : m.period === "HT";
    const s = seriesOf(d, kind);
    if (!ok) continue;
    if (s.stage === "on") return { kind, result: false };
    if (s.stage === "done" && s.doneAt && now - new Date(s.doneAt).getTime() < MP_RESULT * 1000) return { kind, result: true };
  }
  return null;
}

function seriesTally(d: MatchDetail, kind: SeriesKind, side: "home" | "away") {
  const kicks = seriesOf(d, kind).list.filter((k) => k.side === side);
  return { kicks, goals: kicks.filter((k) => k.scored).length };
}

function mpNote(m: Match, tx: ReturnType<typeof useT>) {
  if (m.mp_winner === "home" || m.mp_winner === "away") {
    const t = m.mp_winner === "home" ? m.home : m.away;
    return tx("Media penalti: {0} +1 gol", t?.name || "");
  }
  return tx("Media penalti: durang");
}

function bpNote(m: Match, tx: ReturnType<typeof useT>) {
  if (m.bp_winner === "home" || m.bp_winner === "away") {
    const t = m.bp_winner === "home" ? m.home : m.away;
    return tx("Bullitality: {0} — o‘yin 1:0 dan boshlanadi", t?.name || "");
  }
  return tx("Bullitality: durang — o‘yin 0:0 dan boshlanadi");
}

function SeriesScreen({ d, kind }: { d: MatchDetail; kind: SeriesKind }) {
  const tx = useT();
  const m = d.match;
  const n = seriesOf(d, kind).kicks;
  const h = seriesTally(d, kind, "home");
  const a = seriesTally(d, kind, "away");
  const title = kind === "bullet" ? "BULLITALITY" : tx("MEDIA PENALTI");
  const col = (side: "home" | "away", t: ReturnType<typeof seriesTally>) => {
    const team = side === "home" ? m.home : m.away;
    return (
      <div className="tb-mp-col">
        <TeamCrest team={team} size={200} />
        <div className="tb-mp-team">{team?.name || ""}</div>
        <div className="tb-mp-kicks">
          {Array.from({ length: n }, (_, i) => {
            const k = t.kicks[i];
            return (
              <span key={k ? k.id : `e${i}`} className={`tb-mp-kick${k ? (k.scored ? " in" : " out") : ""}`}>
                {k ? (k.scored ? "✓" : "✕") : ""}
              </span>
            );
          })}
        </div>
      </div>
    );
  };
  return (
    <div className="tb-screen">
      <TopBar m={m} badge={title} badgeKind="live" />
      <div className="tb-mp-head">
        <div className="tb-mp-title">{title}</div>
        <div className="tb-mp-sub">
          {kind === "bullet"
            ? tx("Har bir jamoa 1 tadan uradi · faqat bitta jamoa ursa, o‘yin uning foydasiga 1:0 dan boshlanadi")
            : tx("Har bir jamoa 3 tadan uradi · g‘olib asosiy hisobga +1 gol oladi")}
        </div>
      </div>
      <div className="tb-mp-main">
        {col("home", h)}
        <div className="tb-mp-score">{h.goals} : {a.goals}</div>
        {col("away", a)}
      </div>
      {kind === "media" ? (
        <div className="tb-mp-foot">{tx("Asosiy hisob")} <b>{m.home_score ?? 0} : {m.away_score ?? 0}</b></div>
      ) : (
        <div className="tb-mp-foot">{m.kickoff_at ? tx("O‘yin boshlanishi {0}", fmtHM(m.kickoff_at)) : ""}</div>
      )}
    </div>
  );
}

function SeriesResult({ d, kind }: { d: MatchDetail; kind: SeriesKind }) {
  const tx = useT();
  const m = d.match;
  const s = seriesOf(d, kind);
  const h = seriesTally(d, kind, "home");
  const a = seriesTally(d, kind, "away");
  const win = s.winner === "home" || s.winner === "away";
  const team = s.winner === "home" ? m.home : s.winner === "away" ? m.away : null;
  const title = kind === "bullet" ? "BULLITALITY" : tx("MEDIA PENALTI");
  return (
    <div className={`tb-screen tb-mp-result${win ? "" : " draw"}`}>
      <div className="tb-mp-rk">{title}  ·  {h.goals} : {a.goals}</div>
      {win ? (
        <>
          <TeamCrest team={team} size={200} />
          <div className="tb-mp-rt">{tx("{0} YUTDI!", (team?.name || "").toUpperCase())}</div>
          <div className="tb-mp-plus">{kind === "bullet" ? (s.winner === "home" ? "1 : 0" : "0 : 1") : "+1 GOL"}</div>
          {kind === "bullet" && <div className="tb-mp-rs dark">{tx("O‘yin shu hisob bilan boshlanadi")}</div>}
        </>
      ) : (
        <>
          <div className="tb-mp-rt">{tx("DURANG")}</div>
          <div className="tb-mp-rs">{kind === "bullet" ? tx("O‘yin 0:0 dan boshlanadi") : tx("Hech kimga gol qo‘shilmaydi")}</div>
        </>
      )}
      {kind === "media" && <MiniScore m={m} />}
    </div>
  );
}

function Main({ m, center, homeChip, awayChip }: { m: Match; d: MatchDetail; center: React.ReactNode; homeChip?: React.ReactNode; awayChip?: React.ReactNode }) {
  return (
    <Fit className="tb-main">
      <TeamCol team={m.home} chip={homeChip} />
      <div className="tb-center">{center}</div>
      <TeamCol team={m.away} chip={awayChip} />
    </Fit>
  );
}

/**
 * The teams and the score take the height that is left (a banner, cards and
 * events take theirs) and shrink as a whole when it is not enough — nothing
 * slides under a banner or onto the events.
 */
function Fit({ className, children }: { className: string; children: React.ReactNode }) {
  const outer = useRef<HTMLDivElement>(null);
  const inner = useRef<HTMLDivElement>(null);
  const [scale, setScale] = useState(1);
  useLayoutEffect(() => {
    const o = outer.current;
    const i = inner.current;
    if (!o || !i) return;
    const fit = () => {
      const need = i.offsetHeight; // layout size, not affected by the transform
      const have = o.clientHeight - 16;
      setScale(need > have && need > 0 ? Math.max(0.5, have / need) : 1);
    };
    fit();
    const ro = new ResizeObserver(fit);
    ro.observe(o);
    ro.observe(i);
    return () => ro.disconnect();
  }, []);
  return (
    <div ref={outer} className={className}>
      <div ref={inner} className="tb-fit" style={{ transform: `translateY(-50%) scale(${scale})` }}>
        {children}
      </div>
    </div>
  );
}

function Banner({ kind, title, sub, left }: { kind: "card" | "red"; title: string; sub: string; left: number }) {
  const tx = useT();
  return (
    <div className={`tb-banner ${kind}`}>
      {kind === "red" ? <img className="tb-banner-ball" src="/tablo/ball.png" alt="" /> : <span className="tb-banner-cards"><i /><i /></span>}
      <div className="tb-banner-t">
        <b>{title}</b>
        <span>{sub}</span>
      </div>
      <div className="tb-banner-c">
        <small>{tx("QOLDI")}</small>
        <b>{mmss(Math.ceil(left))}</b>
      </div>
    </div>
  );
}

function MiniScore({ m, extra }: { m: Match; extra?: string }) {
  const tx = useT();
  return (
    <div className="tb-mini">
      <TeamCrest team={m.home} size={72} />
      <span className="tb-mini-n">{m.home?.name || tx("Aniqlanmagan")}</span>
      <span className="tb-mini-s">{m.home_score ?? 0} : {m.away_score ?? 0}</span>
      <span className="tb-mini-n">{m.away?.name || tx("Aniqlanmagan")}</span>
      <TeamCrest team={m.away} size={72} />
      {extra && <span className="tb-mini-x">{extra}</span>}
    </div>
  );
}

// confetti of the goal screen: fixed pieces (no random on render — the same on every screen)
const CONFETTI = Array.from({ length: 90 }, (_, i) => {
  const r = (n: number) => ((Math.sin(i * 12.9898 + n * 78.233) * 43758.5453) % 1 + 1) % 1;
  return { x: r(1) * 100, delay: 1.05 + r(2) * 1.6, dur: 2.6 + r(3) * 2.4, rot: r(4) * 720 - 360, drift: (r(5) - 0.5) * 240, w: 10 + r(6) * 16, kind: Math.floor(r(7) * 4) };
});

/**
 * GOL! — 8.5 seconds: in the dark the league ball flies at the screen, a flash and a shake,
 * the letters slam in one by one over spinning light, confetti, the crest
 * with pulsing rings, then the scorer and the score.
 */
function GoalScreen({ m, g }: { m: Match; g: GoalShow }) {
  const tx = useT();
  const team = g.side === "home" ? m.home : m.away;
  const word = tx("GOL!");
  const line = `${word}  `.repeat(8);
  return (
    <div className={`tb-screen tb-goal${g.x > 1 ? " x2" : ""}`}>
      <div className="tb-g-rays" />
      <div className="tb-g-marquee" aria-hidden>
        {[0, 1, 2, 3].map((r) => (
          <div key={r} className={`tb-g-mq${r % 2 ? " rev" : ""}`}><span>{line}</span><span>{line}</span></div>
        ))}
      </div>
      <div className="tb-g-rings" aria-hidden><i /><i /><i /></div>
      <div className="tb-g-confetti" aria-hidden>
        {CONFETTI.map((c, i) => (
          <i
            key={i}
            className={`k${c.kind}`}
            style={{ left: `${c.x}%`, width: c.w, height: c.w * (c.kind === 3 ? 1 : 0.45), animationDelay: `${c.delay}s`, animationDuration: `${c.dur}s`, ["--rot" as string]: `${c.rot}deg`, ["--drift" as string]: `${c.drift}px` }}
          />
        ))}
      </div>
      <div className="tb-g-dark" />
      <img className="tb-g-ball" src="/tablo/ball.png" alt="" />
      <div className="tb-g-flash" />

      <div className="tb-g-body">
        <div className="tb-g-crest"><TeamCrest team={team} size={160} /></div>
        <div className="tb-goal-row">
          <div className="tb-goal-t" aria-label={word}>
            {Array.from(word).map((ch, i) => (
              <span key={i} style={{ animationDelay: `${1.25 + i * 0.12}s` }}>{ch}</span>
            ))}
          </div>
          {g.x > 1 && <div className="tb-goal-x2">×{g.x}</div>}
        </div>
        {g.media && <div className="tb-goal-media">⭐ {tx("MEDIA O‘YINCHI GOLI")} <b>×{g.x}</b></div>}
        <div className="tb-goal-who">
          {g.player || team?.name || ""} <span>{g.minute}{g.note ? `  ${g.note}` : ""}</span>
        </div>
        <div className="tb-g-score"><MiniScore m={m} /></div>
      </div>
    </div>
  );
}

/** Secret cards: the home card video, the away card video, then both cards. */
function CardsShow({ d, half, now, sound }: { d: MatchDetail; half: number; now: number; sound: boolean }) {
  const tx = useT();
  const m = d.match;
  const home = cardOf(d, half, "home");
  const away = cardOf(d, half, "away");
  const showAt = m.sc_show_at ? new Date(m.sc_show_at).getTime() : 0;
  // a screen that opens late (or reloads) skips straight to the result
  const [step, setStep] = useState<0 | 1 | 2>(() => (showAt && now - showAt > SHOW_WINDOW * 1000 ? 2 : 0));
  useEffect(() => {
    setStep(showAt && Date.now() - showAt > SHOW_WINDOW * 1000 ? 2 : 0);
  }, [showAt]);
  const queue = [home && { side: "home" as const, c: home }, away && { side: "away" as const, c: away }].filter(Boolean) as { side: "home" | "away"; c: NonNullable<typeof home> }[];
  const cur = step < 2 ? queue[step] : undefined;

  if (cur) {
    const team = cur.side === "home" ? m.home : m.away;
    return (
      <div className="tb-screen tb-video">
        <CardVideo key={`${showAt}-${step}`} card={cur.c.card} sound={sound} onEnd={() => setStep((s) => (s + 1 >= queue.length ? 2 : ((s + 1) as 1)))} />
        <div className="tb-vtag">
          <TeamCrest team={team} size={72} />
          <div>
            <small>{tx("KARTA TUSHDI")}</small>
            <b>{team?.name || ""}</b>
          </div>
        </div>
        <div className="tb-vstep">{step + 1} / {queue.length}</div>
      </div>
    );
  }
  return (
    <div className="tb-screen">
      <TopBar m={m} badge={tx("PAUZA")} />
      <div className="tb-result">
        <div className="tb-result-k">{tx("SECRET CARD  ·  {0}-TAYM", half)}</div>
        <div className="tb-result-row">
          {(["home", "away"] as const).map((side) => {
            const c = cardOf(d, half, side);
            const team = side === "home" ? m.home : m.away;
            return (
              <div key={side} className="tb-result-col">
                <div className="tb-result-team"><TeamCrest team={team} size={72} /><span>{team?.name}</span></div>
                {c && <img className="tb-result-img" src={CARD_POSTER(c.card)} alt="" />}
                <div className="tb-result-name">{c ? tx(CARD_LABEL[c.card]) : "—"}</div>
              </div>
            );
          })}
        </div>
        <div className="tb-result-note"><i />{tx("Taymer {0} da to‘xtatilgan · o‘yin hakam ishorasidan keyin davom etadi", mmss(shownSec(m, now)))}</div>
      </div>
    </div>
  );
}

function CardVideo({ card, sound, onEnd }: { card: SecretCard; sound: boolean; onEnd: () => void }) {
  const ref = useRef<HTMLVideoElement>(null);
  const [progress, setProgress] = useState(0);
  useEffect(() => {
    const v = ref.current;
    if (!v) return;
    v.muted = !sound;
    v.play().catch(() => {
      // autoplay with sound refused: play muted
      v.muted = true;
      v.play().catch(() => onEnd());
    });
    // a broken file must not hold the screen
    const guard = setTimeout(onEnd, 20_000);
    return () => clearTimeout(guard);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return (
    <>
      <video
        ref={ref}
        className="tb-video-el"
        src={cardVideoSrc(card)}
        poster={CARD_POSTER(card)}
        playsInline
        preload="auto"
        onEnded={() => setTimeout(onEnd, 1200)}
        onError={onEnd}
        onTimeUpdate={(e) => setProgress(e.currentTarget.currentTime / (e.currentTarget.duration || 1))}
      />
      <div className="tb-vbar"><i style={{ width: `${Math.round(progress * 100)}%` }} /></div>
    </>
  );
}

// ---------- before, after, between matches ----------

function TodayChips({ today, currentId }: { today: Match[]; currentId?: number }) {
  const tx = useT();
  return (
    <div className="tb-today">
      <span className="tb-today-k">{tx("BUGUN")}</span>
      {today.slice(0, 4).map((x) => (
        <span key={x.id} className={`tb-today-chip${x.id === currentId ? " cur" : ""}`}>
          <b>{x.kickoff_at ? fmtHM(x.kickoff_at) : "—"}</b>
          {x.home?.name || "?"} — {x.away?.name || "?"}
        </span>
      ))}
    </div>
  );
}

function PreScreen({ m, now, today }: { m: Match; now: number; today: Match[] }) {
  const tx = useT();
  const left = m.kickoff_at ? (new Date(m.kickoff_at).getTime() - now) / 1000 : 0;
  return (
    <div className="tb-screen">
      <TopBar m={m} badge={m.kickoff_at ? tx("BUGUN {0}", fmtHM(m.kickoff_at)) : undefined} badgeKind="upcoming" />
      <Main
        m={m}
        d={{} as MatchDetail}
        center={
          <>
            <div className="tb-pre-k">{left > 0 ? tx("BOSHLANISHIGA") : tx("HADEMAY BOSHLANADI")}</div>
            <div className="tb-pre-n">{left > 0 ? (left >= 3600 ? `${Math.floor(left / 3600)}:${mmss(left % 3600)}` : mmss(left)) : "00:00"}</div>
            <div className="tb-pre-v">{[m.venue, m.kickoff_at && fmtHM(m.kickoff_at)].filter(Boolean).join("  ·  ")}</div>
            {m.bp_stage === "done" && <div className="tb-mp-note">{bpNote(m, tx)}</div>}
          </>
        }
      />
      {today.length > 1 && <TodayChips today={today} currentId={m.id} />}
    </div>
  );
}

function FullTimeScreen({ d, today, now }: { d: MatchDetail; today: Match[]; now: number }) {
  const tx = useT();
  const m = d.match;
  const next = today.filter((x) => x.status === "scheduled" && x.kickoff_at && new Date(x.kickoff_at).getTime() > now - 30 * 60e3)[0];
  return (
    <div className="tb-screen">
      <TopBar m={m} badge={tx("YAKUNLANDI")} badgeKind="done" />
      <Main
        m={m}
        d={d}
        center={
          <>
            <span className="tb-pill dark">{tx("YAKUNLANDI")}</span>
            <Score m={m} />
            {m.home_pen != null && m.away_pen != null && <div className="tb-pre-v">{tx("Penaltilar {0}:{1}", m.home_pen, m.away_pen)}</div>}
            {next && <div className="tb-pre-v">{tx("Keyingi o‘yin  {0}  ·  {1} — {2}", next.kickoff_at ? fmtHM(next.kickoff_at) : "", next.home?.name || "?", next.away?.name || "?")}</div>}
          </>
        }
      />
      <Events d={d} />
    </div>
  );
}

// browsers have no Uzbek date names (uz-UZ prints «M12 5, Sat»): the board names them itself
const MONTHS = ["yanvar", "fevral", "mart", "aprel", "may", "iyun", "iyul", "avgust", "sentabr", "oktabr", "noyabr", "dekabr"];
const WEEKDAYS = ["yakshanba", "dushanba", "seshanba", "chorshanba", "payshanba", "juma", "shanba"];

/** «5-dekabr, shanba» in Tashkent */
function dayName(iso: string, tx: ReturnType<typeof useT>) {
  const p = Object.fromEntries(
    new Intl.DateTimeFormat("en-US", { timeZone: TZ, year: "numeric", month: "numeric", day: "numeric" }).formatToParts(new Date(iso)).map((x) => [x.type, x.value]),
  );
  const wd = new Date(Date.UTC(+p.year, +p.month - 1, +p.day)).getUTCDay();
  return tx("{0}-{1}, {2}", p.day, tx(MONTHS[+p.month - 1]), tx(WEEKDAYS[wd]));
}

/** «KEYINGI · 25 daq», «KEYINGI · 3 soat 49 daq» */
function untilText(ms: number, tx: ReturnType<typeof useT>) {
  const min = Math.max(0, Math.round(ms / 60e3));
  if (min < 60) return tx("KEYINGI · {0} daq", min);
  return tx("KEYINGI · {0} soat {1} daq", Math.floor(min / 60), min % 60);
}

/** a long team name gets a smaller font instead of being cut off */
const nameFit = (name?: string) => ((name?.length || 0) > 18 ? { fontSize: 28 } : (name?.length || 0) > 14 ? { fontSize: 36 } : undefined);

function DayScreen({ today, now }: { today: Match[]; now: number }) {
  const tx = useT();
  const first = today[0];
  const day = first?.kickoff_at ? dayName(first.kickoff_at, tx) : "";
  const nextId = today.find((x) => x.status === "scheduled" && x.kickoff_at && new Date(x.kickoff_at).getTime() > now - 30 * 60e3)?.id;
  return (
    <div className="tb-screen">
      <TopBar m={null} badge={tx("O‘YIN KUNI")} badgeKind="plain" />
      <div className="tb-day">
        <div className="tb-day-t">{[day, first?.venue].filter(Boolean).join("  ·  ")}</div>
        {today.slice(0, 5).map((x) => {
          const st = x.status === "finished" ? "done" : x.id === nextId ? "next" : "later";
          return (
            <div key={x.id} className={`tb-day-row ${st}`}>
              <span className="tb-day-time">{x.kickoff_at ? fmtHM(x.kickoff_at) : "—"}</span>
              <span className="tb-day-team home"><b style={nameFit(x.home?.name)}>{x.home?.name || "?"}</b><TeamCrest team={x.home} size={72} /></span>
              <span className="tb-day-score">{x.status === "finished" ? `${x.home_score ?? 0} : ${x.away_score ?? 0}` : "—"}</span>
              <span className="tb-day-team"><TeamCrest team={x.away} size={72} /><b style={nameFit(x.away?.name)}>{x.away?.name || "?"}</b></span>
              <span className="tb-day-st">
                {st === "done"
                  ? tx("YAKUNLANDI")
                  : st === "next" && x.kickoff_at
                    ? untilText(new Date(x.kickoff_at).getTime() - now, tx)
                    : tx("KUTILMOQDA")}
              </span>
            </div>
          );
        })}
      </div>
    </div>
  );
}

function IdleScreen() {
  const tx = useT();
  return (
    <div className="tb-screen tb-idle">
      <img src="/tablo/league-emblem.png" alt="" />
      <div className="tb-idle-t">United Media Football League</div>
      <div className="tb-idle-s">{tx("Bugun o‘yin yo‘q")}</div>
    </div>
  );
}
