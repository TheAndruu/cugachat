import type { ReasoningEffort, ReasoningMode } from "./types";

/**
 * Downscale and re-encode a photo in the browser before upload. Drawing to a
 * canvas drops all metadata, including EXIF GPS location.
 */
export async function prepareImage(file: File, maxSide = 1568): Promise<File> {
  if (!file.type.startsWith("image/") || file.type === "image/gif") return file;
  let bitmap: ImageBitmap;
  try {
    bitmap = await createImageBitmap(file, { imageOrientation: "from-image" });
  } catch {
    return file; // unsupported format (e.g. HEIC outside Safari): let the server decide
  }
  const scale = Math.min(1, maxSide / Math.max(bitmap.width, bitmap.height));
  const w = Math.round(bitmap.width * scale);
  const h = Math.round(bitmap.height * scale);
  const canvas = document.createElement("canvas");
  canvas.width = w;
  canvas.height = h;
  const ctx = canvas.getContext("2d");
  if (!ctx) return file;
  ctx.drawImage(bitmap, 0, 0, w, h);
  bitmap.close();
  const keepPng = file.type === "image/png" && file.size < 1_500_000;
  const type = keepPng ? "image/png" : "image/jpeg";
  const blob = await new Promise<Blob | null>((r) =>
    canvas.toBlob(r, type, 0.85),
  );
  if (!blob) return file;
  const name = file.name.replace(/\.[^.]+$/, "") + (keepPng ? ".png" : ".jpg");
  return new File([blob], name, { type });
}

export function formatBytes(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(0)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

export function dayGroup(ts: number): string {
  const d = new Date(ts);
  const now = new Date();
  const startOfToday = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate(),
  ).getTime();
  const day = 86_400_000;
  if (ts >= startOfToday) return "Today";
  if (ts >= startOfToday - day) return "Yesterday";
  if (ts >= startOfToday - 7 * day) return "Previous 7 days";
  if (ts >= startOfToday - 30 * day) return "Previous 30 days";
  return d.toLocaleDateString(undefined, { month: "long", year: "numeric" });
}

export function relativeDate(ts: number) {
  return new Date(ts).toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
    year: "numeric",
  });
}

/** How long ago, e.g. "5 min ago", "3 hours ago", "2 days ago". */
export function timeAgo(ts: number, now = Date.now()): string {
  const min = Math.floor((now - ts) / 60_000);
  if (min < 1) return "just now";
  if (min < 60) return `${min} min ago`;
  const hours = Math.floor(min / 60);
  if (hours < 24) return hours === 1 ? "1 hour ago" : `${hours} hours ago`;
  const days = Math.floor(hours / 24);
  return days === 1 ? "1 day ago" : `${days} days ago`;
}

/** When something soon will happen, e.g. "at 4:00 PM", "tomorrow at 6:00 AM". */
export function soon(ts: number, now = Date.now()): string {
  const d = new Date(ts);
  const time = d.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
  if (d.toDateString() === new Date(now).toDateString()) return `at ${time}`;
  const tomorrow = new Date(now);
  tomorrow.setDate(tomorrow.getDate() + 1);
  if (d.toDateString() === tomorrow.toDateString()) return `tomorrow at ${time}`;
  return `${d.toLocaleDateString(undefined, { weekday: "long" })} at ${time}`;
}

export const effortLabels: Record<ReasoningEffort, string> = { "": "", none: "Off", low: "Low", medium: "Medium", high: "High" };

/** What can be picked for a model that reasons, lowest first. */
export function effortChoices(mode: ReasoningMode): ReasoningEffort[] {
  return mode === "toggle" ? ["none", "low", "medium", "high"] : ["low", "medium", "high"];
}

/** The setting in use: if none that the model has is picked, its lowest. The server applies the same rule. */
export function shownEffort(mode: ReasoningMode, effort: ReasoningEffort): ReasoningEffort {
  const choices = effortChoices(mode);
  return choices.includes(effort) ? effort : choices[0];
}

/** The site an address is on, e.g. "nypost.com", or "" if it isn't one. */
export function siteName(url: string): string {
  try {
    return new URL(url).hostname.replace(/^www\./, "");
  } catch {
    return "";
  }
}

export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    // Fallback for non-secure contexts (plain-HTTP LAN access).
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand("copy");
    ta.remove();
    return ok;
  }
}

/** Search snippets mark matches with \x02…\x03; escape then highlight. */
export function snippetHtml(s: string) {
  const esc = s
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;");
  return esc.replace(/\x02/g, "<mark>").replace(/\x03/g, "</mark>");
}

export const isTouch = () => window.matchMedia("(pointer: coarse)").matches;

/** iPhone or iPad. iPads call themselves Macs, but no Mac has a touch screen. */
export function isIOS(nav: Pick<Navigator, "userAgent" | "maxTouchPoints"> = navigator): boolean {
  return /iPhone|iPad|iPod/.test(nav.userAgent) || (/Macintosh/.test(nav.userAgent) && nav.maxTouchPoints > 1);
}

export function dollars(cents: number) {
  const d = cents / 100;
  if (d === 0) return "$0";
  if (d < 0.01) return "<$0.01";
  return "$" + d.toFixed(d < 10 ? 2 : 0);
}

/** A per-1M-token price in cents, e.g. 9.8 → "$0.098". */
export function pricePerM(cents: number) {
  const d = cents / 100;
  if (d === 0) return "—";
  // Small prices need more digits: $0.098, $0.003.
  return "$" + (d >= 1 ? d.toFixed(2) : Number(d.toPrecision(2)).toString());
}

/** Input and output prices, or "" when neither is known (or it's free). */
export function priceLabel(m: { input_cents_per_mtok: number; output_cents_per_mtok: number }) {
  if (!m.input_cents_per_mtok && !m.output_cents_per_mtok) return "";
  return `${pricePerM(m.input_cents_per_mtok)} in · ${pricePerM(m.output_cents_per_mtok)} out per 1M tokens`;
}

/** A context length, e.g. 131072 → "131k". */
export function contextLabel(n: number) {
  return n >= 1000 ? Math.round(n / 1000) + "k" : String(n || "—");
}

/**
 * A chat title as a file name, without the extension. 60 characters of at most
 * 4 bytes each, plus ".md", stay under the usual 255-byte limit.
 */
export function fileName(title: string): string {
  const clean = title
    .replace(/[\x00-\x1f\x7f<>:"/\\|?*]+/g, " ")
    .replace(/\s+/g, " ")
    .replace(/^[ .]+/, "");
  return [...clean].slice(0, 60).join("").replace(/[ .]+$/, "") || "Reply";
}

/**
 * Save text as a file. Phones and tablets get the share sheet where it takes
 * files ("Save to Files", AirDrop, Messages…); everything else downloads.
 */
export async function saveText(text: string, name: string, type: string) {
  const file = new File([text], name, { type });
  if (isTouch() && navigator.canShare?.({ files: [file] })) {
    try {
      await navigator.share({ files: [file] });
      return;
    } catch (e) {
      if ((e as Error).name === "AbortError") return; // closed the share sheet
    }
  }
  const url = URL.createObjectURL(file);
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
}

/** What went wrong, for showing to people. */
export function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}
