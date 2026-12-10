export const WEBHOOK_EVENT_OPTIONS = [
  "upload.completed",
  "file_request.submitted",
  "share.downloaded",
  "quota.warning",
  "security.download_anomaly",
] as const;

export type WebhookEventName = (typeof WEBHOOK_EVENT_OPTIONS)[number];

export interface WebhookFormDraft {
  name: string;
  url: string;
  events: string[];
  max_retries: number;
}

export type WebhookFormValidation =
  | { ok: true }
  | {
      ok: false;
      field: "name" | "url" | "events" | "max_retries";
      code:
        | "name_required"
        | "url_required"
        | "url_invalid_protocol"
        | "url_internal_blocked"
        | "url_invalid"
        | "events_required"
        | "retries_out_of_range";
    };

function isPrivateOrLocalHostname(hostname: string): boolean {
  const host = hostname.replace(/^\[|\]$/g, "").toLowerCase();
  if (!host) return true;
  if (host === "localhost" || host.endsWith(".localhost") || host.endsWith(".local") || host.endsWith(".internal")) {
    return true;
  }
  if (host === "::1" || host === "::" || host.startsWith("fe80:") || host.startsWith("fc") || host.startsWith("fd")) {
    return true;
  }
  const m = host.match(/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/);
  if (!m) return false;
  const [a, b] = [Number(m[1]), Number(m[2])];
  if (a === 127 || a === 10 || a === 0) return true;
  if (a === 169 && b === 254) return true;
  if (a === 172 && b >= 16 && b <= 31) return true;
  if (a === 192 && b === 168) return true;
  if (a === 100 && b >= 64 && b <= 127) return true;
  return false;
}

export function validateWebhookForm(input: WebhookFormDraft): WebhookFormValidation {
  if (!input.name || !input.name.trim()) {
    return { ok: false, field: "name", code: "name_required" };
  }
  const rawURL = input.url?.trim() ?? "";
  if (!rawURL) {
    return { ok: false, field: "url", code: "url_required" };
  }
  let parsed: URL;
  try {
    parsed = new URL(rawURL);
  } catch {
    return { ok: false, field: "url", code: "url_invalid" };
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    return { ok: false, field: "url", code: "url_invalid_protocol" };
  }
  if (isPrivateOrLocalHostname(parsed.hostname)) {
    return { ok: false, field: "url", code: "url_internal_blocked" };
  }
  if (!input.events || input.events.length === 0) {
    return { ok: false, field: "events", code: "events_required" };
  }
  if (!Number.isInteger(input.max_retries) || input.max_retries < 0 || input.max_retries > 10) {
    return { ok: false, field: "max_retries", code: "retries_out_of_range" };
  }
  return { ok: true };
}
