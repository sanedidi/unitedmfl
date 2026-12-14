"use client";
import { useEffect, useMemo, useState } from "react";
import { useRouter } from "next/navigation";
import { Check, Clock, Info, Lock, Minus, Plus, Shield } from "./ui";
import { StadiumMap, zoneTint } from "./StadiumMap";
import { SeatPicker, parseSeat, pickableSections } from "./SeatPicker";
import { PROVIDERS, TicketApiError, fmtSum, tapi, type PublicSale, type ZoneOffer } from "@/lib/tickets";
import { fmtDate, fmtTime } from "@/lib/format";

import { useT } from "@/lib/i18n";
export function Steps({ step }: { step: 1 | 2 | 3 }) {
  const tx = useT();
  const items = [tx("Chipta tanlash"), tx("Ma’lumotlar va to‘lov"), tx("Chiptalar")];
  return (
    <ol className="tk-steps" aria-label={tx("Bosqichlar")}>
      {items.map((t, i) => (
        <li key={t} className={i + 1 < step ? "done" : i + 1 === step ? "on" : ""} aria-current={i + 1 === step ? "step" : undefined}>
          <i>{i + 1 < step ? <Check size={14} /> : i + 1}</i><span>{t}</span>
        </li>
      ))}
    </ol>
  );
}

const ZONE_SUB = (z: ZoneOffer) => {
  const tx = useT();
  return (z.subtitle || `${(z.sections || []).join(", ")} ${(z.sections || []).length > 1 ? "sektorlar" : "sektor"} · ${z.mode === "free" ? tx("erkin o‘rindiq") : tx("raqamlangan o‘rindiq")}`);
};

