import { useState } from "react";
import { tx } from "@/lib/i18n";
import type { KitPromptKey, KitPrompts } from "@/lib/ai";

type Item = { key: KitPromptKey; name: string; vars?: string[]; required?: string[] };
type Group = { title: string; meta: string; items: Item[] };

const MAX = 20000;

function groups(): Group[] {
  return [
    { title: tx("1 · Forma yo‘nalishi"), meta: tx("matn modeli · jamoaga 1 marta"), items: [
      { key: "orient_system", name: "System" },
      { key: "orient_user", name: "User" },
    ] },
    { title: tx("2 · Forma pasporti"), meta: tx("matn modeli · jamoaga 1 marta"), items: [
      { key: "passport_system", name: "System" },
      { key: "passport_user", name: "User", vars: ["{team_name}"] },
    ] },
    { title: tx("3 · Etalon"), meta: tx("rasm modeli · jamoaga 1 marta"), items: [
      { key: "etalon", name: tx("Asosiy prompt"), vars: ["{team_name}", "{reference_image_mapping}", "{chroma_name}", "{chroma_hex}", "{base_description}", "{element_instructions}"], required: ["{element_instructions}"] },
      { key: "element_file", name: tx("Element — logotip fayli bilan"), vars: ["{id}", "{kind}", "{Kind}", "{place}", "{image}"], required: ["{image}"] },
      { key: "element_photo", name: tx("Element — forma rasmidan"), vars: ["{id}", "{kind}", "{Kind}", "{place}", "{lettering}"] },
    ] },
    { title: tx("4 · Rasm tahlili"), meta: tx("matn modeli · yuz topilmasa"), items: [
      { key: "analyze_system", name: "System" },
      { key: "analyze_user", name: "User" },
    ] },
    { title: tx("5 · O‘yinchi rasmi"), meta: tx("rasm modeli · har o‘yinchi · faqat qat‘iy rejimda"), items: [
      { key: "player", name: tx("Bosh, bo‘yin va qo‘llar") },
      { key: "player_head", name: tx("Faqat bosh va bo‘yin") },
      { key: "player_multi", name: tx("Bir nechta odam bo‘lsa"), vars: ["{admin_person_description}"], required: ["{admin_person_description}"] },
    ] },
  ];
}

const fmt = (n: number) => n.toLocaleString("ru-RU").replace(/ /g, " ");
const same = (a: string, b: string) => a.trim() === b.trim();

