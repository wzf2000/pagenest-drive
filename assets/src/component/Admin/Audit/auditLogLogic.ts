export const AUDIT_CATEGORIES = ["auth", "file", "share", "space", "admin", "security"] as const;
export const AUDIT_OUTCOMES = ["success", "denied", "error"] as const;

export type AuditOutcome = (typeof AUDIT_OUTCOMES)[number];

export interface AuditFilterState {
  q: string;
  category: string;
  action: string;
  outcome: string;
  from: string;
  to: string;
  page: number;
  page_size: number;
}

export type AuditDatePreset = "all" | "today" | "7d" | "30d";

export function normalizeAuditFilterParams(state: Partial<AuditFilterState>): Record<string, string | number> {
  const out: Record<string, string | number> = {};
  if (state.q?.trim()) out.q = state.q.trim();
  if (state.category?.trim()) out.category = state.category.trim();
  if (state.action?.trim()) out.action = state.action.trim();
  if (state.outcome?.trim()) out.outcome = state.outcome.trim();
  if (state.from?.trim()) out.from = state.from.trim();
  if (state.to?.trim()) out.to = state.to.trim();
  if (state.page && state.page > 0) out.page = state.page;
  if (state.page_size && state.page_size > 0) out.page_size = state.page_size;
  return out;
}

export function buildAuditExportQueryString(state: Partial<AuditFilterState>, format: "csv" | "json"): string {
  const qs = new URLSearchParams();
  qs.set("format", format === "json" ? "json" : "csv");
  const normalized = normalizeAuditFilterParams({ ...state, page: undefined, page_size: undefined });
  for (const key of ["q", "category", "action", "outcome", "from", "to"] as const) {
    const val = normalized[key];
    if (val !== undefined && val !== "") {
      qs.set(key, String(val));
    }
  }
  return `/api/ext/v1/admin/audit-logs/export?${qs.toString()}`;
}

export function getOutcomeColorToken(outcome: string): "success" | "warning" | "error" | "default" {
  switch (outcome) {
    case "success":
      return "success";
    case "denied":
      return "warning";
    case "error":
      return "error";
    default:
      return "default";
  }
}

export function formatYYYYMMDD(date: Date): string {
  const year = date.getUTCFullYear();
  const month = String(date.getUTCMonth() + 1).padStart(2, "0");
  const day = String(date.getUTCDate()).padStart(2, "0");
  return `${year}-${month}-${day}`;
}

export function computeDatePresetRange(preset: AuditDatePreset, now = new Date()): { from: string; to: string } {
  if (preset === "all") {
    return { from: "", to: "" };
  }
  const end = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate()));
  const start = new Date(end);
  if (preset === "7d") {
    start.setUTCDate(start.getUTCDate() - 6);
  } else if (preset === "30d") {
    start.setUTCDate(start.getUTCDate() - 29);
  }
  return {
    from: formatYYYYMMDD(start),
    to: formatYYYYMMDD(end),
  };
}
