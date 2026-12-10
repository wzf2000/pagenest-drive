import type { SingleManager } from "../../redux/fileManagerSlice.ts";
import type { GlobalStateSlice } from "../../redux/globalStateSlice.ts";
import { isEditableTarget } from "../FileManager/Search/commandPaletteLogic.ts";

export interface ClipboardItemLike {
  kind: string;
  type?: string;
  getAsFile: () => File | null;
}

export interface ClipboardDataLike {
  files?: ArrayLike<File>;
  items?: ArrayLike<ClipboardItemLike>;
  getData?: (format: string) => string;
}

export interface BlockingOverlayState {
  globalState?: Partial<GlobalStateSlice>;
  fileManagerMain?: Partial<SingleManager>;
}

export interface BlockingOverlayOptions {
  ignoreSearchPopup?: boolean;
  documentRef?: Document | null;
}

export const hasActiveBlockingOverlay = (
  state: BlockingOverlayState,
  options: BlockingOverlayOptions = {},
): boolean => {
  const gs = state.globalState;
  const fm = state.fileManagerMain;

  if (gs) {
    const dialogOpen =
      Boolean(gs.aggregatedErrorDialogOpen) ||
      Boolean(gs.lockConflictDialogOpen) ||
      Boolean(gs.confirmDialogOpen) ||
      Boolean(gs.pinFileDialogOpen) ||
      Boolean(gs.pathSelectDialogOpen) ||
      Boolean(gs.tagsDialogOpen) ||
      Boolean(gs.changeIconDialogOpen) ||
      Boolean(gs.shareLinkDialogOpen) ||
      Boolean(gs.versionControlDialogOpen) ||
      Boolean(gs.manageShareDialogOpen) ||
      Boolean(gs.staleVersionDialogOpen) ||
      Boolean(gs.saveAsDialogOpen) ||
      Boolean(gs.createNewDialogOpen) ||
      Boolean(gs.selectOptionDialogOpen) ||
      Boolean(gs.batchDownloadLogDialogOpen) ||
      Boolean(gs.createArchiveDialogOpen) ||
      Boolean(gs.extractArchiveDialogOpen) ||
      Boolean(gs.remoteDownloadDialogOpen) ||
      Boolean(gs.listViewColumnSettingDialogOpen) ||
      Boolean(gs.directLinkDialogOpen) ||
      Boolean(gs.directLinkManagementDialogOpen) ||
      Boolean(gs.uploadFromClipboardDialogOpen) ||
      Boolean(gs.advanceSearchOpen) ||
      Boolean(gs.shareReadmeOpen) ||
      (!options.ignoreSearchPopup && Boolean(gs.searchPopupOpen));

    if (dialogOpen) {
      return true;
    }

    const viewerOpen =
      Boolean(gs.imageViewer?.open) ||
      Boolean(gs.imageEditor?.open) ||
      Boolean(gs.photopeaViewer?.open) ||
      Boolean(gs.wopiViewer?.open) ||
      Boolean(gs.codeViewer?.open) ||
      Boolean(gs.drawIOViewer?.open) ||
      Boolean(gs.markdownViewer?.open) ||
      Boolean(gs.videoViewer?.open) ||
      Boolean(gs.pdfViewer?.open) ||
      Boolean(gs.customViewer?.open) ||
      Boolean(gs.epubViewer?.open) ||
      Boolean(gs.excalidrawViewer?.open) ||
      Boolean(gs.viewerSelector?.open);

    if (viewerOpen) {
      return true;
    }
  }

  if (fm && (Boolean(fm.deleteFileModalOpen) || Boolean(fm.renameFileModalOpen))) {
    return true;
  }

  const doc = options.documentRef !== undefined ? options.documentRef : typeof document !== "undefined" ? document : null;
  if (doc && typeof doc.querySelectorAll === "function") {
    const modals = doc.querySelectorAll('[role="dialog"], [aria-modal="true"]');
    for (let i = 0; i < modals.length; i++) {
      const node = modals[i];
      if (node.getAttribute("data-pagenest-nonblocking-dialog") === "true") {
        continue;
      }
      if (options.ignoreSearchPopup && node.getAttribute("data-pagenest-command-palette") === "true") {
        continue;
      }
      return true;
    }
  }

  return false;
};

export interface GlobalPasteGuardOptions {
  uploadEnabled: boolean;
  isHomeRoute: boolean;
  uploadFromClipboardDialogOpen: boolean;
  hasBlockingOverlay: boolean;
  defaultPrevented?: boolean;
  target?: EventTarget | null;
  activeElement?: EventTarget | null;
}

export const canHandleGlobalPaste = (opts: GlobalPasteGuardOptions): boolean => {
  if (!opts.uploadEnabled || !opts.isHomeRoute) {
    return false;
  }
  if (opts.uploadFromClipboardDialogOpen || opts.defaultPrevented || opts.hasBlockingOverlay) {
    return false;
  }
  if (isEditableTarget(opts.target) || isEditableTarget(opts.activeElement)) {
    return false;
  }
  return true;
};

