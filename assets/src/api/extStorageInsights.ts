import { defaultOpts, send } from "./request.ts";

export interface StorageCategoryBucketDTO {
  key: "documents" | "photos" | "video" | "audio" | "archives" | "other" | string;
  bytes: number;
  count: number;
  share: number;
}

export interface StorageInsightFileDTO {
  id: string;
  name: string;
  virtual_path: string;
  file_uri: string;
  parent_uri: string;
  size: number;
  updated_at: string;
  category: string;
  days_stale?: number;
}

export interface StorageInsightFolderDTO {
  id: string;
  name: string;
  virtual_path: string;
  file_uri: string;
  bytes: number;
  direct_bytes: number;
  file_count: number;
  depth: number;
  share: number;
}

export interface StorageInsightsResponse {
  quota_bytes: number;
  used_bytes: number;
  analyzed_bytes: number;
  file_count: number;
  folder_count: number;
  vault_excluded: boolean;
  scoped_path_prefix?: string;
  categories: StorageCategoryBucketDTO[];
  top_files: StorageInsightFileDTO[];
  top_folders: StorageInsightFolderDTO[];
  cold_files: StorageInsightFileDTO[];
  cold_total_bytes: number;
  cold_total_count: number;
  cold_days: number;
  cold_min_bytes: number;
  trash_bytes: number;
  trash_count: number;
  reclaimable_hint_bytes: number;
  generated_at: string;
}

export function sendGetStorageInsights(params?: { cold_days?: number; cold_min_bytes?: number }) {
  return send<StorageInsightsResponse>(
    "/api/ext/v1/storage/insights",
    {
      baseURL: "",
      method: "GET",
      params,
    },
    defaultOpts,
  );
}