export function Checkout({ matchId, onStep }: { matchId: number; onStep?: (s: 1 | 2) => void }) {
  const tx = useT();
  const router = useRouter();
  const [sale, setSale] = useState<PublicSale | null>(null);
  const [err, setErr] = useState("");
  const [freeQty, setQty] = useState<Record<string, number>>({});
  const [step, setStep] = useState<1 | 2>(1);
  const [name, setName] = useState("");
  const [phone, setPhone] = useState("+998 ");
  const [email, setEmail] = useState("");
  const [telegram, setTelegram] = useState(true);
  const [holders, setHolders] = useState<Record<string, string[]>>({});
  const [selfHolder, setSelfHolder] = useState(true);
  const [provider, setProvider] = useState("");
  const [agree, setAgree] = useState(false);
  const [fields, setFields] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  // seat picker: chosen seat ids (numbered zones), seats others hold, the open section
  const [picked, setPicked] = useState<{ id: string; zone: string }[]>([]);
  const [unavailable, setUnavailable] = useState<Set<string>>(new Set());
  const [activeSec, setActiveSec] = useState("");

  const loadSeats = () => tapi<{ unavailable: string[] }>("GET", `/matches/${matchId}/tickets/seats`).then((r) => {
    const u = new Set(r.unavailable || []);
    setUnavailable(u);
    setPicked((p) => p.filter((x) => !u.has(x.id)));
  }).catch(() => { /* the map still works without it; the order call re-checks */ });
  const load = () => tapi<PublicSale>("GET", `/matches/${matchId}/tickets`).then((s) => { setSale(s); setProvider((p) => p || s.providers[0] || ""); }).catch((e) => setErr(e.message));
  useEffect(() => { load(); loadSeats(); }, [matchId]); // eslint-disable-line react-hooks/exhaustive-deps
  // seats sell while the buyer is choosing: refresh every 30 s on the first step
  useEffect(() => { if (step !== 1) return; const t = window.setInterval(loadSeats, 30000); return () => window.clearInterval(t); }, [step, matchId]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { onStep?.(step); window.scrollTo({ top: 0, behavior: "smooth" }); }, [step]); // eslint-disable-line react-hooks/exhaustive-deps

  const zones = sale?.zones || [];
  // seat picker only when the admin switched it on for this match
  const sections = useMemo(() => (sale?.layout && sale.seat_select ? pickableSections(sale.layout, zones) : []), [sale]); // eslint-disable-line react-hooks/exhaustive-deps
  const seatZones = useMemo(() => new Set(zones.filter((z) => z.mode === "numbered" && sections.length > 0).map((z) => z.zone_key)), [zones, sections]);
  // tickets per zone: counters for free seating, picked seats for numbered zones
  const qty = useMemo(() => {
    const q: Record<string, number> = {};
    for (const [k, v] of Object.entries(freeQty)) if (!seatZones.has(k)) q[k] = v;
    for (const p of picked) q[p.zone] = (q[p.zone] || 0) + 1;
    return q;
  }, [freeQty, picked, seatZones]);
  const count = Object.values(qty).reduce((a, b) => a + b, 0);
  const max = sale?.max_per_order || 10;
  const fee = (sale?.service_fee || 0) * count;
  const total = zones.reduce((n, z) => n + (qty[z.zone_key] || 0) * z.price, 0) + fee;
  const selected = useMemo(() => new Set(Object.entries(qty).filter(([, q]) => q > 0).map(([k]) => k)), [qty]);
  const named = zones.filter((z) => z.named && (qty[z.zone_key] || 0) > 0);
  const set = (z: ZoneOffer, n: number) => setQty((q) => {
    const others = count - (q[z.zone_key] || 0);
    return { ...q, [z.zone_key]: Math.max(0, Math.min(n, z.left, max - others)) };
  });
  const toggleSeat = (id: string, zone: string) => {
    if (picked.some((p) => p.id === id)) { setPicked((p) => p.filter((x) => x.id !== id)); return; }
    if (count >= max) { alertMsg(tx("Bitta buyurtmada {0} tagacha chipta", max)); return; }
    const z = zones.find((x) => x.zone_key === zone);
    if (!z || picked.filter((p) => p.zone === zone).length >= z.left) return;
    setPicked((p) => [...p, { id, zone }]);
  };
  const seatText = (zone: string) => {
    const byRow = new Map<string, number[]>();
    for (const p of picked.filter((x) => x.zone === zone)) { const s = parseSeat(p.id); const k = `${s.sec}|${s.row}`; byRow.set(k, [...(byRow.get(k) || []), s.n]); }
    return [...byRow].map(([k, ns]) => { const [sec, row] = k.split("|"); const name = sections.find((x) => x.s.key === sec)?.s.name || sec; return tx("{0} sektor · {1}-qator · {2}-joy", name, row, ns.sort((a, b) => a - b).join(", ")); }).join("; ");
  };

  if (err) return <div className="tk-alert danger">{err}</div>;
  if (!sale) return <div className="tk-skel" aria-busy="true">{tx("Yuklanmoqda…")}</div>;
  if (sale.status !== "open") return <Closed sale={sale} />;

  const pay = async () => {
    setFields({});
    const f: Record<string, string> = {};
    if (name.trim().length < 3) f.buyer_name = tx("Ism familiyani kiriting");
    if (phone.replace(/\D/g, "").length !== 12) f.phone = tx("Telefon: +998 XX XXX XX XX");
    if (!agree) f.agree = tx("Oferta shartlariga rozilik kerak");
    if (!provider) f.provider = tx("To‘lov usulini tanlang");
    named.forEach((z) => {
      const list = holders[z.zone_key] || [];
      for (let i = 0; i < (qty[z.zone_key] || 0); i++) {
        const v = i === 0 && selfHolder ? name : list[i] || "";
        if (v.trim().length < 3) f[`h_${z.zone_key}_${i}`] = tx("Ism familiya");
      }
    });
    if (Object.keys(f).length) { setFields(f); return; }
    setBusy(true);
    try {
      const items = zones.filter((z) => (qty[z.zone_key] || 0) > 0).map((z) => ({
        zone: z.zone_key, qty: qty[z.zone_key],
        ...(seatZones.has(z.zone_key) ? { seats: picked.filter((p) => p.zone === z.zone_key).map((p) => p.id) } : {}),
        ...(z.named ? { holders: Array.from({ length: qty[z.zone_key] }, (_, i) => (i === 0 && selfHolder ? name : (holders[z.zone_key] || [])[i] || "").trim()) } : {}),
      }));
      const o = await tapi<{ access_token: string }>("POST", "/ticket-orders", { match_id: matchId, items, buyer_name: name.trim(), phone, email: email.trim(), telegram, agree });
      try { const keep = JSON.parse(localStorage.getItem("umfl.orders") || "[]"); localStorage.setItem("umfl.orders", JSON.stringify([o.access_token, ...keep].slice(0, 20))); } catch { /* ignore */ }
      const p = await tapi<{ url: string; paid?: boolean }>("POST", `/ticket-orders/${o.access_token}/pay`, { provider });
      if (p.paid) router.push(`/chiptalar/${o.access_token}?yangi=1`);
      else window.location.href = p.url;
    } catch (e) {
      if (e instanceof TicketApiError) {
        setFields(e.fields);
        setErr("");
        if (e.status === 409) { load(); loadSeats(); setStep(1); }
        alertMsg(e.message);
      }
      setBusy(false);
    }
  };

  const summary = (
    <aside className="tk-aside card card-pad">
      <h2 className="h4">{tx("Buyurtma")}</h2>
      {count === 0 ? <p className="muted tk-small">{sections.length ? tx("Hali joy tanlanmagan. Sxemadan sektorni, keyin joyni tanlang.") : tx("Hali chipta tanlanmagan. Sxemadan sektorni yoki pastdagi kartochkani tanlang.")}</p> : (
        <div className="tk-lines">
          {zones.filter((z) => qty[z.zone_key]).map((z) => (
            <div key={z.zone_key} className="tk-line"><span>{z.title} × {qty[z.zone_key]}<small>{seatZones.has(z.zone_key) ? seatText(z.zone_key) : z.mode === "numbered" ? tx("eng yaxshi bo‘sh o‘rin beriladi") : tx("erkin o‘rindiq")}</small></span><b>{fmtSum(z.price * qty[z.zone_key])}</b></div>
          ))}
          <div className="tk-line"><span>{tx("Xizmat haqi")}</span><b>{fmtSum(fee)}</b></div>
        </div>
      )}
      <div className="tk-total"><span>{tx("Jami")}</span><b>{fmtSum(total)}</b></div>
      {step === 1 ? (
        <button className="btn btn-primary btn-lg btn-block" disabled={!count} onClick={() => setStep(2)}>{tx("Davom etish")}</button>
      ) : (
        <>
          <button className="btn btn-primary btn-lg btn-block" disabled={busy || !count} onClick={pay}>{busy ? tx("Kutilmoqda…") : tx("{0} to‘lash", fmtSum(total))}</button>
          <button className="btn btn-text btn-block" onClick={() => setStep(1)}>{tx("Orqaga — chipta tanlash")}</button>
          <p className="tk-note"><Lock size={14} />{" "}{tx("To‘lov to‘lov tizimi sahifasida xavfsiz amalga oshiriladi")}</p>
        </>
      )}
      <p className="tk-note"><Clock size={14} />{" "}{tx("Tanlangan chiptalar to‘lov uchun {0} daqiqaga band qilinadi", sale.hold_minutes)}</p>
    </aside>
  );

  return (
    <div className="tk-grid">
      <div className="stack" style={{ gap: 24 }}>
        {step === 1 ? (
          <>
            {sale.layout && (
              <section className="card card-pad">
                <div className="tk-head"><h2 className="h4">{tx("1. Zonani tanlang")}</h2><small className="muted">{tx("Sxemadagi sektorni yoki pastdagi kartochkani bosing")}</small></div>
                <StadiumMap layout={sale.layout} offers={zones} selected={selected} onPick={(k, sec) => {
                  if (seatZones.has(k)) {
                    if (sections.some((x) => x.s.key === sec)) setActiveSec(sec);
                    document.getElementById("tk-seats")?.scrollIntoView({ behavior: "smooth", block: "start" });
                    return;
                  }
                  const z = zones.find((x) => x.zone_key === k); if (z && !qty[k]) set(z, 1);
                }} />
                <div className="tk-legend">
                  {zones.map((z) => <span key={z.zone_key}><i style={{ background: zoneTint(z) }} />{z.title} · {fmtSum(z.price)}</span>)}
                  <span><i className="on" />{tx("Tanlangan")}</span><span><i className="off" />{tx("Sotilgan")}</span>
                </div>
              </section>
            )}
            {sale.layout && sections.length > 0 && (
              <div id="tk-seats">
                <SeatPicker layout={sale.layout} offers={zones} unavailable={unavailable} picked={picked.map((p) => p.id)} sections={sections}
                  onToggle={toggleSeat} active={activeSec || sections[0].s.key} onActive={setActiveSec} />
              </div>
            )}
            {zones.some((z) => !seatZones.has(z.zone_key)) && <section>
              <div className="tk-head"><h2 className="h4">{sections.length > 0 ? tx("3. Erkin o‘rindiqli chiptalar") : tx("2. Chipta turi va soni")}</h2><small className="muted">{tx("Bitta buyurtmada {0} tagacha chipta", max)}</small></div>
              <div className="tk-cards">
                {zones.filter((z) => !seatZones.has(z.zone_key)).map((z) => {
                  const q = qty[z.zone_key] || 0, sold = z.left === 0;
                  return (
                    <div key={z.zone_key} className={`tk-type${z.kind === "vip" ? " vip" : ""}${q ? " on" : ""}${sold ? " sold" : ""}`} onClick={() => !q && !sold && set(z, 1)}>
                      <div className="tk-type-top"><span className="overline">{z.kind === "vip" ? tx("VIP zona") : zoneTint(z) !== "#C3C8CF" ? tx("Narx toifasi") : tx("Oddiy zona")}</span>{q > 0 && <span className="tk-pill"><Check size={12} />{" "}{tx("Tanlandi")}</span>}{sold && <span className="tk-pill off">{tx("Sotildi")}</span>}</div>
                      <h3 className="h3">{z.title}</h3>
                      <p className="tk-sub">{ZONE_SUB(z)}</p>
                      <div className="tk-price"><b>{new Intl.NumberFormat("ru-RU").format(z.price)}</b><span>{tx("so‘m / 1 kishi")}</span></div>
                      <ul className="tk-perks">
                        <li><Check size={14} />{" "}{tx("Elektron chipta, kirish QR-kod orqali")}</li>
                        {z.gate && <li><Check size={14} />{" "}{tx("Kirish: {0}-darvoza", z.gate)}</li>}
                        {(z.perks || []).filter(Boolean).map((p) => <li key={p}><Check size={14} /> {p}</li>)}
                        {z.named && <li><Check size={14} />{" "}{tx("Ismli chipta — kirishda tekshiriladi")}</li>}
                        {(sale.face_mode === "all" || (sale.face_mode === "vip" && z.kind === "vip")) && <li><Shield size={14} />{" "}{tx("Chipta egasining yuziga bog‘lanadi")}</li>}
                      </ul>
                      <div className="tk-type-foot" onClick={(e) => e.stopPropagation()}>
                        <span className={z.left < 30 && !sold ? "tk-few" : ""}>{sold ? tx("Barcha chiptalar sotildi") : tx("Qoldi: {0} ta", z.left)}</span>
                        <div className="tk-qty">
                          <button aria-label={tx("Kamaytirish")} disabled={!q} onClick={() => set(z, q - 1)}><Minus size={16} /></button>
                          <b aria-live="polite">{q}</b>
                          <button aria-label={tx("Ko‘paytirish")} disabled={sold || q >= z.left || count >= max} onClick={() => set(z, q + 1)}><Plus size={16} /></button>
                        </div>
                      </div>
                    </div>
                  );
                })}
              </div>
            </section>}
            <div className="tk-alert"><Shield size={18} />{" "}{tx("Chiptalar elektron: to‘lovdan so‘ng QR-kodli chipta va chek SMS")}{sale.telegram_delivery ? tx(" va Telegram") : ""}{" "}{tx("orqali yuboriladi. Qaytarish — o‘yin boshlanishidan {0} soat oldingacha.", sale.refund_hours)}</div>
          </>
        ) : (
          <>
            <section className="card card-pad stack">
              <div><h2 className="h4">{tx("1. Aloqa ma’lumotlari")}</h2><p className="tk-sub">{tx("Chipta va chek shu raqamga SMS")}{sale.telegram_delivery ? tx(" va Telegram") : ""}{" "}{tx("orqali yuboriladi")}</p></div>
              <div className="tk-form">
                <F label={tx("Ism familiya")} hint={tx("Lotin harflarida")} err={fields.buyer_name}><input className="input" autoComplete="name" value={name} onChange={(e) => setName(e.target.value)} placeholder={tx("Aziz Karimov")} /></F>
                <F label={tx("Telefon")} hint={tx("Chipta havolasi shu raqamga keladi")} err={fields.phone}><input className="input" inputMode="tel" autoComplete="tel" value={phone} onChange={(e) => setPhone(fmtPhone(e.target.value))} /></F>
                <F label={tx("Email (ixtiyoriy)")} hint={tx("Chek nusxasi uchun")} err={fields.email}><input className="input" type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="aziz@example.uz" /></F>
                {sale.telegram_delivery && (
                  <label className="tk-toggle"><span><b>{tx("Telegram bot orqali olish")}</b><small>{tx("@unitedmfl_bot chiptani darhol yuboradi")}</small></span><input type="checkbox" role="switch" checked={telegram} onChange={(e) => setTelegram(e.target.checked)} /></label>
                )}
              </div>
            </section>
            {named.map((z) => (
              <section key={z.zone_key} className="card card-pad stack">
                <div><h2 className="h4">2. {z.title}{" "}{tx("— chipta egalari")}</h2><p className="tk-sub">{z.title}{" "}{tx("chiptalari ismga yoziladi — kirishda shaxsni tasdiqlovchi hujjat so‘ralishi mumkin")}</p></div>
                {Array.from({ length: qty[z.zone_key] }, (_, i) => (
                  <div key={i} className="stack" style={{ gap: 8 }}>
                    {i === 0 && <label className="tk-check"><input type="checkbox" checked={selfHolder} onChange={(e) => setSelfHolder(e.target.checked)} />{" "}{tx("Egasi — xaridorning o‘zi")}</label>}
                    <F label={`${i + 1}-chipta egasining ismi`} hint={tx("Hujjatdagi kabi yozing")} err={fields[`h_${z.zone_key}_${i}`]}>
                      <input className="input" disabled={i === 0 && selfHolder} value={i === 0 && selfHolder ? name : (holders[z.zone_key] || [])[i] || ""}
                        onChange={(e) => setHolders((h) => { const l = [...(h[z.zone_key] || [])]; l[i] = e.target.value; return { ...h, [z.zone_key]: l }; })} />
                    </F>
                  </div>
                ))}
              </section>
            ))}
            <section className="card card-pad stack">
              <h2 className="h4">{named.length ? 3 : 2}{tx(". To‘lov usuli")}</h2>
              {sale.providers.length === 0 ? <div className="tk-alert danger">{tx("Onlayn to‘lov hozircha ulanmagan — chiptalarni stadion kassasidan oling.")}</div> : (
                <div className="tk-pay">
                  {sale.providers.map((p) => (
                    <label key={p} className={provider === p ? "on" : ""}>
                      <input type="radio" name="provider" checked={provider === p} onChange={() => setProvider(p)} />
                      <i>{PROVIDERS[p]?.tag || p.slice(0, 2).toUpperCase()}</i>
                      <span><b>{PROVIDERS[p]?.name || p}</b><small>{PROVIDERS[p]?.sub}</small></span>
                    </label>
                  ))}
                </div>
              )}
              {fields.provider && <small className="tk-err">{fields.provider}</small>}
              <label className="tk-check"><input type="checkbox" checked={agree} onChange={(e) => setAgree(e.target.checked)} />{" "}{tx("Ommaviy oferta va chiptani qaytarish shartlari bilan tanishdim")}</label>
              {fields.agree && <small className="tk-err">{fields.agree}</small>}
            </section>
          </>
        )}
      </div>
      {summary}
    </div>
  );
}

