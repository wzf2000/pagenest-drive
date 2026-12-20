import {
  alpha,
  Alert,
  Box,
  Button,
  Checkbox,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  FormControlLabel,
  Grid,
  IconButton,
  LinearProgress,
  Paper,
  Radio,
  RadioGroup,
  Slider,
  Stack,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import React, { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { getFileEntityUrl } from "../../../api/api.ts";
import { FileResponse } from "../../../api/explorer.ts";
import { getAccessToken } from "../../../api/request.ts";
import { clearSelected } from "../../../redux/fileManagerSlice.ts";
import { closeBatchImageOptimizeDialog } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { refreshFileList, updateUserCapacity } from "../../../redux/thunks/filemanager.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { getFileLinkedUri, sizeToString } from "../../../util";
import CheckCircleFilled from "../../Icons/CheckCircleFilled.tsx";
import Dismiss from "../../Icons/Dismiss.tsx";
import ImageEdit from "../../Icons/ImageEdit.tsx";
import { FileManagerIndex } from "../FileManager.tsx";
import {
  buildOptimizedOutputPath,
  canOverwriteInPlace,
  clampQuality,
  computeSavingsPercent,
  computeScaledDimensions,
  MAX_DIMENSION_PRESETS,
  myUriToVirtualPath,
  OptimizeOutputMode,
  OptimizeTargetFormat,
  resolveOutputMimeAndExt,
} from "./imageOptimizerLogic.ts";

interface QueueItemState {
  id: string;
  file: FileResponse;
  status: "pending" | "processing" | "ready" | "uploading" | "uploaded" | "error";
  error?: string;
  optimizedBlob?: Blob;
  originalBytes: number;
  optimizedBytes?: number;
  origWidth?: number;
  origHeight?: number;
  outWidth?: number;
  outHeight?: number;
  virtualPath: string;
  targetName: string;
}

async function decodeImageSource(blob: Blob): Promise<{
  source: CanvasImageSource;
  width: number;
  height: number;
  cleanup: () => void;
}> {
  if (typeof createImageBitmap === "function") {
    const bitmap = await createImageBitmap(blob);
    return {
      source: bitmap,
      width: bitmap.width,
      height: bitmap.height,
      cleanup: () => bitmap.close(),
    };
  }
  const url = URL.createObjectURL(blob);
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new Image();
      el.onload = () => resolve(el);
      el.onerror = () => reject(new Error("Failed to decode image"));
      el.src = url;
    });
    return {
      source: img,
      width: img.naturalWidth || img.width,
      height: img.naturalHeight || img.height,
      cleanup: () => URL.revokeObjectURL(url),
    };
  } catch (err) {
    URL.revokeObjectURL(url);
    throw err;
  }
}

async function optimizeImageBlobInBrowser(
  sourceBlob: Blob,
  format: OptimizeTargetFormat,
  quality: number,
  maxDimension: number,
): Promise<{
  blob: Blob;
  origWidth: number;
  origHeight: number;
  outWidth: number;
  outHeight: number;
}> {
  const decoded = await decodeImageSource(sourceBlob);
  try {
    const scaled = computeScaledDimensions(decoded.width, decoded.height, maxDimension);
    const canvas = document.createElement("canvas");
    canvas.width = scaled.width;
    canvas.height = scaled.height;
    const ctx = canvas.getContext("2d");
    if (!ctx) {
      throw new Error("Canvas 2D context unavailable");
    }
    if (format === "image/jpeg") {
      // Fill transparent backgrounds with crisp white before JPEG encoding.
      ctx.fillStyle = "#FFFFFF";
      ctx.fillRect(0, 0, scaled.width, scaled.height);
    }
    ctx.drawImage(decoded.source, 0, 0, scaled.width, scaled.height);

    const outBlob = await new Promise<Blob>((resolve, reject) => {
      canvas.toBlob(
        (b) => {
          if (b) resolve(b);
          else reject(new Error("Browser failed to encode target image format"));
        },
        format,
        format === "image/png" ? undefined : clampQuality(quality),
      );
    });

    return {
      blob: outBlob,
      origWidth: decoded.width,
      origHeight: decoded.height,
      outWidth: scaled.width,
      outHeight: scaled.height,
    };
  } finally {
    decoded.cleanup();
  }
}

