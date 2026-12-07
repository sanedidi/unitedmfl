import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Link, useNavigate } from "react-router";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { ago, fmtDateTime, fmtShort, MATCH_STATUS, TZ } from "@/lib/format";
import type { Match } from "@/lib/types";
import { PageHead } from "@/components/Layout";
import { Badge, Crest, Empty, ErrorBox, Loading } from "@/components/ui";
import { I } from "@/components/Icons";
import { SiteVisits } from "@/components/SiteVisits";
import { StageTag } from "./Matches";
import { lang, tx } from "@/lib/i18n";

// «Boshqaruv markazi»: the whole league on one page. Data: GET /admin/dashboard
// (every minute) and, for those who manage users, GET /admin/dashboard/system
// (server, every 30 s). Design: Figma «Admin · Dashboard 2.0».

type TeamRef = { id: number; name: string; short_name?: string; crest_url?: string; colors?: string[] };
type DayMatch = Match & { tickets: { status: string; capacity: number; sold: number } | null };
type Standing = { position: number; played: number; won: number; drawn: number; lost: number; goals_for: number; goals_against: number; points: number };
type DashTeam = TeamRef & { slug: string; group: string; players: number; media_due: number; media_done: number; media_overdue: number; cabinet: "none" | "open" | "closed" | "review"; standing: Standing | null };
type Integration = { key: string; name: string; state: "ok" | "warn" | "error" | "off"; detail: string; at?: string };
type Dash = {
  today: string;
  season: { id: number; name: string; stage: string | null } | null;
  kpi: { matches_total: number; matches_planned: number | null; results_entered: number; teams: number; players: number; groups: number; news_published: number; news_drafts: number; requests_new: number; protocols_review: number; applications_new: number; tickets_sold: number };
  matchday: { date: string | null; is_today: boolean; matches: DayMatch[] };
  teams: DashTeam[];
  upcoming: Match[];
  recent_results: Match[];
  protocols: { id: number; file_name: string; status: string; created_at: string; match: Match | null }[];
  media: { total: number; due: number; done: number; review: number; overdue: number; groups: { id: number; code: string; name: string; cycle_days: number; due: number; done: number; overdue: number }[]; late: { id: number; title: string; short: string; story: boolean; due_date: string; days: number; team: TeamRef }[]; report_on: boolean | null; report_time: string | null };
  integrations: Integration[];
  activity: { action: string; entity: string; entity_id: number | null; created_at: string; user_name: string | null }[];
};
type Sys = {
  checked_at: string;
  host: { cpus: number; kernel: string; load?: string[]; uptime_sec?: number };
  cpu?: { percent: number };
  mem?: { total: number; used: number };
  disk?: { total: number; used: number; free: number; percent?: number; parts: Record<string, number>; growth_per_week?: number; weeks_left?: number };
  services: { key: string; label: string; ok: boolean; latency_ms: number | null; note?: string }[];
  version: { commit?: string; built_at?: string; started_at: string };
  backup?: { last_at: string | null; last_size: number; files: number } | null;
  ssl?: { host: string; expires_at: string | null; days_left: number | null; error?: string };
};

const ACTION: Record<string, string> = { create: tx("yaratdi"), update: tx("tahrirladi"), delete: tx("o‘chirdi"), period: tx("davrni o‘zgartirdi"), event_add: tx("voqea qo‘shdi"), event_edit: tx("voqeani tahrirladi"), event_delete: tx("voqeani o‘chirdi"), lineups: tx("tarkibni saqladi"), upload: tx("fayl yukladi"), apply: tx("protokolni qo‘lladi"), reject: tx("protokolni rad etdi"), edit: tx("protokolni tahrirladi"), reorder: tx("tartibni o‘zgartirdi"), login: tx("tizimga kirdi") };
const ENTITY: Record<string, string> = { match: tx("match"), team: tx("jamoa"), player: tx("o‘yinchi"), news: tx("yangilik"), banner: tx("banner"), video: "video", product: tx("mahsulot"), protocol: tx("protokol"), user: tx("foydalanuvchi"), season: tx("mavsum"), stage: tx("bosqich"), contact_request: tx("murojaat"), image: "rasm", product_variant: tx("o‘lcham"), standing_adjustment: tx("jadval tuzatishi") };
const PART: Record<string, { label: string; color: string }> = {
  uploads: { label: tx("Yuklamalar (rasm, video)"), color: "var(--accent)" },
  other: { label: tx("Tizim va Docker"), color: "var(--blue-600)" },
  db: { label: tx("Ma’lumotlar bazasi"), color: "var(--n-700)" },
  backups: { label: tx("Zaxira nusxalar"), color: "var(--amber-500)" },
};
const PROTOCOL: Record<string, string> = { uploaded: tx("Yuklandi"), processing: tx("O‘qilmoqda"), review: tx("Tekshiruvda"), failed: tx("Xato") };

