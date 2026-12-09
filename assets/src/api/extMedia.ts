import { defaultOpts, send } from "./request.ts";

export interface MediaTimelineMonthDTO {
  ym: string;
  year: number;
  month: number;
  count: number;
  anchor_file_id: string;
  anchor_file_name: string;
  anchor_file_uri: string;
  anchor_virtual_path: string;
  anchor_parent_uri: string;
  anchor_taken_at: string;
}

export interface MediaTimelineResponse {
  total_photos: number;
  months: MediaTimelineMonthDTO[];
}

export interface MediaMapPointDTO {
  file_id: string;
  file_name: string;
  file_uri: string;
  virtual_path: string;
  parent_uri: string;
  primary_entity?: string;
  size: number;
  lat: number;
  lng: number;
  taken_at: string;
  updated_at: string;
  camera_model?: string;
  width?: number;
  height?: number;
}

export interface MediaMapClusterDTO {
  id: string;
  lat: number;
  lng: number;
  count: number;
  point_ids: string[];
  cover_file_id: string;
  cover_file_uri: string;
}

export interface MediaMapPointsResponse {
  total_points: number;
  zoom: number;
  points: MediaMapPointDTO[];
  clusters: MediaMapClusterDTO[];
}

export function sendGetMediaTimeline(params?: { path?: string; recursive?: boolean; limit?: number }) {
  const query: Record<string, string | number | boolean> = {};
  if (params?.path) {
    query.path = params.path;
  }
  if (params?.recursive !== undefined) {
    query.recursive = params.recursive;
  }
  if (params?.limit) {
    query.limit = params.limit;
  }
  return send<MediaTimelineResponse>(
    "/api/ext/v1/media/timeline",
    {
      baseURL: "",
      method: "GET",
      params: query,
    },
    defaultOpts,
  );
}

export function sendGetMediaMapPoints(params?: {
  path?: string;
  zoom?: number;
  min_lat?: number;
  max_lat?: number;
  min_lng?: number;
  max_lng?: number;
  limit?: number;
}) {
  const query: Record<string, string | number> = {};
  if (params?.path) query.path = params.path;
  if (params?.zoom !== undefined) query.zoom = params.zoom;
  if (params?.min_lat !== undefined) query.min_lat = params.min_lat;
  if (params?.max_lat !== undefined) query.max_lat = params.max_lat;
  if (params?.min_lng !== undefined) query.min_lng = params.min_lng;
  if (params?.max_lng !== undefined) query.max_lng = params.max_lng;
  if (params?.limit !== undefined) query.limit = params.limit;
  return send<MediaMapPointsResponse>(
    "/api/ext/v1/media/map-points",
    {
      baseURL: "",
      method: "GET",
      params: query,
    },
    defaultOpts,
  );
}
