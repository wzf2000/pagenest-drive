export type KnowledgeExportScope = "all" | "starred" | "folder";

export interface ExportVaultFormState {
  scope: KnowledgeExportScope;
  pathPrefix: string;
  includeHighlights: boolean;
  includeMOC: boolean;
  includeGraph: boolean;
}

export function normalizeExportFolderPrefix(raw: string): string {
  const trimmed = raw.trim().replace(/^cloudreve:\/\/my/i, "");
  if (!trimmed) {
    return "";
  }
  const normalized = trimmed.replace(/\\/g, "/");
  const segs = normalized.split("/").filter((s) => s && s !== ".");
  if (segs.some((s) => s === "..")) {
    return "";
  }
  return "/" + segs.join("/");
}

export function isInvalidExportFolderPrefix(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed) return true;
  if (trimmed.includes("\\") || trimmed.includes("\0")) return true;
  const cleaned = trimmed.replace(/^cloudreve:\/\/my/i, "");
  const segs = cleaned.split("/").filter(Boolean);
  if (segs.some((s) => s === "..")) return true;
  const norm = "/" + segs.join("/");
  return norm === "/vault" || norm.startsWith("/vault/");
}

export function buildExportVaultPayload(form: ExportVaultFormState): {
  scope: KnowledgeExportScope;
  path_prefix?: string;
  include_highlights: boolean;
  include_moc: boolean;
  include_graph: boolean;
} {
  const payload: {
    scope: KnowledgeExportScope;
    path_prefix?: string;
    include_highlights: boolean;
    include_moc: boolean;
    include_graph: boolean;
  } = {
    scope: form.scope,
    include_highlights: form.includeHighlights,
    include_moc: form.includeMOC,
    include_graph: form.includeGraph,
  };
  if (form.scope === "folder") {
    const norm = normalizeExportFolderPrefix(form.pathPrefix);
    if (norm) {
      payload.path_prefix = norm;
    }
  }
  return payload;
}

export function parseContentDispositionFilename(header: string | null | undefined, fallback: string): string {
  if (!header) return fallback;
  const utf8Match = header.match(/filename\*\s*=\s*UTF-8''([^;\s]+)/i);
  if (utf8Match && utf8Match[1]) {
    try {
      const decoded = decodeURIComponent(utf8Match[1]).replace(/[/\\]/g, "_").trim();
      if (decoded) return decoded;
    } catch {
      // Fall through to plain filename parsing.
    }
  }
  const plainMatch = header.match(/filename\s*=\s*(?:"([^"]+)"|([^;\s]+))/i);
  const candidate = (plainMatch?.[1] ?? plainMatch?.[2] ?? "").replace(/[/\\]/g, "_").trim();
  return candidate || fallback;
}
