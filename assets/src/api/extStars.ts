import { defaultOpts, send } from "./request.ts";
import type { FileResponse } from "./explorer.ts";

export interface StarFilesPayload {
  file_id?: string;
  file_ids?: string[];
  uri?: string;
  uris?: string[];
}

export interface StarFilesResponse {
  updated: number;
  starred: boolean;
  file_ids: string[];
}

export interface StarredFileItemDTO extends FileResponse {
  virtual_path: string;
  parent_path: string;
  parent_uri: string;
}

export interface StarredFilesResponse {
  items: StarredFileItemDTO[];
  total: number;
  page: number;
  page_size: number;
}

export function sendStarFiles(payload: StarFilesPayload) {
  return send<StarFilesResponse>(
    "/api/ext/v1/files/star",
    {
      baseURL: "",
      method: "POST",
      data: payload,
    },
    defaultOpts,
  );
}

export function sendUnstarFiles(payload: StarFilesPayload) {
  return send<StarFilesResponse>(
    "/api/ext/v1/files/star",
    {
      baseURL: "",
      method: "DELETE",
      data: payload,
    },
    defaultOpts,
  );
}

export function sendListStarredFiles(params?: {
  page?: number;
  page_size?: number;
  sort?: "updated_at" | "created_at" | "name" | "size" | "starred_at";
  order?: "asc" | "desc";
}) {
  const query: Record<string, string | number> = {};
  if (params?.page) query.page = params.page;
  if (params?.page_size) query.page_size = params.page_size;
  if (params?.sort) query.sort = params.sort;
  if (params?.order) query.order = params.order;
  return send<StarredFilesResponse>(
    "/api/ext/v1/files/starred",
    {
      baseURL: "",
      method: "GET",
      params: query,
    },
    defaultOpts,
  );
}
