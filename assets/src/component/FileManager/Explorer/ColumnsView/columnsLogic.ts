import type { FileResponse } from "../../../../api/explorer.ts";
import { normalizeCrUriPath, parseCrUriParts } from "../../clipboardLogic.ts";
import { isEditableTarget, type ShortcutKeyEventLike } from "../../Search/commandPaletteLogic.ts";
import { isInsideMenuOrPopupControl } from "../../inspectorNavigation.ts";

const FILE_TYPE_FOLDER = 1;

export interface ColumnPaneData {
  path: string;
  files: FileResponse[];
}

export type ColumnsNavResult =
  | { type: "select_item"; colIndex: number; columnPath: string; file: FileResponse }
  | { type: "enter_folder"; colIndex: number; folder: FileResponse; focusChildFirst: boolean }
  | { type: "focus_parent"; colIndex: number; columnPath: string; file: FileResponse | null }
  | { type: "open_file"; colIndex: number; file: FileResponse };

/**
 * Splits a cloudreve:// URI into progressive column paths from filesystem root to the active path.
 * Search URIs cannot be expanded into ancestor columns and stay as a single column.
 */
export const buildColumnPathChain = (currentUri: string | undefined | null): string[] => {
  if (!currentUri || typeof currentUri !== "string") {
    return [];
  }
  const parsed = parseCrUriParts(currentUri);
  if (!parsed.valid) {
    return [currentUri];
  }
  if (parsed.hasSearch) {
    return [currentUri];
  }

  const authPrefix = parsed.auth ? `${parsed.auth}@` : "";
  const root = `cloudreve://${authPrefix}${parsed.fs}`;
  const chain: string[] = [root];

  const segments = parsed.path.split("/").filter(Boolean);
  let acc = "";
  for (const seg of segments) {
    acc += `/${encodeURIComponent(seg)}`;
    chain.push(`${root}${acc}`);
  }
  return chain;
};

export const getColumnLabel = (columnUri: string, rootLabel = "My Files"): string => {
  const parsed = parseCrUriParts(columnUri);
  if (!parsed.valid) {
    return columnUri;
  }
  if (!parsed.path) {
    return rootLabel;
  }
  const segments = parsed.path.split("/").filter(Boolean);
  return segments[segments.length - 1] ?? rootLabel;
};

export const orderColumnFiles = (
  files: FileResponse[] | undefined,
  mixedType?: boolean,
): FileResponse[] => {
  if (!files || files.length === 0) {
    return [];
  }
  if (mixedType) {
    return files;
  }
  const folders: FileResponse[] = [];
  const regularFiles: FileResponse[] = [];
  for (const f of files) {
    if (f.type === FILE_TYPE_FOLDER) {
      folders.push(f);
    } else {
      regularFiles.push(f);
    }
  }
  return [...folders, ...regularFiles];
};

export const filterColumnFiles = (files: FileResponse[], query: string): FileResponse[] => {
  const trimmed = query.trim().toLowerCase();
  if (!trimmed) {
    return files;
  }
  return files.filter((f) => (f.name ?? "").toLowerCase().includes(trimmed));
};

export const resolveActiveColumnIndex = (
  columnPaths: string[],
  focusedColumnPath?: string | null,
  selectedFilePath?: string | null,
): number => {
  if (columnPaths.length === 0) {
    return -1;
  }
  if (focusedColumnPath) {
    const focusedNorm = normalizeCrUriPath(focusedColumnPath);
    const idx = columnPaths.findIndex((p) => normalizeCrUriPath(p) === focusedNorm);
    if (idx >= 0) {
      return idx;
    }
  }
  if (selectedFilePath) {
    const selNorm = normalizeCrUriPath(selectedFilePath);
    const lastSlash = selNorm.lastIndexOf("/");
    if (lastSlash > "cloudreve://".length) {
      const parentNorm = selNorm.slice(0, lastSlash);
      const idx = columnPaths.findIndex((p) => normalizeCrUriPath(p) === parentNorm);
      if (idx >= 0) {
        return idx;
      }
    }
  }
  return columnPaths.length - 1;
};