const STRONG_MARKDOWN_PATTERNS = [
  /^\s{0,3}#{1,6}\s+\S/m,
  /^\s{0,3}(?:```|~~~)[\w-]*\s*$/m,
  /^\s*[-*+]\s+\[[ xX]\]\s+\S/m,
  /!?\[[^\]\n]+\]\((?:https?:\/\/|\/|#)[^)\s]+\)/,
  /\|.+\|\s*\r?\n\s*\|?[\s:-]+\|[\s|:-]+/,
];

const SOFT_MARKDOWN_PATTERNS = [
  /^\s*>\s+\S/m,
  /^\s*[-*+]\s+\S/m,
  /\*\*[^*\n]+\*\*/,
  /`[^`\n]+`/,
  /^\s*(?:---+|\*\*\*+)\s*$/m,
];

export const looksLikeMarkdown = (text: string): boolean => {
  if (!text || text.trim().length === 0) {
    return false;
  }
  for (const pattern of STRONG_MARKDOWN_PATTERNS) {
    if (pattern.test(text)) {
      return true;
    }
  }
  let softMatches = 0;
  for (const pattern of SOFT_MARKDOWN_PATTERNS) {
    if (pattern.test(text)) {
      softMatches += 1;
      if (softMatches >= 2) {
        return true;
      }
    }
  }
  return false;
};

const pad2 = (n: number): string => String(n).padStart(2, "0");

export const formatClipboardTimestamp = (date: Date): string => {
  return (
    `${date.getFullYear()}${pad2(date.getMonth() + 1)}${pad2(date.getDate())}` +
    `-${pad2(date.getHours())}${pad2(date.getMinutes())}${pad2(date.getSeconds())}`
  );
};

export type FileFactory = (parts: BlobPart[], name: string, options?: FilePropertyBag) => File;

export const buildSynthesizedTextFile = (
  text: string,
  now: Date = new Date(),
  createFile?: FileFactory,
): File | null => {
  if (!text || text.trim().length === 0) {
    return null;
  }

  const isMarkdown = looksLikeMarkdown(text);
  const ext = isMarkdown ? "md" : "txt";
  const mime = isMarkdown ? "text/markdown;charset=utf-8" : "text/plain;charset=utf-8";
  const filename = `Clipboard-${formatClipboardTimestamp(now)}.${ext}`;

  if (createFile) {
    return createFile([text], filename, { type: mime });
  }
  return new File([text], filename, { type: mime });
};

export const extractExternalClipboardFiles = (
  clipboardData: ClipboardDataLike | null | undefined,
): File[] => {
  if (!clipboardData) {
    return [];
  }

  const files: File[] = [];

  if (clipboardData.items && clipboardData.items.length > 0) {
    for (let i = 0; i < clipboardData.items.length; i++) {
      const item = clipboardData.items[i];
      if (item && item.kind === "file") {
        const file = item.getAsFile();
        if (file) {
          files.push(file);
        }
      }
    }
  }

  if (files.length === 0 && clipboardData.files && clipboardData.files.length > 0) {
    for (let i = 0; i < clipboardData.files.length; i++) {
      const file = clipboardData.files[i];
      if (file) {
        files.push(file);
      }
    }
  }

  return files;
};

export const hasExternalClipboardFiles = (clipboardData: ClipboardDataLike | null | undefined): boolean => {
  if (!clipboardData) {
    return false;
  }
  if (extractExternalClipboardFiles(clipboardData).length > 0) {
    return true;
  }
  if (clipboardData.items && clipboardData.items.length > 0) {
    for (let i = 0; i < clipboardData.items.length; i++) {
      const item = clipboardData.items[i];
      if (item && item.kind === "file") {
        return true;
      }
    }
  }
  return false;
};

export const extractClipboardFiles = (
  clipboardData: ClipboardDataLike | null | undefined,
  options?: { now?: Date; createFile?: FileFactory },
): File[] => {
  if (!clipboardData) {
    return [];
  }

  const files = extractExternalClipboardFiles(clipboardData);
  if (files.length > 0) {
    return files;
  }

  if (typeof clipboardData.getData === "function") {
    const plainText = clipboardData.getData("text/plain");
    const synthesized = buildSynthesizedTextFile(plainText, options?.now, options?.createFile);
    if (synthesized) {
      return [synthesized];
    }
  }

  return [];
};

const GENERIC_CLIPBOARD_IMAGE_NAMES = new Set(["", "image.png", "image.jpg", "image.jpeg", "image.webp", "image.gif"]);

export const resolveClipboardImageExtension = (mimeType: string): string => {
  const normalized = (mimeType ?? "").toLowerCase();
  if (normalized === "image/jpeg" || normalized === "image/jpg") {
    return "jpg";
  }
  if (normalized === "image/webp") {
    return "webp";
  }
  if (normalized === "image/gif") {
    return "gif";
  }
  if (normalized === "image/bmp") {
    return "bmp";
  }
  if (normalized === "image/svg+xml") {
    return "svg";
  }
  return "png";
};

export const isGenericClipboardImageName = (fileName: string, mimeType: string): boolean => {
  if (!mimeType || !mimeType.toLowerCase().startsWith("image/")) {
    return false;
  }
  return GENERIC_CLIPBOARD_IMAGE_NAMES.has((fileName ?? "").trim().toLowerCase());
};
