import {
  Alert,
  alpha,
  Box,
  Button,
  Chip,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  FormControlLabel,
  InputLabel,
  MenuItem,
  Select,
  Stack,
  Switch,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
  useTheme,
} from "@mui/material";
import React, { useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Entity, FileResponse } from "../../../api/explorer.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getEntityContent } from "../../../redux/thunks/file.ts";
import { formatLocalTime } from "../../../util/datetime.ts";
import { sizeToString } from "../../../util";
import ArrowSync from "../../Icons/ArrowSync.tsx";
import BranchCompare from "../../Icons/BranchCompare.tsx";
import {
  buildSplitDiffRows,
  buildUnifiedHunks,
  computeLineDiff,
  looksLikeBinaryContent,
} from "./versionDiff.ts";

const MAX_DIFF_BYTES = 2 * 1024 * 1024;

interface CachedVersionText {
  text?: string;
  binary?: boolean;
  tooLarge?: boolean;
  error?: string;
}

export interface VersionDiffDialogProps {
  open: boolean;
  onClose: () => void;
  file?: FileResponse;
  versions: Entity[];
  primaryVersionId?: string;
  initialLeftVersionId?: string;
  initialRightVersionId?: string;
}

const VersionDiffDialog = ({
  open,
  onClose,
  file,
  versions,
  primaryVersionId,
  initialLeftVersionId,
  initialRightVersionId,
}: VersionDiffDialogProps) => {
  const { t } = useTranslation();
  const theme = useTheme();
  const dispatch = useAppDispatch();

  const [leftId, setLeftId] = useState<string>("");
  const [rightId, setRightId] = useState<string>("");
  const [viewMode, setViewMode] = useState<"split" | "unified">("split");
  const [collapseContext, setCollapseContext] = useState(true);
  const [loading, setLoading] = useState(false);
  const [cacheVersion, setCacheVersion] = useState(0);
  const cacheRef = useRef<Map<string, CachedVersionText>>(new Map());

  useEffect(() => {
    cacheRef.current.clear();
    setCacheVersion((v) => v + 1);
  }, [file?.id]);

  useEffect(() => {
    if (!open || versions.length === 0) {
      return;
    }
    const defaultRight = initialRightVersionId || primaryVersionId || versions[0]?.id || "";
    const fallbackLeft =
      versions.find((v) => v.id !== defaultRight)?.id || versions[0]?.id || "";
    setRightId(defaultRight);
    setLeftId(initialLeftVersionId || fallbackLeft);
  }, [open, versions, primaryVersionId, initialLeftVersionId, initialRightVersionId]);

  useEffect(() => {
    if (!open || !file) {
      return;
    }
    const targetIds = Array.from(new Set([leftId, rightId].filter(Boolean)));
    const pending = targetIds.filter((id) => !cacheRef.current.has(id));
    if (pending.length === 0) {
      return;
    }

    let cancelled = false;
    setLoading(true);

    void Promise.all(
      pending.map(async (versionId) => {
        const meta = versions.find((v) => v.id === versionId);
        if (meta && meta.size > MAX_DIFF_BYTES) {
          cacheRef.current.set(versionId, { tooLarge: true });
          return;
        }
        try {
          const buf = await dispatch(getEntityContent(file, versionId));
          if (buf.byteLength > MAX_DIFF_BYTES) {
            cacheRef.current.set(versionId, { tooLarge: true });
            return;
          }
          if (looksLikeBinaryContent(buf)) {
            cacheRef.current.set(versionId, { binary: true });
            return;
          }
          const text = new TextDecoder("utf-8", { fatal: false }).decode(buf);
          cacheRef.current.set(versionId, { text });
        } catch (err) {
          cacheRef.current.set(versionId, {
            error: err instanceof Error ? err.message : String(err),
          });
        }
      }),
    ).finally(() => {
      if (!cancelled) {
        setLoading(false);
        setCacheVersion((v) => v + 1);
      }
    });

    return () => {
      cancelled = true;
    };
  }, [open, file, leftId, rightId, versions, dispatch]);

  const leftEntry = useMemo(() => (leftId ? cacheRef.current.get(leftId) : undefined), [leftId, cacheVersion]);
  const rightEntry = useMemo(() => (rightId ? cacheRef.current.get(rightId) : undefined), [rightId, cacheVersion]);

  const diffResult = useMemo(() => {
    if (leftEntry?.text === undefined || rightEntry?.text === undefined) {
      return null;
    }
    return computeLineDiff(leftEntry.text, rightEntry.text);
  }, [leftEntry, rightEntry]);

  const splitRows = useMemo(() => (diffResult ? buildSplitDiffRows(diffResult.rows) : []), [diffResult]);
  const unifiedItems = useMemo(
    () => (diffResult && collapseContext ? buildUnifiedHunks(diffResult.rows, 3) : []),
    [diffResult, collapseContext],
  );

  const formatVersionLabel = (v: Entity) => {
    const timeLabel = formatLocalTime(v.created_at, true);
    const cur = v.id === primaryVersionId ? ` (${t("application:fileManager.currentVersion")})` : "";
    return `${timeLabel} · ${sizeToString(v.size)}${cur}`;
  };

  const addBg = alpha(theme.palette.success.main, theme.palette.mode === "dark" ? 0.22 : 0.14);
  const delBg = alpha(theme.palette.error.main, theme.palette.mode === "dark" ? 0.22 : 0.14);
  const emptyCellBg = alpha(theme.palette.action.disabledBackground, 0.25);

  return (
    <Dialog open={open} onClose={onClose} fullWidth maxWidth="lg">
      <DialogTitle sx={{ pb: 1 }}>
        <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1.5} flexWrap="wrap">
          <Stack direction="row" alignItems="center" spacing={1}>
            <BranchCompare fontSize="small" color="primary" />
            <Typography variant="h6" component="span" sx={{ fontSize: "1rem", fontWeight: 600 }}>
              {t("application:fileManager.versionDiffTitle", {
                name: file?.name ?? "",
                defaultValue: "Version Diff — {{name}}",
              })}
            </Typography>
          </Stack>
          {diffResult && (
            <Stack direction="row" spacing={0.75} alignItems="center">
              <Chip
                size="small"
                color="success"
                variant="outlined"
                label={`+${diffResult.stats.additions}`}
                sx={{ fontVariantNumeric: "tabular-nums" }}
              />
              <Chip
                size="small"
                color="error"
                variant="outlined"
                label={`-${diffResult.stats.deletions}`}
                sx={{ fontVariantNumeric: "tabular-nums" }}
              />
              <Chip
                size="small"
                variant="outlined"
                label={`=${diffResult.stats.unchanged}`}
                sx={{ fontVariantNumeric: "tabular-nums" }}
              />
            </Stack>
          )}
        </Stack>
      </DialogTitle>
      <DialogContent dividers sx={{ display: "flex", flexDirection: "column", gap: 1.5, minHeight: 420 }}>
        <Stack direction={{ xs: "column", md: "row" }} spacing={1.25} alignItems={{ md: "center" }}>
          <FormControl size="small" sx={{ minWidth: 230, flex: 1 }}>
            <InputLabel>{t("application:fileManager.diffBaseVersion", { defaultValue: "Base Version" })}</InputLabel>
            <Select
              value={leftId}
              label={t("application:fileManager.diffBaseVersion", { defaultValue: "Base Version" })}
              onChange={(e) => setLeftId(e.target.value)}
            >
              {versions.map((v) => (
                <MenuItem key={v.id} value={v.id}>
                  {formatVersionLabel(v)}
                </MenuItem>
              ))}
            </Select>
          </FormControl>
          <Button
            size="small"
            variant="outlined"
            startIcon={<ArrowSync fontSize="small" />}
            onClick={() => {
              setLeftId(rightId);
              setRightId(leftId);
            }}
            sx={{ alignSelf: { xs: "flex-start", md: "center" }, flexShrink: 0 }}
          >
            {t("application:fileManager.diffSwapVersions", { defaultValue: "Swap" })}
          </Button>
          <FormControl size="small" sx={{ minWidth: 230, flex: 1 }}>
            <InputLabel>{t("application:fileManager.diffTargetVersion", { defaultValue: "Target Version" })}</InputLabel>
            <Select
              value={rightId}
              label={t("application:fileManager.diffTargetVersion", { defaultValue: "Target Version" })}
              onChange={(e) => setRightId(e.target.value)}
            >
              {versions.map((v) => (
                <MenuItem key={v.id} value={v.id}>
                  {formatVersionLabel(v)}
                </MenuItem>
              ))}
            </Select>
          </FormControl>
          <ToggleButtonGroup
            size="small"
            exclusive
            value={viewMode}
            onChange={(_e, next) => next && setViewMode(next)}
          >
            <ToggleButton value="split">
              {t("application:fileManager.diffModeSplit", { defaultValue: "Split" })}
            </ToggleButton>
            <ToggleButton value="unified">
              {t("application:fileManager.diffModeUnified", { defaultValue: "Unified" })}
            </ToggleButton>
          </ToggleButtonGroup>
          {viewMode === "unified" && (
            <FormControlLabel
              control={
                <Switch
                  size="small"
                  checked={collapseContext}
                  onChange={(e) => setCollapseContext(e.target.checked)}
                />
              }
              label={
                <Typography variant="caption">
                  {t("application:fileManager.diffCollapseUnchanged", { defaultValue: "Collapse context" })}
                </Typography>
              }
              sx={{ ml: 0.5 }}
            />
          )}
        </Stack>

        {loading && (
          <Stack direction="row" spacing={1} alignItems="center" justifyContent="center" sx={{ py: 6 }}>
            <CircularProgress size={20} />
            <Typography variant="body2" color="text.secondary">
              {t("application:fileManager.diffLoading", { defaultValue: "Loading version contents..." })}
            </Typography>
          </Stack>
        )}

        {!loading && (leftEntry?.tooLarge || rightEntry?.tooLarge) && (
          <Alert severity="warning">
            {t("application:fileManager.diffTooLarge", {
              defaultValue: "File exceeds the 2 MB inline text diff limit.",
            })}
          </Alert>
        )}

        {!loading && (leftEntry?.binary || rightEntry?.binary) && (
          <Alert severity="warning">
            {t("application:fileManager.diffBinaryUnsupported", {
              defaultValue: "Binary content cannot be compared line-by-line.",
            })}
          </Alert>
        )}

        {!loading && (leftEntry?.error || rightEntry?.error) && (
          <Alert severity="error">{leftEntry?.error || rightEntry?.error}</Alert>
        )}

        {!loading && diffResult && diffResult.rows.length > 0 && diffResult.stats.additions === 0 && diffResult.stats.deletions === 0 && (
          <Alert severity="info">
            {t("application:fileManager.diffNoChanges", {
              defaultValue: "The two selected versions have identical text content.",
            })}
          </Alert>
        )}

        {!loading && diffResult && (
          <Box
            sx={{
              border: "1px solid",
              borderColor: "divider",
              borderRadius: 1,
              overflow: "auto",
              maxHeight: "62vh",
              fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
              fontSize: "12px",
              lineHeight: 1.55,
              bgcolor: "background.default",
            }}
          >
            {viewMode === "unified" ? (
              <Box sx={{ minWidth: 640 }}>
                {(collapseContext
                  ? unifiedItems
                  : diffResult.rows.map((r) => ({ type: "line" as const, row: r }))
                ).map((item, idx) => {
                  if (item.type === "header") {
                    return (
                      <Box
                        key={`h-${idx}`}
                        sx={{
                          px: 1.5,
                          py: 0.5,
                          bgcolor: "action.hover",
                          color: "text.secondary",
                          fontSize: "11px",
                          borderY: "1px solid",
                          borderColor: "divider",
                        }}
                      >
                        {item.label}
                      </Box>
                    );
                  }
                  const r = item.row;
                  const bg = r.kind === "insert" ? addBg : r.kind === "delete" ? delBg : "transparent";
                  const marker = r.kind === "insert" ? "+" : r.kind === "delete" ? "-" : " ";
                  return (
                    <Box
                      key={`u-${idx}`}
                      sx={{
                        display: "grid",
                        gridTemplateColumns: "48px 48px 20px 1fr",
                        bgcolor: bg,
                        borderBottom: `1px solid ${alpha(theme.palette.divider, 0.35)}`,
                      }}
                    >
                      <Box sx={{ px: 1, color: "text.secondary", textAlign: "right", userSelect: "none" }}>
                        {r.oldLineNumber ?? ""}
                      </Box>
                      <Box sx={{ px: 1, color: "text.secondary", textAlign: "right", userSelect: "none" }}>
                        {r.newLineNumber ?? ""}
                      </Box>
                      <Box sx={{ textAlign: "center", fontWeight: 700, userSelect: "none" }}>{marker}</Box>
                      <Box sx={{ px: 1, whiteSpace: "pre-wrap", wordBreak: "break-word" }}>{r.text || " "}</Box>
                    </Box>
                  );
                })}
              </Box>
            ) : (
              <Box sx={{ minWidth: 820 }}>
                {splitRows.map((row, idx) => (
                  <Box
                    key={`s-${idx}`}
                    sx={{
                      display: "grid",
                      gridTemplateColumns: "48px 1fr 48px 1fr",
                      borderBottom: `1px solid ${alpha(theme.palette.divider, 0.35)}`,
                    }}
                  >
                    <Box
                      sx={{
                        px: 1,
                        color: "text.secondary",
                        textAlign: "right",
                        userSelect: "none",
                        bgcolor: row.left?.kind === "delete" ? delBg : !row.left ? emptyCellBg : "transparent",
                      }}
                    >
                      {row.left?.lineNumber ?? ""}
                    </Box>
                    <Box
                      sx={{
                        px: 1,
                        whiteSpace: "pre-wrap",
                        wordBreak: "break-word",
                        borderRight: "1px solid",
                        borderColor: "divider",
                        bgcolor: row.left?.kind === "delete" ? delBg : !row.left ? emptyCellBg : "transparent",
                      }}
                    >
                      {row.left ? row.left.text || " " : ""}
                    </Box>
                    <Box
                      sx={{
                        px: 1,
                        color: "text.secondary",
                        textAlign: "right",
                        userSelect: "none",
                        bgcolor: row.right?.kind === "insert" ? addBg : !row.right ? emptyCellBg : "transparent",
                      }}
                    >
                      {row.right?.lineNumber ?? ""}
                    </Box>
                    <Box
                      sx={{
                        px: 1,
                        whiteSpace: "pre-wrap",
                        wordBreak: "break-word",
                        bgcolor: row.right?.kind === "insert" ? addBg : !row.right ? emptyCellBg : "transparent",
                      }}
                    >
                      {row.right ? row.right.text || " " : ""}
                    </Box>
                  </Box>
                ))}
              </Box>
            )}
          </Box>
        )}
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>{t("application:modals.close", { defaultValue: "Close" })}</Button>
      </DialogActions>
    </Dialog>
  );
};

export default VersionDiffDialog;
