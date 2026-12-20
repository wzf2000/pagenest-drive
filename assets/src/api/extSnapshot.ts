import { defaultOpts, getAccessToken, send } from "./request.ts";

export interface SnapshotFieldChangeDTO {
  field: string;
  before?: any;
  after?: any;
}

export interface SnapshotDiffItemDTO {
  key: string;
  label: string;
  change: "added" | "modified" | "removed";
  fields?: SnapshotFieldChangeDTO[];
}

export interface SnapshotModuleDiffDTO {
  module: string;
  added: number;
  modified: number;
  removed: number;
  unchanged: number;
  items: SnapshotDiffItemDTO[];
}

export interface SnapshotDiffSummaryDTO {
  added: number;
  modified: number;
  removed: number;
  unchanged: number;
}

export interface SnapshotDiffResponseDTO {
  baseline_exported_at?: string;
  baseline_schema_version?: string;
  baseline_app_version?: string;
  current_exported_at: string;
  current_schema_version: string;
  current_app_version: string;
  summary: SnapshotDiffSummaryDTO;
  modules: SnapshotModuleDiffDTO[];
}

export interface SnapshotTableStatDTO {
  table: string;
  count: number;
  available: boolean;
}

export interface SnapshotStoragePolicyStatDTO {
  id: number;
  name: string;
  type: string;
  max_size: number;
  entity_count: number;
  total_bytes: number;
}

export interface SnapshotHealthResponseDTO {
  status: "ok" | "degraded";
  dialect: string;
  db_version?: string;
  schema_version: string;
  expected_schema_version: string;
  schema_up_to_date: boolean;
  integrity_check: string;
  integrity_ok: boolean;
  go_version: string;
  app_version: string;
  checked_at: string;
  total_tracked_bytes: number;
  tables: SnapshotTableStatDTO[];
  storage_policies: SnapshotStoragePolicyStatDTO[];
}

export const SNAPSHOT_EXPORT_URL = "/api/ext/v1/admin/snapshot/export";

export function sendGetSnapshotHealth() {
  return send<SnapshotHealthResponseDTO>("/api/ext/v1/admin/snapshot/health", {
    baseURL: "",
    method: "GET",
  }, defaultOpts);
}

export function sendDiffConfigSnapshot(rawJson: string) {
  return send<SnapshotDiffResponseDTO>("/api/ext/v1/admin/snapshot/diff", {
    baseURL: "",
    method: "POST",
    headers: {
      "Content-Type": "application/json",
    },
    data: rawJson,
  }, defaultOpts);
}

export async function downloadAdminConfigSnapshot(): Promise<string> {
  const token = getAccessToken();
  const res = await fetch(SNAPSHOT_EXPORT_URL, {
    method: "GET",
    headers: token ? { Authorization: `Bearer ${token}` } : undefined,
    credentials: "include",
  });
  if (!res.ok) {
    throw new Error(`Snapshot export failed (${res.status})`);
  }
  const cd = res.headers.get("Content-Disposition") ?? "";
  const match = cd.match(/filename="?([^"]+)"?/i);
  const filename = match?.[1] || `pagenest-config-snapshot-${new Date().toISOString().slice(0, 10)}.json`;
  const blob = await res.blob();
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  URL.revokeObjectURL(url);
  return filename;
}
