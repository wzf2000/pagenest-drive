export interface PolicyUsageMetric {
  policy_id: number;
  policy_name: string;
  policy_type: string;
  entity_count: number;
  used_bytes: number;
}

export interface PolicyUsageBarItem extends PolicyUsageMetric {
  sharePercent: number;
}

export interface CacheL1Input {
  enabled: boolean;
  coherent: boolean;
  entries: number;
  max_entries: number;
  hits: number;
  misses: number;
  bypassed: number;
  evictions: number;
  invalidations: number;
  hit_ratio: number;
}

export interface FormattedCacheStats {
  enabled: boolean;
  coherent: boolean;
  hitRatePercent: number;
  utilizationPercent: number;
  entries: number;
  maxEntries: number;
  hits: number;
  misses: number;
  invalidations: number;
}

export function computePolicyDistribution(policies: PolicyUsageMetric[] = []): {
  totalBytes: number;
  totalEntities: number;
  items: PolicyUsageBarItem[];
} {
  const totalBytes = policies.reduce((acc, p) => acc + Math.max(0, p.used_bytes || 0), 0);
  const totalEntities = policies.reduce((acc, p) => acc + Math.max(0, p.entity_count || 0), 0);
  const items = [...policies]
    .sort((a, b) => (b.used_bytes || 0) - (a.used_bytes || 0))
    .map((p) => {
      const sharePercent =
        totalBytes > 0 ? Math.round(((Math.max(0, p.used_bytes || 0) / totalBytes) * 1000)) / 10 : 0;
      return { ...p, sharePercent };
    });
  return { totalBytes, totalEntities, items };
}

export function formatCacheStats(cache?: CacheL1Input | null): FormattedCacheStats {
  if (!cache) {
    return {
      enabled: false,
      coherent: false,
      hitRatePercent: 0,
      utilizationPercent: 0,
      entries: 0,
      maxEntries: 0,
      hits: 0,
      misses: 0,
      invalidations: 0,
    };
  }
  const totalLookups = Math.max(0, cache.hits || 0) + Math.max(0, cache.misses || 0);
  const hitRatePercent = totalLookups > 0 ? Math.round((cache.hits / totalLookups) * 1000) / 10 : 0;
  const utilizationPercent =
    cache.max_entries > 0 ? Math.min(100, Math.round((cache.entries / cache.max_entries) * 1000) / 10) : 0;
  return {
    enabled: !!cache.enabled,
    coherent: !!cache.coherent,
    hitRatePercent,
    utilizationPercent,
    entries: Math.max(0, cache.entries || 0),
    maxEntries: Math.max(0, cache.max_entries || 0),
    hits: Math.max(0, cache.hits || 0),
    misses: Math.max(0, cache.misses || 0),
    invalidations: Math.max(0, cache.invalidations || 0),
  };
}

export function buildPrometheusScrapeConfig(siteOrigin = "https://example.com", bearerToken?: string): string {
  let scheme = "https";
  let targetHost = "example.com";
  try {
    const parsed = new URL(siteOrigin);
    if (parsed.protocol === "http:" || parsed.protocol === "https:") {
      scheme = parsed.protocol.slice(0, -1);
    }
    if (parsed.host) {
      targetHost = parsed.host;
    }
  } catch {
    // Fallback to safe example.com defaults
  }

  const lines = [
    "scrape_configs:",
    "  - job_name: 'pagenest'",
    `    scheme: ${scheme}`,
    "    metrics_path: /metrics",
    "    scrape_interval: 30s",
  ];
  if (bearerToken && bearerToken.trim()) {
    lines.push("    authorization:", `      credentials: "${bearerToken.trim()}"`);
  } else {
    lines.push("    authorization:", '      credentials: "<PAGENEST_METRICS_TOKEN>"');
  }
  lines.push("    static_configs:", `      - targets: ['${targetHost}']`);
  return lines.join("\n");
}
