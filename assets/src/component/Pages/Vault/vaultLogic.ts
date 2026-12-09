export type VaultPreviewKind = "image" | "pdf" | "markdown" | "text" | "video" | "audio" | "unsupported";

export interface VaultBreadcrumb {
  id: string;
  name: string;
}

export interface DecryptedVaultItem {
  id: string;
  vault_id: string;
  parent_id: string;
  is_folder: boolean;
  encrypted_meta: string;
  cipher_size: number;
  created_at: number;
  updated_at: number;
  name: string;
  mime?: string;
  ext?: string;
  origSize?: number;
  decryptError?: boolean;
}

const IMAGE_EXTS = new Set(["png", "jpg", "jpeg", "gif", "webp", "bmp", "ico", "avif", "svg"]);
const MARKDOWN_EXTS = new Set(["md", "markdown", "mdx"]);
const TEXT_EXTS = new Set([
  "txt",
  "json",
  "yaml",
  "yml",
  "toml",
  "ini",
  "conf",
  "env",
  "csv",
  "tsv",
  "log",
  "xml",
  "html",
  "htm",
  "css",
  "scss",
  "js",
  "jsx",
  "ts",
  "tsx",
  "go",
  "py",
  "rs",
  "java",
  "c",
  "cpp",
  "h",
  "sh",
  "sql",
]);
const VIDEO_EXTS = new Set(["mp4", "webm", "mov", "m4v"]);
const AUDIO_EXTS = new Set(["mp3", "wav", "ogg", "m4a", "flac", "aac"]);

const EXT_TO_MIME: Record<string, string> = {
  png: "image/png",
  jpg: "image/jpeg",
  jpeg: "image/jpeg",
  gif: "image/gif",
  webp: "image/webp",
  bmp: "image/bmp",
  ico: "image/x-icon",
  avif: "image/avif",
  svg: "image/svg+xml",
  pdf: "application/pdf",
  mp4: "video/mp4",
  webm: "video/webm",
  mov: "video/quicktime",
  mp3: "audio/mpeg",
  wav: "audio/wav",
  ogg: "audio/ogg",
  m4a: "audio/mp4",
  flac: "audio/flac",
  md: "text/markdown;charset=utf-8",
  markdown: "text/markdown;charset=utf-8",
  txt: "text/plain;charset=utf-8",
  json: "application/json;charset=utf-8",
};

export function extractFileExtension(name: string): string {
  const clean = name.trim();
  const slashIdx = Math.max(clean.lastIndexOf("/"), clean.lastIndexOf("\\"));
  const base = slashIdx >= 0 ? clean.slice(slashIdx + 1) : clean;
  const dotIdx = base.lastIndexOf(".");
  if (dotIdx <= 0 || dotIdx === base.length - 1) {
    return "";
  }
  return base.slice(dotIdx + 1).toLowerCase();
}

export function classifyVaultPreviewKind(name: string, mime?: string): VaultPreviewKind {
  const ext = extractFileExtension(name);
  const lowerMime = (mime || "").toLowerCase().split(";")[0].trim();

  // Do not execute inline SVG scripts in browser; preview SVG as safe plain text or image?
  // Rendering SVG via <img> does not execute embedded scripts in browsers, whereas iframe would.
  if (ext === "pdf" || lowerMime === "application/pdf") {
    return "pdf";
  }
  if (IMAGE_EXTS.has(ext) || lowerMime.startsWith("image/")) {
    return "image";
  }
  if (MARKDOWN_EXTS.has(ext) || lowerMime === "text/markdown") {
    return "markdown";
  }
  if (
    TEXT_EXTS.has(ext) ||
    lowerMime.startsWith("text/") ||
    lowerMime === "application/json" ||
    lowerMime === "application/xml"
  ) {
    return "text";
  }
  if (VIDEO_EXTS.has(ext) || lowerMime.startsWith("video/")) {
    return "video";
  }
  if (AUDIO_EXTS.has(ext) || lowerMime.startsWith("audio/")) {
    return "audio";
  }
  return "unsupported";
}

export function resolvePreviewMimeType(name: string, mime?: string): string {
  const cleanMime = (mime || "").trim();
  if (cleanMime && cleanMime !== "application/octet-stream") {
    return cleanMime;
  }
  const ext = extractFileExtension(name);
  return EXT_TO_MIME[ext] || "application/octet-stream";
}

