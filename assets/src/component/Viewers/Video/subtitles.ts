import type { FileResponse } from "../../../api/explorer.ts";

export const SUPPORTED_SUBTITLE_EXTS = ["vtt", "srt", "ass", "ssa"] as const;
export type SupportedSubtitleExt = (typeof SUPPORTED_SUBTITLE_EXTS)[number];

export type SubtitleMatchKind = "exact" | "prefix" | "folder";

export interface SubtitleTrackOption {
  file: FileResponse;
  ext: SupportedSubtitleExt;
  matchKind: SubtitleMatchKind;
  langHint?: string;
  label: string;
}

function getFileExtLower(name: string): string {
  const idx = name.lastIndexOf(".");
  if (idx <= 0 || idx === name.length - 1) {
    return "";
  }
  return name.slice(idx + 1).toLowerCase();
}

function getFileStem(name: string): string {
  const idx = name.lastIndexOf(".");
  return idx > 0 ? name.slice(0, idx) : name;
}

function getUriParent(path?: string): string {
  if (!path) {
    return "";
  }
  const clean = path.split("?")[0].replace(/\/+$/, "");
  const lastSlash = clean.lastIndexOf("/");
  return lastSlash > 0 ? clean.slice(0, lastSlash) : "";
}

export function isSupportedSubtitleExt(ext: string): ext is SupportedSubtitleExt {
  return ext === "vtt" || ext === "srt" || ext === "ass" || ext === "ssa";
}

function normalizeSrtTimeToken(token: string): string | null {
  const m = token.trim().match(/^(?:(\d{1,2}):)?(\d{1,2}):(\d{1,2})[.,](\d{1,3})$/);
  if (!m) {
    return null;
  }
  const hrs = (m[1] ?? "0").padStart(2, "0");
  const mins = m[2].padStart(2, "0");
  const secs = m[3].padStart(2, "0");
  const ms = m[4].padEnd(3, "0").slice(0, 3);
  return `${hrs}:${mins}:${secs}.${ms}`;
}

function normalizeAssTimeToMs(token: string): number | null {
  const m = token.trim().match(/^(\d{1,2}):(\d{1,2}):(\d{1,2})(?:[.,](\d{1,3}))?$/);
  if (!m) {
    return null;
  }
  const hrs = Number(m[1]);
  const mins = Number(m[2]);
  const secs = Number(m[3]);
  const fracRaw = m[4] ?? "0";
  const ms =
    fracRaw.length === 3
      ? Number(fracRaw)
      : fracRaw.length === 2
        ? Number(fracRaw) * 10
        : Number(fracRaw) * 100;
  return ((hrs * 60 + mins) * 60 + secs) * 1000 + ms;
}

function formatMsAsVttTime(totalMs: number): string {
  const safe = Math.max(0, Math.round(totalMs));
  const hrs = Math.floor(safe / 3600000);
  const mins = Math.floor((safe % 3600000) / 60000);
  const secs = Math.floor((safe % 60000) / 1000);
  const ms = safe % 1000;
  return `${String(hrs).padStart(2, "0")}:${String(mins).padStart(2, "0")}:${String(secs).padStart(2, "0")}.${String(ms).padStart(3, "0")}`;
}

function sanitizeSubtitleLine(line: string): string {
  return line
    .replace(/<\s*\/?\s*script[^>]*>/gi, "")
    .replace(/\{\\[^}]*\}/g, "")
    .trimEnd();
}

/**
 * Converts SubRip (.srt) text into standard WebVTT.
 */
export function convertSrtToVtt(rawSrt: string): string {
  const normalized = rawSrt.replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n").trim();
  if (!normalized) {
    return "WEBVTT\n\n";
  }

  const blocks = normalized.split(/\n{2,}/);
  const cues: string[] = [];

  for (const block of blocks) {
    const lines = block.split("\n");
    let timeLineIdx = -1;
    for (let i = 0; i < lines.length; i++) {
      if (lines[i].includes("-->")) {
        timeLineIdx = i;
        break;
      }
    }
    if (timeLineIdx < 0) {
      continue;
    }

    const timeLine = lines[timeLineIdx].trim();
    const arrowMatch = timeLine.match(/^([^\s]+)\s*-->\s*([^\s]+)(.*)$/);
    if (!arrowMatch) {
      continue;
    }
    const start = normalizeSrtTimeToken(arrowMatch[1]);
    const end = normalizeSrtTimeToken(arrowMatch[2]);
    if (!start || !end) {
      continue;
    }
    const settings = arrowMatch[3]?.trim() ? ` ${arrowMatch[3].trim()}` : "";
    const textLines = lines
      .slice(timeLineIdx + 1)
      .map(sanitizeSubtitleLine)
      .filter((l, idx, arr) => l !== "" || (idx > 0 && idx < arr.length - 1));
    if (textLines.length === 0) {
      continue;
    }
    cues.push(`${start} --> ${end}${settings}\n${textLines.join("\n")}`);
  }

  return cues.length > 0 ? `WEBVTT\n\n${cues.join("\n\n")}\n` : "WEBVTT\n\n";
}

