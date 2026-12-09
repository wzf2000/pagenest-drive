import { defaultOpts, send } from "./request.ts";

export interface PaginationResults {
  page: number;
  page_size: number;
  total_items?: number;
  is_cursor?: boolean;
  next_token?: string;
}

export interface FileRequestDTO {
  id: string;
  token: string;
  url: string;
  title: string;
  description: string;
  folder_id: string;
  folder_name: string;
  folder_uri: string;
  has_password: boolean;
  expires_at?: string;
  max_file_size: number;
  max_files: number;
  allowed_exts: string[];
  group_by_submitter: boolean;
  status: "enabled" | "closed";
  submitted_count: number;
  expired: boolean;
  created_at: string;
  updated_at: string;
}

export interface FileRequestListResponse {
  items: FileRequestDTO[];
  pagination?: PaginationResults;
}

export interface FileRequestSubmissionDTO {
  id: string;
  file_name: string;
  file_size: number;
  submitter_name: string;
  submitter_note: string;
  submitter_ip?: string;
  target_subpath?: string;
  created_at: string;
}

export interface FileRequestSubmissionListResponse {
  items: FileRequestSubmissionDTO[];
  pagination?: PaginationResults;
}

export interface CreateFileRequestInput {
  uri: string;
  title: string;
  description?: string;
  password?: string;
  expires_at?: string | null;
  max_file_size?: number;
  max_files?: number;
  allowed_exts?: string[];
  group_by_submitter?: boolean;
  slug?: string;
}

export interface UpdateFileRequestInput {
  title?: string;
  description?: string;
  password?: string;
  clear_password?: boolean;
  expires_at?: string | null;
  clear_expires?: boolean;
  max_file_size?: number;
  max_files?: number;
  allowed_exts?: string[];
  group_by_submitter?: boolean;
  status?: "enabled" | "closed";
}

export interface PublicFileRequestInfo {
  token: string;
  title: string;
  description?: string;
  requires_password: boolean;
  unlocked: boolean;
  status: "enabled" | "closed";
  expired: boolean;
  limit_reached: boolean;
  accepting_uploads: boolean;
  expires_at?: string;
  max_file_size?: number;
  max_files?: number;
  submitted_count?: number;
  remaining_files?: number;
  allowed_exts?: string[];
  group_by_submitter?: boolean;
}

export interface CollectSubmissionReceipt {
  receipt_id: string;
  file_name: string;
  file_size: number;
  submitter_name?: string;
  submitter_note?: string;
  grouped: boolean;
  submitted_at: string;
}

export function sendListFileRequests(fileUri?: string, page = 1, pageSize = 20) {
  return send<FileRequestListResponse>(
    "/api/ext/v1/file-requests",
    {
      baseURL: "",
      method: "GET",
      params: {
        ...(fileUri ? { file_uri: fileUri } : {}),
        page,
        page_size: pageSize,
      },
    },
    defaultOpts,
  );
}

export function sendCreateFileRequest(req: CreateFileRequestInput) {
  return send<FileRequestDTO>(
    "/api/ext/v1/file-requests",
    {
      baseURL: "",
      method: "POST",
      data: req,
    },
    defaultOpts,
  );
}

export function sendGetFileRequest(id: string) {
  return send<FileRequestDTO>(
    `/api/ext/v1/file-requests/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function sendUpdateFileRequest(id: string, req: UpdateFileRequestInput) {
  return send<FileRequestDTO>(
    `/api/ext/v1/file-requests/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "PATCH",
      data: req,
    },
    defaultOpts,
  );
}

export function sendDeleteFileRequest(id: string) {
  return send<void>(
    `/api/ext/v1/file-requests/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "DELETE",
    },
    defaultOpts,
  );
}

export function sendListFileRequestSubmissions(id: string, page = 1, pageSize = 20) {
  return send<FileRequestSubmissionListResponse>(
    `/api/ext/v1/file-requests/${encodeURIComponent(id)}/submissions`,
    {
      baseURL: "",
      method: "GET",
      params: { page, page_size: pageSize },
    },
    defaultOpts,
  );
}

export function sendGetPublicCollect(token: string, unlockPassword?: string) {
  return send<PublicFileRequestInfo>(
    `/api/ext/v1/collect/${encodeURIComponent(token)}`,
    {
      baseURL: "",
      method: "GET",
      headers: unlockPassword ? { "X-Collect-Password": unlockPassword } : undefined,
    },
    {
      ...defaultOpts,
      noCredential: true,
      bypassSnackbar: () => true,
    },
  );
}

export function sendUnlockPublicCollect(token: string, password: string) {
  return send<PublicFileRequestInfo>(
    `/api/ext/v1/collect/${encodeURIComponent(token)}/unlock`,
    {
      baseURL: "",
      method: "POST",
      data: { password },
    },
    {
      ...defaultOpts,
      noCredential: true,
    },
  );
}

export function sendUploadPublicCollect(
  token: string,
  formData: FormData,
  unlockPassword?: string,
  onProgress?: (loaded: number, total?: number) => void,
) {
  return send<CollectSubmissionReceipt>(
    `/api/ext/v1/collect/${encodeURIComponent(token)}/upload`,
    {
      baseURL: "",
      method: "POST",
      data: formData,
      headers: unlockPassword ? { "X-Collect-Password": unlockPassword } : undefined,
      onUploadProgress: onProgress
        ? (evt) => {
            onProgress(evt.loaded, evt.total);
          }
        : undefined,
    },
    {
      ...defaultOpts,
      noCredential: true,
      bypassSnackbar: () => true,
    },
  );
}
