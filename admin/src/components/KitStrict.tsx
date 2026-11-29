import { useRef, useState } from "react";
import { uploadImage } from "@/lib/api";
import { fmtDateTime } from "@/lib/format";
import { elKind, elNeedsAnswer, elOnKit, elPlace, fmtTokens, kitApi, type KitElement, type TeamKit } from "@/lib/kit";
import { Badge, useConfirm, useToast } from "@/components/ui";
import { I } from "@/components/Icons";
import { tx } from "@/lib/i18n";

/**
 * Strict kit mode, inside the team's «Forma» card.
 * Passport (what is printed on the kit; unclear logos are asked for as files)
 * → master («etalon», approved once) → players get only their head painted.
 */
export function StrictKit({ data, onChanged }: { data: TeamKit; onChanged: (d?: TeamKit) => void }) {
  const toast = useToast();
  const confirm = useConfirm();
  const [busy, setBusy] = useState("");
  const t = data.team;
  const p = t.kit_passport;
  const open = data.open.files + data.open.answers;
  const photo = t.kit_upright_url || t.kit_url;

  async function run(key: string, fn: () => Promise<TeamKit>, ok?: string) {
    setBusy(key);
    try {
      const d = await fn();
      if (ok) toast(ok);
      onChanged(d);
    } catch (e) {
      toast(e instanceof Error ? e.message : tx("Xato"), "error");
      onChanged();
    } finally {
      setBusy("");
    }
  }
  async function rebuild() {
    if (p && (t.kit_etalon_status === "approved" || t.kit_etalon_status === "draft")
      && !(await confirm({ title: tx("Pasportni qayta tuzish"), text: tx("Yangi pasport bilan hozirgi etalon bekor bo‘ladi va uni qayta yaratish kerak bo‘ladi. Saytdagi tasdiqlangan rasmlar qoladi."), ok: tx("Qayta tuzish") }))) return;
    run("passport", () => kitApi.passport(t.id), tx("Forma pasporti tuzildi"));
  }
  async function regenerate() {
    if (t.kit_etalon_status === "approved"
      && !(await confirm({ title: tx("Etalonni qayta yaratish"), text: tx("Yangi etalon tasdiqlanguncha o‘yinchilar kiyintirilmaydi. Yangi etalon bilan barcha rasmlar qaytadan yaratiladi. Saytdagi tasdiqlangan rasmlar qoladi."), ok: tx("Qayta yaratish") }))) return;
    run("etalon", () => kitApi.etalon(t.id), tx("Etalon yaratilmoqda"));
  }

  if (!data.ai.on) return <div className="alert warn"><I.alert size={16} /><div>{tx("AI-servis o‘chirilgan yoki ulanmagan — forma pasporti tuzilmaydi.")}</div></div>;

  // ---- 1. no passport yet ----
  if (!p) {
    const running = t.kit_passport_status === "running" || busy === "passport";
    return (
      <div className="stack" style={{ gap: 12 }}>
        <div className="note-box">{tx("Qat‘iy rejim: forma va homiy logotiplari o‘zgarmaydi. AI avval formadagi har bir elementni ro‘yxatga oladi; aniq o‘qilmagan logotipni taxmin qilmaydi — faylini so‘raydi.")}</div>
        {t.kit_passport_status === "error" && <div className="alert danger"><I.alert size={16} /><div>{t.kit_passport_error || tx("Pasportni tuzib bo‘lmadi")}</div></div>}
        <div className="row wrap">
          <button type="button" className="btn btn-primary" disabled={running} onClick={rebuild}>{running ? <><span className="spinner" /> {tx("Pasport tuzilmoqda…")}</> : tx("Forma pasportini tuzish")}</button>
          <span className="muted small">{tx("2 ta matn so‘rovi · rasm yaratilmaydi")}</span>
        </div>
      </div>
    );
  }

  const es = t.kit_etalon_status;
  const meta = t.kit_etalon_meta;
  return (
    <div className="stack" style={{ gap: 14 }}>
      {/* ---- passport ---- */}
      <div className="row wrap" style={{ gap: 8 }}>
        <b>{tx("Forma pasporti")}</b>
        <span className="muted small">{tx("AI rasmdan tuzdi · {0} ta element", p.elements.length)}</span>
        <div className="grow" />
        {p.rotation !== 0 && <Badge tone="info">{tx("AI rasmni {0}° burdi", p.rotation)}</Badge>}
        {data.open.files > 0 && <Badge tone="danger">{tx("{0} ta logotip kerak", data.open.files)}</Badge>}
        {data.open.answers > 0 && <Badge tone="warn">{tx("{0} ta savol", data.open.answers)}</Badge>}
        {open === 0 && <Badge tone="ok">{tx("Pasport yopilgan")}</Badge>}
      </div>
      {p.issues.length > 0 && (
        <div className="alert warn"><I.alert size={16} /><div>
          <b>{tx("Rasm sifati:")}</b>{" "}{p.issues.join(" · ")}
          <div className="small">{tx("Formani tekis yoyib, yenglarini ochib, yorliqsiz qayta suratga olsangiz, fayl yuklash kamroq kerak bo‘ladi.")}</div>
        </div></div>
      )}
      <div className="kp-list">
        {p.elements.map((e) => <ElementRow key={e.id} teamId={t.id} e={e} locked={es === "running"} onChanged={onChanged} />)}
        {p.elements.length === 0 && <div className="kp-row muted">{tx("AI formada hech qanday logotip yoki yozuv topmadi.")}</div>}
      </div>
      <div className="row wrap">
        <span className="muted small">{tx("Aniq element rasmdan olinadi. Noaniq yoki kesilgan element uchun AI taxmin qilmaydi — logotip fayli kerak.")}</span>
        <div className="grow" />
        <button type="button" className="btn btn-sm btn-ghost" disabled={!!busy || es === "running"} onClick={rebuild}>{busy === "passport" ? tx("Tuzilmoqda…") : tx("Pasportni qayta tuzish")}</button>
      </div>

      {/* ---- master ---- */}
      <div className="kp-sep" />
      {es === "" && (
        <div className="row wrap">
          <span className="stack" style={{ gap: 2 }}>
            <b>{tx("Etalon yaratilmagan")}</b>
            <span className="muted small">{open > 0 ? tx("Ro‘yxat yopilmaguncha rasm yaratilmaydi") : tx("Etalon — formaning toza namunasi. Jamoaga bir marta yaratiladi, siz bir marta tasdiqlaysiz.")}</span>
          </span>
          <div className="grow" />
          <button type="button" className="btn btn-primary" disabled={open > 0 || !!busy} onClick={regenerate}>{tx("Etalon yaratish")}</button>
        </div>
      )}
      {es === "running" && (
        <div className="kit-progress">
          <div className="row"><span className="spinner" /><b>{tx("✦ Etalon yaratilmoqda")}</b><div className="grow" /><span className="small">{tx("≈ 1–4 daqiqa · sifat: {0}", data.ai.etalon_quality)}</span></div>
          <span className="small">{tx("Sahifani yopsangiz ham jarayon serverda davom etadi.")}</span>
        </div>
      )}
      {es === "error" && (
        <>
          <div className="alert danger"><I.alert size={16} /><div>{t.kit_etalon_error || tx("Etalonni yaratib bo‘lmadi")}</div></div>
          <div className="row"><button type="button" className="btn" disabled={!!busy || open > 0} onClick={regenerate}><I.refresh size={16} /> {tx("Qayta yaratish")}</button></div>
        </>
      )}
      {es === "draft" && (
        <>
          <div className="row wrap" style={{ gap: 8 }}><b>{tx("Etalonni tekshiring")}</b><Badge tone="warn">{tx("Tasdiqlanmagan")}</Badge>
            <span className="muted small">{tx("Har bir logotip, yozuv va joylashuvni rasm bilan solishtiring — bundan keyin forma o‘zgarmaydi.")}</span></div>
          <div className="etalon-compare">
            <figure><figcaption>{tx("Yuklangan rasm")}</figcaption><a href={photo} target="_blank" rel="noopener noreferrer"><img src={photo} alt={tx("Forma")} /></a></figure>
            <figure><figcaption>{tx("Etalon — AI yaratdi")}</figcaption><a href={t.kit_etalon_url} target="_blank" rel="noopener noreferrer"><img src={t.kit_etalon_url} alt={tx("Etalon")} /></a></figure>
            <ul className="etalon-check">
              {p.elements.filter(elOnKit).filter((e) => e.kind !== "number").map((e) => (
                <li key={e.id}><span className="accent-text">☐</span><span>{elKind(e.kind)}{e.text ? ` «${e.text}»` : ""}<small className="muted"> — {elPlace(e.place)} · {e.logo_url ? tx("fayldan") : tx("rasmdan")}</small></span></li>
              ))}
              {p.elements.filter((e) => e.foreign && e.decision === "remove").map((e) => (
                <li key={e.id}><span className="muted">—</span><span className="muted">{e.note || elKind(e.kind)} · {tx("bo‘lmasligi kerak")}</span></li>
              ))}
              <li className="etalon-zone"><Badge tone="info">{tx("Kulrang siluet")}</Badge><span className="small muted">{data.ai.mode === "free"
                ? tx("Erkin rejimda etalon — forma namunasi: AI har bir o‘yinchi uchun butun rasmni yaratadi va formani shu etalondan oladi.")
                : tx("Kulrang siluet o‘rniga har bir o‘yinchining boshi, bo‘yni va qo‘llari chiziladi. Qolgan piksellar etalondan olinadi.")}</span></li>
            </ul>
          </div>
          {meta?.exact === false && <div className="alert warn"><I.alert size={16} /><div>{tx("Model shaffof fon bermadi — forma chegarasi rang bo‘yicha aniqlandi. Forma foni och kulrang bo‘lsa, yelka chetlarini diqqat bilan tekshiring.")}</div></div>}
          <div className="row wrap">
            <span className="muted small">{meta?.model}{meta?.quality ? ` · ${meta.quality}` : ""}{meta?.usage?.total_tokens ? ` · ${fmtTokens(meta.usage.total_tokens)} token` : ""}</span>
            <div className="grow" />
            <button type="button" className="btn btn-ghost danger-text" disabled={!!busy} onClick={() => run("discard", () => kitApi.etalon(t.id, "discard"))}>{tx("Bekor qilish")}</button>
            <button type="button" className="btn" disabled={!!busy} onClick={regenerate}><I.refresh size={16} /> {tx("Qayta yaratish")}</button>
            <button type="button" className="btn btn-primary" disabled={!!busy} onClick={() => run("approve", () => kitApi.etalon(t.id, "approve"), tx("Etalon tasdiqlandi — endi o‘yinchilarni kiyintirish mumkin"))}><I.check size={16} /> {tx("Etalonni tasdiqlash")}</button>
          </div>
        </>
      )}
      {es === "approved" && (
        <div className="row" style={{ gap: 16, alignItems: "center" }}>
          <a className="etalon-thumb" href={t.kit_etalon_url} target="_blank" rel="noopener noreferrer"><img src={t.kit_etalon_url} alt={tx("Etalon")} /></a>
          <div className="stack grow" style={{ gap: 4 }}>
            <div className="row" style={{ gap: 8 }}><b>{tx("Etalon")}</b><Badge tone="ok">{tx("Tasdiqlangan")}</Badge></div>
            <span className="muted small">{meta?.approved_at ? fmtDateTime(meta.approved_at) : ""}{meta?.approved_by ? ` · ${meta.approved_by}` : ""}{meta?.model ? ` · ${meta.model}` : ""}{meta?.quality ? ` · ${meta.quality}` : ""}</span>
            <span className="small">{data.ai.mode === "free"
              ? tx("Erkin rejim: AI har bir rasmda formani shu etalondan ko‘chirib chizadi.")
              : tx("Forma endi o‘zgarmaydi: barcha rasmlarda aynan shu piksellar ishlatiladi.")}</span>
          </div>
          <button type="button" className="btn btn-ghost" disabled={!!busy} onClick={regenerate}>{tx("Qayta yaratish")}</button>
        </div>
      )}
      {data.tokens.team > 0 && <span className="muted" style={{ fontSize: 11 }}>{tx("Pasport va etalon: {0} token", fmtTokens(data.tokens.team))}</span>}
    </div>
  );
}

