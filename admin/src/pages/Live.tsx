import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { api, ApiError, type Page } from "@/lib/api";
import { useLoad } from "@/lib/hooks";
import { EVENT_LABEL, fmtDate, fmtShort, jerseyCmp, uid } from "@/lib/format";
import type { LineupRow, Match, MatchDetail, MatchEvent, Player, SecretCard } from "@/lib/types";
import { Badge, Crest, Empty, ErrorBox, Loading, Modal, useConfirm, useToast } from "@/components/ui";
import { I } from "@/components/Icons";
import { StageTag, StatusBadge } from "./Matches";
import { LineupPitch } from "@/components/Pitch";
import { currentLineup, parseFormation, reassign, surnameOf, type Formation, type LPlayer } from "@/lib/lineup";

import { tx } from "@/lib/i18n";
/* ---------- Match picker ---------- */
export function LivePickPage() {
  const { data, error, loading, reload } = useLoad(() => api.get<Page<Match>>("/admin/matches?limit=200"), []);
  const nav = useNavigate();
  if (error) return <ErrorBox error={error} retry={reload} />;
  if (loading || !data) return <Loading />;
  const list = data.items.filter((m) => m.status !== "finished" && m.status !== "cancelled").sort((a, b) => {
    const live = (m: Match) => (m.status === "live" || m.status === "halftime" ? 0 : 1);
    return live(a) - live(b) || +new Date(a.kickoff_at || 0) - +new Date(b.kickoff_at || 0);
  });
  return (
    <div className="live stack">
      <div><h1 style={{ fontFamily: "var(--font-display)", fontSize: 28, fontWeight: 800, letterSpacing: "-.02em" }}>{tx("Live-pult")}</h1><p className="muted" style={{ margin: "4px 0 0" }}>{tx("Match operatori uchun")}</p></div>
      {list.length === 0 && <Empty title={tx("Faol matchlar yo‘q")} text={tx("Yangi match «Matchlar» bo‘limida yaratiladi.")} />}
      {list.map((m, i) => {
        const live = m.status === "live" || m.status === "halftime";
        return (
          <div key={m.id} className={`live-board${live ? " on" : i > 0 ? " idle" : ""}`}>
            <div className="row" style={{ justifyContent: "space-between" }}><StageTag m={m} /><StatusBadge s={m.status} /></div>
            <div className="live-score">
              <div className="live-team"><Crest team={m.home} size={44} /><span>{m.home?.name || tx("Aniqlanmagan")}</span></div>
              <div className="n tnum" style={{ fontSize: live ? 36 : 22 }}>{live ? `${m.home_score ?? 0}:${m.away_score ?? 0}` : "vs"}</div>
              <div className="live-team"><Crest team={m.away} size={44} /><span>{m.away?.name || tx("Aniqlanmagan")}</span></div>
            </div>
            <div className="muted small" style={{ marginBottom: 14 }}>{fmtShort(m.kickoff_at)} · {m.venue || tx("Stadion ko‘rsatilmagan")}</div>
            <button className={`btn btn-lg btn-block ${live || i === 0 ? "btn-primary" : ""}`} onClick={() => nav(`/live/${m.id}`)} disabled={!m.home || !m.away}>
              {live ? tx("Pultni ochish") : tx("Tayyorlash")} <I.radio size={18} />
            </button>
          </div>
        );
      })}
      <Link to="/protocols" className="btn btn-lg btn-block"><I.camera size={18} />{" "}{tx("Protokolni yuklash / suratga olish")}</Link>
      <div className="alert info"><I.alert size={16} />{" "}{tx("Internet uzilsa, voqealar telefonda navbatga yoziladi va aloqa tiklanganda avtomatik yuboriladi.")}</div>
    </div>
  );
}

/* ---------- Console ---------- */
type Queued = { key: string; matchId: number; body: Record<string, unknown>; label: string };
const QKEY = "umfl.live.queue";
const loadQueue = (): Queued[] => { try { return JSON.parse(localStorage.getItem(QKEY) || "[]"); } catch { return []; } };
const saveQueue = (q: Queued[]) => { try { localStorage.setItem(QKEY, JSON.stringify(q)); } catch { /* ignore */ } };

const PLAY = ["1H", "2H", "ET"];
const halfLen = (m: Match) => m.half_minutes || 45;
const halfNo = (m: Match) => (m.period === "2H" ? 2 : 1);
/** Seconds of play since kick-off (the clock stops in a pause). */
function clockSec(m: Match, offset: number) {
  if (!m.clock_started_at) return m.clock_offset_sec;
  return m.clock_offset_sec + Math.max(0, (Date.now() + offset - new Date(m.clock_started_at).getTime()) / 1000);
}
/** Seconds into the current half. */
const inHalf = (m: Match, offset: number) => clockSec(m, offset) - (halfNo(m) - 1) * halfLen(m) * 60;
// season 2 (halves shorter than 45 min): each half is shown from 0 — the 2nd
// half runs 0–20, not 20–40; minutes are stored from the kick-off
const perHalf = (m: Match) => !!m.half_minutes && m.half_minutes < 45;
const showMin = (m: Match, min: number) => {
  if (!perHalf(m)) return min;
  const h = halfLen(m);
  return min > 2 * h ? min - 2 * h : min > h ? min - h : min;
};
const shownSec = (m: Match, offset: number) =>
  Math.max(0, clockSec(m, offset) - (perHalf(m) ? (m.period === "2H" ? 1 : m.period === "ET" ? 2 : 0) * halfLen(m) * 60 : 0));
const mmss = (sec: number) => `${String(Math.floor(sec / 60)).padStart(2, "0")}:${String(Math.floor(sec % 60)).padStart(2, "0")}`;

function clockMinute(m: Match, offset: number): { minute: number; extra: number; label: string } {
  if (!PLAY.includes(m.period)) {
    const base = Math.floor(m.clock_offset_sec / 60);
    return { minute: Math.max(base, 0), extra: 0, label: m.period === "HT" ? tx("Tanaffus") : m.period === "PEN" ? tx("Penaltilar") : m.period === "FT" ? tx("Yakunlandi") : "—" };
  }
  const total = clockSec(m, offset);
  const min = Math.floor(total / 60) + 1;
  const h = halfLen(m);
  const cap = m.period === "1H" ? h : m.period === "2H" ? 2 * h : 2 * h + 10;
  const pause = m.clock_started_at ? "" : "⏸ ";
  if (min > cap) return { minute: cap, extra: min - cap, label: `${pause}${showMin(m, cap)}+${min - cap}′` };
  return { minute: min, extra: 0, label: `${pause}${showMin(m, min)}′` };
}

