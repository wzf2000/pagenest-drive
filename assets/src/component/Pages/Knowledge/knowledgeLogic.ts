export const STARRED_METADATA_KEY = "ext:starred";
export const STARRED_METADATA_VALUE = "1";

export type KnowledgeTabId = "overview" | "annotations" | "graph" | "offline";

export interface MinimalFileLike {
  id?: string;
  name?: string;
  type?: number;
  metadata?: Record<string, string | undefined>;
}

export interface StarShortcutEventLike {
  key?: string;
  ctrlKey?: boolean;
  metaKey?: boolean;
  altKey?: boolean;
  shiftKey?: boolean;
  repeat?: boolean;
}

export interface StarShortcutContext {
  enabled: boolean;
  hasBlockingOverlay: boolean;
  contextMenuOpen: boolean;
  activeElement?: { tagName?: string; isContentEditable?: boolean } | null;
  hasSelection: boolean;
}

export interface AnnotationFilterState {
  q: string;
  type: "" | "bookmark" | "highlight" | "note";
  color: "" | "sage" | "amber" | "sky" | "rose";
  kind: "" | "markdown" | "pdf" | "epub";
}

export const KNOWLEDGE_TAB_IDS: KnowledgeTabId[] = ["overview", "annotations", "graph", "offline"];

export const ANNOTATION_COLORS: Array<"sage" | "amber" | "sky" | "rose"> = ["sage", "amber", "sky", "rose"];

export const MORANDI_GROUP_PALETTE_LIGHT = [
  "#355848", // deep forest sage
  "#7A6348", // warm walnut
  "#3B647A", // slate blue
  "#8C5A52", // muted terracotta
  "#6B6880", // dusty plum-slate
  "#5D7356", // moss olive
  "#8A6D3B", // ochre brass
  "#4F6B6B", // muted teal
];

export const MORANDI_GROUP_PALETTE_DARK = [
  "#7CB096", // light sage
  "#C4A77D", // warm sand
  "#73A9C6", // misty sky
  "#D08E84", // soft rose clay
  "#A9A4C4", // lavender grey
  "#9AB990", // pale moss
  "#D9B46C", // soft ochre
  "#7FB3B3", // muted seafoam
];

export function isFileStarred(file: MinimalFileLike | null | undefined): boolean {
  return Boolean(file && file.metadata && file.metadata[STARRED_METADATA_KEY] === STARRED_METADATA_VALUE);
}

export function resolveStarToggleIntent(files: Array<MinimalFileLike | null | undefined>): "star" | "unstar" {
  const valid = files.filter((f): f is MinimalFileLike => Boolean(f && f.id));
  if (valid.length === 0) {
    return "star";
  }
  return valid.every((f) => isFileStarred(f)) ? "unstar" : "star";
}

export function patchMetadataWithStar(
  metadata: Record<string, string> | undefined,
  starred: boolean,
): Record<string, string> {
  const next: Record<string, string> = { ...(metadata ?? {}) };
  if (starred) {
    next[STARRED_METADATA_KEY] = STARRED_METADATA_VALUE;
  } else {
    delete next[STARRED_METADATA_KEY];
  }
  return next;
}

export function isEditableElement(el: { tagName?: string; isContentEditable?: boolean } | null | undefined): boolean {
  if (!el) return false;
  if (el.isContentEditable) return true;
  const tag = (el.tagName ?? "").toUpperCase();
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
}

export function resolveStarShortcut(
  event: StarShortcutEventLike,
  ctx: StarShortcutContext,
): "toggle_star" | null {
  if (!ctx.enabled || ctx.hasBlockingOverlay || ctx.contextMenuOpen || !ctx.hasSelection) {
    return null;
  }
  if (event.repeat || event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) {
    return null;
  }
  if (isEditableElement(ctx.activeElement)) {
    return null;
  }
  if ((event.key ?? "").toLowerCase() !== "s") {
    return null;
  }
  return "toggle_star";
}

