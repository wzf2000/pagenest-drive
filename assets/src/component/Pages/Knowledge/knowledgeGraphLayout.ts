export interface GraphNodeInput {
  file_id: string;
  name: string;
  file_uri: string;
  virtual_path: string;
  folder_group: string;
  inbound_count: number;
  outbound_count: number;
  orphan: boolean;
  size: number;
  updated_at: string;
  word_count?: number;
}

export interface GraphEdgeInput {
  source: string;
  target: string;
  match_type: "wikilink" | "relative_link";
}

export interface LayoutNode extends GraphNodeInput {
  x: number;
  y: number;
  vx: number;
  vy: number;
  radius: number;
  label: string;
  groupIndex: number;
}

export interface GraphViewport {
  x: number; // world-to-screen pan X (px)
  y: number; // world-to-screen pan Y (px)
  scale: number;
}

export interface GraphLayoutState {
  nodes: LayoutNode[];
  edges: GraphEdgeInput[];
  nodeIndexById: Record<string, number>;
  groups: string[];
  width: number;
  height: number;
  pinnedId: string | null;
}

export interface GraphVisibilityResult {
  visibleIds: Set<string>;
  matchedIds: Set<string>;
  neighborIds: Set<string>;
  hasQuery: boolean;
}

export const MIN_GRAPH_SCALE = 0.25;
export const MAX_GRAPH_SCALE = 3.5;