const CARD_LABEL: Record<SecretCard, string> = {
  plus: tx("+1 O‘yinchi"),
  freeze: tx("O‘yinchini muzlatish"),
  penalty: tx("Penalti"),
  blank: tx("Bo‘sh karta"),
};
const CARD_ICON: Record<SecretCard, string> = { plus: "➕", freeze: "❄️", penalty: "🎯", blank: "▫️" };
const GOALS = ["goal", "penalty_goal", "own_goal"];

const NEXT: Record<string, { period: string; label: string; primary?: boolean }[]> = {
  "": [{ period: "1H", label: tx("Matchni boshlash"), primary: true }],
  "1H": [{ period: "HT", label: tx("Tanaffus"), primary: true }],
  HT: [{ period: "2H", label: "2-taymni boshlash", primary: true }],
  "2H": [{ period: "FT", label: tx("Matchni yakunlash"), primary: true }, { period: "ET", label: tx("Qo‘shimcha vaqt") }, { period: "PEN", label: tx("Penaltilar seriyasi") }],
  ET: [{ period: "FT", label: tx("Matchni yakunlash"), primary: true }, { period: "PEN", label: tx("Penaltilar seriyasi") }],
  PEN: [{ period: "FT", label: tx("Matchni yakunlash"), primary: true }],
  FT: [],
};

type Action = { type: string; label: string; cls?: string; icon?: React.ReactNode; media?: boolean };
// a goal by a media person: ×2, ×3 with the click ball (when the match has the rule on)
const MEDIA_GOAL: Action = { type: "goal", label: tx("Media gol"), cls: "goal", icon: <span style={{ fontSize: 18 }}>⭐</span>, media: true };
const ACTIONS: Action[] = [
  { type: "goal", label: tx("Gol"), cls: "goal", icon: <I.ball size={20} /> },
  { type: "yellow", label: tx("Sariq"), icon: <span className="card-y" /> },
  { type: "red", label: tx("Qizil"), icon: <span className="card-r" /> },
  { type: "sub", label: tx("Almashtirish"), icon: <I.swap size={20} /> },
  { type: "penalty_goal", label: tx("Penalti gol"), icon: <I.ball size={20} /> },
  { type: "own_goal", label: tx("Avtogol"), icon: <I.ball size={20} /> },
  { type: "second_yellow", label: "2-sariq", icon: <><span className="card-y" /><span className="card-r" /></> },
  { type: "penalty_missed", label: tx("Penalti o‘tmadi") },
];
const SHOOTOUT: Action[] = [
  { type: "shootout_scored", label: tx("Urdi ✓"), cls: "goal" },
  { type: "shootout_missed", label: tx("O‘tkazdi ✗") },
];

