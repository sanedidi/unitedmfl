"use client";
import { useEffect, useMemo, useRef, useState } from "react";
import { fmtSum, type Layout, type Section, type Stand, type ZoneOffer } from "@/lib/tickets";
import { FIRST_ROW_M, ROW_DEPTH_M, ROW_RISE_M, renderView, rowGeo, seatGeo, type SeatGeo } from "@/lib/seatview";
import { useT } from "@/lib/i18n";

/** Seat id as the API expects it: SECTION:ROW:N. */
export const seatId = (sec: string, row: string, n: number) => `${sec}:${row}:${n}`;
export function parseSeat(id: string) {
  const [sec, row, n] = id.split(":");
  return { sec, row, n: Number(n) };
}

type Ref = { st: Stand; s: Section };
type SeatInfo = { id: string; ri: number; n: number; zone: string; offer?: ZoneOffer; free: boolean };

const zoneOfSeat = (s: Section, ri: number, n: number) => {
  for (const [k, nums] of Object.entries(s.rows[ri].zone_seats || {})) if (nums.includes(n)) return k;
  return s.zone;
};

/** Numbered sections that sell at least one seat in a numbered zone of this match. */
export function pickableSections(layout: Layout, offers: ZoneOffer[]): Ref[] {
  const zones = new Set(offers.filter((o) => o.mode === "numbered").map((o) => o.zone_key));
  const out: Ref[] = [];
  for (const st of layout.stands) for (const s of st.sections) {
    if (s.seat_mode !== "numbered") continue;
    const zs = new Set([s.zone, ...s.rows.flatMap((r) => Object.keys(r.zone_seats || {}))]);
    if ([...zs].some((z) => zones.has(z))) out.push({ st, s });
  }
  return out;
}

