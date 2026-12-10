import { AdminSessionQueryParams, RiskControlConfig, SessionDTO } from "../../../api/extSecurity.ts";

export const DEFAULT_RISK_CONTROL_CONFIG: RiskControlConfig = {
  hotlink_enabled: false,
  allow_empty_referer: true,
  referer_allowlist: [],
  referer_denylist: [],
  ua_denylist: [],
  bulk_download_enabled: false,
  bulk_window_seconds: 300,
  bulk_max_downloads: 50,
  bulk_max_bytes_mb: 2048,
  bulk_action: "alert_only",
  alert_cooldown_seconds: 600,
};

export interface AdminSessionFilterDraft {
  q: string;
  user_id: string;
  ip: string;
  include_revoked: boolean;
  page: number;
  page_size: number;
}

export type RiskControlValidationResult =
  | { ok: true }
  | {
      ok: false;
      field: "bulk_window_seconds" | "bulk_max_downloads" | "bulk_max_bytes_mb" | "alert_cooldown_seconds";
      code: "out_of_range";
    };

/**
 * Parses multiline or comma-separated domain / wildcard host patterns (e.g. `*.example.com`).
 */
export function parseDomainLines(text: string): string[] {
  const seen = new Set<string>();
  const result: string[] = [];
  for (const raw of text.split(/[\r\n,]+/)) {
    const cleaned = raw
      .trim()
      .replace(/^https?:\/\//i, "")
      .split("/")[0]
      .split("?")[0]
      .split("#")[0]
      .trim()
      .toLowerCase();
    if (!cleaned || seen.has(cleaned)) continue;
    seen.add(cleaned);
    result.push(cleaned);
  }
  return result;
}

/**
 * Parses multiline or comma-separated User-Agent substring patterns while preserving original casing.
 */
export function parsePatternLines(text: string): string[] {
  const seen = new Set<string>();
  const result: string[] = [];
  for (const raw of text.split(/[\r\n,]+/)) {
    const cleaned = raw.trim();
    if (!cleaned) continue;
    const key = cleaned.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    result.push(cleaned);
  }
  return result;
}

export function formatRuleLines(items?: string[]): string {
  return (items ?? []).join("\n");
}

export function validateRiskControlConfig(cfg: RiskControlConfig): RiskControlValidationResult {
  if (!Number.isFinite(cfg.bulk_window_seconds) || cfg.bulk_window_seconds < 10 || cfg.bulk_window_seconds > 86400) {
    return { ok: false, field: "bulk_window_seconds", code: "out_of_range" };
  }
  if (!Number.isFinite(cfg.bulk_max_downloads) || cfg.bulk_max_downloads < 1 || cfg.bulk_max_downloads > 100000) {
    return { ok: false, field: "bulk_max_downloads", code: "out_of_range" };
  }
  if (!Number.isFinite(cfg.bulk_max_bytes_mb) || cfg.bulk_max_bytes_mb < 1 || cfg.bulk_max_bytes_mb > 1048576) {
    return { ok: false, field: "bulk_max_bytes_mb", code: "out_of_range" };
  }
  if (
    !Number.isFinite(cfg.alert_cooldown_seconds) ||
    cfg.alert_cooldown_seconds < 0 ||
    cfg.alert_cooldown_seconds > 86400
  ) {
    return { ok: false, field: "alert_cooldown_seconds", code: "out_of_range" };
  }
  return { ok: true };
}

export function isSessionRevoked(session: Pick<SessionDTO, "revoked_at">): boolean {
  return Boolean(session.revoked_at && session.revoked_at > 0);
}

export type SessionBadgeColor = "primary" | "info" | "success" | "secondary" | "default";

export function getLoginMethodBadge(method?: string): { methodKey: string; color: SessionBadgeColor } {
  const normalized = (method ?? "").trim().toLowerCase();
  switch (normalized) {
    case "oidc":
      return { methodKey: "oidc", color: "info" };
    case "passkey":
      return { methodKey: "passkey", color: "success" };
    case "2fa":
      return { methodKey: "2fa", color: "secondary" };
    case "password":
      return { methodKey: "password", color: "primary" };
    default:
      return { methodKey: "unknown", color: "default" };
  }
}

export function sanitizeAdminSessionParams(draft: AdminSessionFilterDraft): AdminSessionQueryParams {
  const params: AdminSessionQueryParams = {
    page: Math.max(1, draft.page || 1),
    page_size: Math.min(100, Math.max(1, draft.page_size || 25)),
  };
  if (draft.q.trim()) params.q = draft.q.trim();
  if (draft.user_id.trim()) params.user_id = draft.user_id.trim();
  if (draft.ip.trim()) params.ip = draft.ip.trim();
  if (draft.include_revoked) params.include_revoked = true;
  return params;
}
