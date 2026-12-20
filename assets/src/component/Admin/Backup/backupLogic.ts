import type { SnapshotDiffItemDTO, SnapshotModuleDiffDTO } from "../../../api/extSnapshot.ts";

export const MAX_SNAPSHOT_FILE_BYTES = 5 * 1024 * 1024;

export interface ParsedSnapshotValidation {
  ok: boolean;
  error?: "empty" | "too_large" | "invalid_json" | "invalid_format" | "missing_schema";
  exportedAt?: string;
  schemaVersion?: string;
}

export function validateSnapshotJsonInput(raw: string, byteSize?: number): ParsedSnapshotValidation {
  const size = byteSize ?? raw.length;
  if (!raw || !raw.trim()) {
    return { ok: false, error: "empty" };
  }
  if (size > MAX_SNAPSHOT_FILE_BYTES) {
    return { ok: false, error: "too_large" };
  }
  let parsed: any;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return { ok: false, error: "invalid_json" };
  }
  if (!parsed || typeof parsed !== "object" || parsed.snapshot_format !== 1) {
    return { ok: false, error: "invalid_format" };
  }
  if (typeof parsed.schema_version !== "string" || !parsed.schema_version.trim()) {
    return { ok: false, error: "missing_schema" };
  }
  return {
    ok: true,
    exportedAt: typeof parsed.exported_at === "string" ? parsed.exported_at : undefined,
    schemaVersion: parsed.schema_version,
  };
}

export function filterDiffModules(
  modules: SnapshotModuleDiffDTO[],
  selectedModule: string,
  changeFilter: "all" | "added" | "modified" | "removed",
): Array<{ module: string; items: SnapshotDiffItemDTO[] }> {
  const out: Array<{ module: string; items: SnapshotDiffItemDTO[] }> = [];
  for (const mod of modules) {
    if (selectedModule !== "all" && mod.module !== selectedModule) {
      continue;
    }
    const items = mod.items.filter((item) => changeFilter === "all" || item.change === changeFilter);
    if (items.length > 0) {
      out.push({ module: mod.module, items });
    }
  }
  return out;
}

export function formatDiffValue(val: unknown): string {
  if (val === undefined || val === null) return "—";
  if (typeof val === "string") return val;
  if (typeof val === "boolean" || typeof val === "number") return String(val);
  try {
    return JSON.stringify(val);
  } catch {
    return String(val);
  }
}

export function formatSnapshotBytes(bytes: number): string {
  const safe = Math.max(0, Number.isFinite(bytes) ? bytes : 0);
  if (safe < 1024) return `${Math.round(safe)} B`;
  if (safe < 1024 * 1024) return `${(safe / 1024).toFixed(1)} KB`;
  if (safe < 1024 * 1024 * 1024) return `${(safe / (1024 * 1024)).toFixed(1)} MB`;
  return `${(safe / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}