export function SeatPicker({ layout, offers, unavailable, picked, onToggle, active, onActive, sections }: {
  layout: Layout; offers: ZoneOffer[]; unavailable: Set<string>; picked: string[];
  onToggle: (id: string, zone: string) => void; active: string; onActive: (key: string) => void; sections: Ref[];
}) {
  const tx = useT();
  const ref = sections.find((x) => x.s.key === active) || sections[0];
  const byZone = useMemo(() => Object.fromEntries(offers.map((o) => [o.zone_key, o])), [offers]);
  const [focus, setFocus] = useState<string>("");
  const [hover, setHover] = useState<{ id: string; x: number; y: number } | null>(null);
  const [zoom, setZoom] = useState(1);
  const [sheet, setSheet] = useState(false);
  const scroller = useRef<HTMLDivElement>(null);
  const box = useRef<HTMLDivElement>(null);
  const [boxW, setBoxW] = useState(0);
  const [phone, setPhone] = useState(false);
  const [vp, setVp] = useState({ l: 0, w: 1 });

  const s = ref?.s, st = ref?.st;
  const maxSeats = s ? s.rows.reduce((m, r) => Math.max(m, r.seats), 0) : 0;
  // rank of every row (0 = nearest to the pitch) from the stand geometry
  const ranks = useMemo(() => (s && st ? s.rows.map((_, ri) => seatGeo(layout, st, s, ri, 1).rank) : []), [layout, st, s]);
  const seats = useMemo(() => {
    if (!s) return [] as SeatInfo[][];
    return s.rows.map((r, ri) => {
      const row: SeatInfo[] = [];
      for (let n = 1; n <= r.seats; n++) {
        if (r.removed?.includes(n)) continue;
        const id = seatId(s.key, r.label, n), zone = zoneOfSeat(s, ri, n), offer = byZone[zone];
        row.push({ id, ri, n, zone, offer, free: !!offer && offer.mode === "numbered" && offer.left > 0 && !unavailable.has(id) });
      }
      return row;
    });
  }, [s, byZone, unavailable]);
  const pickedHere = picked.filter((id) => s && id.startsWith(s.key + ":"));
  // the seat the view is shown for: clicked one, else a picked one, else the middle of the section
  const viewId = (focus && s && focus.startsWith(s.key + ":") ? focus : "") || pickedHere[pickedHere.length - 1] || "";
  const viewSeat = useMemo(() => {
    if (!s || !st) return null;
    if (viewId) { const p = parseSeat(viewId); const ri = s.rows.findIndex((r) => r.label === p.row); if (ri >= 0) return { ri, n: p.n }; }
    const ri = ranks.indexOf(Math.floor(s.rows.length * 0.6)) >= 0 ? ranks.indexOf(Math.floor(s.rows.length * 0.6)) : 0;
    return { ri, n: Math.max(1, Math.round((s.rows[ri]?.seats || 1) / 2)) };
  }, [s, st, viewId, ranks]);
  const geo = useMemo(() => (s && st && viewSeat ? seatGeo(layout, st, s, viewSeat.ri, viewSeat.n) : null), [layout, s, st, viewSeat]);

  // phones start zoomed in so a seat is big enough for a finger
  useEffect(() => { if (window.matchMedia("(max-width: 900px)").matches) { setPhone(true); setZoom(1.45); } }, []);
  useEffect(() => {
    const el = box.current; if (!el) return;
    const ro = new ResizeObserver(() => setBoxW(el.clientWidth)); ro.observe(el); setBoxW(el.clientWidth);
    return () => ro.disconnect();
  }, []);
  useEffect(() => { setFocus(""); setHover(null); }, [active]);
  useEffect(() => { setHover(null); if (scroller.current) scroller.current.scrollLeft = (scroller.current.scrollWidth - scroller.current.clientWidth) / 2; }, [active, zoom]);
  const onScroll = () => { const el = scroller.current; if (el) setVp({ l: el.scrollLeft / el.scrollWidth, w: el.clientWidth / el.scrollWidth }); };
  useEffect(onScroll, [zoom, active, seats]);

  if (!s || !st || !geo || !viewSeat) return null;
  // desktop: the whole row fits the box; phone: big seats and horizontal swipe
  const aisles = (s.aisle_after || []).filter((a) => a < maxSeats).length;
  const fit = boxW ? Math.floor((boxW - 24 - 72) / (maxSeats * 1.2 + aisles)) : 14;
  const size = phone ? Math.round(14 * zoom) : Math.round(Math.max(8, Math.min(16, fit)) * zoom), gap = Math.max(3, Math.round(size * 0.2)), aisle = size;
  const xOf = (n: number) => {
    const pos = s.numbering === "rtl" ? maxSeats + 1 - n : n;
    return (pos - 1) * (size + gap) + (s.aisle_after || []).filter((a) => a < pos).length * aisle;
  };
  const gridW = xOf(s.numbering === "rtl" ? 1 : maxSeats) + size;
  const rowH = size + Math.round(gap * 2.2);
  const order = s.rows.map((_, ri) => ri).sort((a, b) => ranks[b] - ranks[a]); // far rows on top
  const hoverSeat = hover ? seats.flat().find((x) => x.id === hover.id) : null;
  const viewRow = s.rows[viewSeat.ri].label;
  const third = Math.max(1, Math.round(s.rows.length / 3));
  const rowAtRank = (k: number) => s.rows[ranks.indexOf(Math.min(s.rows.length - 1, Math.max(0, k)))]?.label ?? String(k + 1);
  const groups = [
    { k: Math.min(1, s.rows.length - 1), lab: tx("Pastki qatorlar {0}–{1}", rowAtRank(0), rowAtRank(third - 1)), sub: tx("Yaqin, past burchak — uzoq tomoni siqiladi") },
    { k: Math.floor(s.rows.length / 2), lab: tx("O‘rta qatorlar {0}–{1}", rowAtRank(third), rowAtRank(2 * third - 1)), sub: tx("Yaqinlik va ko‘rinish muvozanati") },
    { k: s.rows.length - 1, lab: tx("Yuqori qatorlar {0}–{1}", rowAtRank(2 * third), rowAtRank(s.rows.length - 1)), sub: tx("Butun maydon, taktika yaxshi ko‘rinadi") },
  ];
  const curGroup = geo.rank < third ? 0 : geo.rank < 2 * third ? 1 : 2;
  const seatLabel = tx("{0} · {1}-qator · {2}-joy", s.name, viewRow, viewSeat.n);
  const verdict = geo.rank >= 2 * third ? tx("butun maydon ko‘rinadi") : geo.rank >= third ? tx("yaxshi muvozanat") : tx("maydonga yaqin");
  const facts = (
    <div className="sp-facts">
      <div><b>{fmtM(geo.floor)}</b><small>{tx("qator balandligi")}</small></div>
      <div><b>≈ {Math.round(geo.edge)} m</b><small>{tx("maydon chetigacha")}</small></div>
      <div><b>{geo.rank + 1} / {s.rows.length}</b><small>{tx("qator (maydondan)")}</small></div>
    </div>
  );
  const switcher = pickedHere.length > 1 && (
    <div className="sp-switch" role="tablist">
      {pickedHere.map((id) => { const p = parseSeat(id); return <button key={id} role="tab" aria-selected={id === viewId} className={id === viewId ? "on" : ""} onClick={() => setFocus(id)}>{tx("{0}-joy", p.n)}</button>; })}
    </div>
  );
  const compare = (
    <div className="sp-compare">
      {groups.map((gr, i) => (
        <figure key={i} className={i === curGroup ? "on" : ""}>
          <SeatView geo={rowGeo(geo, gr.k)} w={268} h={140} />
          <figcaption><b>{gr.lab}</b><small>{gr.sub}</small></figcaption>
        </figure>
      ))}
    </div>
  );

  return (
    <section className="card card-pad sp">
      <div className="tk-head"><h2 className="h4">{tx("2. Joyni tanlang — {0}", s.name)}</h2><small className="muted">{tx("Joyni bosing · ko‘rinish pastda yangilanadi")}</small></div>
      {sections.length > 1 && (
        <div className="sp-tabs" role="tablist" aria-label={tx("Sektorlar")}>
          {sections.map(({ s: x }) => {
            const n = picked.filter((id) => id.startsWith(x.key + ":")).length;
            return <button key={x.key} role="tab" aria-selected={x.key === s.key} className={x.key === s.key ? "on" : ""} onClick={() => onActive(x.key)}>{x.name}{n > 0 && <i>{n}</i>}</button>;
          })}
        </div>
      )}
      <div className="sp-top">
        <div className="sp-gridbox" ref={box}>
          {vp.w < 0.999 && (
            <div className="sp-mini" aria-hidden="true"><span style={{ left: `${vp.l * 100}%`, width: `${vp.w * 100}%` }} /></div>
          )}
          <div className="sp-zoom">
            <button aria-label={tx("Kattalashtirish")} disabled={zoom >= 2.1} onClick={() => setZoom((z) => Math.min(2.15, z + 0.35))}>+</button>
            <button aria-label={tx("Kichraytirish")} disabled={zoom <= 1} onClick={() => setZoom((z) => Math.max(1, z - 0.35))}>−</button>
          </div>
          <p className="sp-up">{tx("↑ orqa qatorlar balandroq")}</p>
          <div className="sp-scroll" ref={scroller} onScroll={onScroll} onMouseLeave={() => setHover(null)}>
            <div className="sp-grid" style={{ width: gridW + 64, height: order.length * rowH + 8 }}>
              {order.map((ri, k) => {
                const y = k * rowH, isView = ri === viewSeat.ri;
                return (
                  <div key={ri}>
                    <span className="sp-band" style={{ top: y - 3, height: size + 6, width: gridW + 8, opacity: 0.35 + (ranks[ri] / Math.max(1, s.rows.length - 1)) * 0.65 }} />
                    <span className={`sp-rl${isView ? " on" : ""}`} style={{ top: y, height: size }}>{s.rows[ri].label}</span>
                    <span className={`sp-rl r${isView ? " on" : ""}`} style={{ top: y, height: size, left: gridW + 40 }}>{s.rows[ri].label}</span>
                    {seats[ri].map((x) => {
                      const on = picked.includes(x.id);
                      return (
                        <button key={x.id} type="button"
                          className={`sp-seat${on ? " on" : ""}${!x.free && !on ? " off" : ""}${x.offer?.kind === "vip" ? " vip" : ""}`}
                          style={{ left: xOf(x.n) + 28, top: y, width: size, height: size }}
                          disabled={!x.free && !on}
                          aria-pressed={on}
                          aria-label={tx("{0}-qator, {1}-joy", s.rows[ri].label, x.n) + (x.offer ? `, ${fmtSum(x.offer.price)}` : "")}
                          onPointerEnter={(e) => {
                            if (e.pointerType !== "mouse" || !box.current) return;
                            const b = box.current.getBoundingClientRect(), r = e.currentTarget.getBoundingClientRect();
                            setHover({ id: x.id, x: r.right - b.left + 6, y: r.top - b.top - 10 });
                          }}
                          onClick={() => { onToggle(x.id, x.zone); setFocus(x.id); }}>
                          {on && size >= 18 ? x.n : null}
                        </button>
                      );
                    })}
                  </div>
                );
              })}
            </div>
          </div>
              {hoverSeat && hover && (
                <div className="sp-tip" style={{ left: Math.min(hover.x, boxW - 190), top: Math.max(0, hover.y - 30) }}>
                  <b>{tx("{0}-qator · {1}-joy", s.rows[hoverSeat.ri].label, hoverSeat.n)}</b>
                  <small>{hoverSeat.free || picked.includes(hoverSeat.id) ? `${hoverSeat.offer ? fmtSum(hoverSeat.offer.price) : ""} · ${tx("qator balandligi {0}", fmtM(ROW_RISE_M * (ranks[hoverSeat.ri] + 1)))}` : tx("Band")}</small>
                </div>
              )}
          <div className="sp-pitch">{tx("MAYDON")}</div>
          <div className="sp-legend">
            <span><i />{tx("Bo‘sh")}</span><span><i className="on" />{tx("Tanlangan")}</span><span><i className="off" />{tx("Band")}</span>
          </div>
        </div>
        <Profile geo={geo} rows={s.rows.length} label={tx("Siz · {0}-qator, {1}-joy", viewRow, viewSeat.n)} eyeText={tx("ko‘z balandligi ≈ {0}", fmtM(geo.eye))} edgeText={tx("maydon chetigacha ≈ {0} m", Math.round(geo.edge))} />
      </div>

      {pickedHere.length > 0 && (
        <div className="sp-chips">
          {pickedHere.map((id) => { const p = parseSeat(id); return (
            <button key={id} onClick={() => onToggle(id, "")} aria-label={tx("Bekor qilish")}>{tx("{0}-qator · {1}-joy", p.row, p.n)} <span aria-hidden="true">✕</span></button>
          ); })}
        </div>
      )}

      {/* desktop: big view inline */}
      <div className="sp-view sp-desk">
        <div className="sp-vhead"><h3>{tx("Joydan ko‘rinish")}</h3>{switcher}</div>
        <div className="sp-big">
          <SeatView geo={geo} w={838} h={400} />
          <span className="sp-chip"><b>{seatLabel}</b><em>{verdict}</em></span>
          <span className="sp-note">{tx("Taxminiy ko‘rinish · sxema asosida")}</span>
        </div>
        {compare}
      </div>

      {/* mobile: preview + bottom sheet */}
      <button type="button" className="sp-preview sp-mob" onClick={() => setSheet(true)}>
        <SeatView geo={geo} w={326} h={170} />
        <span className="sp-chip"><b>{tx("{0}-joydan ko‘rinish", viewSeat.n)}</b></span>
        <span className="sp-expand">⤢ {tx("Kattalashtirish")}</span>
      </button>
      {sheet && (
        <div className="sp-sheet-wrap" role="dialog" aria-modal="true" aria-label={tx("Joydan ko‘rinish")} onClick={() => setSheet(false)}>
          <div className="sp-sheet" onClick={(e) => e.stopPropagation()}>
            <i className="sp-grab" />
            <div className="sp-vhead"><div><h3>{tx("Joydan ko‘rinish")}</h3><small className="muted">{seatLabel}{byZone[zoneOfSeat(s, viewSeat.ri, viewSeat.n)] ? ` · ${fmtSum(byZone[zoneOfSeat(s, viewSeat.ri, viewSeat.n)].price)}` : ""}</small></div>
              <button className="sp-x" aria-label={tx("Yopish")} onClick={() => setSheet(false)}>✕</button></div>
            <div className="sp-big"><SeatView geo={geo} w={358} h={220} /><span className="sp-chip"><em>{verdict}</em></span></div>
            <small className="muted">{tx("Taxminiy ko‘rinish · sxema asosida · telefonni yotqizing — keng ekran")}</small>
            {switcher}
            {facts}
            <Profile geo={geo} rows={s.rows.length} compact />
            <h4>{tx("Boshqa qatorlardan")}</h4>
            {compare}
            <button className="btn btn-primary btn-lg btn-block" onClick={() => setSheet(false)}>{pickedHere.length ? tx("Tayyor") : tx("Yopish")}</button>
          </div>
        </div>
      )}
    </section>
  );
}

