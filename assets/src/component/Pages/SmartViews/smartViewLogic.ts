import type { CreateSmartViewInput, SmartViewDTO, SmartViewQuery } from "../../../api/extSearch.ts";
import { normalizeExtensionInput } from "../../FileManager/Search/fullTextHighlight.ts";

export interface SmartViewMetadataRow {
  key: string;
  value: string;
}

export interface SmartViewFormState {
  name: string;
  icon: string;
  color: string;
  pinned: boolean;
  keyword: string;
  fullText: boolean;
  extensionsText: string;
  category: string;
  minSizeMB: string;
  maxSizeMB: string;
  modifiedDays: string;
  tagsText: string;
  metadataRows: SmartViewMetadataRow[];
  sortBy: string;
  sortDirection: string;
}

export const SMART_VIEW_DEFAULT_COLORS = [
  "#355848",
  "#2F5D62",
  "#8C5A2B",
  "#9A3B3B",
  "#4C5B6E",
  "#5B4E77",
];

export function createDefaultSmartViewFormState(): SmartViewFormState {
  return {
    name: "",
    icon: "filter",
    color: "#355848",
    pinned: true,
    keyword: "",
    fullText: false,
    extensionsText: "",
    category: "",
    minSizeMB: "",
    maxSizeMB: "",
    modifiedDays: "",
    tagsText: "",
    metadataRows: [],
    sortBy: "updated_at",
    sortDirection: "desc",
  };
}

export function smartViewDTOToFormState(view?: SmartViewDTO | null): SmartViewFormState {
  if (!view) {
    return createDefaultSmartViewFormState();
  }
  const q = view.query ?? {};
  const metadataRows: SmartViewMetadataRow[] = Object.entries(q.metadata ?? {}).map(([key, value]) => ({
    key,
    value,
  }));
  return {
    name: view.name ?? "",
    icon: view.icon || "filter",
    color: view.color || "#355848",
    pinned: Boolean(view.pinned),
    keyword: q.keyword ?? "",
    fullText: Boolean(q.full_text),
    extensionsText: (q.extensions ?? []).join(", "),
    category: q.category ?? "",
    minSizeMB: q.min_size && q.min_size > 0 ? formatBytesAsMBInput(q.min_size) : "",
    maxSizeMB: q.max_size && q.max_size > 0 ? formatBytesAsMBInput(q.max_size) : "",
    modifiedDays: q.modified_days && q.modified_days > 0 ? String(q.modified_days) : "",
    tagsText: (q.tags ?? []).join(", "),
    metadataRows,
    sortBy: q.sort_by || "updated_at",
    sortDirection: q.sort_direction || "desc",
  };
}

function formatBytesAsMBInput(bytes: number): string {
  const mb = bytes / (1024 * 1024);
  if (Number.isInteger(mb)) {
    return String(mb);
  }
  return mb.toFixed(2).replace(/\.?0+$/, "");
}

export function normalizeTagInput(raw: string): string[] {
  if (!raw) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[\n,;]+/)) {
    const trimmed = part.trim().replace(/^tag:/i, "").trim();
    if (trimmed && !seen.has(trimmed)) {
      seen.add(trimmed);
      out.push(trimmed);
    }
  }
  return out;
}

export interface SmartViewSerializationResult {
  valid: boolean;
  error?: "name_required" | "name_too_long" | "negative_bound" | "min_exceeds_max";
  payload?: CreateSmartViewInput;
  query?: SmartViewQuery;
}

export function serializeSmartViewForm(form: SmartViewFormState, requireName = true): SmartViewSerializationResult {
  const name = form.name.trim();
  if (requireName && !name) {
    return { valid: false, error: "name_required" };
  }
  if (name.length > 64) {
    return { valid: false, error: "name_too_long" };
  }

  let minSize = 0;
  if (form.minSizeMB.trim()) {
    const parsedMin = Number(form.minSizeMB.trim());
    if (!Number.isFinite(parsedMin) || parsedMin < 0) {
      return { valid: false, error: "negative_bound" };
    }
    minSize = Math.round(parsedMin * 1024 * 1024);
  }

  let maxSize = 0;
  if (form.maxSizeMB.trim()) {
    const parsedMax = Number(form.maxSizeMB.trim());
    if (!Number.isFinite(parsedMax) || parsedMax < 0) {
      return { valid: false, error: "negative_bound" };
    }
    maxSize = Math.round(parsedMax * 1024 * 1024);
  }

  if (minSize > 0 && maxSize > 0 && minSize > maxSize) {
    return { valid: false, error: "min_exceeds_max" };
  }

  let modifiedDays = 0;
  if (form.modifiedDays.trim()) {
    const parsedDays = Number(form.modifiedDays.trim());
    if (!Number.isFinite(parsedDays) || parsedDays < 0) {
      return { valid: false, error: "negative_bound" };
    }
    modifiedDays = Math.floor(parsedDays);
  }

  const extensions = normalizeExtensionInput(form.extensionsText);
  const tags = normalizeTagInput(form.tagsText);
  const metadata: Record<string, string> = {};
  for (const row of form.metadataRows ?? []) {
    const key = row.key.trim();
    if (!key) continue;
    metadata[key] = row.value.trim();
  }

  const query: SmartViewQuery = {
    ...(form.keyword.trim() ? { keyword: form.keyword.trim() } : {}),
    ...(form.fullText ? { full_text: true } : {}),
    ...(extensions.length > 0 ? { extensions } : {}),
    ...(form.category.trim() ? { category: form.category.trim().toLowerCase() } : {}),
    ...(minSize > 0 ? { min_size: minSize } : {}),
    ...(maxSize > 0 ? { max_size: maxSize } : {}),
    ...(modifiedDays > 0 ? { modified_days: modifiedDays } : {}),
    ...(tags.length > 0 ? { tags } : {}),
    ...(Object.keys(metadata).length > 0 ? { metadata } : {}),
    sort_by: form.sortBy || "updated_at",
    sort_direction: form.sortDirection || "desc",
  };

  return {
    valid: true,
    query,
    payload: {
      name,
      icon: form.icon.trim() || "filter",
      color: form.color.trim() || "#355848",
      pinned: Boolean(form.pinned),
      query,
    },
  };
}
