import { defaultOpts, send } from "./request.ts";

export type SpaceRole = "viewer" | "editor" | "manager";

export interface SpaceDTO {
  id: string;
  name: string;
  slug: string;
  description: string;
  icon: string;
  color: string;
  storage_quota: number;
  used_bytes: number;
  file_count: number;
  member_count: number;
  role: SpaceRole;
  archived: boolean;
  creator_id?: string;
  creator_nick?: string;
  created_at: string;
  updated_at: string;
}

export interface SpaceMemberDTO {
  user_id: string;
  email: string;
  nick: string;
  role: SpaceRole;
  created_at: string;
}

export interface SpaceBreadcrumb {
  name: string;
  path: string;
}

export interface SpaceFileDTO {
  id: string;
  name: string;
  type: "file" | "folder";
  size: number;
  path: string;
  deduplicated?: boolean;
  created_at: string;
  updated_at: string;
}

export interface SpaceFilesResponse {
  space: SpaceDTO;
  path: string;
  breadcrumbs: SpaceBreadcrumb[];
  items: SpaceFileDTO[];
}

export interface CreateSpaceInput {
  name: string;
  slug?: string;
  description?: string;
  icon?: string;
  color?: string;
  storage_quota?: number;
}

export interface UpdateSpaceInput {
  name?: string;
  description?: string;
  icon?: string;
  color?: string;
  storage_quota?: number;
  archived?: boolean;
}

export function sendListSpaces() {
  return send<SpaceDTO[]>(
    "/api/ext/v1/spaces",
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function sendCreateSpace(input: CreateSpaceInput) {
  return send<SpaceDTO>(
    "/api/ext/v1/spaces",
    {
      baseURL: "",
      method: "POST",
      data: input,
    },
    defaultOpts,
  );
}

export function sendGetSpace(spaceId: string) {
  return send<SpaceDTO>(
    `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}`,
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function sendUpdateSpace(spaceId: string, input: UpdateSpaceInput) {
  return send<SpaceDTO>(
    `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}`,
    {
      baseURL: "",
      method: "PATCH",
      data: input,
    },
    defaultOpts,
  );
}

export function sendDeleteSpace(spaceId: string) {
  return send<void>(
    `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}`,
    {
      baseURL: "",
      method: "DELETE",
    },
    defaultOpts,
  );
}

export function sendListSpaceMembers(spaceId: string) {
  return send<SpaceMemberDTO[]>(
    `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}/members`,
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function sendAddSpaceMember(spaceId: string, email: string, role: SpaceRole) {
  return send<SpaceMemberDTO>(
    `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}/members`,
    {
      baseURL: "",
      method: "POST",
      data: { email, role },
    },
    defaultOpts,
  );
}

export function sendUpdateSpaceMemberRole(spaceId: string, userId: string, role: SpaceRole) {
  return send<SpaceMemberDTO>(
    `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}/members/${encodeURIComponent(userId)}`,
    {
      baseURL: "",
      method: "PATCH",
      data: { role },
    },
    defaultOpts,
  );
}

export function sendRemoveSpaceMember(spaceId: string, userId: string) {
  return send<void>(
    `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}/members/${encodeURIComponent(userId)}`,
    {
      baseURL: "",
      method: "DELETE",
    },
    defaultOpts,
  );
}

export function sendListSpaceFiles(spaceId: string, path = "/") {
  return send<SpaceFilesResponse>(
    `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}/files`,
    {
      baseURL: "",
      method: "GET",
      params: { path },
    },
    defaultOpts,
  );
}

export function sendCreateSpaceFolder(spaceId: string, path: string, name: string) {
  return send<SpaceFileDTO>(
    `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}/folders`,
    {
      baseURL: "",
      method: "POST",
      data: { path, name },
    },
    defaultOpts,
  );
}

export function sendUploadSpaceFile(
  spaceId: string,
  path: string,
  file: File,
  onProgress?: (loaded: number, total?: number) => void,
) {
  const formData = new FormData();
  formData.append("path", path || "/");
  formData.append("file", file);
  return send<SpaceFileDTO>(
    `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}/upload`,
    {
      baseURL: "",
      method: "POST",
      data: formData,
      onUploadProgress: onProgress
        ? (evt) => {
            onProgress(evt.loaded, evt.total);
          }
        : undefined,
    },
    defaultOpts,
  );
}

export function buildSpaceDownloadUrl(spaceId: string, fileId: string, inline = false): string {
  const base = `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}/download/${encodeURIComponent(fileId)}`;
  return inline ? `${base}?inline=1` : base;
}

export function sendRenameSpaceFile(spaceId: string, fileId: string, newName: string) {
  return send<SpaceFileDTO>(
    `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}/files/${encodeURIComponent(fileId)}`,
    {
      baseURL: "",
      method: "PATCH",
      data: { new_name: newName },
    },
    defaultOpts,
  );
}

export function sendDeleteSpaceFile(spaceId: string, fileId: string) {
  return send<void>(
    `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}/files/${encodeURIComponent(fileId)}`,
    {
      baseURL: "",
      method: "DELETE",
    },
    defaultOpts,
  );
}
