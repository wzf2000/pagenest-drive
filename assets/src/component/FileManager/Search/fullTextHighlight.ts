export interface SnippetSegment {
  text: string;
  highlighted: boolean;
}

const ENTITY_MAP: Record<string, string> = {
  "&lt;": "<",
  "&gt;": ">",
  "&amp;": "&",
  "&quot;": '"',
  "&#39;": "'",
  "&#34;": '"',
};

function decodeBasicEntities(input: string): string {
  return input.replace(/&(lt|gt|amp|quot);|&#3[49];/g, (m) => ENTITY_MAP[m] ?? m);
}

/**
 * Safely splits a backend-escaped snippet containing <mark>...</mark> tokens
 * into plain text segments so callers never use dangerouslySetInnerHTML.
 */
export function parseSnippetSegments(snippet?: string, fallbackText?: string): SnippetSegment[] {
  const raw = (snippet ?? "").trim();
  if (!raw) {
    const plain = (fallbackText ?? "").trim();
    return plain ? [{ text: plain, highlighted: false }] : [];
  }

  const segments: SnippetSegment[] = [];
  const tokenRegex = /<mark>([\s\S]*?)<\/mark>/gi;
  let lastIndex = 0;
  let match: RegExpExecArray | null;

  const pushSegment = (text: string, highlighted: boolean) => {
    if (!text) return;
    const prev = segments[segments.length - 1];
    if (prev && prev.highlighted === highlighted) {
      prev.text += text;
      return;
    }
    segments.push({ text, highlighted });
  };

  while ((match = tokenRegex.exec(raw)) !== null) {
    if (match.index > lastIndex) {
      const before = raw.slice(lastIndex, match.index).replace(/<[^>]+>/g, "");
      pushSegment(decodeBasicEntities(before), false);
    }
    const inner = match[1].replace(/<[^>]+>/g, "");
    pushSegment(decodeBasicEntities(inner), true);
    lastIndex = tokenRegex.lastIndex;
  }

  if (lastIndex < raw.length) {
    const tail = raw.slice(lastIndex).replace(/<[^>]+>/g, "");
    pushSegment(decodeBasicEntities(tail), false);
  }

  if (segments.length === 0 && fallbackText) {
    return [{ text: fallbackText, highlighted: false }];
  }
  return segments;
}

export interface FullTextFilterInput {
  q?: string;
  extText?: string;
  minSizeMB?: string;
  maxSizeMB?: string;
  days?: string;
  page?: number;
  pageSize?: number;
}

export function normalizeExtensionInput(raw?: string): string[] {
  if (!raw) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[\s,;]+/)) {
    const cleaned = part.trim().replace(/^\.+/, "").toLowerCase();
    if (cleaned && !seen.has(cleaned)) {
      seen.add(cleaned);
      out.push(cleaned);
    }
  }
  return out;
}

export function buildFullTextQueryParams(input: FullTextFilterInput): Record<string, string | number> {
  const params: Record<string, string | number> = {
    page: Math.max(1, input.page ?? 1),
    page_size: Math.min(100, Math.max(1, input.pageSize ?? 20)),
  };
  const q = input.q?.trim();
  if (q) {
    params.q = q;
  }
  const exts = normalizeExtensionInput(input.extText);
  if (exts.length > 0) {
    params.ext = exts.join(",");
  }
  const minMB = Number(input.minSizeMB ?? "");
  if (Number.isFinite(minMB) && minMB > 0) {
    params.min_size = Math.round(minMB * 1024 * 1024);
  }
  const maxMB = Number(input.maxSizeMB ?? "");
  if (Number.isFinite(maxMB) && maxMB > 0) {
    params.max_size = Math.round(maxMB * 1024 * 1024);
  }
  const days = Number(input.days ?? "");
  if (Number.isFinite(days) && days > 0) {
    params.days = Math.floor(days);
  }
  return params;
}
