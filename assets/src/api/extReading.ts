import { defaultOpts, send } from "./request.ts";
import type { ReadingDocumentKind } from "../component/Viewers/readingProgress.ts";

export type ExtendedProgressKind = ReadingDocumentKind | "video";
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

export interface ReadingAnnotationAnchor {
  page?: number;
  headingText?: string;
  headingIndex?: number;
  scrollRatio?: number;
  cfi?: string;
  chapterTitle?: string;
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
