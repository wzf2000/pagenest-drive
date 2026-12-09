import { defaultOpts, send } from "./request.ts";

export interface PATScopeInfo {
  key: string;
  group: string;
  description: string;
}

export interface PersonalAccessTokenDTO {
  id: string;
  name: string;
  token_prefix: string;
  scopes: string[];
  path_prefix: string;
  expires_at?: string | null;
  last_used_at?: string | null;
  last_used_ip?: string;
  revoked_at?: string | null;
  expired: boolean;
  active: boolean;
  created_at: string;
}

export interface CreatePATInput {
  name: string;
  scopes: string[];
  path_prefix: string;
  expires_in_days?: number;
}

export interface CreatePATResponse {
  token: PersonalAccessTokenDTO;
  plain_token: string;
}

export interface RevokePATResponse {
  revoked: boolean;
  token: PersonalAccessTokenDTO;
}

export function sendListPATScopes() {
  return send<PATScopeInfo[]>(
    "/api/ext/v1/tokens/scopes",
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function sendListPATs() {
  return send<PersonalAccessTokenDTO[]>(
    "/api/ext/v1/tokens",
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function sendCreatePAT(input: CreatePATInput) {
  return send<CreatePATResponse>(
    "/api/ext/v1/tokens",
    {
      baseURL: "",
      method: "POST",
      data: input,
    },
    defaultOpts,
  );
}

export function sendRevokePAT(id: string) {
  return send<RevokePATResponse>(
    `/api/ext/v1/tokens/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "DELETE",
    },
    defaultOpts,
  );
}
