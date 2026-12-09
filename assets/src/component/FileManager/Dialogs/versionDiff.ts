export type DiffLineKind = "equal" | "insert" | "delete";

export interface DiffLineRow {
  kind: DiffLineKind;
  oldLineNumber: number | null;
  newLineNumber: number | null;
  text: string;
}

export interface DiffStats {
  additions: number;
  deletions: number;
  unchanged: number;
}

export interface LineDiffResult {
  rows: DiffLineRow[];
  stats: DiffStats;
  truncated: boolean;
}

export interface SplitDiffRow {
  left: { lineNumber: number; text: string; kind: "equal" | "delete" } | null;
  right: { lineNumber: number; text: string; kind: "equal" | "insert" } | null;
}

export type UnifiedHunkItem =
  | { type: "header"; oldStart: number; oldCount: number; newStart: number; newCount: number; label: string }
  | { type: "line"; row: DiffLineRow };

const TEXT_DIFF_EXTENSIONS = new Set([
  "md",
  "markdown",
  "mdx",
  "txt",
  "text",
  "log",
  "csv",
  "tsv",
  "json",
  "jsonc",
  "json5",
  "yaml",
  "yml",
  "toml",
  "ini",
  "conf",
  "cfg",
  "env",
  "properties",
  "xml",
  "svg",
  "html",
  "htm",
  "css",
  "scss",
  "sass",
  "less",
  "js",
  "jsx",
  "mjs",
  "cjs",
  "ts",
  "tsx",
  "py",
  "go",
  "rs",
  "java",
  "kt",
  "kts",
  "swift",
  "c",
  "cc",
  "cpp",
  "cxx",
  "h",
  "hpp",
  "cs",
  "php",
  "rb",
  "sh",
  "bash",
  "zsh",
  "fish",
  "ps1",
  "bat",
  "cmd",
  "sql",
  "lua",
  "r",
  "scala",
  "dart",
  "vue",
  "svelte",
  "astro",
  "dockerfile",
  "makefile",
  "gitignore",
  "gitattributes",
  "editorconfig",
]);

const TEXT_DIFF_FILENAMES = new Set(["dockerfile", "makefile", "license", "readme", "changelog", "notice", ".gitignore", ".env"]);

const MAX_LCS_CELLS = 4_000_000;

export function isTextDiffSupported(fileName: string): boolean {
  const base = (fileName ?? "").split(/[\\/]/).pop()?.trim().toLowerCase() ?? "";
  if (!base) {
    return false;
  }
  if (TEXT_DIFF_FILENAMES.has(base)) {
    return true;
  }
  const dot = base.lastIndexOf(".");
  if (dot < 0 || dot === base.length - 1) {
    return false;
  }
  return TEXT_DIFF_EXTENSIONS.has(base.slice(dot + 1));
}

export function looksLikeBinaryContent(bytes: ArrayBuffer | Uint8Array): boolean {
  const view = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  const sampleLen = Math.min(view.length, 4096);
  for (let i = 0; i < sampleLen; i++) {
    if (view[i] === 0) {
      return true;
    }
  }
  return false;
}

export function splitNormalizedLines(text: string): string[] {
  if (!text) {
    return [];
  }
  const normalized = text.replace(/\r\n/g, "\n").replace(/\r/g, "\n");
  const lines = normalized.split("\n");
  if (lines.length > 0 && lines[lines.length - 1] === "") {
    lines.pop();
  }
  return lines;
}

