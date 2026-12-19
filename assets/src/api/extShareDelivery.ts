import { defaultOpts, send } from "./request.ts";

export type ShareDeliveryMode = "default" | "gallery" | "reading";

export interface ShareDeliveryDTO {
  delivery_mode: ShareDeliveryMode;
  watermark_enabled: boolean;
  watermark_text: string;
  burn_after_reading: boolean;
  notify_on_download: boolean;
  allow_review_comments?: boolean;
  allow_picks?: boolean;
}

export interface ShareDeliveryPublicDTO {
  delivery_mode: ShareDeliveryMode;
  watermark_enabled: boolean;
  rendered_watermark?: string;
  burn_after_reading: boolean;
  allow_review_comments?: boolean;
  allow_picks?: boolean;
}

export interface ShareDailyTrend {
  date: string;
  views: number;
  downloads: number;
  previews: number;
}

export interface ShareAccessLogItemDTO {
  id: string;
  event_type: "view" | "download" | "preview" | "burn" | string;
  visitor_ip?: string;
  user_agent?: string;
  file_name?: string;
  created_at: string;
}

export interface ShareAnalyticsResponse {
  share_id: string;
  total_views: number;
  total_downloads: number;
  total_previews: number;
  total_burns: number;
  unique_ips: number;
  daily_trend: ShareDailyTrend[];
  recent_logs: ShareAccessLogItemDTO[];
  remain_downloads?: number;
  downloads: number;
  views: number;
  expired: boolean;
}

export interface PublicShareDeliveryResponse extends ShareDeliveryPublicDTO {
  unlocked: boolean;
  expired: boolean;
  share_name?: string;
}

export function sendGetShareDelivery(shareId: string) {
  return send<ShareDeliveryDTO>(
    `/api/ext/v1/shares/${encodeURIComponent(shareId)}/delivery`,
    {
      baseURL: "",
      method: "GET",
    },
    defaultOpts,
  );
}

export function sendUpdateShareDelivery(shareId: string, config: ShareDeliveryDTO) {
  return send<ShareDeliveryDTO>(
    `/api/ext/v1/shares/${encodeURIComponent(shareId)}/delivery`,
    {
      baseURL: "",
      method: "PATCH",
      data: config,
    },
    defaultOpts,
  );
}

export function sendGetShareAnalytics(shareId: string, days = 14, recent = 50) {
  return send<ShareAnalyticsResponse>(
    `/api/ext/v1/shares/${encodeURIComponent(shareId)}/analytics`,
    {
      baseURL: "",
      method: "GET",
      params: { days, recent },
    },
    defaultOpts,
  );
}

export function sendGetPublicShareDelivery(shareId: string, password?: string) {
  return send<PublicShareDeliveryResponse>(
    `/api/ext/v1/shares/${encodeURIComponent(shareId)}/delivery-public`,
    {
      baseURL: "",
      method: "GET",
      params: password ? { password } : undefined,
    },
    {
      ...defaultOpts,
      noCredential: true,
      bypassSnackbar: () => true,
    },
  );
}
