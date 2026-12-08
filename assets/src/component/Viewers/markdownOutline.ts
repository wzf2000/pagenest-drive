export interface MarkdownHeadingItem {
  level: number;
  text: string;
  line: number;
  slug: string;
  occurrenceIndex: number;
}

export interface ReadingStats {
  words: number;
  cjkChars: number;
  minutes: number;
}

const FENCE_RE = /^\s{0,3}(`{3,}|~{3,})/;
const ATX_HEADING_RE = /^\s{0,3}(#{1,6})\s+(.+?)\s*$/;

export const stripInlineMarkdown = (raw: string): string => {
  return raw
    .replace(/\s+#+\s*$/, "")
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
    .replace(/`([^`]+)`/g, "$1")
    .replace(/(\*\*|__)(.*?)\1/g, "$2")
    .replace(/(\*|_)(.*?)\1/g, "$2")
    .replace(/~~(.*?)~~/g, "$1")
    .replace(/<[^>]+>/g, "")
    .trim();
};

export const slugifyHeading = (text: string): string => {
  const normalized = text
    .toLowerCase()
    .trim()
    .replace(/[^\p{L}\p{N}\s-]/gu, "")
    .replace(/\s+/g, "-")
    .replace(/-+/g, "-")
    .replace(/^-|-$/g, "");
  return normalized || "section";
};

export const extractMarkdownOutline = (markdown: string): MarkdownHeadingItem[] => {
  if (!markdown) {
    return [];
  }

  const lines = markdown.split(/\r?\n/);
  const items: MarkdownHeadingItem[] = [];
  const seenKeys = new Map<string, number>();

  let inFence = false;
  let fenceChar = "";
  let fenceLen = 0;

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];

    const fenceMatch = FENCE_RE.exec(line);
    if (fenceMatch) {
      const marker = fenceMatch[1];
      if (!inFence) {
        inFence = true;
        fenceChar = marker[0];
        fenceLen = marker.length;
        continue;
      }
      if (marker[0] === fenceChar && marker.length >= fenceLen && line.trim().replace(new RegExp(`^\\${fenceChar}+`), "").length === 0) {
        inFence = false;
        fenceChar = "";
        fenceLen = 0;
        continue;
      }
    }

    if (inFence) {
      continue;
    }

    const headingMatch = ATX_HEADING_RE.exec(line);
    if (!headingMatch) {
      continue;
    }

    const level = headingMatch[1].length;
    const text = stripInlineMarkdown(headingMatch[2]);
    if (!text) {
      continue;
    }

    const dedupeKey = `${level}:${text.toLowerCase()}`;
    const occurrenceIndex = seenKeys.get(dedupeKey) ?? 0;
    seenKeys.set(dedupeKey, occurrenceIndex + 1);

    const baseSlug = slugifyHeading(text);
    const slug = occurrenceIndex === 0 ? baseSlug : `${baseSlug}-${occurrenceIndex}`;

    items.push({
      level,
      text,
      line: i + 1,
      slug,
      occurrenceIndex,
    });
  }

  return items;
};

const CJK_RE = /[\u4e00-\u9fff\u3040-\u30ff\uac00-\ud7af]/g;
const LATIN_WORD_RE = /[A-Za-z0-9]+(?:['’-][A-Za-z0-9]+)*/g;

export const estimateReadingStats = (markdown: string): ReadingStats => {
  if (!markdown || !markdown.trim()) {
    return { words: 0, cjkChars: 0, minutes: 0 };
  }

  const cjkMatches = markdown.match(CJK_RE);
  const cjkChars = cjkMatches ? cjkMatches.length : 0;

  const withoutCjk = markdown.replace(CJK_RE, " ");
  const latinMatches = withoutCjk.match(LATIN_WORD_RE);
  const latinWords = latinMatches ? latinMatches.length : 0;

  const totalUnits = cjkChars + latinWords;
  if (totalUnits === 0) {
    return { words: 0, cjkChars: 0, minutes: 0 };
  }

  // ~350 CJK chars/min or ~220 Latin words/min
  const minutesFloat = cjkChars / 350 + latinWords / 220;
  return {
    words: totalUnits,
    cjkChars,
    minutes: Math.max(1, Math.round(minutesFloat)),
  };
};
