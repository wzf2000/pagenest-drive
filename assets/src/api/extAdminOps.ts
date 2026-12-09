import { PaginationResults } from "./extFileRequests.ts";
import { defaultOpts, getAccessToken, send } from "./request.ts";
import { LoginResponse } from "./user.ts";

export type OIDCProviderType = "oidc" | "github" | "authentik" | "authelia" | "keycloak";

export interface PublicOIDCProviderDTO {
  slug: string;
  name: string;
  provider_type: OIDCProviderType;
  icon?: string;
}

export interface AdminOIDCProviderDTO {
  id: string;
  slug: string;
  name: string;
  provider_type: OIDCProviderType;
  enabled: boolean;
  issuer_url?: string;
  auth_url?: string;
  token_url?: string;
  userinfo_url?: string;
  jwks_url?: string;
  client_id: string;
  has_secret: boolean;
  secret_preview?: string;
  scopes: string;
  auto_register: boolean;
  allow_link_by_email: boolean;
  default_group_id?: number;
  group_claim: string;
  group_mapping?: Record<string, number>;
  icon?: string;
  sort_order: number;
  created_at: string;
  updated_at: string;
}

export interface CreateOIDCProviderInput {
  slug: string;
  name: string;
  provider_type: OIDCProviderType;
  enabled?: boolean;
  issuer_url?: string;
  auth_url?: string;
  token_url?: string;
  userinfo_url?: string;
  jwks_url?: string;
  client_id: string;
  client_secret?: string;
  scopes?: string;
  auto_register?: boolean;
  allow_link_by_email?: boolean;
  default_group_id?: number | null;
  group_claim?: string;
  group_mapping?: Record<string, number>;
  icon?: string;
  sort_order?: number;
}

export interface UpdateOIDCProviderInput extends Partial<CreateOIDCProviderInput> {
  clear_default_group?: boolean;
}

export interface DiscoverOIDCResponse {
  issuer: string;
  authorization_endpoint: string;
  token_endpoint: string;
  userinfo_endpoint?: string;
  jwks_uri?: string;
  scopes_supported?: string[];
}

export interface OIDCExchangeResponse extends LoginResponse {
  redirect: string;
}

export interface AuditLogDTO {
  id: string;
  actor_user_id?: number;
  actor_email?: string;
  action: string;
  category: string;
  target_type?: string;
  target_id?: string;
  target_name?: string;
  outcome: "success" | "denied" | "error";
  ip_address?: string;
  user_agent?: string;
  correlation_id?: string;
  details?: Record<string, any>;
  created_at: string;
}

export interface AuditLogFilterQuery {
  q?: string;
  category?: string;
  action?: string;
  outcome?: string;
  actor_user_id?: number;
  from?: string;
  to?: string;
  page?: number;
  page_size?: number;
}

export interface AuditLogListResponse {
  items: AuditLogDTO[];
  pagination?: PaginationResults;
}

export interface StorageScrubMissingItem {
  entity_id: number;
  policy_id: number;
  source: string;
  size: number;
}

export interface StorageScrubOrphanItem {
  policy_id: number;
  relative_path: string;
  full_path: string;
  size: number;
  modified_at: string;
}

export interface StorageScrubDriftItem {
  entity_id: number;
  policy_id: number;
  source: string;
  recorded_ref_count: number;
  actual_link_count: number;
}

export interface StorageScrubRepairedItem {
  kind: string;
  target: string;
  detail: string;
}

export interface StorageScrubSummary {
  missing_physical?: StorageScrubMissingItem[];
  orphans?: StorageScrubOrphanItem[];
  refcount_drifts?: StorageScrubDriftItem[];
  repaired?: StorageScrubRepairedItem[];
  warnings?: string[];
  errors?: string[];
  truncated?: boolean;
}

export interface ScrubRunDTO {
  id: string;
  policy_id?: number;
  mode: "dry_run" | "repair";
  status: "running" | "completed" | "failed";
  triggered_by?: number;
  scanned_entities: number;
  scanned_files_on_disk: number;
  missing_physical_count: number;
  orphan_file_count: number;
  orphan_bytes: number;
  refcount_drift_count: number;
  repaired_count: number;
  summary?: StorageScrubSummary;
  started_at: string;
  finished_at?: string;
  created_at: string;
}

export interface ScrubRunListResponse {
  items: ScrubRunDTO[];
  pagination?: PaginationResults;
}

export interface TriggerScrubInput {
  policy_id?: number;
  mode: "dry_run" | "repair";
  fix_refcounts?: boolean;
  quarantine_orphans?: boolean;
  delete_orphans?: boolean;
}

export interface StoragePolicyMetric {
  policy_id: number;
  policy_name: string;
  policy_type: string;
  entity_count: number;
  used_bytes: number;
}

