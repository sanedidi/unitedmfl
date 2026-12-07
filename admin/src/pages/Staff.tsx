import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Link, Route, Routes, useNavigate, useParams } from "react-router";
import { Allowed } from "@/lib/auth";
import { api, uploadImage, type Page } from "@/lib/api";
import { useLoad } from "@/lib/hooks";
import { initials } from "@/lib/format";
import { FormFields, useForm, type FieldSpec, type Rec } from "@/components/Crud";
import { PageHead, SITE_URL } from "@/components/Layout";
import { Empty, ErrorBox, Loading, useConfirm, useToast } from "@/components/ui";
import { I } from "@/components/Icons";
import { tx } from "@/lib/i18n";

/* Liga jamoasi («Kontent»): the people on the site's «Jamoamiz» page, in
   groups. Groups and people are ordered by dragging and hidden with a switch. */

export type StaffGroup = { id: number; name: string; name_ru: string; card_size: "large" | "normal"; is_active: boolean; ord: number };
export type Staff = {
  id: number; group_id: number; full_name: string; role: string; role_ru: string; bio: string; bio_ru: string;
  photo_url: string; instagram: string; telegram: string; is_active: boolean; ord: number;
};

const BIO_MAX = 400; // staffBioMax on the server
const PHOTO_ACCEPT = "image/jpeg,image/png,image/webp,image/heic,.jpg,.jpeg,.png,.webp,.heic";

const SIZES = [
  { value: "large", label: tx("Katta kartalar"), note: tx("ikkitadan yonma-yon — rahbariyat uchun") },
  { value: "normal", label: tx("Oddiy kartalar"), note: tx("to‘rttadan qatorda") },
];

export function StaffPage() {
  return (
    <Routes>
      <Route index element={<StaffList />} />
      <Route path="new" element={<StaffEdit />} />
      <Route path="groups/new" element={<GroupEdit />} />
      <Route path="groups/:id" element={<GroupEdit />} />
      <Route path=":id" element={<StaffEdit />} />
    </Routes>
  );
}

function Toggle({ checked, onChange, label }: { checked: boolean; onChange: (v: boolean) => void; label: string }) {
  return <input type="checkbox" role="switch" className="switch lime" aria-label={label} checked={checked} onChange={(e) => onChange(e.target.checked)} />;
}

function SwitchRow({ title, hint, checked, onChange }: { title: string; hint: string; checked: boolean; onChange: (v: boolean) => void }) {
  return (
    <label className="pt-switch-row">
      <span className="grow"><b>{title}</b><small>{hint}</small></span>
      <Toggle checked={checked} onChange={onChange} label={title} />
    </label>
  );
}

/** Portrait tile: the photo or the initials. */
function Photo({ name, url, size = "sm" }: { name: string; url?: string; size?: "sm" | "md" | "lg" }) {
  return <span className={`st-photo st-${size}`}>{url ? <img src={url} alt="" /> : <b>{initials(name || "?")}</b>}</span>;
}

/** Moves the dragged item over the target in a list and returns the new list. */
function moved<T extends { id: number }>(list: T[], from: number, to: number) {
  const i = list.findIndex((x) => x.id === from);
  const j = list.findIndex((x) => x.id === to);
  if (i < 0 || j < 0 || i === j) return null;
  const out = list.slice();
  out.splice(j, 0, out.splice(i, 1)[0]);
  return out;
}

/** Drag & drop ordering: rows follow the pointer, the order is saved on drop. */
function useDragOrder<T extends { id: number }>(items: T[], setItems: (l: T[]) => void, save: (ids: number[]) => Promise<void>) {
  const dragId = useRef<number | null>(null);
  const before = useRef<string>("");
  const [dragging, setDragging] = useState<number | null>(null);
  const latest = useRef(items);
  latest.current = items;
  async function drop() {
    const was = before.current;
    dragId.current = null;
    before.current = "";
    setDragging(null);
    const now = latest.current.map((x) => x.id);
    if (!was || was === now.join()) return;
    await save(now);
  }
  return (id: number, enabled: boolean) => enabled ? {
    draggable: true,
    className: dragging === id ? "dragging" : "",
    onDragStart: (e: React.DragEvent) => { dragId.current = id; before.current = items.map((x) => x.id).join(); setDragging(id); e.dataTransfer.effectAllowed = "move"; e.dataTransfer.setData("text/plain", String(id)); },
    onDragOver: (e: React.DragEvent) => { if (dragId.current == null) return; e.preventDefault(); const l = moved(latest.current, dragId.current, id); if (l) setItems(l); },
    onDrop: (e: React.DragEvent) => { e.preventDefault(); drop(); },
    onDragEnd: () => { if (dragId.current != null) drop(); },
  } : { draggable: false, className: "" };
}