function cleanAssDialogueText(raw: string): string {
  // Skip ASS vector drawing cues (\p1 ... \p0).
  if (/\{[^}]*\\p[1-9][^}]*\}/.test(raw)) {
    return "";
  }
  let text = raw
    .replace(/\\N/g, "\n")
    .replace(/\\n/g, "\n")
    .replace(/\\h/g, " ");

  text = text.replace(/\{([^}]*)\}/g, (_full, inner: string) => {
    const tags: string[] = [];
    if (/\\i1\b/.test(inner)) tags.push("<i>");
    if (/\\i0\b/.test(inner)) tags.push("</i>");
    if (/\\b1\b/.test(inner)) tags.push("<b>");
    if (/\\b0\b/.test(inner)) tags.push("</b>");
    if (/\\u1\b/.test(inner)) tags.push("<u>");
    if (/\\u0\b/.test(inner)) tags.push("</u>");
    return tags.join("");
  });

  text = text.replace(/<\s*\/?\s*script[^>]*>/gi, "");
  return text
    .split("\n")
    .map((line) => line.trim())
    .filter(Boolean)
    .join("\n");
}

function splitAssFields(payload: string, totalCols: number): string[] {
  if (totalCols <= 1) {
    return [payload];
  }
  const out: string[] = [];
  let start = 0;
  for (let i = 0; i < totalCols - 1; i++) {
    const commaIdx = payload.indexOf(",", start);
    if (commaIdx < 0) {
      break;
    }
    out.push(payload.slice(start, commaIdx));
    start = commaIdx + 1;
  }
  out.push(payload.slice(start));
  return out;
}

/**
 * Converts SubStation Alpha (.ass / .ssa) dialogue events into standard WebVTT.
 */
export function convertAssToVtt(rawAss: string): string {
  const normalized = rawAss.replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n");
  const lines = normalized.split("\n");

  let inEvents = false;
  let formatCols = ["Layer", "Start", "End", "Style", "Name", "MarginL", "MarginR", "MarginV", "Effect", "Text"];
  let startIdx = 1;
  let endIdx = 2;
  let textIdx = 9;

  const parsedCues: Array<{ startMs: number; endMs: number; text: string }> = [];

  for (const rawLine of lines) {
    const line = rawLine.trim();
    if (!line || line.startsWith(";")) {
      continue;
    }
    if (line.startsWith("[") && line.endsWith("]")) {
      inEvents = line.toLowerCase() === "[events]";
      continue;
    }
    if (!inEvents) {
      continue;
    }

    const lower = line.toLowerCase();
    if (lower.startsWith("format:")) {
      formatCols = line
        .slice("format:".length)
        .split(",")
        .map((c) => c.trim().toLowerCase());
      const s = formatCols.indexOf("start");
      const e = formatCols.indexOf("end");
      const tx = formatCols.indexOf("text");
      if (s >= 0) startIdx = s;
      if (e >= 0) endIdx = e;
      if (tx >= 0) textIdx = tx;
      continue;
    }

    if (lower.startsWith("dialogue:")) {
      const payload = line.slice("dialogue:".length).trimStart();
      const cols = splitAssFields(payload, formatCols.length);
      if (cols.length <= Math.max(startIdx, endIdx, textIdx)) {
        continue;
      }
      const startMs = normalizeAssTimeToMs(cols[startIdx]);
      const endMs = normalizeAssTimeToMs(cols[endIdx]);
      if (startMs === null || endMs === null || endMs <= startMs) {
        continue;
      }
      const cleaned = cleanAssDialogueText(cols[textIdx]);
      if (!cleaned) {
        continue;
      }
      parsedCues.push({ startMs, endMs, text: cleaned });
    }
  }

  parsedCues.sort((a, b) => a.startMs - b.startMs || a.endMs - b.endMs);
  if (parsedCues.length === 0) {
    return "WEBVTT\n\n";
  }

  const cueBlocks = parsedCues.map(
    (c) => `${formatMsAsVttTime(c.startMs)} --> ${formatMsAsVttTime(c.endMs)}\n${c.text}`,
  );
  return `WEBVTT\n\n${cueBlocks.join("\n\n")}\n`;
}

/**
 * Converts .srt, .ass, .ssa, or .vtt content into normalized WebVTT text.
 */
export function convertSubtitleToVtt(rawContent: string, ext: string): string {
  const normalizedExt = ext.toLowerCase().replace(/^\./, "");
  if (normalizedExt === "srt") {
    return convertSrtToVtt(rawContent);
  }
  if (normalizedExt === "ass" || normalizedExt === "ssa") {
    return convertAssToVtt(rawContent);
  }
  const clean = rawContent.replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n").trimStart();
  if (/^WEBVTT(?:\s|$)/i.test(clean)) {
    return clean.endsWith("\n") ? clean : `${clean}\n`;
  }
  return `WEBVTT\n\n${clean}\n`;
}

