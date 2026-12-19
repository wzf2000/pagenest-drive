import { defaultOpts, send } from "./request.ts";

export type LifecycleRuleType = "trash_cleanup" | "expired_share_cleanup" | "storage_tier_migrate";
export type LifecycleRunStatus = "running" | "completed" | "failed";

export interface LifecycleFilter {
  older_than_days?: number;
  path_prefix?: string;
  extensions?: string[];
  min_size_bytes?: number;
  target_policy_id?: number;
  include_exhausted_shares?: boolean;
  batch_limit?: number;
}

export interface LifecyclePolicyDTO {
  id: string;
  name: string;
  enabled: boolean;
  rule_type: LifecycleRuleType;
  schedule_cron: string;
  filter: LifecycleFilter;
  last_run_at: number;
  last_run_status: string;
  created_at: number;
  updated_at: number;
}

export interface LifecycleStatsDTO {
  total_policies: number;
  enabled_policies: number;
  total_runs: number;
  reclaimed_bytes: number;
  last_run_at: number;
}

export interface LifecyclePolicyListResponse {
  items: LifecyclePolicyDTO[];
  stats: LifecycleStatsDTO;
}

export interface UpsertLifecyclePolicyPayload {
  name: string;
  enabled: boolean;
  rule_type: LifecycleRuleType;
  schedule_cron?: string;
  filter: LifecycleFilter;
}

export interface LifecycleSampleItem {
  id: string;
  name: string;
  path?: string;
  size?: number;
  reason: string;
  policy_id?: number;
  action?: string;
}

export interface LifecycleRunSummary {
  samples: LifecycleSampleItem[];
  skipped_count: number;
  skipped_reasons?: Record<string, number>;
  errors?: string[];
  notes?: string;
}

export interface LifecycleRunDTO {
  id: string;
  policy_id: string;
  policy_name: string;
  rule_type: LifecycleRuleType;
  dry_run: boolean;
  status: LifecycleRunStatus;
  matched_count: number;
  affected_count: number;
  reclaimed_bytes: number;
  summary: LifecycleRunSummary;
  triggered_by: number;
  started_at: number;
  finished_at: number;
}

export interface LifecycleRunListResponse {
  items: LifecycleRunDTO[];
  pagination: {
    page: number;
    page_size: number;
    total_items: number;
  };
}

export function sendListLifecyclePolicies() {
  return send<LifecyclePolicyListResponse>(
    "/api/ext/v1/admin/lifecycle/policies",
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function sendCreateLifecyclePolicy(payload: UpsertLifecyclePolicyPayload) {
  return send<LifecyclePolicyDTO>(
    "/api/ext/v1/admin/lifecycle/policies",
    {
      baseURL: "",
      method: "POST",
      data: payload,
    },
    defaultOpts,
  );
}

export function sendUpdateLifecyclePolicy(id: string, payload: UpsertLifecyclePolicyPayload) {
  return send<LifecyclePolicyDTO>(
    `/api/ext/v1/admin/lifecycle/policies/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "PUT",
      data: payload,
    },
    defaultOpts,
  );
}

export function sendDeleteLifecyclePolicy(id: string) {
  return send<{ deleted: boolean }>(
    `/api/ext/v1/admin/lifecycle/policies/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "DELETE",
    },
    defaultOpts,
  );
}

export function sendDryRunLifecyclePolicy(id: string) {
  return send<LifecycleRunDTO>(
    `/api/ext/v1/admin/lifecycle/policies/${encodeURIComponent(id)}/dry-run`,
    {
      baseURL: "",
      method: "POST",
    },
    defaultOpts,
  );
}

export function sendRunLifecyclePolicy(id: string) {
  return send<LifecycleRunDTO>(
    `/api/ext/v1/admin/lifecycle/policies/${encodeURIComponent(id)}/run`,
    {
      baseURL: "",
      method: "POST",
    },
    defaultOpts,
  );
}

export function sendListLifecycleRuns(params?: { policy_id?: string; page?: number; page_size?: number }) {
  return send<LifecycleRunListResponse>(
    "/api/ext/v1/admin/lifecycle/runs",
    {
      baseURL: "",
      method: "GET",
      params,
    },
    defaultOpts,
  );
}