/* ---------- list ---------- */

function StaffList() {
  const { data, error, loading, reload, setData } = useLoad(async () => {
    const [groups, people] = await Promise.all([
      api.get<Page<StaffGroup>>("/admin/staff-groups?limit=200"),
      api.get<Page<Staff>>("/admin/staff?limit=200"),
    ]);
    return { groups: groups.items, people: people.items };
  }, []);
  const navigate = useNavigate();
  const toast = useToast();
  const confirm = useConfirm();
  const [tab, setTab] = useState<number | "all">("all");
  const [q, setQ] = useState("");
  const groups = useMemo(() => data?.groups || [], [data]);
  const people = useMemo(() => data?.people || [], [data]);
  const groupOf = (id: number) => groups.find((g) => g.id === id);
  const groupRank = (id: number) => { const i = groups.findIndex((g) => g.id === id); return i < 0 ? 1e9 : i; };
  // «Barchasi» shows the people as the site does: group by group
  const sorted = useMemo(() => people.slice().sort((a, b) => groupRank(a.group_id) - groupRank(b.group_id) || a.ord - b.ord || a.id - b.id), [people, groups]); // eslint-disable-line react-hooks/exhaustive-deps
  const term = q.trim().toLowerCase();
  const shown = sorted.filter((p) => (tab === "all" || p.group_id === tab) &&
    (!term || [p.full_name, p.role, p.role_ru].some((s) => s.toLowerCase().includes(term))));
  const canDrag = tab !== "all" && !term && shown.length > 1;

  const setPeople = (list: Staff[]) => setData((d) => d && { ...d, people: list });
  const setGroups = (list: StaffGroup[]) => setData((d) => d && { ...d, groups: list });
  const fail = (e: unknown) => { toast(e instanceof Error ? e.message : tx("Xato"), "error"); reload(); };

  const rowDrag = useDragOrder(shown, (list) => {
    // only one group is visible while dragging: put the others back as they were
    const others = people.filter((p) => p.group_id !== tab);
    setPeople([...others, ...list.map((p, i) => ({ ...p, ord: i + 1 }))]);
  }, (ids) => api.put("/admin/staff-order", ids).then(() => undefined, fail));
  const groupDrag = useDragOrder(groups, setGroups, (ids) => api.put("/admin/staff-groups-order", ids).then(() => setGroups(groups.map((g, i) => ({ ...g, ord: i + 1 }))), fail));

  async function setActive(p: Staff, v: boolean) {
    setPeople(people.map((x) => (x.id === p.id ? { ...x, is_active: v } : x)));
    try {
      await api.patch(`/admin/staff/${p.id}`, { is_active: v });
      toast(v ? tx("{0} saytda ko‘rsatiladi", p.full_name) : tx("{0} saytdan yashirildi", p.full_name));
    } catch (e) { fail(e); }
  }
  async function setGroupActive(g: StaffGroup, v: boolean) {
    setGroups(groups.map((x) => (x.id === g.id ? { ...x, is_active: v } : x)));
    try {
      await api.patch(`/admin/staff-groups/${g.id}`, { is_active: v });
      toast(v ? tx("«{0}» guruhi saytda ko‘rsatiladi", g.name) : tx("«{0}» guruhi saytdan yashirildi", g.name));
    } catch (e) { fail(e); }
  }
  async function remove(p: Staff) {
    if (!(await confirm({ title: tx("Xodimni o‘chirish"), text: tx("{0} ro‘yxatdan o‘chiriladi. Faqat yashirish uchun «Saytda»ni o‘chiring.", p.full_name), ok: tx("O‘chirish"), danger: true }))) return;
    await api.del(`/admin/staff/${p.id}`).then(() => { toast(tx("O‘chirildi")); reload(); }, (e) => toast(e.message, "error"));
  }

  const count = (gid: number) => people.filter((p) => p.group_id === gid).length;
  const shownOn = (gid: number) => people.filter((p) => p.group_id === gid && p.is_active).length;
  const addPerson = () => navigate(tab === "all" ? "/staff/new" : `/staff/new?group=${tab}`);
  return (
    <>
      <PageHead title={tx("Liga jamoasi")} sub={tx("Saytdagi «Jamoamiz» sahifasi: rahbariyat, tashkilotchilar va media jamoa")}
        actions={<>
          <a className="btn btn-dark" href={`${SITE_URL}/jamoamiz`} target="_blank" rel="noopener noreferrer">{tx("Saytda ko‘rish")}</a>
          <Allowed to="create"><button className="btn btn-primary" onClick={addPerson} disabled={!groups.length}><I.plus size={16} />{" "}{tx("Xodim qo‘shish")}</button></Allowed>
        </>} />
      {error ? <ErrorBox error={error} retry={reload} /> : loading && !data ? <Loading /> : (
        <div className="pt-cols">
          <div className="stack" style={{ gap: 16, minWidth: 0 }}>
            <div className="pt-toolbar">
              <div className="tabs" role="tablist" style={{ margin: 0, borderBottom: 0 }}>
                <button role="tab" aria-selected={tab === "all"} onClick={() => setTab("all")}>{tx("Barchasi")} · {people.length}</button>
                {groups.map((g) => <button key={g.id} role="tab" aria-selected={tab === g.id} onClick={() => setTab(g.id)}>{g.name} · {count(g.id)}</button>)}
              </div>
              <div className="search pt-search">
                <I.search size={16} />
                <input className="input" type="search" placeholder={tx("Ism yoki lavozim…")} value={q} onChange={(e) => setQ(e.target.value)} aria-label={tx("Ism yoki lavozim bo‘yicha qidirish")} />
              </div>
            </div>
            <div className="card">
              {!shown.length ? (
                <Empty title={people.length && (term || tab !== "all") ? tx("Hech kim topilmadi") : tx("Hali hech kim yo‘q")}
                  text={people.length ? undefined : tx("Rahbariyat, tashkilotchilar va media jamoani qo‘shing — ular saytdagi «Jamoamiz» sahifasida chiqadi.")}
                  action={!term && groups.length > 0 && <Allowed to="create"><button className="btn btn-primary" onClick={addPerson}><I.plus size={16} />{" "}{tx("Xodim qo‘shish")}</button></Allowed>} />
              ) : (
                <div className="table-wrap"><table className="table pt-table">
                  <thead><tr><th className="pt-c-drag" /><th className="st-c-photo">{tx("Foto")}</th><th>{tx("Ism va lavozim")}</th><th className="pt-c-kind">{tx("Guruh")}</th><th className="pt-c-on center">{tx("Saytda")}</th><th className="pt-c-act" /></tr></thead>
                  <tbody>
                    {shown.map((p) => {
                      const g = groupOf(p.group_id);
                      const d = rowDrag(p.id, canDrag);
                      return (
                        <tr key={p.id} {...d} className={`clickable ${d.className}${p.is_active ? "" : " st-off"}`} onClick={() => navigate(`/staff/${p.id}`)}>
                          <td className="pt-c-drag" onClick={(e) => e.stopPropagation()}>
                            <span className={`pt-handle${canDrag ? "" : " off"}`} title={canDrag ? tx("Sudrab tartibni o‘zgartiring") : tx("Tartib guruh ichida o‘zgaradi: guruh tabini tanlang")}><I.menu size={16} /></span>
                          </td>
                          <td className="st-c-photo"><Photo name={p.full_name} url={p.photo_url} /></td>
                          <td><div className="pt-name"><b>{p.full_name}</b><span>{p.role || tx("lavozim yozilmagan")}{!p.is_active && tx(" · yashirin")}</span></div></td>
                          <td className="pt-c-kind">{g && <span className={`kind-badge ${g.card_size === "large" ? "k-main" : "k-official"}`}>{g.name}</span>}</td>
                          <td className="pt-c-on center" onClick={(e) => e.stopPropagation()}><Toggle checked={p.is_active} onChange={(v) => setActive(p, v)} label={tx("{0} saytda", p.full_name)} /></td>
                          <td className="pt-c-act actions" onClick={(e) => e.stopPropagation()}>
                            <button className="btn btn-ghost btn-sm btn-icon" onClick={() => navigate(`/staff/${p.id}`)} aria-label={tx("Tahrirlash")}><I.edit size={18} /></button>
                            <Allowed to="delete"><button className="btn btn-ghost btn-sm btn-icon" onClick={() => remove(p)} aria-label={tx("O‘chirish")}><I.trash size={18} /></button></Allowed>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table></div>
              )}
            </div>
            {people.length > 1 && <p className="pt-note"><I.menu size={14} />{" "}{tx("Guruh tabini tanlab, qatorni sudrang — saytda shu tartibda chiqadi. «Saytda» o‘chirilsa, xodim admin’da qoladi, saytda chiqmaydi.")}</p>}
          </div>
          <aside className="stack" style={{ gap: 16 }}>
            <div className="card">
              <div className="card-head pt-card-head"><h3>{tx("Guruhlar")}</h3></div>
              <div className="card-pad stack" style={{ gap: 4 }}>
                {!groups.length && <span className="muted small">{tx("Guruh yo‘q — avval guruh qo‘shing")}</span>}
                {groups.map((g) => {
                  const d = groupDrag(g.id, groups.length > 1);
                  return (
                    <div key={g.id} {...d} className={`st-group ${d.className}`}>
                      <span className={`pt-handle${groups.length > 1 ? "" : " off"}`} title={tx("Sudrab guruhlar tartibini o‘zgartiring")}><I.menu size={14} /></span>
                      <Link to={`/staff/groups/${g.id}`} className="grow st-group-name">
                        <b>{g.name}</b>
                        <small>{tx("{0} ta", count(g.id))}{g.card_size === "large" && tx(" · katta kartalar")}{count(g.id) > 0 && shownOn(g.id) === 0 && tx(" · saytda hech kim yo‘q")}</small>
                      </Link>
                      <Toggle checked={g.is_active} onChange={(v) => setGroupActive(g, v)} label={tx("«{0}» saytda", g.name)} />
                    </div>
                  );
                })}
                <Allowed to="create"><button className="btn btn-secondary btn-block" style={{ marginTop: 12 }} onClick={() => navigate("/staff/groups/new")}><I.plus size={16} />{" "}{tx("Guruh qo‘shish")}</button></Allowed>
              </div>
            </div>
            <div className="card">
              <div className="card-head pt-card-head"><h3>{tx("Sahifa")}</h3></div>
              <div className="pt-kv">
                <div><span>{tx("Yuqori menyuda")}</span><b>{tx("«Jamoamiz» bandi")}</b></div>
                <div><span>{tx("Bo‘sh guruh")}</span><b>{tx("saytda chiqmaydi")}</b></div>
                <div><span>{tx("Tillar")}</span><b>UZ · RU</b></div>
              </div>
            </div>
          </aside>
        </div>
      )}
    </>
  );
}

/* ---------- person: add / edit (separate page) ---------- */

const FIELDS: FieldSpec[] = [
  { name: "full_name", label: tx("Ism va familiya"), required: true, full: true },
  { name: "role", label: tx("Lavozim"), hidden: true },
  { name: "role_ru", label: tx("Lavozim"), hidden: true },
  { name: "group_id", label: tx("Guruh"), type: "select", numeric: true, required: true },
  { name: "ord", label: tx("Guruh ichidagi tartib"), type: "number", hint: tx("Kichik raqam — oldinroq") },
  { name: "bio", label: "bio", hidden: true },
  { name: "bio_ru", label: "bio_ru", hidden: true },
  { name: "photo_url", label: "photo", hidden: true },
  { name: "instagram", label: "Instagram", placeholder: "@username", hint: tx("Username yoki profil havolasi") },
  { name: "telegram", label: "Telegram", placeholder: "@username", hint: tx("Bo‘sh qoldirilsa, saytda belgi chiqmaydi") },
  { name: "is_active", label: "", type: "bool", hidden: true },
];

function StaffEdit() {
  const { id } = useParams();
  const isNew = !id || id === "new";
  const { data, error, loading, reload } = useLoad(async () => {
    const [item, groups] = await Promise.all([
      isNew ? Promise.resolve(null) : api.get<Staff>(`/admin/staff/${id}`),
      api.get<Page<StaffGroup>>("/admin/staff-groups?limit=200"),
    ]);
    return { item, groups: groups.items };
  }, [id]);
  if (error) return <ErrorBox error={error} retry={reload} />;
  if (loading || !data) return <Loading />;
  return <StaffForm key={String(data.item?.id ?? "new")} item={data.item} groups={data.groups} />;
}

type Lang = "uz" | "ru";
function LangSeg({ lang, setLang, filled }: { lang: Lang; setLang: (l: Lang) => void; filled?: Record<Lang, boolean> }) {
  return (
    <div className="seg" role="group" aria-label={tx("Til")}>
      {(["uz", "ru"] as Lang[]).map((l) => (
        <button key={l} type="button" aria-pressed={lang === l} onClick={() => setLang(l)}>
          {l === "uz" ? "O‘zbekcha" : "Русский"}{filled && !filled[l] && <small> · {tx("bo‘sh")}</small>}
        </button>
      ))}
    </div>
  );
}

function StaffForm({ item, groups }: { item: Staff | null; groups: StaffGroup[] }) {
  const preGroup = Number(new URLSearchParams(window.location.search).get("group")) || groups[0]?.id;
  const form = useForm(FIELDS, item, { group_id: preGroup, is_active: true });
  const { values, set, errors } = form;
  const navigate = useNavigate();
  const toast = useToast();
  const confirm = useConfirm();
  const [busy, setBusy] = useState(false);
  const [lang, setLang] = useState<Lang>("uz");
  const [bioLang, setBioLang] = useState<Lang>("uz");
  const snapshot = (v: Rec) => JSON.stringify(v);
  const [saved, setSaved] = useState(() => snapshot(values));
  const dirty = snapshot(values) !== saved;
  useEffect(() => {
    if (!dirty) return;
    const h = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", h);
    return () => window.removeEventListener("beforeunload", h);
  }, [dirty]);

  const fields = FIELDS.map((f) => (f.name === "group_id" ? { ...f, options: groups.map((g) => ({ value: String(g.id), label: g.name })) } : f));
  const main = fields.filter((f) => ["full_name", "group_id", "ord"].includes(f.name));
  const social = fields.filter((f) => ["instagram", "telegram"].includes(f.name));

  async function save(e?: React.FormEvent) {
    e?.preventDefault();
    setBusy(true);
    try {
      const body: Rec = form.payload();
      if (values.ord === "" || values.ord == null) delete body.ord; // the server puts it last in the group
      const r = item ? await api.patch<Staff>(`/admin/staff/${item.id}`, body) : await api.post<Staff>("/admin/staff", body);
      // the server cleans the Instagram / Telegram usernames
      set("instagram", r.instagram);
      set("telegram", r.telegram);
      set("ord", String(r.ord));
      toast(tx("Saqlandi"));
      setSaved(snapshot({ ...values, instagram: r.instagram, telegram: r.telegram, ord: String(r.ord) }));
      if (!item) navigate(`/staff/${r.id}`, { replace: true });
    } catch (err) {
      form.fail(err);
      toast(err instanceof Error ? err.message : tx("Xato"), "error");
    } finally {
      setBusy(false);
    }
  }
  async function cancel() {
    if (dirty && !(await confirm({ title: tx("O‘zgarishlar saqlanmagan"), text: tx("Sahifadan chiqsangiz, o‘zgarishlar yo‘qoladi."), ok: tx("Chiqish"), danger: true }))) return;
    navigate("/staff");
  }
  async function remove() {
    if (!item || !(await confirm({ title: tx("Xodimni o‘chirish"), text: tx("{0} ro‘yxatdan o‘chiriladi.", item.full_name), ok: tx("O‘chirish"), danger: true }))) return;
    try {
      await api.del(`/admin/staff/${item.id}`);
      toast(tx("O‘chirildi"));
      navigate("/staff", { replace: true });
    } catch (e) {
      toast(e instanceof Error ? e.message : tx("Xato"), "error");
    }
  }

  const name = String(values.full_name || "").trim();
  const group = groups.find((g) => String(g.id) === String(values.group_id));
  const roleKey = lang === "uz" ? "role" : "role_ru";
  const bioKey = bioLang === "uz" ? "bio" : "bio_ru";
  const bio = String(values[bioKey] || "");
  return (
    <form onSubmit={save}>
      <PageHead pre={<span className="crumbs"><Link to="/staff" onClick={(e) => { e.preventDefault(); cancel(); }}>{tx("Liga jamoasi")}</Link> / <b>{item ? item.full_name : tx("Yangi")}</b>{dirty && <span className="muted">{" "}{tx("· saqlanmagan o‘zgarishlar")}</span>}</span>}
        title={name || (item ? item.full_name : tx("Yangi xodim"))}
        actions={<>
          <button type="button" className="btn btn-ghost" onClick={cancel}>{tx("Bekor qilish")}</button>
          <Allowed to={item ? "edit" : "create"}><button type="submit" className="btn btn-primary" disabled={busy}>{busy ? tx("Saqlanmoqda…") : tx("Saqlash")}</button></Allowed>
        </>} />
      <div className="edit-layout">
        <div className="stack" style={{ gap: 24, minWidth: 0 }}>
          <Card title={tx("Asosiy ma’lumotlar")}>
            <div className="stack" style={{ gap: 16 }}>
              <FormFields fields={main.slice(0, 1)} values={values} set={set} errors={errors} />
              <div className="field">
                <div className="pt-row-between"><label htmlFor="st-role" className="label">{tx("Lavozim")}</label><LangSeg lang={lang} setLang={setLang} filled={{ uz: !!values.role, ru: !!values.role_ru }} /></div>
                <input id="st-role" className="input" maxLength={80} value={values[roleKey] || ""} lang={lang}
                  placeholder={lang === "uz" ? tx("Masalan: Bosh menejer") : "Например: Главный менеджер"} aria-invalid={!!errors[roleKey] || undefined}
                  onChange={(e) => set(roleKey, e.target.value)} />
                {errors[roleKey] ? <span className="err">{errors[roleKey]}</span> : <span className="hint">{lang === "ru" ? tx("Rus tilida bo‘sh bo‘lsa, o‘zbekchasi ko‘rsatiladi") : tx("Kartada ism ostida chiqadi")}</span>}
              </div>
              <FormFields fields={main.slice(1)} values={values} set={set} errors={errors} />
            </div>
          </Card>
          <PhotoCard values={values} set={set} />
          <Card title={tx("Bio")} note={tx("ixtiyoriy")}>
            <div className="field">
              <div className="pt-row-between"><label htmlFor="st-bio" className="label">{bioLang === "uz" ? tx("Qisqa bio · O‘zbekcha") : tx("Qisqa bio · Ruscha")}</label><LangSeg lang={bioLang} setLang={setBioLang} filled={{ uz: !!values.bio, ru: !!values.bio_ru }} /></div>
              <textarea id="st-bio" className="textarea" rows={5} maxLength={BIO_MAX} lang={bioLang} value={bio} aria-invalid={!!errors[bioKey] || undefined}
                placeholder={bioLang === "uz" ? tx("Ligadagi vazifasi, tajribasi — 2–3 gap") : "Обязанности в лиге, опыт — 2–3 предложения"}
                onChange={(e) => set(bioKey, e.target.value)} />
              {errors[bioKey] ? <span className="err">{errors[bioKey]}</span> : <span className="hint">{tx("Kartada 2 qator ko‘rinadi, to‘liq matn — «Batafsil» oynasida")} · {bio.length} / {BIO_MAX}</span>}
            </div>
          </Card>
          <Card title={tx("Ijtimoiy tarmoqlar")}>
            <FormFields fields={social} values={values} set={set} errors={errors} />
          </Card>
        </div>
        <aside className="stack" style={{ gap: 16 }}>
          <Card title={tx("Holat")}>
            <SwitchRow title={tx("Saytda ko‘rsatish")} hint={tx("O‘chirilsa, xodim admin’da qoladi, lekin saytda chiqmaydi")} checked={!!values.is_active} onChange={(v) => set("is_active", v)} />
            {group && !group.is_active && <p className="pt-sub" style={{ marginTop: 12 }}>{tx("«{0}» guruhi saytda yashirin — xodim ham ko‘rinmaydi", group.name)}</p>}
          </Card>
          <Card title={tx("Saytda ko‘rinishi")}>
            <span className="pt-overline">{group?.name || tx("Guruh")}</span>
            <div className="st-preview">
              <Photo name={name || "?"} url={values.photo_url} size="md" />
              <div className="st-preview-info">
                <b>{name || tx("Ism Familiya")}</b>
                <span className="st-role">{values.role || tx("Lavozim")}</span>
                {values.bio && <p>{values.bio}</p>}
                {(values.instagram || values.telegram) && <span className="st-socials">{values.instagram && <i><I.camera size={14} /></i>}{values.telegram && <i><I.telegram size={14} /></i>}</span>}
              </div>
            </div>
            <p className="pt-hint">{tx("Saytda kartaga bosilganda to‘liq bio va ijtimoiy tarmoqlar oynada ochiladi.")}{!values.is_active && tx(" · hozir saytda yashirin")}</p>
          </Card>
          {item && <Allowed to="delete"><button type="button" className="pt-delete" onClick={remove}><I.trash size={16} />{" "}{tx("Xodimni o‘chirish")}</button></Allowed>}
        </aside>
      </div>
    </form>
  );
}

function Card({ title, note, children }: { title: string; note?: string; children: ReactNode }) {
  return (
    <div className="card">
      <div className="card-head pt-card-head"><h3>{title}</h3>{note && <span className="pt-head-note">{note}</span>}</div>
      <div className="card-pad">{children}</div>
    </div>
  );
}

function PhotoCard({ values, set }: { values: Rec; set: (k: string, v: any) => void }) {
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const [over, setOver] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const url: string = values.photo_url || "";
  async function pick(f: File) {
    if (!/^image\//.test(f.type) && !/\.(jpe?g|png|webp|heic)$/i.test(f.name)) {
      toast(tx("Faqat JPG, PNG, WebP yoki HEIC"), "error");
      return;
    }
    setBusy(true);
    try {
      set("photo_url", await uploadImage(f));
      toast(tx("Foto yuklandi — saqlashni unutmang"));
    } catch (e) {
      toast(e instanceof Error ? e.message : tx("Yuklashda xato"), "error");
    } finally {
      setBusy(false);
    }
  }
  const open = () => !busy && input.current?.click();
  return (
    <Card title={tx("Foto")} note={tx("JPG yoki PNG · vertikal 4:5 · kamida 800 px")}>
      <div className="stack" style={{ gap: 8 }}>
        <b className="pt-label">{tx("Portret")}</b>
        <div className={`pt-drop${over ? " over" : ""}${busy ? " disabled" : ""}`} role="button" tabIndex={0} onClick={open}
          onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); open(); } }}
          onDragOver={(e) => { e.preventDefault(); setOver(true); }} onDragLeave={() => setOver(false)}
          onDrop={(e) => { e.preventDefault(); setOver(false); const f = e.dataTransfer.files?.[0]; if (f && !busy) pick(f); }}>
          {busy ? <span className="pt-sub">{tx("Yuklanmoqda…")}</span> : (
            <>
              <Photo name={String(values.full_name || "?")} url={url} size="lg" />
              <span className="pt-sub">{url ? tx("Almashtirish uchun bosing yoki yangi faylni sudrab tashlang") : tx("Fotoni shu yerga tashlang yoki tanlang · JPG, PNG, WebP, HEIC")}</span>
            </>
          )}
          <input ref={input} type="file" accept={PHOTO_ACCEPT} hidden onChange={(e) => { const f = e.target.files?.[0]; if (f) pick(f); e.target.value = ""; }} />
        </div>
        <div className="pt-row-between">
          <span className="pt-sub">{tx("Foto bo‘lmasa, saytda ism bosh harflari ko‘rsatiladi")}</span>
          {url && <span className="pt-links"><button type="button" className="danger" onClick={() => set("photo_url", "")}><I.trash size={14} />{" "}{tx("O‘chirish")}</button></span>}
        </div>
      </div>
    </Card>
  );
}