const BatchImageOptimizeDialog: React.FC = () => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const mode = theme.palette.mode === "dark" ? "dark" : "light";
  const tokens = useMemo(() => getPageNestTokens(mode), [mode]);

  const open = Boolean(useAppSelector((state) => state.globalState.batchImageOptimizeDialogOpen));
  const targetFiles = useAppSelector((state) => state.globalState.batchImageOptimizeDialogFiles) ?? [];
  const fmIndex = useAppSelector((state) => state.globalState.batchImageOptimizeDialogIndex) ?? FileManagerIndex.main;

  const [format, setFormat] = useState<OptimizeTargetFormat>("image/webp");
  const [quality, setQuality] = useState<number>(0.82);
  const [maxDimension, setMaxDimension] = useState<number>(1920);
  const [outputMode, setOutputMode] = useState<OptimizeOutputMode>("subfolder");
  const [overwriteConfirmed, setOverwriteConfirmed] = useState(false);
  const [busy, setBusy] = useState<"idle" | "optimizing" | "uploading">("idle");
  const [progress, setProgress] = useState(0);
  const [items, setItems] = useState<QueueItemState[]>([]);

  const overwriteAllowed = useMemo(
    () => canOverwriteInPlace(targetFiles, format),
    [targetFiles, format],
  );

  // Safely fall back to subfolder mode when target format changes and no longer matches source extensions.
  useEffect(() => {
    if (!overwriteAllowed && outputMode === "overwrite") {
      setOutputMode("subfolder");
      setOverwriteConfirmed(false);
    }
  }, [overwriteAllowed, outputMode]);

  useEffect(() => {
    if (open) {
      setBusy("idle");
      setProgress(0);
      setOverwriteConfirmed(false);
      setItems(
        targetFiles.map((file) => {
          const out = buildOptimizedOutputPath(file.path, format, outputMode);
          return {
            id: file.id,
            file,
            status: "pending",
            originalBytes: file.size ?? 0,
            virtualPath: out.virtualPath,
            targetName: out.targetName,
          };
        }),
      );
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, targetFiles]);

  // Keep output path previews in sync only when target format or output mode changes.
  useEffect(() => {
    if (!open) return;
    setItems((prev) =>
      prev.map((item) => {
        const out = buildOptimizedOutputPath(item.file.path, format, outputMode);
        return {
          ...item,
          virtualPath: out.virtualPath,
          targetName: out.targetName,
          status: item.status === "uploaded" ? "uploaded" : "pending",
          optimizedBlob: item.status === "uploaded" ? item.optimizedBlob : undefined,
          optimizedBytes: item.status === "uploaded" ? item.optimizedBytes : undefined,
          error: undefined,
        };
      }),
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [format, outputMode]);

  const handleClose = useCallback(() => {
    if (busy === "idle") {
      dispatch(closeBatchImageOptimizeDialog());
    }
  }, [busy, dispatch]);

  const runOptimize = useCallback(async () => {
    if (items.length === 0 || busy !== "idle") return;
    setBusy("optimizing");
    setProgress(0);
    let done = 0;
    try {
      for (let i = 0; i < items.length; i++) {
        const current = items[i];
        const out = buildOptimizedOutputPath(current.file.path, format, outputMode);
        setItems((prev) =>
          prev.map((it) => (it.id === current.id ? { ...it, status: "processing", error: undefined } : it)),
        );
        try {
          const srcVPath = myUriToVirtualPath(current.file.path);
          const token = await dispatch(getAccessToken());
          const headers: Record<string, string> = {};
          if (token) headers["Authorization"] = token;

          let sourceBlob: Blob | null = null;
          // Prefer same-origin streaming download to avoid CORS / mismatched siteURL issues.
          const sameOriginResp = await fetch(
            `/api/ext/v1/cli/download?path=${encodeURIComponent(srcVPath)}`,
            { credentials: "include", headers },
          );
          if (sameOriginResp.ok) {
            const ct = (sameOriginResp.headers.get("content-type") ?? "").toLowerCase();
            if (!ct.includes("application/json")) {
              sourceBlob = await sameOriginResp.blob();
            }
          }
          if (!sourceBlob) {
            const urlRes = await dispatch(getFileEntityUrl({ uris: [getFileLinkedUri(current.file)] }));
            const srcUrl = urlRes?.urls?.[0]?.url;
            if (!srcUrl) {
              throw new Error("Download URL unavailable");
            }
            const parsed = new URL(srcUrl, window.location.origin);
            const fallbackResp = await fetch(srcUrl, {
              credentials: parsed.origin === window.location.origin ? "include" : "omit",
            });
            if (!fallbackResp.ok) {
              throw new Error(`HTTP ${fallbackResp.status}`);
            }
            sourceBlob = await fallbackResp.blob();
          }
          const optimized = await optimizeImageBlobInBrowser(sourceBlob, format, quality, maxDimension);
          setItems((prev) =>
            prev.map((it) =>
              it.id === current.id
                ? {
                    ...it,
                    status: "ready",
                    originalBytes: sourceBlob.size || it.originalBytes,
                    optimizedBlob: optimized.blob,
                    optimizedBytes: optimized.blob.size,
                    origWidth: optimized.origWidth,
                    origHeight: optimized.origHeight,
                    outWidth: optimized.outWidth,
                    outHeight: optimized.outHeight,
                    virtualPath: out.virtualPath,
                    targetName: out.targetName,
                  }
                : it,
            ),
          );
        } catch (err) {
          setItems((prev) =>
            prev.map((it) =>
              it.id === current.id
                ? {
                    ...it,
                    status: "error",
                    error: err instanceof Error ? err.message : "Optimization failed",
                  }
                : it,
            ),
          );
        }
        done++;
        setProgress(Math.round((done / items.length) * 100));
      }
    } finally {
      setBusy("idle");
    }
  }, [items, busy, format, outputMode, quality, maxDimension, dispatch]);

  const readyItems = useMemo(() => items.filter((it) => it.status === "ready" && it.optimizedBlob), [items]);
  const totals = useMemo(() => {
    const computed = items.filter((it) => typeof it.optimizedBytes === "number");
    const orig = computed.reduce((s, it) => s + it.originalBytes, 0);
    const opt = computed.reduce((s, it) => s + (it.optimizedBytes ?? 0), 0);
    return {
      count: computed.length,
      orig,
      opt,
      savingsPct: computeSavingsPercent(orig, opt),
    };
  }, [items]);

  const handleUploadAll = useCallback(async () => {
    if (readyItems.length === 0 || busy !== "idle") return;
    if (outputMode === "overwrite" && !overwriteConfirmed) return;

    setBusy("uploading");
    setProgress(0);
    let succeeded = 0;
    let failed = 0;
    try {
      const token = await dispatch(getAccessToken());
      for (let i = 0; i < readyItems.length; i++) {
        const item = readyItems[i];
        setItems((prev) =>
          prev.map((it) => (it.id === item.id ? { ...it, status: "uploading", error: undefined } : it)),
        );
        try {
          const { mime } = resolveOutputMimeAndExt(format);
          const form = new FormData();
          form.append(
            "file",
            new File([item.optimizedBlob!], item.targetName, { type: item.optimizedBlob!.type || mime }),
          );
          form.append("path", item.virtualPath);
          form.append("overwrite", "true");

          const headers: Record<string, string> = {};
          if (token) headers["Authorization"] = token;

          const resp = await fetch(
            `/api/ext/v1/cli/upload?path=${encodeURIComponent(item.virtualPath)}&overwrite=true`,
            {
              method: "POST",
              credentials: "include",
              headers,
              body: form,
            },
          );
          const json = await resp.json();
          if (!resp.ok || (typeof json?.code === "number" && json.code !== 0)) {
            throw new Error(json?.msg || `HTTP ${resp.status}`);
          }
          succeeded++;
          setItems((prev) =>
            prev.map((it) => (it.id === item.id ? { ...it, status: "uploaded" } : it)),
          );
        } catch (err) {
          failed++;
          setItems((prev) =>
            prev.map((it) =>
              it.id === item.id
                ? {
                    ...it,
                    status: "error",
                    error: err instanceof Error ? err.message : "Upload failed",
                  }
                : it,
            ),
          );
        }
        setProgress(Math.round(((i + 1) / readyItems.length) * 100));
      }

      if (succeeded > 0) {
        await dispatch(refreshFileList(fmIndex));
        dispatch(updateUserCapacity(fmIndex));
        dispatch(clearSelected({ index: fmIndex, value: undefined }));
        enqueueSnackbar({
          message: t("imageOptimizer.uploadSuccessToast", {
            defaultValue: "Uploaded {{count}} optimized images to Drive",
            count: succeeded,
          }),
          variant: "success",
        });
      }
      if (failed > 0) {
        enqueueSnackbar({
          message: t("imageOptimizer.uploadPartialToast", {
            defaultValue: "{{count}} image(s) failed to upload",
            count: failed,
          }),
          variant: "warning",
        });
      }
    } finally {
      setBusy("idle");
    }
  }, [readyItems, busy, outputMode, overwriteConfirmed, dispatch, format, fmIndex, t]);

  const isPng = format === "image/png";

  return (
    <Dialog
      open={open}
      onClose={handleClose}
      maxWidth="md"
      fullWidth
      aria-labelledby="batch-image-optimize-title"
    >
      <DialogTitle
        id="batch-image-optimize-title"
        sx={{
          pb: 1.5,
          borderBottom: `1px solid ${tokens.border}`,
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          gap: 1.5,
        }}
      >
        <Box sx={{ display: "flex", alignItems: "center", gap: 1.25, minWidth: 0 }}>
          <ImageEdit sx={{ color: tokens.primary }} />
          <Box sx={{ minWidth: 0 }}>
            <Typography variant="subtitle1" fontWeight={600} noWrap>
              {t("imageOptimizer.title", { defaultValue: "Batch Image Optimizer" })}
            </Typography>
            <Typography variant="caption" color="text.secondary" noWrap sx={{ display: "block" }}>
              {t("imageOptimizer.subtitle", {
                defaultValue: "Runs 100% locally in your browser via Canvas — zero server CPU load",
              })}
            </Typography>
          </Box>
        </Box>
        <IconButton size="small" onClick={handleClose} disabled={busy !== "idle"} aria-label={t("imageOptimizer.close", { defaultValue: "Close" })}>
          <Dismiss fontSize="small" />
        </IconButton>
      </DialogTitle>

      <DialogContent sx={{ pt: 2.5 }}>
        <Grid container spacing={2} sx={{ mb: 2 }}>
          <Grid item xs={12} sm={6}>
            <Typography variant="caption" color="text.secondary" fontWeight={600} sx={{ display: "block", mb: 0.75 }}>
              {t("imageOptimizer.targetFormat", { defaultValue: "Target Format" })}
            </Typography>
            <ToggleButtonGroup
              size="small"
              exclusive
              fullWidth
              value={format}
              disabled={busy !== "idle"}
              onChange={(_, val: OptimizeTargetFormat | null) => {
                if (val) setFormat(val);
              }}
            >
              <ToggleButton value="image/webp">{t("imageOptimizer.formatWebp", { defaultValue: "WebP (Best)" })}</ToggleButton>
              <ToggleButton value="image/jpeg">JPEG</ToggleButton>
              <ToggleButton value="image/png">PNG</ToggleButton>
            </ToggleButtonGroup>
          </Grid>

          <Grid item xs={12} sm={6}>
            <Typography variant="caption" color="text.secondary" fontWeight={600} sx={{ display: "block", mb: 0.75 }}>
              {t("imageOptimizer.maxEdge", { defaultValue: "Max Dimension" })}
            </Typography>
            <ToggleButtonGroup
              size="small"
              exclusive
              fullWidth
              value={maxDimension}
              disabled={busy !== "idle"}
              onChange={(_, val: number | null) => {
                if (val !== null) setMaxDimension(val);
              }}
            >
              {MAX_DIMENSION_PRESETS.map((preset) => (
                <ToggleButton key={preset} value={preset} sx={{ fontVariantNumeric: "tabular-nums" }}>
                  {preset === 0 ? t("imageOptimizer.originalSize", { defaultValue: "Orig" }) : `${preset}`}
                </ToggleButton>
              ))}
            </ToggleButtonGroup>
          </Grid>

          <Grid item xs={12} sm={6}>
            <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "center", mb: 0.25 }}>
              <Typography variant="caption" color="text.secondary" fontWeight={600}>
                {t("imageOptimizer.quality", { defaultValue: "Quality" })}
              </Typography>
              <Typography variant="caption" fontWeight={600} sx={{ fontVariantNumeric: "tabular-nums" }}>
                {isPng
                  ? t("imageOptimizer.losslessLabel", { defaultValue: "Lossless" })
                  : `${Math.round(quality * 100)}%`}
              </Typography>
            </Box>
            <Slider
              size="small"
              min={0.5}
              max={0.98}
              step={0.01}
              value={quality}
              disabled={isPng || busy !== "idle"}
              onChange={(_, v) => setQuality(v as number)}
              aria-label={t("imageOptimizer.quality", { defaultValue: "Quality" })}
            />
            {isPng && (
              <Typography variant="caption" color="text.secondary">
                {t("imageOptimizer.pngLosslessHint", {
                  defaultValue: "PNG is lossless — resize dimensions or choose WebP for smaller files.",
                })}
              </Typography>
            )}
          </Grid>

          <Grid item xs={12} sm={6}>
            <FormControl component="fieldset" disabled={busy !== "idle"}>
              <Typography variant="caption" color="text.secondary" fontWeight={600} sx={{ display: "block", mb: 0.25 }}>
                {t("imageOptimizer.outputMode", { defaultValue: "Output Destination" })}
              </Typography>
              <RadioGroup
                value={outputMode}
                onChange={(e) => {
                  const val = e.target.value as OptimizeOutputMode;
                  setOutputMode(val);
                  if (val !== "overwrite") setOverwriteConfirmed(false);
                }}
              >
                <FormControlLabel
                  value="subfolder"
                  control={<Radio size="small" />}
                  label={
                    <Typography variant="body2">
                      {t("imageOptimizer.modeSubfolder", { defaultValue: "Save to optimized/ subfolder (safe)" })}
                    </Typography>
                  }
                />
                <FormControlLabel
                  value="overwrite"
                  disabled={!overwriteAllowed}
                  control={<Radio size="small" />}
                  label={
                    <Typography variant="body2" color={overwriteAllowed ? "text.primary" : "text.disabled"}>
                      {t("imageOptimizer.modeOverwrite", { defaultValue: "Overwrite originals (same format only)" })}
                    </Typography>
                  }
                />
              </RadioGroup>
            </FormControl>
          </Grid>
        </Grid>

        {outputMode === "overwrite" && overwriteAllowed && (
          <Alert severity="warning" sx={{ mb: 2 }}>
            <Typography variant="body2" sx={{ mb: 0.5 }}>
              {t("imageOptimizer.overwriteWarning", {
                defaultValue: "Original images will be replaced with the compressed output in place.",
              })}
            </Typography>
            <FormControlLabel
              control={
                <Checkbox
                  size="small"
                  checked={overwriteConfirmed}
                  onChange={(e) => setOverwriteConfirmed(e.target.checked)}
                />
              }
              label={
                <Typography variant="caption" fontWeight={600}>
                  {t("imageOptimizer.overwriteConfirm", {
                    defaultValue: "I understand and want to overwrite the original files",
                  })}
                </Typography>
              }
            />
          </Alert>
        )}

        {busy !== "idle" && (
          <Box sx={{ mb: 2 }}>
            <Box sx={{ display: "flex", justifyContent: "space-between", mb: 0.5 }}>
              <Typography variant="caption" fontWeight={500}>
                {busy === "optimizing"
                  ? t("imageOptimizer.statusCompressing", { defaultValue: "Optimizing locally..." })
                  : t("imageOptimizer.statusUploading", { defaultValue: "Uploading optimized files..." })}
              </Typography>
              <Typography variant="caption" sx={{ fontVariantNumeric: "tabular-nums" }}>
                {progress}%
              </Typography>
            </Box>
            <LinearProgress variant="determinate" value={progress} sx={{ height: 6, borderRadius: 99 }} />
          </Box>
        )}

        {/* Queue List */}
        <Paper
          variant="outlined"
          sx={{
            borderRadius: 2,
            borderColor: tokens.border,
            maxHeight: 280,
            overflowY: "auto",
          }}
        >
          {items.map((item, idx) => {
            const savings =
              typeof item.optimizedBytes === "number"
                ? computeSavingsPercent(item.originalBytes, item.optimizedBytes)
                : null;
            return (
              <Box
                key={item.id}
                sx={{
                  px: 1.75,
                  py: 1.25,
                  borderBottom: idx < items.length - 1 ? `1px solid ${tokens.border}` : "none",
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "space-between",
                  flexWrap: "wrap",
                  gap: 1,
                }}
              >
                <Box sx={{ minWidth: 160, flex: 1 }}>
                  <Typography variant="body2" fontWeight={600} noWrap>
                    {item.file.name}
                  </Typography>
                  <Typography variant="caption" color="text.secondary" noWrap sx={{ display: "block" }}>
                    → {item.virtualPath}
                  </Typography>
                  {item.error && (
                    <Typography variant="caption" color="error" sx={{ display: "block" }}>
                      {item.error}
                    </Typography>
                  )}
                </Box>

                <Stack direction="row" spacing={1} alignItems="center" sx={{ flexWrap: "wrap", fontVariantNumeric: "tabular-nums" }}>
                  <Typography variant="caption" color="text.secondary">
                    {sizeToString(item.originalBytes)}
                    {typeof item.optimizedBytes === "number" ? ` → ${sizeToString(item.optimizedBytes)}` : ""}
                  </Typography>
                  {item.outWidth && item.outHeight && (
                    <Typography variant="caption" color="text.disabled">
                      ({item.outWidth}×{item.outHeight})
                    </Typography>
                  )}
                  {savings !== null && (
                    <Chip
                      size="small"
                      label={savings >= 0 ? `-${savings}%` : `+${Math.abs(savings)}%`}
                      sx={{
                        height: 20,
                        fontSize: "0.7rem",
                        fontWeight: 600,
                        bgcolor: savings >= 0 ? alpha(tokens.success, 0.14) : alpha(tokens.warning, 0.16),
                        color: savings >= 0 ? tokens.success : tokens.warning,
                      }}
                    />
                  )}
                  {item.status === "uploaded" && <CheckCircleFilled fontSize="small" sx={{ color: tokens.success }} />}
                  {item.status === "processing" && (
                    <Chip size="small" label={t("imageOptimizer.badgeWorking", { defaultValue: "Working" })} sx={{ height: 20 }} />
                  )}
                  {item.status === "uploading" && (
                    <Chip size="small" label={t("imageOptimizer.badgeUploading", { defaultValue: "Uploading" })} sx={{ height: 20 }} />
                  )}
                </Stack>
              </Box>
            );
          })}
        </Paper>

        {totals.count > 0 && (
          <Box
            sx={{
              mt: 1.5,
              px: 1.5,
              py: 1,
              borderRadius: 1.5,
              bgcolor: tokens.surfaceSubtle,
              display: "flex",
              justifyContent: "space-between",
              alignItems: "center",
              flexWrap: "wrap",
              gap: 1,
              fontVariantNumeric: "tabular-nums",
            }}
          >
            <Typography variant="body2" fontWeight={500}>
              {t("imageOptimizer.totalSummary", {
                defaultValue: "Total ({{count}} files): {{orig}} → {{opt}}",
                count: totals.count,
                orig: sizeToString(totals.orig),
                opt: sizeToString(totals.opt),
              })}
            </Typography>
            <Chip
              size="small"
              color={totals.savingsPct >= 0 ? "success" : "warning"}
              variant="outlined"
              label={
                totals.savingsPct >= 0
                  ? t("imageOptimizer.totalSaved", { defaultValue: "Saved {{pct}}%", pct: totals.savingsPct })
                  : t("imageOptimizer.totalLarger", { defaultValue: "+{{pct}}% larger", pct: Math.abs(totals.savingsPct) })
              }
            />
          </Box>
        )}
      </DialogContent>

      <DialogActions
        sx={{
          px: 3,
          py: 1.75,
          borderTop: `1px solid ${tokens.border}`,
          display: "flex",
          justifyContent: "space-between",
          flexWrap: "wrap",
          gap: 1,
        }}
      >
        <Button onClick={handleClose} disabled={busy !== "idle"}>
          {t("imageOptimizer.close", { defaultValue: "Close" })}
        </Button>
        <Box sx={{ display: "flex", gap: 1, flexWrap: "wrap" }}>
          <Button
            variant="outlined"
            disabled={items.length === 0 || busy !== "idle"}
            onClick={() => void runOptimize()}
          >
            {totals.count > 0
              ? t("imageOptimizer.reprocess", { defaultValue: "Re-run Preview" })
              : t("imageOptimizer.processPreview", { defaultValue: "Compress & Preview" })}
          </Button>
          <Button
            variant="contained"
            disabled={
              readyItems.length === 0 ||
              busy !== "idle" ||
              (outputMode === "overwrite" && !overwriteConfirmed)
            }
            onClick={() => void handleUploadAll()}
          >
            {t("imageOptimizer.uploadBtn", {
              defaultValue: "Upload ({{count}})",
              count: readyItems.length,
            })}
          </Button>
        </Box>
      </DialogActions>
    </Dialog>
  );
};

export default BatchImageOptimizeDialog;