export function computeLineDiff(oldText: string, newText: string): LineDiffResult {
  const oldLines = splitNormalizedLines(oldText);
  const newLines = splitNormalizedLines(newText);

  let prefixLen = 0;
  while (
    prefixLen < oldLines.length &&
    prefixLen < newLines.length &&
    oldLines[prefixLen] === newLines[prefixLen]
  ) {
    prefixLen++;
  }

  let oldSuffixStart = oldLines.length;
  let newSuffixStart = newLines.length;
  while (
    oldSuffixStart > prefixLen &&
    newSuffixStart > prefixLen &&
    oldLines[oldSuffixStart - 1] === newLines[newSuffixStart - 1]
  ) {
    oldSuffixStart--;
    newSuffixStart--;
  }

  const rows: DiffLineRow[] = [];
  for (let i = 0; i < prefixLen; i++) {
    rows.push({
      kind: "equal",
      oldLineNumber: i + 1,
      newLineNumber: i + 1,
      text: oldLines[i],
    });
  }

  const midOld = oldLines.slice(prefixLen, oldSuffixStart);
  const midNew = newLines.slice(prefixLen, newSuffixStart);
  let truncated = false;

  if (midOld.length > 0 || midNew.length > 0) {
    if (midOld.length === 0) {
      for (let j = 0; j < midNew.length; j++) {
        rows.push({
          kind: "insert",
          oldLineNumber: null,
          newLineNumber: prefixLen + j + 1,
          text: midNew[j],
        });
      }
    } else if (midNew.length === 0) {
      for (let i = 0; i < midOld.length; i++) {
        rows.push({
          kind: "delete",
          oldLineNumber: prefixLen + i + 1,
          newLineNumber: null,
          text: midOld[i],
        });
      }
    } else if (midOld.length * midNew.length <= MAX_LCS_CELLS) {
      const n = midOld.length;
      const m = midNew.length;
      // Flat Int32Array DP matrix for minimal memory & fast cache locality.
      const stride = m + 1;
      const dp = new Int32Array((n + 1) * stride);
      for (let i = n - 1; i >= 0; i--) {
        const rowOff = i * stride;
        const nextRowOff = (i + 1) * stride;
        const lineA = midOld[i];
        for (let j = m - 1; j >= 0; j--) {
          if (lineA === midNew[j]) {
            dp[rowOff + j] = 1 + dp[nextRowOff + j + 1];
          } else {
            const down = dp[nextRowOff + j];
            const right = dp[rowOff + j + 1];
            dp[rowOff + j] = down >= right ? down : right;
          }
        }
      }

      let i = 0;
      let j = 0;
      while (i < n && j < m) {
        if (midOld[i] === midNew[j]) {
          rows.push({
            kind: "equal",
            oldLineNumber: prefixLen + i + 1,
            newLineNumber: prefixLen + j + 1,
            text: midOld[i],
          });
          i++;
          j++;
        } else if (dp[(i + 1) * stride + j] >= dp[i * stride + j + 1]) {
          rows.push({
            kind: "delete",
            oldLineNumber: prefixLen + i + 1,
            newLineNumber: null,
            text: midOld[i],
          });
          i++;
        } else {
          rows.push({
            kind: "insert",
            oldLineNumber: null,
            newLineNumber: prefixLen + j + 1,
            text: midNew[j],
          });
          j++;
        }
      }
      while (i < n) {
        rows.push({
          kind: "delete",
          oldLineNumber: prefixLen + i + 1,
          newLineNumber: null,
          text: midOld[i],
        });
        i++;
      }
      while (j < m) {
        rows.push({
          kind: "insert",
          oldLineNumber: null,
          newLineNumber: prefixLen + j + 1,
          text: midNew[j],
        });
        j++;
      }
    } else {
      // Safe O(N+M) fallback for extraordinarily large diffs (>4M cells).
      truncated = true;
      for (let i = 0; i < midOld.length; i++) {
        rows.push({
          kind: "delete",
          oldLineNumber: prefixLen + i + 1,
          newLineNumber: null,
          text: midOld[i],
        });
      }
      for (let j = 0; j < midNew.length; j++) {
        rows.push({
          kind: "insert",
          oldLineNumber: null,
          newLineNumber: prefixLen + j + 1,
          text: midNew[j],
        });
      }
    }
  }

  for (let k = 0; k < oldLines.length - oldSuffixStart; k++) {
    rows.push({
      kind: "equal",
      oldLineNumber: oldSuffixStart + k + 1,
      newLineNumber: newSuffixStart + k + 1,
      text: oldLines[oldSuffixStart + k],
    });
  }

  let additions = 0;
  let deletions = 0;
  let unchanged = 0;
  for (const r of rows) {
    if (r.kind === "insert") additions++;
    else if (r.kind === "delete") deletions++;
    else unchanged++;
  }

  return {
    rows,
    stats: { additions, deletions, unchanged },
    truncated,
  };
}

export function buildSplitDiffRows(rows: DiffLineRow[]): SplitDiffRow[] {
  const out: SplitDiffRow[] = [];
  let i = 0;
  while (i < rows.length) {
    const r = rows[i];
    if (r.kind === "equal") {
      out.push({
        left: { lineNumber: r.oldLineNumber!, text: r.text, kind: "equal" },
        right: { lineNumber: r.newLineNumber!, text: r.text, kind: "equal" },
      });
      i++;
      continue;
    }

    const delRun: DiffLineRow[] = [];
    const insRun: DiffLineRow[] = [];
    while (i < rows.length && rows[i].kind !== "equal") {
      if (rows[i].kind === "delete") {
        delRun.push(rows[i]);
      } else {
        insRun.push(rows[i]);
      }
      i++;
    }

    const maxLen = Math.max(delRun.length, insRun.length);
    for (let k = 0; k < maxLen; k++) {
      const d = delRun[k];
      const ins = insRun[k];
      out.push({
        left: d ? { lineNumber: d.oldLineNumber!, text: d.text, kind: "delete" } : null,
        right: ins ? { lineNumber: ins.newLineNumber!, text: ins.text, kind: "insert" } : null,
      });
    }
  }
  return out;
}

export function buildUnifiedHunks(rows: DiffLineRow[], contextLines = 3): UnifiedHunkItem[] {
  if (rows.length === 0) {
    return [];
  }
  const keep = new Uint8Array(rows.length);
  let hasChanges = false;
  for (let i = 0; i < rows.length; i++) {
    if (rows[i].kind !== "equal") {
      hasChanges = true;
      const start = Math.max(0, i - contextLines);
      const end = Math.min(rows.length - 1, i + contextLines);
      for (let k = start; k <= end; k++) {
        keep[k] = 1;
      }
    }
  }
  if (!hasChanges) {
    return [];
  }

  const out: UnifiedHunkItem[] = [];
  let idx = 0;
  while (idx < rows.length) {
    if (!keep[idx]) {
      idx++;
      continue;
    }
    const hunkStart = idx;
    while (idx < rows.length && keep[idx]) {
      idx++;
    }
    const hunkSlice = rows.slice(hunkStart, idx);
    let oldStart = 0;
    let newStart = 0;
    let oldCount = 0;
    let newCount = 0;
    for (const r of hunkSlice) {
      if (r.oldLineNumber !== null) {
        if (oldStart === 0) oldStart = r.oldLineNumber;
        oldCount++;
      }
      if (r.newLineNumber !== null) {
        if (newStart === 0) newStart = r.newLineNumber;
        newCount++;
      }
    }
    if (oldStart === 0) oldStart = 1;
    if (newStart === 0) newStart = 1;

    out.push({
      type: "header",
      oldStart,
      oldCount,
      newStart,
      newCount,
      label: `@@ -${oldStart},${oldCount} +${newStart},${newCount} @@`,
    });
    for (const r of hunkSlice) {
      out.push({ type: "line", row: r });
    }
  }
  return out;
}