/* ---------- group: add / edit (separate page) ---------- */

const GROUP_FIELDS: FieldSpec[] = [
  { name: "name", label: tx("Nomi · O‘zbekcha"), required: true },
  { name: "name_ru", label: tx("Nomi · Ruscha"), placeholder: "Например: Руководство", hint: tx("Bo‘sh bo‘lsa, rus tilida ham o‘zbekchasi ko‘rsatiladi") },
  { name: "card_size", label: tx("Kartalar"), type: "select", options: SIZES.map((s) => ({ value: s.value, label: s.label })), hintFor: (v) => SIZES.find((s) => s.value === v.card_size)?.note },
  { name: "ord", label: tx("Tartib"), type: "number", hint: tx("Kichik raqam — sahifada yuqoriroq") },
  { name: "is_active", label: "", type: "bool", hidden: true },
];

function GroupEdit() {
  const { id } = useParams();
  const isNew = !id || id === "new";
  const { data, error, loading, reload } = useLoad(async () => {
    const [item, people] = await Promise.all([
      isNew ? Promise.resolve(null) : api.get<StaffGroup>(`/admin/staff-groups/${id}`),
      isNew ? Promise.resolve({ items: [], total: 0 } as Page<Staff>) : api.get<Page<Staff>>(`/admin/staff?group_id=${id}&limit=200`),
    ]);
    return { item, people: people.items };
  }, [id]);
  if (error) return <ErrorBox error={error} retry={reload} />;
  if (loading || !data) return <Loading />;
  return <GroupForm key={String(data.item?.id ?? "new")} item={data.item} people={data.people} />;
}

