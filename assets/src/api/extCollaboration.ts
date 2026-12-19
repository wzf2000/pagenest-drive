import SessionManager from "../session";
import { defaultOpts, send } from "./request.ts";

function optionalCredentialOpts(extra?: Partial<typeof defaultOpts>) {
  const signedIn = SessionManager.currentLoginOrNull() !== null;
  return {
    ...defaultOpts,
    ...extra,
    noCredential: !signedIn,
  };
}

export interface FileCommentDTO {
  id: string;
  file_id: string;
  parent_id?: string;
  author_id?: string;
  author_name: string;
  guest_name?: string;
  is_guest: boolean;
  body: string;
  timestamp_sec?: number;
  anchor_x?: number;
  anchor_y?: number;
  resolved_at: number;
  resolved: boolean;
  resolved_by?: string;
  can_resolve: boolean;
  can_delete: boolean;
  created_at: string;
  updated_at: string;
  replies?: FileCommentDTO[];
}

export interface FileCommentsResponse {
  file_id: string;
  total_count: number;
  unresolved_count: number;
  can_comment: boolean;
  items: FileCommentDTO[];
  pagination?: {
    page: number;
    page_size: number;
    total: number;
  };
}

export interface CreateFileCommentInput {
  parent_id?: string;
  body: string;
  timestamp_sec?: number;
  anchor_x?: number;
  anchor_y?: number;
}

export type SpaceActivityAction =
  | "upload"
  | "edit"
  | "rename"
  | "move"
  | "delete"
  | "member_change"
  | "comment"
  | "folder_create"
  | "space_update";

export interface SpaceActivityDTO {
  id: string;
  space_id: string;
  actor_id?: string;
  actor_name: string;
  action: SpaceActivityAction | string;
  target_name: string;
  target_path: string;
  metadata?: Record<string, any>;
  created_at: string;
}

export interface SpaceActivitiesResponse {
  space_id: string;
  items: SpaceActivityDTO[];
  pagination?: {
    page: number;
    page_size: number;
    total_items: number;
  };
}

export interface PublicSharePickItemDTO {
  file_id: string;
  file_name: string;
  note?: string;
  guest_name?: string;
  updated_at: string;
}

export interface PublicShareReviewResponse {
  share_id: string;
  unlocked: boolean;
  allow_review_comments: boolean;
  allow_picks: boolean;
  comments: FileCommentDTO[];
  total_comments: number;
  pick_counts: Record<string, number>;
  my_picks: PublicSharePickItemDTO[];
}

export interface SharePickVoterDTO {
  guest_name: string;
  note?: string;
  updated_at: string;
}

export interface SharePickSummaryItemDTO {
  file_id: string;
  file_name: string;
  pick_count: number;
  voters: SharePickVoterDTO[];
}

export interface SharePicksSummaryResponse {
  share_id: string;
  share_name: string;
  total_picks: number;
  unique_guests: number;
  items: SharePickSummaryItemDTO[];
}

export function sendListFileComments(fileId: string, includeResolved = true, page = 1, pageSize = 50) {
  return send<FileCommentsResponse>(
    `/api/ext/v1/files/${encodeURIComponent(fileId)}/comments`,
    {
      baseURL: "",
      method: "GET",
      params: { include_resolved: includeResolved, page, page_size: pageSize },
    },
    {
      ...defaultOpts,
      bypassSnackbar: () => true,
    },
  );
}

export function sendCreateFileComment(fileId: string, input: CreateFileCommentInput) {
  return send<FileCommentDTO>(
    `/api/ext/v1/files/${encodeURIComponent(fileId)}/comments`,
    {
      baseURL: "",
      method: "POST",
      data: input,
    },
    defaultOpts,
  );
}

