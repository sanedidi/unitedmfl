import { useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { api } from "@/lib/api";
import { useLoad } from "@/lib/hooks";
import { tx } from "@/lib/i18n";
import { fmtDate } from "@/lib/format";
import { PageHead } from "@/components/Layout";
import { ErrorBox, Loading, useConfirm, useToast } from "@/components/ui";
import { I } from "@/components/Icons";
import { accountOK, errText, FORMAT_LABEL, FORMATS, handle, isPrivate, PLATFORM_NAME, PLATFORMS, type Account, type Accounts, type Platform } from "@/lib/social";
import { Card, PlatformIcon } from "./parts";

/* P3 · Akkauntlar — ulanish va audit holati */

const HOW: Record<Platform, { method: string; scopes: string; limit: (used: number) => string; audit: string }> = {
  instagram: { method: "Instagram Login", scopes: "basic, content_publish", limit: (n) => tx("{0} / 100 post · 24 soat", n), audit: tx("Audit shart emas: liga o‘z akkauntiga post qiladi.") },
  youtube: { method: "Google OAuth", scopes: "youtube.upload", limit: (n) => tx("{0} / 100 yuklash · bugun", n), audit: tx("Audit o‘tguncha API orqali yuklangan videolar «Shaxsiy» bo‘ladi.") },
  tiktok: { method: "TikTok Login Kit", scopes: "video.publish, video.upload", limit: () => tx("≈15 post · kun (TikTok belgilaydi)"), audit: tx("Audit o‘tguncha postlar «Faqat men» rejimida chiqadi, akkaunt esa joylash paytida yopiq (private) bo‘lishi kerak.") },
};

export function SocialAccounts() {
  const { data, error, loading, reload, setData } = useLoad(() => api.get<Accounts>("/admin/social/accounts"), []);
  const [sp, setSp] = useSearchParams();
  const toast = useToast();
  useEffect(() => {
    const c = sp.get("connected"), e = sp.get("error");
    if (c) toast(tx("{0} ulandi", PLATFORM_NAME[c as Platform] || c));
    if (e) toast(`${PLATFORM_NAME[sp.get("platform") as Platform] || ""}: ${e}`, "error");
    if (c || e) setSp({}, { replace: true });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const head = <PageHead pre={<Link to="/social">{tx("Ijtimoiy tarmoqlar")}</Link>} title={tx("Akkauntlar")}
    sub={tx("Liga akkauntlarini bir marta ulang — keyin postlar shu akkauntlardan chiqadi")}
    actions={<Link className="btn" to="/social">{tx("Postlarga qaytish")}</Link>} />;
  if (error) return <>{head}<div className="card card-pad"><ErrorBox error={error} retry={reload} /></div></>;
  if (loading && !data) return <>{head}<Loading /></>;
  if (!data) return null;
  const st = data.setup;
  const missing = PLATFORMS.filter((p) => !data.accounts.find((a) => a.platform === p)?.configured);
  return (
    <>
      {head}
      {data.can_connect && (!st.admin_ok || !st.media_ok || missing.length > 0) && (
        <div className="alert warn" style={{ marginBottom: 16 }}>
          <I.alert size={16} />
          <div className="stack" style={{ gap: 4 }}>
            <b>{tx("Serverda sozlash kerak (.env)")}</b>
            {!st.admin_ok && <span>{tx("ADMIN_PUBLIC_URL — admin panelning https:// manzili (hozir: {0}).", st.admin_url || "—")}</span>}
            {!st.media_ok && <span>{tx("SOCIAL_MEDIA_URL yoki PUBLIC_BASE_URL — https:// manzil: Instagram va TikTok fayllarni shu manzildan yuklab oladi (hozir: {0}).", st.media_url || "—")}</span>}
            {missing.length > 0 && <span>{tx("Ilova kalitlari kiritilmagan: {0}.", missing.map((p) => PLATFORM_NAME[p]).join(", "))}</span>}
          </div>
        </div>
      )}
      <div className="soc-accts">
        {PLATFORMS.map((p) => <AccountCard key={p} a={data.accounts.find((x) => x.platform === p)!} data={data} set={setData} />)}
      </div>
      <div className="soc-cols" style={{ marginTop: 16 }}>
        <Card title={tx("Qanday ishlaydi")}>
          <div className="wb-steps">
            {[
              tx("«Ulash» — platformaning o‘z oynasi ochiladi, liga akkauntiga kirib ruxsat berasiz. Parol bizga kelmaydi, faqat token saqlanadi (shifrlangan)."),
              tx("Postni yaratishda har platforma uchun formatni tanlaysiz. Server faylni o‘zi platformalarga yuboradi — brauzerni yopsangiz ham davom etadi."),
              tx("Rejalashtirilgan postni server belgilangan vaqtda o‘zi chiqaradi. Natija va havolalar postlar ro‘yxatida ko‘rinadi."),
              tx("Token muddati tugasa yoki post chiqmasa — Dashboard va Telegram’ga (Live-pult boti) xabar keladi."),
            ].map((t, i) => <div key={i}><span>{i + 1}</span><p>{t}</p></div>)}
          </div>
        </Card>
        {data.can_connect && (
          <Card title={tx("Redirect URI")} sub={tx("Dasturchi kabinetlarida shu manzillarni kiriting")}>
            <div className="stack" style={{ gap: 8 }}>
              {PLATFORMS.map((p) => (
                <div key={p} className="stack" style={{ gap: 2 }}>
                  <span className="small b">{PLATFORM_NAME[p]}</span>
                  <code className="soc-code">{st.redirects[p] || tx("ADMIN_PUBLIC_URL kiritilmagan")}</code>
                </div>
              ))}
            </div>
          </Card>
        )}
      </div>
    </>
  );
}

function AccountCard({ a, data, set }: { a: Account; data: Accounts; set: (d: Accounts) => void }) {
  const toast = useToast();
  const confirm = useConfirm();
  const [busy, setBusy] = useState("");
  const p = a.platform;
  const ok = accountOK(a);
  const admin = data.can_connect;
  async function connect() {
    setBusy("connect");
    try { const r = await api.post<{ url: string }>(`/admin/social/accounts/${p}/connect`); window.location.href = r.url; }
    catch (e) { toast(errText(e), "error"); setBusy(""); }
  }
  async function useFeed() {
    setBusy("feed");
    try { set(await api.post<Accounts>("/admin/social/accounts/instagram/use-feed")); toast(tx("Instagram ulandi")); }
    catch (e) { toast(errText(e), "error"); } finally { setBusy(""); }
  }
  async function disconnect() {
    if (!(await confirm({ title: tx("{0} akkauntini uzish", PLATFORM_NAME[p]), text: tx("Token o‘chiriladi. Chiqqan postlar joyida qoladi; rejalashtirilgan postlar bu platformaga chiqmaydi."), ok: tx("Uzish"), danger: true }))) return;
    try { set(await api.del<Accounts>(`/admin/social/accounts/${p}`)); toast(tx("Uzildi")); } catch (e) { toast(errText(e), "error"); }
  }
  async function audited(v: boolean) {
    try { set(await api.patch<Accounts>(`/admin/social/accounts/${p}`, { audited: v })); toast(v ? tx("Postlar endi ommaviy chiqadi") : tx("Postlar shaxsiy chiqadi")); }
    catch (e) { toast(errText(e), "error"); }
  }
  const h = HOW[p];
  const exp = p === "instagram" ? a.expires_at : a.refresh_expires_at;
  const tokenText = !a.connected ? "—" : a.problem === "token_invalid" ? tx("yaroqsiz — qayta ulang")
    : p === "youtube" ? tx("muddatsiz (refresh token)") : exp ? tx("{0} gacha · avto-yangilanadi", fmtDate(exp)) : tx("muddatsiz");
  return (
    <div className="card soc-acct">
      <div className="card-pad stack" style={{ gap: 14 }}>
        <div className="row" style={{ gap: 12 }}>
          {a.avatar ? <img className="soc-avatar" src={a.avatar} alt="" /> : <PlatformIcon p={p} size={40} />}
          <div className="grow stack" style={{ gap: 2, minWidth: 0 }}>
            <h3 className="row" style={{ gap: 6 }}>{a.avatar && <PlatformIcon p={p} size={18} />}{PLATFORM_NAME[p]}</h3>
            <span className="muted small ellipsis">{a.connected ? handle(a) : tx("Ulanmagan")}</span>
          </div>
        </div>
        <span className={`badge ${!a.connected ? "" : !ok ? "danger" : isPrivate(a) ? "warn" : "ok"}`} style={{ alignSelf: "flex-start" }}>
          {!a.connected ? tx("Ulanmagan") : !ok ? tx("Qayta ulash kerak") : isPrivate(a) ? tx("Audit kutilmoqda") : tx("Ulangan")}
        </span>
        <div className="soc-kv">
          <div><span>{tx("Ulash usuli")}</span><b>{p === "instagram" && a.api === "facebook" ? "Facebook Login" : h.method}</b></div>
          <div><span>{tx("Ruxsatlar")}</span><b>{h.scopes}</b></div>
          <div><span>{tx("Token")}</span><b className={a.problem === "token_invalid" ? "danger-text" : ""}>{tokenText}</b></div>
          <div><span>{tx("Limit")}</span><b>{h.limit(data.used_24h[p] || 0)}</b></div>
          <div><span>{tx("Formatlar")}</span><b>{FORMATS[p].map((f) => FORMAT_LABEL[f]).join(", ")}</b></div>
          {a.connected_at && <div><span>{tx("Ulagan")}</span><b>{a.connected_by || "—"} · {fmtDate(a.connected_at)}</b></div>}
        </div>
        {a.problem === "token_invalid" && a.last_error ? <div className="soc-note danger"><span>{a.last_error}</span></div>
          : <div className="soc-note"><span>{p !== "instagram" && a.audited ? tx("Audit o‘tgan: postlar tanlangan ko‘rinish bilan chiqadi.") : h.audit}</span></div>}
        {admin && p !== "instagram" && a.connected && (
          <label className="toggle-row"><span><b>{tx("Audit o‘tdi")}</b><small>{tx("Platforma ilovani tasdiqlagach yoqing")}</small></span>
            <input type="checkbox" className="switch lime" checked={a.audited} onChange={(e) => audited(e.target.checked)} /></label>
        )}
        {admin ? (
          <div className="row wrap" style={{ gap: 8 }}>
            <button className={`btn ${ok ? "" : "btn-primary"}`} disabled={!!busy || !a.configured || !data.setup.admin_ok} onClick={connect}
              title={!a.configured ? tx("Serverda ilova kalitlari kiritilmagan") : !data.setup.admin_ok ? tx("ADMIN_PUBLIC_URL https bo‘lishi kerak") : undefined}>
              {busy === "connect" ? tx("Ochilmoqda…") : a.connected ? tx("Qayta ulash") : tx("Ulash")}
            </button>
            {p === "instagram" && !a.connected && data.instagram_feed.available && (
              <button className="btn" disabled={!!busy} onClick={useFeed}>{busy === "feed" ? tx("Tekshirilmoqda…") : tx("Lenta akkauntidan (@{0})", data.instagram_feed.username || "")}</button>
            )}
            {a.connected && <button className="btn btn-ghost" onClick={disconnect}>{tx("Uzish")}</button>}
          </div>
        ) : <span className="muted small">{tx("Akkauntlarni administrator ulaydi")}</span>}
      </div>
    </div>
  );
}