function alertMsg(m: string) {
  const el = document.getElementById("tk-toast");
  if (!el) return;
  el.textContent = m; el.dataset.show = "1";
  window.setTimeout(() => { delete el.dataset.show; }, 4500);
}

function fmtPhone(v: string) {
  let d = v.replace(/\D/g, "");
  if (!d.startsWith("998")) d = "998" + d.replace(/^998?/, "");
  d = d.slice(0, 12);
  const p = [d.slice(0, 3), d.slice(3, 5), d.slice(5, 8), d.slice(8, 10), d.slice(10, 12)].filter(Boolean);
  return "+" + p.join(" ");
}

function F({ label, hint, err, children }: { label: string; hint?: string; err?: string; children: React.ReactNode }) {
  return <div className={`field${err ? " has-err" : ""}`}><label>{label}</label>{children}{err ? <small className="tk-err">{err}</small> : hint ? <small className="muted">{hint}</small> : null}</div>;
}

function Closed({ sale }: { sale: PublicSale }) {
  const tx = useT();
  const t: Record<string, [string, string]> = {
    none: [tx("Chipta sotuvi hali boshlanmagan"), tx("Sotuv ochilganda shu sahifada «Chipta sotib olish» tugmasi paydo bo‘ladi.")],
    soon: [tx("Sotuv tez orada boshlanadi"), sale.sale_from ? tx("Sotuv {0}, {1} da ochiladi.", fmtDate(sale.sale_from), fmtTime(sale.sale_from)) : ""],
    paused: [tx("Sotuv vaqtincha to‘xtatilgan"), tx("Birozdan keyin qayta kiring.")],
    closed: [tx("Onlayn sotuv yakunlandi"), tx("Qolgan chiptalarni stadion kassasidan so‘rang.")],
    sold_out: [tx("Barcha chiptalar sotildi"), tx("Qaytarilgan chiptalar shu sahifada yana sotuvga chiqadi.")],
  };
  const [h, p] = t[sale.status] || t.none;
  return <div className="card card-pad tk-empty"><Info size={28} /><h2 className="h3">{h}</h2><p className="muted">{p}</p></div>;
}
