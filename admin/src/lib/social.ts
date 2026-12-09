import { ApiError } from "@/lib/api";
import { tx } from "@/lib/i18n";
import { TZ } from "@/lib/format";

/* Ijtimoiy tarmoqlar: types, labels and the same format rules as the server
   (backend/internal/api/social_posts.go → checkTarget). */

export type Platform = "instagram" | "youtube" | "tiktok";
export const PLATFORMS: Platform[] = ["instagram", "youtube", "tiktok"];
export const PLATFORM_NAME: Record<Platform, string> = { instagram: "Instagram", youtube: "YouTube", tiktok: "TikTok" };

export const FORMATS: Record<Platform, string[]> = {
  instagram: ["reels", "post", "stories", "carousel"],
  youtube: ["shorts", "video"],
  tiktok: ["video", "photo"],
};
export const FORMAT_LABEL: Record<string, string> = {
  reels: "Reels", post: "Post", stories: "Stories", carousel: tx("Karusel"), shorts: "Shorts", video: "Video", photo: tx("Foto"),
};

export type Media = { kind: "image" | "video"; url: string; mime: string; size: number; width: number; height: number; duration: number; name: string };

export type TargetState = "draft" | "scheduled" | "publishing" | "published" | "private" | "failed";
export type PostState = "draft" | "scheduled" | "publishing" | "published" | "failed";

export type Target = {
  platform: Platform; format: string; caption: string | null; title: string; options: Record<string, any>;
  state: TargetState; attempts: number; next_try_at: string | null; remote_url: string; error: string; note: string;
  percent: number; published_at: string | null;
};
export type Ref = { id: number; label: string };
export type LogItem = { platform: string; level: "info" | "ok" | "warn" | "error"; text: string; at: string };
export type Post = {
  id: number; caption: string; media: Media[]; cover_ms: number; match: Ref | null; team: Ref | null;
  scheduled_at: string | null; created_at: string; updated_at: string; created_by: string; state: PostState;
  targets: Target[]; log?: LogItem[];
};
export type PostList = {
  items: Post[]; total: number; page: number; limit: number; counts: Record<string, number>;
  kpi: { published_month: number; scheduled: number; publishing: number; failed: number }; upcoming: Post[];
};

export type Account = {
  platform: Platform; configured: boolean; connected: boolean; api?: string; account_id: string; username: string;
  display_name: string; avatar: string; scopes: string[]; audited: boolean; problem: string; last_error: string;
  expires_at: string | null; refresh_expires_at: string | null; connected_at: string | null; connected_by: string;
};
export type Accounts = {
  accounts: Account[]; can_connect: boolean; used_24h: Record<string, number>;
  instagram_feed: { available: boolean; username?: string };
  setup: { admin_url: string; media_url: string; admin_ok: boolean; media_ok: boolean; redirects: Record<string, string> };
};
export type Creator = {
  username: string; nickname: string; avatar: string; privacy_options: string[]; comment_disabled: boolean;
  duet_disabled: boolean; stitch_disabled: boolean; max_duration_sec: number;
};

/** Posts from a not-audited YouTube / TikTok app come out private. */
export const isPrivate = (a?: Account) => !!a && a.platform !== "instagram" && !a.audited;
export const accountOK = (a?: Account) => !!a && a.connected && a.problem !== "token_invalid";
export const handle = (a?: Account) => (!a ? "" : a.platform === "youtube" ? a.display_name || a.username : a.username ? "@" + a.username : a.display_name);

export const TARGET_STATE: Record<TargetState, { label: string; tone: string }> = {
  draft: { label: tx("Qoralama"), tone: "" },
  scheduled: { label: tx("Rejalashtirilgan"), tone: "info" },
  publishing: { label: tx("Joylanmoqda"), tone: "info" },
  published: { label: tx("Chiqdi"), tone: "ok" },
  private: { label: tx("Shaxsiy"), tone: "warn" },
  failed: { label: tx("Xato"), tone: "danger" },
};
export const POST_STATE: Record<PostState, { label: string; tone: string }> = {
  draft: TARGET_STATE.draft, scheduled: TARGET_STATE.scheduled, publishing: TARGET_STATE.publishing,
  published: TARGET_STATE.published, failed: TARGET_STATE.failed,
};

export const TT_PRIVACY: Record<string, string> = {
  PUBLIC_TO_EVERYONE: tx("Hamma"),
  MUTUAL_FOLLOW_FRIENDS: tx("Do‘stlar"),
  FOLLOWER_OF_CREATOR: tx("Obunachilar"),
  SELF_ONLY: tx("Faqat men"),
};
export const YT_PRIVACY: Record<string, string> = { public: tx("Ommaviy"), unlisted: tx("Ro‘yxatsiz (havola orqali)"), private: tx("Shaxsiy") };

export const LIMITS = { igCaption: 2200, ttCaption: 2200, ytDesc: 5000, ytTitle: 100, shorts: 180, reels: 900, story: 60, carousel: [2, 10], ttPhotos: 35 };

