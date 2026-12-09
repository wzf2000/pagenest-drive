export interface BatchRenameFileInput {
  id: string;
  name: string;
  path: string;
  type: number; // 0 = file, 1 = folder
  updated_at?: string;
  created_at?: string;
}

export interface BatchRenameOptions {
  find: string;
  replace: string;
  useRegex: boolean;
  caseSensitive: boolean;
  prefix: string;
  suffix: string;
  preserveExtension: boolean;
  startNumber: number;
  step: number;
  dateSource: "now" | "modified";
}

export type BatchRenameItemStatus = "ready" | "unchanged" | "conflict" | "invalid";

export interface BatchRenamePreviewItem {
  id: string;
  oldPath: string;
  oldName: string;
  newName: string;
  changed: boolean;
  status: BatchRenameItemStatus;
  error?: string;
}

export interface BatchRenamePlan {
  items: BatchRenamePreviewItem[];
  executionOrder: BatchRenamePreviewItem[];
  regexError?: string;
  changedCount: number;
  conflictCount: number;
  invalidCount: number;
  hasCycleConflict: boolean;
}

const ILLEGAL_CHARS_RE = /[\\/:*?"<>|]/;
const ZERO_PAD_TOKEN_RE = /\{(0+)(1?)\}/g;

const pad2 = (n: number): string => String(n).padStart(2, "0");

export function splitNameParts(name: string, isFolder: boolean, preserveExtension: boolean): { stem: string; ext: string } {
  if (isFolder || !preserveExtension) {
    return { stem: name, ext: "" };
  }
  const dot = name.lastIndexOf(".");
  if (dot <= 0) {
    return { stem: name, ext: "" };
  }
  return {
    stem: name.slice(0, dot),
    ext: name.slice(dot),
  };
}

export function renderRenameTemplate(
  template: string,
  seqNumber: number,
  stem: string,
  extNoDot: string,
  date: Date,
): string {
  if (!template) {
    return "";
  }
  const yyyy = String(date.getFullYear());
  const mm = pad2(date.getMonth() + 1);
  const dd = pad2(date.getDate());

  let out = template
    .replace(/\{YYYY\}/g, yyyy)
    .replace(/\{MM\}/g, mm)
    .replace(/\{DD\}/g, dd)
    .replace(/\{name\}/g, stem)
    .replace(/\{ext\}/g, extNoDot)
    .replace(/\{n\}/g, String(seqNumber));

  out = out.replace(ZERO_PAD_TOKEN_RE, (_full, zeros: string, one: string) => {
    const width = zeros.length + one.length;
    return String(seqNumber).padStart(width, "0");
  });
  return out;
}

export function validateSingleFileName(name: string): string | undefined {
  if (!name || name.length === 0 || name.length > 255) {
    return "length";
  }
  if (name === "." || name === "..") {
    return "reserved";
  }
  if (ILLEGAL_CHARS_RE.test(name)) {
    return "illegal_chars";
  }
  return undefined;
}

export function buildBatchRenamePlan(
  files: BatchRenameFileInput[],
  options: BatchRenameOptions,
  existingSiblingNames: Iterable<string> = [],
  now: Date = new Date(),
): BatchRenamePlan {
  let compiledRegex: RegExp | null = null;
  let regexError: string | undefined;

  if (options.find && options.useRegex) {
    try {
      compiledRegex = new RegExp(options.find, options.caseSensitive ? "g" : "gi");
    } catch (err) {
      regexError = err instanceof Error ? err.message : "Invalid regular expression";
    }
  }

  const startNum = Number.isFinite(options.startNumber) ? Math.floor(options.startNumber) : 1;
  const stepNum = Number.isFinite(options.step) && options.step !== 0 ? Math.floor(options.step) : 1;

  const rawItems: BatchRenamePreviewItem[] = files.map((file, idx) => {
    const isFolder = file.type === 1;
    const { stem, ext } = splitNameParts(file.name, isFolder, options.preserveExtension);
    const extNoDot = ext.startsWith(".") ? ext.slice(1) : "";
    const seq = startNum + idx * stepNum;

    let itemDate = now;
    if (options.dateSource === "modified" && file.updated_at) {
      const parsed = new Date(file.updated_at);
      if (!Number.isNaN(parsed.getTime())) {
        itemDate = parsed;
      }
    }

    let nextStem = stem;
    if (options.find && !regexError) {
      const renderedReplace = renderRenameTemplate(options.replace, seq, stem, extNoDot, itemDate);
      if (options.useRegex && compiledRegex) {
        compiledRegex.lastIndex = 0;
        nextStem = nextStem.replace(compiledRegex, renderedReplace);
      } else if (options.caseSensitive) {
        nextStem = nextStem.split(options.find).join(renderedReplace);
      } else {
        const escaped = options.find.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
        nextStem = nextStem.replace(new RegExp(escaped, "gi"), renderedReplace);
      }
    }

    const renderedPrefix = renderRenameTemplate(options.prefix, seq, nextStem, extNoDot, itemDate);
    const renderedSuffix = renderRenameTemplate(options.suffix, seq, nextStem, extNoDot, itemDate);
    const newName = `${renderedPrefix}${nextStem}${renderedSuffix}${ext}`;
    const changed = newName !== file.name;

    const invalidReason = changed ? validateSingleFileName(newName) : undefined;
    const status: BatchRenameItemStatus = invalidReason
      ? "invalid"
      : changed
        ? "ready"
        : "unchanged";

    return {
      id: file.id,
      oldPath: file.path,
      oldName: file.name,
      newName,
      changed,
      status,
      error: invalidReason,
    };
  });

  // Track occupied names in the target folder excluding files whose names are moving away.
  const movingOldNames = new Set(rawItems.filter((it) => it.changed).map((it) => it.oldName));
  const staticOccupied = new Set<string>();
  for (const sibling of existingSiblingNames) {
    if (!movingOldNames.has(sibling)) {
      staticOccupied.add(sibling);
    }
  }

  const targetCounts = new Map<string, number>();
  for (const it of rawItems) {
    if (it.status !== "invalid") {
      targetCounts.set(it.newName, (targetCounts.get(it.newName) ?? 0) + 1);
    }
  }

  for (const it of rawItems) {
    if (!it.changed || it.status === "invalid") {
      continue;
    }
    if ((targetCounts.get(it.newName) ?? 0) > 1) {
      it.status = "conflict";
      it.error = "duplicate_target";
      continue;
    }
    if (staticOccupied.has(it.newName)) {
      it.status = "conflict";
      it.error = "existing_sibling";
    }
  }

  // Compute dependency-safe execution order (e.g. B->C before A->B) and flag swap cycles (A->B & B->A).
  const changedReady = rawItems.filter((it) => it.changed && it.status === "ready");
  const pendingByOld = new Map<string, BatchRenamePreviewItem>();
  for (const it of changedReady) {
    pendingByOld.set(it.oldName, it);
  }

  const executionOrder: BatchRenamePreviewItem[] = [];
  const remaining = new Set(changedReady);
  while (remaining.size > 0) {
    let progressed = false;
    for (const item of Array.from(remaining)) {
      const blocker = pendingByOld.get(item.newName);
      if (!blocker || blocker === item) {
        executionOrder.push(item);
        remaining.delete(item);
        pendingByOld.delete(item.oldName);
        progressed = true;
      }
    }
    if (!progressed) {
      break;
    }
  }

  let hasCycleConflict = false;
  if (remaining.size > 0) {
    hasCycleConflict = true;
    for (const item of remaining) {
      item.status = "conflict";
      item.error = "cycle_conflict";
    }
  }

  let changedCount = 0;
  let conflictCount = 0;
  let invalidCount = 0;
  for (const it of rawItems) {
    if (it.changed) changedCount++;
    if (it.status === "conflict") conflictCount++;
    if (it.status === "invalid") invalidCount++;
  }

  return {
    items: rawItems,
    executionOrder,
    regexError,
    changedCount,
    conflictCount,
    invalidCount,
    hasCycleConflict,
  };
}