const num = (n: number) => new Intl.NumberFormat("ru-RU").format(n).replace(/ /g, " ");
const gb = (b: number) => (b >= 1024 ** 3 ? `${(b / 1024 ** 3).toFixed(b >= 100 * 1024 ** 3 ? 0 : 1)} GB` : `${Math.round(b / 1024 ** 2)} MB`);
const pct = (a: number, b: number) => (b > 0 ? Math.round((a / b) * 100) : null);
const hhmm = (iso: string | null) => (iso ? new Intl.DateTimeFormat("ru-RU", { timeZone: TZ, hour: "2-digit", minute: "2-digit" }).format(new Date(iso)) : "—");
// Chrome has no Uzbek dates, so names are ours: «7-dekabr, shanba» / «7 декабря, суббота»
const WEEK_UZ = ["yakshanba", "dushanba", "seshanba", "chorshanba", "payshanba", "juma", "shanba"];
const MONTH_UZ = ["yanvar", "fevral", "mart", "aprel", "may", "iyun", "iyul", "avgust", "sentabr", "oktabr", "noyabr", "dekabr"];
const dayLabel = (d: string) => {
  const dt = new Date(d + "T00:00:00Z");
  if (lang === "ru") return new Intl.DateTimeFormat("ru-RU", { timeZone: "UTC", weekday: "long", day: "numeric", month: "long" }).format(dt).replace(/^(\S+), (.+)$/, "$2, $1");
  return `${dt.getUTCDate()}-${MONTH_UZ[dt.getUTCMonth()]}, ${WEEK_UZ[dt.getUTCDay()]}`;
};
const diskPct = (d: NonNullable<Sys["disk"]>) => Math.round(d.percent ?? (d.used / d.total) * 100);
const toneOf = (p: number | null) => (p == null ? "var(--n-300)" : p >= 85 ? "var(--green-600)" : p >= 70 ? "var(--amber-500)" : "var(--red-500)");

function usePoll<T>(fn: () => Promise<T>, ms: number, on = true) {
  const [data, setData] = useState<T>();
  const [error, setError] = useState<unknown>(null);
  const seq = useRef(0);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const load = useCallback(async () => {
    const my = ++seq.current;
    try {
      const d = await fn();
      if (my === seq.current) { setData(d); setError(null); }
    } catch (e) {
      if (my === seq.current) setError(e);
    }
  }, []);
  useEffect(() => {
    if (!on) return;
    load();
    const t = setInterval(() => { if (!document.hidden) load(); }, ms);
    return () => clearInterval(t);
  }, [load, ms, on]);
  return { data, error, reload: load };
}

/** Elapsed match minute (the 2nd half counts from 0, see match rules). */
function liveMinute(m: Match) {
  let sec = m.clock_offset_sec || 0;
  if (m.clock_started_at && !m.clock_paused) sec += (Date.now() - new Date(m.clock_started_at).getTime()) / 1000;
  return Math.max(1, Math.floor(sec / 60) + 1);
}
function liveLabel(m: Match) {
  if (m.status === "halftime" || m.period === "HT") return tx("Tanaffus");
  const half = m.period === "2H" ? tx("2-taym") : m.period === "1H" ? tx("1-taym") : m.period === "PEN" ? tx("Penaltilar") : "";
  return [half, m.clock_started_at || m.clock_offset_sec ? `${liveMinute(m)}′` : ""].filter(Boolean).join(" · ");
}
const isLive = (m: Match) => m.status === "live" || m.status === "halftime";

export function DashboardPage() {
  const { user, can } = useAuth();
  const showSys = can("users");
  const dash = usePoll(() => api.get<Dash>("/admin/dashboard"), 60_000);
  const sys = usePoll(() => api.get<Sys>("/admin/dashboard/system"), 30_000, showSys);
  const [, tick] = useState(0);
  useEffect(() => { const t = setInterval(() => tick((n) => n + 1), 30_000); return () => clearInterval(t); }, []); // live minutes

  const d = dash.data;
  if (dash.error && !d) return <ErrorBox error={dash.error} retry={dash.reload} />;
  if (!d) return <Loading />;
  const s = sys.data;
  const sub = [d.season?.name, d.season?.stage].filter(Boolean).join(" · ");

  return (
    <>
      <PageHead title={tx("Boshqaruv markazi")} sub={<>{sub || tx("Xush kelibsiz, {0}", user?.name || "")}{sub && " · "}<span className="muted">{tx("har daqiqada yangilanadi")}</span></>}
        actions={<>
          {can("live") && <Link className="btn" to="/live"><I.radio size={16} />{" "}{tx("Live-pult")}</Link>}
          {can("matches:create") && <Link className="btn btn-primary" to="/matches/new"><I.plus size={16} />{" "}{tx("Match qo‘shish")}</Link>}
        </>} />
      <div className="dash">
        <Attention d={d} s={showSys ? s : undefined} can={can} />
        <Kpis d={d} s={showSys ? s : undefined} sysErr={showSys && !!sys.error} can={can} />
        <div className="grid dash-split" data-split style={{ gridTemplateColumns: showSys ? "minmax(0, 1fr) 360px" : "minmax(0, 1fr)" }}>
          <MatchDay d={d} can={can} />
          {showSys && <ServerCard s={s} error={sys.error} retry={sys.reload} />}
        </div>
        {can("teams") && <TeamsCard teams={d.teams} showMedia={can("media")} />}
        <div className="grid dash-split" data-split style={{ gridTemplateColumns: can("media") ? "minmax(0, 1fr) 360px" : "minmax(0, 1fr)" }}>
          <MatchesCard d={d} can={can} />
          {can("media") && <MediaCard m={d.media} />}
        </div>
        <div className="grid dash-split" data-split style={{ gridTemplateColumns: "minmax(0, 1fr) 360px" }}>
          <ActivityCard a={d.activity} canAudit={can("audit")} />
          <IntegrationsCard list={d.integrations} />
        </div>
        <SiteVisits />
      </div>
    </>
  );
}

