"use client";
import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ArrowRight, Close, Instagram, Telegram } from "./Icons";
import { sized } from "@/lib/img";
import { useT } from "@/lib/i18n";

/** One person of the «Jamoamiz» page, already in the page language. */
export type Person = {
  id: number;
  name: string;
  role: string;
  bio: string;
  photo: string;
  instagram: string;
  telegram: string;
  group: string;
};

const igUrl = (u: string) => `https://www.instagram.com/${encodeURIComponent(u)}/`;
const tgUrl = (u: string) => `https://t.me/${encodeURIComponent(u)}`;

/** «Jasur Toshmatov» → «JT»: shown when there is no photo. */
export function initialsOf(name: string) {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  return ((parts[0]?.[0] || "") + (parts.length > 1 ? parts[parts.length - 1][0] : "")).toUpperCase() || "?";
}

function Photo({ p, width, className }: { p: Person; width: number; className: string }) {
  return (
    <div className={className}>
      {p.photo
        // eslint-disable-next-line @next/next/no-img-element
        ? <img {...sized(p.photo, width)} alt={p.name} loading="lazy" decoding="async" />
        : <span className="staff-initials" aria-hidden>{initialsOf(p.name)}</span>}
    </div>
  );
}

function Socials({ p, size = 16 }: { p: Person; size?: number }) {
  const tx = useT();
  if (!p.instagram && !p.telegram) return null;
  return (
    <span className="staff-socials" onClick={(e) => e.stopPropagation()}>
      {p.instagram && <a href={igUrl(p.instagram)} target="_blank" rel="noopener noreferrer" aria-label={tx("{0} — Instagram", p.name)}><Instagram size={size} /></a>}
      {p.telegram && <a href={tgUrl(p.telegram)} target="_blank" rel="noopener noreferrer" aria-label={tx("{0} — Telegram", p.name)}><Telegram size={size} /></a>}
    </span>
  );
}

/** A card of the grid (or a wide leadership card); opens the bio window. */
export function StaffCard({ p, large }: { p: Person; large?: boolean }) {
  const tx = useT();
  const [open, setOpen] = useState(false);
  const show = () => setOpen(true);
  return (
    <>
      <article className={`staff-card${large ? " large" : ""}`} onClick={show}>
        <Photo p={p} width={large ? 280 : 320} className="staff-photo" />
        <div className="staff-info">
          {large && <span className="overline staff-role-over">{p.role}</span>}
          <h3 className="staff-name">
            <button type="button" onClick={(e) => { e.stopPropagation(); show(); }} aria-haspopup="dialog">{p.name}</button>
          </h3>
          {!large && p.role && <span className="staff-role">{p.role}</span>}
          {p.bio && <p className="staff-bio">{p.bio}</p>}
          <div className="staff-foot">
            <Socials p={p} />
            {large && p.instagram && <span className="staff-handle">@{p.instagram}</span>}
            {!large && <span className="staff-more" aria-hidden>{tx("Batafsil")} <ArrowRight size={16} /></span>}
          </div>
        </div>
      </article>
      {open && <StaffModal p={p} onClose={() => setOpen(false)} />}
    </>
  );
}

/** Full bio: a window on wide screens, a sheet from the bottom on phones. */
function StaffModal({ p, onClose }: { p: Person; onClose: () => void }) {
  const tx = useT();
  const closeRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    const prev = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    const opener = document.activeElement as HTMLElement | null;
    closeRef.current?.focus();
    const key = (e: KeyboardEvent) => { if (e.key === "Escape") onClose(); };
    window.addEventListener("keydown", key);
    return () => {
      document.body.style.overflow = prev;
      window.removeEventListener("keydown", key);
      opener?.focus?.();
    };
  }, [onClose]);
  return createPortal(
    <div className="staff-modal" role="dialog" aria-modal="true" aria-labelledby={`staff-${p.id}`} onClick={(e) => { if (e.target === e.currentTarget) onClose(); }}>
      <div className="staff-modal-box">
        <span className="staff-grab" aria-hidden />
        <Photo p={p} width={360} className="staff-modal-photo" />
        <div className="staff-modal-body">
          <div className="staff-modal-top">
            <span className="overline">{[p.group, p.role].filter(Boolean).join(" · ")}</span>
            <button ref={closeRef} type="button" className="icon-btn" onClick={onClose} aria-label={tx("Yopish")}><Close size={20} /></button>
          </div>
          <h2 className="h2" id={`staff-${p.id}`}>{p.name}</h2>
          {p.bio && <p className="staff-modal-bio">{p.bio}</p>}
          {(p.instagram || p.telegram) && (
            <div className="staff-links">
              {p.instagram && <a href={igUrl(p.instagram)} target="_blank" rel="noopener noreferrer"><Instagram size={18} /><b>Instagram</b><span>@{p.instagram}</span><ArrowRight size={16} /></a>}
              {p.telegram && <a href={tgUrl(p.telegram)} target="_blank" rel="noopener noreferrer"><Telegram size={18} /><b>Telegram</b><span>@{p.telegram}</span><ArrowRight size={16} /></a>}
            </div>
          )}
        </div>
      </div>
    </div>,
    document.body,
  );
}
