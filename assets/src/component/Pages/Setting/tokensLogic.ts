export interface ScopeMeta {
  key: string;
  group: string;
  description: string;
}

export interface TokenStatusSource {
  revoked_at?: string | null;
  expires_at?: string | null;
}

export type TokenLifecycleStatus = "active" | "revoked" | "expired";

export interface ExpiryPreset {
  days: number;
  labelKey: string;
}

export const PAT_EXPIRY_PRESETS: ExpiryPreset[] = [
  { days: 7, labelKey: "setting.patExpiry7d" },
  { days: 30, labelKey: "setting.patExpiry30d" },
  { days: 90, labelKey: "setting.patExpiry90d" },
  { days: 365, labelKey: "setting.patExpiry365d" },
  { days: 0, labelKey: "setting.patExpiryNever" },
];

export const DEFAULT_PAT_SCOPES: ScopeMeta[] = [
  { key: "files:read", group: "files", description: "List directories, read metadata, and download files" },
  { key: "files:write", group: "files", description: "Create folders, upload files, and overwrite existing files" },
  { key: "files:delete", group: "files", description: "Delete files and folders" },
  { key: "shares:read", group: "shares", description: "Read share delivery settings and share analytics" },
  { key: "shares:write", group: "shares", description: "Create and update share links" },
  { key: "spaces:read", group: "spaces", description: "Browse shared spaces and download shared space files" },
  { key: "spaces:write", group: "spaces", description: "Create folders, upload, rename, and delete files in shared spaces" },
  { key: "search:read", group: "search", description: "Run full-text and metadata file search" },
  { key: "requests:write", group: "requests", description: "Create and manage file collection requests" },
];

export const PAT_SCOPE_GROUP_ORDER = ["files", "shares", "spaces", "search", "requests"];

/**
 * Normalizes a directory boundary path using POSIX semantics so traversal segments (`..`),
 * backslashes, and duplicate slashes collapse deterministically under `/`.
 */
export function normalizePatPathPrefix(raw: string): string {
  const replaced = (raw ?? "").trim().replace(/\\/g, "/");
  if (!replaced || replaced === "/") {
    return "/";
  }
  const parts = replaced.split("/");
  const stack: string[] = [];
  for (const part of parts) {
    if (!part || part === ".") {
      continue;
    }
    if (part === "..") {
      if (stack.length > 0) {
        stack.pop();
      }
      continue;
    }
    stack.push(part);
  }
  return stack.length === 0 ? "/" : `/${stack.join("/")}`;
}

export function validateCreatePatForm(input: {
  name: string;
  scopes: string[];
  pathPrefix: string;
}): string | null {
  const name = (input.name ?? "").trim();
  if (!name) {
    return "setting.patNameRequired";
  }
  if (name.length > 128) {
    return "setting.patNameTooLong";
  }
  if (!Array.isArray(input.scopes) || input.scopes.length === 0) {
    return "setting.patScopeRequired";
  }
  const normalizedPath = normalizePatPathPrefix(input.pathPrefix);
  if (normalizedPath.length > 512 || /[\u0000-\u001f\u007f]/.test(input.pathPrefix ?? "")) {
    return "setting.patPathInvalid";
  }
  return null;
}

export function groupPatScopes(scopes: ScopeMeta[]): Array<{ group: string; items: ScopeMeta[] }> {
  const source = scopes.length > 0 ? scopes : DEFAULT_PAT_SCOPES;
  const byGroup = new Map<string, ScopeMeta[]>();
  for (const item of source) {
    const existing = byGroup.get(item.group) ?? [];
    existing.push(item);
    byGroup.set(item.group, existing);
  }
  const orderedGroups = [...PAT_SCOPE_GROUP_ORDER];
  for (const g of byGroup.keys()) {
    if (!orderedGroups.includes(g)) {
      orderedGroups.push(g);
    }
  }
  return orderedGroups
    .map((group) => ({ group, items: byGroup.get(group) ?? [] }))
    .filter((entry) => entry.items.length > 0);
}

export function computePatStatus(token: TokenStatusSource, nowMs: number = Date.now()): TokenLifecycleStatus {
  if (token.revoked_at) {
    return "revoked";
  }
  if (token.expires_at) {
    const expMs = Date.parse(token.expires_at);
    if (!Number.isNaN(expMs) && expMs <= nowMs) {
      return "expired";
    }
  }
  return "active";
}

export function buildCliLoginCommand(siteOrigin: string, plainToken: string): string {
  const cleanOrigin = (siteOrigin ?? "").trim().replace(/\/+$/, "") || "https://pan.example.com";
  const cleanToken = (plainToken ?? "").trim();
  return `pagenest-cli login --url ${cleanOrigin} --token ${cleanToken}`;
}
