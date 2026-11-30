import { api } from "./api";

import { tx } from "@/lib/i18n";
export type KitStatus = "" | "queued" | "running" | "review" | "approved" | "rejected" | "error" | "skipped" | "multi" | "cancelled";

export type KitAnalysis = {
  people?: number;
  face_visible?: boolean;
  graphic?: boolean;
  wearing_jersey?: boolean;
  framing?: string;
  notes?: string;
  skipped?: boolean;
  studio?: boolean;
  head_shoulders?: boolean;
  front?: boolean;
};

export type KitPlayer = {
  id: number;
  kind: "player" | "staff";
  role?: string;
  full_name: string;
  number: string | null;
  team_id: number | null;
  photo_url: string;
  kit_photo_url: string;
  kit_approved_url: string;
  kit_status: KitStatus;
  kit_error: string;
  kit_hint: string;
  kit_analysis: KitAnalysis | null;
  kit_model: string;
  kit_updated_at: string | null;
  team_has_kit: boolean;
  kit_usage: KitUsage | null;
  /** made from the team's current kit master (strict mode) */
  kit_strict: boolean;
};

/** Provider tokens of one operation, as the provider reported them. */
export type KitUsage = { calls: number; input_tokens: number; output_tokens: number; total_tokens: number; text_tokens: number; image_tokens: number };

/** One thing printed on (or lying on) the kit, from the kit passport. */
export type KitElement = {
  id: number;
  kind: "crest" | "league" | "sponsor" | "patch" | "brand" | "number" | "other";
  text: string;
  place: string;
  readable: "yes" | "partial" | "no";
  cut_off: boolean;
  foreign: boolean;
  note: string;
  logo_url: string;
  decision: "" | "remove" | "keep";
};

export type KitPassport = { rotation: number; base: string; elements: KitElement[]; issues: string[]; number_visible: boolean; number_style: string; model: string; at: string };

export type KitEtalonMeta = { model?: string; quality?: string; exact?: boolean; ms?: number; usage?: KitUsage; created_at?: string; approved_by?: string; approved_at?: string };

export type TeamKit = {
  team: {
    id: number; name: string; kit_url: string; kit_description: string; kit_has_number: boolean; kit_number_style: string;
    kit_upright_url: string;
    kit_passport: KitPassport | null;
    kit_passport_status: "" | "running" | "ready" | "error";
    kit_passport_error: string;
    kit_etalon_url: string;
    kit_etalon_status: "" | "running" | "draft" | "approved" | "error";
    kit_etalon_error: string;
    kit_etalon_meta: KitEtalonMeta | null;
    kit_usage: KitUsage | null;
    /** the master comes from the league kit (the team has no kit of its own) */
    kit_league: boolean;
    crest_url: string;
  };
  /** on: the league kit is switched on and has an approved template */
  league: { on: boolean };
  players: KitPlayer[];
  staff: KitPlayer[];
  counts: Partial<Record<KitStatus | "on_site" | "no_number" | "strict", number>>;
  /** people: tokens of the people's last generations (count of them); team: passport + master */
  tokens: { people: number; count: number; team: number };
  /** what still keeps the passport open */
  open: { files: number; answers: number };
  ai: { on: boolean; model: string; quality: string; auto_on_kit: boolean; auto_on_player: boolean; mode: "strict" | "free"; head_quality: string; etalon_quality: string };
};

export const kitApi = {
  team: (id: number) => api.get<TeamKit>(`/admin/teams/${id}/kit`),
  describe: (id: number) => api.post<{ kit_description: string; kit_has_number: boolean; kit_number_style: string }>(`/admin/teams/${id}/kit/describe`),
  setNumber: (id: number, on: boolean) => api.patch(`/admin/teams/${id}`, { kit_has_number: on }),
  saveDescription: (id: number, text: string) => api.patch(`/admin/teams/${id}`, { kit_description: text }),
  run: (id: number) => api.post<{ players: number }>(`/admin/teams/${id}/kit/run`),
  stop: (id: number) => api.post<{ players: number }>(`/admin/teams/${id}/kit/stop`),
  approveAll: (id: number) => api.post<{ players: number }>(`/admin/teams/${id}/kit/approve`),
  // strict mode: passport → master → three players first
  passport: (id: number) => api.post<TeamKit>(`/admin/teams/${id}/kit/passport`),
  element: (id: number, el: number, body: { logo_url?: string; decision?: KitElement["decision"]; text?: string }) => api.patch<TeamKit>(`/admin/teams/${id}/kit/passport/${el}`, body),
  etalon: (id: number, action: "" | "approve" | "discard" = "") => api.post<TeamKit>(`/admin/teams/${id}/kit/etalon${action ? "/" + action : ""}`),
  test: (id: number) => api.post<{ players: number }>(`/admin/teams/${id}/kit/test`),
  player: (id: number) => api.get<KitPlayer>(`/admin/players/${id}/kit`),
  act: (id: number, action: "approve" | "reject" | "revert" | "regenerate", hint?: string, kind: KitPlayer["kind"] = "player") =>
    api.post<KitPlayer>(`/admin/${kind === "staff" ? "team-staff" : "players"}/${id}/kit/${action}`, hint ? { hint } : undefined),
};