function deterministicHash(str: string): number {
  let h = 2166136261;
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

export function stripNoteLabel(name: string): string {
  return name.replace(/\.(md|markdown|mdx)$/i, "") || name;
}

export function computeNodeRadius(node: Pick<GraphNodeInput, "inbound_count" | "outbound_count">): number {
  const degree = Math.max(0, node.inbound_count) + Math.max(0, node.outbound_count);
  return Math.min(20, 6.5 + Math.sqrt(degree) * 3.1);
}

export function createInitialGraphLayout(
  rawNodes: GraphNodeInput[],
  rawEdges: GraphEdgeInput[],
  width = 960,
  height = 560,
): GraphLayoutState {
  const groupsSet = new Set<string>();
  const sorted = [...rawNodes].sort((a, b) => a.virtual_path.localeCompare(b.virtual_path));
  for (const n of sorted) {
    groupsSet.add(n.folder_group || "Root");
  }
  const groups = Array.from(groupsSet).sort((a, b) => {
    if (a === "Root") return 1;
    if (b === "Root") return -1;
    return a.localeCompare(b);
  });
  const groupIdxMap: Record<string, number> = {};
  groups.forEach((g, idx) => {
    groupIdxMap[g] = idx;
  });

  const cx = width / 2;
  const cy = height / 2;
  const clusterRadius = Math.min(width, height) * (groups.length > 1 ? 0.28 : 0.08);
  const groupCounts: Record<string, number> = {};
  const groupSeen: Record<string, number> = {};
  for (const n of sorted) {
    const g = n.folder_group || "Root";
    groupCounts[g] = (groupCounts[g] ?? 0) + 1;
  }

  const nodeIndexById: Record<string, number> = {};
  const nodes: LayoutNode[] = sorted.map((n, idx) => {
    const g = n.folder_group || "Root";
    const gIdx = groupIdxMap[g] ?? 0;
    const localIdx = groupSeen[g] ?? 0;
    groupSeen[g] = localIdx + 1;
    const totalInGroup = groupCounts[g] ?? 1;

    const baseAngle = groups.length > 1 ? (gIdx / groups.length) * Math.PI * 2 - Math.PI / 2 : 0;
    const anchorX = cx + Math.cos(baseAngle) * clusterRadius;
    const anchorY = cy + Math.sin(baseAngle) * clusterRadius;

    const jitterSeed = deterministicHash(n.file_id || n.virtual_path);
    const localAngle = (localIdx / Math.max(1, totalInGroup)) * Math.PI * 2 + ((jitterSeed % 31) * 0.03);
    const localDist = totalInGroup === 1 ? 0 : 28 + Math.sqrt(localIdx + 1) * 26;

    nodeIndexById[n.file_id] = idx;
    return {
      ...n,
      x: anchorX + Math.cos(localAngle) * localDist,
      y: anchorY + Math.sin(localAngle) * localDist,
      vx: 0,
      vy: 0,
      radius: computeNodeRadius(n),
      label: stripNoteLabel(n.name),
      groupIndex: gIdx,
    };
  });

  const edges = rawEdges.filter(
    (e) =>
      e.source !== e.target &&
      nodeIndexById[e.source] !== undefined &&
      nodeIndexById[e.target] !== undefined,
  );

  return {
    nodes,
    edges,
    nodeIndexById,
    groups,
    width,
    height,
    pinnedId: null,
  };
}

export function stepForceLayout(state: GraphLayoutState, alpha = 0.65): number {
  const { nodes, edges, nodeIndexById, groups, width, height, pinnedId } = state;
  const n = nodes.length;
  if (n === 0) return 0;

  const cx = width / 2;
  const cy = height / 2;
  const fx = new Float64Array(n);
  const fy = new Float64Array(n);

  // Pairwise repulsion (generous spacing so labels never collide).
  const repulsion = 6400;
  for (let i = 0; i < n; i++) {
    const ni = nodes[i];
    for (let j = i + 1; j < n; j++) {
      const nj = nodes[j];
      let dx = ni.x - nj.x;
      let dy = ni.y - nj.y;
      let distSq = dx * dx + dy * dy;
      if (distSq < 1) {
        dx = ((i % 2 === 0 ? 1 : -1) * 0.7) || 0.7;
        dy = ((j % 2 === 0 ? 1 : -1) * 0.7) || -0.7;
        distSq = dx * dx + dy * dy;
      }
      const minGap = ni.radius + nj.radius + 88;
      const effectiveDistSq = Math.max(distSq, 64);
      const dist = Math.sqrt(effectiveDistSq);
      let force = repulsion / effectiveDistSq;
      if (dist < minGap) {
        force += (minGap - dist) * 0.22;
      }
      if (Math.abs(dy) < 34 && Math.abs(dx) < 145) {
        const pushY = dy >= 0 ? 0.8 : -0.8;
        fy[i] += pushY;
        fy[j] -= pushY;
      }
      const ux = dx / dist;
      const uy = dy / dist;
      fx[i] += ux * force;
      fy[i] += uy * force;
      fx[j] -= ux * force;
      fy[j] -= uy * force;
    }
  }

  // Spring attraction along edges.
  const restLen = 165;
  const springK = 0.04;
  for (let e = 0; e < edges.length; e++) {
    const edge = edges[e];
    const si = nodeIndexById[edge.source];
    const ti = nodeIndexById[edge.target];
    if (si === undefined || ti === undefined) continue;
    const s = nodes[si];
    const t = nodes[ti];
    const dx = t.x - s.x;
    const dy = t.y - s.y;
    const dist = Math.sqrt(dx * dx + dy * dy) || 1;
    const displacement = dist - restLen;
    const f = displacement * springK;
    const ux = dx / dist;
    const uy = dy / dist;
    fx[si] += ux * f;
    fy[si] += uy * f;
    fx[ti] -= ux * f;
    fy[ti] -= uy * f;
  }

  // Soft gravity + gentle folder-cluster cohesion so orphans orbit serenely without drifting off.
  const clusterRadius = Math.min(width, height) * (groups.length > 1 ? 0.30 : 0);
  for (let i = 0; i < n; i++) {
    const node = nodes[i];
    const isOrphan = node.inbound_count === 0 && node.outbound_count === 0;
    const gravity = isOrphan ? 0.012 : 0.018;
    fx[i] += (cx - node.x) * gravity;
    fy[i] += (cy - node.y) * gravity;

    if (groups.length > 1) {
      const gAngle = (node.groupIndex / groups.length) * Math.PI * 2 - Math.PI / 2;
      const gx = cx + Math.cos(gAngle) * clusterRadius;
      const gy = cy + Math.sin(gAngle) * clusterRadius;
      const pull = isOrphan ? 0.022 : 0.01;
      fx[i] += (gx - node.x) * pull;
      fy[i] += (gy - node.y) * pull;
    }
  }

  const damping = 0.72;
  const maxStep = 28;
  let totalEnergy = 0;
  for (let i = 0; i < n; i++) {
    const node = nodes[i];
    if (pinnedId && node.file_id === pinnedId) {
      node.vx = 0;
      node.vy = 0;
      continue;
    }
    node.vx = (node.vx + fx[i] * alpha) * damping;
    node.vy = (node.vy + fy[i] * alpha) * damping;
    const speed = Math.sqrt(node.vx * node.vx + node.vy * node.vy);
    if (speed > maxStep) {
      node.vx = (node.vx / speed) * maxStep;
      node.vy = (node.vy / speed) * maxStep;
    }
    node.x += node.vx;
    node.y += node.vy;
    totalEnergy += Math.abs(node.vx) + Math.abs(node.vy);
  }
  return totalEnergy / n;
}

export function runForceWarmup(state: GraphLayoutState, iterations = 110): void {
  for (let i = 0; i < iterations; i++) {
    const alpha = Math.max(0.08, 1 - i / iterations);
    const avgMotion = stepForceLayout(state, alpha * 0.75);
    if (i > 30 && avgMotion < 0.08) {
      break;
    }
  }
}

export function worldToScreen(wx: number, wy: number, vp: GraphViewport): { x: number; y: number } {
  return {
    x: wx * vp.scale + vp.x,
    y: wy * vp.scale + vp.y,
  };
}

export function screenToWorld(sx: number, sy: number, vp: GraphViewport): { x: number; y: number } {
  const safeScale = vp.scale || 1;
  return {
    x: (sx - vp.x) / safeScale,
    y: (sy - vp.y) / safeScale,
  };
}

export function zoomViewportAtPoint(
  vp: GraphViewport,
  zoomFactor: number,
  cursorScreenX: number,
  cursorScreenY: number,
): GraphViewport {
  const worldBefore = screenToWorld(cursorScreenX, cursorScreenY, vp);
  const nextScale = Math.max(MIN_GRAPH_SCALE, Math.min(MAX_GRAPH_SCALE, vp.scale * zoomFactor));
  return {
    scale: nextScale,
    x: cursorScreenX - worldBefore.x * nextScale,
    y: cursorScreenY - worldBefore.y * nextScale,
  };
}

export function fitViewportToNodes(
  nodes: LayoutNode[],
  width: number,
  height: number,
  padding = 72,
): GraphViewport {
  if (nodes.length === 0 || width <= 0 || height <= 0) {
    return { x: 0, y: 0, scale: 1 };
  }
  let minX = Infinity;
  let maxX = -Infinity;
  let minY = Infinity;
  let maxY = -Infinity;
  for (const n of nodes) {
    const labelHalfW = Math.min(22, n.label.length) * 3.6 + 14;
    minX = Math.min(minX, n.x - Math.max(n.radius + 24, labelHalfW));
    maxX = Math.max(maxX, n.x + Math.max(n.radius + 24, labelHalfW));
    minY = Math.min(minY, n.y - n.radius - 24);
    maxY = Math.max(maxY, n.y + n.radius + 42);
  }
  const spanX = Math.max(120, maxX - minX);
  const spanY = Math.max(120, maxY - minY);
  const availW = Math.max(100, width - padding * 2);
  const availH = Math.max(100, height - padding * 2);
  const scale = Math.max(MIN_GRAPH_SCALE, Math.min(1.35, Math.min(availW / spanX, availH / spanY)));
  const centerX = (minX + maxX) / 2;
  const centerY = (minY + maxY) / 2;
  return {
    scale,
    x: width / 2 - centerX * scale,
    y: height / 2 - centerY * scale,
  };
}

export function centerViewportOnNode(
  node: Pick<LayoutNode, "x" | "y">,
  width: number,
  height: number,
  scale = 1.15,
): GraphViewport {
  const safeScale = Math.max(MIN_GRAPH_SCALE, Math.min(MAX_GRAPH_SCALE, scale));
  return {
    scale: safeScale,
    x: width / 2 - node.x * safeScale,
    y: height / 2 - node.y * safeScale,
  };
}

export function hitTestNode(
  nodes: LayoutNode[],
  screenX: number,
  screenY: number,
  vp: GraphViewport,
  options?: { visibleIds?: Set<string>; touchPadding?: number },
): LayoutNode | null {
  const world = screenToWorld(screenX, screenY, vp);
  const extraWorldPad = (options?.touchPadding ?? 6) / (vp.scale || 1);
  // Check in reverse render order so topmost drawn nodes win.
  for (let i = nodes.length - 1; i >= 0; i--) {
    const node = nodes[i];
    if (options?.visibleIds && !options.visibleIds.has(node.file_id)) {
      continue;
    }
    const dx = world.x - node.x;
    const dy = world.y - node.y;
    const hitR = node.radius + extraWorldPad;
    if (dx * dx + dy * dy <= hitR * hitR) {
      return node;
    }
  }
  return null;
}

export function computeGraphVisibility(
  nodes: LayoutNode[],
  edges: GraphEdgeInput[],
  options: { hideOrphans?: boolean; query?: string; focusId?: string | null },
): GraphVisibilityResult {
  const visibleIds = new Set<string>();
  const matchedIds = new Set<string>();
  const neighborIds = new Set<string>();
  const q = (options.query ?? "").trim().toLowerCase();
  const hasQuery = q.length > 0;

  for (const n of nodes) {
    if (options.hideOrphans && n.orphan) {
      continue;
    }
    visibleIds.add(n.file_id);
    if (hasQuery) {
      if (
        n.name.toLowerCase().includes(q) ||
        n.label.toLowerCase().includes(q) ||
        n.virtual_path.toLowerCase().includes(q) ||
        n.folder_group.toLowerCase().includes(q)
      ) {
        matchedIds.add(n.file_id);
      }
    }
  }

  if (options.focusId && visibleIds.has(options.focusId)) {
    neighborIds.add(options.focusId);
    for (const e of edges) {
      if (!visibleIds.has(e.source) || !visibleIds.has(e.target)) continue;
      if (e.source === options.focusId) {
        neighborIds.add(e.target);
      } else if (e.target === options.focusId) {
        neighborIds.add(e.source);
      }
    }
  }

  return {
    visibleIds,
    matchedIds,
    neighborIds,
    hasQuery,
  };
}
