export interface ScrubMetricsLike {
  missing_physical_count: number;
  orphan_file_count: number;
  orphan_bytes: number;
  refcount_drift_count: number;
  repaired_count: number;
}

export interface ScrubIssueSummary {
  totalIssues: number;
  hasIssues: boolean;
  missingCount: number;
  orphanCount: number;
  orphanBytes: number;
  driftCount: number;
  repairedCount: number;
  canRepairSafely: boolean;
}

export interface ScrubRepairOptions {
  fix_refcounts: boolean;
  quarantine_orphans: boolean;
  delete_orphans: boolean;
}

export function summarizeScrubMetrics(run?: ScrubMetricsLike | null): ScrubIssueSummary {
  if (!run) {
    return {
      totalIssues: 0,
      hasIssues: false,
      missingCount: 0,
      orphanCount: 0,
      orphanBytes: 0,
      driftCount: 0,
      repairedCount: 0,
      canRepairSafely: false,
    };
  }
  const missingCount = Math.max(0, run.missing_physical_count || 0);
  const orphanCount = Math.max(0, run.orphan_file_count || 0);
  const driftCount = Math.max(0, run.refcount_drift_count || 0);
  const totalIssues = missingCount + orphanCount + driftCount;
  return {
    totalIssues,
    hasIssues: totalIssues > 0,
    missingCount,
    orphanCount,
    orphanBytes: Math.max(0, run.orphan_bytes || 0),
    driftCount,
    repairedCount: Math.max(0, run.repaired_count || 0),
    canRepairSafely: driftCount > 0 || orphanCount > 0,
  };
}

export function normalizeRepairOptions(
  current: ScrubRepairOptions,
  changedKey: keyof ScrubRepairOptions,
  nextVal: boolean,
): ScrubRepairOptions {
  const next: ScrubRepairOptions = { ...current, [changedKey]: nextVal };
  if (changedKey === "quarantine_orphans" && nextVal) {
    next.delete_orphans = false;
  } else if (changedKey === "delete_orphans" && nextVal) {
    next.quarantine_orphans = false;
  }
  return next;
}

export function hasSelectedRepairAction(opts: ScrubRepairOptions): boolean {
  return !!(opts.fix_refcounts || opts.quarantine_orphans || opts.delete_orphans);
}

export function formatStorageBytes(bytes: number): string {
  const val = Math.max(0, Number.isFinite(bytes) ? bytes : 0);
  if (val < 1024) {
    return `${Math.round(val)} B`;
  }
  const units = ["KiB", "MiB", "GiB", "TiB"];
  let scaled = val / 1024;
  let unitIdx = 0;
  while (scaled >= 1024 && unitIdx < units.length - 1) {
    scaled /= 1024;
    unitIdx++;
  }
  return `${scaled.toFixed(scaled >= 100 ? 0 : 1)} ${units[unitIdx]}`;
}
