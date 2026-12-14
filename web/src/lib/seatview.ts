// View from a seat: a small perspective renderer for the checkout.
// The layout has no real heights, so the stand is modelled as standard steps:
// the first row starts FIRST_ROW_M metres from the touchline, every next row is
// ROW_DEPTH_M further back and ROW_RISE_M higher. The pitch is scaled so its
// long side is PITCH_LEN_M. Output is a list of SVG polygons/polylines.
import { sectionMatrix, type Layout, type Section, type Stand } from "./tickets";

export const PITCH_LEN_M = 40;
export const FIRST_ROW_M = 3;
export const ROW_DEPTH_M = 0.85;
export const ROW_RISE_M = 0.45;
export const EYE_M = 1.15; // seated eye height above the row floor

const P = 10, SEAT = 8, AISLE = 8; // canvas units, same as lib/tickets

type V2 = [number, number];
type V3 = [number, number, number];

export type SeatGeo = {
  rank: number;      // 0 = row nearest to the pitch
  rows: number;      // rows in the section
  floor: number;     // row floor height, m
  eye: number;       // eye height, m
  edge: number;      // horizontal distance to the touchline, m
  cam: V3;           // eye position in pitch metres (pitch centre = 0,0; y up)
  foot: V2;          // nearest point of the pitch edge
  n: V2;             // unit normal from the pitch edge towards the stand
  pitch: { l: number; w: number }; // pitch size in metres (x, y)
};

const sub2 = (a: V2, b: V2): V2 => [a[0] - b[0], a[1] - b[1]];
const len2 = (a: V2) => Math.hypot(a[0], a[1]);

/** Position of seat n of row index ri in a section, canvas units. */
export function seatCanvasPos(st: Stand, s: Section, ri: number, n: number): V2 {
  const max = s.rows.reduce((m, r) => Math.max(m, r.seats), 0);
  const pos = s.numbering === "rtl" ? max + 1 - n : n;
  const x = (pos - 1) * P + (s.aisle_after || []).filter((a) => a < pos).length * AISLE + SEAT / 2;
  const y = ri * P + SEAT / 2;
  const m = sectionMatrix(st, s);
  return [m[0] * x + m[2] * y + m[4], m[1] * x + m[3] * y + m[5]];
}

export function seatGeo(l: Layout, st: Stand, s: Section, ri: number, n: number): SeatGeo {
  const p = l.pitch;
  const k = Math.max(p.w, p.h) / PITCH_LEN_M;
  const cx = p.x + p.w / 2, cy = p.y + p.h / 2;
  const toM = (c: V2): V2 => [(c[0] - cx) / k, -(c[1] - cy) / k]; // flip y: right-handed ground
  const pl = p.w / k, pw = p.h / k;
  const nearest = (q: V2): V2 => [Math.max(-pl / 2, Math.min(pl / 2, q[0])), Math.max(-pw / 2, Math.min(pw / 2, q[1]))];
  // which row faces the pitch: compare the first and last row of this section
  const mid = Math.max(1, Math.round((s.rows[0]?.seats || 1) / 2));
  const d0 = len2(sub2(toM(seatCanvasPos(st, s, 0, mid)), nearest(toM(seatCanvasPos(st, s, 0, mid)))));
  const last = s.rows.length - 1;
  const d1 = len2(sub2(toM(seatCanvasPos(st, s, last, mid)), nearest(toM(seatCanvasPos(st, s, last, mid)))));
  const rank = d1 >= d0 ? ri : last - ri;
  const seat = toM(seatCanvasPos(st, s, ri, n));
  const foot = nearest(seat);
  let nv = sub2(seat, foot);
  if (len2(nv) < 1e-6) nv = len2(seat) > 1e-6 ? seat : [0, -1];
  // snap the normal to the nearest pitch side (stands face the pitch square-on)
  const nn: V2 = Math.abs(nv[0]) / pl > Math.abs(nv[1]) / pw ? [Math.sign(nv[0]) || 1, 0] : [0, Math.sign(nv[1]) || -1];
  const footSide: V2 = nn[0] !== 0 ? [nn[0] * pl / 2, foot[1]] : [foot[0], nn[1] * pw / 2];
  const edge = FIRST_ROW_M + (rank + 0.5) * ROW_DEPTH_M;
  const floor = ROW_RISE_M * (rank + 1);
  const eye = floor + EYE_M;
  return { rank, rows: s.rows.length, floor, eye, edge, cam: [footSide[0] + nn[0] * edge, footSide[1] + nn[1] * edge, eye], foot: footSide, n: nn, pitch: { l: pl, w: pw } };
}

/** Same geometry for a generic row of a straight stand on the long side (comparison thumbnails). */
export function rowGeo(g: SeatGeo, rank: number): SeatGeo {
  const edge = FIRST_ROW_M + (rank + 0.5) * ROW_DEPTH_M, floor = ROW_RISE_M * (rank + 1), eye = floor + EYE_M;
  return { ...g, rank, floor, eye, edge, cam: [g.foot[0] + g.n[0] * edge, g.foot[1] + g.n[1] * edge, eye] };
}

export type Shape = { d: string; fill?: string; stroke?: string; sw?: number };

