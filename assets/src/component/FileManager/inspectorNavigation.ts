import type { FileResponse } from "../../api/explorer.ts";
import { isEditableTarget, type ShortcutKeyEventLike } from "./Search/commandPaletteLogic.ts";

export const INSPECTOR_MIN_WIDTH = 260;
export const INSPECTOR_MAX_WIDTH = 540;
export const INSPECTOR_DEFAULT_WIDTH = 320;

const FILE_TYPE_FOLDER = 1;
const ENTITY_TYPE_VERSION = 0;

export type QuickLookKind =
  | "image"
  | "markdown"
  | "pdf"
  | "epub"
  | "video"
  | "audio"
  | "code"
  | "folder"
  | "other";

export type DocumentShelfCategory = "all" | "documents" | "books" | "notes" | "folders";

const IMAGE_EXTS = new Set([
  "png",
  "jpg",
  "jpeg",
  "gif",
  "webp",
  "svg",
  "bmp",
  "ico",
  "avif",
  "heic",
  "heif",
  "tif",
  "tiff",
]);
const MARKDOWN_EXTS = new Set(["md", "markdown", "mdx"]);
const PDF_EXTS = new Set(["pdf"]);
const EPUB_EXTS = new Set(["epub"]);
const VIDEO_EXTS = new Set(["mp4", "webm", "mov", "m4v", "mkv", "avi", "ogv"]);
const AUDIO_EXTS = new Set(["mp3", "wav", "flac", "aac", "m4a", "ogg", "opus", "wma"]);
const CODE_TEXT_EXTS = new Set([
  "txt",
  "log",
  "json",
  "jsonc",
  "yaml",
  "yml",
  "toml",
  "ini",
  "conf",
  "env",
  "csv",
  "tsv",
  "xml",
  "html",
  "htm",
  "css",
  "scss",
  "less",
  "js",
  "mjs",
  "cjs",
  "jsx",
  "ts",
  "mts",
  "tsx",
  "py",
  "go",
  "rs",
  "java",
  "c",
  "h",
  "cpp",
  "hpp",
  "cs",
  "php",
  "rb",
  "sh",
  "bash",
  "zsh",
  "sql",
  "dockerfile",
]);

export const getLowerExtension = (fileName?: string): string => {
  if (!fileName) {
    return "";
  }
  const base = fileName.split("/").pop() ?? fileName;
  const idx = base.lastIndexOf(".");
  if (idx <= 0 || idx === base.length - 1) {
    return "";
  }
  return base.slice(idx + 1).toLowerCase();
};

export const detectQuickLookKind = (file?: Pick<FileResponse, "name" | "type"> | null): QuickLookKind => {
  if (!file) {
    return "other";
  }
  if (file.type === FILE_TYPE_FOLDER) {
    return "folder";
  }
  const ext = getLowerExtension(file.name);
  const lowerName = (file.name ?? "").toLowerCase();
  if (IMAGE_EXTS.has(ext)) return "image";
  if (MARKDOWN_EXTS.has(ext)) return "markdown";
  if (PDF_EXTS.has(ext)) return "pdf";
  if (EPUB_EXTS.has(ext)) return "epub";
  if (VIDEO_EXTS.has(ext)) return "video";
  if (AUDIO_EXTS.has(ext)) return "audio";
  if (CODE_TEXT_EXTS.has(ext) || lowerName === "dockerfile" || lowerName === "readme" || lowerName === "license") {
    return "code";
  }
  return "other";
};

export const isDocumentFile = (file?: Pick<FileResponse, "name" | "type"> | null): boolean => {
  if (!file || file.type === FILE_TYPE_FOLDER) {
    return false;
  }
  const ext = getLowerExtension(file.name);
  return MARKDOWN_EXTS.has(ext) || PDF_EXTS.has(ext) || EPUB_EXTS.has(ext) || ext === "txt";
};