export function sendResolveFileComment(fileId: string, commentId: string, resolved: boolean) {
  return send<FileCommentDTO>(
    `/api/ext/v1/files/${encodeURIComponent(fileId)}/comments/${encodeURIComponent(commentId)}/resolve`,
    {
      baseURL: "",
      method: "PATCH",
      data: { resolved },
    },
    defaultOpts,
  );
}

export function sendDeleteFileComment(fileId: string, commentId: string) {
  return send<void>(
    `/api/ext/v1/files/${encodeURIComponent(fileId)}/comments/${encodeURIComponent(commentId)}`,
    {
      baseURL: "",
      method: "DELETE",
    },
    defaultOpts,
  );
}

export function sendListSpaceActivities(spaceId: string, action = "all", page = 1, pageSize = 30) {
  return send<SpaceActivitiesResponse>(
    `/api/ext/v1/spaces/${encodeURIComponent(spaceId)}/activities`,
    {
      baseURL: "",
      method: "GET",
      params: {
        ...(action && action !== "all" ? { action } : {}),
        page,
        page_size: pageSize,
      },
    },
    defaultOpts,
  );
}

export function sendGetPublicShareReview(shareId: string, password?: string, guestToken?: string) {
  return send<PublicShareReviewResponse>(
    `/api/ext/v1/shares/${encodeURIComponent(shareId)}/review`,
    {
      baseURL: "",
      method: "GET",
      params: {
        ...(password ? { password } : {}),
        ...(guestToken ? { guest_token: guestToken } : {}),
      },
      headers: guestToken ? { "X-Share-Guest-Token": guestToken } : undefined,
    },
    optionalCredentialOpts({ bypassSnackbar: () => true }),
  );
}

export function sendCreatePublicShareComment(
  shareId: string,
  payload: {
    password?: string;
    guest_token?: string;
    guest_name: string;
    file_id?: string;
    parent_id?: string;
    body: string;
    timestamp_sec?: number;
  },
) {
  return send<FileCommentDTO>(
    `/api/ext/v1/shares/${encodeURIComponent(shareId)}/comments`,
    {
      baseURL: "",
      method: "POST",
      data: payload,
      headers: payload.guest_token ? { "X-Share-Guest-Token": payload.guest_token } : undefined,
    },
    optionalCredentialOpts(),
  );
}

export function sendUpsertPublicSharePick(
  shareId: string,
  payload: {
    password?: string;
    guest_token?: string;
    guest_name?: string;
    file_id: string;
    note?: string;
  },
) {
  return send<{ pick: PublicSharePickItemDTO; pick_count: number }>(
    `/api/ext/v1/shares/${encodeURIComponent(shareId)}/picks`,
    {
      baseURL: "",
      method: "POST",
      data: payload,
      headers: payload.guest_token ? { "X-Share-Guest-Token": payload.guest_token } : undefined,
    },
    optionalCredentialOpts(),
  );
}

export function sendDeletePublicSharePick(
  shareId: string,
  payload: {
    password?: string;
    guest_token?: string;
    file_id: string;
  },
) {
  return send<{ file_id: string; pick_count: number }>(
    `/api/ext/v1/shares/${encodeURIComponent(shareId)}/picks`,
    {
      baseURL: "",
      method: "DELETE",
      params: {
        file_id: payload.file_id,
        ...(payload.password ? { password: payload.password } : {}),
        ...(payload.guest_token ? { guest_token: payload.guest_token } : {}),
      },
      headers: payload.guest_token ? { "X-Share-Guest-Token": payload.guest_token } : undefined,
    },
    optionalCredentialOpts(),
  );
}

export function sendGetSharePicksSummary(shareId: string) {
  return send<SharePicksSummaryResponse>(
    `/api/ext/v1/shares/${encodeURIComponent(shareId)}/picks/summary`,
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function buildSharePicksExportUrl(shareId: string, format: "txt" | "csv"): string {
  return `/api/ext/v1/shares/${encodeURIComponent(shareId)}/picks/summary?format=${format}`;
}
