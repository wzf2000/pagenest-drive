import { defaultOpts, send } from "./request.ts";

export interface FolderPinPayload {
  file_id?: string;
  file_ids?: string[];
  uri?: string;
  uris?: string[];
}

export interface FolderPinActionResponse {
  updated: number;
  pinned: boolean;
  file_ids: string[];
}

export interface PinnedFolderDTO {
  id: string;
  name: string;
  virtual_path: string;
  file_uri: string;
  color?: string;
  banner_color?: string;
  icon?: string;
  pinned_at: string;
  updated_at: string;
  metadata?: Record<string, string>;
}

export interface PinnedFoldersResponse {
  items: PinnedFolderDTO[];
  total: number;
}

export function sendListPinnedFolders() {
  return send<PinnedFoldersResponse>(
    "/api/ext/v1/folders/pinned",
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function sendPinFolders(payload: FolderPinPayload) {
  return send<FolderPinActionResponse>(
    "/api/ext/v1/folders/pin",
    {
      baseURL: "",
      method: "POST",
      data: payload,
    },
    defaultOpts,
  );
}

export function sendUnpinFolders(payload: FolderPinPayload) {
  return send<FolderPinActionResponse>(
    "/api/ext/v1/folders/pin",
    {
      baseURL: "",
      method: "DELETE",
      data: payload,
    },
    defaultOpts,
  );
}
