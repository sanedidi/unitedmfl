import { useState } from "react";
import { createPortal } from "react-dom";
import { api } from "@/lib/api";
import { usePage } from "@/lib/auth";
import { useLoad } from "@/lib/hooks";
import { fmtPhone, ManagerModal, type MTeam } from "@/pages/MediaPlan";
import { Badge } from "./ui";

import { tx } from "@/lib/i18n";
/** The team's media manager on the team page: who it is, whether the media bot is linked, and setting it. */
export function TeamManagerCard({ teamId }: { teamId: number }) {
  const pg = usePage();
  const res = useLoad(() => api.get<{ team: MTeam; bot: boolean }>(`/admin/teams/${teamId}/manager`).catch(() => null), [teamId]);
  const [open, setOpen] = useState(false);
  if (!res.data) return null;
  const t = res.data.team;
  const linked = t.bot.length > 0;
  const state = !t.manager_phone ? "none" : linked ? "ok" : "wait";
  return (
    <div className="card">
      <div className="card-head"><h3>{tx("Menejer")}</h3>
        {state === "ok" ? <Badge tone="ok">{tx("Bot ulangan")}</Badge> : state === "wait" ? <Badge tone="warn">{tx("Botga kirmagan")}</Badge> : <Badge plain>{tx("Yo‘q")}</Badge>}
      </div>
      {state === "none"
        ? <div className="card-pad muted small">{tx("Menejer media-botda kunlik topshiriqlar va eslatmalarni oladi, Instagram havolalarini yuboradi.")}</div>
        : <div className="kv-list">
            <div><span>{tx("Ism")}</span><span>{t.manager_name || "—"}</span></div>
            <div><span>{tx("Telefon")}</span><span>{fmtPhone(t.manager_phone)}</span></div>
            {linked && <div><span>{tx("Telegram")}</span><span>{t.bot.map((b) => (b.username ? `@${b.username}` : b.name)).join(", ")}</span></div>}
          </div>}
      <div className="card-pad stack" style={{ gap: 10, paddingTop: state === "none" ? 0 : undefined }}>
        {state === "wait" && <span className="muted small">{tx("Menejer Media botda /start ni bosib, «Telefon raqamni yuborish» orqali shu raqamni yuborishi kerak.")}</span>}
        {!res.data.bot && <span className="muted small">{tx("Media bot ulanmagan — eslatmalar yuborilmaydi.")}</span>}
        {pg.edit && <button type="button" className="btn btn-block" onClick={() => setOpen(true)}>{state === "none" ? tx("Menejer biriktirish") : tx("O‘zgartirish")}</button>}
      </div>
      {/* the card sits inside the team form: the modal goes to <body> so its buttons and Enter do not submit that form */}
      {open && createPortal(
        <ManagerModal team={t} path={`/admin/teams/${teamId}/manager`} onClose={() => setOpen(false)} onDone={() => { setOpen(false); res.reload(); }} />,
        document.body)}
    </div>
  );
}
