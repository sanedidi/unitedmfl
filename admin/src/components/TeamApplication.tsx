import { useState } from "react";
import { Link } from "react-router";
import { api, blobUrl, type Page } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useLoad } from "@/lib/hooks";
import { fmtDateTime } from "@/lib/format";
import type { Player } from "@/lib/types";
import { I } from "./Icons";
import { Badge, useToast } from "./ui";

import { tx } from "@/lib/i18n";
type TeamApp = {
  id: number; number: string; status: string;
  submitted_at: string | null; decided_at: string | null; decided_by: string; phone_verified: boolean;
  rep: { name: string; role: string; phone: string; telegram: string; email: string };
  consents: { rules: boolean; players: boolean; personal: boolean };
  players: number; staff: number;
};

const REP_ROLE: Record<string, string> = { captain: tx("Kapitan"), manager: tx("Menejer"), coach: tx("Murabbiy"), other: tx("Boshqa") };

// the media bot keeps the manager's phone as digits, 9 digits → 998…
const digits = (p: string) => { const d = (p || "").replace(/\D/g, ""); return d.length === 9 ? "998" + d : d; };

/** What the team sent in its registration form: the representative, the dates and the consents. Nothing for a team made by hand. */
export function TeamApplicationCard({ teamId, team }: { teamId: number; team: Record<string, any> | null }) {
  const { can } = useAuth();
  const toast = useToast();
  const { data } = useLoad(() => api.get<{ application: TeamApp | null }>(`/admin/teams/${teamId}/application`).then((r) => r.application).catch(() => null), [teamId]);
  if (!data) return null;
  const a = data, r = a.rep;
  const mayOpen = can("applications");
  const managerPhone = String(team?.manager_phone || "");
  const otherManager = managerPhone && managerPhone !== digits(r.phone);
  async function exportXlsx() {
    try {
      const u = await blobUrl(`/admin/applications/${a.id}/export.xlsx`);
      const el = document.createElement("a");
      el.href = u;
      el.download = `TARKIB-${team?.short_name || a.id}.xlsx`;
      el.click();
    } catch (e) {
      toast(e instanceof Error ? e.message : tx("Yuklab bo‘lmadi"), "error");
    }
  }
  const consent = (ok: boolean) => ok ? <Badge tone="ok">{tx("Ha")}</Badge> : <Badge tone="warn">{tx("Yo‘q")}</Badge>;
  return (
    <div className="card">
      <div className="card-head"><h3>{tx("Ariza ma’lumotlari")}</h3><Badge tone="ok">{tx("Tasdiqlangan")}</Badge></div>
      <div className="card-pad stack" style={{ gap: 12 }}>
        <div className="note-box small">
          {[tx("Ariza {0}", a.number),
            a.submitted_at && tx("yuborildi {0}", fmtDateTime(a.submitted_at)),
            a.decided_at && tx("tasdiqlandi {0}", fmtDateTime(a.decided_at)),
            a.decided_by].filter(Boolean).join(" · ")}
        </div>
        <div className="caps-label">{tx("Vakil (ariza topshirgan)")}</div>
      </div>
      <div className="kv-list">
        <div><span>{tx("Ism")}</span><span>{r.name || "—"}</span></div>
        <div><span>{tx("Roli")}</span><span>{REP_ROLE[r.role] || r.role || "—"}</span></div>
        <div><span>{tx("Telefon")}</span><span className="row" style={{ gap: 8, justifyContent: "flex-end" }}>{a.phone_verified && <Badge tone="ok">{tx("SMS orqali tasdiqlangan")}</Badge>}{r.phone || "—"}</span></div>
        <div><span>{tx("Telegram")}</span><span>{r.telegram || "—"}</span></div>
        <div><span>{tx("Email")}</span><span>{r.email || "—"}</span></div>
      </div>
      <div className="card-pad stack" style={{ gap: 12 }}>
        <div className="alert info small"><I.alert size={14} /><span>{otherManager
          ? tx("Media-botdagi jamoa menejeri hozir boshqa: {0}, +{1}. O‘zgartirish: «Menejer» kartasida (o‘ngda).", team?.manager_name || "—", managerPhone)
          : tx("Bu telefon media-botda jamoa menejeri raqami sifatida ishlatiladi. O‘zgartirish: «Menejer» kartasida (o‘ngda).")}</span></div>
        <div className="caps-label">{tx("Roziliklar")}</div>
      </div>
      <div className="kv-list">
        <div><span>{tx("Liga qoidalari bilan tanishdim")}</span><span>{consent(a.consents.rules)}</span></div>
        <div><span>{tx("O‘yinchilar roziligi olingan")}</span><span>{consent(a.consents.players)}</span></div>
        <div><span>{tx("Shaxsiy ma’lumotlarni qayta ishlashga rozilik")}</span><span>{consent(a.consents.personal)}</span></div>
      </div>
      {mayOpen && (
        <div className="card-pad row" style={{ gap: 12, flexWrap: "wrap" }}>
          <Link className="btn" to={`/applications/${a.id}`}>{tx("Arizani ochish")}</Link>
          <button type="button" className="btn" onClick={exportXlsx}><I.download size={16} />{" "}{tx("TARKIB.xlsx yuklab olish")}</button>
        </div>
      )}
    </div>
  );
}