export const fmtDur = (s: number) => (!s ? "" : `${Math.floor(s / 60)}:${String(Math.round(s % 60)).padStart(2, "0")}`);
export const chars = (s: string) => [...s].length;

/** Why a format cannot take these files; "" = it can. */
export function formatProblem(platform: Platform, format: string, media: Media[]): string {
  const videos = media.filter((m) => m.kind === "video");
  const images = media.filter((m) => m.kind === "image");
  const v = videos[0];
  if (!media.length) return tx("Avval video yoki rasm yuklang");
  switch (`${platform}:${format}`) {
    case "instagram:reels":
      if (media.length !== 1 || !v) return tx("Reels uchun bitta video kerak");
      if (v.duration > LIMITS.reels) return tx("Reels 15 daqiqadan oshmasin");
      return "";
    case "instagram:post":
      if (media.length !== 1 || images.length !== 1) return tx("Post uchun bitta rasm kerak (video Reels bo‘lib chiqadi)");
      return "";
    case "instagram:stories":
      if (media.length !== 1) return tx("Stories uchun bitta rasm yoki video");
      if (v && v.duration > LIMITS.story) return tx("Stories videosi 60 soniyadan oshmasin");
      return "";
    case "instagram:carousel":
      if (media.length < 2 || media.length > 10) return tx("Karusel uchun 2–10 ta rasm yoki video");
      return "";
    case "youtube:shorts":
      if (media.length !== 1 || !v) return tx("YouTube uchun bitta video kerak");
      if (v.duration > LIMITS.shorts) return tx("Shorts 3 daqiqadan oshmasin — «Video» formatini tanlang");
      if (v.width && v.height && v.width > v.height) return tx("Shorts vertikal yoki kvadrat bo‘lishi kerak — «Video» formatini tanlang");
      return "";
    case "youtube:video":
      if (media.length !== 1 || !v) return tx("YouTube uchun bitta video kerak");
      return "";
    case "tiktok:video":
      if (media.length !== 1 || !v) return tx("TikTok video uchun bitta video kerak");
      return "";
    case "tiktok:photo":
      if (videos.length || !images.length || images.length > LIMITS.ttPhotos) return tx("TikTok foto uchun 1–35 ta rasm (video bo‘lmasin)");
      return "";
  }
  return tx("Formatni tanlang");
}

/** The first format that fits the files (keeps current when it fits). */
export function bestFormat(platform: Platform, current: string, media: Media[]): string {
  if (current && !formatProblem(platform, current, media)) return current;
  return FORMATS[platform].find((f) => !formatProblem(platform, f, media)) || current || FORMATS[platform][0];
}

/** Date and time inputs (Tashkent) ↔ ISO. */
export function tashkentParts(d: Date) {
  const f = new Intl.DateTimeFormat("en-GB", { timeZone: TZ, year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).formatToParts(d);
  const g = (t: string) => f.find((p) => p.type === t)?.value || "";
  return { date: `${g("year")}-${g("month")}-${g("day")}`, time: `${g("hour")}:${g("minute")}` };
}
export const tashkentISO = (date: string, time: string) => (date && time ? `${date}T${time}:00+05:00` : null);

/** «Bugun, 19:00» / «Ertaga, 10:00» / «12.12, 18:00». */
export function whenLabel(iso: string | null | undefined) {
  if (!iso) return "—";
  const t = tashkentParts(new Date(iso));
  const today = tashkentParts(new Date()).date;
  const tomorrow = tashkentParts(new Date(Date.now() + 864e5)).date;
  const yesterday = tashkentParts(new Date(Date.now() - 864e5)).date;
  const day = t.date === today ? tx("Bugun") : t.date === tomorrow ? tx("Ertaga") : t.date === yesterday ? tx("Kecha") : `${t.date.slice(8, 10)}.${t.date.slice(5, 7)}`;
  return `${day}, ${t.time}`;
}

export const firstLine = (s: string, n = 80) => {
  const l = (s || "").trim().split("\n")[0];
  return [...l].length > n ? [...l].slice(0, n).join("") + "…" : l;
};

export function errText(e: unknown) {
  if (e instanceof ApiError) {
    const f = Object.values(e.fields || {});
    return f.length ? f.join(" · ") : e.message;
  }
  return e instanceof Error ? e.message : String(e);
}

/** Reads a video's size and length in the browser before uploading. */
export function videoMeta(file: File): Promise<{ width: number; height: number; duration: number }> {
  return new Promise((resolve) => {
    const url = URL.createObjectURL(file);
    const v = document.createElement("video");
    v.preload = "metadata";
    v.muted = true;
    const done = (r: { width: number; height: number; duration: number }) => { URL.revokeObjectURL(url); resolve(r); };
    v.onloadedmetadata = () => done({ width: v.videoWidth, height: v.videoHeight, duration: Number.isFinite(v.duration) ? v.duration : 0 });
    v.onerror = () => done({ width: 0, height: 0, duration: 0 });
    setTimeout(() => done({ width: 0, height: 0, duration: 0 }), 15000);
    v.src = url;
  });
}