// ---------- «Diqqat talab qiladi»: shown only when something needs a look ----------
type Alert = { tone: "lime" | "red" | "amber" | "blue"; text: string; to?: string };
function Attention({ d, s, can }: { d: Dash; s?: Sys; can: (p: string) => boolean }) {
  const list: Alert[] = [];
  const k = d.kpi;
  if (k.protocols_review && can("protocols")) list.push({ tone: "lime", text: tx("{0} protokol tekshiruvda", k.protocols_review), to: "/protocols" });
  if (d.media.overdue && can("media")) list.push({ tone: "red", text: tx("{0} media vazifa muddati o‘tgan", d.media.overdue), to: "/media" });
  if (s?.disk) {
    const p = diskPct(s.disk);
    if (p >= 80) list.push({ tone: p >= 90 ? "red" : "amber", text: s.disk.weeks_left != null ? tx("Disk {0}% band — ~{1} haftaga yetadi", p, Math.max(0, Math.floor(s.disk.weeks_left))) : tx("Disk {0}% band", p) });
  }
  for (const v of s?.services || []) if (!v.ok) list.push({ tone: "red", text: tx("{0} javob bermayapti", tx(v.label)) });
  if (s?.ssl?.days_left != null && s.ssl.days_left < 21) list.push({ tone: s.ssl.days_left < 7 ? "red" : "amber", text: tx("SSL sertifikati: {0} kun qoldi", s.ssl.days_left) });
  if (s && s.backup !== undefined) {
    const last = s.backup?.last_at ? new Date(s.backup.last_at).getTime() : 0;
    if (!last) list.push({ tone: "amber", text: tx("Zaxira nusxa topilmadi") });
    else if (Date.now() - last > 36 * 3600_000) list.push({ tone: "amber", text: tx("Oxirgi zaxira nusxa: {0}", ago(s.backup!.last_at!)) });
  }
  if (k.applications_new && can("applications")) list.push({ tone: "blue", text: tx("{0} ta ariza yoki o‘zgarish tekshiruvni kutmoqda", k.applications_new), to: "/applications" });
  for (const it of d.integrations) if (it.state === "error" || it.state === "warn") list.push({ tone: it.state === "error" ? "red" : "amber", text: `${it.name}: ${tx(it.detail)}` });
  if (k.requests_new && can("requests")) list.push({ tone: "blue", text: tx("{0} ta yangi murojaat", k.requests_new), to: "/requests" });
  if (!list.length) return null;
  return (
    <div className="dash-alerts">
      <span className="dash-over">{tx("Diqqat talab qiladi")}</span>
      {list.map((a, i) => {
        const body = <><i className={`dot ${a.tone}`} />{a.text}</>;
        return a.to ? <Link key={i} to={a.to} className={`dash-chip ${a.tone === "red" ? "red" : a.tone === "lime" ? "lime" : ""}`}>{body}</Link> : <span key={i} className={`dash-chip ${a.tone === "red" ? "red" : ""}`}>{body}</span>;
      })}
    </div>
  );
}

