export type OIDCProviderType = "oidc" | "github" | "authentik" | "authelia" | "keycloak";

export interface GroupMappingRow {
  claim: string;
  groupId: number | "";
}

export interface OIDCPresetTemplate {
  provider_type: OIDCProviderType;
  slug: string;
  name: string;
  icon: string;
  scopes: string;
  group_claim: string;
  supports_discovery: boolean;
  issuer_placeholder: string;
}

export const OIDC_PRESETS: Record<OIDCProviderType, OIDCPresetTemplate> = {
  authentik: {
    provider_type: "authentik",
    slug: "authentik",
    name: "Authentik",
    icon: "authentik",
    scopes: "openid profile email groups",
    group_claim: "groups",
    supports_discovery: true,
    issuer_placeholder: "https://auth.example.com/application/o/pagenest/",
  },
  authelia: {
    provider_type: "authelia",
    slug: "authelia",
    name: "Authelia",
    icon: "authelia",
    scopes: "openid profile email groups",
    group_claim: "groups",
    supports_discovery: true,
    issuer_placeholder: "https://auth.example.com",
  },
  keycloak: {
    provider_type: "keycloak",
    slug: "keycloak",
    name: "Keycloak",
    icon: "keycloak",
    scopes: "openid profile email",
    group_claim: "groups",
    supports_discovery: true,
    issuer_placeholder: "https://sso.example.com/realms/main",
  },
  github: {
    provider_type: "github",
    slug: "github",
    name: "GitHub",
    icon: "github",
    scopes: "read:user user:email",
    group_claim: "groups",
    supports_discovery: false,
    issuer_placeholder: "https://github.com/login/oauth/authorize",
  },
  oidc: {
    provider_type: "oidc",
    slug: "sso",
    name: "Generic OIDC",
    icon: "oidc",
    scopes: "openid profile email",
    group_claim: "groups",
    supports_discovery: true,
    issuer_placeholder: "https://idp.example.com",
  },
};

export interface OIDCProviderFormValues {
  slug: string;
  name: string;
  provider_type: OIDCProviderType;
  enabled: boolean;
  issuer_url: string;
  auth_url: string;
  token_url: string;
  userinfo_url: string;
  jwks_url: string;
  client_id: string;
  client_secret: string;
  scopes: string;
  auto_register: boolean;
  allow_link_by_email: boolean;
  default_group_id: number | "";
  group_claim: string;
  group_mapping_rows: GroupMappingRow[];
  icon: string;
  sort_order: number;
}

export type OIDCFormValidationResult =
  | { ok: true }
  | {
      ok: false;
      field: "slug" | "name" | "client_id" | "issuer_url" | "auth_url" | "token_url" | "group_mapping";
      code: string;
    };

const SLUG_RE = /^[a-z0-9][a-z0-9_-]{0,62}$/;
const ANONYMOUS_GROUP_ID = 3;

export function buildPresetFormValues(type: OIDCProviderType): OIDCProviderFormValues {
  const preset = OIDC_PRESETS[type] ?? OIDC_PRESETS.oidc;
  return {
    slug: preset.slug,
    name: preset.name,
    provider_type: preset.provider_type,
    enabled: true,
    issuer_url: "",
    auth_url: type === "github" ? "https://github.com/login/oauth/authorize" : "",
    token_url: type === "github" ? "https://github.com/login/oauth/access_token" : "",
    userinfo_url: type === "github" ? "https://api.github.com/user" : "",
    jwks_url: "",
    client_id: "",
    client_secret: "",
    scopes: preset.scopes,
    auto_register: true,
    allow_link_by_email: false,
    default_group_id: "",
    group_claim: preset.group_claim,
    group_mapping_rows: [],
    icon: preset.icon,
    sort_order: 0,
  };
}

export function groupMappingRowsToRecord(rows: GroupMappingRow[]): Record<string, number> {
  const out: Record<string, number> = {};
  for (const row of rows) {
    const claim = row.claim.trim();
    const gid = typeof row.groupId === "number" ? row.groupId : Number.parseInt(String(row.groupId), 10);
    if (!claim || !Number.isInteger(gid) || gid <= 0 || gid === ANONYMOUS_GROUP_ID) {
      continue;
    }
    out[claim] = gid;
  }
  return out;
}

export function recordToGroupMappingRows(mapping?: Record<string, number>): GroupMappingRow[] {
  if (!mapping) {
    return [];
  }
  return Object.entries(mapping)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([claim, groupId]) => ({ claim, groupId }));
}

export function isValidHTTPURL(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed) {
    return false;
  }
  try {
    const u = new URL(trimmed);
    return (u.protocol === "https:" || u.protocol === "http:") && !!u.hostname;
  } catch {
    return false;
  }
}

export function validateOIDCProviderForm(values: OIDCProviderFormValues): OIDCFormValidationResult {
  const slug = values.slug.trim().toLowerCase();
  if (!SLUG_RE.test(slug)) {
    return { ok: false, field: "slug", code: "invalid_slug" };
  }
  if (!values.name.trim()) {
    return { ok: false, field: "name", code: "name_required" };
  }
  if (!values.client_id.trim()) {
    return { ok: false, field: "client_id", code: "client_id_required" };
  }

  if (values.issuer_url.trim() && !isValidHTTPURL(values.issuer_url)) {
    return { ok: false, field: "issuer_url", code: "invalid_url" };
  }
  if (values.auth_url.trim() && !isValidHTTPURL(values.auth_url)) {
    return { ok: false, field: "auth_url", code: "invalid_url" };
  }
  if (values.token_url.trim() && !isValidHTTPURL(values.token_url)) {
    return { ok: false, field: "token_url", code: "invalid_url" };
  }

  if (values.provider_type !== "github") {
    const hasIssuer = isValidHTTPURL(values.issuer_url);
    const hasManualEndpoints = isValidHTTPURL(values.auth_url) && isValidHTTPURL(values.token_url);
    if (!hasIssuer && !hasManualEndpoints) {
      return { ok: false, field: "issuer_url", code: "endpoints_required" };
    }
  }

  for (const row of values.group_mapping_rows) {
    const claim = row.claim.trim();
    const hasGroup = row.groupId !== "" && Number(row.groupId) > 0;
    if ((claim && !hasGroup) || (!claim && hasGroup)) {
      return { ok: false, field: "group_mapping", code: "incomplete_group_mapping" };
    }
    if (Number(row.groupId) === ANONYMOUS_GROUP_ID) {
      return { ok: false, field: "group_mapping", code: "anonymous_group_forbidden" };
    }
  }

  return { ok: true };
}
