import { AppError, getAccessToken } from "./request.ts";
import type { AppThunk } from "../redux/store.ts";
import { parseContentDispositionFilename } from "../component/Pages/Knowledge/knowledgeExportLogic.ts";

export type KnowledgeExportScope = "all" | "starred" | "folder";

export interface ExportKnowledgeVaultPayload {
  scope: KnowledgeExportScope;
  path_prefix?: string;
  include_highlights: boolean;
  include_moc: boolean;
  include_graph: boolean;
}

export interface ExportKnowledgeVaultResult {
  filename: string;
  notesCount: number;
  highlightsCount: number;
  sizeBytes: number;
}

export function downloadKnowledgeVaultZip(
  payload: ExportKnowledgeVaultPayload,
): AppThunk<Promise<ExportKnowledgeVaultResult>> {
  return async (dispatch) => {
    const headers: Record<string, string> = {
      "Content-Type": "application/json",
    };
    const token = await dispatch(getAccessToken());
    if (token) {
      headers["Authorization"] = token;
    }

    const resp = await fetch("/api/ext/v1/knowledge/export-vault", {
      method: "POST",
      credentials: "include",
      headers,
      body: JSON.stringify(payload),
    });

    const contentType = (resp.headers.get("content-type") ?? "").toLowerCase();
    if (!resp.ok || contentType.includes("application/json")) {
      let jsonBody: { code?: number; msg?: string; error?: string } | null = null;
      try {
        jsonBody = await resp.json();
      } catch {
        // Ignore parse failures and fall back to status error.
      }
      if (jsonBody && typeof jsonBody.code === "number") {
        throw new AppError({
          code: jsonBody.code,
          msg: jsonBody.msg || "Export failed",
          error: jsonBody.error,
          data: null,
        });
      }
      throw new Error(jsonBody?.msg || `Export failed (HTTP ${resp.status})`);
    }

    const fallbackDate = new Date().toISOString().slice(0, 10);
    const filename = parseContentDispositionFilename(
      resp.headers.get("content-disposition"),
      `pagenest-knowledge-vault-${fallbackDate}.zip`,
    );
    const notesCount = Number(resp.headers.get("x-pagenest-export-notes") ?? "0") || 0;
    const highlightsCount = Number(resp.headers.get("x-pagenest-export-highlights") ?? "0") || 0;

    const blob = await resp.blob();
    const url = URL.createObjectURL(blob);
    try {
      const a = document.createElement("a");
      a.href = url;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
    } finally {
      window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    }

    return {
      filename,
      notesCount,
      highlightsCount,
      sizeBytes: blob.size,
    };
  };
}
