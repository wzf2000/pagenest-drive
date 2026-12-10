import type { FileResponse } from "../../api/explorer.ts";
import { hasExternalClipboardFiles, type ClipboardDataLike } from "../Uploader/clipboardPaste.ts";
import { isEditableTarget, type ShortcutKeyEventLike } from "./Search/commandPaletteLogic.ts";

export type FileClipboardMode = "copy" | "cut" | null;

export interface ClipboardFileItem {
  id: string;
  name: string;
  path: string;
  type: number;
  owned?: boolean;
  metadata?: {
    [key: string]: string;
  };
  capability?: string;
}

export interface FileClipboardState {
  mode: FileClipboardMode;
  items: ClipboardFileItem[];
  sourcePath: string;
  copiedAt: number;
}

export const EMPTY_FILE_CLIPBOARD: FileClipboardState = {
  mode: null,
  items: [],
  sourcePath: "",
  copiedAt: 0,
};

export interface ParsedCrUriParts {
  valid: boolean;
  fs: string;
  auth: string;
  path: string;
  pureUri: string;
  hasSearch: boolean;
}

export type PasteArbitrationAction = "upload_external" | "drive_paste" | "upload_text" | "noop";

export type ClipboardValidationReason =
  | "empty"
  | "readonly_destination"
  | "trash_restricted"
  | "cross_filesystem"
  | "not_owned"
  | "self_or_descendant"
  | "same_directory";

export type ClipboardValidationResult =
  | { ok: true }
  | { ok: false; reason: ClipboardValidationReason };

const METADATA_RESTORE_URI = "sys:restore_uri";

export const parseCrUriParts = (uri: string | undefined | null): ParsedCrUriParts => {
  if (!uri || typeof uri !== "string" || !uri.startsWith("cloudreve://")) {
    return { valid: false, fs: "", auth: "", path: "", pureUri: "", hasSearch: false };
  }

  try {
    const url = new URL(uri.replace("cloudreve://", "http://"));
    const fs = url.hostname.toLowerCase();
    const auth = url.username ? `${url.username}${url.password ? `:${url.password}` : ""}` : "";
    let decodedPath = decodeURIComponent(url.pathname).replace(/\/+$/, "");
    if (decodedPath === "/") {
      decodedPath = "";
    }
    const authPrefix = url.username ? `${encodeURIComponent(decodeURIComponent(url.username))}${url.password ? `:${encodeURIComponent(decodeURIComponent(url.password))}` : ""}@` : "";
    const encodedPath = decodedPath
      ? decodedPath
          .split("/")
          .map((seg) => encodeURIComponent(seg))
          .join("/")
      : "";
    const pureUri = `cloudreve://${authPrefix}${fs}${encodedPath}`;
    return {
      valid: true,
      fs,
      auth,
      path: decodedPath,
      pureUri,
      hasSearch: url.search.length > 1,
    };
  } catch {
    return { valid: false, fs: "", auth: "", path: "", pureUri: "", hasSearch: false };
  }
};

export const normalizeCrUriPath = (uri: string | undefined | null): string => {
  const parsed = parseCrUriParts(uri);
  if (!parsed.valid) {
    return "";
  }
  const authPrefix = parsed.auth ? `${parsed.auth}@` : "";
  return `cloudreve://${authPrefix}${parsed.fs}${parsed.path}`;
};

export const getCrUriParent = (uri: string | undefined | null): string => {
  const parsed = parseCrUriParts(uri);
  if (!parsed.valid) {
    return "";
  }
  const authPrefix = parsed.auth ? `${parsed.auth}@` : "";
  if (!parsed.path) {
    return `cloudreve://${authPrefix}${parsed.fs}`;
  }
  const idx = parsed.path.lastIndexOf("/");
  const parentPath = idx > 0 ? parsed.path.slice(0, idx) : "";
  return `cloudreve://${authPrefix}${parsed.fs}${parentPath}`;
};

export const isSelfOrDescendant = (srcUri: string | undefined | null, dstUri: string | undefined | null): boolean => {
  const src = parseCrUriParts(srcUri);
  const dst = parseCrUriParts(dstUri);
  if (!src.valid || !dst.valid) {
    return false;
  }
  if (src.fs !== dst.fs || src.auth !== dst.auth) {
    return false;
  }
  if (!src.path) {
    // Root of filesystem is always an ancestor of everything in that filesystem
    return true;
  }
  return dst.path === src.path || dst.path.startsWith(`${src.path}/`);
};

export const isClipboardItemCut = (
  clipboard: FileClipboardState | null | undefined,
  filePath: string | undefined | null,
): boolean => {
  if (!clipboard || clipboard.mode !== "cut" || !filePath || clipboard.items.length === 0) {
    return false;
  }
  const targetNorm = normalizeCrUriPath(filePath);
  if (!targetNorm) {
    return false;
  }
  return clipboard.items.some((item) => normalizeCrUriPath(item.path) === targetNorm);
};

export const canCopyOrCutItems = (
  items: Array<ClipboardFileItem & { placeholder?: boolean }>,
  currentPath?: string,
): { canCopy: boolean; canCut: boolean } => {
  if (!items || items.length === 0) {
    return { canCopy: false, canCut: false };
  }
  if (currentPath) {
    const cur = parseCrUriParts(currentPath);
    if (cur.valid && cur.fs !== "my") {
      return { canCopy: false, canCut: false };
    }
  }
  for (const item of items) {
    if (!item || item.placeholder) {
      return { canCopy: false, canCut: false };
    }
    const parsed = parseCrUriParts(item.path);
    if (!parsed.valid || parsed.fs !== "my" || !parsed.path) {
      return { canCopy: false, canCut: false };
    }
    if (item.owned === false) {
      return { canCopy: false, canCut: false };
    }
    if (item.metadata && item.metadata[METADATA_RESTORE_URI]) {
      return { canCopy: false, canCut: false };
    }
  }
  return { canCopy: true, canCut: true };
};

