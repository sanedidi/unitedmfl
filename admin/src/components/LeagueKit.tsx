import { useEffect, useRef, useState, type PointerEvent as RPointerEvent } from "react";
import { Link } from "react-router";
import { ApiError } from "@/lib/api";
import { fmtDateTime } from "@/lib/format";
import { fmtTokens, leagueApi, type LeagueCrest, type LeagueTeam, type LeagueView } from "@/lib/kit";
import { Badge, Crest, ErrorBox, Loading, useConfirm, useToast } from "@/components/ui";
import { I } from "@/components/Icons";

import { tx } from "@/lib/i18n";
/**
 * AI-servis → Liga formasi: one kit for every team without a kit of its own.
 * 1 · the sample (an approved master of one team), 2 · the template (its crest
 * removed once by the AI, approved by the admin), 3 · the crest box where each
 * team's emblem is put by code.
 */
export function LeagueKitTab() {
  const toast = useToast();
  const confirm = useConfirm();
  const [v, setV] = useState<LeagueView | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [enabled, setEnabled] = useState(false);
  const [crest, setCrest] = useState<LeagueCrest>({ x: 330, y: 700, size: 140, mode: "cut" });
  const [busy, setBusy] = useState("");
  const [err, setErr] = useState<Record<string, string>>({});
  const load = () => leagueApi.get().then(apply).catch(setError);
  function apply(d: LeagueView) {
    setV(d);
    setEnabled(d.kit.enabled);
    setCrest(d.kit.crest);
  }
  useEffect(() => { load(); }, []);
  // the AI works on the template for a few minutes; the teams are rebuilt in the background
  const running = v?.kit.draft_status === "running";
  useEffect(() => {
    if (!running) return;
    const t = setTimeout(() => leagueApi.get().then((d) => setV(d)).catch(() => {}), 4000);
    return () => clearTimeout(t);
  }, [running, v]);
  if (error) return <ErrorBox error={error} retry={() => { setError(null); load(); }} />;
  if (!v) return <Loading />;
  const k = v.kit;
  const dirty = enabled !== k.enabled || JSON.stringify(crest) !== JSON.stringify(k.crest);
  const shown = k.draft_url || k.active_url || k.source_url;

  async function run(key: string, fn: () => Promise<LeagueView>, ok?: string) {
    setBusy(key);
    setErr({});
    try {
      const d = await fn();
      if (key === "save") apply(d);
      else setV(d);
      if (ok) toast(ok);
    } catch (e) {
      if (e instanceof ApiError) setErr(e.fields);
      toast(e instanceof Error ? e.message : tx("Xato"), "error");
    } finally {
      setBusy("");
    }
  }
  async function erase() {
    if (dirty) { // the AI cleans the saved box: save the frame first
      toast(tx("Avval gerb ramkasini saqlang"), "error");
      return;
    }
    if (k.active_url && !(await confirm({ title: tx("Shablonni qayta tozalash"), text: tx("AI namunadagi gerbni yana bir bor olib tashlaydi. Yangi shablon tasdiqlanguncha jamoalar hozirgisida qoladi."), ok: tx("Boshlash") }))) return;
    run("erase", leagueApi.erase, tx("AI gerbni olib tashlamoqda — 1–4 daqiqa"));
  }
  async function pickSource(id: number) {
    if (k.draft_url && !(await confirm({ title: tx("Namunani almashtirish"), text: tx("Tekshirilmagan shablon o‘chadi."), ok: tx("Almashtirish") }))) return;
    run("source", () => leagueApi.source(id), tx("Namuna tanlandi — endi gerb ramkasini joylang"));
  }
  const counts = v.teams.reduce<Record<string, number>>((a, t) => ({ ...a, [t.state]: (a[t.state] || 0) + 1 }), {});

  return (
    <div className="edit-layout">
      <div className="stack" style={{ gap: 24 }}>
        <div className="card">
          <div className="card-head"><h3>{tx("Liga formasi")}</h3><span className="muted small">{tx("Hamma jamoalar uchun · faqat gerb almashadi")}</span></div>
          <div className="card-pad stack" style={{ gap: 18 }}>
            <label className="toggle-row">
              <span><b>{tx("O‘z formasi yo‘q jamoalarga qo‘llash")}</b>
                <small>{k.active_url
                  ? tx("Jamoa o‘z formasini yuklasa — o‘z formasi ishlatiladi. Uni o‘chirsa — yana liga formasi.")
                  : tx("Avval shablonni tayyorlang va tasdiqlang (2-qadam)")}</small></span>
              <input type="checkbox" className="switch" checked={enabled} disabled={!k.active_url} onChange={(e) => setEnabled(e.target.checked)} />
            </label>
            {err.enabled && <span className="small danger-text">{err.enabled}</span>}

            <div className="league-steps">
              <figure>
                <figcaption>{tx("1 · Namuna")}</figcaption>
                {k.source_url
                  ? <a href={k.source_url} target="_blank" rel="noopener noreferrer"><img src={k.source_url} alt={tx("Namuna")} /></a>
                  : <div className="league-empty">{tx("Namuna tanlanmagan")}</div>}
                <select className="input input-sm" value={k.source_team_id ?? ""} disabled={!!busy || running} onChange={(e) => e.target.value && pickSource(Number(e.target.value))} aria-label={tx("Namuna jamoa")}>
                  <option value="">{v.sources.length ? tx("Jamoani tanlang…") : tx("Tasdiqlangan etaloni bor jamoa yo‘q")}</option>
                  {v.sources.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
                </select>
                <span className="muted small">{tx("O‘z formasi va tasdiqlangan etaloni bor jamoa. Uning homiylari hamma jamoaga o‘tadi.")}</span>
              </figure>

              <figure>
                <figcaption className="row" style={{ gap: 6 }}>{tx("2 · Shablon")}
                  {k.draft_status === "draft" ? <Badge tone="warn">{tx("Tekshiring")}</Badge> : k.active_url ? <Badge tone="ok">{tx("Tasdiqlangan")}</Badge> : null}
                </figcaption>
                {running ? (
                  <div className="league-empty"><span className="spinner" /><span>{tx("AI gerbni olib tashlamoqda…")}</span></div>
                ) : k.draft_url || k.active_url ? (
                  <a href={k.draft_url || k.active_url} target="_blank" rel="noopener noreferrer"><img src={k.draft_url || k.active_url} alt={tx("Shablon")} /></a>
                ) : (
                  <div className="league-empty">{tx("Gerbsiz shablon hali yo‘q")}</div>
                )}
                {k.draft_status === "error" && <div className="alert danger small"><I.alert size={14} /><span>{k.draft_error || tx("Shablonni yaratib bo‘lmadi")}</span></div>}
                {k.draft_status === "draft" ? (
                  <div className="row wrap" style={{ gap: 8 }}>
                    <button type="button" className="btn btn-primary btn-sm" disabled={!!busy} onClick={() => run("approve", leagueApi.approve, tx("Shablon tasdiqlandi — jamoalar yig‘ilmoqda"))}><I.check size={14} /> {tx("Tasdiqlash")}</button>
                    <button type="button" className="btn btn-sm" disabled={!!busy} onClick={() => run("discard", leagueApi.discard)}>{tx("Bekor qilish")}</button>
                  </div>
                ) : (
                  <button type="button" className="btn btn-sm" disabled={!k.source_url || !!busy || running || !v.ai} onClick={erase}>
                    ✦ {k.active_url ? tx("Shablonni qayta tozalash (AI)") : tx("Gerbni olib tashlash (AI)")}
                  </button>
                )}
                <span className="muted small">{k.draft_status === "draft"
                  ? tx("Gerb o‘rnini kattalashtirib tekshiring. Ramkadan tashqaridagi hamma piksel namunadan olingan — homiylar o‘zgarmagan.")
                  : k.approved_at ? tx("Tasdiqlangan: {0}{1}", fmtDateTime(k.approved_at), k.approved_by ? " · " + k.approved_by : "") : tx("AI faqat gerb ramkasi atrofini qayta chizadi, bir marta.")}</span>
              </figure>

              <figure>
                <figcaption>{tx("3 · Gerb joyi")}</figcaption>
                {shown && k.width > 0
                  ? <CrestEditor src={shown} width={k.width} height={k.height} crest={crest} onChange={setCrest} />
                  : <div className="league-empty">{tx("Namuna tanlangach ramka chiqadi")}</div>}
                <span className="muted small">{tx("Ramkani gerb ustiga sudrang, burchagidan kattalashtiring. AI shu joyni tozalaydi, keyin shu joyga har jamoaning emblemasi qo‘yiladi.")}</span>
              </figure>
            </div>

            <div className="row wrap" style={{ gap: 12, alignItems: "flex-end" }}>
              {(["x", "y", "size"] as const).map((f) => (
                <label key={f} className="stack" style={{ gap: 4 }}>
                  <span className="small muted">{f === "size" ? tx("O‘lcham, px") : f.toUpperCase() + ", px"}</span>
                  <input className="input input-sm" type="number" style={{ width: 110 }} value={crest[f]} min={0}
                    onChange={(e) => setCrest({ ...crest, [f]: Math.max(0, Math.round(Number(e.target.value) || 0)) })} />
                </label>
              ))}
              <label className="stack" style={{ gap: 4 }}>
                <span className="small muted">{tx("Emblema foni")}</span>
                <select className="input input-sm" value={crest.mode} onChange={(e) => setCrest({ ...crest, mode: e.target.value as LeagueCrest["mode"] })}>
                  <option value="cut">{tx("Tekis fon olib tashlanadi")}</option>
                  <option value="asis">{tx("Emblema o‘zgarishsiz")}</option>
                </select>
              </label>
              <div className="grow" />
              <button type="button" className="btn btn-primary" disabled={!dirty || !!busy} onClick={() => run("save", () => leagueApi.save({ enabled, crest }), tx("Saqlandi — jamoalar yangilanmoqda"))}>
                {busy === "save" ? tx("Saqlanmoqda…") : tx("Saqlash va qo‘llash")}
              </button>
            </div>
            {err.crest && <span className="small danger-text">{err.crest}</span>}
          </div>
        </div>

        <div className="card">
          <div className="card-head"><h3>{tx("Jamoalar — natija")}</h3>
            <span className="muted small">{tx("{0} jamoa · {1} liga formasida · {2} o‘z formasi · {3} gerbsiz", v.teams.length, counts.league || 0, counts.own || 0, counts.nocrest || 0)}</span>
          </div>
          <div className="card-pad stack" style={{ gap: 12 }}>
            <div className="league-grid">
              {v.teams.map((t) => <TeamTile key={t.id} t={t} />)}
            </div>
            <div className="note-box small">{tx("«Gerb yo‘q» — jamoaga emblema yuklanmagan: liga formasi yaratilmaydi, o‘yinchilar kiyintirilmaydi. Emblema yuklansa — darhol yaratiladi.")}</div>
          </div>
        </div>
      </div>

      <aside className="stack" style={{ gap: 24 }}>
        <div className="card">
          <div className="card-head"><h3>{tx("Qanday ishlaydi")}</h3></div>
          <ol className="league-how card-pad">
            <li>{tx("Namuna rasmidan AI gerbni bir marta olib tashlaydi — siz shablonni tasdiqlaysiz.")}</li>
            <li>{tx("Har jamoaning etaloni = shablon + jamoa emblemasi. Kod bilan qo‘yiladi, AI emas: homiylar va gerb hech qachon buzilmaydi.")}</li>
            <li>{tx("Etalon avtomatik tasdiqlanadi; «forma yuklanganda avtomatik» yoqilgan bo‘lsa, o‘yinchilar navbatga qo‘yiladi.")}</li>
            <li>{tx("Emblema yoki shablon o‘zgarsa — etalonlar qayta yig‘iladi, eski rasmlar «eskirgan» bo‘ladi.")}</li>
          </ol>
        </div>
        <div className="card">
          <div className="card-head"><h3>{tx("Xarajat")}</h3><span className="muted small">{tx("token")}</span></div>
          <div className="kv-list">
            <div><span>{tx("Shablonni tozalash")}</span><span>{k.usage?.total_tokens ? fmtTokens(k.usage.total_tokens) : tx("bir marta")}</span></div>
            <div><span>{tx("Gerbni joylash (har jamoa)")}</span><span>{tx("0 — kod")}</span></div>
            <div><span>{tx("Forma pasporti")}</span><span>{tx("namunadan, umumiy")}</span></div>
            <div><span>{tx("O‘yinchi rasmi")}</span><span>{tx("o‘zgarmaydi")}</span></div>
          </div>
        </div>
      </aside>
    </div>
  );
}

const STATE: Record<LeagueTeam["state"], [string, string]> = {
  league: [tx("Liga formasi"), "ok"],
  own: [tx("O‘z formasi"), ""],
  nocrest: [tx("Gerb yo‘q"), "warn"],
  error: [tx("Xato"), "danger"],
  off: [tx("Formasiz"), ""],
};

function TeamTile({ t }: { t: LeagueTeam }) {
  const [label, tone] = STATE[t.state];
  return (
    <Link to={`/teams/${t.id}`} className="league-tile" title={t.error || undefined}>
      {t.etalon_url
        ? <img src={t.etalon_url} alt="" loading="lazy" />
        : <div className="league-tile-empty"><Crest team={{ id: t.id, name: t.name, crest_url: t.crest_url }} size={40} /></div>}
      <b className="ellipsis">{t.name}</b>
      <Badge tone={tone}>{label}</Badge>
    </Link>
  );
}

/** The template with the crest box: drag to move, the corner to resize. */
function CrestEditor({ src, width, height, crest, onChange }: { src: string; width: number; height: number; crest: LeagueCrest; onChange: (c: LeagueCrest) => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const drag = useRef<{ kind: "move" | "size"; px: number; py: number; start: LeagueCrest } | null>(null);
  const clamp = (c: LeagueCrest): LeagueCrest => {
    const size = Math.min(Math.max(16, Math.round(c.size)), width, height);
    return { ...c, size, x: Math.min(Math.max(0, Math.round(c.x)), width - size), y: Math.min(Math.max(0, Math.round(c.y)), height - size) };
  };
  function down(kind: "move" | "size", e: RPointerEvent) {
    e.preventDefault();
    e.stopPropagation();
    (e.target as Element).setPointerCapture(e.pointerId);
    drag.current = { kind, px: e.clientX, py: e.clientY, start: crest };
  }
  function move(e: RPointerEvent) {
    const d = drag.current;
    const box = ref.current?.getBoundingClientRect();
    if (!d || !box) return;
    const k = width / box.width; // screen px → template px
    const dx = (e.clientX - d.px) * k, dy = (e.clientY - d.py) * k;
    onChange(clamp(d.kind === "move" ? { ...d.start, x: d.start.x + dx, y: d.start.y + dy } : { ...d.start, size: d.start.size + Math.max(dx, dy) }));
  }
  const pct = (n: number, of: number) => `${(n / of) * 100}%`;
  return (
    <div ref={ref} className="crest-editor" style={{ aspectRatio: `${width} / ${height}` }} onPointerMove={move} onPointerUp={() => (drag.current = null)}>
      <img src={src} alt={tx("Gerb joyi")} draggable={false} />
      <div className="crest-box" style={{ left: pct(crest.x, width), top: pct(crest.y, height), width: pct(crest.size, width), height: pct(crest.size, height) }}
        onPointerDown={(e) => down("move", e)} role="slider" aria-label={tx("Gerb ramkasi")} aria-valuetext={`${crest.x}, ${crest.y}, ${crest.size}`}>
        <span className="crest-tag">{tx("Gerb")}</span>
        <span className="crest-handle" onPointerDown={(e) => down("size", e)} />
      </div>
    </div>
  );
}