const SEPARATORS = new Set([".", "-", "_", " ", "[", "("]);

/**
 * Extracts a clean track label and optional language hint from a sibling subtitle filename.
 */
export function extractSubtitleTrackLabel(videoName: string, subtitleName: string): {
  matchKind: SubtitleMatchKind;
  langHint?: string;
  label: string;
} {
  const ext = getFileExtLower(subtitleName).toUpperCase();
  const videoStem = getFileStem(videoName);
  const subStem = getFileStem(subtitleName);
  const videoStemLower = videoStem.toLowerCase();
  const subStemLower = subStem.toLowerCase();

  if (subStemLower === videoStemLower) {
    return {
      matchKind: "exact",
      label: ext ? `${ext}` : subtitleName,
    };
  }

  if (subStemLower.startsWith(videoStemLower) && subStem.length > videoStem.length) {
    const nextChar = subStem[videoStem.length];
    if (SEPARATORS.has(nextChar)) {
      const rawSuffix = subStem
        .slice(videoStem.length)
        .replace(/^[\s._\-()\[\]]+/, "")
        .replace(/[\]()\s]+$/, "")
        .trim();
      const langHint = rawSuffix || undefined;
      return {
        matchKind: "prefix",
        langHint,
        label: langHint ? `${langHint} · ${ext}` : `${subtitleName}`,
      };
    }
  }

  return {
    matchKind: "folder",
    label: subtitleName,
  };
}

const MATCH_RANK: Record<SubtitleMatchKind, number> = {
  exact: 0,
  prefix: 1,
  folder: 2,
};

const EXT_RANK: Record<SupportedSubtitleExt, number> = {
  vtt: 0,
  srt: 1,
  ass: 2,
  ssa: 3,
};

/**
 * Finds and ranks subtitle files in the same directory as the playing video.
 */
export function matchSiblingSubtitles(
  videoFile: Pick<FileResponse, "name" | "path">,
  candidates: FileResponse[] | undefined,
): SubtitleTrackOption[] {
  if (!videoFile?.name || !candidates || candidates.length === 0) {
    return [];
  }
  const videoParent = getUriParent(videoFile.path);
  const out: SubtitleTrackOption[] = [];

  for (const cand of candidates) {
    if (!cand?.name) continue;
    const ext = getFileExtLower(cand.name);
    if (!isSupportedSubtitleExt(ext)) continue;

    // If paths are available, restrict to files in the same directory so search results don't leak across folders.
    if (videoParent && cand.path) {
      const candParent = getUriParent(cand.path);
      if (candParent && candParent !== videoParent) {
        continue;
      }
    }

    const meta = extractSubtitleTrackLabel(videoFile.name, cand.name);
    out.push({
      file: cand,
      ext,
      matchKind: meta.matchKind,
      langHint: meta.langHint,
      label: meta.label,
    });
  }

  out.sort((a, b) => {
    const rankDiff = MATCH_RANK[a.matchKind] - MATCH_RANK[b.matchKind];
    if (rankDiff !== 0) return rankDiff;
    const extDiff = EXT_RANK[a.ext] - EXT_RANK[b.ext];
    if (extDiff !== 0) return extDiff;
    return a.file.name.localeCompare(b.file.name);
  });

  return out;
}

/**
 * Picks the best auto-mounted subtitle track (exact/prefix match only, preferring current UI language).
 */
export function pickPreferredSubtitle(
  tracks: SubtitleTrackOption[],
  uiLanguage?: string,
): SubtitleTrackOption | null {
  const autoCandidates = tracks.filter((t) => t.matchKind === "exact" || t.matchKind === "prefix");
  if (autoCandidates.length === 0) {
    return null;
  }

  const lang = (uiLanguage ?? "").toLowerCase();
  const langTokens: string[] = [];
  if (lang.startsWith("zh-tw") || lang.startsWith("zh-hk")) {
    langTokens.push("zh-tw", "zh-hk", "cht", "tc", "hant", "zh");
  } else if (lang.startsWith("zh")) {
    langTokens.push("zh-cn", "chs", "sc", "hans", "zh", "cn");
  } else if (lang.startsWith("ja")) {
    langTokens.push("ja", "jp", "jpn");
  } else if (lang.startsWith("en")) {
    langTokens.push("en", "eng");
  }

  if (langTokens.length > 0) {
    const langMatched = autoCandidates.find((t) => {
      const hint = (t.langHint ?? "").toLowerCase();
      return hint !== "" && langTokens.some((tok) => hint === tok || hint.includes(tok));
    });
    if (langMatched) {
      return langMatched;
    }
  }

  return autoCandidates[0];
}
