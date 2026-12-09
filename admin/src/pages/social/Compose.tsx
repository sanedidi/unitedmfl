import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { api, uploadWithProgress } from "@/lib/api";
import { useLoad } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { fmtBytes } from "@/lib/format";
import { PageHead } from "@/components/Layout";
import { ErrorBox, Field, Loading, useToast } from "@/components/ui";
import { I } from "@/components/Icons";
import {
  accountOK, bestFormat, chars, errText, fmtDur, FORMAT_LABEL, FORMATS, formatProblem, handle, isPrivate, LIMITS,
  PLATFORM_NAME, PLATFORMS, tashkentISO, tashkentParts, TT_PRIVACY, videoMeta, YT_PRIVACY,
  type Account, type Accounts, type Creator, type Media, type Platform, type Post,
} from "@/lib/social";
import { ApiError } from "@/lib/api";
import { Card, PlatformIcon, Seg, Toggle } from "./parts";

/* P2 · Yangi post — media, umumiy matn, platformalar va format, vaqt. */

type TS = { enabled: boolean; format: string; own: boolean; caption: string; title: string; options: Record<string, any> };
type Item = { key: string; media?: Media; name: string; size: number; progress?: number; error?: string; preview?: string };
type Opts = { matches: { id: number; label: string }[]; teams: { id: number; label: string }[] };

const DEFAULTS: Record<Platform, TS> = {
  instagram: { enabled: true, format: "reels", own: false, caption: "", title: "", options: { share_to_feed: true } },
  youtube: { enabled: true, format: "shorts", own: false, caption: "", title: "", options: { privacy: "public", playlist_id: "", made_for_kids: false } },
  tiktok: { enabled: true, format: "video", own: false, caption: "", title: "", options: { privacy: "", allow_comment: true, allow_duet: true, allow_stitch: true, brand_content: false, brand_organic: false } },
};

let seq = 0;

export function SocialCompose() {
  const { id } = useParams();
  const [sp] = useSearchParams();
  const copy = sp.get("copy");
  const src = id || copy;
  const post = useLoad(() => (src ? api.get<Post>(`/admin/social/posts/${src}`) : Promise.resolve(null)), [src]);
  const accts = useLoad(() => api.get<Accounts>("/admin/social/accounts"), []);
  const opts = useLoad(() => api.get<Opts>("/admin/social/options"), []);
  const err = post.error || accts.error;
  const title = id ? tx("Postni tahrirlash") : tx("Yangi post");
  if (err) return <><PageHead title={title} /><div className="card card-pad"><ErrorBox error={err} retry={() => { post.reload(); accts.reload(); }} /></div></>;
  if (post.loading || !accts.data) return <><PageHead title={title} /><Loading /></>;
  return <Composer key={src || "new"} editId={id ? Number(id) : 0} from={post.data || null} accts={accts.data} opts={opts.data} />;
}