export interface ColumnsNavContext {
  enabled: boolean;
  hasBlockingOverlay: boolean;
  contextMenuOpen?: boolean;
  activeElement?: EventTarget | null;
  columns: ColumnPaneData[];
  activeColIndex: number;
  activeFilePath?: string | null;
}

export const computeColumnsNavCursor = (
  e: ShortcutKeyEventLike,
  ctx: ColumnsNavContext,
): ColumnsNavResult | null => {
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
  if (ctx.columns.length === 0) {
    return null;
  }

  const colIndex = Math.max(0, Math.min(ctx.columns.length - 1, ctx.activeColIndex));
  const currentCol = ctx.columns[colIndex];
  const files = currentCol?.files ?? [];

  const key = e.key ?? "";
  const keyLower = key.toLowerCase();

  // Resolve current cursor inside active column
  const findCurrentIdx = (): number => {
    if (files.length === 0) return -1;
    if (ctx.activeFilePath) {
      const norm = normalizeCrUriPath(ctx.activeFilePath);
      const idx = files.findIndex((f) => normalizeCrUriPath(f.path) === norm);
      if (idx >= 0) return idx;
    }
    if (colIndex + 1 < ctx.columns.length) {
      const nextColNorm = normalizeCrUriPath(ctx.columns[colIndex + 1].path);
      const idx = files.findIndex((f) => normalizeCrUriPath(f.path) === nextColNorm);
      if (idx >= 0) return idx;
    }
    return -1;
  };

  if (key === "ArrowDown" || keyLower === "j") {
    if (files.length === 0) return null;
    const cur = findCurrentIdx();
    const nextIdx = cur < 0 ? 0 : Math.min(files.length - 1, cur + 1);
    return {
      type: "select_item",
      colIndex,
      columnPath: currentCol.path,
      file: files[nextIdx],
    };
  }

  if (key === "ArrowUp" || keyLower === "k") {
    if (files.length === 0) return null;
    const cur = findCurrentIdx();
    const nextIdx = cur < 0 ? files.length - 1 : Math.max(0, cur - 1);
    return {
      type: "select_item",
      colIndex,
      columnPath: currentCol.path,
      file: files[nextIdx],
    };
  }

  if (key === "ArrowRight" || keyLower === "l") {
    if (files.length === 0) return null;
    const cur = findCurrentIdx();
    const target = cur >= 0 ? files[cur] : files[0];
    if (!target || target.type !== FILE_TYPE_FOLDER) {
      return null;
    }
    const nextCol = ctx.columns[colIndex + 1];
    if (
      nextCol &&
      normalizeCrUriPath(nextCol.path) === normalizeCrUriPath(target.path) &&
      nextCol.files.length > 0
    ) {
      return {
        type: "select_item",
        colIndex: colIndex + 1,
        columnPath: nextCol.path,
        file: nextCol.files[0],
      };
    }
    return {
      type: "enter_folder",
      colIndex,
      folder: target,
      focusChildFirst: true,
    };
  }

  if (key === "ArrowLeft" || keyLower === "h") {
    if (colIndex <= 0) {
      return null;
    }
    const parentCol = ctx.columns[colIndex - 1];
    const currentNorm = normalizeCrUriPath(currentCol.path);
    const parentMatch =
      parentCol.files.find((f) => normalizeCrUriPath(f.path) === currentNorm) ?? parentCol.files[0] ?? null;
    return {
      type: "focus_parent",
      colIndex: colIndex - 1,
      columnPath: parentCol.path,
      file: parentMatch,
    };
  }

  if (key === "Enter") {
    if (files.length === 0) return null;
    const cur = findCurrentIdx();
    const target = cur >= 0 ? files[cur] : null;
    if (!target) return null;
    if (target.type === FILE_TYPE_FOLDER) {
      return {
        type: "enter_folder",
        colIndex,
        folder: target,
        focusChildFirst: true,
      };
    }
    return {
      type: "open_file",
      colIndex,
      file: target,
    };
  }

  return null;
};
