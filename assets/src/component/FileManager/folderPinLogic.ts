import { FOLDER_BANNER_PALETTE, FolderBannerColor, isVaultVirtualPath } from "./folderPresetLogic.ts";

export const FOLDER_PINNED_METADATA_KEY = "ext:pinned";
export const FOLDER_PINNED_METADATA_VALUE = "1";

export interface PinnableFolderLike {
  id?: string;
  type?: number;
  owned?: boolean;
  path?: string;
  placeholder?: boolean;
  metadata?: Record<string, string | undefined>;
}

export function isFolderPinned(folder: PinnableFolderLike | null | undefined): boolean {
  return Boolean(
    folder && folder.metadata && folder.metadata[FOLDER_PINNED_METADATA_KEY] === FOLDER_PINNED_METADATA_VALUE,
  );
}

export function patchMetadataWithPin(
  metadata: Record<string, string> | undefined,
  pinned: boolean,
): Record<string, string> {
  const next: Record<string, string> = { ...(metadata ?? {}) };
  if (pinned) {
    next[FOLDER_PINNED_METADATA_KEY] = FOLDER_PINNED_METADATA_VALUE;
  } else {
    delete next[FOLDER_PINNED_METADATA_KEY];
  }
  return next;
}

export function canPinFolder(folder: PinnableFolderLike | null | undefined): boolean {
  if (!folder || !folder.id || folder.placeholder || folder.owned === false) {
    return false;
  }
  if (folder.type !== 1) {
    return false;
  }
  if (!folder.path || !folder.path.startsWith("cloudreve://my")) {
    return false;
  }
  const rest = folder.path.slice("cloudreve://my".length).replace(/\/+$/, "");
  if (!rest || rest === "/") {
    return false;
  }
  if (isVaultVirtualPath(folder.path)) {
    return false;
  }
  if (folder.metadata && (folder.metadata["sys:restore_uri"] || folder.metadata["sys:shared_redirect"])) {
    return false;
  }
  return true;
}

export function getPinnedFolderAccent(
  item: { color?: string; banner_color?: string },
  mode: "light" | "dark",
  fallback: string,
): string {
  const custom = (item.color ?? "").trim();
  if (custom) {
    return custom;
  }
  const bc = (item.banner_color ?? "").trim().toLowerCase() as Exclude<FolderBannerColor, "">;
  if (bc && FOLDER_BANNER_PALETTE[bc]) {
    return mode === "dark" ? FOLDER_BANNER_PALETTE[bc].darkAccent : FOLDER_BANNER_PALETTE[bc].lightAccent;
  }
  return fallback;
}
