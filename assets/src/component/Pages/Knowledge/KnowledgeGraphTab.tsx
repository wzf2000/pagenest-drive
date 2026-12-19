import {
  alpha,
  Box,
  Button,
  Chip,
  CircularProgress,
  Divider,
  Drawer,
  FormControlLabel,
  IconButton,
  InputAdornment,
  Paper,
  Stack,
  Switch,
  TextField,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { DocGraphResponse } from "../../../api/extDocs.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { sizeToString } from "../../../util";
import ArrowSync from "../../Icons/ArrowSync.tsx";
import Dismiss from "../../Icons/Dismiss.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import Open from "../../Icons/Open.tsx";
import Search from "../../Icons/Search.tsx";
import {
  centerViewportOnNode,
  computeGraphVisibility,
  createInitialGraphLayout,
  fitViewportToNodes,
  GraphLayoutState,
  GraphViewport,
  hitTestNode,
  LayoutNode,
  runForceWarmup,
  screenToWorld,
  stepForceLayout,
  zoomViewportAtPoint,
} from "./knowledgeGraphLayout.ts";
import { getFolderGroupColor } from "./knowledgeLogic.ts";

export interface KnowledgeGraphTabProps {
  graph: DocGraphResponse | null;
  loading: boolean;
  onRefresh: () => void;
  onOpenFile: (params: { fileUri?: string; virtualPath?: string; name?: string }) => void;
  onLocateFolder: (params: { virtualPath?: string; fileUri?: string }) => void;
}

const KnowledgeGraphTab: React.FC<KnowledgeGraphTabProps> = ({
  graph,
  loading,
  onRefresh,
  onOpenFile,
  onLocateFolder,
}) => {
  const { t } = useTranslation("application");
  const theme = useTheme();
  const mode = theme.palette.mode;
  const tokens = useMemo(() => getPageNestTokens(mode), [mode]);
  const isMobile = useMediaQuery(theme.breakpoints.down("md"));

  const containerRef = useRef<HTMLDivElement | null>(null);
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const layoutRef = useRef<GraphLayoutState | null>(null);
  const viewportRef = useRef<GraphViewport>({ x: 0, y: 0, scale: 1 });
  const rafRef = useRef<number | null>(null);
  const dragRef = useRef<{
    mode: "pan" | "node";
    pointerId: number;
    startX: number;
    startY: number;
    startVpX: number;
    startVpY: number;
    nodeId?: string;
    moved: boolean;
  } | null>(null);
  const hoveredIdRef = useRef<string | null>(null);
  const selectedIdRef = useRef<string | null>(null);
  const canvasSizeRef = useRef<{ width: number; height: number }>({ width: 960, height: 470 });
  const hasUserMovedRef = useRef<boolean>(false);

  const [query, setQuery] = useState("");
  const [hideOrphans, setHideOrphans] = useState(false);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [groups, setGroups] = useState<string[]>([]);
  const [layoutVersion, setLayoutVersion] = useState(0);
  const [hoveredLabel, setHoveredLabel] = useState<{ text: string; x: number; y: number } | null>(null);

  const queryRef = useRef(query);
  const hideOrphansRef = useRef(hideOrphans);
  queryRef.current = query;
  hideOrphansRef.current = hideOrphans;
  selectedIdRef.current = selectedId;

  const drawCanvas = useCallback(() => {
    const canvas = canvasRef.current;
    const state = layoutRef.current;
    if (!canvas || !state) return;
    const ctx = canvas.getContext("2d");
    if (!ctx) return;

    const { width, height } = canvasSizeRef.current;
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    if (canvas.width !== Math.round(width * dpr) || canvas.height !== Math.round(height * dpr)) {
      canvas.width = Math.round(width * dpr);
      canvas.height = Math.round(height * dpr);
    }

    ctx.save();
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);

    // Subtle editorial paper backdrop with faint drafting dots.
    ctx.fillStyle = mode === "dark" ? "#161B18" : "#FAF9F5";
    ctx.fillRect(0, 0, width, height);

    const vp = viewportRef.current;
    const dotStep = Math.max(24, 34 * vp.scale);
    if (dotStep >= 18) {
      ctx.fillStyle = mode === "dark" ? "rgba(156, 168, 161, 0.12)" : "rgba(53, 88, 72, 0.08)";
      const offX = ((vp.x % dotStep) + dotStep) % dotStep;
      const offY = ((vp.y % dotStep) + dotStep) % dotStep;
      for (let gx = offX; gx < width; gx += dotStep) {
        for (let gy = offY; gy < height; gy += dotStep) {
          ctx.beginPath();
          ctx.arc(gx, gy, 1, 0, Math.PI * 2);
          ctx.fill();
        }
      }
    }

    const focusId = hoveredIdRef.current || selectedIdRef.current;
    const visibility = computeGraphVisibility(state.nodes, state.edges, {
      hideOrphans: hideOrphansRef.current,
      query: queryRef.current,
      focusId,
    });

    ctx.translate(vp.x, vp.y);
    ctx.scale(vp.scale, vp.scale);

    // Draw edges first.
    const edgeBaseColor = mode === "dark" ? "rgba(156, 168, 161, 0.24)" : "rgba(89, 99, 93, 0.22)";
    const edgeDimColor = mode === "dark" ? "rgba(156, 168, 161, 0.07)" : "rgba(89, 99, 93, 0.06)";
    const edgeActiveColor = tokens.primary;

    for (let i = 0; i < state.edges.length; i++) {
      const edge = state.edges[i];
      if (!visibility.visibleIds.has(edge.source) || !visibility.visibleIds.has(edge.target)) {
        continue;
      }
      const s = state.nodes[state.nodeIndexById[edge.source]];
      const dst = state.nodes[state.nodeIndexById[edge.target]];
      if (!s || !dst) continue;

      const isFocusedEdge = Boolean(focusId && (edge.source === focusId || edge.target === focusId));
      const isQueryEdge = visibility.hasQuery && (visibility.matchedIds.has(edge.source) || visibility.matchedIds.has(edge.target));
      const highlighted = isFocusedEdge || isQueryEdge;

      ctx.beginPath();
      if (edge.match_type === "relative_link") {
        ctx.setLineDash([4 / vp.scale, 3 / vp.scale]);
      } else {
        ctx.setLineDash([]);
      }
      ctx.moveTo(s.x, s.y);
      ctx.lineTo(dst.x, dst.y);
      ctx.lineWidth = (highlighted ? 1.8 : 1.05) / vp.scale;
      ctx.strokeStyle = highlighted
        ? edgeActiveColor
        : focusId || visibility.hasQuery
          ? edgeDimColor
          : edgeBaseColor;
      ctx.stroke();

      // Tiny directional arrowhead when highlighted or zoomed in cleanly.
      if (highlighted || vp.scale >= 0.75) {
        const dx = dst.x - s.x;
        const dy = dst.y - s.y;
        const len = Math.sqrt(dx * dx + dy * dy);
        if (len > dst.radius + s.radius + 10) {
          const ux = dx / len;
          const uy = dy / len;
          const tipX = dst.x - ux * (dst.radius + 2);
          const tipY = dst.y - uy * (dst.radius + 2);
          const arrowLen = (highlighted ? 7 : 5) / vp.scale;
          ctx.setLineDash([]);
          ctx.beginPath();
          ctx.moveTo(tipX, tipY);
          ctx.lineTo(tipX - ux * arrowLen - uy * (arrowLen * 0.48), tipY - uy * arrowLen + ux * (arrowLen * 0.48));
          ctx.lineTo(tipX - ux * arrowLen + uy * (arrowLen * 0.48), tipY - uy * arrowLen - ux * (arrowLen * 0.48));
          ctx.closePath();
          ctx.fillStyle = highlighted ? edgeActiveColor : edgeBaseColor;
          ctx.fill();
        }
      }
    }
    ctx.setLineDash([]);

    // Draw nodes first, then labels in a second pass with soft pill backdrops so text never clashes with edges/nodes.
    const labelFontSize = Math.max(9.5, Math.min(12.2, 11.2 / Math.sqrt(Math.max(0.45, vp.scale))));
    ctx.font = `500 ${labelFontSize}px "Inter", "Noto Sans SC", "PingFang SC", sans-serif`;
    ctx.textAlign = "center";
    ctx.textBaseline = "top";

    const pendingLabels: Array<{
      node: LayoutNode;
      dimmed: boolean;
      isSelected: boolean;
      isMatched: boolean;
      isHovered: boolean;
      priority: number;
    }> = [];

    for (let i = 0; i < state.nodes.length; i++) {
      const node = state.nodes[i];
      if (!visibility.visibleIds.has(node.file_id)) continue;

      const isSelected = selectedIdRef.current === node.file_id;
      const isHovered = hoveredIdRef.current === node.file_id;
      const isNeighbor = visibility.neighborIds.has(node.file_id);
      const isMatched = visibility.matchedIds.has(node.file_id);
      const dimByFocus = Boolean(focusId && !isNeighbor);
      const dimByQuery = Boolean(visibility.hasQuery && !isMatched && !isSelected);
      const dimmed = dimByFocus && !isMatched ? true : dimByQuery && !isSelected && !isHovered;

      const baseColor = getFolderGroupColor(node.folder_group, node.groupIndex, mode);
      ctx.globalAlpha = dimmed ? 0.22 : 1;

      // Soft outer halo for selected / matched / hovered nodes.
      if (isSelected || isHovered || isMatched) {
        ctx.beginPath();
        ctx.arc(node.x, node.y, node.radius + 5.5 / vp.scale, 0, Math.PI * 2);
        ctx.fillStyle = alpha(baseColor, mode === "dark" ? 0.28 : 0.2);
        ctx.fill();
      }

      // Node fill.
      ctx.beginPath();
      ctx.arc(node.x, node.y, node.radius, 0, Math.PI * 2);
      ctx.fillStyle = node.orphan
        ? mode === "dark"
          ? "#252C28"
          : "#ECEAE3"
        : baseColor;
      ctx.fill();

      ctx.lineWidth = (isSelected ? 2.4 : isHovered ? 2 : 1.35) / vp.scale;
      ctx.strokeStyle = isSelected
        ? tokens.textPrimary
        : node.orphan
          ? baseColor
          : mode === "dark"
            ? "#161B18"
            : "#FFFFFF";
      ctx.stroke();

      // Label visibility guard to prevent clutter at low zoom.
      const showLabel =
        isSelected ||
        isHovered ||
        isMatched ||
        isNeighbor ||
        state.nodes.length <= 28 ||
        vp.scale >= 0.72 ||
        node.inbound_count + node.outbound_count >= 3;

      if (showLabel) {
        pendingLabels.push({
          node,
          dimmed,
          isSelected,
          isMatched,
          isHovered,
          priority: isSelected ? 3 : isHovered ? 2 : isMatched ? 1 : 0,
        });
      }
      ctx.globalAlpha = 1;
    }

    pendingLabels.sort((a, b) => a.priority - b.priority);
    const pillPadX = 5 / vp.scale;
    const pillPadY = 2.2 / vp.scale;
    const pillRadius = 4 / vp.scale;
    const pillBg = mode === "dark" ? "rgba(22, 27, 24, 0.86)" : "rgba(250, 249, 245, 0.90)";
    const pillBorder = mode === "dark" ? "rgba(156, 168, 161, 0.28)" : "rgba(53, 88, 72, 0.22)";

    for (const item of pendingLabels) {
      const { node, dimmed, isSelected, isMatched, isHovered } = item;
      ctx.globalAlpha = dimmed ? (mode === "dark" ? 0.38 : 0.3) : 1;
      const text = node.label.length > 22 ? `${node.label.slice(0, 21)}…` : node.label;
      const textY = node.y + node.radius + 5.5 / vp.scale;
      const metrics = ctx.measureText(text);
      const boxW = metrics.width + pillPadX * 2;
      const boxH = labelFontSize + pillPadY * 2;
      const boxX = node.x - boxW / 2;
      const boxY = textY - pillPadY;

      ctx.beginPath();
      if (typeof ctx.roundRect === "function") {
        ctx.roundRect(boxX, boxY, boxW, boxH, pillRadius);
      } else {
        ctx.rect(boxX, boxY, boxW, boxH);
      }
      ctx.fillStyle = pillBg;
      ctx.fill();
      if (isSelected || isMatched || isHovered) {
        ctx.lineWidth = 1 / vp.scale;
        ctx.strokeStyle = isSelected ? tokens.primary : pillBorder;
        ctx.stroke();
      }

      ctx.fillStyle =
        isSelected || isMatched
          ? tokens.textPrimary
          : mode === "dark"
            ? "rgba(236, 239, 234, 0.90)"
            : "rgba(28, 33, 30, 0.88)";
      ctx.fillText(text, node.x, textY);
      ctx.globalAlpha = 1;
    }

    ctx.restore();
  }, [mode, tokens.primary, tokens.textPrimary]);

  const kickSimulation = useCallback(
    (alphaStart = 0.28) => {
      if (rafRef.current !== null) {
        cancelAnimationFrame(rafRef.current);
      }
      let curAlpha = alphaStart;
      const tick = () => {
        const state = layoutRef.current;
        if (!state) {
          rafRef.current = null;
          return;
        }
        const avg = stepForceLayout(state, curAlpha);
        curAlpha *= 0.92;
        drawCanvas();
        if (curAlpha > 0.025 && (avg > 0.05 || state.pinnedId)) {
          rafRef.current = requestAnimationFrame(tick);
        } else {
          rafRef.current = null;
        }
      };
      rafRef.current = requestAnimationFrame(tick);
    },
    [drawCanvas],
  );

  // Build deterministic layout when graph data changes.
  useEffect(() => {
    if (!graph || graph.nodes.length === 0) {
      layoutRef.current = null;
      setGroups([]);
      setSelectedId(null);
      return;
    }
    const { width, height } = canvasSizeRef.current;
    const state = createInitialGraphLayout(graph.nodes, graph.edges, width, height);
    runForceWarmup(state, 180);
    layoutRef.current = state;
    hasUserMovedRef.current = false;
    viewportRef.current = fitViewportToNodes(state.nodes, width, height, isMobile ? 42 : 56);
    setGroups(state.groups);
    setLayoutVersion((v) => v + 1);
    setSelectedId((prev) => (prev && state.nodeIndexById[prev] !== undefined ? prev : null));
    requestAnimationFrame(drawCanvas);
  }, [graph, drawCanvas, isMobile]);

  // Measure container dynamically and keep graph centered until user pans/zooms manually.
  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const updateSize = () => {
      const rect = el.getBoundingClientRect();
      const width = Math.max(280, Math.round(rect.width));
      const height = Math.max(360, Math.round(rect.height));
      if (width !== canvasSizeRef.current.width || height !== canvasSizeRef.current.height) {
        canvasSizeRef.current = { width, height };
        if (layoutRef.current) {
          if (!hasUserMovedRef.current) {
            viewportRef.current = fitViewportToNodes(layoutRef.current.nodes, width, height, isMobile ? 42 : 56);
          }
          drawCanvas();
        }
      }
    };
    updateSize();
    const ro = new ResizeObserver(updateSize);
    ro.observe(el);
    return () => {
      ro.disconnect();
      if (rafRef.current !== null) cancelAnimationFrame(rafRef.current);
    };
  }, [drawCanvas, isMobile]);

  // Re-draw when visual filters or selection change.
  useEffect(() => {
    drawCanvas();
  }, [query, hideOrphans, selectedId, mode, drawCanvas]);

  const handleResetView = useCallback(() => {
    const state = layoutRef.current;
    if (!state) return;
    const { width, height } = canvasSizeRef.current;
    hasUserMovedRef.current = false;
    viewportRef.current = fitViewportToNodes(state.nodes, width, height, isMobile ? 42 : 56);
    drawCanvas();
  }, [drawCanvas, isMobile]);

  const handleFocusNode = useCallback(
    (fileId: string) => {
      const state = layoutRef.current;
      if (!state) return;
      const idx = state.nodeIndexById[fileId];
      if (idx === undefined) return;
      const node = state.nodes[idx];
      setSelectedId(fileId);
      const { width, height } = canvasSizeRef.current;
      viewportRef.current = centerViewportOnNode(node, width, height, Math.max(1.05, viewportRef.current.scale));
      drawCanvas();
    },
    [drawCanvas],
  );

  // Wheel zoom anchored at pointer position.
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const onWheel = (e: WheelEvent) => {
      if (!layoutRef.current) return;
      e.preventDefault();
      const rect = canvas.getBoundingClientRect();
      const cx = e.clientX - rect.left;
      const cy = e.clientY - rect.top;
      const factor = e.deltaY < 0 ? 1.12 : 0.89;
      viewportRef.current = zoomViewportAtPoint(viewportRef.current, factor, cx, cy);
      drawCanvas();
    };
    canvas.addEventListener("wheel", onWheel, { passive: false });
    return () => canvas.removeEventListener("wheel", onWheel);
  }, [drawCanvas, layoutVersion]);

  const handlePointerDown = useCallback(
    (e: React.PointerEvent<HTMLCanvasElement>) => {
      const state = layoutRef.current;
      if (!state) return;
      const rect = e.currentTarget.getBoundingClientRect();
      const sx = e.clientX - rect.left;
      const sy = e.clientY - rect.top;
      const visibility = computeGraphVisibility(state.nodes, state.edges, {
        hideOrphans: hideOrphansRef.current,
        query: queryRef.current,
        focusId: selectedIdRef.current,
      });
      const hit = hitTestNode(state.nodes, sx, sy, viewportRef.current, {
        visibleIds: visibility.visibleIds,
        touchPadding: e.pointerType === "touch" ? 12 : 6,
      });
      e.currentTarget.setPointerCapture(e.pointerId);
      if (hit) {
        state.pinnedId = hit.file_id;
        dragRef.current = {
          mode: "node",
          pointerId: e.pointerId,
          startX: sx,
          startY: sy,
          startVpX: viewportRef.current.x,
          startVpY: viewportRef.current.y,
          nodeId: hit.file_id,
          moved: false,
        };
      } else {
        dragRef.current = {
          mode: "pan",
          pointerId: e.pointerId,
          startX: sx,
          startY: sy,
          startVpX: viewportRef.current.x,
          startVpY: viewportRef.current.y,
          moved: false,
        };
      }
    },
    [],
  );

  const handlePointerMove = useCallback(
    (e: React.PointerEvent<HTMLCanvasElement>) => {
      const state = layoutRef.current;
      if (!state) return;
      const rect = e.currentTarget.getBoundingClientRect();
      const sx = e.clientX - rect.left;
      const sy = e.clientY - rect.top;
      const drag = dragRef.current;

      if (drag && drag.pointerId === e.pointerId) {
        const dx = sx - drag.startX;
        const dy = sy - drag.startY;
        if (Math.abs(dx) > 3 || Math.abs(dy) > 3) {
          drag.moved = true;
        }
        if (drag.mode === "pan") {
          if (drag.moved) {
            hasUserMovedRef.current = true;
          }
          viewportRef.current = {
            ...viewportRef.current,
            x: drag.startVpX + dx,
            y: drag.startVpY + dy,
          };
          drawCanvas();
        } else if (drag.nodeId) {
          const idx = state.nodeIndexById[drag.nodeId];
          if (idx !== undefined) {
            const world = screenToWorld(sx, sy, viewportRef.current);
            state.nodes[idx].x = world.x;
            state.nodes[idx].y = world.y;
            state.nodes[idx].vx = 0;
            state.nodes[idx].vy = 0;
            kickSimulation(0.18);
          }
        }
        return;
      }

      const visibility = computeGraphVisibility(state.nodes, state.edges, {
        hideOrphans: hideOrphansRef.current,
        query: queryRef.current,
        focusId: selectedIdRef.current,
      });
      const hit = hitTestNode(state.nodes, sx, sy, viewportRef.current, {
        visibleIds: visibility.visibleIds,
        touchPadding: 6,
      });
      const nextHover = hit ? hit.file_id : null;
      if (nextHover !== hoveredIdRef.current) {
        hoveredIdRef.current = nextHover;
        e.currentTarget.style.cursor = nextHover ? "pointer" : "grab";
        setHoveredLabel(hit ? { text: hit.virtual_path, x: sx, y: sy } : null);
        drawCanvas();
      } else if (hit) {
        setHoveredLabel({ text: hit.virtual_path, x: sx, y: sy });
      }
    },
    [drawCanvas, kickSimulation],
  );

  const handlePointerUp = useCallback(
    (e: React.PointerEvent<HTMLCanvasElement>) => {
      const state = layoutRef.current;
      const drag = dragRef.current;
      if (!drag || drag.pointerId !== e.pointerId) return;
      try {
        e.currentTarget.releasePointerCapture(e.pointerId);
      } catch {
        // Ignore capture release errors on detached pointers.
      }
      if (state && drag.mode === "node") {
        state.pinnedId = null;
        if (!drag.moved && drag.nodeId) {
          setSelectedId(drag.nodeId);
        } else {
          kickSimulation(0.2);
        }
      } else if (drag.mode === "pan" && !drag.moved) {
        setSelectedId(null);
      }
      dragRef.current = null;
    },
    [kickSimulation],
  );

  const selectedNode: LayoutNode | null = useMemo(() => {
    if (!selectedId || !layoutRef.current) return null;
    const idx = layoutRef.current.nodeIndexById[selectedId];
    return idx !== undefined ? layoutRef.current.nodes[idx] : null;
  }, [selectedId, layoutVersion]);

  const selectedLinks = useMemo(() => {
    if (!selectedNode || !graph) return { inbound: [], outbound: [] };
    const nodeById = new Map(graph.nodes.map((n) => [n.file_id, n]));
    const inbound = graph.edges
      .filter((e) => e.target === selectedNode.file_id)
      .map((e) => ({ edge: e, node: nodeById.get(e.source) }))
      .filter((x): x is { edge: typeof x.edge; node: NonNullable<typeof x.node> } => Boolean(x.node));
    const outbound = graph.edges
      .filter((e) => e.source === selectedNode.file_id)
      .map((e) => ({ edge: e, node: nodeById.get(e.target) }))
      .filter((x): x is { edge: typeof x.edge; node: NonNullable<typeof x.node> } => Boolean(x.node));
    return { inbound, outbound };
  }, [selectedNode, graph]);

  const detailContent = selectedNode ? (
    <Box sx={{ p: 1.75, display: "flex", flexDirection: "column", gap: 1.15, height: "100%", overflowY: "auto" }}>
      <Stack direction="row" alignItems="flex-start" justifyContent="space-between" spacing={0.75}>
        <Box sx={{ minWidth: 0, flex: 1 }}>
          <Typography variant="subtitle1" fontWeight={600} sx={{ lineHeight: 1.3, overflowWrap: "anywhere" }}>
            {selectedNode.label}
          </Typography>
          <Tooltip title={selectedNode.virtual_path}>
            <Typography
              variant="caption"
              color="text.secondary"
              noWrap
              sx={{
                display: "block",
                mt: 0.4,
                fontFamily: "monospace",
                fontSize: "0.7rem",
                px: 0.75,
                py: 0.25,
                borderRadius: 1,
                bgcolor: tokens.surfaceSubtle,
              }}
            >
              {selectedNode.virtual_path}
            </Typography>
          </Tooltip>
        </Box>
        <IconButton size="small" onClick={() => setSelectedId(null)} aria-label={t("knowledge.closePanel", { defaultValue: "Close" })}>
          <Dismiss fontSize="small" />
        </IconButton>
      </Stack>

      <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
        <Chip
          size="small"
          label={selectedNode.folder_group}
          sx={{
            height: 22,
            bgcolor: alpha(getFolderGroupColor(selectedNode.folder_group, selectedNode.groupIndex, mode), 0.14),
            color: getFolderGroupColor(selectedNode.folder_group, selectedNode.groupIndex, mode),
            fontWeight: 600,
          }}
        />
        <Chip
          size="small"
          variant="outlined"
          label={t("knowledge.graphWordCount", {
            defaultValue: "{{count}} words",
            count: selectedNode.word_count ?? 0,
          })}
          sx={{ height: 22, fontVariantNumeric: "tabular-nums" }}
        />
        <Chip
          size="small"
          variant="outlined"
          label={sizeToString(selectedNode.size)}
          sx={{ height: 22, fontVariantNumeric: "tabular-nums" }}
        />
      </Stack>

      <Stack direction="row" spacing={1}>
        <Button
          size="small"
          variant="contained"
          startIcon={<Open fontSize="small" />}
          onClick={() =>
            onOpenFile({
              fileUri: selectedNode.file_uri,
              virtualPath: selectedNode.virtual_path,
              name: selectedNode.name,
            })
          }
          sx={{ flex: 1, whiteSpace: "nowrap" }}
        >
          {t("knowledge.openDocument", { defaultValue: "Open" })}
        </Button>
        <Button
          size="small"
          variant="outlined"
          startIcon={<FolderOutlined fontSize="small" />}
          onClick={() =>
            onLocateFolder({
              virtualPath: selectedNode.virtual_path,
              fileUri: selectedNode.file_uri,
            })
          }
          sx={{ whiteSpace: "nowrap" }}
        >
          {t("knowledge.locateFolder", { defaultValue: "Locate" })}
        </Button>
      </Stack>

      <Divider />

      <Box>
        <Typography variant="caption" fontWeight={600} color="text.secondary" sx={{ textTransform: "uppercase", letterSpacing: "0.05em" }}>
          {t("knowledge.inboundLinks", { defaultValue: "Backlinks ({{count}})", count: selectedLinks.inbound.length })}
        </Typography>
        {selectedLinks.inbound.length === 0 ? (
          <Typography variant="body2" color="text.secondary" sx={{ mt: 0.75, fontSize: "0.82rem" }}>
            {t("knowledge.noInboundLinks", { defaultValue: "No incoming links yet." })}
          </Typography>
        ) : (
          <Stack spacing={0.5} sx={{ mt: 0.75 }}>
            {selectedLinks.inbound.map(({ edge, node }) => (
              <Button
                key={`in-${edge.source}`}
                size="small"
                variant="text"
                onClick={() => handleFocusNode(node.file_id)}
                sx={{
                  justifyContent: "space-between",
                  textAlign: "left",
                  px: 1,
                  py: 0.5,
                  bgcolor: tokens.surfaceSubtle,
                  color: tokens.textPrimary,
                  "&:hover": { bgcolor: tokens.sageHover },
                }}
              >
                <Typography variant="body2" noWrap sx={{ fontSize: "0.82rem", maxWidth: "180px" }}>
                  {node.name.replace(/\.(md|markdown|mdx)$/i, "")}
                </Typography>
                <Chip
                  size="small"
                  label={edge.match_type === "wikilink" ? "[[]]" : ".md"}
                  sx={{ height: 18, fontSize: "0.66rem", fontFamily: "monospace" }}
                />
              </Button>
            ))}
          </Stack>
        )}
      </Box>

      <Box>
        <Typography variant="caption" fontWeight={600} color="text.secondary" sx={{ textTransform: "uppercase", letterSpacing: "0.05em" }}>
          {t("knowledge.outboundLinks", { defaultValue: "Outgoing ({{count}})", count: selectedLinks.outbound.length })}
        </Typography>
        {selectedLinks.outbound.length === 0 ? (
          <Typography variant="body2" color="text.secondary" sx={{ mt: 0.75, fontSize: "0.82rem" }}>
            {t("knowledge.noOutboundLinks", { defaultValue: "No outgoing links yet." })}
          </Typography>
        ) : (
          <Stack spacing={0.5} sx={{ mt: 0.75 }}>
            {selectedLinks.outbound.map(({ edge, node }) => (
              <Button
                key={`out-${edge.target}`}
                size="small"
                variant="text"
                onClick={() => handleFocusNode(node.file_id)}
                sx={{
                  justifyContent: "space-between",
                  textAlign: "left",
                  px: 1,
                  py: 0.5,
                  bgcolor: tokens.surfaceSubtle,
                  color: tokens.textPrimary,
                  "&:hover": { bgcolor: tokens.sageHover },
                }}
              >
                <Typography variant="body2" noWrap sx={{ fontSize: "0.82rem", maxWidth: "180px" }}>
                  {node.name.replace(/\.(md|markdown|mdx)$/i, "")}
                </Typography>
                <Chip
                  size="small"
                  label={edge.match_type === "wikilink" ? "[[]]" : ".md"}
                  sx={{ height: 18, fontSize: "0.66rem", fontFamily: "monospace" }}
                />
              </Button>
            ))}
          </Stack>
        )}
      </Box>
    </Box>
  ) : null;

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2 }}>
      {/* Compact graph toolbar */}
      <Stack
        direction={{ xs: "column", md: "row" }}
        alignItems={{ xs: "stretch", md: "center" }}
        justifyContent="space-between"
        spacing={1.5}
      >
        <Stack direction={{ xs: "column", sm: "row" }} spacing={1.25} alignItems={{ xs: "stretch", sm: "center" }}>
          <TextField
            size="small"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t("knowledge.graphSearchPlaceholder", { defaultValue: "Highlight note or folder…" })}
            sx={{ minWidth: { sm: 240 } }}
            InputProps={{
              startAdornment: (
                <InputAdornment position="start">
                  <Search fontSize="small" />
                </InputAdornment>
              ),
              endAdornment: query ? (
                <InputAdornment position="end">
                  <IconButton size="small" onClick={() => setQuery("")}>
                    <Dismiss fontSize="small" />
                  </IconButton>
                </InputAdornment>
              ) : undefined,
            }}
          />
          <FormControlLabel
            control={
              <Switch
                size="small"
                checked={hideOrphans}
                onChange={(e) => setHideOrphans(e.target.checked)}
              />
            }
            label={
              <Typography variant="body2" color="text.secondary" sx={{ whiteSpace: "nowrap" }}>
                {t("knowledge.hideOrphans", { defaultValue: "Hide orphans" })}
              </Typography>
            }
            sx={{ ml: 0, mr: 0 }}
          />
        </Stack>

        <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
          {graph && (
            <Chip
              size="small"
              variant="outlined"
              label={t("knowledge.graphStatsLabel", {
                defaultValue: "{{notes}} notes · {{links}} links · {{orphans}} orphans",
                notes: graph.stats.total_notes,
                links: graph.stats.total_links,
                orphans: graph.stats.orphan_count,
              })}
              sx={{ fontVariantNumeric: "tabular-nums" }}
            />
          )}
          <Button size="small" variant="outlined" onClick={handleResetView}>
            {t("knowledge.resetView", { defaultValue: "Reset View" })}
          </Button>
          <Tooltip title={t("knowledge.refresh", { defaultValue: "Refresh" })}>
            <IconButton size="small" onClick={onRefresh} disabled={loading}>
              <ArrowSync fontSize="small" />
            </IconButton>
          </Tooltip>
        </Stack>
      </Stack>

      {/* Folder group color legend */}
      {groups.length > 0 && (
        <Stack
          direction="row"
          spacing={0.75}
          flexWrap="wrap"
          useFlexGap
        >
          {groups.map((g, idx) => {
            const c = getFolderGroupColor(g, idx, mode);
            return (
              <Chip
                key={g}
                size="small"
                label={g}
                onClick={() => setQuery((prev) => (prev === g ? "" : g))}
                icon={
                  <Box
                    sx={{
                      width: 8,
                      height: 8,
                      borderRadius: "50%",
                      bgcolor: c,
                      ml: 0.75,
                    }}
                  />
                }
                sx={{
                  height: 24,
                  fontSize: "0.75rem",
                  flexShrink: 0,
                  bgcolor: query === g ? alpha(c, 0.18) : tokens.surfaceSubtle,
                  border: `1px solid ${query === g ? c : tokens.border}`,
                }}
              />
            );
          })}
          {graph?.stats.truncated && (
            <Chip
              size="small"
              color="warning"
              variant="outlined"
              label={t("knowledge.graphTruncated", { defaultValue: "Showing top 300 notes" })}
              sx={{ height: 24, fontSize: "0.72rem" }}
            />
          )}
        </Stack>
      )}

      {/* Main Canvas + side detail card */}
      <Paper
        elevation={0}
        sx={{
          display: "flex",
          overflow: "hidden",
          borderRadius: 2.5,
          border: `1px solid ${tokens.border}`,
          bgcolor: mode === "dark" ? "#161B18" : "#FAF9F5",
          minHeight: { xs: 400, md: 480 },
          height: { xs: 420, md: 500 },
          position: "relative",
        }}
      >
        <Box
          ref={containerRef}
          sx={{
            flex: 1,
            minWidth: 0,
            position: "relative",
            touchAction: "none",
          }}
        >
          {loading && !graph ? (
            <Stack alignItems="center" justifyContent="center" sx={{ height: "100%" }} spacing={1.5}>
              <CircularProgress size={28} />
              <Typography variant="body2" color="text.secondary">
                {t("knowledge.graphLoading", { defaultValue: "Building knowledge graph…" })}
              </Typography>
            </Stack>
          ) : !graph || graph.nodes.length === 0 ? (
            <Stack alignItems="center" justifyContent="center" sx={{ height: "100%", px: 3, textAlign: "center" }} spacing={1}>
              <Typography variant="subtitle1" fontWeight={600}>
                {t("knowledge.graphEmptyTitle", { defaultValue: "No linked Markdown notes yet" })}
              </Typography>
              <Typography variant="body2" color="text.secondary" sx={{ maxWidth: 420 }}>
                {t("knowledge.graphEmptyDesc", {
                  defaultValue: "Add [[wikilinks]] or relative .md links inside your Markdown files and run full-text indexing to explore connections here.",
                })}
              </Typography>
            </Stack>
          ) : (
            <>
              <canvas
                ref={canvasRef}
                onPointerDown={handlePointerDown}
                onPointerMove={handlePointerMove}
                onPointerUp={handlePointerUp}
                onPointerCancel={handlePointerUp}
                onPointerLeave={() => {
                  hoveredIdRef.current = null;
                  setHoveredLabel(null);
                  drawCanvas();
                }}
                style={{ width: "100%", height: "100%", display: "block", cursor: "grab" }}
              />
              {hoveredLabel && (
                <Paper
                  elevation={2}
                  sx={{
                    position: "absolute",
                    left: Math.min(Math.max(12, hoveredLabel.x + 14), canvasSizeRef.current.width - 220),
                    top: Math.max(10, hoveredLabel.y - 34),
                    px: 1,
                    py: 0.35,
                    pointerEvents: "none",
                    borderRadius: 1,
                    border: `1px solid ${tokens.border}`,
                    bgcolor: alpha(tokens.surface, 0.94),
                  }}
                >
                  <Typography variant="caption" sx={{ fontFamily: "monospace", fontSize: "0.7rem" }}>
                    {hoveredLabel.text}
                  </Typography>
                </Paper>
              )}
              <Box
                sx={{
                  position: "absolute",
                  bottom: 12,
                  left: 12,
                  px: 1,
                  py: 0.4,
                  borderRadius: 1,
                  bgcolor: alpha(tokens.surface, 0.84),
                  border: `1px solid ${tokens.border}`,
                  pointerEvents: "none",
                }}
              >
                <Typography variant="caption" color="text.secondary" sx={{ fontSize: "0.7rem" }}>
                  {t("knowledge.graphHint", { defaultValue: "Drag canvas to pan · Scroll to zoom · Drag or click nodes" })}
                </Typography>
              </Box>
            </>
          )}
        </Box>

        {/* Desktop docked node inspector */}
        {!isMobile && selectedNode && (
          <Box
            sx={{
              width: 296,
              flexShrink: 0,
              borderLeft: `1px solid ${tokens.border}`,
              bgcolor: tokens.surface,
            }}
          >
            {detailContent}
          </Box>
        )}
      </Paper>

      {/* Mobile bottom sheet */}
      {isMobile && (
        <Drawer
          anchor="bottom"
          open={Boolean(selectedNode)}
          onClose={() => setSelectedId(null)}
          PaperProps={{
            sx: {
              borderTopLeftRadius: 16,
              borderTopRightRadius: 16,
              maxHeight: "68vh",
              bgcolor: tokens.surface,
            },
          }}
        >
          {detailContent}
        </Drawer>
      )}
    </Box>
  );
};

export default KnowledgeGraphTab;