function ElementRow({ teamId, e, locked, onChanged }: { teamId: number; e: KitElement; locked: boolean; onChanged: (d?: TeamKit) => void }) {
  const toast = useToast();
  const fileRef = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const [edit, setEdit] = useState<string | null>(null);
  async function patch(body: Parameters<typeof kitApi.element>[2]) {
    setBusy(true);
    try {
      onChanged(await kitApi.element(teamId, e.id, body));
    } catch (err) {
      toast(err instanceof Error ? err.message : tx("Xato"), "error");
    } finally {
      setBusy(false);
    }
  }
  async function upload(f: File) {
    setBusy(true);
    try {
      onChanged(await kitApi.element(teamId, e.id, { logo_url: await uploadImage(f) }));
      toast(tx("Logotip biriktirildi"));
    } catch (err) {
      toast(err instanceof Error ? err.message : tx("Yuklashda xato"), "error");
    } finally {
      setBusy(false);
    }
  }
  const removed = e.foreign && e.decision === "remove";
  const unclear = e.readable !== "yes" || e.cut_off;
  let badge: [string, string] = [tx("Aniq"), "ok"];
  if (elNeedsAnswer(e)) badge = [tx("Begona narsa?"), "warn"];
  else if (removed) badge = [tx("Olib tashlanadi"), ""];
  else if (e.logo_url) badge = [tx("Fayldan"), "ok"];
  else if (e.kind === "number") badge = [tx("Raqam"), ""];
  else if (e.cut_off) badge = [tx("Kesilgan"), "danger"];
  else if (e.readable === "partial") badge = [tx("Noaniq"), "danger"];
  else if (e.readable === "no") badge = [tx("O‘qilmaydi"), "danger"];
  const dis = busy || locked;
  return (
    <div className={`kp-row${removed ? " off" : ""}`}>
      <span className="kp-num">{e.id}</span>
      <div className="kp-text">
        {edit !== null ? (
          <form className="row" style={{ gap: 6 }} onSubmit={(ev) => { ev.preventDefault(); patch({ text: edit }).then(() => setEdit(null)); }}>
            <input className="input input-sm" value={edit} maxLength={120} onChange={(ev) => setEdit(ev.target.value)} aria-label={tx("Formadagi yozuv")} autoFocus />
            <button type="submit" className="chip-btn primary" disabled={dis}>{tx("Saqlash")}</button>
            <button type="button" className="chip-btn" onClick={() => setEdit(null)}>✕</button>
          </form>
        ) : (
          <b className="ellipsis" title={e.text}>{elKind(e.kind)}{e.text && e.kind !== "number" ? <> · «{e.text}»</> : null}
            {!removed && e.kind !== "number" && !locked && <button type="button" className="link-btn kp-edit" onClick={() => setEdit(e.text)} title={tx("Yozuvni tuzatish")}>✎</button>}</b>
        )}
        <small className="muted ellipsis">{elPlace(e.place)}{e.note ? ` · ${e.note}` : ""}</small>
      </div>
      <Badge tone={badge[1]}>{badge[0]}</Badge>
      <div className="kp-act">
        {elNeedsAnswer(e) ? (
          <>
            <button type="button" className="chip-btn" disabled={dis} onClick={() => patch({ decision: "keep" })}>{tx("Forma qismi")}</button>
            <button type="button" className="chip-btn danger" disabled={dis} onClick={() => patch({ decision: "remove" })}>{tx("Olib tashlash")}</button>
          </>
        ) : removed ? (
          <button type="button" className="link-btn" disabled={dis} onClick={() => patch({ decision: "" })}>{tx("Qaytarish")}</button>
        ) : e.kind === "number" ? (
          <span className="muted small">{tx("Etalonda raqam bo‘lmaydi")}</span>
        ) : e.logo_url ? (
          <span className="kp-file"><img src={e.logo_url} alt="" /><a href={e.logo_url} target="_blank" rel="noopener noreferrer" className="ellipsis">{decodeURIComponent(e.logo_url.split("/").pop() || "")}</a>
            <button type="button" className="link-btn" disabled={dis} onClick={() => patch({ logo_url: "" })} aria-label={tx("Faylni olib tashlash")}>✕</button></span>
        ) : (
          <>
            {!unclear && <span className="muted small">{tx("Rasmdan olinadi")}</span>}
            <button type="button" className={unclear ? "chip-btn" : "link-btn"} disabled={dis} onClick={() => fileRef.current?.click()}>{unclear ? <>↑ {tx("Logotip yuklash")}</> : tx("Fayl berish")}</button>
          </>
        )}
        <input ref={fileRef} type="file" accept="image/png,image/jpeg,image/webp" hidden onChange={(ev) => { const f = ev.target.files?.[0]; if (f) upload(f); ev.target.value = ""; }} />
      </div>
    </div>
  );
}