// ---------- KPI ----------
function Kpi({ label, value, sub, to }: { label: string; value: ReactNode; sub?: ReactNode; to?: string }) {
  const word = typeof value === "string" && /[^\d\s%—.,/]/.test(value); // «Ishlayapti», «3 o‘yin»: a smaller size fits the card
  const body = <><span className="dash-over">{label}</span><div className={`val tnum${word ? " word" : ""}`} title={typeof value === "string" ? value : undefined}>{value}</div>{sub && <small>{sub}</small>}</>;
  return to ? <Link to={to} className="card dash-kpi">{body}</Link> : <div className="card dash-kpi">{body}</div>;
}
function Kpis({ d, s, sysErr, can }: { d: Dash; s?: Sys; sysErr: boolean; can: (p: string) => boolean }) {
  const k = d.kpi, md = d.matchday;
  const planned = k.matches_planned ?? k.matches_total;
  const mp = pct(d.media.done, d.media.due);
  const sold = md.matches.reduce((a, m) => a + (m.tickets?.sold || 0), 0);
  const cap = md.matches.reduce((a, m) => a + (m.tickets?.capacity || 0), 0);
  const hasSales = md.matches.some((m) => m.tickets);
  const servicesOK = s ? s.services.every((v) => v.ok) : false;
  const diskP = s?.disk ? diskPct(s.disk) : null;
  return (
    <div className="grid dash-kpis">
      <Kpi label={tx("Jamoalar")} value={k.teams} sub={tx("{0} o‘yinchi · {1} guruh", num(k.players), k.groups)} to={can("teams") ? "/teams" : undefined} />
      <Kpi label={tx("Matchlar")} value={<>{k.results_entered}<span className="dash-of"> / {planned}</span></>} sub={tx("{0} tasi oldinda", Math.max(0, planned - k.results_entered))} to={can("matches") ? "/matches" : undefined} />
      <Kpi label={md.is_today ? tx("Bugun") : md.date ? tx("Keyingi o‘yin kuni") : tx("O‘yin kuni")} value={md.date ? tx("{0} o‘yin", md.matches.length) : "—"}
        sub={md.date ? (md.is_today ? md.matches.map((m) => hhmm(m.kickoff_at)).join(" · ") : dayLabel(md.date)) : tx("Rejada o‘yin yo‘q")} />
      {can("media") ? <Kpi label={tx("Media reja")} value={mp == null ? "—" : `${mp}%`} sub={d.media.overdue ? tx("bajarildi · {0} kechikkan", d.media.overdue) : tx("bajarildi")} to="/media" />
        : <Kpi label={tx("Yangiliklar")} value={k.news_published} sub={k.news_drafts ? tx("{0} ta qoralama", k.news_drafts) : undefined} to={can("news") ? "/news" : undefined} />}
      <Kpi label={tx("Chiptalar")} value={num(hasSales ? sold : k.tickets_sold)} sub={hasSales ? (cap ? tx("{0} o‘rindan · o‘yin kuniga", num(cap)) : tx("o‘yin kuniga sotildi")) : tx("mavsumda sotildi")} to={can("tickets") ? "/tickets" : undefined} />
      {s || sysErr ? <Kpi label={tx("Server")} value={sysErr ? tx("Javob yo‘q") : servicesOK ? tx("Ishlayapti") : tx("Muammo")}
        sub={s ? [s.host.uptime_sec != null ? tx("uptime {0} kun", Math.floor(s.host.uptime_sec / 86400)) : "", diskP != null ? tx("disk {0}%", diskP) : ""].filter(Boolean).join(" · ") : undefined} />
        : <Kpi label={tx("Yangi murojaatlar")} value={k.requests_new} sub={k.protocols_review ? tx("{0} protokol tekshiruvda", k.protocols_review) : undefined} to={can("requests") ? "/requests" : undefined} />}
    </div>
  );
}