/* ---------- league kit (AI-servis → Liga formasi) ---------- */

export type LeagueCrest = { x: number; y: number; size: number; mode: "cut" | "asis" };
export type LeagueKit = {
  enabled: boolean;
  source_team_id: number | null;
  source_team: string;
  /** the sample: an approved master of a team with its own kit */
  source_url: string;
  /** the sample with the crest removed by the AI, waiting for approval */
  draft_url: string;
  draft_status: "" | "running" | "draft" | "error";
  draft_error: string;
  /** the approved template the teams are built from */
  active_url: string;
  approved_at: string | null;
  approved_by: string;
  crest: LeagueCrest;
  usage: KitUsage | null;
  width: number;
  height: number;
};
export type LeagueTeam = { id: number; name: string; crest_url: string; state: "league" | "own" | "nocrest" | "error" | "off"; etalon_url: string; error: string };
export type LeagueView = { kit: LeagueKit; teams: LeagueTeam[]; sources: { id: number; name: string; etalon_url: string }[]; ai: boolean };

export const leagueApi = {
  get: () => api.get<LeagueView>("/admin/league-kit"),
  save: (body: { enabled: boolean; crest: LeagueCrest }) => api.put<LeagueView>("/admin/league-kit", body),
  source: (teamId: number) => api.post<LeagueView>("/admin/league-kit/source", { team_id: teamId }),
  erase: () => api.post<LeagueView>("/admin/league-kit/erase"),
  approve: () => api.post<LeagueView>("/admin/league-kit/approve"),
  discard: () => api.post<LeagueView>("/admin/league-kit/discard"),
};

export const STAFF_ROLES: Record<string, string> = {
  head_coach: tx("Bosh murabbiy"), assistant: tx("Yordamchi murabbiy"), gk_coach: tx("Darvozabonlar murabbiyi"),
  fitness: tx("Fitnes murabbiyi"), doctor: tx("Shifokor"), manager: tx("Menejer"), other: tx("Shtab a’zosi"),
};

export const busyStatus = (s: KitStatus) => s === "queued" || s === "running";

/** The element belongs on the kit master. */
export const elOnKit = (e: KitElement) => !e.foreign || e.decision === "keep";
/** The photo does not show it well enough and no file was given yet. */
export const elNeedsFile = (e: KitElement) => elOnKit(e) && (e.readable !== "yes" || e.cut_off) && !e.logo_url && e.kind !== "number";
/** Something lies on the kit and the admin has not said whether it belongs to it. */
export const elNeedsAnswer = (e: KitElement) => e.foreign && !e.decision;

export const elKind = (k: string): string => ({
  crest: tx("Jamoa gerbi"), league: tx("Liga nishoni"), sponsor: tx("Homiy logotipi"), patch: tx("Yeng yamog‘i"),
  brand: tx("Ishlab chiqaruvchi belgisi"), number: tx("O‘yinchi raqami"), other: tx("Element"),
} as Record<string, string>)[k] || tx("Element");

export const elPlace = (p: string): string => ({
  chest_left: tx("Ko‘krak · chapda"), chest_center: tx("Ko‘krak · markazda"), chest_right: tx("Ko‘krak · o‘ngda"), chest_middle: tx("Ko‘krak o‘rtasi · butun eniga"),
  belly: tx("Ko‘krakdan pastda"), sleeve_left: tx("Chap yeng (qaraganda)"), sleeve_right: tx("O‘ng yeng (qaraganda)"), collar: tx("Yoqa yonida"), other: tx("Boshqa joyda"),
} as Record<string, string>)[p] || p;

export const fmtTokens = (n: number) => n.toLocaleString("ru-RU").replace(/,/g, " ");

/** Plain-language lines for the analysis box. */
export function analysisLines(a: KitAnalysis | null | undefined): string[] {
  if (!a) return [];
  if (a.skipped) return [tx("Rasm tahlili o‘chirilgan — rasm oddiy portret deb qabul qilindi")];
  const out: string[] = [];
  if (a.graphic) out.push(a.studio ? tx("Afisha: matn, logotiplar va grafik fon bor → olib tashlandi, studiya foni") : tx("Afisha/grafika aniqlandi"));
  if (a.front) out.push(tx("Standart portret: kameraga to‘g‘ri qaraydi, ko‘krakkacha kadr, kulrang studiya foni"));
  else if (a.graphic) { /* already said */ }
  else if (a.studio) out.push(tx("Fon studiya foniga almashtirildi"));
  else out.push(tx("Oddiy rasm — asl fon saqlandi"));
  if (a.people !== undefined) out.push(tx("{0} ta odam{1}", a.people, a.face_visible ? ", yuz to‘liq ko‘rinadi" : ", yuz ko‘rinmaydi"));
  if (a.wearing_jersey) out.push(tx("Allaqachon forma kiygan → yangi forma bilan almashtirildi"));
  if (a.head_shoulders && !a.front) out.push(tx("Kadr: bosh va yelka, 3:4 ga kesildi"));
  if (a.notes) out.push(a.notes);
  return out;
}