function GroupForm({ item, people }: { item: StaffGroup | null; people: Staff[] }) {
  const form = useForm(GROUP_FIELDS, item, { card_size: "normal", is_active: true });
  const { values, set } = form;
  const navigate = useNavigate();
  const toast = useToast();
  const confirm = useConfirm();
  const [busy, setBusy] = useState(false);

  async function save(e?: React.FormEvent) {
    e?.preventDefault();
    setBusy(true);
    try {
      const body: Rec = form.payload();
      if (values.ord === "" || values.ord == null) delete body.ord;
      await (item ? api.patch(`/admin/staff-groups/${item.id}`, body) : api.post("/admin/staff-groups", body));
      toast(tx("Saqlandi"));
      navigate("/staff", { replace: true });
    } catch (err) {
      form.fail(err);
      toast(err instanceof Error ? err.message : tx("Xato"), "error");
    } finally {
      setBusy(false);
    }
  }
  async function remove() {
    if (!item) return;
    if (people.length) {
      toast(tx("Guruhda xodimlar bor — avval ularni boshqa guruhga o‘tkazing yoki o‘chiring"), "error");
      return;
    }
    if (!(await confirm({ title: tx("Guruhni o‘chirish"), text: tx("«{0}» guruhi o‘chiriladi.", item.name), ok: tx("O‘chirish"), danger: true }))) return;
    try {
      await api.del(`/admin/staff-groups/${item.id}`);
      toast(tx("O‘chirildi"));
      navigate("/staff", { replace: true });
    } catch (e) {
      toast(e instanceof Error ? e.message : tx("Xato"), "error");
    }
  }
  return (
    <form onSubmit={save}>
      <PageHead pre={<span className="crumbs"><Link to="/staff">{tx("Liga jamoasi")}</Link> / <b>{item ? item.name : tx("Yangi guruh")}</b></span>}
        title={String(values.name || "").trim() || (item ? item.name : tx("Yangi guruh"))}
        actions={<>
          <button type="button" className="btn btn-ghost" onClick={() => navigate("/staff")}>{tx("Bekor qilish")}</button>
          <Allowed to={item ? "edit" : "create"}><button type="submit" className="btn btn-primary" disabled={busy}>{busy ? tx("Saqlanmoqda…") : tx("Saqlash")}</button></Allowed>
        </>} />
      <div className="edit-layout">
        <div className="stack" style={{ gap: 24, minWidth: 0 }}>
          <Card title={tx("Guruh")}>
            <FormFields fields={GROUP_FIELDS} values={values} set={set} errors={form.errors} />
          </Card>
          {item && (
            <Card title={tx("Guruhdagi xodimlar")} note={tx("{0} ta", people.length)}>
              {!people.length ? <span className="pt-sub">{tx("Hali hech kim yo‘q — bo‘sh guruh saytda chiqmaydi")}</span> : (
                <div className="stack" style={{ gap: 8 }}>
                  {people.slice().sort((a, b) => a.ord - b.ord).map((p) => (
                    <Link key={p.id} to={`/staff/${p.id}`} className="st-group">
                      <Photo name={p.full_name} url={p.photo_url} />
                      <span className="grow st-group-name"><b>{p.full_name}</b><small>{p.role}{!p.is_active && tx(" · yashirin")}</small></span>
                      <I.arrow size={16} />
                    </Link>
                  ))}
                </div>
              )}
            </Card>
          )}
        </div>
        <aside className="stack" style={{ gap: 16 }}>
          <Card title={tx("Holat")}>
            <SwitchRow title={tx("Saytda ko‘rsatish")} hint={tx("O‘chirilsa, guruh va undagi xodimlar saytda chiqmaydi")} checked={!!values.is_active} onChange={(v) => set("is_active", v)} />
          </Card>
          {item && <Allowed to="delete"><button type="button" className="pt-delete" onClick={remove}><I.trash size={16} />{" "}{tx("Guruhni o‘chirish")}</button></Allowed>}
        </aside>
      </div>
    </form>
  );
}