export interface CacheL1Metrics {
  enabled: boolean;
  coherent: boolean;
  entries: number;
  max_entries: number;
  hits: number;
  misses: number;
  bypassed: number;
  evictions: number;
  invalidations: number;
  hit_ratio: number;
}

export interface ObservabilityQueueDTO {
  name: string;
  default_lane: string;
  worker_count: number;
  busy_workers: number;
  pending_tasks: number;
  ready_tasks: number;
  suspending_tasks: number;
  submitted_tasks: number;
  success_tasks: number;
  failure_tasks: number;
  dead_letter_tasks: number;
  lanes?: Record<
    string,
    {
      pending: number;
      submitted: number;
      completed: number;
      failed: number;
    }
  >;
}

export interface ObservabilitySummaryDTO {
  version: string;
  commit: string;
  uptime_seconds: number;
  goroutines: number;
  mem_alloc_bytes: number;
  users_total: number;
  files_total: number;
  entities_total: number;
  shares_total: number;
  audit_logs_total: number;
  storage_policies: StoragePolicyMetric[];
  cache_l1?: CacheL1Metrics;
  queues: ObservabilityQueueDTO[];
  tasks_by_status: Record<string, number>;
  dead_letter_total: number;
  webhook_deliveries: Record<string, number>;
  metrics_token_configured: boolean;
  metrics_token_preview?: string;
  metrics_endpoint: string;
}

export interface MetricsTokenResult {
  configured: boolean;
  token?: string;
  preview?: string;
}

export interface DeadLetterTaskDTO {
  id: string;
  raw_id: number;
  type: string;
  status: string;
  error?: string;
  error_history?: string[];
  retry_count: number;
  user_id?: number;
  user_email?: string;
  correlation_id?: string;
  created_at: string;
  updated_at: string;
}

export interface DeadLetterListResponse {
  items: DeadLetterTaskDTO[];
  pagination?: PaginationResults;
}

export interface RetryDeadLettersBatchResponse {
  retried: string[];
  failed?: Array<{ id: string; error: string }>;
}

// Public OIDC endpoints
export function sendListPublicOIDCProviders() {
  return send<PublicOIDCProviderDTO[]>(
    "/api/ext/v1/auth/oidc/providers",
    { baseURL: "", method: "GET" },
    { ...defaultOpts, noCredential: true, bypassSnackbar: () => true },
  );
}

export function buildOIDCStartURL(slug: string, redirect?: string): string {
  const params = new URLSearchParams();
  if (redirect && redirect.startsWith("/") && !redirect.startsWith("//")) {
    params.set("redirect", redirect);
  }
  const qs = params.toString();
  return `/api/ext/v1/auth/oidc/${encodeURIComponent(slug)}/start${qs ? `?${qs}` : ""}`;
}

export function sendExchangeOIDCCode(code: string) {
  return send<OIDCExchangeResponse>(
    "/api/ext/v1/auth/oidc/exchange",
    { baseURL: "", method: "POST", data: { code } },
    { ...defaultOpts, noCredential: true },
  );
}

// Admin OIDC management
export function sendListAdminOIDCProviders() {
  return send<AdminOIDCProviderDTO[]>(
    "/api/ext/v1/admin/oidc/providers",
    { baseURL: "", method: "GET" },
    defaultOpts,
  );
}

export function sendCreateOIDCProvider(req: CreateOIDCProviderInput) {
  return send<AdminOIDCProviderDTO>(
    "/api/ext/v1/admin/oidc/providers",
    { baseURL: "", method: "POST", data: req },
    defaultOpts,
  );
}

export function sendUpdateOIDCProvider(id: string, req: UpdateOIDCProviderInput) {
  return send<AdminOIDCProviderDTO>(
    `/api/ext/v1/admin/oidc/providers/${encodeURIComponent(id)}`,
    { baseURL: "", method: "PATCH", data: req },
    defaultOpts,
  );
}

export function sendDeleteOIDCProvider(id: string) {
  return send<void>(
    `/api/ext/v1/admin/oidc/providers/${encodeURIComponent(id)}`,
    { baseURL: "", method: "DELETE" },
    defaultOpts,
  );
}

export function sendDiscoverOIDCProvider(issuerUrl: string) {
  return send<DiscoverOIDCResponse>(
    "/api/ext/v1/admin/oidc/discover",
    { baseURL: "", method: "POST", data: { issuer_url: issuerUrl } },
    defaultOpts,
  );
}

// Admin Audit Logs
export function sendListAuditLogs(filter: AuditLogFilterQuery) {
  const params: Record<string, any> = {};
  if (filter.q) params.q = filter.q;
  if (filter.category) params.category = filter.category;
  if (filter.action) params.action = filter.action;
  if (filter.outcome) params.outcome = filter.outcome;
  if (filter.actor_user_id) params.actor_user_id = filter.actor_user_id;
  if (filter.from) params.from = filter.from;
  if (filter.to) params.to = filter.to;
  if (filter.page) params.page = filter.page;
  if (filter.page_size) params.page_size = filter.page_size;

  return send<AuditLogListResponse>(
    "/api/ext/v1/admin/audit-logs",
    { baseURL: "", method: "GET", params },
    defaultOpts,
  );
}

