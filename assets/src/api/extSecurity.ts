import { AuditLogDTO } from "./extAdminOps.ts";
import { PaginationResults } from "./extFileRequests.ts";
import { defaultOpts, send } from "./request.ts";

export interface SessionDTO {
  id: string;
  user_id?: string;
  user_numeric_id?: number;
  user_email?: string;
  user_nick?: string;
  ip: string;
  user_agent: string;
  device_label: string;
  login_method: string;
  created_at: number;
  last_seen_at: number;
  expires_at: number;
  revoked_at?: number;
  is_current: boolean;
}

export interface UserSessionListResponse {
  items: SessionDTO[];
  current_root_token_id?: string;
}

export interface AdminSessionListResponse {
  items: SessionDTO[];
  pagination?: PaginationResults;
}

export interface RevokeSessionResult {
  revoked: boolean;
  is_current: boolean;
}

export interface RevokeManySessionsResult {
  revoked_count: number;
}

export type RiskControlBulkAction = "alert_only" | "throttle";

export interface RiskControlConfig {
  hotlink_enabled: boolean;
  allow_empty_referer: boolean;
  referer_allowlist: string[];
  referer_denylist: string[];
  ua_denylist: string[];
  bulk_download_enabled: boolean;
  bulk_window_seconds: number;
  bulk_max_downloads: number;
  bulk_max_bytes_mb: number;
  bulk_action: RiskControlBulkAction;
  alert_cooldown_seconds: number;
}

export interface HotlinkDecision {
  allowed: boolean;
  matched_rule?: string;
  reason: string;
  referer_host?: string;
}

export interface AdminRiskControlResponse {
  config: RiskControlConfig;
  recent_events: AuditLogDTO[];
}

export interface TestRiskControlInput {
  referer: string;
  user_agent: string;
  site_host?: string;
  config?: RiskControlConfig;
}

export interface AdminSessionQueryParams {
  q?: string;
  user_id?: string;
  ip?: string;
  include_revoked?: boolean;
  page?: number;
  page_size?: number;
}

// User Session Management (Session-only; PATs are rejected on backend)
export function sendListMySessions() {
  return send<UserSessionListResponse>(
    "/api/ext/v1/sessions",
    { baseURL: "", method: "GET" },
    defaultOpts,
  );
}

export function sendRevokeMySession(id: string) {
  return send<RevokeSessionResult>(
    `/api/ext/v1/sessions/${encodeURIComponent(id)}`,
    { baseURL: "", method: "DELETE" },
    defaultOpts,
  );
}

export function sendRevokeOtherMySessions() {
  return send<RevokeManySessionsResult>(
    "/api/ext/v1/sessions/revoke-others",
    { baseURL: "", method: "POST" },
    defaultOpts,
  );
}

// Admin Session Governance
export function sendAdminListSessions(params: AdminSessionQueryParams = {}) {
  return send<AdminSessionListResponse>(
    "/api/ext/v1/admin/sessions",
    { baseURL: "", method: "GET", params },
    defaultOpts,
  );
}

export function sendAdminRevokeSession(id: string) {
  return send<RevokeSessionResult>(
    `/api/ext/v1/admin/sessions/${encodeURIComponent(id)}`,
    { baseURL: "", method: "DELETE" },
    defaultOpts,
  );
}

export function sendAdminRevokeUserSessions(uid: string | number) {
  return send<RevokeManySessionsResult>(
    `/api/ext/v1/admin/sessions/revoke-user/${encodeURIComponent(String(uid))}`,
    { baseURL: "", method: "POST" },
    defaultOpts,
  );
}

// Admin Anti-Hotlink & Bulk-Download Risk Control
export function sendAdminGetRiskControl() {
  return send<AdminRiskControlResponse>(
    "/api/ext/v1/admin/security/risk-control",
    { baseURL: "", method: "GET" },
    defaultOpts,
  );
}

export function sendAdminUpdateRiskControl(config: RiskControlConfig) {
  return send<RiskControlConfig>(
    "/api/ext/v1/admin/security/risk-control",
    { baseURL: "", method: "PUT", data: config },
    defaultOpts,
  );
}

export function sendAdminTestRiskControl(input: TestRiskControlInput) {
  return send<HotlinkDecision>(
    "/api/ext/v1/admin/security/risk-control/test",
    { baseURL: "", method: "POST", data: input },
    defaultOpts,
  );
}