export const classifyBookshelfFile = (
  file?: Pick<FileResponse, "name" | "type"> | null,
): "markdown" | "pdf" | "epub" | "text" | "folder" | "other" => {
  if (!file) {
    return "other";
  }
  if (file.type === FILE_TYPE_FOLDER) {
    return "folder";
  }
  const ext = getLowerExtension(file.name);
  if (MARKDOWN_EXTS.has(ext)) return "markdown";
  if (PDF_EXTS.has(ext)) return "pdf";
  if (EPUB_EXTS.has(ext)) return "epub";
  if (ext === "txt") return "text";
  return "other";
};

export const filterBookshelfFiles = (files: FileResponse[], category: DocumentShelfCategory): FileResponse[] => {
  if (category === "all") {
    return files;
  }
  return files.filter((file) => {
    const kind = classifyBookshelfFile(file);
    switch (category) {
      case "documents":
        return kind === "markdown" || kind === "pdf" || kind === "epub" || kind === "text";
      case "books":
        return kind === "pdf" || kind === "epub";
      case "notes":
        return kind === "markdown" || kind === "text";
      case "folders":
        return kind === "folder";
      default:
        return true;
    }
  });
};

export const clampInspectorWidth = (width: number, viewportWidth: number = 1440): number => {
  if (!Number.isFinite(width)) {
    return INSPECTOR_DEFAULT_WIDTH;
  }
  const safeViewport = Number.isFinite(viewportWidth) && viewportWidth > 0 ? viewportWidth : 1440;
  const maxAllowed = Math.max(INSPECTOR_MIN_WIDTH + 20, Math.min(INSPECTOR_MAX_WIDTH, Math.floor(safeViewport * 0.45)));
  return Math.max(INSPECTOR_MIN_WIDTH, Math.min(maxAllowed, Math.round(width)));
};

export const getOrderedExplorerFiles = (
  files: FileResponse[] | undefined,
  layout?: string,
  mixedType?: boolean,
): FileResponse[] => {
  if (!files || files.length === 0) {
    return [];
  }
  if ((layout === "grid" || layout === "bookshelf") && !mixedType) {
    const folders: FileResponse[] = [];
    const regularFiles: FileResponse[] = [];
    for (const file of files) {
      if (file.type === FILE_TYPE_FOLDER) {
        folders.push(file);
      } else {
        regularFiles.push(file);
      }
    }
    return [...folders, ...regularFiles];
  }
  return files;
};

export const stepSelectionIndex = (
  orderedFiles: FileResponse[],
  selectedMap: Record<string, FileResponse> | undefined,
  direction: 1 | -1,
  anchorPath?: string,
): { index: number; file: FileResponse } | null => {
  if (!orderedFiles || orderedFiles.length === 0) {
    return null;
  }

  const map = selectedMap ?? {};
  const selectedPaths = Object.keys(map);
  if (selectedPaths.length === 0) {
    const startIndex = direction > 0 ? 0 : orderedFiles.length - 1;
    return { index: startIndex, file: orderedFiles[startIndex] };
  }

  let currentIndex = -1;
  if (anchorPath && map[anchorPath]) {
    currentIndex = orderedFiles.findIndex((f) => f.path === anchorPath);
  }
  if (currentIndex < 0) {
    currentIndex = orderedFiles.findIndex((f) => Boolean(map[f.path]));
  }
  if (currentIndex < 0) {
    const startIndex = direction > 0 ? 0 : orderedFiles.length - 1;
    return { index: startIndex, file: orderedFiles[startIndex] };
  }

  const nextIndex = Math.max(0, Math.min(orderedFiles.length - 1, currentIndex + direction));
  return { index: nextIndex, file: orderedFiles[nextIndex] };
};

interface InteractiveElementLike {
  tagName?: string;
  getAttribute?: (name: string) => string | null;
  closest?: (selector: string) => InteractiveElementLike | null | unknown;
}

const INTERACTIVE_SELECTOR =
  'button, a[href], [role="button"], [role="menuitem"], [role="tab"], [role="checkbox"], [role="switch"], [role="slider"], [role="option"], [role="combobox"], input, select, textarea';

