import type { ReactNode } from "react";
import { tx } from "@/lib/i18n";
import { FORMAT_LABEL, PLATFORM_NAME, TARGET_STATE, type Platform, type Target } from "@/lib/social";

/** Platform marks (simple glyphs on the platform colour). */
export function PlatformIcon({ p, size = 20 }: { p: Platform | string; size?: number }) {
  const common = { width: size, height: size, viewBox: "0 0 20 20", "aria-label": PLATFORM_NAME[p as Platform] || p, role: "img" } as const;
  if (p === "instagram")
    return (
      <svg {...common} className="soc-ico"><rect width="20" height="20" rx="5" fill="#E1306C" /><rect x="4.5" y="4.5" width="11" height="11" rx="3.2" fill="none" stroke="#fff" strokeWidth="1.6" /><circle cx="10" cy="10" r="2.6" fill="none" stroke="#fff" strokeWidth="1.6" /><circle cx="13.3" cy="6.7" r=".9" fill="#fff" /></svg>
    );
  if (p === "youtube")
    return <svg {...common} className="soc-ico"><rect width="20" height="20" rx="5" fill="#FF0000" /><path d="M8 6.5v7l6-3.5z" fill="#fff" /></svg>;
  return (
    <svg {...common} className="soc-ico"><rect width="20" height="20" rx="5" fill="#111" /><path d="M11.2 4.5v7.3a2.3 2.3 0 1 1-2.3-2.3M11.2 4.5c.3 1.6 1.5 2.7 3.1 2.8" fill="none" stroke="#fff" strokeWidth="1.7" strokeLinecap="round" /></svg>
  );
}

export const StateDot = ({ state }: { state: string }) => <i className={`soc-dot ${state}`} />;

/** One platform line of a post: icon · format · status. */
export function TargetLine({ t, compact }: { t: Target; compact?: boolean }) {
  const st = TARGET_STATE[t.state];
  let note = "";
  if (t.state === "publishing") note = t.percent > 0 && t.percent < 100 ? `${t.percent}%` : t.attempts ? tx("qayta urinish {0}/3", t.attempts) : "";
  if (t.state === "failed" && t.error) note = t.error.replace(/^(Instagram|YouTube|TikTok): /, "");
  return (
    <div className={`soc-tline${compact ? " compact" : ""}`}>
      <PlatformIcon p={t.platform} size={16} />
      <span className="soc-fmt">{FORMAT_LABEL[t.format] || t.format}</span>
      <StateDot state={t.state} />
      <span className={t.state === "failed" ? "danger-text ellipsis" : "ellipsis"} title={note || undefined}>{st.label}{note ? ` · ${note}` : ""}</span>
    </div>
  );
}

export function Card({ title, sub, right, children, pad = true, className = "" }: { title?: ReactNode; sub?: ReactNode; right?: ReactNode; children: ReactNode; pad?: boolean; className?: string }) {
  return (
    <div className={`card ${className}`}>
      {title && (
        <div className="card-head">
          <div className="stack" style={{ gap: 2 }}><h2>{title}</h2>{sub && <span className="muted small">{sub}</span>}</div>
          {right}
        </div>
      )}
      {pad ? <div className="card-pad">{children}</div> : children}
    </div>
  );
}

export function Toggle({ on, onChange, disabled, label }: { on: boolean; onChange: (v: boolean) => void; disabled?: boolean; label: string }) {
  return <input type="checkbox" className="switch lime" aria-label={label} checked={on} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />;
}

export function Seg<T extends string>({ value, options, onChange, disabled }: { value: T; options: { v: T; label: string; why?: string }[]; onChange: (v: T) => void; disabled?: boolean }) {
  return (
    <div className="seg" role="group">
      {options.map((o) => (
        <button key={o.v} type="button" aria-pressed={value === o.v} disabled={disabled || !!o.why} title={o.why || undefined}
          className={o.why ? "soc-seg-off" : undefined} onClick={() => onChange(o.v)}>{o.label}</button>
      ))}
    </div>
  );
}