export function parseKnowledgeTab(raw: string | null | undefined): KnowledgeTabId {
  const val = (raw ?? "").trim().toLowerCase();
  if (val === "annotations" || val === "graph" || val === "offline" || val === "overview") {
    return val;
  }
  return "overview";
}

export function getAnnotationAccentColor(color: string | undefined, mode: "light" | "dark"): string {
  switch ((color ?? "sage").toLowerCase()) {
    case "amber":
      return mode === "dark" ? "#E0A44B" : "#B3741A";
    case "sky":
      return mode === "dark" ? "#73A9C6" : "#34627A";
    case "rose":
      return mode === "dark" ? "#D88282" : "#A64B4B";
    default:
      return mode === "dark" ? "#7CB096" : "#355848";
  }
}

export function getFolderGroupColor(group: string, index: number, mode: "light" | "dark"): string {
  const palette = mode === "dark" ? MORANDI_GROUP_PALETTE_DARK : MORANDI_GROUP_PALETTE_LIGHT;
  if (group === "Root") {
    return mode === "dark" ? "#8E9992" : "#6E7671";
  }
  const safeIdx = Math.abs(index) % palette.length;
  return palette[safeIdx];
}

export function buildAnnotationExportPayload(filter: AnnotationFilterState): {
  q?: string;
  type?: "bookmark" | "highlight" | "note";
  color?: "sage" | "amber" | "sky" | "rose";
  kind?: "markdown" | "pdf" | "epub";
} {
  const payload: {
    q?: string;
    type?: "bookmark" | "highlight" | "note";
    color?: "sage" | "amber" | "sky" | "rose";
    kind?: "markdown" | "pdf" | "epub";
  } = {};
  const q = filter.q.trim();
  if (q) payload.q = q;
  if (filter.type) payload.type = filter.type;
  if (filter.color) payload.color = filter.color;
  if (filter.kind) payload.kind = filter.kind;
  return payload;
}

export function formatReadingKindLabel(kind: string | undefined): string {
  switch ((kind ?? "").toLowerCase()) {
    case "pdf":
      return "PDF";
    case "epub":
      return "EPUB";
    case "video":
      return "VIDEO";
    case "audio":
      return "AUDIO";
    case "markdown":
      return "MD";
    default:
      return (kind ?? "DOC").toUpperCase();
  }
}

export function deriveHomeFolderPath(parentUri?: string, virtualPath?: string): string {
  if (parentUri && parentUri.startsWith("cloudreve://my")) {
    const rest = parentUri.slice("cloudreve://my".length);
    return `/home?path=${encodeURIComponent(`cloudreve://my${rest || ""}`)}`;
  }
  if (virtualPath) {
    const norm = virtualPath.startsWith("/") ? virtualPath : `/${virtualPath}`;
    const lastSlash = norm.lastIndexOf("/");
    const parent = lastSlash > 0 ? norm.slice(0, lastSlash) : "";
    const encoded = parent
      .split("/")
      .filter(Boolean)
      .map((seg) => encodeURIComponent(seg))
      .join("/");
    return `/home?path=${encodeURIComponent(encoded ? `cloudreve://my/${encoded}` : "cloudreve://my")}`;
  }
  return "/home";
}

export function buildSaveToDriveFolderUri(rawFolder: string): string {
  const cleaned = rawFolder.trim().replace(/\\/g, "/");
  if (!cleaned || cleaned === "/") {
    return "cloudreve://my";
  }
  if (cleaned.startsWith("cloudreve://my")) {
    return cleaned.replace(/\/+$/, "") || "cloudreve://my";
  }
  const segs = cleaned
    .replace(/^\/+|\/+$/g, "")
    .split("/")
    .filter((s) => s && s !== "." && s !== "..")
    .map((s) => encodeURIComponent(s));
  return segs.length > 0 ? `cloudreve://my/${segs.join("/")}` : "cloudreve://my";
}