export function LiveConsolePage() {
  const { id } = useParams();
  const matchId = Number(id);
  const toast = useToast();
  const confirm = useConfirm();
  const [d, setD] = useState<MatchDetail | null>(null);
  const [err, setErr] = useState<unknown>(null);
  const [side, setSide] = useState<"home" | "away">("home");
  const [action, setAction] = useState<Action | null>(null);
  const [queue, setQueue] = useState<Queued[]>(loadQueue);
  const [, tick] = useState(0);
  const offset = useRef(0);
  const [online, setOnline] = useState(navigator.onLine);
  const [mode, setMode] = useState<"events" | "lineup">("events");
  const [sheet, setSheet] = useState<null | "sub" | "formation">(null);

  const apply = useCallback((x: MatchDetail) => {
    offset.current = new Date(x.server_time).getTime() - Date.now();
    setD(x);
  }, []);
  const load = useCallback(() => api.get<MatchDetail>(`/admin/matches/${matchId}`).then(apply).catch(setErr), [matchId, apply]);
  useEffect(() => { load(); }, [load]);

  // other operators / protocol imports: follow the public live stream
  useEffect(() => {
    const es = new EventSource(`/api/v1/live/${matchId}`);
    es.addEventListener("match", () => load());
    return () => es.close();
  }, [matchId, load]);
  useEffect(() => {
    const t = setInterval(() => tick((x) => x + 1), 1000);
    const on = () => setOnline(true), off = () => setOnline(false);
    window.addEventListener("online", on); window.addEventListener("offline", off);
    return () => { clearInterval(t); window.removeEventListener("online", on); window.removeEventListener("offline", off); };
  }, []);

  // flush the offline queue
  const flushing = useRef(false);
  const flush = useCallback(async () => {
    if (flushing.current) return;
    flushing.current = true;
    try {
      let q = loadQueue();
      for (const item of q) {
        try {
          await api.post(`/admin/matches/${item.matchId}/events`, item.body, { "Idempotency-Key": item.key });
          q = q.filter((x) => x.key !== item.key);
          saveQueue(q);
          setQueue(q);
        } catch (e) {
          if (e instanceof ApiError && e.status >= 400 && e.status < 500 && e.status !== 408 && e.status !== 429) {
            q = q.filter((x) => x.key !== item.key); // rejected by the server: drop it and tell the operator
            saveQueue(q);
            setQueue(q);
            toast(tx("Voqea rad etildi: {0} — {1}", item.label, e.message), "error");
          } else break;
        }
      }
    } finally {
      flushing.current = false;
    }
  }, [toast]);
  useEffect(() => {
    flush();
    const t = setInterval(flush, 5000);
    return () => clearInterval(t);
  }, [flush]);

  const squads = useLoad(async () => {
    if (!d) return { home: [] as Player[], away: [] as Player[] };
    const get = (tid?: number) => (tid ? api.get<Page<Player>>(`/admin/players?team_id=${tid}&limit=200`).then((p) => p.items).catch(() => []) : Promise.resolve([] as Player[]));
    const [home, away] = await Promise.all([get(d.match.home?.id), get(d.match.away?.id)]);
    return { home, away };
  }, [d?.match.home?.id, d?.match.away?.id]);

  if (err) return <ErrorBox error={err} retry={load} />;
  if (!d) return <Loading />;
  const m = d.match;
  const clock = clockMinute(m, offset.current);
  const live = m.status === "live" || m.status === "halftime";
  const pens = m.period === "PEN";

  async function setPeriod(p: string, label: string) {
    if (p === "FT" && !(await confirm({ title: tx("Matchni yakunlash?"), text: tx("Yakuniy hisob: {0} {1}:{2} {3}", m.home?.name, m.home_score ?? 0, m.away_score ?? 0, m.away?.name), ok: tx("Yakunlash") }))) return;
    try {
      apply(await api.post<MatchDetail>(`/admin/matches/${m.id}/period`, { period: p }));
      toast(label);
    } catch (e) {
      toast(e instanceof Error ? e.message : tx("Xato"), "error");
    }
  }

  /** Secret card, red ball and the clock pause: plain API calls (not queued — they need the server state). */
  async function rule(path: string, body: unknown, label?: string, method: "post" | "put" = "post") {
    try {
      const r = method === "put" ? await api.put<MatchDetail>(`/admin/matches/${m.id}${path}`, body) : await api.post<MatchDetail>(`/admin/matches/${m.id}${path}`, body);
      if (r && (r as MatchDetail).match) apply(r as MatchDetail);
      else load();
      if (label) toast(label);
    } catch (e) {
      toast(e instanceof Error ? e.message : tx("Xato"), "error");
      load();
    }
  }

  async function toggleX2(e: MatchEvent) {
    const value = ((e.value || 1) % 3) + 1; // 1 → 2 → 3 → 1
    try {
      await api.patch(`/admin/matches/${m.id}/events/${e.id}`, {
        side: e.side, type: e.type, minute: e.minute, extra_minute: e.extra_minute, player_id: e.player_id, player_name: e.player_name,
        related_player_id: e.related_player_id, related_player_name: e.related_player_name, note: e.note, payload: e.payload ?? null, value,
      });
      load();
      toast(tx("Gol {0} ta hisoblanadi", value));
    } catch (err) {
      toast(err instanceof Error ? err.message : tx("Xato"), "error");
    }
  }

  async function submit(body: Record<string, unknown>, label: string) {
    const item: Queued = { key: uid(), matchId: m.id, body: { ...body, source: "live" }, label };
    const q = [...loadQueue(), item];
    saveQueue(q);
    setQueue(q);
    setAction(null);
    await flush();
    load();
  }

  async function undo(evId: number, label: string) {
    if (!(await confirm({ title: tx("Voqeani bekor qilish?"), text: label, ok: tx("Bekor qilish"), danger: true }))) return;
    try {
      await api.del(`/admin/matches/${m.id}/events/${evId}`);
      load();
    } catch (e) {
      toast(e instanceof Error ? e.message : tx("Xato"), "error");
    }
  }

  const events = [...d.events].sort((a, b) => b.minute - a.minute || b.extra_minute - a.extra_minute || b.id - a.id);
  const lineup = d.lineups.filter((l) => l.side === side);
  const squad = (side === "home" ? squads.data?.home : squads.data?.away) || [];

  return (
    <div className="live stack">
      <div className="row" style={{ justifyContent: "space-between" }}>
        <Link to="/live" className="btn btn-ghost btn-sm"><I.back size={16} />{" "}{tx("Matchlar")}</Link>
        <span className="row small">
          {!online && <Badge tone="danger">{tx("Oflayn")}</Badge>}
          {queue.length > 0 && <Badge tone="warn">{tx("Navbatda:")}{" "}{queue.length}</Badge>}
        </span>
      </div>

      <div className={`live-board${live ? " on" : ""}`}>
        <div className="row" style={{ justifyContent: "space-between" }}><StageTag m={m} /><StatusBadge s={m.status} /></div>
        <div className="live-score">
          <div className="live-team"><Crest team={m.home} size={48} /><span>{m.home?.name}</span></div>
          <div>
            <div className="n tnum">{m.home_score ?? 0}:{m.away_score ?? 0}</div>
            <div className="clock" style={{ marginTop: 6 }}>{live ? clock.label : m.status === "scheduled" ? fmtDate(m.kickoff_at) : "FT"}</div>
            {live && PLAY.includes(m.period) && <div className="small muted tnum">{mmss(shownSec(m, offset.current))}{!m.clock_started_at && ` · ${tx("taymer to‘xtatilgan")}`}</div>}
            {m.home_pen != null && <div className="small muted">{tx("pen. {0}:", m.home_pen)}{m.away_pen}</div>}
          </div>
          <div className="live-team"><Crest team={m.away} size={48} /><span>{m.away?.name}</span></div>
        </div>
        <div className="stack" style={{ gap: 8 }}>
          {live && PLAY.includes(m.period) && !(m.red_pause_half === halfNo(m) && (m.red_ball_ack_half || 0) < halfNo(m) && !m.clock_started_at) && (m.clock_started_at
            ? <button className="btn btn-block" onClick={() => rule("/clock", { action: "pause" }, tx("Taymer to‘xtatildi"))}>⏸ {tx("Taymerni to‘xtatish")}</button>
            : <button className="btn btn-lg btn-block btn-primary" onClick={() => rule("/clock", { action: "resume" }, tx("O‘yin davom etmoqda"))}>▶ {tx("Davom etish")}</button>)}
          {(NEXT[m.period] || []).map((n) => (
            <button key={n.period} className={`btn btn-lg btn-block ${n.primary ? (n.period === "FT" ? "btn-dark" : "btn-primary") : ""}`} onClick={() => setPeriod(n.period, n.label)}>
              {n.label}{n.period === "1H" && <I.radio size={18} />}
            </button>
          ))}
        </div>
      </div>

      {live && <RulesPanel d={d} offset={offset.current} rule={rule} />}
      {["scheduled", "live", "halftime"].includes(m.status) && <StartGoalsPanel d={d} rule={rule} />}
      {m.status === "scheduled" && <MediaPenaltyPanel d={d} rule={rule} bullet />}
      {m.period === "HT" && <MediaPenaltyPanel d={d} rule={rule} />}

      {live && (
        <>
          <div className="seg" style={{ width: "100%" }}>
            <button style={{ flex: 1, padding: "8px 0" }} aria-pressed={mode === "events"} onClick={() => setMode("events")}>{tx("Hodisalar")}</button>
            <button style={{ flex: 1, padding: "8px 0" }} aria-pressed={mode === "lineup"} onClick={() => setMode("lineup")}>{tx("Tarkib")}</button>
          </div>
          <div className="seg" style={{ width: "100%" }}>
            {(["home", "away"] as const).map((s) => (
              <button key={s} style={{ flex: 1, padding: "10px 0" }} aria-pressed={side === s} onClick={() => setSide(s)}>
                <span className="row" style={{ justifyContent: "center", gap: 6 }}><Crest team={s === "home" ? m.home : m.away} size={20} /> {s === "home" ? m.home?.name : m.away?.name}</span>
              </button>
            ))}
          </div>
          {mode === "events" && m.period !== "HT" && (
            <div className="action-grid">
              {(pens ? SHOOTOUT : m.media_goal_bonus ? [ACTIONS[0], MEDIA_GOAL, ...ACTIONS.slice(1)] : ACTIONS).map((a) => (
                <button key={a.type + (a.media ? "-media" : "")} className={`action ${a.cls || ""}`} onClick={() => setAction(a)}>{a.icon}{a.label}</button>
              ))}
            </div>
          )}
          {mode === "lineup" && <LivePitch d={d} side={side} onSub={() => setSheet("sub")} onFormation={() => setSheet("formation")} />}
        </>
      )}

      <div className="card">
        <div className="card-head"><h3>{tx("Voqealar")}</h3><span className="muted small">{events.length}</span></div>
        {queue.filter((q) => q.matchId === m.id).map((q) => (
          <div key={q.key} className="row" style={{ padding: "10px 16px", borderTop: "1px solid var(--border)", background: "var(--warn-subtle)" }}>
            <I.refresh size={16} /><span className="grow">{q.label}</span><span className="small muted">{tx("yuborilmoqda…")}</span>
          </div>
        ))}
        {events.length === 0 ? <div className="empty" style={{ padding: 24 }}>{tx("Hali voqealar yo‘q")}</div> : events.map((e) => (
          <div key={e.id} className="row" style={{ padding: "10px 16px", borderTop: "1px solid var(--border)" }}>
            <b className="tnum" style={{ width: 52 }}>{showMin(m, e.minute)}{e.extra_minute ? `+${e.extra_minute}` : ""}′</b>
            <Crest team={e.side === "home" ? m.home : m.away} size={20} />
            <span className="grow ellipsis"><b>{e.media ? `⭐ ${tx("Media o‘yinchi goli")}` : EVENT_LABEL[e.type] || e.type}</b> · {e.type === "formation" ? e.note : e.player_name || "—"}{e.related_player_name && <span className="muted"> ↔ {e.related_player_name}</span>}</span>
            {GOALS.includes(e.type) && (m.red_ball_minutes || m.media_goal_bonus || (e.value || 1) > 1) ? (
              <button className={`btn btn-sm ${(e.value || 1) > 1 ? "btn-danger" : "btn-ghost"}`} title={tx("Gol nechta hisoblanadi: bosib o‘zgartiring (1 → 2 → 3)")} onClick={() => toggleX2(e)}>×{e.value || 1}</button>
            ) : null}
            <button className="btn btn-ghost btn-sm btn-icon" aria-label={tx("Bekor qilish")} onClick={() => undo(e.id, `${EVENT_LABEL[e.type]} · ${e.player_name}`)}><I.x size={16} /></button>
          </div>
        ))}
      </div>

      {sheet && (() => {
        const cur = liveLineup(d, side);
        const team = side === "home" ? m.home?.name || "" : m.away?.name || "";
        return sheet === "sub"
          ? <SubSheet side={side} team={team} clock={clock} cur={cur} onClose={() => setSheet(null)} onSubmit={(b, l) => { setSheet(null); submit(b, l); }} />
          : <FormationSheet side={side} team={team} clock={clock} cur={cur} onClose={() => setSheet(null)} onSubmit={(b, l) => { setSheet(null); submit(b, l); }} />;
      })()}

      {action && (
        <EventSheet action={action} side={side} team={side === "home" ? m.home?.name || "" : m.away?.name || ""} clock={clock} lineup={lineup} squad={squad} shootout={pens}
          onClose={() => setAction(null)} onSubmit={submit} />
      )}
    </div>
  );
}