// ---------- the match day ----------
function MatchDay({ d, can }: { d: Dash; can: (p: string) => boolean }) {
  const nav = useNavigate();
  const md = d.matchday;
  const venue = md.matches.find((m) => m.venue)?.venue;
  const sold = md.matches.reduce((a, m) => a + (m.tickets?.sold || 0), 0);
  const cap = md.matches.reduce((a, m) => a + (m.tickets?.capacity || 0), 0);
  const next = md.is_today ? md.matches.find((m) => m.status === "scheduled" && m.kickoff_at && new Date(m.kickoff_at).getTime() > Date.now()) : undefined;
  const title = md.date ? `${md.is_today ? tx("Bugun") : tx("Keyingi o‘yin kuni")}${venue ? " · " + venue : ""}` : tx("O‘yin kuni");
  return (
    <div className="card dash-card">
      <div className="card-head"><div><h2>{title}</h2>{md.date && <div className="muted small">{dayLabel(md.date)} · {tx("{0} o‘yin", md.matches.length)}</div>}</div>{can("matches") && <Link to="/matches" className="small b dash-link">{tx("Barcha matchlar")} →</Link>}</div>
      {!md.date ? <Empty title={tx("Rejalashtirilgan o‘yinlar yo‘q")} /> : md.matches.map((m) => {
        const live = isLive(m), played = m.home_score != null && m.status !== "scheduled";
        const mins = next?.id === m.id && m.kickoff_at ? Math.round((new Date(m.kickoff_at).getTime() - Date.now()) / 60000) : null;
        return (
          <div key={m.id} className={`dash-mrow${live ? " is-live" : ""}`} onClick={() => can("matches") && nav(`/matches/${m.id}`)} role={can("matches") ? "button" : undefined}>
            <span className="dash-time tnum">{hhmm(m.kickoff_at)}</span>
            <span className="dash-team r"><b>{m.home?.name || tx("Aniqlanmagan")}</b><Crest team={m.home} size={28} /></span>
            <span className={`dash-score tnum${live ? " on" : ""}`}>{played || live ? `${m.home_score ?? 0} : ${m.away_score ?? 0}` : "— : —"}</span>
            <span className="dash-team"><Crest team={m.away} size={28} /><b>{m.away?.name || tx("Aniqlanmagan")}</b></span>
            <span className="dash-mstate">
              {live ? <Badge tone="live">{tx("Jonli")}{liveLabel(m) && ` · ${liveLabel(m)}`}</Badge>
                : mins != null ? <Badge tone="ok">{mins < 60 ? tx("Keyingi · {0} daq.", mins) : tx("Keyingi · {0} soat {1} daq.", Math.floor(mins / 60), mins % 60)}</Badge>
                : <Badge tone={MATCH_STATUS[m.status]?.tone}>{MATCH_STATUS[m.status]?.label || m.status}</Badge>}
              {m.tickets && <small className="muted">{m.tickets.capacity ? tx("Chiptalar {0}/{1}", num(m.tickets.sold), num(m.tickets.capacity)) : tx("Chiptalar: {0}", num(m.tickets.sold))}</small>}
            </span>
            <span className="dash-act" onClick={(e) => e.stopPropagation()}>{can("live") && m.home && m.away && <Link className="btn btn-sm" to={`/live/${m.id}`}>{tx("Live-pult")}</Link>}</span>
          </div>
        );
      })}
      {md.matches.some((m) => m.tickets) && <div className="dash-foot">{cap ? tx("Chiptalar jami: {0} / {1}", num(sold), num(cap)) : tx("Chiptalar jami: {0}", num(sold))}</div>}
    </div>
  );
}

// ---------- server ----------
function Meter({ label, value, p, note, warn }: { label: string; value: string; p: number; note?: ReactNode; warn?: boolean }) {
  const color = p >= 90 ? "var(--red-500)" : p >= 80 || warn ? "var(--amber-500)" : "var(--green-600)";
  return (
    <div className="dash-meter">
      <div className="row"><span className="grow b">{label}</span><span className="b tnum">{value}</span></div>
      <div className="dash-track"><i style={{ width: `${Math.min(100, Math.max(1, p))}%`, background: color }} /></div>
      {note && <small className="muted">{note}</small>}
    </div>
  );
}
function ServerCard({ s, error, retry }: { s?: Sys; error: unknown; retry: () => void }) {
  if (!s) return <div className="card dash-card">{error ? <div className="card-pad"><ErrorBox error={error} retry={retry} /></div> : <Loading />}</div>;
  const ok = s.services.every((v) => v.ok);
  const dp = s.disk ? diskPct(s.disk) : 0;
  const tone = !ok || dp >= 90 ? "danger" : dp >= 80 ? "warn" : "ok";
  const parts = s.disk ? Object.entries(PART).map(([key, v]) => ({ key, ...v, bytes: s.disk!.parts[key] })).filter((p) => p.bytes != null) : [];
  return (
    <div className="card dash-card">
      <div className="card-head"><div><h2>{tx("Server holati")}</h2><div className="muted small">{[s.host.kernel && `Linux ${s.host.kernel.split("-")[0]}`, tx("{0} yadro", s.host.cpus)].filter(Boolean).join(" · ")}</div></div>
        <Badge tone={tone}>{tone === "ok" ? tx("Ishlayapti") : tone === "warn" ? tx("Diqqat") : tx("Muammo")}</Badge></div>
      <div className="card-pad stack" style={{ gap: 14 }}>
        {s.cpu && <Meter label={tx("Protsessor (CPU)")} value={`${Math.round(s.cpu.percent)}%`} p={s.cpu.percent} note={s.host.load && tx("O‘rtacha yuklama: {0}", s.host.load.join(" · "))} />}
        {s.mem && <Meter label={tx("Operativ xotira (RAM)")} value={`${gb(s.mem.used)} / ${gb(s.mem.total)}`} p={(s.mem.used / s.mem.total) * 100} />}
        {s.disk && <Meter label={tx("Disk")} value={`${gb(s.disk.used)} / ${gb(s.disk.total)} · ${dp}%`} p={dp}
          note={<>{tx("Bo‘sh joy: {0}", gb(s.disk.free))}{s.disk.growth_per_week != null && s.disk.growth_per_week > 0 && <> · {tx("o‘sish ~{0}/hafta", gb(s.disk.growth_per_week))}{s.disk.weeks_left != null && <> → {tx("~{0} haftaga yetadi", Math.floor(s.disk.weeks_left))}</>}</>}{s.disk.growth_per_week == null && <> · {tx("prognoz 3 kundan keyin chiqadi")}</>}</>} />}
      </div>
      {s.disk && (
        <div className="dash-sec">
          <span className="dash-over">{tx("Diskda nima bor")}</span>
          <div className="dash-stack">
            {parts.map((p) => <i key={p.key} style={{ flexGrow: p.bytes, background: p.color }} title={p.label} />)}
            <i style={{ flexGrow: s.disk.free, background: "var(--n-100)" }} />
          </div>
          {parts.map((p) => <div key={p.key} className="row small"><i className="dot" style={{ background: p.color }} /><span className="grow sec">{p.label}</span><b className="tnum">{gb(p.bytes)}</b></div>)}
          <div className="row small"><i className="dot" style={{ background: "var(--n-200)" }} /><span className="grow sec">{tx("Bo‘sh")}</span><b className="tnum">{gb(s.disk.free)}</b></div>
        </div>
      )}
      <div className="dash-sec bt">
        <span className="dash-over">{tx("Xizmatlar")}</span>
        {s.services.map((v) => (
          <div key={v.key} className="row small" title={v.note}>
            <i className={`dot ${v.ok ? "green" : "red"}`} /><b style={{ width: 44 }}>{v.key}</b><span className="grow sec">{tx(v.label)}</span>
            <span className="muted tnum">{!v.ok ? tx("javob yo‘q") : v.key === "api" && v.note ? tx("{0} dan beri", fmtShort(v.note)) : `${v.latency_ms} ms`}</span>
          </div>
        ))}
      </div>
      <div className="dash-foot stack" style={{ gap: 4 }}>
        <span>{tx("Oxirgi deploy")}: {s.version.commit ? <b>{s.version.commit}</b> : "—"} · {fmtDateTime(s.version.built_at || s.version.started_at)}</span>
        {s.backup !== undefined && <span>{tx("Zaxira nusxa")}: {s.backup?.last_at ? <>{fmtDateTime(s.backup.last_at)} · {gb(s.backup.last_size)}</> : tx("topilmadi")}</span>}
        {s.ssl && <span>SSL {s.ssl.host}: {s.ssl.days_left != null ? tx("{0} kun qoldi", s.ssl.days_left) : tx("tekshirib bo‘lmadi")}</span>}
      </div>
    </div>
  );
}

