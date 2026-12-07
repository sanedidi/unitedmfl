import type { Metadata } from "next";
import Link from "next/link";
import { api, safe } from "@/lib/api";
import { pageMeta } from "@/lib/seo";
import type { StaffGroup } from "@/lib/types";
import { StaffCard, type Person } from "@/components/Staff";
import { getLang, getT } from "@/lib/i18n/server";

type SP = Promise<{ guruh?: string }>;

export async function generateMetadata({ searchParams }: { searchParams: SP }): Promise<Metadata> {
  const tx = await getT();
  const sp = await searchParams;
  return pageMeta({
    title: tx("United MFL jamoasi — rahbariyat, tashkilotchilar va media"),
    description: tx("United MFL media futbol ligasini tayyorlaydigan odamlar: rahbariyat, tashkiliy jamoa va media jamoa."),
    path: "/jamoamiz",
    noindex: !!sp.guruh,
  });
}

/** «@united_mfl» from the t.me link set for the deployment. */
function telegramHandle() {
  const url = process.env.SOCIAL_TELEGRAM || "";
  const m = url.match(/t\.me\/([A-Za-z0-9_]{4,})/);
  return m ? { url, handle: `@${m[1]}` } : null;
}

export default async function StaffPage({ searchParams }: { searchParams: SP }) {
  const [tx, lang, sp] = await Promise.all([getT(), getLang(), searchParams]);
  const all = await safe(api<StaffGroup[]>("/staff"), []);
  const ru = lang === "ru";
  // Russian text falls back to Uzbek when the admin left it empty
  const groups = all.map((g) => {
    const group = (ru && g.name_ru) || g.name;
    return {
      ...g,
      title: group,
      people: g.members.map<Person>((m) => ({
        id: m.id, name: m.full_name, role: (ru && m.role_ru) || m.role, bio: (ru && m.bio_ru) || m.bio,
        photo: m.photo_url, instagram: m.instagram, telegram: m.telegram, group,
      })),
    };
  });
  const tab = groups.find((g) => String(g.id) === sp.guruh);
  const shown = tab ? [tab] : groups;
  const tg = telegramHandle();

  return (
    <>
      <header className="page-title with-tabs">
        <div className="container">
          <div className="overline">{tx("United MFL")}</div>
          <h1 className="h1">{tx("United MFL jamoasi")}</h1>
          <p className="lead">{tx("Har bir o‘yin kunini tayyorlaydigan odamlar — rahbariyat, tashkilotchilar va media jamoa.")}</p>
          {groups.length > 1 && (
            <nav className="tabs" aria-label={tx("Guruhlar")}>
              <Link href="/jamoamiz" aria-current={!tab ? "page" : undefined}>{tx("Barchasi")}</Link>
              {groups.map((g) => <Link key={g.id} href={`/jamoamiz?guruh=${g.id}`} aria-current={tab?.id === g.id ? "page" : undefined}>{g.title}</Link>)}
            </nav>
          )}
        </div>
      </header>
      <div className="container partners-page">
        {!shown.length && <div className="empty"><b>{tx("Tez orada")}</b>{tx("Liga jamoasi bu yerda tanishtiriladi.")}</div>}
        {shown.map((g) => (
          <section key={g.id} className="partners-sec" aria-labelledby={`sg-${g.id}`}>
            <div className="partners-sec-head"><h2 className="h2" id={`sg-${g.id}`}>{g.title}</h2><span>{g.people.length}{" "}{tx("ta")}</span></div>
            <div className={g.card_size === "large" ? "staff-grid large" : "staff-grid"}>
              {g.people.map((p) => <StaffCard key={p.id} p={p} large={g.card_size === "large"} />)}
            </div>
          </section>
        ))}
        <section className="partners-join" aria-labelledby="sj-title">
          <div className="partners-join-text">
            <div className="overline">{tx("Jamoaga qo‘shiling")}</div>
            <h2 className="h2" id="sj-title">{tx("Liga bilan birga ishlashni xohlaysizmi?")}</h2>
            <p>{tx("Fotograf, videograf, operator yoki tashkilotchi sifatida qo‘shilmoqchi bo‘lsangiz — ariza qoldiring, biz bog‘lanamiz.")}</p>
          </div>
          <div className="partners-join-actions">
            <Link href="/biz-haqimizda#aloqa" className="btn btn-primary">{tx("Ariza qoldirish")}</Link>
            {tg && <span>{tx("yoki Telegram:")}{" "}<a href={tg.url} target="_blank" rel="noopener noreferrer">{tg.handle}</a></span>}
          </div>
        </section>
      </div>
    </>
  );
}
