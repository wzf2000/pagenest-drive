export type SearchSyntaxChipKind = "ext" | "in" | "starred" | "size" | "after" | "before";

export interface SearchSyntaxChip {
  id: string;
  token: string;
  kind: SearchSyntaxChipKind;
  label: string;
  value: string;
  rawStart: number;
  rawEnd: number;
}

export interface ParsedSearchSyntax {
  keywords: string;
  ext: string[];
  inPath?: string;
  starred?: boolean;
  minSize?: number;
  maxSize?: number;
  maxSizeZero?: boolean;
  after?: string;
  before?: string;
  chips: SearchSyntaxChip[];
}

export interface SearchSyntaxSuggestion {
  token: string;
  kind: SearchSyntaxChipKind;
  labelKey: string;
  defaultLabel: string;
}

export const SEARCH_SYNTAX_SUGGESTIONS: SearchSyntaxSuggestion[] = [
  { token: "ext:pdf", kind: "ext", labelKey: "application:searchSyntax.suggestPdf", defaultLabel: "ext:pdf" },
  { token: "ext:md", kind: "ext", labelKey: "application:searchSyntax.suggestMd", defaultLabel: "ext:md" },
  { token: "starred:true", kind: "starred", labelKey: "application:searchSyntax.suggestStarred", defaultLabel: "starred:true" },
  { token: "size:>10mb", kind: "size", labelKey: "application:searchSyntax.suggestSize", defaultLabel: "size:>10mb" },
  { token: "in:/", kind: "in", labelKey: "application:searchSyntax.suggestPath", defaultLabel: "in:/" },
  { token: "after:2026-01-01", kind: "after", labelKey: "application:searchSyntax.suggestAfter", defaultLabel: "after:2026-01-01" },
];

const EXT_TOKEN_RE = /^[a-z0-9_-]{1,16}$/;
const SIZE_TOKEN_RE = /^(>=|<=|>|<|=)?(\d+(?:\.\d+)?)(b|kb|mb|gb)?$/i;
const DATE_DAY_RE = /^\d{4}-\d{2}-\d{2}$/;
const DATE_MONTH_RE = /^\d{4}-\d{2}$/;

interface RawToken {
  raw: string;
  value: string;
  start: number;
  end: number;
}

function tokenizeInput(input: string): RawToken[] {
  const tokens: RawToken[] = [];
  const n = input.length;
  let i = 0;
  while (i < n) {
    while (i < n && /\s/.test(input[i])) i++;
    if (i >= n) break;
    const start = i;
    let value = "";
    let quote = "";
    while (i < n) {
      const ch = input[i];
      if (quote) {
        if (ch === quote) {
          quote = "";
          i++;
          continue;
        }
        value += ch;
        i++;
        continue;
      }
      if (ch === '"' || ch === "'") {
        quote = ch;
        i++;
        continue;
      }
      if (/\s/.test(ch)) {
        break;
      }
      value += ch;
      i++;
    }
    const end = i;
    if (value.trim()) {
      tokens.push({
        raw: input.slice(start, end),
        value: value.trim(),
        start,
        end,
      });
    }
  }
  return tokens;
}

function parseExtValue(val: string): string[] | null {
  const parts = val.split(",");
  const out: string[] = [];
  for (const p of parts) {
    const clean = p.trim().toLowerCase().replace(/^\.+/, "");
    if (!clean || !EXT_TOKEN_RE.test(clean)) {
      return null;
    }
    out.push(clean);
  }
  return out.length > 0 ? out : null;
}

function normalizeFilterPath(raw: string): string | null {
  let v = raw.trim();
  if (!v || v.length > 256 || v.includes("\\") || /[\x00-\x1f]/.test(v)) {
    return null;
  }
  const segs = v.split("/");
  if (segs.some((s) => s === "..")) {
    return null;
  }
  if (!v.startsWith("/")) {
    v = `/${v}`;
  }
  const normSegs: string[] = [];
  for (const seg of v.split("/")) {
    if (!seg || seg === ".") continue;
    normSegs.push(seg);
  }
  const cleaned = normSegs.length === 0 ? "/" : `/${normSegs.join("/")}`;
  const lower = cleaned.toLowerCase();
  if (lower === "/vault" || lower.startsWith("/vault/")) {
    return null;
  }
  return cleaned;
}

