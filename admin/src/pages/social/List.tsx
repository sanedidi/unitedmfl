import { useEffect, useState } from "react";
import { Link, useNavigate } from "react-router";
import { api } from "@/lib/api";
import { useDebounced, useLoad } from "@/lib/hooks";
import { Allowed, useAuth } from "@/lib/auth";
import { tx } from "@/lib/i18n";
import { PageHead } from "@/components/Layout";
import { Empty, ErrorBox, Loading, Pager } from "@/components/ui";
import { I } from "@/components/Icons";
import {
  accountOK, fmtDur, firstLine, handle, isPrivate, PLATFORMS, whenLabel,
  type Accounts, type Post, type PostList,
} from "@/lib/social";
import { Card, PlatformIcon, TargetLine } from "./parts";

/* P1 · Ijtimoiy tarmoqlar — postlar ro‘yxati */

const FILTERS: [string, string][] = [
  ["all", tx("Hammasi")], ["scheduled", tx("Rejalashtirilgan")], ["publishing", tx("Joylanmoqda")],
  ["published", tx("Chiqdi")], ["failed", tx("Xato")], ["draft", tx("Qoralama")],
];

export function SocialList() {
  const nav = useNavigate();
  const [state, setState] = useState("all");
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  const dq = useDebounced(q, 300);
  const { data, error, loading, reload } = useLoad(
    () => api.get<PostList>(`/admin/social/posts?state=${state}&page=${page}&q=${encodeURIComponent(dq)}`), [state, page, dq]);
  const accts = useLoad(() => api.get<Accounts>("/admin/social/accounts"), []);
  useEffect(() => setPage(1), [state, dq]);
  // posts being published update by themselves
  const busy = data?.items.some((p) => p.state === "publishing" || (p.state === "scheduled" && p.scheduled_at && new Date(p.scheduled_at).getTime() - Date.now() < 120000));
  useEffect(() => {
    if (!busy) return;
    const t = setInterval(reload, 5000);
    return () => clearInterval(t);
  }, [busy, reload]);

  return (
    <>
      <PageHead title={tx("Ijtimoiy tarmoqlar")} sub={tx("Bitta post — Instagram, YouTube va TikTok’ga birdaniga")} actions={<>
        <Link className="btn" to="/social/accounts">{tx("Akkauntlar")}</Link>
        <Allowed to="create"><Link className="btn btn-primary" to="/social/new"><I.plus size={16} />{" "}{tx("Yangi post")}</Link></Allowed>
      </>} />
      <div className="soc-cols">
        <div className="stack" style={{ gap: 16, minWidth: 0 }}>
          <div className="card soc-kpis">
            <div><b className="tnum">{data?.kpi.published_month ?? "—"}</b><small>{tx("Bu oy chiqdi")}</small></div>
            <div><b className="tnum">{data?.kpi.scheduled ?? "—"}</b><small>{tx("Rejalashtirilgan")}</small></div>
            <div><b className="tnum">{data?.kpi.publishing ?? "—"}</b><small>{tx("Joylanmoqda")}</small></div>
            <div><b className={`tnum${data?.kpi.failed ? " danger-text" : ""}`}>{data?.kpi.failed ?? "—"}</b><small>{tx("Xato")}</small></div>
          </div>
          <div className="row wrap" style={{ gap: 8 }}>
            <div className="search" style={{ width: 200 }}>
              <I.search size={16} />
              <input className="input" placeholder={tx("Post matni yoki match…")} value={q} onChange={(e) => setQ(e.target.value)} />
            </div>
            {FILTERS.map(([k, label]) => (
              <button key={k} type="button" className={`soc-chip${state === k ? " on" : ""}`} onClick={() => setState(k)}>
                {label}<span>{data?.counts[k] ?? 0}</span>
              </button>
            ))}
          </div>
          <div className="card">
            {error ? <div className="card-pad"><ErrorBox error={error} retry={reload} /></div>
              : loading && !data ? <Loading />
              : !data?.items.length ? (
                <Empty title={state === "all" && !dq ? tx("Hali post yo‘q") : tx("Hech narsa topilmadi")}
                  text={state === "all" && !dq ? tx("Birinchi postni yarating — u bir vaqtda uchala tarmoqqa chiqadi.") : undefined}
                  action={state === "all" && !dq ? <Allowed to="create"><Link className="btn btn-primary" to="/social/new">{tx("Yangi post")}</Link></Allowed> : undefined} />
              ) : (
                <div className="table-wrap">
                  <table className="table soc-table">
                    <thead><tr><th>{tx("Post")}</th><th style={{ width: 300 }}>{tx("Platforma · format · holat")}</th><th style={{ width: 140 }}>{tx("Vaqt")}</th></tr></thead>
                    <tbody>
                      {data.items.map((p) => (
                        <tr key={p.id} className="clickable" onClick={() => nav(`/social/${p.id}`)}>
                          <td><PostCell p={p} /></td>
                          <td><div className="stack" style={{ gap: 5 }}>{p.targets.map((t) => <TargetLine key={t.platform} t={t} />)}</div></td>
                          <td>
                            <div className="nowrap">{whenLabel(p.scheduled_at || p.updated_at)}</div>
                            <small className="muted">{p.state === "scheduled" ? tx("avtomatik chiqadi") : p.state === "draft" ? tx("qoralama") : ""}</small>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            {data && data.total > data.limit && <div className="card-foot"><Pager page={page} total={data.total} limit={data.limit} onPage={setPage} /></div>}
          </div>
        </div>
        <aside className="stack" style={{ gap: 16 }}>
          <AccountsCard data={accts.data} />
          {!!data?.upcoming.length && (
            <Card title={tx("Navbatda")}>
              <div className="stack" style={{ gap: 12 }}>
                {data.upcoming.map((p) => (
                  <Link key={p.id} to={`/social/${p.id}`} className="soc-up">
                    <i className="soc-dot scheduled" />
                    <div className="grow" style={{ minWidth: 0 }}>
                      <b className="ellipsis">{firstLine(p.caption, 48) || tx("Post #{0}", p.id)}</b>
                      <div className="row" style={{ gap: 6 }}>
                        {p.targets.filter((t) => t.state === "scheduled").map((t) => <PlatformIcon key={t.platform} p={t.platform} size={14} />)}
                        <small className="muted">{whenLabel(p.scheduled_at)}</small>
                      </div>
                    </div>
                  </Link>
                ))}
              </div>
            </Card>
          )}
        </aside>
      </div>
    </>
  );
}

export function PostThumb({ p, size = 40 }: { p: Post; size?: number }) {
  const m = p.media[0];
  const label = !m ? "—" : p.media.length > 1 ? "▦" : m.kind === "video" ? "▶" : "";
  return (
    <span className="soc-thumb" style={{ width: size, height: size * 1.3, backgroundImage: m?.kind === "image" ? `url("${m.url}")` : undefined }}>
      {m?.kind === "video" && <video src={`${m.url}#t=${(p.cover_ms || 1000) / 1000}`} muted preload="metadata" />}
      {label && <span>{label}</span>}
    </span>
  );
}

function PostCell({ p }: { p: Post }) {
  const m = p.media[0];
  const kind = !m ? tx("Fayl yo‘q") : p.media.length > 1 ? tx("Karusel · {0} fayl", p.media.length)
    : m.kind === "video" ? `Video ${fmtDur(m.duration)}${m.width ? ` · ${m.width > m.height ? "16:9" : m.width === m.height ? "1:1" : "9:16"}` : ""}` : tx("Rasm");
  return (
    <div className="row" style={{ gap: 12, minWidth: 0 }}>
      <PostThumb p={p} />
      <div className="stack" style={{ gap: 3, minWidth: 0 }}>
        <b className="ellipsis">{firstLine(p.caption, 90) || tx("Matnsiz post")}</b>
        <small className="muted ellipsis">{kind}{p.match ? ` · ${p.match.label}` : ""}{p.team ? ` · ${p.team.label}` : ""}</small>
      </div>
    </div>
  );
}

export function AccountsCard({ data }: { data?: Accounts }) {
  const { user } = useAuth();
  const priv = data?.accounts.filter((a) => a.connected && isPrivate(a)) || [];
  return (
    <Card title={tx("Ulangan akkauntlar")} right={<Link className="small b" to="/social/accounts">{user?.role === "admin" ? tx("Sozlash") : tx("Batafsil")}</Link>}>
      <div className="stack" style={{ gap: 12 }}>
        {!data && <span className="muted small">{tx("Yuklanmoqda…")}</span>}
        {PLATFORMS.map((p) => {
          const a = data?.accounts.find((x) => x.platform === p);
          if (!a) return null;
          const ok = accountOK(a);
          const used = data?.used_24h[p] || 0;
          return (
            <div key={p} className="row" style={{ gap: 10 }}>
              <PlatformIcon p={p} size={28} />
              <div className="grow stack" style={{ gap: 1, minWidth: 0 }}>
                <b className="ellipsis">{a.connected ? handle(a) : { instagram: "Instagram", youtube: "YouTube", tiktok: "TikTok" }[p]}</b>
                <small className="muted ellipsis">{!a.connected ? tx("Ulanmagan") : !ok ? tx("Qayta ulash kerak") : p === "youtube" ? tx("Bugun {0} / 100 yuklash", used) : tx("24 soatda {0} ta post", used)}</small>
              </div>
              <span className={`badge ${!a.connected ? "" : !ok ? "danger" : isPrivate(a) ? "warn" : "ok"}`}>
                {!a.connected ? tx("Yo‘q") : !ok ? tx("Xato") : isPrivate(a) ? tx("Audit kutilmoqda") : tx("Faol")}
              </span>
            </div>
          );
        })}
        {priv.length > 0 && (
          <div className="soc-note">
            <b>{tx("{0} audit kutilmoqda", priv.map((a) => ({ youtube: "YouTube", tiktok: "TikTok" } as Record<string, string>)[a.platform]).join(tx(" va ")))}</b>
            <span>{tx("Audit tugaguncha bu platformalarga postlar faqat shaxsiy (faqat siz ko‘rasiz) bo‘lib chiqadi. Keyin ularni ilovada qo‘lda ochish mumkin.")}</span>
          </div>
        )}
      </div>
    </Card>
  );
}