// ---------- teams ----------
function TeamsCard({ teams, showMedia }: { teams: DashTeam[]; showMedia: boolean }) {
  const nav = useNavigate();
  const groups = useMemo(() => [...new Set(teams.map((t) => t.group).filter(Boolean))].sort(), [teams]);
  const [g, setG] = useState("");
  const list = useMemo(() => teams.filter((t) => !g || t.group === g).sort((a, b) => (a.group || "~").localeCompare(b.group || "~") || (a.standing?.position ?? 99) - (b.standing?.position ?? 99) || a.name.localeCompare(b.name)), [teams, g]);
  return (
    <div className="card dash-card">
      <div className="card-head"><div><h2>{tx("Jamoalar")}</h2><div className="muted small">{tx("{0} jamoa · jadval, o‘yinchilar, media reja va kabinet", teams.length)}</div></div>
        {groups.length > 1 && <div className="seg">{["", ...groups].map((x) => <button key={x} aria-pressed={g === x} onClick={() => setG(x)}>{x || tx("Barchasi")}</button>)}</div>}</div>
      {!list.length ? <Empty title={tx("Jamoalar yo‘q")} /> : (
        <div className="table-wrap"><table className="table">
          <thead><tr><th>{tx("Jamoa")}</th><th className="center">{tx("Guruh")}</th><th className="center">{tx("O‘")}</th><th className="center hide-mobile">{tx("G–D–M")}</th><th className="center hide-mobile">{tx("Gollar")}</th><th className="center">{tx("Ochko")}</th><th className="center">{tx("O‘yinchilar")}</th>{showMedia && <th>{tx("Media reja")}</th>}<th>{tx("Kabinet")}</th></tr></thead>
          <tbody>{list.map((t) => {
            const st = t.standing, mp = pct(t.media_done, t.media_due);
            return (
              <tr key={t.id} className="clickable" onClick={() => nav(`/teams/${t.id}`)}>
                <td><span className="row"><Crest team={t} size={28} /><b>{t.name}</b></span></td>
                <td className="center">{t.group ? <span className="tag">{t.group}</span> : "—"}</td>
                <td className="center">{st?.played ?? 0}</td>
                <td className="center hide-mobile nowrap">{st ? `${st.won}–${st.drawn}–${st.lost}` : "—"}</td>
                <td className="center hide-mobile">{st ? `${st.goals_for}:${st.goals_against}` : "—"}</td>
                <td className="center b">{st?.points ?? 0}</td>
                <td className="center">{t.players}</td>
                {showMedia && <td>{mp == null ? <span className="muted">—</span> : <span className="row" style={{ gap: 8 }}><span className="dash-track sm"><i style={{ width: `${Math.max(2, mp)}%`, background: toneOf(mp) }} /></span><b className="tnum" style={{ color: mp < 70 ? "var(--red-600)" : undefined }}>{mp}%</b>{t.media_overdue > 0 && <small className="muted nowrap">{tx("{0} kechikkan", t.media_overdue)}</small>}</span>}</td>}
                <td>{t.cabinet === "review" ? <Badge tone="warn">{tx("Tekshiruvda")}</Badge> : t.cabinet === "open" ? <Badge tone="ok">{tx("Ochiq")}</Badge> : t.cabinet === "closed" ? <Badge>{tx("Yopiq")}</Badge> : <span className="muted small">{tx("Yo‘q")}</span>}</td>
              </tr>
            );
          })}</tbody>
        </table></div>
      )}
    </div>
  );
}

