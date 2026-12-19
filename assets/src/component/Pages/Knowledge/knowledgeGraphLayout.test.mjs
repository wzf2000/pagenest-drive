import assert from "node:assert/strict";
import test from "node:test";
import {
  centerViewportOnNode,
  computeGraphVisibility,
  createInitialGraphLayout,
  fitViewportToNodes,
  hitTestNode,
  runForceWarmup,
  screenToWorld,
  worldToScreen,
  zoomViewportAtPoint,
} from "./knowledgeGraphLayout.ts";

const sampleNodes = [
  {
    file_id: "n1",
    name: "Architecture.md",
    file_uri: "cloudreve://my/Projects/Architecture.md",
    virtual_path: "/Projects/Architecture.md",
    folder_group: "Projects",
    inbound_count: 2,
    outbound_count: 1,
    orphan: false,
    size: 1200,
    updated_at: "2026-12-18T10:00:00Z",
    word_count: 260,
  },
  {
    file_id: "n2",
    name: "Roadmap.md",
    file_uri: "cloudreve://my/Projects/Roadmap.md",
    virtual_path: "/Projects/Roadmap.md",
    folder_group: "Projects",
    inbound_count: 1,
    outbound_count: 1,
    orphan: false,
    size: 800,
    updated_at: "2026-12-18T11:00:00Z",
    word_count: 140,
  },
  {
    file_id: "n3",
    name: "DailyLog.md",
    file_uri: "cloudreve://my/Daily/DailyLog.md",
    virtual_path: "/Daily/DailyLog.md",
    folder_group: "Daily",
    inbound_count: 0,
    outbound_count: 1,
    orphan: false,
    size: 500,
    updated_at: "2026-12-18T12:00:00Z",
    word_count: 90,
  },
  {
    file_id: "n4",
    name: "Isolated.md",
    file_uri: "cloudreve://my/Isolated.md",
    virtual_path: "/Isolated.md",
    folder_group: "Root",
    inbound_count: 0,
    outbound_count: 0,
    orphan: true,
    size: 200,
    updated_at: "2026-12-18T09:00:00Z",
    word_count: 20,
  },
];

const sampleEdges = [
  { source: "n1", target: "n2", match_type: "wikilink" },
  { source: "n2", target: "n1", match_type: "relative_link" },
  { source: "n3", target: "n1", match_type: "wikilink" },
  { source: "n1", target: "n1", match_type: "wikilink" }, // self-loop stripped
  { source: "n1", target: "missing", match_type: "wikilink" }, // dangling edge stripped
];

test("createInitialGraphLayout is deterministic, sorts Root last, and strips invalid edges", () => {
  const s1 = createInitialGraphLayout(sampleNodes, sampleEdges, 900, 560);
  const s2 = createInitialGraphLayout(sampleNodes, sampleEdges, 900, 560);

  assert.deepEqual(s1.groups, ["Daily", "Projects", "Root"]);
  assert.equal(s1.edges.length, 3);
  assert.equal(s1.nodes.length, 4);
  assert.deepEqual(
    s1.nodes.map((n) => [n.file_id, n.x, n.y]),
    s2.nodes.map((n) => [n.file_id, n.x, n.y]),
  );

  // Higher-degree hub node has larger radius than orphan.
  const hub = s1.nodes.find((n) => n.file_id === "n1");
  const orphan = s1.nodes.find((n) => n.file_id === "n4");
  assert.ok(hub.radius > orphan.radius);
});

test("runForceWarmup converges cleanly without NaN and preserves pinned nodes", () => {
  const state = createInitialGraphLayout(sampleNodes, sampleEdges, 900, 560);
  const hub = state.nodes.find((n) => n.file_id === "n1");
  hub.x = 450;
  hub.y = 280;
  state.pinnedId = "n1";

  runForceWarmup(state, 100);
  for (const n of state.nodes) {
    assert.ok(Number.isFinite(n.x) && Number.isFinite(n.y));
  }
  assert.equal(hub.x, 450);
  assert.equal(hub.y, 280);
});

test("viewport transforms, cursor-anchored zoom, and hit testing stay accurate", () => {
  const state = createInitialGraphLayout(sampleNodes, sampleEdges, 900, 560);
  runForceWarmup(state, 80);

  const vp = fitViewportToNodes(state.nodes, 900, 560, 60);
  assert.ok(vp.scale >= 0.25 && vp.scale <= 1.35);

  const worldPt = { x: 240, y: 180 };
  const scr = worldToScreen(worldPt.x, worldPt.y, vp);
  const back = screenToWorld(scr.x, scr.y, vp);
  assert.ok(Math.abs(back.x - worldPt.x) < 1e-6);
  assert.ok(Math.abs(back.y - worldPt.y) < 1e-6);

  const zoomed = zoomViewportAtPoint(vp, 1.5, 400, 300);
  const before = screenToWorld(400, 300, vp);
  const after = screenToWorld(400, 300, zoomed);
  assert.ok(Math.abs(before.x - after.x) < 1e-6);
  assert.ok(Math.abs(before.y - after.y) < 1e-6);

  const target = state.nodes[0];
  const centered = centerViewportOnNode(target, 800, 500, 1.2);
  const targetScreen = worldToScreen(target.x, target.y, centered);
  assert.ok(Math.abs(targetScreen.x - 400) < 1e-6);
  assert.ok(Math.abs(targetScreen.y - 250) < 1e-6);

  const hit = hitTestNode(state.nodes, targetScreen.x, targetScreen.y, centered);
  assert.equal(hit?.file_id, target.file_id);
  const miss = hitTestNode(state.nodes, targetScreen.x + 300, targetScreen.y + 300, centered);
  assert.equal(miss, null);
});

test("computeGraphVisibility hides orphans, matches query, and finds 1-hop neighbors", () => {
  const state = createInitialGraphLayout(sampleNodes, sampleEdges, 900, 560);
  const vis = computeGraphVisibility(state.nodes, state.edges, {
    hideOrphans: true,
    query: "road",
    focusId: "n1",
  });
  assert.equal(vis.visibleIds.has("n4"), false);
  assert.equal(vis.visibleIds.size, 3);
  assert.equal(vis.hasQuery, true);
  assert.equal(vis.matchedIds.has("n2"), true);
  assert.equal(vis.matchedIds.size, 1);
  assert.deepEqual([...vis.neighborIds].sort(), ["n1", "n2", "n3"]);
});
