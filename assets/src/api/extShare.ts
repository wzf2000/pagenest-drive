import { defaultOpts, send, ThunkResponse } from "./request";

export interface ExtShareAccess {
  enabled: boolean;
  user_ids: string[];
}

export interface ExtShareRecipient {
  id: string;
  nickname: string;
}

export interface SavedShareShortcut {
  id: string;
  path: string;
  shared_path: string;
  name: string;
  type: "file" | "folder";
  created: boolean;
}

export const EXT_SHARE_SHORTCUT_METADATA = "sys:ext_share_shortcut";
export interface ExtShareCapabilities {
  restricted_shares: boolean;
  saved_share_shortcuts: boolean;
}

const unavailable: ExtShareCapabilities = { restricted_shares: false, saved_share_shortcuts: false };
let capabilities: Promise<ExtShareCapabilities> | undefined;
let expiresAt = 0;

// Build capabilities are public, same-origin and independent of the current
// account. Never infer entitlement from an official Pro flag or a truthy value.
export function getExtShareCapabilities(): Promise<ExtShareCapabilities> {
  if (capabilities && Date.now() < expiresAt) return capabilities;
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 5000);
  expiresAt = Date.now() + 60000;
  capabilities = fetch("/api/ext/v1/build", {
    cache: "no-store",
    credentials: "same-origin",
    redirect: "error",
    signal: controller.signal,
    headers: { Accept: "application/json" },
  })
    .then(async (response) => (response.ok ? response.json() : undefined))
    .then((build) => ({
      restricted_shares: build?.capabilities?.restricted_shares === true,
      saved_share_shortcuts: build?.capabilities?.saved_share_shortcuts === true,
    }))
    .catch(() => {
      expiresAt = 0;
      return { ...unavailable };
    })
    .finally(() => clearTimeout(timeout));
  return capabilities;
}

export function findExtShareRecipient(request: { uri: string; email: string }): ThunkResponse<ExtShareRecipient> {
  return async (dispatch) =>
    dispatch(
      send<ExtShareRecipient>(
        "/api/ext/v1/share/recipient",
        { baseURL: "", method: "POST", data: request },
        defaultOpts,
      ),
    );
}

export function saveExtShareShortcut(request: { uri: string }): ThunkResponse<SavedShareShortcut> {
  return async (dispatch) =>
    dispatch(
      send<SavedShareShortcut>(
        "/api/ext/v1/share/shortcut",
        { baseURL: "", method: "POST", data: request },
        defaultOpts,
      ),
    );
}