function parseSizeValue(raw: string): { minSize?: number; maxSize?: number; maxSizeZero?: boolean } | null {
  const m = raw.trim().match(SIZE_TOKEN_RE);
  if (!m) return null;
  const op = m[1] ?? "";
  const num = Number.parseFloat(m[2]);
  if (!Number.isFinite(num) || num < 0) return null;
  const unit = (m[3] ?? "b").toLowerCase();
  const mult = unit === "gb" ? 1024 ** 3 : unit === "mb" ? 1024 ** 2 : unit === "kb" ? 1024 : 1;
  const bytes = Math.round(num * mult);
  if (!Number.isFinite(bytes)) return null;

  switch (op) {
    case ">":
      return { minSize: bytes + 1 };
    case ">=":
      return { minSize: bytes };
    case "<":
      if (bytes <= 1) return bytes === 1 ? { maxSizeZero: true } : null;
      return { maxSize: bytes - 1 };
    case "<=":
      return bytes === 0 ? { maxSizeZero: true } : { maxSize: bytes };
    case "":
    case "=":
      return bytes === 0 ? { maxSizeZero: true } : { minSize: bytes, maxSize: bytes };
    default:
      return null;
  }
}

function isValidDateBound(raw: string): string | null {
  const v = raw.trim();
  if (DATE_DAY_RE.test(v)) {
    const [y, m, d] = v.split("-").map((n) => Number.parseInt(n, 10));
    const dt = new Date(Date.UTC(y, m - 1, d));
    if (dt.getUTCFullYear() === y && dt.getUTCMonth() === m - 1 && dt.getUTCDate() === d) {
      return v;
    }
    return null;
  }
  if (DATE_MONTH_RE.test(v)) {
    const [y, m] = v.split("-").map((n) => Number.parseInt(n, 10));
    if (m >= 1 && m <= 12) {
      return v;
    }
    return null;
  }
  return null;
}