/**
 * Goals given before kick-off (the other team was fined, the match starts e.g. 1:0)
 * and a manual score correction during the match: the same offset, added to the
 * goals from events and recounted at once.
 */
function StartGoalsPanel({ d, rule }: { d: MatchDetail; rule: (path: string, body: unknown, label?: string) => void }) {
  const m = d.match;
  const home = m.home_start_goals || 0;
  const away = m.away_start_goals || 0;
  const [note, setNote] = useState(m.start_goals_note || "");
  useEffect(() => setNote(m.start_goals_note || ""), [m.start_goals_note]);
  const playing = m.status === "live" || m.status === "halftime";
  const clamp = (v: number) => Math.max(-9, Math.min(9, v));
  const set = (h: number, a: number) => {
    const ch = clamp(h), ca = clamp(a);
    // during the match the label shows the score the board gets
    const label = playing
      ? tx("Hisob o‘zgartirildi: {0}:{1}", (m.home_score ?? 0) + ch - home, (m.away_score ?? 0) + ca - away)
      : tx("Boshlang‘ich hisob {0}:{1}", ch, ca);
    rule("/start-goals", { home: ch, away: ca, note }, label);
  };
  const sign = (v: number) => (v > 0 ? `+${v}` : v < 0 ? `−${-v}` : "0");
  return (
    <div className="card">
      <div className="card-head">
        <h3>⚖️ {playing ? tx("Hisobni o‘zgartirish") : tx("Boshlang‘ich hisob (jarima)")}</h3>
        <b>{playing ? `${m.home_score ?? 0}:${m.away_score ?? 0}` : `${home}:${away}`}</b>
      </div>
      <div className="card-pad stack" style={{ gap: 10 }}>
        <div className="small muted">
          {playing
            ? tx("O‘yin davomida hisobni qo‘lda tuzatish: + / − hisobga darhol qo‘shiladi va tabloga chiqadi. Gol voqealari o‘zgarmaydi.")
            : tx("Jamoa jarimaga tushsa, raqibiga gol bering yoki jamoaning o‘ziga minus qo‘ying (masalan −1) — match shu hisobdan boshlanadi.")}
        </div>
        {(["home", "away"] as const).map((side) => {
          const team = side === "home" ? m.home : m.away;
          const v = side === "home" ? home : away;
          return (
            <div key={side} className="row" style={{ gap: 8 }}>
              <Crest team={team} size={20} /><b className="grow">{team?.name}</b>
              <button className="btn btn-sm" disabled={v <= -9} onClick={() => (side === "home" ? set(home - 1, away) : set(home, away - 1))}>−</button>
              <b style={{ minWidth: 20, textAlign: "center" }}>{playing ? (side === "home" ? m.home_score ?? 0 : m.away_score ?? 0) : v}</b>
              {playing && v !== 0 && <span className="small muted" title={tx("Qo‘lda tuzatish")}>({sign(v)})</span>}
              <button className="btn btn-sm" disabled={v >= 9} onClick={() => (side === "home" ? set(home + 1, away) : set(home, away + 1))}>+</button>
            </div>
          );
        })}
        <div className="row" style={{ gap: 8 }}>
          <input className="input grow" value={note} maxLength={200} placeholder={tx("Sababi, masalan: jamoa kechikdi")} onChange={(e) => setNote(e.target.value)} />
          <button className="btn btn-sm" disabled={note === (m.start_goals_note || "") || (home === 0 && away === 0)} onClick={() => set(home, away)}>{tx("Saqlash")}</button>
        </div>
      </div>
    </div>
  );
}