export const isWritablePasteDestination = (
  dstUri: string | undefined | null,
  parentFile?: Pick<FileResponse, "type" | "owned" | "capability" | "metadata"> | null,
  createAllowed?: boolean,
): { writable: boolean; reason?: "readonly_destination" | "trash_restricted" } => {
  const dst = parseCrUriParts(dstUri);
  if (!dst.valid) {
    return { writable: false, reason: "readonly_destination" };
  }
  if (dst.fs === "trash") {
    return { writable: false, reason: "trash_restricted" };
  }
  if (dst.fs !== "my" || dst.hasSearch) {
    return { writable: false, reason: "readonly_destination" };
  }
  if (parentFile) {
    if (parentFile.metadata && parentFile.metadata[METADATA_RESTORE_URI]) {
      return { writable: false, reason: "trash_restricted" };
    }
    if (parentFile.owned === false) {
      return { writable: false, reason: "readonly_destination" };
    }
  }
  if (createAllowed === false) {
    return { writable: false, reason: "readonly_destination" };
  }
  return { writable: true };
};

export const validateClipboardPaste = (
  clipboard: FileClipboardState | null | undefined,
  dstUri: string | undefined | null,
  opts?: {
    parentFile?: Pick<FileResponse, "type" | "owned" | "capability" | "metadata"> | null;
    createAllowed?: boolean;
  },
): ClipboardValidationResult => {
  if (!clipboard || !clipboard.mode || !clipboard.items || clipboard.items.length === 0) {
    return { ok: false, reason: "empty" };
  }

  const destCheck = isWritablePasteDestination(dstUri, opts?.parentFile, opts?.createAllowed);
  if (!destCheck.writable) {
    return { ok: false, reason: destCheck.reason ?? "readonly_destination" };
  }

  const dst = parseCrUriParts(dstUri);
  const dstNorm = normalizeCrUriPath(dstUri);

  let allSameDir = true;
  for (const item of clipboard.items) {
    if (item.owned === false) {
      return { ok: false, reason: "not_owned" };
    }
    if (item.metadata && item.metadata[METADATA_RESTORE_URI]) {
      return { ok: false, reason: "trash_restricted" };
    }
    const src = parseCrUriParts(item.path);
    if (!src.valid || src.fs !== "my" || src.auth !== dst.auth) {
      return { ok: false, reason: "cross_filesystem" };
    }
    if (isSelfOrDescendant(item.path, dstUri)) {
      return { ok: false, reason: "self_or_descendant" };
    }
    if (getCrUriParent(item.path) !== dstNorm) {
      allSameDir = false;
    }
  }

  if (allSameDir) {
    return { ok: false, reason: "same_directory" };
  }

  return { ok: true };
};

export const hasDriveClipboardItems = (clipboard: FileClipboardState | null | undefined): boolean => {
  return Boolean(clipboard && (clipboard.mode === "copy" || clipboard.mode === "cut") && clipboard.items.length > 0);
};

export const hasClipboardPlainText = (clipboardData: ClipboardDataLike | null | undefined): boolean => {
  if (!clipboardData || typeof clipboardData.getData !== "function") {
    return false;
  }
  const plainText = clipboardData.getData("text/plain");
  return typeof plainText === "string" && plainText.trim().length > 0;
};

export const resolveGlobalPasteAction = (opts: {
  uploadEnabled: boolean;
  clipboardData?: ClipboardDataLike | null;
  fileClipboard?: FileClipboardState | null;
}): PasteArbitrationAction => {
  // Real external files or screenshots ALWAYS take priority over internal drive clipboard.
  if (hasExternalClipboardFiles(opts.clipboardData)) {
    return opts.uploadEnabled ? "upload_external" : "noop";
  }

  if (hasDriveClipboardItems(opts.fileClipboard)) {
    return "drive_paste";
  }

  if (opts.uploadEnabled && hasClipboardPlainText(opts.clipboardData)) {
    return "upload_text";
  }

  return "noop";
};

export type ClipboardShortcutAction = "copy" | "cut" | "clear_clipboard" | null;

export interface ClipboardShortcutContext {
  enabled: boolean;
  hasBlockingOverlay: boolean;
  contextMenuOpen?: boolean;
  activeElement?: EventTarget | null;
  hasSelection: boolean;
  hasClipboard: boolean;
  hasNativeTextSelection?: boolean;
}

export const resolveClipboardShortcut = (
  e: ShortcutKeyEventLike,
  ctx: ClipboardShortcutContext,
): ClipboardShortcutAction => {
  if (!ctx.enabled || e.isComposing || e.defaultPrevented || ctx.hasBlockingOverlay || ctx.contextMenuOpen) {
    return null;
  }
  if (isEditableTarget(e.target) || isEditableTarget(ctx.activeElement)) {
    return null;
  }

  const keyLower = (e.key ?? "").toLowerCase();
  if (!e.metaKey && !e.ctrlKey && !e.altKey && !e.shiftKey && e.key === "Escape") {
    return ctx.hasClipboard ? "clear_clipboard" : null;
  }

  if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey) {
    if (ctx.hasNativeTextSelection || !ctx.hasSelection) {
      return null;
    }
    if (keyLower === "c") {
      return "copy";
    }
    if (keyLower === "x") {
      return "cut";
    }
  }

  return null;
};