function Composer({ editId, from, accts, opts }: { editId: number; from: Post | null; accts: Accounts; opts?: Opts }) {
  const nav = useNavigate();
  const toast = useToast();
  const acct = (p: Platform) => accts.accounts.find((a) => a.platform === p);
  const [items, setItems] = useState<Item[]>(() => (from?.media || []).map((m) => ({ key: `m${seq++}`, media: m, name: m.name, size: m.size })));
  const [caption, setCaption] = useState(from?.caption || "");
  const [matchId, setMatchId] = useState<number | null>(from?.match?.id ?? null);
  const [teamId, setTeamId] = useState<number | null>(from?.team?.id ?? null);
  const [cover, setCover] = useState((from?.cover_ms || 0) / 1000);
  const [ts, setTs] = useState<Record<Platform, TS>>(() => {
    const out = {} as Record<Platform, TS>;
    for (const p of PLATFORMS) {
      const t = from?.targets.find((x) => x.platform === p);
      const a = acct(p);
      out[p] = t
        ? { enabled: true, format: t.format, own: t.caption !== null, caption: t.caption || "", title: t.title, options: { ...DEFAULTS[p].options, ...t.options } }
        : { ...DEFAULTS[p], options: { ...DEFAULTS[p].options }, enabled: from ? false : accountOK(a) };
    }
    return out;
  });
  const now = tashkentParts(new Date(Date.now() + 3600e3));
  const sched = from?.scheduled_at && new Date(from.scheduled_at).getTime() > Date.now() ? tashkentParts(new Date(from.scheduled_at)) : null;
  const [when, setWhen] = useState<"now" | "schedule">(sched ? "schedule" : "now");
  const [date, setDate] = useState(sched?.date || now.date);
  const [time, setTime] = useState(sched?.time || now.time);
  const [busy, setBusy] = useState<"" | "draft" | "go">("");
  const [fields, setFields] = useState<Record<string, string>>({});
  const [error, setError] = useState("");

  const media = items.filter((i) => i.media).map((i) => i.media!);
  const uploading = items.some((i) => !i.media && !i.error);
  const video = media.find((m) => m.kind === "video");

  // keep each platform on a format that fits the files
  useEffect(() => {
    setTs((cur) => {
      let changed = false;
      const next = { ...cur };
      for (const p of PLATFORMS) {
        const f = bestFormat(p, cur[p].format, media);
        // nothing on this platform takes these files (YouTube with photos): switch it off
        const none = media.length > 0 && FORMATS[p].every((x) => formatProblem(p, x, media));
        if (none && cur[p].enabled) { next[p] = { ...cur[p], enabled: false, format: f }; changed = true; continue; }
        if (f !== cur[p].format) { next[p] = { ...cur[p], format: f }; changed = true; }
      }
      return changed ? next : cur;
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [media.map((m) => m.url).join("|")]);

  const tt = acct("tiktok");
  const yt = acct("youtube");
  const creator = useLoad(() => (accountOK(tt) && ts.tiktok.enabled ? api.get<Creator>("/admin/social/tiktok/creator") : Promise.resolve(null)), [ts.tiktok.enabled]);
  const playlists = useLoad(() => (accountOK(yt) && ts.youtube.enabled ? api.get<{ id: string; title: string }[]>("/admin/social/youtube/playlists") : Promise.resolve([])), [ts.youtube.enabled]);

  const set = (p: Platform, patch: Partial<TS>) => setTs((c) => ({ ...c, [p]: { ...c[p], ...patch } }));
  const setOpt = (p: Platform, k: string, v: any) => setTs((c) => ({ ...c, [p]: { ...c[p], options: { ...c[p].options, [k]: v } } }));

  // ---------- files ----------
  const fileRef = useRef<HTMLInputElement>(null);
  async function addFiles(files: FileList | null) {
    if (!files) return;
    for (const f of Array.from(files)) {
      const key = `u${seq++}`;
      const isVideo = f.type.startsWith("video/") || /\.(mp4|mov)$/i.test(f.name);
      setItems((c) => [...c, { key, name: f.name, size: f.size, progress: 0 }]);
      try {
        const meta = isVideo ? await videoMeta(f) : null;
        const m = await uploadWithProgress<Media>("/admin/social/media", f, (share) => setItems((c) => c.map((i) => (i.key === key ? { ...i, progress: share } : i))),
          undefined, undefined, meta ? { width: String(meta.width), height: String(meta.height), duration: String(meta.duration) } : undefined);
        setItems((c) => c.map((i) => (i.key === key ? { ...i, media: m, progress: 1 } : i)));
      } catch (e) {
        setItems((c) => c.map((i) => (i.key === key ? { ...i, error: errText(e) } : i)));
      }
    }
    if (fileRef.current) fileRef.current.value = "";
  }
  const move = (key: string, d: number) => setItems((c) => {
    const i = c.findIndex((x) => x.key === key);
    const j = i + d;
    if (i < 0 || j < 0 || j >= c.length) return c;
    const n = [...c];
    [n[i], n[j]] = [n[j], n[i]];
    return n;
  });

  // ---------- checks ----------
  type Check = { p?: Platform; level: "ok" | "warn" | "err"; title: string; text: string };
  const checks = useMemo<Check[]>(() => {
    const out: Check[] = [];
    if (!media.length) out.push({ level: "err", title: tx("Media yo‘q"), text: tx("Video yoki rasm yuklang") });
    const on = PLATFORMS.filter((p) => ts[p].enabled);
    if (!on.length) out.push({ level: "err", title: tx("Platforma tanlanmagan"), text: tx("Kamida bitta platformani yoqing") });
    for (const p of on) {
      const t = ts[p];
      const a = acct(p);
      const cap = t.own ? t.caption : caption;
      const fl = FORMAT_LABEL[t.format];
      if (!accountOK(a)) { out.push({ p, level: "err", title: tx("{0} — akkaunt", PLATFORM_NAME[p]), text: a?.connected ? tx("Akkauntni qayta ulang") : tx("Akkaunt ulanmagan") }); continue; }
      const prob = media.length ? formatProblem(p, t.format, media) : "";
      if (prob) { out.push({ p, level: "err", title: `${fl}`, text: prob }); continue; }
      const max = p === "youtube" ? LIMITS.ytDesc : p === "tiktok" ? LIMITS.ttCaption : LIMITS.igCaption;
      if (chars(cap) > max) { out.push({ p, level: "err", title: fl, text: tx("Matn {0} belgidan oshmasin", max) }); continue; }
      if (p === "youtube" && !t.title.trim()) { out.push({ p, level: "err", title: fl, text: tx("Sarlavha majburiy") }); continue; }
      if (p === "youtube" && chars(t.title) > LIMITS.ytTitle) { out.push({ p, level: "err", title: fl, text: tx("Sarlavha 100 belgidan oshmasin") }); continue; }
      if (p === "tiktok") {
        const ci = creator.data;
        if (!isPrivate(a) && !t.options.privacy) { out.push({ p, level: "err", title: fl, text: tx("«Kim ko‘radi»ni tanlang") }); continue; }
        if (t.options.brand_content && (isPrivate(a) || t.options.privacy === "SELF_ONLY")) { out.push({ p, level: "err", title: fl, text: tx("Brendli kontent «Faqat men» bo‘la olmaydi") }); continue; }
        if (ci && video && t.format === "video" && ci.max_duration_sec && video.duration > ci.max_duration_sec) { out.push({ p, level: "err", title: fl, text: tx("TikTok bu akkauntga {0} soniyagacha video ruxsat beradi", ci.max_duration_sec) }); continue; }
      }
      if (isPrivate(a)) { out.push({ p, level: "warn", title: tx("{0} — shaxsiy bo‘lib chiqadi", fl), text: tx("Ilova hali audit qilinmagan: post «Faqat men» rejimida joylanadi.") }); continue; }
      if (p === "instagram" && t.format === "stories" && cap) { out.push({ p, level: "warn", title: tx("Stories — matnsiz"), text: tx("Stories’da matn chiqmaydi (Instagram qoidasi)") }); continue; }
      if (p === "tiktok" && t.format === "photo") { out.push({ p, level: "warn", title: tx("Foto — domen"), text: tx("TikTok rasmlarni saytdan o‘zi yuklab oladi: domen TikTok kabinetida tasdiqlangan bo‘lishi kerak") }); continue; }
      const detail = video && t.format !== "post" && t.format !== "photo" ? `${video.width && video.height ? (video.width > video.height ? "16:9" : video.width === video.height ? "1:1" : "9:16") + ", " : ""}${fmtDur(video.duration)}` : tx("{0} ta fayl", media.length);
      out.push({ p, level: "ok", title: tx("{0} — tayyor", fl), text: detail + (p === "youtube" ? tx(". Kvota: bugun {0} / 100 yuklash.", accts.used_24h.youtube || 0) : p === "instagram" ? tx(". Bugun {0} / 100 post.", accts.used_24h.instagram || 0) : "") });
    }
    if (when === "schedule") {
      const iso = tashkentISO(date, time);
      if (!iso) out.push({ level: "err", title: tx("Vaqt"), text: tx("Sana va vaqtni tanlang") });
      else if (new Date(iso).getTime() < Date.now() - 60000) out.push({ level: "warn", title: tx("Vaqt o‘tib ketgan"), text: tx("Post darhol chiqadi") });
    }
    return out;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ts, caption, media.map((m) => m.url).join("|"), creator.data, when, date, time]);
  const blocking = checks.some((c) => c.level === "err") || uploading;
  const enabled = PLATFORMS.filter((p) => ts[p].enabled);

  // ---------- save ----------
  async function save(action: "draft" | "go") {
    setBusy(action); setError(""); setFields({});
    const body = {
      caption, media, cover_ms: Math.round(cover * 1000), match_id: matchId, team_id: teamId,
      action: action === "draft" ? "draft" : when === "now" ? "now" : "schedule",
      scheduled_at: when === "schedule" ? tashkentISO(date, time) : null,
      targets: enabled.map((p) => {
        const t = ts[p];
        const o = { ...t.options };
        if (p === "tiktok" && !o.privacy) delete o.privacy;
        if (p === "youtube" && !o.playlist_id) delete o.playlist_id;
        return { platform: p, format: t.format, caption: t.own ? t.caption : null, title: p === "youtube" ? t.title : "", options: o };
      }),
    };
    try {
      const saved = editId ? await api.put<Post>(`/admin/social/posts/${editId}`, body) : await api.post<Post>("/admin/social/posts", body);
      toast(action === "draft" ? tx("Qoralama saqlandi") : when === "now" ? tx("Post navbatga qo‘yildi — bir necha daqiqada chiqadi") : tx("Post rejalashtirildi"));
      nav(`/social/${saved.id}`);
    } catch (e) {
      if (e instanceof ApiError && Object.keys(e.fields).length) setFields(e.fields);
      setError(errText(e));
    } finally { setBusy(""); }
  }

  const goLabel = when === "now" ? tx("Joylash · {0} platforma", enabled.length) : tx("Rejalashtirish · {0} platforma", enabled.length);
  return (
    <>
      <PageHead pre={<><Link to="/social">{tx("Ijtimoiy tarmoqlar")}</Link>{" / "}{editId ? tx("Tahrirlash") : tx("Yangi post")}</>}
        title={editId ? tx("Postni tahrirlash") : tx("Yangi post")} actions={<>
          <button className="btn" disabled={!!busy || uploading} onClick={() => save("draft")}>{busy === "draft" ? tx("Saqlanmoqda…") : tx("Qoralama saqlash")}</button>
          <button className="btn btn-primary" disabled={!!busy || blocking} onClick={() => save("go")} title={blocking ? tx("Tekshiruvdagi xatolarni tuzating") : undefined}>{busy === "go" ? tx("Yuborilmoqda…") : goLabel}</button>
        </>} />
      {error && <div className="alert danger" style={{ marginBottom: 16 }}><I.alert size={16} /><div>{error}</div></div>}
      <div className="soc-cols">
        <div className="stack" style={{ gap: 16, minWidth: 0 }}>
          <Card title={tx("1. Media")} sub={tx("Video yoki rasm(lar). Format tanlash uchun o‘lcham va davomiylik avtomatik aniqlanadi.")}>
            <div className="stack" style={{ gap: 14 }}>
              {items.length > 0 && (
                <div className="soc-media">
                  {items.map((it, i) => (
                    <div key={it.key} className={`soc-mtile${it.error ? " err" : ""}`}>
                      <div className="soc-mprev">
                        {it.media?.kind === "video" ? <video src={`${it.media.url}#t=${cover || 0.5}`} muted preload="metadata" />
                          : it.media ? <img src={it.media.url} alt="" />
                          : <span className="muted small">{it.error ? "!" : `${Math.round((it.progress || 0) * 100)}%`}</span>}
                        {it.media?.kind === "video" && <span className="soc-mbadge">▶ {fmtDur(it.media.duration)}</span>}
                      </div>
                      <div className="stack" style={{ gap: 4, minWidth: 0 }}>
                        <b className="ellipsis small">{it.name}</b>
                        {it.media ? (
                          <div className="soc-meta">
                            {it.media.width > 0 && <span>{it.media.width}×{it.media.height}</span>}
                            {it.media.kind === "video" && it.media.width > 0 && <span>{it.media.width > it.media.height ? tx("gorizontal") : it.media.width === it.media.height ? tx("kvadrat") : tx("vertikal")}</span>}
                            <span>{fmtBytes(it.media.size)}</span>
                          </div>
                        ) : it.error ? <span className="danger-text small">{it.error}</span>
                          : <div className="progress"><i style={{ width: `${Math.round((it.progress || 0) * 100)}%` }} /></div>}
                        <div className="row" style={{ gap: 4 }}>
                          {items.length > 1 && <button type="button" className="btn btn-ghost btn-sm btn-icon" aria-label={tx("Chapga")} disabled={i === 0} onClick={() => move(it.key, -1)}><I.back size={14} /></button>}
                          {items.length > 1 && <button type="button" className="btn btn-ghost btn-sm btn-icon" aria-label={tx("O‘ngga")} disabled={i === items.length - 1} onClick={() => move(it.key, 1)}><I.arrow size={14} /></button>}
                          <button type="button" className="btn btn-ghost btn-sm" onClick={() => setItems((c) => c.filter((x) => x.key !== it.key))}><I.trash size={14} />{" "}{tx("Olib tashlash")}</button>
                        </div>
                      </div>
                    </div>
                  ))}
                </div>
              )}
              {fields.media && <span className="danger-text small">{fields.media}</span>}
              <div className={items.length ? "row wrap" : "dropzone"} onClick={items.length ? undefined : () => fileRef.current?.click()}
                onDragOver={(e) => e.preventDefault()} onDrop={(e) => { e.preventDefault(); addFiles(e.dataTransfer.files); }}>
                {items.length ? (
                  <button type="button" className="btn" onClick={() => fileRef.current?.click()}><I.plus size={16} />{" "}{tx("Fayl qo‘shish (karusel / foto)")}</button>
                ) : (
                  <div className="stack" style={{ gap: 6, alignItems: "center" }}>
                    <I.upload size={22} />
                    <b>{tx("Video yoki rasmlarni shu yerga tashlang")}</b>
                    <span className="muted small">{tx("MP4/MOV video yoki JPG, PNG, WebP rasm. Reels/Shorts/TikTok uchun vertikal 9:16 video.")}</span>
                  </div>
                )}
              </div>
              {video && media.length === 1 && video.duration > 1 && (
                <Field label={tx("Muqova kadri: {0}", fmtDur(cover) || "0:00")} hint={tx("Instagram Reels va TikTok shu kadrni muqova qiladi; YouTube o‘zi tanlaydi.")}>
                  <input type="range" min={0} max={Math.max(0, Math.floor(video.duration - 0.5))} step={0.5} value={cover} onChange={(e) => setCover(Number(e.target.value))} />
                </Field>
              )}
              <input ref={fileRef} type="file" hidden multiple accept="video/mp4,video/quicktime,.mov,image/jpeg,image/png,image/webp" onChange={(e) => addFiles(e.target.files)} />
            </div>
          </Card>

          <Card title={tx("2. Umumiy matn")} sub={tx("Barcha platformalarga ketadi. Har bir platformada alohida matn yozish mumkin (pastda).")}>
            <div className="stack" style={{ gap: 14 }}>
              <Field label={tx("Matn")} error={fields.caption} hint={tx("{0} belgi · Instagram va TikTok cheklovi 2200, YouTube tavsifi 5000", chars(caption))}>
                <textarea className="textarea" rows={5} value={caption} onChange={(e) => setCaption(e.target.value)} placeholder={tx("Gol! 3-tur eng chiroyli lahzasi ⚽ #UnitedMFL")} />
              </Field>
              <div className="form-grid">
                <Field label={tx("Match")} error={fields.match_id}>
                  <select className="select" value={matchId ?? ""} onChange={(e) => setMatchId(e.target.value ? Number(e.target.value) : null)}>
                    <option value="">{tx("Tanlanmagan")}</option>
                    {from?.match && !opts?.matches.some((m) => m.id === from.match!.id) && <option value={from.match.id}>{from.match.label}</option>}
                    {opts?.matches.map((m) => <option key={m.id} value={m.id}>{m.label}</option>)}
                  </select>
                </Field>
                <Field label={tx("Jamoa (ixtiyoriy)")}>
                  <select className="select" value={teamId ?? ""} onChange={(e) => setTeamId(e.target.value ? Number(e.target.value) : null)}>
                    <option value="">{tx("Tanlanmagan")}</option>
                    {opts?.teams.map((t) => <option key={t.id} value={t.id}>{t.label}</option>)}
                  </select>
                </Field>
              </div>
              <span className="muted small">{tx("Match tanlansa, post match sahifasidagi «Ijtimoiy tarmoqlarda» blokida ko‘rinadi va hisobotlarda match bo‘yicha guruhlanadi.")}</span>
            </div>
          </Card>

          <Card title={tx("3. Platformalar va format")} sub={tx("Har bir platforma uchun qayerga va qanday chiqishini tanlang.")}>
            <div className="stack" style={{ gap: 14 }}>
              {PLATFORMS.map((p) => (
                <PlatformBlock key={p} p={p} t={ts[p]} a={acct(p)} media={media} caption={caption} err={fields[`targets.${p}`]}
                  set={(patch) => set(p, patch)} setOpt={(k, v) => setOpt(p, k, v)}
                  creator={p === "tiktok" ? creator.data || null : null} creatorErr={p === "tiktok" && creator.error ? errText(creator.error) : ""}
                  playlists={p === "youtube" ? playlists.data || [] : []} />
              ))}
            </div>
          </Card>
        </div>

        <aside className="stack" style={{ gap: 16 }}>
          <Card title={tx("Qachon chiqadi")}>
            <div className="stack" style={{ gap: 12 }}>
              <label className="radio-line"><input type="radio" checked={when === "now"} onChange={() => setWhen("now")} /><span>{tx("Hozir joylash")}</span></label>
              <label className="radio-line"><input type="radio" checked={when === "schedule"} onChange={() => setWhen("schedule")} /><span>{tx("Rejalashtirish")}</span></label>
              {when === "schedule" && (
                <div className="form-grid">
                  <Field label={tx("Sana")} error={fields.scheduled_at}><input className="input" type="date" value={date} onChange={(e) => setDate(e.target.value)} /></Field>
                  <Field label={tx("Vaqt")}><input className="input" type="time" value={time} onChange={(e) => setTime(e.target.value)} /></Field>
                </div>
              )}
              <span className="muted small">{tx("Toshkent vaqti (UTC+5). Barcha platformalarga bir vaqtda yuboriladi.")}</span>
            </div>
          </Card>
          <Card title={tx("Tekshiruv")}>
            <div className="stack" style={{ gap: 10 }}>
              {checks.map((c, i) => (
                <div key={i} className="soc-check">
                  <span className={`soc-ck ${c.level}`}>{c.level === "ok" ? "✓" : c.level === "warn" ? "!" : "✕"}</span>
                  {c.p && <PlatformIcon p={c.p} size={16} />}
                  <div className="stack" style={{ gap: 2, minWidth: 0 }}><b className="small">{c.title}</b><span className="muted small">{c.text}</span></div>
                </div>
              ))}
              {uploading && <span className="muted small">{tx("Fayl yuklanmoqda…")}</span>}
            </div>
          </Card>
          {enabled.length > 0 && (
            <Card title={tx("Har platformada")}>
              <div className="stack" style={{ gap: 8 }}>
                {enabled.map((p) => {
                  const t = ts[p];
                  const a = acct(p);
                  const what = p === "youtube" ? (t.own ? tx("Sarlavha + o‘z tavsifi") : tx("Sarlavha + umumiy matn")) : t.own ? tx("O‘z matni · {0} belgi", chars(t.caption)) : tx("Umumiy matn · {0} belgi", chars(caption));
                  const who = p === "tiktok" ? ` · ${isPrivate(a) ? TT_PRIVACY.SELF_ONLY : TT_PRIVACY[t.options.privacy] || "—"}` : p === "youtube" ? ` · ${YT_PRIVACY[t.options.privacy]}` : "";
                  return (
                    <div key={p} className="row" style={{ gap: 8 }}>
                      <PlatformIcon p={p} size={16} /><b className="small">{FORMAT_LABEL[t.format]}</b>
                      <span className="grow muted small" style={{ textAlign: "right" }}>{what}{who}</span>
                    </div>
                  );
                })}
              </div>
            </Card>
          )}
        </aside>
      </div>
    </>
  );
}

function PlatformBlock({ p, t, a, media, caption, err, set, setOpt, creator, creatorErr, playlists }: {
  p: Platform; t: TS; a?: Account; media: Media[]; caption: string; err?: string;
  set: (patch: Partial<TS>) => void; setOpt: (k: string, v: any) => void;
  creator: Creator | null; creatorErr: string; playlists: { id: string; title: string }[];
}) {
  const ok = accountOK(a);
  const priv = isPrivate(a);
  const on = t.enabled && ok;
  const fmtOpts = FORMATS[p].map((f) => ({ v: f, label: FORMAT_LABEL[f], why: media.length ? formatProblem(p, f, media) : "" }));
  return (
    <div className={`soc-pblock${on ? "" : " off"}`}>
      <div className="row" style={{ gap: 10 }}>
        <PlatformIcon p={p} size={24} />
        <div className="grow stack" style={{ gap: 1 }}>
          <b>{PLATFORM_NAME[p]}</b>
          <small className="muted">{ok ? handle(a) : a?.connected ? tx("Qayta ulash kerak") : tx("Akkaunt ulanmagan")}{!ok && <> · <Link to="/social/accounts">{tx("Akkauntlar")}</Link></>}</small>
        </div>
        <Toggle label={PLATFORM_NAME[p]} on={on} disabled={!ok} onChange={(v) => set({ enabled: v })} />
      </div>
      {!on && ok && media.length > 0 && FORMATS[p].every((f) => formatProblem(p, f, media)) && (
        <div className="muted small" style={{ marginTop: 8 }}>{tx("Bu fayllar {0}ga mos kelmaydi: {1}", PLATFORM_NAME[p], formatProblem(p, FORMATS[p][0], media))}</div>
      )}
      {on && (
        <div className="stack" style={{ gap: 12, marginTop: 12 }}>
          {err && <div className="alert danger"><I.alert size={16} /><div>{err}</div></div>}
          <div className="row wrap" style={{ gap: 12 }}>
            <span className="small b muted">{tx("Format")}</span>
            <Seg value={t.format} options={fmtOpts} onChange={(f) => set({ format: f })} />
          </div>
          {media.length > 0 && formatProblem(p, t.format, media) && <span className="danger-text small">{formatProblem(p, t.format, media)}</span>}

          {p === "instagram" && t.format === "reels" && (
            <label className="check"><input type="checkbox" checked={t.options.share_to_feed !== false} onChange={(e) => setOpt("share_to_feed", e.target.checked)} />{tx("Reels’ni profil lentasida ham ko‘rsatish")}</label>
          )}

          {p === "youtube" && (
            <>
              <Field label={tx("Sarlavha (majburiy)")} hint={`${chars(t.title)}/100${t.format === "shorts" ? tx(" · #Shorts avtomatik qo‘shiladi") : ""}`}>
                <input className="input" value={t.title} maxLength={100} onChange={(e) => set({ title: e.target.value })} placeholder={tx("Gol! NAV – PAX · 3-tur eng chiroyli lahzasi")} />
              </Field>
              <div className="form-grid">
                <Field label={tx("Ko‘rinish")} hint={priv ? tx("Audit o‘tguncha YouTube videoni baribir shaxsiy qiladi") : undefined}>
                  <select className="select" value={t.options.privacy} onChange={(e) => setOpt("privacy", e.target.value)}>
                    {Object.entries(YT_PRIVACY).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
                  </select>
                </Field>
                <Field label={tx("Pleylist")}>
                  <select className="select" value={t.options.playlist_id || ""} onChange={(e) => setOpt("playlist_id", e.target.value)}>
                    <option value="">{tx("Pleylistsiz")}</option>
                    {playlists.map((pl) => <option key={pl.id} value={pl.id}>{pl.title}</option>)}
                  </select>
                </Field>
              </div>
              <label className="check"><input type="checkbox" checked={!t.options.made_for_kids} onChange={(e) => setOpt("made_for_kids", !e.target.checked)} />{tx("Bolalar uchun mo‘ljallanmagan")}</label>
            </>
          )}

          {p === "tiktok" && (
            <>
              {creatorErr && <span className="danger-text small">{creatorErr}</span>}
              {creator && <span className="small muted">{tx("Joylanadi:")} <b className="soc-text">@{creator.username}</b>{creator.nickname ? ` (${creator.nickname})` : ""}</span>}
              <div className="form-grid">
                <Field label={tx("Kim ko‘radi")} hint={priv ? tx("Audit tugaguncha faqat «Faqat men». Variantlar TikTok’dan olinadi.") : tx("Variantlar TikTok’dan olinadi")}>
                  {priv ? <input className="input" value={TT_PRIVACY.SELF_ONLY} disabled /> : (
                    <select className="select" value={t.options.privacy || ""} onChange={(e) => setOpt("privacy", e.target.value)}>
                      <option value="" disabled>{tx("Tanlang")}</option>
                      {(creator?.privacy_options || []).map((o) => <option key={o} value={o} disabled={o === "SELF_ONLY" && t.options.brand_content}>{TT_PRIVACY[o] || o}</option>)}
                    </select>
                  )}
                </Field>
                <div className="stack" style={{ gap: 8, paddingTop: 24 }}>
                  <label className="check"><input type="checkbox" disabled={creator?.comment_disabled} checked={!creator?.comment_disabled && t.options.allow_comment} onChange={(e) => setOpt("allow_comment", e.target.checked)} />{tx("Izohlarga ruxsat")}</label>
                  {t.format === "video" && <label className="check"><input type="checkbox" disabled={creator?.duet_disabled} checked={!creator?.duet_disabled && t.options.allow_duet} onChange={(e) => setOpt("allow_duet", e.target.checked)} />{tx("Duet")}</label>}
                  {t.format === "video" && <label className="check"><input type="checkbox" disabled={creator?.stitch_disabled} checked={!creator?.stitch_disabled && t.options.allow_stitch} onChange={(e) => setOpt("allow_stitch", e.target.checked)} />{tx("Stitch")}</label>}
                </div>
              </div>
              <label className="check"><input type="checkbox" checked={!!(t.options.brand_content || t.options.brand_organic)} onChange={(e) => { setOpt("brand_organic", e.target.checked); if (!e.target.checked) setOpt("brand_content", false); }} />{tx("Reklama / brend kontent")}</label>
              {(t.options.brand_content || t.options.brand_organic) && (
                <div className="stack soc-indent" style={{ gap: 6 }}>
                  <label className="check"><input type="checkbox" checked={!!t.options.brand_organic} onChange={(e) => setOpt("brand_organic", e.target.checked)} />{tx("O‘z brendimiz (liga)")}</label>
                  <label className="check"><input type="checkbox" checked={!!t.options.brand_content} onChange={(e) => setOpt("brand_content", e.target.checked)} />{tx("Homiy posti (brendli kontent)")}</label>
                  <span className="muted small">{t.options.brand_content ? tx("Postda «Paid partnership» belgisi chiqadi") : tx("Postda «Promotional content» belgisi chiqadi")}</span>
                </div>
              )}
              <span className="muted small">{t.options.brand_content
                ? tx("Joylash orqali TikTok’ning Branded Content Policy va Music Usage Confirmation shartlariga rozilik bildirasiz.")
                : tx("Joylash orqali TikTok’ning Music Usage Confirmation shartlariga rozilik bildirasiz.")}</span>
            </>
          )}

          {!(p === "instagram" && t.format === "stories") && (
            <>
              <div className="row wrap" style={{ gap: 12 }}>
                <span className="small b muted">{p === "youtube" ? tx("Tavsif") : tx("Matn")}</span>
                <Seg value={t.own ? "own" : "common"} options={[{ v: "common", label: tx("Umumiy") }, { v: "own", label: tx("O‘z matni") }]}
                  onChange={(v) => set({ own: v === "own", caption: v === "own" && !t.caption ? caption : t.caption })} />
              </div>
              {t.own && (
                <Field label={p === "youtube" ? tx("Tavsif — YouTube") : tx("Matn — {0}", PLATFORM_NAME[p])} hint={tx("{0} belgi", chars(t.caption))}>
                  <textarea className="textarea" rows={3} value={t.caption} onChange={(e) => set({ caption: e.target.value })} />
                </Field>
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}