const fmtM = (m: number) => `${m.toFixed(1).replace(".", ",")} m`;

/** Perspective view from a seat, drawn by lib/seatview. */
export function SeatView({ geo, w, h }: { geo: SeatGeo; w: number; h: number }) {
  const shapes = useMemo(() => renderView(geo, w, h), [geo, w, h]);
  const id = `sky${w}x${h}`;
  return (
    <svg className="sp-svg" viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="xMidYMid slice" role="img" aria-hidden="true">
      <defs><linearGradient id={id} x1="0" y1="0" x2="0" y2="1"><stop offset="0" stopColor="#8FC0E8" /><stop offset="1" stopColor="#DCEBF6" /></linearGradient></defs>
      <rect width={w} height={h} fill={`url(#${id})`} />
      {shapes.map((p, i) => <path key={i} d={p.d} fill={p.fill || "none"} stroke={p.stroke} strokeWidth={p.sw} strokeLinejoin="round" />)}
    </svg>
  );
}

/** Side cut of the stand: steps, the chosen seat and its sight lines. */
function Profile({ geo, rows, label, eyeText, edgeText, compact }: { geo: SeatGeo; rows: number; label?: string; eyeText?: string; edgeText?: string; compact?: boolean }) {
  const tx = useT();
  const W = compact ? 358 : 320, H = compact ? 120 : 300;
  const depth = FIRST_ROW_M + rows * ROW_DEPTH_M, height = rows * ROW_RISE_M;
  const pad = 12, pitchShown = compact ? 10 : 8;
  const sc = Math.min((W - pad * 2) / (depth + pitchShown), (H - (compact ? 30 : 120)) / Math.max(height + 1.5, 1));
  const ox = pad + pitchShown * sc, gy = H - (compact ? 24 : 40);
  const X = (m: number) => ox + m * sc, Y = (h: number) => gy - h * sc;
  let d = `M${X(FIRST_ROW_M)} ${gy}`;
  for (let i = 0; i < rows; i++) d += `L${X(FIRST_ROW_M + i * ROW_DEPTH_M)} ${Y(ROW_RISE_M * (i + 1))}L${X(FIRST_ROW_M + (i + 1) * ROW_DEPTH_M)} ${Y(ROW_RISE_M * (i + 1))}`;
  d += `L${X(depth)} ${gy}Z`;
  const ex = X(geo.edge), ey = Y(geo.eye);
  const half = Math.min(geo.pitch.l, geo.pitch.w) / 2; // to the middle of the pitch
  const cxm = X(-half), endX = 0, endY = ey + ((gy - ey) * (endX - ex)) / (cxm - ex);
  return (
    <figure className={`sp-prof${compact ? " compact" : ""}`}>
      <figcaption><b>{tx("Tribuna kesimi")}</b>{!compact && <small>{tx("Qatorlar zinapoya bo‘lib ko‘tariladi")}</small>}</figcaption>
      <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label={tx("Tribuna kesimi")}>
        <rect x={0} y={gy} width={ox} height={5} fill="#2E6B45" />
        <rect x={ox} y={gy} width={X(FIRST_ROW_M) - ox} height={4} fill="#9CA2AA" />
        <text x={8} y={gy + 16} fontSize={10} fill="#2E6B45" fontWeight={600}>{tx("← maydon")}</text>
        <path d={d} fill="#D5D9DE" stroke="#B4BAC2" />
        {Array.from({ length: rows }, (_, i) => {
          const on = i === geo.rank, x = X(FIRST_ROW_M + (i + 0.5) * ROW_DEPTH_M);
          return <rect key={i} x={x - 3} y={Y(ROW_RISE_M * (i + 1)) - 7} width={6} height={7} rx={1.5} fill={on ? "#91DA27" : "#7C838E"} stroke={on ? "#15181C" : "none"} />;
        })}
        <line x1={ex} y1={ey} x2={endX} y2={endY} stroke="#76B91A" strokeWidth={1.4} strokeDasharray="4 3" />
        <line x1={ex} y1={ey} x2={ox} y2={gy} stroke="#76B91A" strokeWidth={1.4} strokeDasharray="4 3" />
        <circle cx={ex} cy={ey} r={5} fill="#91DA27" stroke="#15181C" strokeWidth={1.5} />
        {!compact && label && (
          <text x={12} y={28} fontSize={11} fill="#15181C" fontWeight={500}>
            <tspan x={12} dy={0}>{label}</tspan><tspan x={12} dy={15}>{eyeText}</tspan><tspan x={12} dy={15}>{edgeText}</tspan>
          </text>
        )}
        {!compact && <text x={X(FIRST_ROW_M)} y={gy + 16} fontSize={9} fill="#6E7581">{tx("1-qator · {0}", fmtM(ROW_RISE_M))}</text>}
      </svg>
    </figure>
  );
}
