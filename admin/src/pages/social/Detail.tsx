import { useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { api } from "@/lib/api";
import { useLoad } from "@/lib/hooks";
import { Allowed } from "@/lib/auth";
import { tx } from "@/lib/i18n";
import { fmtDateTime } from "@/lib/format";
import { PageHead } from "@/components/Layout";
import { ErrorBox, Loading, useConfirm, useToast } from "@/components/ui";
import { I } from "@/components/Icons";
import { errText, firstLine, fmtDur, FORMAT_LABEL, PLATFORM_NAME, POST_STATE, TARGET_STATE, TT_PRIVACY, whenLabel, YT_PRIVACY, type Post, type Target } from "@/lib/social";
import { Card, PlatformIcon } from "./parts";

/* P4 · Post tafsilotlari — natija har platformada */

export function SocialDetail() {
  const { id } = useParams();
  const nav = useNavigate();
  const toast = useToast();
  const confirm = useConfirm();
  const { data: p, error, loading, reload, setData } = useLoad(() => api.get<Post>(`/admin/social/posts/${id}`), [id]);
  const [busy, setBusy] = useState("");
  const live = p && (p.state === "publishing" || (p.state === "scheduled" && p.scheduled_at && new Date(p.scheduled_at).getTime() - Date.now() < 120000));
  useEffect(() => {
    if (!live) return;
    const t = setInterval(reload, 4000);
    return () => clearInterval(t);
  }, [live, reload]);

  const title = p ? firstLine(p.caption, 70) || tx("Post #{0}", p.id) : tx("Post");
  const head = (actions?: React.ReactNode) => (
    <PageHead pre={<><Link to="/social">{tx("Ijtimoiy tarmoqlar")}</Link>{p ? ` / ${tx("Post #{0}", p.id)}` : ""}</>} title={title}
      sub={p ? <>{POST_STATE[p.state].label}{p.scheduled_at ? ` · ${whenLabel(p.scheduled_at)}` : ""}{p.created_by ? ` · ${tx("Muallif: {0}", p.created_by)}` : ""}</> : undefined}
      actions={actions} />
  );
  if (error) return <>{head()}<div className="card card-pad"><ErrorBox error={error} retry={reload} /></div></>;
  if (loading && !p) return <>{head()}<Loading /></>;
  if (!p) return null;

  const editable = p.targets.every((t) => t.state === "draft" || t.state === "scheduled");
  const hasScheduled = p.targets.some((t) => t.state === "scheduled");
  const publishing = p.targets.some((t) => t.state === "publishing");

  async function act(kind: string, fn: () => Promise<Post>, ok: string) {
    setBusy(kind);
    try { setData(await fn()); toast(ok); } catch (e) { toast(errText(e), "error"); } finally { setBusy(""); }
  }
  async function remove() {
    if (!(await confirm({ title: tx("Postni o‘chirish"), text: tx("Post ro‘yxatdan va serverdan o‘chiriladi. Instagram, YouTube va TikTok’da chiqqan postlar joyida qoladi — ularni platformaning o‘zida o‘chiring."), ok: tx("O‘chirish"), danger: true }))) return;
    try { await api.del(`/admin/social/posts/${p!.id}`); toast(tx("O‘chirildi")); nav("/social"); } catch (e) { toast(errText(e), "error"); }
  }

  return (
    <>
      {head(<>
        <Allowed to="create"><Link className="btn" to={`/social/new?copy=${p.id}`}><I.copy size={16} />{" "}{tx("Nusxa yaratish")}</Link></Allowed>
        {hasScheduled && <Allowed to="edit"><button className="btn" disabled={!!busy} onClick={() => act("cancel", () => api.post<Post>(`/admin/social/posts/${p.id}/cancel`), tx("Reja bekor qilindi"))}>{tx("Rejani bekor qilish")}</button></Allowed>}
        {editable && <Allowed to="edit"><Link className="btn btn-primary" to={`/social/${p.id}/edit`}><I.edit size={16} />{" "}{tx("Tahrirlash")}</Link></Allowed>}
      </>)}
      <div className="soc-cols">
        <div className="stack" style={{ gap: 16, minWidth: 0 }}>
          <Card title={tx("Har platformada")} pad={false}>
            {p.targets.length === 0 && <div className="card-pad muted">{tx("Platforma tanlanmagan")}</div>}
            {p.targets.map((t) => <Result key={t.platform} t={t} busy={busy === "retry-" + t.platform}
              retry={() => act("retry-" + t.platform, () => api.post<Post>(`/admin/social/posts/${p.id}/retry`, { platform: t.platform }), tx("Qayta urinish navbatga qo‘yildi"))} />)}
          </Card>
          <Card title={tx("Kontent")}>
            <div className="soc-content">
              <div className="soc-gallery">
                {p.media.map((m, i) => (
                  <a key={i} href={m.url} target="_blank" rel="noreferrer" className="soc-gthumb" title={m.name}>
                    {m.kind === "video" ? <video src={`${m.url}#t=${(p.cover_ms || 500) / 1000}`} muted preload="metadata" /> : <img src={m.url} alt="" />}
                    {m.kind === "video" && <span className="soc-mbadge">▶ {fmtDur(m.duration)}</span>}
                  </a>
                ))}
                {!p.media.length && <span className="muted small">{tx("Fayllar o‘chirilgan (30 kundan keyin)")}</span>}
              </div>
              <div className="stack" style={{ gap: 6, minWidth: 0 }}>
                <span className="small b muted">{tx("Umumiy matn")}</span>
                <p className="soc-caption">{p.caption || <span className="muted">{tx("Matnsiz")}</span>}</p>
                <span className="muted small">{tx("Bog‘langan:")} {p.match ? p.match.label : tx("match yo‘q")}{p.team ? ` · ${p.team.label}` : ""}</span>
              </div>
            </div>
          </Card>
        </div>
        <aside className="stack" style={{ gap: 16 }}>
          <Card title={tx("Jurnal")}>
            <div className="stack" style={{ gap: 12 }}>
              {!p.log?.length && <span className="muted small">{tx("Hali hodisa yo‘q")}</span>}
              {p.log?.map((l, i) => (
                <div key={i} className="row" style={{ gap: 10, alignItems: "flex-start" }}>
                  <i className={`soc-dot log-${l.level}`} style={{ marginTop: 5 }} />
                  <div className="stack" style={{ gap: 2, minWidth: 0 }}><b className="small">{l.text}</b><small className="muted">{fmtDateTime(l.at)}</small></div>
                </div>
              ))}
            </div>
          </Card>
          <Allowed to="delete">
            <Card title={tx("Boshqa amallar")}>
              <div className="stack" style={{ gap: 10 }}>
                <span className="muted small">{tx("Chiqqan postni o‘chirish platformaning o‘zida qilinadi: bu yerdan faqat ro‘yxatdan olib tashlanadi.")}</span>
                <button className="btn btn-danger" style={{ alignSelf: "flex-start" }} disabled={publishing} title={publishing ? tx("Post hozir joylanmoqda — tugashini kuting") : undefined} onClick={remove}>{tx("Ro‘yxatdan olib tashlash")}</button>
              </div>
            </Card>
          </Allowed>
        </aside>
      </div>
    </>
  );
}

function Result({ t, retry, busy }: { t: Target; retry: () => void; busy: boolean }) {
  const st = TARGET_STATE[t.state];
  const extra = t.platform === "youtube" ? `${t.title}${t.options.privacy ? ` · ${YT_PRIVACY[t.options.privacy]}` : ""}`
    : t.platform === "tiktok" && t.options.privacy ? TT_PRIVACY[t.options.privacy] : "";
  return (
    <div className="soc-result">
      <PlatformIcon p={t.platform} size={32} />
      <div className="grow stack" style={{ gap: 6, minWidth: 0 }}>
        <div className="row wrap" style={{ gap: 10 }}>
          <b>{PLATFORM_NAME[t.platform]} · {FORMAT_LABEL[t.format]}</b>
          <span className={`badge ${st.tone}`}>{st.label}</span>
          {extra && <span className="muted small ellipsis">{extra}</span>}
        </div>
        {t.state === "publishing" && (
          <div className="stack" style={{ gap: 4 }}>
            <div className="progress" style={{ maxWidth: 320 }}><i style={{ width: `${Math.max(5, t.percent)}%` }} /></div>
            <span className="muted small">{t.percent > 0 && t.percent < 100 ? tx("Yuklanmoqda: {0}%", t.percent) : tx("Platforma qayta ishlamoqda…")}{t.attempts ? ` · ${tx("qayta urinish {0}/3", t.attempts)}` : ""}{t.error ? ` · ${t.error}` : ""}</span>
          </div>
        )}
        {t.state === "scheduled" && <span className="muted small">{t.next_try_at ? tx("Chiqadi: {0}", whenLabel(t.next_try_at)) : ""}</span>}
        {t.remote_url && <a className="soc-link" href={t.remote_url} target="_blank" rel="noreferrer">{t.remote_url.replace(/^https?:\/\//, "")}</a>}
        {t.published_at && <span className="muted small">{tx("Joylandi: {0}", fmtDateTime(t.published_at))}{t.state === "private" ? ` · ${tx("faqat siz ko‘rasiz — ilovada ochish mumkin")}` : ""}</span>}
        {t.state === "failed" && <span className="danger-text small">{t.error}{t.attempts ? ` · ${tx("{0} marta urinildi", t.attempts + 1)}` : ""}</span>}
        {t.note && <span className="warn-text small">{t.note}</span>}
        {t.state === "failed" && (
          <Allowed to="edit">
            <div className="row wrap" style={{ gap: 8, paddingTop: 4 }}>
              <button className="btn btn-primary btn-sm" disabled={busy} onClick={retry}>{busy ? tx("Yuborilmoqda…") : tx("Qayta urinish")}</button>
              {/qayta ul/.test(t.error) && <Link className="btn btn-sm" to="/social/accounts">{tx("Akkauntni qayta ulash")}</Link>}
            </div>
          </Allowed>
        )}
      </div>
    </div>
  );
}