export function buildAuditExportPath(filter: AuditLogFilterQuery, format: "csv" | "json"): string {
  const qs = new URLSearchParams();
  qs.set("format", format);
  if (filter.q) qs.set("q", filter.q);
  if (filter.category) qs.set("category", filter.category);
  if (filter.action) qs.set("action", filter.action);
  if (filter.outcome) qs.set("outcome", filter.outcome);
  if (filter.actor_user_id) qs.set("actor_user_id", String(filter.actor_user_id));
  if (filter.from) qs.set("from", filter.from);
  if (filter.to) qs.set("to", filter.to);
  return `/api/ext/v1/admin/audit-logs/export?${qs.toString()}`;
}

export function downloadAuditExport(filter: AuditLogFilterQuery, format: "csv" | "json") {
  return async (dispatch: any) => {
    const authToken = await dispatch(getAccessToken());
    const url = buildAuditExportPath(filter, format);
    const resp = await fetch(url, {
      method: "GET",
      headers: authToken ? { Authorization: authToken } : undefined,
    });
    if (!resp.ok) {
      throw new Error(`Export failed (${resp.status})`);
    }
    const blob = await resp.blob();
    const objURL = URL.createObjectURL(blob);
    try {
      const a = document.createElement("a");
      a.href = objURL;
      a.download = format === "json" ? "audit-logs.json" : "audit-logs.csv";
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
    } finally {
      URL.revokeObjectURL(objURL);
    }
  };
}

// Admin Storage Scrub
export function sendTriggerScrub(req: TriggerScrubInput) {
  return send<ScrubRunDTO>(
    "/api/ext/v1/admin/storage/scrub",
    { baseURL: "", method: "POST", data: req },
    defaultOpts,
  );
}

export function sendListScrubRuns(page = 1, pageSize = 15) {
  return send<ScrubRunListResponse>(
    "/api/ext/v1/admin/storage/scrub/runs",
    { baseURL: "", method: "GET", params: { page, page_size: pageSize } },
    defaultOpts,
  );
}

export function sendGetScrubRun(id: string) {
  return send<ScrubRunDTO>(
    `/api/ext/v1/admin/storage/scrub/runs/${encodeURIComponent(id)}`,
    { baseURL: "", method: "GET" },
    defaultOpts,
  );
}

// Admin Observability & Dead-Letter Queue
export function sendGetObservabilitySummary() {
  return send<ObservabilitySummaryDTO>(
    "/api/ext/v1/admin/observability/summary",
    { baseURL: "", method: "GET" },
    defaultOpts,
  );
}

export function sendRotateMetricsToken(action: "rotate" | "revoke") {
  return send<MetricsTokenResult>(
    "/api/ext/v1/admin/observability/metrics-token",
    { baseURL: "", method: "POST", data: { action } },
    defaultOpts,
  );
}

export function fetchRawMetricsText() {
  return async (dispatch: any): Promise<string> => {
    const authToken = await dispatch(getAccessToken());
    const resp = await fetch("/api/ext/v1/admin/metrics", {
      method: "GET",
      headers: authToken ? { Authorization: authToken } : undefined,
    });
    if (!resp.ok) {
      throw new Error(`Failed to fetch /metrics (${resp.status})`);
    }
    return await resp.text();
  };
}

export function sendListDeadLetters(page = 1, pageSize = 20, taskType = "", status = "") {
  const params: Record<string, any> = { page, page_size: pageSize };
  if (taskType) params.type = taskType;
  if (status) params.status = status;
  return send<DeadLetterListResponse>(
    "/api/ext/v1/admin/observability/dead-letters",
    { baseURL: "", method: "GET", params },
    defaultOpts,
  );
}

export function sendRetryDeadLetter(id: string) {
  return send<DeadLetterTaskDTO>(
    `/api/ext/v1/admin/observability/dead-letters/${encodeURIComponent(id)}/retry`,
    { baseURL: "", method: "POST" },
    defaultOpts,
  );
}

export function sendRetryDeadLettersBatch(ids: string[]) {
  return send<RetryDeadLettersBatchResponse>(
    "/api/ext/v1/admin/observability/dead-letters/retry-batch",
    { baseURL: "", method: "POST", data: { ids } },
    defaultOpts,
  );
}

export function sendDeleteDeadLetter(id: string) {
  return send<void>(
    `/api/ext/v1/admin/observability/dead-letters/${encodeURIComponent(id)}`,
    { baseURL: "", method: "DELETE" },
    defaultOpts,
  );
}
