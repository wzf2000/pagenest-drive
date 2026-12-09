import { PaginationResults } from "./extFileRequests.ts";
import { defaultOpts, send } from "./request.ts";

export interface WebhookDTO {
  id: string;
  name: string;
  url: string;
  has_secret: boolean;
  secret_preview?: string;
  generated_secret?: string;
  events: string[];
  enabled: boolean;
  max_retries: number;
  last_status_code?: number;
  last_error?: string;
  last_delivered_at?: string;
  created_at: string;
  updated_at: string;
}

export interface WebhookListResponse {
  items: WebhookDTO[];
  available_events: string[];
  pagination?: PaginationResults;
}

export interface WebhookDeliveryDTO {
  id: string;
  delivery_id: string;
  event: string;
  payload: string;
  status: "pending" | "success" | "failed" | "blocked";
  attempt_count: number;
  http_status?: number;
  response_body?: string;
  error_message?: string;
  duration_ms: number;
  delivered_at?: string;
  created_at: string;
}

export interface WebhookDeliveryListResponse {
  items: WebhookDeliveryDTO[];
  pagination?: PaginationResults;
}

export interface CreateWebhookInput {
  name: string;
  url: string;
  secret?: string;
  events: string[];
  enabled?: boolean;
  max_retries?: number;
}

export interface UpdateWebhookInput {
  name?: string;
  url?: string;
  secret?: string;
  events?: string[];
  enabled?: boolean;
  max_retries?: number;
}

export function sendListWebhooks(page = 1, pageSize = 20) {
  return send<WebhookListResponse>(
    "/api/ext/v1/admin/webhooks",
    {
      baseURL: "",
      method: "GET",
      params: { page, page_size: pageSize },
    },
    defaultOpts,
  );
}

export function sendCreateWebhook(req: CreateWebhookInput) {
  return send<WebhookDTO>(
    "/api/ext/v1/admin/webhooks",
    {
      baseURL: "",
      method: "POST",
      data: req,
    },
    defaultOpts,
  );
}

export function sendGetWebhook(id: string) {
  return send<WebhookDTO>(
    `/api/ext/v1/admin/webhooks/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function sendUpdateWebhook(id: string, req: UpdateWebhookInput) {
  return send<WebhookDTO>(
    `/api/ext/v1/admin/webhooks/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "PATCH",
      data: req,
    },
    defaultOpts,
  );
}

export function sendDeleteWebhook(id: string) {
  return send<void>(
    `/api/ext/v1/admin/webhooks/${encodeURIComponent(id)}`,
    {
      baseURL: "",
      method: "DELETE",
    },
    defaultOpts,
  );
}

export function sendTestWebhook(id: string) {
  return send<WebhookDeliveryDTO>(
    `/api/ext/v1/admin/webhooks/${encodeURIComponent(id)}/test`,
    {
      baseURL: "",
      method: "POST",
    },
    defaultOpts,
  );
}

export function sendListWebhookDeliveries(id: string, page = 1, pageSize = 20) {
  return send<WebhookDeliveryListResponse>(
    `/api/ext/v1/admin/webhooks/${encodeURIComponent(id)}/deliveries`,
    {
      baseURL: "",
      method: "GET",
      params: { page, page_size: pageSize },
    },
    defaultOpts,
  );
}