// ---------- matches ----------
function MatchesCard({ d, can }: { d: Dash; can: (p: string) => boolean }) {
  const nav = useNavigate();
  const [tab, setTab] = useState<"next" | "results" | "protocols">("next");
  const k = d.kpi, planned = k.matches_planned ?? k.matches_total;
  const p = pct(k.results_entered, planned) ?? 0;
  const list = tab === "next" ? d.upcoming : d.recent_results;
  const row = (m: Match, right: ReactNode) => (
    <tr key={m.id} className="clickable" onClick={() => can("matches") && nav(`/matches/${m.id}`)}>
      <td className="nowrap muted">{fmtShort(m.kickoff_at)}</td>
      <td className="hide-mobile"><StageTag m={m} /></td>
      <td><span className="dash-vs"><b className="r">{m.home?.name || tx("Aniqlanmagan")}</b><Crest team={m.home} size={22} />
        <span className="dash-score sm tnum">{m.home_score != null && m.status !== "scheduled" ? `${m.home_score} : ${m.away_score}` : "— : —"}</span>
        <Crest team={m.away} size={22} /><b>{m.away?.name || tx("Aniqlanmagan")}</b></span></td>
      <td className="right">{right}</td>
    </tr>
  );
  return (
    <div className="card dash-card">
      <div className="card-head"><div><h2>{tx("Matchlar")}</h2><div className="muted small">{d.season?.stage || tx("Mavsum")}</div></div>
        <div className="dash-prog"><small className="b tnum">{tx("{0} / {1} o‘yin", k.results_entered, planned)}</small><span className="dash-track"><i style={{ width: `${Math.max(1, p)}%`, background: "var(--accent)" }} /></span></div></div>
      <div className="card-pad" style={{ paddingBottom: 0 }}>
        <div className="seg">
          <button aria-pressed={tab === "next"} onClick={() => setTab("next")}>{tx("Keyingi")}</button>
          <button aria-pressed={tab === "results"} onClick={() => setTab("results")}>{tx("Natijalar")}</button>
          {can("protocols") && <button aria-pressed={tab === "protocols"} onClick={() => setTab("protocols")}>{tx("Protokollar")}{d.protocols.length > 0 && ` · ${d.protocols.length}`}</button>}
        </div>
      </div>
      {tab === "protocols" ? (!d.protocols.length ? <Empty title={tx("Kutilayotgan protokollar yo‘q")} /> : (
        <div className="table-wrap"><table className="table"><tbody>{d.protocols.map((p) => (
          <tr key={p.id} className="clickable" onClick={() => nav(`/protocols/${p.id}`)}>
            <td className="nowrap muted">{fmtShort(p.created_at)}</td>
            <td>{p.match ? <span className="dash-vs"><b className="r">{p.match.home?.name}</b><Crest team={p.match.home} size={22} /><span className="dash-score sm tnum">{p.match.home_score != null ? `${p.match.home_score} : ${p.match.away_score}` : "— : —"}</span><Crest team={p.match.away} size={22} /><b>{p.match.away?.name}</b></span> : <span className="sec">{p.file_name}</span>}</td>
            <td className="right"><Badge tone={p.status === "review" ? "ok" : p.status === "failed" ? "danger" : "info"}>{PROTOCOL[p.status] || p.status}</Badge></td>
          </tr>
        ))}</tbody></table></div>
      )) : !list.length ? <Empty title={tab === "next" ? tx("Rejalashtirilgan matchlar yo‘q") : tx("Natijalar yo‘q")} /> : (
        <div className="table-wrap"><table className="table"><tbody>
          {list.map((m) => row(m, isLive(m) ? <Badge tone="live">{tx("Jonli")}</Badge> : <Badge tone={MATCH_STATUS[m.status]?.tone}>{MATCH_STATUS[m.status]?.label || m.status}</Badge>))}
        </tbody></table></div>
      )}
    </div>
  );
}

