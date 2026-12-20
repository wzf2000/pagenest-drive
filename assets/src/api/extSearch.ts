import { defaultOpts, send } from "./request.ts";

export interface SearchFileItem {
  type: number;
  id: string;
  name: string;
  created_at: string;
  updated_at: string;
  size: number;
  metadata: Record<string, string>;
  path: string;
  owned?: boolean;
  primary_entity?: string;

  virtual_path: string;
  parent_path: string;
  parent_uri: string;
  ext: string;
  snippet?: string;
  snippet_text?: string;
  matched_terms?: string[];
  match_in?: "name" | "content" | "both" | string;
  extractor?: string;
  score?: number;
}

export interface FullTextSearchParams {
  q?: string;
  ext?: string[];
  min_size?: number;
  max_size?: number;
  days?: number;
  in?: string;
  starred?: boolean;
  after?: string;
  before?: string;
  page?: number;
  page_size?: number;
}

export interface ParsedSearchFilters {
  keywords?: string;
  ext?: string[];
  in?: string;
  starred?: boolean;
  min_size?: number;
  max_size?: number;
  after?: string;
  before?: string;
  tokens?: string[];
}

export interface FullTextSearchResponse {
  items: SearchFileItem[];
  total: number;
  page: number;
  page_size: number;
  provider: string;
  parsed_filters?: ParsedSearchFilters;
}

export interface SearchStats {
  indexed_count: number;
  provider: string;
  reindexing: boolean;
  last_indexed_at?: string;
}

export interface SearchReindexResponse {
  started: boolean;
  stats?: SearchStats;
}

export interface SmartViewQuery {
  keyword?: string;
  full_text?: boolean;
  extensions?: string[];
  category?: string;
  min_size?: number;
  max_size?: number;
  modified_days?: number;
  metadata?: Record<string, string>;
  metadata_key?: string;
  metadata_value?: string;
  tags?: string[];
  sort_by?: string;
  sort_direction?: string;
}

export interface SmartViewDTO {
  id: string;
  name: string;
  icon?: string;
  color?: string;
  pinned: boolean;
  sort_order: number;
  is_preset: boolean;
  query: SmartViewQuery;
  created_at?: string;
  updated_at?: string;
}

export interface SmartViewListResponse {
  items: SmartViewDTO[];
}

export interface CreateSmartViewInput {
  name: string;
  icon?: string;
  color?: string;
  pinned?: boolean;
  sort_order?: number;
  query: SmartViewQuery;
}

export interface UpdateSmartViewInput {
  name?: string;
  icon?: string;
  color?: string;
  pinned?: boolean;
  sort_order?: number;
  query?: SmartViewQuery;
}

export interface SmartViewFilesResponse {
  view?: SmartViewDTO;
  items: SearchFileItem[];
  total: number;
  page: number;
  page_size: number;
}

export interface DuplicateFileItem {
  id: string;
  name: string;
  path: string;
  size: number;
  updated_at: string;
  created_at: string;
  primary_entity: string;
  policy_id: string;
}

export interface DuplicateFileGroup {
  content_sha256: string;
  size: number;
  storage_policy_id: string;
  file_count: number;
  distinct_entities: number;
  reclaimable_bytes: number;
  files: DuplicateFileItem[];
}

export interface DuplicateFilesResponse {
  groups: DuplicateFileGroup[];
  total_groups: number;
  total_duplicate_files: number;
  total_reclaimable_bytes: number;
  page: number;
  page_size: number;
}

export interface CleanDuplicatesInput {
  file_ids: string[];
  allow_delete_all?: boolean;
  skip_soft_delete?: boolean;
}

export interface CleanDuplicatesResponse {
  deleted_ids: string[];
  deleted_count: number;
  reclaimed_bytes: number;
  total_groups: number;
  total_duplicate_files: number;
  total_reclaimable_bytes: number;
}

export function sendFullTextSearch(params: FullTextSearchParams) {
  return send<FullTextSearchResponse>(
    "/api/ext/v1/search/fulltext",
    {
      baseURL: "",
      method: "GET",
      params: {
        ...(params.q ? { q: params.q } : {}),
        ...(params.ext && params.ext.length > 0 ? { ext: params.ext.join(",") } : {}),
        ...(params.min_size && params.min_size > 0 ? { min_size: params.min_size } : {}),
        ...(params.max_size && params.max_size > 0 ? { max_size: params.max_size } : {}),
        ...(params.days && params.days > 0 ? { days: params.days } : {}),
        ...(params.in ? { in: params.in } : {}),
        ...(params.starred !== undefined ? { starred: params.starred } : {}),
        ...(params.after ? { after: params.after } : {}),
        ...(params.before ? { before: params.before } : {}),
        page: params.page ?? 1,
        page_size: params.page_size ?? 20,
      },
    },
    defaultOpts,
  );
}

export function sendTriggerSearchReindex() {
  return send<SearchReindexResponse>(
    "/api/ext/v1/search/reindex",
    {
      baseURL: "",
      method: "POST",
    },
    defaultOpts,
  );
}

export function sendGetSearchStats() {
  return send<SearchStats>(
    "/api/ext/v1/search/stats",
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function sendListSmartViews() {
  return send<SmartViewListResponse>(
    "/api/ext/v1/smart-views",
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function sendCreateSmartView(req: CreateSmartViewInput) {
  return send<SmartViewDTO>(
    "/api/ext/v1/smart-views",
    {
      baseURL: "",
      method: "POST",
      data: req,
    },
    defaultOpts,
  );
}

export function sendUpdateSmartView(id: string, req: UpdateSmartViewInput) {
  return send<SmartViewDTO>(
    `/api/ext/v1/smart-views/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "PATCH",
      data: req,
    },
    defaultOpts,
  );
}

export function sendDeleteSmartView(id: string) {
  return send<void>(
    `/api/ext/v1/smart-views/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "DELETE",
    },
    defaultOpts,
  );
}

export function sendListSmartViewFiles(id: string, page = 1, pageSize = 20) {
  return send<SmartViewFilesResponse>(
    `/api/ext/v1/smart-views/${encodeURIComponent(id)}/files`,
    {
      baseURL: "",
      method: "GET",
      params: { page, page_size: pageSize },
    },
    defaultOpts,
  );
}

export function sendPreviewSmartViewFiles(query: SmartViewQuery, page = 1, pageSize = 20) {
  return send<SmartViewFilesResponse>(
    "/api/ext/v1/smart-views/preview",
    {
      baseURL: "",
      method: "POST",
      params: { page, page_size: pageSize },
      data: { query },
    },
    defaultOpts,
  );
}

export function sendListDuplicates(page = 1, pageSize = 20, minSize?: number) {
  return send<DuplicateFilesResponse>(
    "/api/ext/v1/duplicates",
    {
      baseURL: "",
      method: "GET",
      params: {
        page,
        page_size: pageSize,
        ...(minSize && minSize > 0 ? { min_size: minSize } : {}),
      },
    },
    defaultOpts,
  );
}

export function sendCleanDuplicates(req: CleanDuplicatesInput) {
  return send<CleanDuplicatesResponse>(
    "/api/ext/v1/duplicates/clean",
    {
      baseURL: "",
      method: "POST",
      data: req,
    },
    defaultOpts,
  );
}