/** The media penalty at half time: 3 kicks each, the winner gets +1 goal. */
function MediaPenaltyPanel({ d, rule, bullet }: { d: MatchDetail; rule: (path: string, body: unknown, label?: string) => void; bullet?: boolean }) {
  const m = d.match;
  // bullet: Bullitality before the kick-off — 1 kick each, the match starts 1:0 for the only scorer
  const stage = (bullet ? m.bp_stage : m.mp_stage) || "";
  const kicks = (bullet ? d.bullet_penalties : d.media_penalties) || [];
  const n = bullet ? 1 : 3;
  const api = bullet ? "/bullitality" : "/media-penalty";
  const won = bullet ? m.bp_winner : m.mp_winner;
  const of = (side: "home" | "away") => kicks.filter((k) => k.side === side);
  const winner = won === "home" ? m.home?.name : won === "away" ? m.away?.name : "";
  return (
    <div className="card">
      <div className="card-head">
        <h3>{bullet ? "🥅 Bullitality" : `🎯 ${tx("Media penalti")}`}</h3>
        {stage === "on" && <span className="badge live">{tx("Davom etmoqda")}</span>}
        {stage === "done" && <span className="badge">{tx("Tugadi")}</span>}
      </div>
      <div className="card-pad stack" style={{ gap: 12 }}>
        {!stage && (
          <div className="small muted">
            {bullet
              ? tx("Har bir jamoa 1 tadan uradi; faqat bitta jamoa ursa, o‘yin uning foydasiga 1:0 dan boshlanadi, aks holda 0:0.")
              : tx("Har bir jamoa 3 tadan uradi; ko‘p urgan jamoa asosiy hisobga +1 gol oladi, durangda hech kim olmaydi.")}
          </div>
        )}
        {stage && (["home", "away"] as const).map((side) => {
          const team = side === "home" ? m.home : m.away;
          const list = of(side);
          return (
            <div key={side} className="stack" style={{ gap: 8 }}>
              <div className="row" style={{ gap: 8 }}>
                <Crest team={team} size={20} />
                <b className="grow">{team?.name}</b>
                <span className="tnum" style={{ fontSize: 18 }}>{Array.from({ length: n }, (_, i) => i).map((i) => (list[i] ? (list[i].scored ? "✅" : "❌") : "⬜")).join(" ")}</span>
                <b className="tnum" style={{ width: 24, textAlign: "right" }}>{list.filter((k) => k.scored).length}</b>
              </div>
              {stage === "on" && list.length < n && (
                <div className="row" style={{ gap: 8 }}>
                  <button className="btn btn-primary grow" onClick={() => rule(`${api}/kick`, { side, scored: true })}>✅ {tx("Urdi")}</button>
                  <button className="btn grow" onClick={() => rule(`${api}/kick`, { side, scored: false })}>❌ {tx("O‘tkazdi")}</button>
                </div>
              )}
            </div>
          );
        })}
        {stage === "done" && (
          <div>
            <b>
              {bullet
                ? winner ? tx("🏆 {0} yutdi — o‘yin uning foydasiga 1:0 dan boshlanadi", winner) : tx("🤝 Durang — o‘yin 0:0 dan boshlanadi")
                : winner ? tx("🏆 {0} yutdi — asosiy hisobga +1 gol", winner) : tx("🤝 Durang — hech kimga gol qo‘shilmaydi")}
            </b>
          </div>
        )}
        {!stage && (bullet
          ? <button className="btn btn-lg btn-block btn-primary" onClick={() => rule(`${api}/start`, {}, tx("Bullitality boshlandi"))}>🥅 {tx("Bullitality boshlash")}</button>
          : <button className="btn btn-lg btn-block btn-primary" onClick={() => rule(`${api}/start`, {}, tx("Media penalti boshlandi"))}>🎯 {tx("Media penaltini boshlash")}</button>)}
        {stage && (
          <div className="row" style={{ gap: 8 }}>
            {kicks.length > 0 && <button className="btn grow" onClick={() => rule(`${api}/undo`, {}, tx("Oxirgi zarba bekor qilindi"))}>↩️ {tx("Oxirgisini bekor qilish")}</button>}
            {stage === "on" && <button className="btn grow" onClick={() => rule(`${api}/finish`, {})}>🏁 {tx("Yakunlash")}</button>}
          </div>
        )}
      </div>
    </div>
  );
}