// ---------- media plans ----------
function MediaCard({ m }: { m: Dash["media"] }) {
  const p = pct(m.done, m.due);
  return (
    <div className="card dash-card">
      <div className="card-head"><div><h2>{tx("Media rejalar")}</h2><div className="muted small">{tx("Bugungacha bo‘lgan vazifalar bo‘yicha")}</div></div><Link to="/media" className="small b dash-link">{tx("Ochish")} →</Link></div>
      {!m.total ? <Empty title={tx("Media reja hali tuzilmagan")} /> : <>
        <div className="card-pad stack" style={{ gap: 10 }}>
          <div className="row" style={{ alignItems: "baseline" }}><span className="dash-big tnum">{p == null ? "—" : `${p}%`}</span><span className="sec">{tx("{0} / {1} vazifa bajarildi", m.done, m.due)}</span></div>
          {m.groups.map((g) => {
            const gp = pct(g.done, g.due);
            return <div key={g.id} className="row small"><b style={{ width: 70 }} className="nowrap">{g.name}</b><span className="dash-track grow"><i style={{ width: `${Math.max(1, gp ?? 0)}%`, background: toneOf(gp) }} /></span><b className="tnum" style={{ width: 38, textAlign: "right" }}>{gp == null ? "—" : `${gp}%`}</b></div>;
          })}
        </div>
        <div className="dash-sec bt">
          <div className="row"><span className="dash-over grow" style={{ color: m.overdue ? "var(--red-600)" : undefined }}>{tx("Muddati o‘tgan")}</span><Badge tone={m.overdue ? "danger" : "ok"} plain>{m.overdue}</Badge></div>
          {!m.late.length && <span className="muted small">{tx("Hammasi o‘z vaqtida")}</span>}
          {m.late.map((t) => (
            <div key={t.id} className="row small" style={{ alignItems: "flex-start" }}>
              <Crest team={t.team} size={22} />
              <span className="grow"><b>{t.team.name}</b><div className="muted">{t.story && !/stories/i.test(t.short || t.title) ? tx("Stories") + " · " : ""}{t.short || t.title}</div></span>
              <b className="nowrap" style={{ color: "var(--red-600)" }}>{tx("{0} kun", t.days)}</b>
            </div>
          ))}
          {m.overdue > m.late.length && <Link to="/media" className="small b dash-link">{tx("Yana {0} ta", m.overdue - m.late.length)} →</Link>}
        </div>
        {m.report_on && m.report_time && <div className="dash-foot">{tx("Prezidentga hisobot: har kuni {0} · «United MFL Media Control» bot", m.report_time)}</div>}
      </>}
    </div>
  );
}

// ---------- activity and integrations ----------
function ActivityCard({ a, canAudit }: { a: Dash["activity"]; canAudit: boolean }) {
  return (
    <div className="card dash-card">
      <div className="card-head"><h2>{tx("So‘nggi faoliyat")}</h2>{canAudit && <Link to="/audit" className="small b dash-link">{tx("Jurnal")} →</Link>}</div>
      {!a.length ? <Empty title={tx("Hali faoliyat yo‘q")} /> : a.map((x, i) => (
        <div key={i} className="dash-li">
          <span className="avatar" style={{ width: 28, height: 28, fontSize: 11 }}>{(x.user_name || "?").slice(0, 2).toUpperCase()}</span>
          <div className="small grow"><b>{x.user_name || tx("Tizim")}</b> {ACTION[x.action] || x.action} {ENTITY[x.entity] || x.entity}{x.entity_id ? ` #${x.entity_id}` : ""}<div className="muted">{ago(x.created_at)}</div></div>
        </div>
      ))}
    </div>
  );
}
const STATE: Record<Integration["state"], { dot: string; label: string }> = {
  ok: { dot: "green", label: tx("Ishlayapti") }, warn: { dot: "amber", label: tx("Diqqat") }, error: { dot: "red", label: tx("Xato") }, off: { dot: "grey", label: tx("Ulanmagan") },
};
function IntegrationsCard({ list }: { list: Integration[] }) {
  return (
    <div className="card dash-card">
      <div className="card-head"><div><h2>{tx("Botlar va integratsiyalar")}</h2><div className="muted small">{tx("Tashqi xizmatlar holati")}</div></div></div>
      <div className="card-pad stack" style={{ gap: 12 }}>
        {list.map((it) => (
          <div key={it.key} className="row" style={{ alignItems: "flex-start" }}>
            <i className={`dot ${STATE[it.state].dot}`} style={{ marginTop: 6 }} />
            <span className="grow small"><b>{it.name}</b><div className="muted">{it.key === "site" ? tx("Hozir onlayn: {0}", it.detail || "0") : tx(it.detail)}{it.at && it.state === "ok" && ` · ${ago(it.at)}`}</div></span>
            <span className="small sec nowrap">{STATE[it.state].label}</span>
          </div>
        ))}
      </div>
    </div>
  );
}
