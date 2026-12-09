import { useEffect, useState } from "react";
import SessionManager from "../session";
import { defaultOpts, send } from "./request.ts";

export interface IntelligenceRuntimeStatusDTO {
  ai_assistant_enabled: boolean;
  ai_assistant_available: boolean;
  ocr_enabled: boolean;
  model?: string;
}

export interface AdminIntelligenceConfigDTO {
  ai_enabled: boolean;
  ai_base_url: string;
  has_ai_api_key: boolean;
  ai_api_key_preview?: string;
  ai_model: string;
  ai_timeout_sec: number;
  ai_allow_private_network: boolean;

  ocr_enabled: boolean;
  ocr_mode: "http" | "command";
  ocr_endpoint: string;
  has_ocr_token: boolean;
  ocr_token_preview?: string;
  ocr_command: string;
  ocr_timeout_sec: number;
  ocr_max_size_mb: number;
  ocr_allow_private_network: boolean;
}

export interface UpdateAdminIntelligenceConfigInput {
  ai_enabled?: boolean;
  ai_base_url?: string;
  ai_api_key?: string;
  clear_ai_api_key?: boolean;
  ai_model?: string;
  ai_timeout_sec?: number;
  ai_allow_private_network?: boolean;

  ocr_enabled?: boolean;
  ocr_mode?: "http" | "command";
  ocr_endpoint?: string;
  ocr_token?: string;
  clear_ocr_token?: boolean;
  ocr_command?: string;
  ocr_timeout_sec?: number;
  ocr_max_size_mb?: number;
  ocr_allow_private_network?: boolean;
}

export interface TestAdminIntelligenceResponse {
  ok: boolean;
  target: "ai" | "ocr";
  detail: string;
  model?: string;
  elapsed_ms: number;
}

export interface AISummarizeResponse {
  file_id: string;
  file_name: string;
  summary: string;
  model: string;
  truncated: boolean;
  source_chars: number;
}

export interface AITagsResponse {
  file_id: string;
  file_name: string;
  tags: string[];
  model: string;
  truncated: boolean;
}

export interface AIAskHistoryTurn {
  role: "user" | "assistant";
  content: string;
}

export interface AIAskResponse {
  file_id: string;
  file_name: string;
  answer: string;
  model: string;
  truncated: boolean;
  source_chars: number;
}

const EXTRACTABLE_EXTS = new Set([
  "md", "markdown", "mdx", "txt", "log", "csv", "tsv", "ini", "conf", "cfg", "rst", "org", "tex",
  "pdf", "docx", "xlsx", "pptx", "epub", "odt",
  "json", "jsonc", "yaml", "yml", "toml", "xml", "html", "htm", "svg",
  "go", "ts", "tsx", "js", "jsx", "mjs", "cjs", "py", "rs", "java", "css", "scss", "sql", "sh",
]);

export function isAITextExtractableFile(name?: string): boolean {
  if (!name) return false;
  const idx = name.lastIndexOf(".");
  if (idx <= 0 || idx === name.length - 1) return false;
  return EXTRACTABLE_EXTS.has(name.slice(idx + 1).toLowerCase());
}

const DEFAULT_OFF_STATUS: IntelligenceRuntimeStatusDTO = {
  ai_assistant_enabled: false,
  ai_assistant_available: true,
  ocr_enabled: false,
};

let cachedStatusPromise: Promise<IntelligenceRuntimeStatusDTO> | undefined;
let cacheExpiresAt = 0;

export function invalidateIntelligenceStatusCache(): void {
  cachedStatusPromise = undefined;
  cacheExpiresAt = 0;
}

/**
 * Fetches runtime AI/OCR capability status from `/api/ext/v1/build`, failing closed to disabled.
 */
export function getIntelligenceRuntimeStatus(): Promise<IntelligenceRuntimeStatusDTO> {
  if (cachedStatusPromise && Date.now() < cacheExpiresAt) {
    return cachedStatusPromise;
  }
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 5000);
  cacheExpiresAt = Date.now() + 60000;
  cachedStatusPromise = fetch("/api/ext/v1/build", {
    cache: "no-store",
    credentials: "same-origin",
    redirect: "error",
    signal: controller.signal,
    headers: { Accept: "application/json" },
  })
    .then(async (resp) => (resp.ok ? resp.json() : undefined))
    .then((build) => ({
      ai_assistant_enabled: build?.capabilities?.ai_assistant_enabled === true,
      ai_assistant_available: build?.capabilities?.ai_assistant_available !== false,
      ocr_enabled: build?.capabilities?.optional_ai_ocr === true,
    }))
    .catch(() => {
      cacheExpiresAt = 0;
      return { ...DEFAULT_OFF_STATUS };
    })
    .finally(() => clearTimeout(timer));
  return cachedStatusPromise;
}

/**
 * Zero-noise React hook: returns `true` ONLY when admin has explicitly enabled and configured AI,
 * and the current user has an active session. Always returns `false` when disabled.
 */
export function useIntelligenceEnabled(): boolean {
  const isLoggedIn = Boolean(SessionManager.currentLoginOrNull());
  const [enabled, setEnabled] = useState(false);

  useEffect(() => {
    if (!isLoggedIn) {
      setEnabled(false);
      return;
    }
    let cancelled = false;
    void getIntelligenceRuntimeStatus().then((st) => {
      if (!cancelled) {
        setEnabled(Boolean(st.ai_assistant_enabled));
      }
    });
    return () => {
      cancelled = true;
    };
  }, [isLoggedIn]);

  return isLoggedIn && enabled;
}

export function sendAISummarize(payload: { file_id: string; language?: string }) {
  return send<AISummarizeResponse>(
    "/api/ext/v1/ai/summarize",
    { baseURL: "", method: "POST", data: payload },
    defaultOpts,
  );
}

export function sendAISuggestTags(payload: { file_id: string; max_tags?: number; language?: string }) {
  return send<AITagsResponse>(
    "/api/ext/v1/ai/tags",
    { baseURL: "", method: "POST", data: payload },
    defaultOpts,
  );
}

export function sendAIAsk(payload: {
  file_id: string;
  question: string;
  history?: AIAskHistoryTurn[];
  language?: string;
}) {
  return send<AIAskResponse>(
    "/api/ext/v1/ai/ask",
    { baseURL: "", method: "POST", data: payload },
    defaultOpts,
  );
}

export function sendGetAdminIntelligenceConfig() {
  return send<AdminIntelligenceConfigDTO>(
    "/api/ext/v1/admin/intelligence",
    { baseURL: "", method: "GET" },
    defaultOpts,
  );
}

export function sendUpdateAdminIntelligenceConfig(payload: UpdateAdminIntelligenceConfigInput) {
  return send<AdminIntelligenceConfigDTO>(
    "/api/ext/v1/admin/intelligence",
    { baseURL: "", method: "PUT", data: payload },
    defaultOpts,
  );
}

export function sendTestAdminIntelligenceConfig(target: "ai" | "ocr") {
  return send<TestAdminIntelligenceResponse>(
    "/api/ext/v1/admin/intelligence/test",
    { baseURL: "", method: "POST", data: { target } },
    defaultOpts,
  );
}
