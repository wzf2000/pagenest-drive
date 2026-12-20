export const SPLIT_RATIO_MIN = 0.3;
export const SPLIT_RATIO_MAX = 0.7;
export const SPLIT_RATIO_DEFAULT = 0.5;
export const SPLIT_RATIO_STORAGE_KEY = "pagenest_split_reader_ratio_v1";

export interface CompanionDocCandidate {
  id: string;
  name: string;
  path: string;
  virtualPath: string;
  size?: number;
  updatedAt?: string;
  primaryEntity?: string;
  source?: "folder" | "starred" | "recent" | "backlink" | "search";
  subtitle?: string;
}

const READABLE_EXTS = new Set(["md", "markdown", "mdx", "txt", "pdf"]);
const MARKDOWN_EXTS = new Set(["md", "markdown", "mdx"]);
const TEXT_EXTS = new Set(["txt"]);

export function getLowerExtension(name: string | undefined | null): string {
  if (!name || typeof name !== "string") {
    return "";
  }
  const clean = name.trim().toLowerCase();
  const dot = clean.lastIndexOf(".");
  if (dot <= 0 || dot === clean.length - 1) {
    return "";
  }
  return clean.slice(dot + 1);
}

export function isCompanionReadableFileName(name: string | undefined | null): boolean {
  return READABLE_EXTS.has(getLowerExtension(name));
}

export function isCompanionEditableMarkdown(name: string | undefined | null): boolean {
  return MARKDOWN_EXTS.has(getLowerExtension(name));
}

export function isCompanionPlainText(name: string | undefined | null): boolean {
  return TEXT_EXTS.has(getLowerExtension(name));
}

export function isCompanionPdf(name: string | undefined | null): boolean {
  return getLowerExtension(name) === "pdf";
}

/**
 * Clamps a split-reader pane ratio into the safe desktop range [0.30, 0.70].
 */
export function clampSplitRatio(ratio: number): number {
  if (!Number.isFinite(ratio)) {
    return SPLIT_RATIO_DEFAULT;
  }
  return Math.min(SPLIT_RATIO_MAX, Math.max(SPLIT_RATIO_MIN, Number(ratio.toFixed(4))));
}

/**
 * Converts a horizontal pointer coordinate relative to the split container into a clamped ratio.
 */
export function computeSplitRatioFromPointer(
  clientX: number,
  containerLeft: number,
  containerWidth: number,
): number {
  if (!Number.isFinite(clientX) || !Number.isFinite(containerLeft) || !Number.isFinite(containerWidth) || containerWidth <= 0) {
    return SPLIT_RATIO_DEFAULT;
  }
  return clampSplitRatio((clientX - containerLeft) / containerWidth);
}

/**
 * Derives a companion reading note filename (`Notes - <base>.md`) for a source document.
 */
export function deriveReadingNoteFilename(sourceFileName: string | undefined | null): string {
  const raw = (sourceFileName ?? "").trim();
  const lastSlash = Math.max(raw.lastIndexOf("/"), raw.lastIndexOf("\\"));
  const leaf = lastSlash >= 0 ? raw.slice(lastSlash + 1) : raw;
  const dot = leaf.lastIndexOf(".");
  const baseRaw = dot > 0 ? leaf.slice(0, dot) : leaf;
  const sanitized = baseRaw
    .replace(/[<>:"/\\|?*\u0000-\u001f]+/g, " ")
    .replace(/\s+/g, " ")
    .trim();
  const cleaned = sanitized || "Untitled";
  if (/^notes\s*-\s*/i.test(cleaned)) {
    return `${cleaned}.md`;
  }
  return `Notes - ${cleaned}.md`;
}

/**
 * Filters, excludes the active left-pane document, and deduplicates companion document candidates.
 */
export function filterCompanionDocs(
  items: CompanionDocCandidate[],
  query: string,
  excludeFileId?: string,
): CompanionDocCandidate[] {
  const q = query.trim().toLowerCase();
  const seen = new Set<string>();
  const out: CompanionDocCandidate[] = [];

  for (const item of items) {
    if (!item || !item.id || seen.has(item.id)) {
      continue;
    }
    if (excludeFileId && item.id === excludeFileId) {
      continue;
    }
    if (!isCompanionReadableFileName(item.name)) {
      continue;
    }
    if (q) {
      const hay = `${item.name} ${item.virtualPath} ${item.subtitle ?? ""}`.toLowerCase();
      if (!hay.includes(q)) {
        continue;
      }
    }
    seen.add(item.id);
    out.push(item);
  }
  return out;
}

export function readSavedSplitRatio(storage?: Pick<Storage, "getItem">): number {
  try {
    const store = storage ?? (typeof window !== "undefined" ? window.localStorage : undefined);
    const raw = store?.getItem(SPLIT_RATIO_STORAGE_KEY);
    if (!raw) {
      return SPLIT_RATIO_DEFAULT;
    }
    return clampSplitRatio(Number.parseFloat(raw));
  } catch {
    return SPLIT_RATIO_DEFAULT;
  }
}

export function saveSplitRatio(ratio: number, storage?: Pick<Storage, "setItem">): number {
  const clamped = clampSplitRatio(ratio);
  try {
    const store = storage ?? (typeof window !== "undefined" ? window.localStorage : undefined);
    store?.setItem(SPLIT_RATIO_STORAGE_KEY, String(clamped));
  } catch {
    // Ignore storage quota / privacy mode errors.
  }
  return clamped;
}

export function buildNewReadingNoteTemplate(sourceFileName: string): string {
  const base = deriveReadingNoteFilename(sourceFileName)
    .replace(/^Notes\s*-\s*/i, "")
    .replace(/\.md$/i, "");
  return `# ${base}\n\n> Source: \`${sourceFileName}\`\n\n## Key Takeaways\n\n- \n\n## Questions & Follow-ups\n\n- \n`;
}