/** Season-2 rules: Secret card at the card minute of each half, the red ball in the last minutes. */
function RulesPanel({ d, offset, rule }: { d: MatchDetail; offset: number; rule: (path: string, body: unknown, label?: string, method?: "post" | "put") => void }) {
  const m = d.match;
  if (!(m.period === "1H" || m.period === "2H")) return null;
  const half = halfNo(m);
  const h = halfLen(m) * 60;
  const t = inHalf(m, offset);
  const cardAt = (m.card_minute || 0) * 60;
  const redMin = m.red_ball_minutes || 0;
  const redAt = h - redMin * 60;
  const cards = (d.cards || []).filter((c) => c.half === (m.sc_stage ? m.sc_half || half : half));
  const cardOf = (side: "home" | "away") => cards.find((c) => c.side === side);
  // one deck per match: a card that came up in the other half (for either team) is not offered again
  const pickHalf = m.sc_half || half;
  const left = (Object.keys(CARD_LABEL) as SecretCard[]).filter((k) => !(d.cards || []).some((c) => c.half !== pickHalf && c.card === k));
  const stage = m.sc_stage || "";
  const cardDone = (m.sc_half || 0) >= half && !stage;
  const showCards = cardAt > 0 && (stage || cards.length > 0 || t >= cardAt - 60);
  const redOn = redMin > 0 && t >= redAt;
  const redSoon = redMin > 0 && !redOn && t >= redAt - 60;
  const acked = (m.red_ball_ack_half || 0) >= half;

  return (
    <div className="stack" style={{ gap: 12 }}>
      {redOn && !acked && (
        <div className="card card-pad stack" style={{ background: "var(--red-500)", color: "#fff", borderColor: "var(--red-500)", gap: 10 }}>
          <b style={{ fontSize: 20 }}>🔴 {tx("Click ballni maydonga tashlang!")}</b>
          {!m.clock_started_at && <span>⏸ {tx("Taymer to‘xtatildi. To‘p o‘yinga kirgach tugmani bosing — taymer yana yuradi.")}</span>}
          <span>{tx("Oxirgi {0} daqiqa: har bir gol 2 gol hisoblanadi.", redMin)}</span>
          <button className="btn btn-lg btn-block" style={{ background: "#fff", color: "var(--red-600)", borderColor: "#fff" }} onClick={() => rule("/red-ball", {}, tx("To‘p o‘yinda — taymer yurdi"))}>⚽ {tx("To‘p o‘yinga kirdi")}</button>
        </div>
      )}
      {redOn && acked && <div className="card card-pad small" style={{ borderColor: "var(--red-500)" }}>🔴 <b>{tx("Click ball o‘yinda")}</b> · {tx("har bir gol = 2 gol")}</div>}
      {redSoon && <div className="card card-pad small">⏳ {tx("Click ballga {0} qoldi — tayyorlaning", mmss(redAt - t))}</div>}

      {cardAt > 0 && !stage && !cardDone && t < cardAt && t >= cardAt - 60 && (
        <div className="card card-pad small">🃏 {tx("Secret card {0} dan keyin: taymer o‘zi to‘xtaydi", mmss(cardAt - t))}</div>
      )}

      {showCards && (
        <div className="card">
          <div className="card-head">
            <h3>🃏 Secret card · {tx("{0}-taym", m.sc_half || half)}</h3>
            {stage === "pick" && <span className="badge danger">{tx("Taymer to‘xtatilgan")}</span>}
            {stage === "show" && <span className="badge live">{tx("Ekranda")}</span>}
          </div>
          <div className="card-pad stack" style={{ gap: 14 }}>
            {(["home", "away"] as const).map((side) => {
              const c = cardOf(side);
              const team = side === "home" ? m.home : m.away;
              return (
                <div key={side} className="stack" style={{ gap: 8 }}>
                  <div className="row" style={{ gap: 8 }}><Crest team={team} size={20} /><b className="grow">{team?.name}</b>
                    {c && !stage && (
                      <button className={`btn btn-sm ${c.used ? "" : "btn-ghost"}`} onClick={() => rule("/cards", { half: c.half, side, card: "", used: !c.used }, undefined, "put")}>
                        {c.used ? `✓ ${tx("Ishlatildi")}` : tx("Ishlatildi deb belgilash")}
                      </button>
                    )}
                  </div>
                  {stage === "pick" ? (
                    <div className="seg" style={{ width: "100%", flexWrap: "wrap" }}>
                      {left.map((k) => (
                        <button key={k} style={{ flex: "1 1 45%", padding: "10px 0" }} aria-pressed={c?.card === k}
                          onClick={() => rule("/cards", { half: m.sc_half || half, side, card: c?.card === k ? "" : k }, undefined, "put")}>
                          {CARD_ICON[k]} {CARD_LABEL[k]}
                        </button>
                      ))}
                    </div>
                  ) : (
                    <div className="small">{c ? `${CARD_ICON[c.card]} ${CARD_LABEL[c.card]}` : <span className="muted">{tx("Karta tanlanmagan")}</span>}</div>
                  )}
                  {c?.card === "penalty" && (c.penalty_scored == null ? (
                    <div className="stack" style={{ gap: 6 }}>
                      <b className="small">🎯 {tx("Penalti: gol bo‘ldimi?")}</b>
                      <div className="row" style={{ gap: 8 }}>
                        <button className="btn btn-primary grow" onClick={() => rule("/cards/penalty", { half: c.half, side, scored: true }, tx("Penalti gol — +1"))}>✅ {tx("Gol")}</button>
                        <button className="btn grow" onClick={() => rule("/cards/penalty", { half: c.half, side, scored: false }, tx("Penalti o‘tmadi"))}>❌ {tx("O‘tmadi")}</button>
                      </div>
                    </div>
                  ) : (
                    <div className="row small" style={{ gap: 8 }}>
                      <span className="grow">🎯 {c.penalty_scored ? `✅ ${tx("Penalti gol (+1)")}` : `❌ ${tx("Penalti o‘tmadi")}`}</span>
                      <button className="btn btn-sm btn-ghost" onClick={() => rule("/cards/penalty", { half: c.half, side, scored: null }, tx("Penalti natijasi bekor qilindi"))}>↩️ {tx("Bekor qilish")}</button>
                    </div>
                  ))}
                </div>
              );
            })}
            {stage === "pick" && pickHalf === 2 && <div className="small muted">{tx("1-taymda chiqqan kartalar ko‘rsatilmaydi.")}</div>}
            {stage === "pick" && (
              <button className="btn btn-lg btn-block btn-primary" disabled={!cardOf("home") || !cardOf("away")} onClick={() => rule("/cards/show", {}, tx("Kartalar ekranga chiqarildi"))}>
                📺 {tx("Ekranga chiqarish")}
              </button>
            )}
            {stage === "show" && <div className="small muted">{tx("Kartalar videosi ekranda. Penalti natijasini belgilang, so‘ng «Davom etish»ni bosing.")}</div>}
            {!stage && !cards.length && !cardDone && (
              <button className="btn btn-block" onClick={() => rule("/cards/start", {}, tx("Taymer to‘xtatildi — kartalarni tanlang"))}>🃏 {tx("Secret card — hozir")}</button>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

function EventSheet({ action, side, team, clock, lineup, squad, shootout, onClose, onSubmit }: {
  action: Action; side: "home" | "away"; team: string; clock: { minute: number; extra: number }; lineup: LineupRow[]; squad: Player[]; shootout: boolean;
  onClose: () => void; onSubmit: (b: Record<string, unknown>, label: string) => void;
}) {
  const people = useMemo(() => {
    const src = lineup.length ? lineup.map((l) => ({ id: l.player_id, name: l.player_name, number: l.number, starter: l.is_starter })) : squad.map((p) => ({ id: p.id as number | null, name: p.full_name, number: p.number, starter: true }));
    return src.sort((a, b) => jerseyCmp(a.number, b.number));
  }, [lineup, squad]);
  const [p1, setP1] = useState<number>(-1);
  const [p2, setP2] = useState<number>(-1);
  const [name, setName] = useState("");
  const [minute, setMinute] = useState(String(shootout ? 120 : clock.minute));
  const [extra, setExtra] = useState(String(shootout ? 0 : clock.extra));
  const isSub = action.type === "sub";
  const pick = (i: number) => (isSub && p1 >= 0 && p1 !== i ? setP2(i) : setP1(i));
  const first = p1 >= 0 ? people[p1] : null;
  const second = p2 >= 0 ? people[p2] : null;
  function send() {
    const player = first?.name || name.trim();
    onSubmit({
      side, type: action.type, minute: Number(minute) || 0, extra_minute: Number(extra) || 0,
      player_id: first?.id ?? null, player_name: player,
      related_player_id: isSub ? second?.id ?? null : null, related_player_name: isSub ? second?.name || "" : "",
      ...(action.media ? { media: true } : {}),
    }, `${action.label} · ${team}${player ? ` · ${player}` : ""}`);
  }
  return (
    <Modal title={<span className="row">{action.icon}{action.label} — {team}</span>} onClose={onClose} footer={<>
      <button className="btn btn-lg" onClick={onClose}>{tx("Bekor")}</button>
      <button className="btn btn-lg btn-primary" onClick={send} disabled={isSub && !(first && second)}>{tx("Tasdiqlash")}</button>
    </>}>
      <div className="stack">
        {!shootout && (
          <div className="row">
            <div className="field" style={{ width: 110 }}><label>{tx("Daqiqa")}</label><input className="input" type="number" inputMode="numeric" value={minute} onChange={(e) => setMinute(e.target.value)} /></div>
            <div className="field" style={{ width: 110 }}><label>{tx("Qo‘shimcha")}</label><input className="input" type="number" inputMode="numeric" value={extra} onChange={(e) => setExtra(e.target.value)} /></div>
          </div>
        )}
        {isSub && <div className="small muted">{tx("Avval")}{" "}<b>{tx("maydonga kirgan")}</b>{tx(", keyin")}{" "}<b>{tx("chiqqan")}</b>{" "}{tx("o‘yinchini tanlang.")}</div>}
        {people.length > 0 ? (
          <div className="picker">
            {people.map((p, i) => (
              <button key={i} aria-pressed={i === p1 || i === p2} onClick={() => pick(i)} style={i === p2 ? { borderColor: "var(--red-500)", background: "var(--red-50)", color: "var(--red-600)" } : undefined}>
                <b>{p.number ?? "—"}</b><span>{p.name.split(" ").slice(-1)[0]}</span>
              </button>
            ))}
          </div>
        ) : (
          <div className="field"><label>{tx("O‘yinchi")}</label><input className="input" value={name} onChange={(e) => setName(e.target.value)} placeholder={tx("Ism (ixtiyoriy)")} /></div>
        )}
        {(first || second) && (
          <div className="alert ok">{isSub ? <>↑ {first?.name || "—"} &nbsp; ↓ {second?.name || tx("tanlang")}</> : first?.name}</div>
        )}
      </div>
    </Modal>
  );
}

/* ---------- Lineup mode ---------- */
type Cur = ReturnType<typeof currentLineup> & { f: Formation | null; total: number };

function liveLineup(d: MatchDetail, side: "home" | "away"): Cur {
  const meta = d.lineup_meta?.find((x) => x.side === side);
  const players: LPlayer[] = d.lineups.filter((l) => l.side === side).map((l) => ({
    player_id: l.player_id, player_name: l.player_name, number: l.number, position: l.position,
    role: l.role || "", slot: l.slot ?? null, is_starter: l.is_starter, is_captain: l.is_captain,
  }));
  const chrono = [...d.events].sort((a, b) => a.minute - b.minute || a.extra_minute - b.extra_minute || a.id - b.id);
  const cur = currentLineup(meta?.formation || "", players, chrono, side);
  return { ...cur, f: parseFormation(cur.formation), total: players.length };
}

function LivePitch({ d, side, onSub, onFormation }: { d: MatchDetail; side: "home" | "away"; onSub: () => void; onFormation: () => void }) {
  const cur = liveLineup(d, side);
  if (cur.total === 0) {
    return (
      <div className="card card-pad stack" style={{ alignItems: "center", textAlign: "center" }}>
        <b>{tx("Tarkib kiritilmagan")}</b>
        <span className="muted small">{tx("Tarkibni match sahifasida yoki protokol orqali kiriting.")}</span>
        <Link to={`/matches/${d.match.id}`} className="btn btn-sm">{tx("Tarkib muharriri")}</Link>
      </div>
    );
  }
  const subs = cur.on.filter((p) => p.subbedIn).length;
  return (
    <div className="card live-lineup">
      <div className="card-head">
        <h3>{tx("Joriy tarkib")}</h3>
        <span className="row small muted">{cur.formation || tx("Sxemasiz")} · {subs > 0 ? tx("{0} almashtirish", subs) : tx("almashtirish yo‘q")}</span>
      </div>
      {cur.f ? (
        <div style={{ padding: "0 12px" }}>
          <LineupPitch formation={cur.f} players={cur.on.filter((p) => !p.sentOff)} compact
            badge={(p) => (cur.on.find((x) => x.player_id === p.player_id && x.player_name === p.player_name)?.subbedIn ? <i className="badge-in">↑</i> : null)} />
        </div>
      ) : (
        <div className="picker" style={{ padding: "0 12px" }}>
          {cur.on.map((p, i) => <button key={i} disabled={p.sentOff}><b>{p.number ?? "—"}</b><span>{surnameOf(p.player_name)}</span></button>)}
        </div>
      )}
      {cur.on.some((p) => p.sentOff) && (
        <div className="small" style={{ padding: "8px 16px 0" }}><span className="card-r" />{" "}{tx("Chetlatilgan:")}{" "}{cur.on.filter((p) => p.sentOff).map((p) => surnameOf(p.player_name)).join(", ")}</div>
      )}
      <div style={{ padding: "12px 16px" }}>
        <div className="small muted" style={{ marginBottom: 6 }}>{tx("Zaxira ·")}{" "}{cur.bench.length}</div>
        <div className="row" style={{ flexWrap: "wrap", gap: 6 }}>
          {cur.bench.length === 0 ? <span className="small muted">{tx("Zaxira bo‘sh")}</span> : cur.bench.map((p, i) => (
            <span key={i} className="bench-chip" style={{ cursor: "default", paddingRight: 10 }}><b className="tnum">{p.number ?? "—"}</b>{surnameOf(p.player_name)}</span>
          ))}
        </div>
      </div>
      <div className="row" style={{ padding: "0 16px 16px", gap: 8 }}>
        <button className="btn btn-lg btn-primary grow" onClick={onSub} disabled={!cur.bench.length}><I.swap size={18} />{" "}{tx("Almashtirish")}</button>
        <button className="btn btn-lg grow" onClick={onFormation}><I.grid size={18} />{" "}{tx("Sxema")}</button>
      </div>
    </div>
  );
}

function MinuteFields({ minute, extra, setMinute, setExtra }: { minute: string; extra: string; setMinute: (v: string) => void; setExtra: (v: string) => void }) {
  return (
    <div className="row">
      <div className="field" style={{ width: 110 }}><label>{tx("Daqiqa")}</label><input className="input" type="number" inputMode="numeric" value={minute} onChange={(e) => setMinute(e.target.value)} /></div>
      <div className="field" style={{ width: 110 }}><label>{tx("Qo‘shimcha")}</label><input className="input" type="number" inputMode="numeric" value={extra} onChange={(e) => setExtra(e.target.value)} /></div>
    </div>
  );
}

function SubSheet({ side, team, clock, cur, onClose, onSubmit }: {
  side: "home" | "away"; team: string; clock: { minute: number; extra: number }; cur: Cur;
  onClose: () => void; onSubmit: (b: Record<string, unknown>, label: string) => void;
}) {
  const [minute, setMinute] = useState(String(clock.minute));
  const [extra, setExtra] = useState(String(clock.extra));
  const [out, setOut] = useState(-1);
  const [inn, setInn] = useState(-1);
  const onPitch = cur.on.filter((p) => !p.sentOff).sort((a, b) => (a.slot ?? 99) - (b.slot ?? 99));
  const o = out >= 0 ? onPitch[out] : null;
  const n = inn >= 0 ? cur.bench[inn] : null;
  const grid = (list: LPlayer[], sel: number, set: (i: number) => void, tone: "out" | "in") => (
    <div className="picker">
      {list.map((p, i) => (
        <button key={i} aria-pressed={i === sel} onClick={() => set(i)}
          style={i === sel ? (tone === "out" ? { borderColor: "var(--red-500)", background: "var(--red-50)", color: "var(--red-600)" } : { borderColor: "var(--green-600)", background: "var(--green-50, #ecfdf3)", color: "var(--green-600)" }) : undefined}>
          <b>{p.number ?? "—"}</b><span>{surnameOf(p.player_name)}</span>
        </button>
      ))}
    </div>
  );
  return (
    <Modal title={<span className="row"><I.swap size={20} />{" "}{tx("Almashtirish —")}{" "}{team}</span>} onClose={onClose} footer={<>
      <button className="btn btn-lg" onClick={onClose}>{tx("Bekor")}</button>
      <button className="btn btn-lg btn-primary" disabled={!o || !n} onClick={() => o && n && onSubmit({
        side, type: "sub", minute: Number(minute) || 0, extra_minute: Number(extra) || 0,
        player_id: n.player_id, player_name: n.player_name, related_player_id: o.player_id, related_player_name: o.player_name,
      }, tx("Almashtirish · {0} · ↑ {1} ↓ {2}", team, n.player_name, o.player_name))}>{tx("Tasdiqlash")}</button>
    </>}>
      <div className="stack">
        <MinuteFields minute={minute} extra={extra} setMinute={setMinute} setExtra={setExtra} />
        <div className="small"><b style={{ color: "var(--red-600)" }}>{tx("↓ Chiqadi")}</b>{" "}{tx("— maydondagi o‘yinchi")}</div>
        {grid(onPitch, out, setOut, "out")}
        <div className="small"><b style={{ color: "var(--green-600)" }}>{tx("↑ Kiradi")}</b>{" "}{tx("— zaxiradan")}</div>
        {grid(cur.bench, inn, setInn, "in")}
        {(o || n) && <div className="alert ok">↑ {n?.player_name || tx("tanlang")} &nbsp; ↓ {o?.player_name || tx("tanlang")}{o?.role ? ` · ${o.role}` : ""}</div>}
      </div>
    </Modal>
  );
}

function FormationSheet({ side, team, clock, cur, onClose, onSubmit }: {
  side: "home" | "away"; team: string; clock: { minute: number; extra: number }; cur: Cur;
  onClose: () => void; onSubmit: (b: Record<string, unknown>, label: string) => void;
}) {
  const cat = useLoad(() => api.get<{ items: Formation[] }>("/admin/formations"), []);
  const [minute, setMinute] = useState(String(clock.minute));
  const [extra, setExtra] = useState(String(clock.extra));
  const onPitch = cur.on.filter((p) => !p.sentOff);
  const size = onPitch.length;
  const options = (cat.data?.items || []).filter((f) => f.size === (cur.f?.size || size) || f.size === size);
  const [code, setCode] = useState("");
  const to = code ? parseFormation(code) : null;
  const preview = useMemo(() => (to ? reassign(cur.f, to, onPitch) : []), [code]); // eslint-disable-line react-hooks/exhaustive-deps
  function send() {
    if (!to) return;
    const slots: Record<string, number> = {};
    for (const p of preview) if (p.player_id != null && p.slot != null) slots[String(p.player_id)] = p.slot;
    onSubmit({ side, type: "formation", minute: Number(minute) || 0, extra_minute: Number(extra) || 0, note: to.code, player_name: "", payload: { slots } },
      tx("Sxema · {0} · {1} → {2}", team, cur.formation || "—", to.code));
  }
  return (
    <Modal title={<span className="row"><I.grid size={20} />{" "}{tx("Sxemani o‘zgartirish —")}{" "}{team}</span>} onClose={onClose} footer={<>
      <button className="btn btn-lg" onClick={onClose}>{tx("Bekor")}</button>
      <button className="btn btn-lg btn-primary" disabled={!to || to.code === cur.formation} onClick={send}>{tx("Tasdiqlash")}</button>
    </>}>
      <div className="stack">
        <MinuteFields minute={minute} extra={extra} setMinute={setMinute} setExtra={setExtra} />
        <div className="small muted">{tx("Hozir:")}{" "}<b>{cur.formation || tx("sxemasiz")}</b>{" "}{tx("· maydonda {0} o‘yinchi", size)}</div>
        {cat.loading ? <Loading /> : (
          <div className="chips">
            {options.map((f) => <button key={f.code} type="button" className="chip" aria-pressed={code === f.code} disabled={f.code === cur.formation} onClick={() => setCode(f.code)}>{f.code}</button>)}
          </div>
        )}
        {to && <div style={{ maxWidth: 300, margin: "0 auto", width: "100%" }}><LineupPitch formation={to} players={preview} compact /></div>}
        {to && <div className="small muted">{tx("O‘yinchilar yangi sxemada eng yaqin o‘ringa joylashtiriladi. Saytda joriy tarkib shu daqiqadan yangilanadi.")}</div>}
      </div>
    </Modal>
  );
}