/** The strict-mode prompts: one collapsible editor per prompt. */
export function KitPromptsCard({ prompts, defaults, err, onChange }: {
  prompts: KitPrompts;
  defaults?: KitPrompts;
  err: Record<string, string>;
  onChange: (p: KitPrompts) => void;
}) {
  const [open, setOpen] = useState<KitPromptKey | null>(null);
  const all = groups();
  const changed = defaults ? all.flatMap((g) => g.items).filter((it) => !same(prompts[it.key] || "", defaults[it.key] || "")).length : 0;
  return (
    <div className="card">
      <div className="card-head">
        <h3>{tx("Promptlar — pasport, etalon, o‘yinchi")}</h3>
        <span className="muted small">{tx("12 ta")}{changed > 0 && ` · ${tx("o‘zgartirilgan:")} ${changed}`}</span>
      </div>
      <div className="card-pad stack" style={{ gap: 0 }}>
        <p className="muted small" style={{ margin: 0 }}>{tx("AI qadamlarida yuboriladigan matnlar. {qavs} ichidagi o‘zgaruvchilarni server to‘ldiradi. O‘zgarish keyingi so‘rovlardan boshlab ishlaydi; tasdiqlangan etalon va tayyor rasmlar o‘zgarmaydi.")}</p>
        {all.map((g) => (
          <div key={g.title}>
            <div className="kpp-group"><b>{g.title}</b><span>· {g.meta}</span></div>
            <div className="stack" style={{ gap: 6 }}>
              {g.items.map((it) => {
                const value = prompts[it.key] || "";
                const def = defaults?.[it.key];
                const isDefault = def === undefined || same(value, def);
                const missing = (it.required || []).filter((r) => !value.includes(r));
                const e = err[`kit.prompts.${it.key}`];
                const isOpen = open === it.key || !!e;
                return (
                  <div key={it.key} className={`kpp-row${isOpen ? " open" : ""}${e ? " bad" : ""}`}>
                    <button type="button" className="kpp-head" aria-expanded={isOpen} onClick={() => setOpen(isOpen ? null : it.key)}>
                      <span className="kpp-chev" aria-hidden>{isOpen ? "▾" : "▸"}</span>
                      <b>{it.name}</b>
                      <span className="muted small kpp-key">{it.key}</span>
                      <span className="grow" />
                      <span className={`badge plain ${isDefault ? "" : "warn"}`}>{isDefault ? tx("Standart") : tx("O‘zgartirilgan")}</span>
                      <span className="muted small">{fmt(value.length)} {tx("belgi")}</span>
                    </button>
                    {isOpen && (
                      <div className="kpp-body">
                        {!!it.vars?.length && (
                          <div className="row wrap" style={{ gap: 6 }}>
                            <span className="muted small">{tx("O‘zgaruvchilar:")}</span>
                            {it.vars.map((v) => {
                              const req = it.required?.includes(v);
                              return <span key={v} className={`var-chip${req ? " req" : ""}`}>{v}{req && ` · ${tx("majburiy")}`}</span>;
                            })}
                          </div>
                        )}
                        <div className="field">
                          <textarea className="textarea mono" rows={Math.min(24, Math.max(4, value.split("\n").length + 1))} value={value} maxLength={MAX}
                            aria-label={it.name} onChange={(ev) => onChange({ ...prompts, [it.key]: ev.target.value })} />
                          {(e || missing.length > 0) && <span className="err">{e || `${missing.join(", ")} ${tx("qolishi kerak")}`}</span>}
                        </div>
                        <div className="row" style={{ gap: 16 }}>
                          <button type="button" className="link-btn" disabled={isDefault || !def} onClick={() => def && onChange({ ...prompts, [it.key]: def })}>↺ {tx("Standartga qaytarish")}</button>
                          <span className="grow" />
                          <span className="muted small">{fmt(value.length)} / {fmt(MAX)} {tx("belgi")}</span>
                        </div>
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

/** Side cards: how editing works and what each placeholder means. */
export function KitPromptsHelp() {
  const how: [string, string][] = [
    [tx("Standart"), tx("«Standartga qaytarish» bosilgan prompt — dasturdagi joriy versiya.")],
    [tx("O‘zgartirilgan"), tx("Siz yozgan matn saqlanadi; dastur yangilansa ham o‘zgarmaydi.")],
    [tx("Majburiy o‘zgaruvchi"), tx("Server uning o‘rniga ro‘yxat yoki rasm raqamini qo‘yadi. O‘chirilsa, saqlab bo‘lmaydi.")],
    [tx("Etalon prompti"), tx("Faqat yangi etalonga ta’sir qiladi. Tasdiqlangan etalon uchun — «Qayta yaratish».")],
    [tx("O‘yinchi prompti"), tx("Keyingi kiyintirishdan boshlab. Avval «3 ta o‘yinchida sinash».")],
  ];
  const vars: [string, string][] = [
    ["{team_name}", tx("jamoa nomi")],
    ["{reference_image_mapping}", tx("«Image N — element M logotipi» ro‘yxati")],
    ["{chroma_name} {chroma_hex}", tx("bosh, bo‘yin va qo‘llar rangi (formada yo‘q rang)")],
    ["{base_description}", tx("pasportdagi forma tavsifi")],
    ["{element_instructions}", tx("har element uchun 3-qadamdagi element shablonlari")],
    ["{id} {kind} {Kind} {place} {image}", tx("element shablonlarida: raqam, turi, joyi, rasm raqami")],
    ["{lettering}", tx("to‘liq o‘qilgan yozuv — «Its lettering, spelled exactly: …»; chala o‘qilgan bo‘lsa bo‘sh")],
    ["{admin_person_description}", tx("admin yozgan izoh (bir nechta odam)")],
  ];
  return (
    <>
      <div className="card">
        <div className="card-head"><h3>{tx("Qanday ishlaydi")}</h3></div>
        <div className="card-pad stack" style={{ gap: 12 }}>
          {how.map(([t, d]) => <div key={t} className="kpp-help"><b>{t}</b><span className="muted small">{d}</span></div>)}
        </div>
      </div>
      <div className="card">
        <div className="card-head"><h3>{tx("O‘zgaruvchilar")}</h3></div>
        <div className="card-pad stack" style={{ gap: 10 }}>
          {vars.map(([v, d]) => <div key={v} className="kpp-help"><b className="kpp-key">{v}</b><span className="muted small">{d}</span></div>)}
        </div>
      </div>
    </>
  );
}