const MENU_OR_POPUP_SELECTOR = '[role="menu"], [role="listbox"], [role="menubar"], [role="slider"]';

export const isInsideMenuOrPopupControl = (target: EventTarget | null | undefined): boolean => {
  if (!target || typeof target !== "object") {
    return false;
  }
  const el = target as InteractiveElementLike;
  if (typeof el.closest === "function" && el.closest(MENU_OR_POPUP_SELECTOR)) {
    return true;
  }
  if (typeof el.getAttribute === "function") {
    const role = el.getAttribute("role");
    if (role === "menu" || role === "listbox" || role === "menuitem" || role === "option" || role === "slider") {
      return true;
    }
  }
  return false;
};

export const isInteractiveControlOutsideExplorer = (target: EventTarget | null | undefined): boolean => {
  if (!target || typeof target !== "object") {
    return false;
  }
  const el = target as InteractiveElementLike;

  if (typeof el.getAttribute === "function") {
    if (
      el.getAttribute("data-pagenest-explorer-item") === "true" ||
      el.getAttribute("data-pagenest-fm-root") === "true"
    ) {
      return false;
    }
  }

  if (typeof el.closest === "function") {
    const explorerItem = el.closest('[data-pagenest-explorer-item="true"]');
    if (explorerItem) {
      return false;
    }
    const interactive = el.closest(INTERACTIVE_SELECTOR);
    if (interactive) {
      return true;
    }
  }

  const tag = typeof el.tagName === "string" ? el.tagName.toUpperCase() : "";
  return tag === "BUTTON" || tag === "A" || tag === "INPUT" || tag === "SELECT" || tag === "TEXTAREA";
};

export interface ExplorerKeyboardGuardContext {
  enabled: boolean;
  hasBlockingOverlay: boolean;
  contextMenuOpen?: boolean;
  activeElement?: EventTarget | null;
}

export const resolveExplorerNavigationStep = (
  e: ShortcutKeyEventLike,
  ctx: ExplorerKeyboardGuardContext,
): 1 | -1 | null => {
  if (!ctx.enabled || e.isComposing || e.defaultPrevented || ctx.hasBlockingOverlay || ctx.contextMenuOpen) {
    return null;
  }
  if (e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) {
    return null;
  }
  if (isEditableTarget(e.target) || isEditableTarget(ctx.activeElement)) {
    return null;
  }
  if (isInsideMenuOrPopupControl(e.target) || isInsideMenuOrPopupControl(ctx.activeElement)) {
    return null;
  }

  const key = e.key ?? "";
  const keyLower = key.toLowerCase();
  if (key === "ArrowDown" || keyLower === "j") {
    return 1;
  }
  if (key === "ArrowUp" || keyLower === "k") {
    return -1;
  }
  return null;
};

export interface QuickLookShortcutContext extends ExplorerKeyboardGuardContext {
  quickLookOpen: boolean;
  hasTargetFile: boolean;
}

export const resolveQuickLookShortcut = (
  e: ShortcutKeyEventLike & { code?: string },
  ctx: QuickLookShortcutContext,
): "open" | "close" | null => {
  if (!ctx.enabled || e.isComposing || e.defaultPrevented || ctx.hasBlockingOverlay || ctx.contextMenuOpen) {
    return null;
  }
  if (e.metaKey || e.ctrlKey || e.altKey) {
    return null;
  }

  const isSpace = e.key === " " || e.key === "Spacebar" || e.code === "Space";
  const isEscape = e.key === "Escape";

  if (ctx.quickLookOpen) {
    if (isEscape) {
      return "close";
    }
    if (
      isSpace &&
      !e.shiftKey &&
      !isEditableTarget(e.target) &&
      !isEditableTarget(ctx.activeElement) &&
      !isInteractiveControlOutsideExplorer(e.target) &&
      !isInteractiveControlOutsideExplorer(ctx.activeElement)
    ) {
      return "close";
    }
    return null;
  }

  if (!ctx.hasTargetFile || !isSpace || e.shiftKey) {
    return null;
  }
  if (
    isEditableTarget(e.target) ||
    isEditableTarget(ctx.activeElement) ||
    isInteractiveControlOutsideExplorer(e.target) ||
    isInteractiveControlOutsideExplorer(ctx.activeElement)
  ) {
    return null;
  }

  return "open";
};