export function validateVaultItemName(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed || trimmed === "." || trimmed === "..") {
    return null;
  }
  if (trimmed.length > 255) {
    return null;
  }
  if (/[\\/\x00-\x1f\x7f]/.test(trimmed)) {
    return null;
  }
  return trimmed;
}

export function sortDecryptedVaultItems(items: DecryptedVaultItem[]): DecryptedVaultItem[] {
  return [...items].sort((a, b) => {
    if (a.is_folder !== b.is_folder) {
      return a.is_folder ? -1 : 1;
    }
    const nameCmp = a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" });
    if (nameCmp !== 0) {
      return nameCmp;
    }
    return b.created_at - a.created_at;
  });
}

export function formatAutoLockCountdown(remainingMs: number): string {
  const clampedSec = Math.max(0, Math.ceil(remainingMs / 1000));
  const mins = Math.floor(clampedSec / 60);
  const secs = clampedSec % 60;
  return `${String(mins).padStart(2, "0")}:${String(secs).padStart(2, "0")}`;
}

export function filterValidMoveTargets(
  folders: DecryptedVaultItem[],
  movingItemId: string,
  currentParentId: string,
): DecryptedVaultItem[] {
  return folders.filter(
    (f) => f.is_folder && f.id !== movingItemId && f.id !== currentParentId,
  );
}

export type MarkdownBlock =
  | { kind: "heading"; level: 1 | 2 | 3; text: string }
  | { kind: "code"; lang: string; text: string }
  | { kind: "quote"; text: string }
  | { kind: "list"; items: string[] }
  | { kind: "hr" }
  | { kind: "paragraph"; text: string };

/**
 * Pure structural Markdown block parser for client-side XSS-free Vault previewing.
 * Never outputs raw HTML strings.
 */
export function parseSafeMarkdownBlocks(src: string): MarkdownBlock[] {
  const lines = src.replace(/\r\n/g, "\n").split("\n");
  const blocks: MarkdownBlock[] = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];
    const trimmed = line.trim();

    if (!trimmed) {
      i++;
      continue;
    }

    if (trimmed.startsWith("```")) {
      const lang = trimmed.slice(3).trim();
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith("```")) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) {
        i++;
      }
      blocks.push({ kind: "code", lang, text: codeLines.join("\n") });
      continue;
    }

    if (/^([-*_]){3,}$/.test(trimmed)) {
      blocks.push({ kind: "hr" });
      i++;
      continue;
    }

    const headingMatch = /^(#{1,3})\s+(.+)$/.exec(trimmed);
    if (headingMatch) {
      blocks.push({
        kind: "heading",
        level: headingMatch[1].length as 1 | 2 | 3,
        text: headingMatch[2],
      });
      i++;
      continue;
    }

    if (trimmed.startsWith(">")) {
      const quoteLines: string[] = [];
      while (i < lines.length && lines[i].trim().startsWith(">")) {
        quoteLines.push(lines[i].trim().replace(/^>\s?/, ""));
        i++;
      }
      blocks.push({ kind: "quote", text: quoteLines.join("\n") });
      continue;
    }

    if (/^[-*+]\s+/.test(trimmed) || /^\d+\.\s+/.test(trimmed)) {
      const items: string[] = [];
      while (
        i < lines.length &&
        (/^[-*+]\s+/.test(lines[i].trim()) || /^\d+\.\s+/.test(lines[i].trim()))
      ) {
        items.push(lines[i].trim().replace(/^([-*+]|\d+\.)\s+/, ""));
        i++;
      }
      blocks.push({ kind: "list", items });
      continue;
    }

    const paraLines: string[] = [];
    while (
      i < lines.length &&
      lines[i].trim() !== "" &&
      !lines[i].trim().startsWith("```") &&
      !/^(#{1,3})\s+/.test(lines[i].trim()) &&
      !lines[i].trim().startsWith(">") &&
      !/^[-*+]\s+/.test(lines[i].trim()) &&
      !/^\d+\.\s+/.test(lines[i].trim()) &&
      !/^([-*_]){3,}$/.test(lines[i].trim())
    ) {
      paraLines.push(lines[i]);
      i++;
    }
    blocks.push({ kind: "paragraph", text: paraLines.join(" ") });
  }

  return blocks;
}
