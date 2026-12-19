export type LifecycleRuleType = "trash_cleanup" | "expired_share_cleanup" | "storage_tier_migrate";

export interface LifecycleFilterDraft {
  older_than_days: string;
  path_prefix: string;
  extensions_text: string;
  min_size_mb: string;
  target_policy_id: string;
  include_exhausted_shares: boolean;
  batch_limit: string;
}

export interface LifecyclePolicyDraft {
  name: string;
  enabled: boolean;
  rule_type: LifecycleRuleType;
  schedule_cron: string;
  filter: LifecycleFilterDraft;
}

export const DEFAULT_LIFECYCLE_DRAFT: LifecyclePolicyDraft = {
  name: "",
  enabled: false,
  rule_type: "trash_cleanup",
  schedule_cron: "",
  filter: {
    older_than_days: "30",
    path_prefix: "",
    extensions_text: "",
    min_size_mb: "0",
    target_policy_id: "",
    include_exhausted_shares: true,
    batch_limit: "100",
  },
};

export function parseExtensionsInput(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of (raw ?? "").split(/[,\s]+/)) {
    const clean = part.trim().replace(/^\./, "").toLowerCase();
    if (!clean || clean.length > 24 || seen.has(clean)) continue;
    seen.add(clean);
    out.push(clean);
  }
  return out;
}

export function validateCronInput(raw: string): boolean {
  const trimmed = (raw ?? "").trim();
  if (!trimmed) return true;
  const fields = trimmed.split(/\s+/);
  if (fields.length !== 5) return false;
  return fields.every((f) => /^[0-9*,\-/]+$/.test(f));
}

export function validateLifecycleDraft(draft: LifecyclePolicyDraft): string | null {
  if (!draft.name.trim()) {
    return "name_required";
  }
  if (!validateCronInput(draft.schedule_cron)) {
    return "invalid_cron";
  }
  const days = Number(draft.filter.older_than_days || "0");
  if (!Number.isFinite(days) || days < 0 || days > 36500) {
    return "invalid_days";
  }
  const prefix = draft.filter.path_prefix.trim().replace(/\\/g, "/");
  if (prefix) {
    const norm = prefix.startsWith("/") ? prefix : `/${prefix}`;
    if (norm === "/vault" || norm.startsWith("/vault/") || norm.includes("..")) {
      return "protected_prefix";
    }
  }
  if (draft.rule_type === "storage_tier_migrate") {
    const pid = Number(draft.filter.target_policy_id);
    if (!Number.isInteger(pid) || pid <= 0) {
      return "target_policy_required";
    }
  }
  return null;
}

export function buildLifecyclePayload(draft: LifecyclePolicyDraft) {
  const days = Math.max(0, Math.round(Number(draft.filter.older_than_days || "0")));
  const minMb = Math.max(0, Number(draft.filter.min_size_mb || "0"));
  const batchLimit = Math.min(500, Math.max(1, Math.round(Number(draft.filter.batch_limit || "100"))));
  const extensions = parseExtensionsInput(draft.filter.extensions_text);
  const pathPrefix = draft.filter.path_prefix.trim();

  const filter: Record<string, unknown> = {
    older_than_days: days,
    batch_limit: batchLimit,
  };
  if (pathPrefix) {
    filter.path_prefix = pathPrefix.startsWith("/") ? pathPrefix : `/${pathPrefix}`;
  }
  if (extensions.length > 0) {
    filter.extensions = extensions;
  }
  if (minMb > 0) {
    filter.min_size_bytes = Math.round(minMb * 1024 * 1024);
  }
  if (draft.rule_type === "expired_share_cleanup") {
    filter.include_exhausted_shares = Boolean(draft.filter.include_exhausted_shares);
  }
  if (draft.rule_type === "storage_tier_migrate") {
    filter.target_policy_id = Number(draft.filter.target_policy_id);
  }

  return {
    name: draft.name.trim(),
    enabled: Boolean(draft.enabled),
    rule_type: draft.rule_type,
    schedule_cron: draft.schedule_cron.trim(),
    filter,
  };
}

export function formatLifecycleBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let value = bytes;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx++;
  }
  return idx === 0 ? `${Math.round(value)} B` : `${value.toFixed(value >= 100 ? 0 : 1)} ${units[idx]}`;
}

export function formatRuleFilterSummary(
  ruleType: LifecycleRuleType,
  filter: {
    older_than_days?: number;
    path_prefix?: string;
    extensions?: string[];
    min_size_bytes?: number;
    target_policy_id?: number;
    include_exhausted_shares?: boolean;
  },
  policyNames: Record<number, string> = {},
): string {
  const parts: string[] = [];
  if (filter.older_than_days && filter.older_than_days > 0) {
    parts.push(`> ${filter.older_than_days}d`);
  }
  if (ruleType === "expired_share_cleanup" && filter.include_exhausted_shares) {
    parts.push("exhausted");
  }
  if (filter.path_prefix) {
    parts.push(filter.path_prefix);
  }
  if (filter.extensions && filter.extensions.length > 0) {
    parts.push(filter.extensions.map((e) => `.${e}`).join(", "));
  }
  if (filter.min_size_bytes && filter.min_size_bytes > 0) {
    parts.push(`>= ${formatLifecycleBytes(filter.min_size_bytes)}`);
  }
  if (ruleType === "storage_tier_migrate" && filter.target_policy_id) {
    const label = policyNames[filter.target_policy_id] || `#${filter.target_policy_id}`;
    parts.push(`→ ${label}`);
  }
  return parts.join(" · ") || "All eligible items";
}