export interface InspectorShareAndVersionSummary {
  totalShares: number;
  activeShares: number;
  expiredShares: number;
  hasPrivateShare: boolean;
  totalShareViews: number;
  totalShareDownloads: number;
  primaryShareUrl?: string;
  directLinksCount: number;
  totalDirectLinkDownloads: number;
  latestDirectLinkUrl?: string;
  versionCount: number;
  totalVersionBytes: number;
  recentVersions: Array<{
    id: string;
    size: number;
    createdAt: string;
    isCurrent: boolean;
    creatorName?: string;
  }>;
}

export const summarizeShareAndVersions = (
  file: FileResponse | null | undefined,
  nowMs: number = Date.now(),
): InspectorShareAndVersionSummary => {
  const shares = file?.extended_info?.shares ?? [];
  let activeShares = 0;
  let expiredShares = 0;
  let hasPrivateShare = false;
  let totalShareViews = 0;
  let totalShareDownloads = 0;
  let primaryShareUrl: string | undefined;

  for (const share of shares) {
    const expiresMs = share.expires ? Date.parse(share.expires) : NaN;
    const isExpired =
      Boolean(share.expired) ||
      (Number.isFinite(expiresMs) && expiresMs <= nowMs) ||
      (share.remain_downloads !== undefined && share.remain_downloads <= 0);
    if (isExpired) {
      expiredShares += 1;
    } else {
      activeShares += 1;
      if (!primaryShareUrl && share.url) {
        primaryShareUrl = share.url;
      }
    }
    if (share.is_private) {
      hasPrivateShare = true;
    }
    totalShareViews += share.visited ?? 0;
    totalShareDownloads += share.downloaded ?? 0;
  }

  if (!primaryShareUrl && shares.length > 0 && shares[0]?.url) {
    primaryShareUrl = shares[0].url;
  }

  const directLinks = file?.extended_info?.direct_links ?? [];
  let totalDirectLinkDownloads = 0;
  for (const dl of directLinks) {
    totalDirectLinkDownloads += dl.downloaded ?? 0;
  }

  const entities = file?.extended_info?.entities ?? [];
  const versionEntities = entities
    .filter((entity) => entity.type === ENTITY_TYPE_VERSION)
    .slice()
    .sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at));

  let totalVersionBytes = 0;
  for (const ver of versionEntities) {
    totalVersionBytes += ver.size ?? 0;
  }

  return {
    totalShares: shares.length,
    activeShares,
    expiredShares,
    hasPrivateShare,
    totalShareViews,
    totalShareDownloads,
    primaryShareUrl,
    directLinksCount: directLinks.length,
    totalDirectLinkDownloads,
    latestDirectLinkUrl: directLinks[0]?.url,
    versionCount: versionEntities.length,
    totalVersionBytes,
    recentVersions: versionEntities.slice(0, 3).map((ver) => ({
      id: ver.id,
      size: ver.size,
      createdAt: ver.created_at,
      isCurrent: Boolean(file?.primary_entity && ver.id === file.primary_entity),
      creatorName: ver.created_by?.nickname,
    })),
  };
};

export const toBackendView = (layout?: string): "grid" | "list" | "gallery" => {
  if (layout === "list") return "list";
  if (layout === "gallery") return "gallery";
  return "grid";
};

export const resolveEffectiveLayout = (opts: {
  cloudView?: string;
  localView?: string;
  globalLayout?: string;
}): string => {
  if (opts.localView) {
    return opts.localView;
  }
  if (opts.cloudView) {
    if (opts.cloudView === "grid" && (opts.globalLayout === "bookshelf" || opts.globalLayout === "columns")) {
      return opts.globalLayout;
    }
    return opts.cloudView;
  }
  return opts.globalLayout || "grid";
};
