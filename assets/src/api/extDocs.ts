import { defaultOpts, send } from "./request.ts";

export interface BacklinkItemDTO {
  file_id: string;
  file_name: string;
  file_uri: string;
  virtual_path: string;
  match_type: "wikilink" | "relative_link";
  snippet?: string;
  updated_at: string;
  size: number;
}

export interface DocumentBacklinksResponse {
  file_id: string;
  file_name: string;
  virtual_path: string;
  items: BacklinkItemDTO[];
}

export interface DocMatchDTO {
  file_id: string;
  file_name: string;
  file_uri: string;
  virtual_path: string;
  same_folder: boolean;
  updated_at: string;
  size: number;
}

export interface ResolveDocLinkResponse {
  query: string;
  heading?: string;
  matches: DocMatchDTO[];
}

export interface FilingRuleDTO {
  id: string;
  folder_id: string;
  folder_uri: string;
  name: string;
  enabled: boolean;
  priority: number;
  extensions: string[];
  name_pattern: string;
  target_template: string;
  created_at: number;
  updated_at: number;
}

export interface CreateFilingRulePayload {
  folder_uri: string;
  name: string;
  enabled?: boolean;
  priority?: number;
  extensions: string[];
  name_pattern?: string;
  target_template: string;
}

export interface UpdateFilingRulePayload {
  name?: string;
  enabled?: boolean;
  priority?: number;
  extensions?: string[];
  name_pattern?: string;
  target_template?: string;
}

export interface PreviewFilingRulePayload {
  folder_uri: string;
  extensions: string[];
  name_pattern?: string;
  target_template: string;
  sample_filenames?: string[];
}

export interface PreviewFilingRuleItem {
  file_name: string;
  matched: boolean;
  target_subpath?: string;
  target_uri?: string;
}

export interface PreviewFilingRuleResponse {
  folder_uri: string;
  items: PreviewFilingRuleItem[];
}

export interface DocGraphNodeDTO {
  file_id: string;
  name: string;
  file_uri: string;
  virtual_path: string;
  folder_group: string;
  inbound_count: number;
  outbound_count: number;
  orphan: boolean;
  size: number;
  updated_at: string;
  word_count: number;
}

export interface DocGraphEdgeDTO {
  source: string;
  target: string;
  match_type: "wikilink" | "relative_link";
}

export interface DocGraphStatsDTO {
  total_notes: number;
  total_links: number;
  orphan_count: number;
  truncated: boolean;
}

export interface DocGraphResponse {
  nodes: DocGraphNodeDTO[];
  edges: DocGraphEdgeDTO[];
  stats: DocGraphStatsDTO;
}

export function sendGetDocumentBacklinks(fileId: string, skipSnackbar = true) {
  return send<DocumentBacklinksResponse>(
    "/api/ext/v1/docs/backlinks",
    {
      baseURL: "",
      method: "GET",
      params: { file_id: fileId },
    },
    {
      ...defaultOpts,
      bypassSnackbar: () => skipSnackbar,
    },
  );
}

export function sendResolveDocumentLink(target: string, fromUri?: string) {
  const params: Record<string, string> = { target };
  if (fromUri) {
    params.from_uri = fromUri;
  }
  return send<ResolveDocLinkResponse>(
    "/api/ext/v1/docs/resolve",
    {
      baseURL: "",
      method: "GET",
      params,
    },
    defaultOpts,
  );
}

export function sendListFilingRules(folderUri?: string) {
  const params: Record<string, string> = {};
  if (folderUri) {
    params.folder_uri = folderUri;
  }
  return send<{ items: FilingRuleDTO[] }>(
    "/api/ext/v1/filing-rules",
    {
      baseURL: "",
      method: "GET",
      params,
    },
    defaultOpts,
  );
}

export function sendCreateFilingRule(payload: CreateFilingRulePayload) {
  return send<FilingRuleDTO>(
    "/api/ext/v1/filing-rules",
    {
      baseURL: "",
      method: "POST",
      data: payload,
    },
    defaultOpts,
  );
}

export function sendUpdateFilingRule(id: string, payload: UpdateFilingRulePayload) {
  return send<FilingRuleDTO>(
    `/api/ext/v1/filing-rules/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "PATCH",
      data: payload,
    },
    defaultOpts,
  );
}

export function sendDeleteFilingRule(id: string) {
  return send<Record<string, never>>(
    `/api/ext/v1/filing-rules/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "DELETE",
    },
    defaultOpts,
  );
}

export function sendPreviewFilingRule(payload: PreviewFilingRulePayload) {
  return send<PreviewFilingRuleResponse>(
    "/api/ext/v1/filing-rules/preview",
    {
      baseURL: "",
      method: "POST",
      data: payload,
    },
    defaultOpts,
  );
}

export function sendGetDocumentGraph(skipSnackbar = false) {
  return send<DocGraphResponse>(
    "/api/ext/v1/docs/graph",
    {
      baseURL: "",
      method: "GET",
    },
    {
      ...defaultOpts,
      bypassSnackbar: () => skipSnackbar,
    },
  );
}
