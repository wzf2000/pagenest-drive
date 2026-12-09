export type DeliveryModeType = "default" | "gallery" | "reading";

export interface ShareDeliveryLike {
  delivery_mode?: string;
  watermark_enabled?: boolean;
  rendered_watermark?: string;
  watermark_text?: string;
  burn_after_reading?: boolean;
  notify_on_download?: boolean;
}

export interface ShareLike {
  id?: string;
  delivery?: ShareDeliveryLike;
  ext_delivery?: ShareDeliveryLike;
}

const IMAGE_EXTS = new Set(["png", "jpg", "jpeg", "webp", "gif", "bmp", "svg", "avif", "heic", "ico"]);
const READING_EXTS = new Set(["md", "markdown", "txt", "pdf", "log", "json", "yaml", "yml", "csv"]);

export function normalizeDeliveryMode(raw?: string | null): DeliveryModeType {
  switch ((raw ?? "").toLowerCase().trim()) {
    case "gallery":
      return "gallery";
    case "reading":
      return "reading";
    default:
      return "default";
  }
}

export function fileExtensionLower(name?: string | null): string {
  const s = (name ?? "").trim();
  const idx = s.lastIndexOf(".");
  if (idx < 0 || idx === s.length - 1) {
    return "";
  }
  return s.slice(idx + 1).toLowerCase();
}

export function isImageFilename(name?: string | null): boolean {
  return IMAGE_EXTS.has(fileExtensionLower(name));
}

export function isReadingDocumentFilename(name?: string | null): boolean {
  return READING_EXTS.has(fileExtensionLower(name));
}

export function renderWatermarkTemplatePreview(
  templateStr?: string | null,
  ctx?: {
    viewer?: string;
    email?: string;
    ip?: string;
    shareId?: string;
    date?: string;
    datetime?: string;
  },
): string {
  const tmpl = (templateStr ?? "").trim() || "{viewer} · {ip} · {date}";
  const viewer = (ctx?.viewer ?? "").trim() || "Guest";
  const email = (ctx?.email ?? "").trim() || "guest";
  const ip = (ctx?.ip ?? "").trim() || "visitor";
  const shareId = (ctx?.shareId ?? "").trim() || "share";
  const now = new Date();
  const date = (ctx?.date ?? "").trim() || now.toISOString().slice(0, 10);
  const datetime = (ctx?.datetime ?? "").trim() || `${now.toISOString().slice(0, 16).replace("T", " ")} UTC`;

  const rendered = tmpl
    .split("{viewer}").join(viewer)
    .split("{user}").join(viewer)
    .split("{email}").join(email)
    .split("{ip}").join(ip)
    .split("{share_id}").join(shareId)
    .split("{date}").join(date)
    .split("{datetime}").join(datetime)
    .trim();

  return rendered || viewer;
}

export function buildTiledWatermarkSvgDataUri(text: string, isDark = false): string {
  const safeText = (text || "").trim().slice(0, 96);
  if (!safeText) {
    return "";
  }
  const escaped = safeText
    .split("&").join("&amp;")
    .split("<").join("&lt;")
    .split(">").join("&gt;")
    .split('"').join("&quot;")
    .split("'").join("&#39;");

  const fill = isDark ? "rgba(236, 239, 234, 0.14)" : "rgba(28, 33, 30, 0.12)";
  const svg =
    `<svg xmlns="http://www.w3.org/2000/svg" width="320" height="200">` +
    `<text x="160" y="105" text-anchor="middle" dominant-baseline="middle" ` +
    `transform="rotate(-24 160 100)" fill="${fill}" ` +
    `font-family="-apple-system,BlinkMacSystemFont,Segoe UI,sans-serif" font-size="14" font-weight="500">` +
    `${escaped}</text></svg>`;
  return `url("data:image/svg+xml;utf8,${encodeURIComponent(svg)}")`;
}

export function extractShareIdFromUriString(rawUri?: string | null): string | null {
  if (!rawUri) {
    return null;
  }
  const trimmed = rawUri.trim();
  const prefix = "cloudreve://";
  if (!trimmed.startsWith(prefix)) {
    return null;
  }
  const rest = trimmed.slice(prefix.length);
  const slashIdx = rest.indexOf("/");
  const authority = slashIdx >= 0 ? rest.slice(0, slashIdx) : rest;
  const atIdx = authority.indexOf("@");
  if (atIdx < 0) {
    return null;
  }
  const fsPart = authority.slice(atIdx + 1);
  if (fsPart !== "share") {
    return null;
  }
  const idPart = authority.slice(0, atIdx);
  const colonIdx = idPart.indexOf(":");
  const shareId = colonIdx >= 0 ? idPart.slice(colonIdx + 1) : idPart;
  return shareId || null;
}

export function findLoadedShareInfoForUri<T extends ShareLike>(
  shareInfoMap: Record<string, T | undefined> | undefined | null,
  rawUri?: string | null,
): T | undefined {
  if (!shareInfoMap) {
    return undefined;
  }
  const shareId = extractShareIdFromUriString(rawUri);
  if (!shareId) {
    return undefined;
  }
  const prefix = `${shareId}/`;
  let fallback: T | undefined;
  for (const [key, val] of Object.entries(shareInfoMap)) {
    if (!val) continue;
    if (key === shareId || key.startsWith(prefix) || val.id === shareId) {
      if (val.delivery) {
        return val;
      }
      fallback = val;
    }
  }
  return fallback;
}
