import { defaultOpts, send } from "./request.ts";
import type { ReadingDocumentKind } from "../component/Viewers/readingProgress.ts";

export type ExtendedProgressKind = ReadingDocumentKind | "video" | "audio";
export type AnnotationType = "bookmark" | "highlight" | "note";
export type AnnotationColor = "sage" | "amber" | "sky" | "rose";

export interface SyncedReadingProgressDTO {
  file_id: string;
  file_name?: string;
  file_uri?: string;
  kind: ExtendedProgressKind;
  percent: number;
  scrollRatio?: number;
  headingText?: string;
  page?: number;
  totalPages?: number;
  cfi?: string;
  chapterTitle?: string;
  positionSec?: number;
  durationSec?: number;
  updatedAt: number;
}

export interface UpsertReadingProgressPayload {
  file_id: string;
  file_name?: string;
  file_uri?: string;
  kind: ExtendedProgressKind;
  percent: number;
  scrollRatio?: number;
  headingText?: string;
  page?: number;
  totalPages?: number;
  cfi?: string;
  chapterTitle?: string;
  positionSec?: number;
  durationSec?: number;
  updatedAt: number;
}

export interface AnnotationRect {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface ReadingAnnotationAnchor {
  page?: number;
  headingText?: string;
  headingIndex?: number;
  scrollRatio?: number;
  cfi?: string;
  chapterTitle?: string;
  rects?: AnnotationRect[];
  prefix?: string;
  suffix?: string;
}

export interface ReadingAnnotationDTO {
  id: string;
  file_id: string;
  file_name?: string;
  file_uri?: string;
  kind: ReadingDocumentKind;
  type: AnnotationType;
  anchor: ReadingAnnotationAnchor;
  quote?: string;
  note?: string;
  color: AnnotationColor;
  createdAt: number;
  updatedAt: number;
}

export interface CreateReadingAnnotationPayload {
  file_id: string;
  file_name?: string;
  file_uri?: string;
  kind: ReadingDocumentKind;
  type: AnnotationType;
  anchor: ReadingAnnotationAnchor;
  quote?: string;
  note?: string;
  color?: AnnotationColor;
}

export interface UpdateReadingAnnotationPayload {
  quote?: string;
  note?: string;
  color?: AnnotationColor;
  anchor?: ReadingAnnotationAnchor;
}

export interface ExportReadingAnnotationsResponse {
  filename: string;
  markdown: string;
  annotation_count: number;
}

export interface ReadingHubStatsDTO {
  in_progress_count: number;
  total_progress_count: number;
  total_annotations: number;
  highlight_count: number;
  bookmark_count: number;
  note_count: number;
  annotated_doc_count: number;
  starred_count: number;
}

export interface ReadingHubProgressItemDTO extends SyncedReadingProgressDTO {
  virtual_path?: string;
  parent_uri?: string;
  location_summary?: string;
}

export interface ReadingHubResponse {
  continue_reading: ReadingHubProgressItemDTO[];
  stats: ReadingHubStatsDTO;
}

export interface AllAnnotationItemDTO extends ReadingAnnotationDTO {
  virtual_path?: string;
  parent_uri?: string;
  location_label?: string;
}

export interface AllAnnotationsResponse {
  items: AllAnnotationItemDTO[];
  total: number;
  page: number;
  page_size: number;
}

export interface AllAnnotationsFilterParams {
  q?: string;
  type?: AnnotationType | "";
  color?: AnnotationColor | "";
  kind?: ReadingDocumentKind | "";
  page?: number;
  page_size?: number;
}

export interface ExportAllAnnotationsResponse {
  filename: string;
  markdown: string;
  count: number;
  doc_count: number;
}

export function sendGetReadingProgress(params?: { file_id?: string; file_ids?: string[]; limit?: number }) {
  const query: Record<string, string | number> = {};
  if (params?.file_id) {
    query.file_id = params.file_id;
  }
  if (params?.file_ids && params.file_ids.length > 0) {
    query.file_ids = params.file_ids.join(",");
  }
  if (params?.limit) {
    query.limit = params.limit;
  }
  return send<{ items: SyncedReadingProgressDTO[] }>(
    "/api/ext/v1/reading/progress",
    {
      baseURL: "",
      method: "GET",
      params: query,
    },
    defaultOpts,
  );
}

export function sendUpsertReadingProgress(payload: UpsertReadingProgressPayload) {
  return send<SyncedReadingProgressDTO>(
    "/api/ext/v1/reading/progress",
    {
      baseURL: "",
      method: "PUT",
      data: payload,
    },
    defaultOpts,
  );
}

export function sendListReadingAnnotations(params?: { file_id?: string; q?: string; limit?: number }) {
  const query: Record<string, string | number> = {};
  if (params?.file_id) {
    query.file_id = params.file_id;
  }
  if (params?.q) {
    query.q = params.q;
  }
  if (params?.limit) {
    query.limit = params.limit;
  }
  return send<{ items: ReadingAnnotationDTO[] }>(
    "/api/ext/v1/reading/annotations",
    {
      baseURL: "",
      method: "GET",
      params: query,
    },
    defaultOpts,
  );
}

export function sendCreateReadingAnnotation(payload: CreateReadingAnnotationPayload) {
  return send<ReadingAnnotationDTO>(
    "/api/ext/v1/reading/annotations",
    {
      baseURL: "",
      method: "POST",
      data: payload,
    },
    defaultOpts,
  );
}

export function sendUpdateReadingAnnotation(id: string, payload: UpdateReadingAnnotationPayload) {
  return send<ReadingAnnotationDTO>(
    `/api/ext/v1/reading/annotations/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "PATCH",
      data: payload,
    },
    defaultOpts,
  );
}

export function sendDeleteReadingAnnotation(id: string) {
  return send<Record<string, never>>(
    `/api/ext/v1/reading/annotations/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "DELETE",
    },
    defaultOpts,
  );
}

export function sendExportReadingAnnotations(payload: { file_id: string; file_name?: string }) {
  return send<ExportReadingAnnotationsResponse>(
    "/api/ext/v1/reading/annotations/export",
    {
      baseURL: "",
      method: "POST",
      data: payload,
    },
    defaultOpts,
  );
}

export function sendGetReadingHub(limit?: number) {
  const params: Record<string, number> = {};
  if (limit && limit > 0) params.limit = limit;
  return send<ReadingHubResponse>(
    "/api/ext/v1/reading/hub",
    {
      baseURL: "",
      method: "GET",
      params,
    },
    defaultOpts,
  );
}

export function sendListAllReadingAnnotations(params?: AllAnnotationsFilterParams) {
  const query: Record<string, string | number> = {};
  if (params?.q?.trim()) query.q = params.q.trim();
  if (params?.type) query.type = params.type;
  if (params?.color) query.color = params.color;
  if (params?.kind) query.kind = params.kind;
  if (params?.page) query.page = params.page;
  if (params?.page_size) query.page_size = params.page_size;
  return send<AllAnnotationsResponse>(
    "/api/ext/v1/reading/annotations/all",
    {
      baseURL: "",
      method: "GET",
      params: query,
    },
    defaultOpts,
  );
}

export function sendExportAllReadingAnnotations(payload?: {
  q?: string;
  type?: AnnotationType | "";
  color?: AnnotationColor | "";
  kind?: ReadingDocumentKind | "";
}) {
  return send<ExportAllAnnotationsResponse>(
    "/api/ext/v1/reading/annotations/export-all",
    {
      baseURL: "",
      method: "POST",
      data: payload ?? {},
    },
    defaultOpts,
  );
}