export function parseSearchSyntax(raw: string): ParsedSearchSyntax {
  const trimmed = (raw ?? "").slice(0, 512);
  const tokens = tokenizeInput(trimmed).slice(0, 32);

  const keywords: string[] = [];
  const ext: string[] = [];
  const extSeen = new Set<string>();
  const chips: SearchSyntaxChip[] = [];

  let inPath: string | undefined;
  let starred: boolean | undefined;
  let minSize: number | undefined;
  let maxSize: number | undefined;
  let maxSizeZero = false;
  let after: string | undefined;
  let before: string | undefined;

  for (let idx = 0; idx < tokens.length; idx++) {
    const tok = tokens[idx];
    const colon = tok.value.indexOf(":");
    if (colon <= 0 || colon >= tok.value.length - 1) {
      keywords.push(tok.value);
      continue;
    }
    const key = tok.value.slice(0, colon).toLowerCase();
    const val = tok.value.slice(colon + 1).trim();

    let chip: SearchSyntaxChip | null = null;
    switch (key) {
      case "ext": {
        const parsedExts = parseExtValue(val);
        if (parsedExts) {
          for (const e of parsedExts) {
            if (!extSeen.has(e) && ext.length < 16) {
              extSeen.add(e);
              ext.push(e);
            }
          }
          chip = {
            id: `${idx}-${tok.start}`,
            token: tok.raw,
            kind: "ext",
            label: `ext:${parsedExts.join(",")}`,
            value: parsedExts.join(","),
            rawStart: tok.start,
            rawEnd: tok.end,
          };
        }
        break;
      }
      case "in": {
        const normalized = normalizeFilterPath(val);
        if (normalized) {
          inPath = normalized;
          chip = {
            id: `${idx}-${tok.start}`,
            token: tok.raw,
            kind: "in",
            label: `in:${normalized}`,
            value: normalized,
            rawStart: tok.start,
            rawEnd: tok.end,
          };
        }
        break;
      }
      case "starred": {
        const lv = val.toLowerCase();
        if (lv === "true" || lv === "1" || lv === "yes") {
          starred = true;
          chip = {
            id: `${idx}-${tok.start}`,
            token: tok.raw,
            kind: "starred",
            label: "starred:true",
            value: "true",
            rawStart: tok.start,
            rawEnd: tok.end,
          };
        } else if (lv === "false" || lv === "0" || lv === "no") {
          starred = false;
          chip = {
            id: `${idx}-${tok.start}`,
            token: tok.raw,
            kind: "starred",
            label: "starred:false",
            value: "false",
            rawStart: tok.start,
            rawEnd: tok.end,
          };
        }
        break;
      }
      case "is": {
        if (val.toLowerCase() === "starred") {
          starred = true;
          chip = {
            id: `${idx}-${tok.start}`,
            token: tok.raw,
            kind: "starred",
            label: "starred:true",
            value: "true",
            rawStart: tok.start,
            rawEnd: tok.end,
          };
        }
        break;
      }
      case "size": {
        const parsedSize = parseSizeValue(val);
        if (parsedSize) {
          if (parsedSize.minSize !== undefined && (minSize === undefined || parsedSize.minSize > minSize)) {
            minSize = parsedSize.minSize;
          }
          if (parsedSize.maxSizeZero) {
            maxSizeZero = true;
            maxSize = 0;
          } else if (parsedSize.maxSize !== undefined && !maxSizeZero && (maxSize === undefined || parsedSize.maxSize < maxSize)) {
            maxSize = parsedSize.maxSize;
          }
          chip = {
            id: `${idx}-${tok.start}`,
            token: tok.raw,
            kind: "size",
            label: `size:${val}`,
            value: val,
            rawStart: tok.start,
            rawEnd: tok.end,
          };
        }
        break;
      }
      case "after": {
        const valid = isValidDateBound(val);
        if (valid) {
          if (!after || valid > after) {
            after = valid;
          }
          chip = {
            id: `${idx}-${tok.start}`,
            token: tok.raw,
            kind: "after",
            label: `after:${valid}`,
            value: valid,
            rawStart: tok.start,
            rawEnd: tok.end,
          };
        }
        break;
      }
      case "before": {
        const valid = isValidDateBound(val);
        if (valid) {
          if (!before || valid < before) {
            before = valid;
          }
          chip = {
            id: `${idx}-${tok.start}`,
            token: tok.raw,
            kind: "before",
            label: `before:${valid}`,
            value: valid,
            rawStart: tok.start,
            rawEnd: tok.end,
          };
        }
        break;
      }
    }

    if (chip) {
      chips.push(chip);
    } else {
      keywords.push(tok.value);
    }
  }

  return {
    keywords: keywords.join(" ").trim(),
    ext,
    inPath,
    starred,
    minSize,
    maxSize,
    maxSizeZero: maxSizeZero || undefined,
    after,
    before,
    chips,
  };
}

export function hasActiveSyntaxFilters(parsed: ParsedSearchSyntax): boolean {
  return (
    parsed.ext.length > 0 ||
    Boolean(parsed.inPath) ||
    parsed.starred !== undefined ||
    (parsed.minSize !== undefined && parsed.minSize > 0) ||
    (parsed.maxSize !== undefined && parsed.maxSize > 0) ||
    Boolean(parsed.maxSizeZero) ||
    Boolean(parsed.after) ||
    Boolean(parsed.before)
  );
}

export function removeSyntaxChip(raw: string, chip: SearchSyntaxChip): string {
  const before = raw.slice(0, chip.rawStart);
  const after = raw.slice(chip.rawEnd);
  return `${before} ${after}`.replace(/\s+/g, " ").trim();
}

export function insertSyntaxSnippet(raw: string, snippet: string): string {
  const cleanSnippet = snippet.trim();
  const base = raw.trim();
  if (!base) {
    return `${cleanSnippet} `;
  }
  const existing = base.split(/\s+/);
  if (existing.some((t) => t.toLowerCase() === cleanSnippet.toLowerCase())) {
    return `${base} `;
  }
  return `${base} ${cleanSnippet} `;
}