/** Squad counters on the team page: players, media persons and staff, and the photos zip. */
export function TeamRosterCard({ teamId, team, version }: { teamId: number; team?: Record<string, any> | null; version: number }) {
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const players = useLoad(() => api.get<Page<Player>>(`/admin/players?team_id=${teamId}&limit=200`).then((p) => p.items).catch(() => null), [teamId, version]);
  const staff = useLoad(() => api.get<Page<unknown>>(`/admin/team-staff?team_id=${teamId}&limit=100`).then((p) => p.items.length).catch(() => null), [teamId, version]);
  if (!players.data) return null;
  const active = players.data.filter((p) => p.is_active);
  const media = active.filter((p) => p.is_media).length;
  const withPhoto = active.filter((p) => p.photo_url).length;
  // every active player's photo named «10 - Name», approved kit photos apart, and the names list — one zip
  async function download() {
    setBusy(true);
    try {
      const u = await blobUrl(`/admin/teams/${teamId}/photos.zip`);
      const el = document.createElement("a");
      el.href = u;
      el.download = `${tx("Rasmlar")}-${String(team?.short_name || team?.name || teamId).replace(/[\\/:*?"<>|]+/g, " ").trim()}.zip`;
      el.click();
      setTimeout(() => URL.revokeObjectURL(u), 60_000);
    } catch (e) {
      toast(e instanceof Error ? e.message : tx("Yuklab bo‘lmadi"), "error");
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="card">
      <div className="card-head"><h3>{tx("Tarkib")}</h3></div>
      <div className="kv-list">
        <div><span>{tx("O‘yinchilar")}</span><span>{tx("{0} ta", active.length - media)}</span></div>
        <div><span>{tx("Media shaxslar")}</span><span>{tx("{0} ta", media)}</span></div>
        <div><span>{tx("Shtab")}</span><span>{staff.data == null ? "—" : tx("{0} kishi", staff.data)}</span></div>
      </div>
      {active.length > 0 && (
        <div className="card-pad stack" style={{ gap: 8 }}>
          <button type="button" className="btn btn-block" onClick={download} disabled={busy}><I.download size={16} />{" "}{busy ? tx("Tayyorlanmoqda…") : tx("Rasmlar va ro‘yxatni yuklab olish")}</button>
          <span className="muted small">{tx("ZIP: {0} ta rasm (fayl nomi — raqam va ism) va ismlar ro‘yxati.", withPhoto)}</span>
        </div>
      )}
    </div>
  );
}