/** Renders the view from g into SVG paths for a w×h viewport. */
export function renderView(g: SeatGeo, w: number, h: number): Shape[] {
  const [nx, ny] = g.n;
  const tx = -ny, ty = nx; // along the touchline
  const { l: L, w: W } = g.pitch;
  const C = g.cam;
  // look at a point on the pitch a bit past the middle, pulled towards the seat sideways
  const lat = g.foot[0] * tx + g.foot[1] * ty;
  const T: V3 = [tx * lat * 0.4 - nx * 0.05, ty * lat * 0.4 - ny * 0.05, 0];
  const f = norm([T[0] - C[0], T[1] - C[1], T[2] - C[2]]);
  const r = norm(cross(f, [0, 0, 1]));
  const u = cross(r, f);
  const F = w / 2 / Math.tan((52 * Math.PI) / 180);
  const NEAR = 0.25;
  const cam = (p: V3): V3 => { const v: V3 = [p[0] - C[0], p[1] - C[1], p[2] - C[2]]; return [dot(v, r), dot(v, u), dot(v, f)]; };
  const proj = (c: V3): V2 => [w / 2 + (F * c[0]) / c[2], h * 0.42 - (F * c[1]) / c[2]];
  const out: Shape[] = [];
  const poly = (pts: V3[], fill?: string, stroke?: string, sw = 1.2, closed = true) => {
    let cs = pts.map(cam);
    cs = closed ? clipPoly(cs, NEAR) : cs;
    if (closed) {
      if (cs.length < 3) return;
      out.push({ d: "M" + cs.map(proj).map((p) => p[0].toFixed(1) + " " + p[1].toFixed(1)).join("L") + "Z", fill, stroke, sw });
    } else {
      let d = "";
      for (let i = 0; i + 1 < cs.length; i++) {
        const seg = clipSeg(cs[i], cs[i + 1], NEAR);
        if (!seg) continue;
        const a = proj(seg[0]), b = proj(seg[1]);
        d += `M${a[0].toFixed(1)} ${a[1].toFixed(1)}L${b[0].toFixed(1)} ${b[1].toFixed(1)}`;
      }
      if (d) out.push({ d, stroke, sw });
    }
  };
  // world helpers: along/away from the camera's touchline
  const O = g.foot;
  const P3 = (d: number, s: number, z: number): V3 => [O[0] + nx * d + tx * s, O[1] + ny * d + ty * s, z];
  const ring = 9, boards = 2.5;
  const ex = L / 2 + ring, ey = W / 2 + ring;
  // 1. walls/trees on the three far sides
  const sides: [V3, V3][] = [
    [[-ex, -ey, 0], [ex, -ey, 0]], [[ex, -ey, 0], [ex, ey, 0]], [[ex, ey, 0], [-ex, ey, 0]], [[-ex, ey, 0], [-ex, -ey, 0]],
  ];
  for (const [a, b] of sides) {
    const mid: V2 = [(a[0] + b[0]) / 2, (a[1] + b[1]) / 2];
    if (mid[0] * nx + mid[1] * ny > 0) continue; // the camera's own side
    poly([a, b, [b[0], b[1], 7], [(a[0] + b[0]) / 2, (a[1] + b[1]) / 2, 8.5], [a[0], a[1], 6.5]], "#6F8F63");
    poly([a, b, [b[0], b[1], 3], [a[0], a[1], 3]], "#8A939E");
  }
  // 2. ground
  poly([[-ex, -ey, 0], [ex, -ey, 0], [ex, ey, 0], [-ex, ey, 0]], "#4E7A52");
  // 3. ad boards around the pitch (camera side later)
  const bx = L / 2 + boards, by = W / 2 + boards;
  const boardLine = (a: V2, b: V2) => {
    const n = Math.max(2, Math.round(Math.hypot(b[0] - a[0], b[1] - a[1]) / 4.2));
    for (let i = 0; i < n; i++) {
      const p0: V2 = [a[0] + ((b[0] - a[0]) * i) / n, a[1] + ((b[1] - a[1]) * i) / n];
      const p1: V2 = [a[0] + ((b[0] - a[0]) * (i + 0.95)) / n, a[1] + ((b[1] - a[1]) * (i + 0.95)) / n];
      poly([[p0[0], p0[1], 0], [p1[0], p1[1], 0], [p1[0], p1[1], 0.85], [p0[0], p0[1], 0.85]], i % 2 ? "#15181C" : "#91DA27");
    }
  };
  const boardSides: [V2, V2][] = [[[-bx, -by], [bx, -by]], [[bx, -by], [bx, by]], [[bx, by], [-bx, by]], [[-bx, by], [-bx, -by]]];
  const mine = boardSides.filter(([a, b]) => ((a[0] + b[0]) / 2) * nx + ((a[1] + b[1]) / 2) * ny > 0);
  for (const s of boardSides) if (!mine.includes(s)) boardLine(s[0], s[1]);
  // 4. pitch stripes along the long axis
  const long = L >= W;
  const stripes = 10;
  for (let i = 0; i < stripes; i++) {
    if (long) { const x0 = -L / 2 + (L * i) / stripes, x1 = -L / 2 + (L * (i + 1)) / stripes; poly([[x0, -W / 2, 0], [x1, -W / 2, 0], [x1, W / 2, 0], [x0, W / 2, 0]], i % 2 ? "#3E7049" : "#467A51"); }
    else { const y0 = -W / 2 + (W * i) / stripes, y1 = -W / 2 + (W * (i + 1)) / stripes; poly([[-L / 2, y0, 0], [L / 2, y0, 0], [L / 2, y1, 0], [-L / 2, y1, 0]], i % 2 ? "#3E7049" : "#467A51"); }
  }
  // 5. lines (in long-axis frame: a along length, b across)
  const A = long ? L : W, B = long ? W : L;
  const at = (a: number, b: number, z = 0): V3 => (long ? [a, b, z] : [b, a, z]);
  const wl = "#FFFFFF";
  poly([at(-A / 2, -B / 2), at(A / 2, -B / 2), at(A / 2, B / 2), at(-A / 2, B / 2)], undefined, wl, 1.4);
  poly([at(0, -B / 2), at(0, B / 2)], undefined, wl, 1.4, false);
  const rc = Math.min(3, B * 0.15);
  poly(Array.from({ length: 41 }, (_, i) => at(rc * Math.cos((i / 40) * 2 * Math.PI), rc * Math.sin((i / 40) * 2 * Math.PI))), undefined, wl, 1.4);
  const pa = Math.min(6, A * 0.15), pb = Math.min(6, B * 0.3), gw = Math.min(1.5, B * 0.08);
  for (const sg of [-1, 1]) {
    const a0 = (sg * A) / 2, a1 = sg * (A / 2 - pa);
    poly([at(a0, -pb), at(a1, -pb), at(a1, pb), at(a0, pb)], undefined, wl, 1.4, false);
    poly([at(a0, -gw), at(a0, -gw, 2), at(a0, gw, 2), at(a0, gw)], undefined, wl, 2.2, false);
  }
  // 6. camera-side boards, then the stand in front of the seat
  for (const s of mine) boardLine(s[0], s[1]);
  const sMax = 90;
  const stepFront = (i: number) => FIRST_ROW_M + i * ROW_DEPTH_M; // front edge of row index i (0-based)
  poly([P3(FIRST_ROW_M, -sMax, 0), P3(FIRST_ROW_M, sMax, 0), P3(FIRST_ROW_M, sMax, ROW_RISE_M), P3(FIRST_ROW_M, -sMax, ROW_RISE_M)], "#8E949C");
  const camLat = (C[0] - O[0]) * tx + (C[1] - O[1]) * ty;
  for (let i = 0; i < g.rank; i++) {
    const z = ROW_RISE_M * (i + 1), d0 = stepFront(i), d1 = stepFront(i + 1);
    if (i > 0) poly([P3(d0, -sMax, z - ROW_RISE_M), P3(d0, sMax, z - ROW_RISE_M), P3(d0, sMax, z), P3(d0, -sMax, z)], "#8E949C");
    poly([P3(d0, -sMax, z), P3(d0, sMax, z), P3(d1, sMax, z), P3(d1, -sMax, z)], i % 2 ? "#B5BAC1" : "#C2C6CC");
    if (i >= g.rank - 4) {
      const ds = d1 - 0.15, dark = i === g.rank - 1 ? "#2B3038" : "#4F5661";
      for (let s = camLat - 14; s <= camLat + 14; s += 0.52)
        poly([P3(ds, s + 0.05, z), P3(ds, s + 0.45, z), P3(ds, s + 0.45, z + 0.45), P3(ds, s + 0.05, z + 0.45)], dark);
    }
  }
  poly([P3(FIRST_ROW_M, -sMax, ROW_RISE_M + 0.8), P3(FIRST_ROW_M, sMax, ROW_RISE_M + 0.8)], undefined, "#3A4049", 2, false);
  return out;
}

const dot = (a: V3, b: V3) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
const cross = (a: V3, b: V3): V3 => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];
const norm = (a: V3): V3 => { const l = Math.hypot(a[0], a[1], a[2]) || 1; return [a[0] / l, a[1] / l, a[2] / l]; };
const lerp = (a: V3, b: V3, t: number): V3 => [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t];

/** Sutherland–Hodgman against the plane z = near (camera space). */
function clipPoly(pts: V3[], near: number): V3[] {
  const out: V3[] = [];
  for (let i = 0; i < pts.length; i++) {
    const a = pts[i], b = pts[(i + 1) % pts.length];
    const ai = a[2] >= near, bi = b[2] >= near;
    if (ai) out.push(a);
    if (ai !== bi) out.push(lerp(a, b, (near - a[2]) / (b[2] - a[2])));
  }
  return out;
}
function clipSeg(a: V3, b: V3, near: number): [V3, V3] | null {
  if (a[2] < near && b[2] < near) return null;
  if (a[2] < near) a = lerp(a, b, (near - a[2]) / (b[2] - a[2]));
  if (b[2] < near) b = lerp(b, a, (near - b[2]) / (a[2] - b[2]));
  return [a, b];
}
