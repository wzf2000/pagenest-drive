import { alpha, Box, Stack, Tooltip, Typography, useTheme } from "@mui/material";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { FileResponse } from "../../../api/explorer.ts";
import {
  computeHistogramFromRgba,
  computeScaledSampleSize,
  formatClipPercent,
  HISTOGRAM_BINS,
  HISTOGRAM_MAX_SIDE,
  isHistogramSupportedFileName,
  normalizeHistogramBins,
  type HistogramChannel,
  type HistogramData,
} from "./histogramLogic.ts";

export interface PhotoHistogramCanvasProps {
  file: FileResponse;
  imageSrc?: string | null;
  preferElementId?: string;
  compact?: boolean;
  darkSurface?: boolean;
}

const CHANNEL_ORDER: HistogramChannel[] = ["luma", "r", "g", "b"];

const CHANNEL_LABELS: Record<HistogramChannel, string> = {
  luma: "L",
  r: "R",
  g: "G",
  b: "B",
};

function isSvgSource(src: string | undefined | null): boolean {
  if (!src) return false;
  const lower = src.trim().toLowerCase();
  if (lower.startsWith("data:image/svg+xml")) return true;
  const clean = lower.split("?")[0].split("#")[0];
  return clean.endsWith(".svg") || clean.endsWith(".svgz");
}

function sampleImageToHistogram(img: HTMLImageElement): HistogramData | null {
  try {
    if (!img.complete || img.naturalWidth <= 0 || img.naturalHeight <= 0) {
      return null;
    }
    if (isSvgSource(img.currentSrc || img.src)) {
      return null;
    }
    const { width, height } = computeScaledSampleSize(img.naturalWidth, img.naturalHeight, HISTOGRAM_MAX_SIDE);
    if (width <= 0 || height <= 0) {
      return null;
    }
    const offscreen = document.createElement("canvas");
    offscreen.width = width;
    offscreen.height = height;
    const ctx = offscreen.getContext("2d", { willReadFrequently: true });
    if (!ctx) {
      return null;
    }
    ctx.drawImage(img, 0, 0, width, height);
    const imageData = ctx.getImageData(0, 0, width, height);
    const hist = computeHistogramFromRgba(imageData.data);
    if (hist.totalPixels <= 0 || hist.maxCount <= 0) {
      return null;
    }
    return hist;
  } catch {
    // Gracefully suppress CORS SecurityError / tainted canvas exceptions.
    return null;
  }
}

const PhotoHistogramCanvas: React.FC<PhotoHistogramCanvasProps> = ({
  file,
  imageSrc,
  preferElementId,
  compact = true,
  darkSurface = false,
}) => {
  const { t } = useTranslation();
  const theme = useTheme();
  const isDark = darkSurface || theme.palette.mode === "dark";

  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const [histogram, setHistogram] = useState<HistogramData | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const [enabledChannels, setEnabledChannels] = useState<Record<HistogramChannel, boolean>>({
    luma: true,
    r: true,
    g: true,
    b: true,
  });
  const [hoveredChannel, setHoveredChannel] = useState<HistogramChannel | null>(null);

  const supported = useMemo(() => isHistogramSupportedFileName(file?.name), [file?.name]);

  useEffect(() => {
    setHistogram(null);
    setUnavailable(false);

    if (!supported || typeof document === "undefined") {
      setUnavailable(true);
      return;
    }

    let cancelled = false;
    let cleanupImg: (() => void) | null = null;
    let retryTimer: number | null = null;
    let transientImg: HTMLImageElement | null = null;

    const loadViaSrc = () => {
      if (cancelled || !imageSrc || isSvgSource(imageSrc)) {
        if (!cancelled && !preferElementId) {
          setUnavailable(true);
        }
        return;
      }
      const img = new Image();
      transientImg = img;
      img.onload = () => {
        if (cancelled) return;
        const result = sampleImageToHistogram(img);
        if (result) {
          setHistogram(result);
          setUnavailable(false);
        } else {
          setUnavailable(true);
        }
      };
      img.onerror = () => {
        if (!cancelled) {
          setUnavailable(true);
        }
      };
      img.src = imageSrc;
    };

    const tryPreferElement = (attempt: number) => {
      if (cancelled) return;
      if (!preferElementId) {
        loadViaSrc();
        return;
      }
      const el = document.getElementById(preferElementId);
      if (el instanceof HTMLImageElement) {
        if (el.complete && el.naturalWidth > 0) {
          const result = sampleImageToHistogram(el);
          if (result) {
            setHistogram(result);
            setUnavailable(false);
            return;
          }
          // Tainted or unreadable full image: fallback silently to same-origin previewSrc if available.
          if (imageSrc && imageSrc !== el.currentSrc && imageSrc !== el.src) {
            loadViaSrc();
          } else {
            setUnavailable(true);
          }
          return;
        }
        const onLoad = () => {
          if (cancelled) return;
          const result = sampleImageToHistogram(el);
          if (result) {
            setHistogram(result);
            setUnavailable(false);
          } else if (imageSrc && imageSrc !== el.currentSrc && imageSrc !== el.src) {
            loadViaSrc();
          } else {
            setUnavailable(true);
          }
        };
        const onErr = () => {
          if (!cancelled) {
            if (imageSrc) {
              loadViaSrc();
            } else {
              setUnavailable(true);
            }
          }
        };
        el.addEventListener("load", onLoad, { once: true });
        el.addEventListener("error", onErr, { once: true });
        cleanupImg = () => {
          el.removeEventListener("load", onLoad);
          el.removeEventListener("error", onErr);
        };
        return;
      }
      if (attempt < 4) {
        retryTimer = window.setTimeout(() => tryPreferElement(attempt + 1), 160 * (attempt + 1));
      } else {
        loadViaSrc();
      }
    };

    tryPreferElement(0);

    return () => {
      cancelled = true;
      cleanupImg?.();
      if (retryTimer !== null) {
        window.clearTimeout(retryTimer);
      }
      if (transientImg) {
        transientImg.onload = null;
        transientImg.onerror = null;
      }
    };
  }, [file?.id, imageSrc, preferElementId, supported]);

  const palette = useMemo(
    () =>
      isDark
        ? {
            bg: "rgba(18, 22, 20, 0.72)",
            border: "rgba(255, 255, 255, 0.12)",
            grid: "rgba(255, 255, 255, 0.08)",
            luma: "#D7DFDB",
            r: "#EB6A6A",
            g: "#59B889",
            b: "#649CE0",
            textMuted: "rgba(235, 240, 237, 0.68)",
            warn: "#F0B45B",
          }
        : {
            bg: "#F6F7F5",
            border: theme.palette.divider,
            grid: alpha(theme.palette.text.primary, 0.07),
            luma: "#4F5D55",
            r: "#D95C5C",
            g: "#4B9B73",
            b: "#4F83C2",
            textMuted: theme.palette.text.secondary,
            warn: "#B4690E",
          },
    [isDark, theme.palette.divider, theme.palette.text.primary, theme.palette.text.secondary],
  );

  const canvasHeight = compact ? 80 : 100;

  const drawHistogram = useCallback(() => {
    const canvas = canvasRef.current;
    if (!canvas || !histogram) return;
    const rect = canvas.getBoundingClientRect();
    const cssWidth = Math.max(120, Math.floor(rect.width || 240));
    const dpr = typeof window !== "undefined" ? Math.min(2, window.devicePixelRatio || 1) : 1;

    if (canvas.width !== Math.round(cssWidth * dpr) || canvas.height !== Math.round(canvasHeight * dpr)) {
      canvas.width = Math.round(cssWidth * dpr);
      canvas.height = Math.round(canvasHeight * dpr);
    }
    const ctx = canvas.getContext("2d");
    if (!ctx) return;

    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, cssWidth, canvasHeight);

    const padTop = 6;
    const padBottom = 2;
    const plotH = Math.max(16, canvasHeight - padTop - padBottom);

    // Subtle horizontal grid & quarter tone guides
    ctx.strokeStyle = palette.grid;
    ctx.lineWidth = 1;
    for (const frac of [0.25, 0.5, 0.75]) {
      const y = Math.round(padTop + plotH * frac) + 0.5;
      ctx.beginPath();
      ctx.moveTo(0, y);
      ctx.lineTo(cssWidth, y);
      ctx.stroke();

      const x = Math.round(cssWidth * frac) + 0.5;
      ctx.beginPath();
      ctx.moveTo(x, padTop);
      ctx.lineTo(x, canvasHeight - padBottom);
      ctx.stroke();
    }

    // Use a gentle peak cap (avoid 1 single pure-black/white spike flattening midtones)
    const activeChannels = hoveredChannel
      ? [hoveredChannel]
      : CHANNEL_ORDER.filter((ch) => enabledChannels[ch]);

    let peak = 0;
    for (const ch of activeChannels) {
      const bins = histogram[ch];
      for (let i = 1; i < HISTOGRAM_BINS - 1; i++) {
        if (bins[i] > peak) peak = bins[i];
      }
    }
    if (peak <= 0) {
      peak = histogram.maxCount;
    }

    const renderChannel = (ch: HistogramChannel, fillAlpha: number, strokeAlpha: number) => {
      const bins = histogram[ch];
      const norm = normalizeHistogramBins(bins, peak);
      const color = palette[ch];

      ctx.beginPath();
      ctx.moveTo(0, canvasHeight - padBottom);
      for (let i = 0; i < HISTOGRAM_BINS; i++) {
        const x = (i / (HISTOGRAM_BINS - 1)) * cssWidth;
        const y = canvasHeight - padBottom - norm[i] * plotH;
        ctx.lineTo(x, y);
      }
      ctx.lineTo(cssWidth, canvasHeight - padBottom);
      ctx.closePath();

      ctx.save();
      ctx.globalAlpha = fillAlpha;
      ctx.fillStyle = color;
      ctx.fill();
      ctx.restore();

      ctx.save();
      ctx.globalAlpha = strokeAlpha;
      ctx.strokeStyle = color;
      ctx.lineWidth = ch === "luma" ? 1.25 : 1.05;
      ctx.stroke();
      ctx.restore();
    };

    const drawOrder: HistogramChannel[] = hoveredChannel
      ? [hoveredChannel]
      : (["r", "g", "b", "luma"] as HistogramChannel[]).filter((ch) => enabledChannels[ch]);

    for (const ch of drawOrder) {
      const isFocused = hoveredChannel === ch;
      const fillAlpha = isFocused ? 0.42 : ch === "luma" ? 0.16 : 0.24;
      const strokeAlpha = isFocused ? 0.98 : ch === "luma" ? 0.85 : 0.82;
      renderChannel(ch, fillAlpha, strokeAlpha);
    }
  }, [canvasHeight, enabledChannels, histogram, hoveredChannel, palette]);

  useEffect(() => {
    drawHistogram();
  }, [drawHistogram]);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas || !histogram || typeof ResizeObserver === "undefined") {
      return;
    }
    const ro = new ResizeObserver(() => drawHistogram());
    ro.observe(canvas);
    return () => ro.disconnect();
  }, [drawHistogram, histogram]);

  if (!supported || unavailable || !histogram) {
    return null;
  }

  const toggleChannel = (ch: HistogramChannel) => {
    setEnabledChannels((prev) => {
      const next = { ...prev, [ch]: !prev[ch] };
      if (!next.luma && !next.r && !next.g && !next.b) {
        return prev;
      }
      return next;
    });
  };

  const shadowClipHigh = histogram.shadowClipRatio > 0.01;
  const highlightClipHigh = histogram.highlightClipRatio > 0.01;

  return (
    <Box
      data-pagenest-histogram="true"
      sx={{
        borderRadius: 1,
        border: `1px solid ${palette.border}`,
        bgcolor: palette.bg,
        p: 1,
        overflow: "hidden",
      }}
    >
      <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={0.5} sx={{ mb: 0.5 }}>
        <Typography
          variant="caption"
          sx={{
            fontSize: "0.68rem",
            fontWeight: 600,
            letterSpacing: "0.04em",
            textTransform: "uppercase",
            color: palette.textMuted,
          }}
        >
          {t("application:photoPro.histogramTitle", { defaultValue: "RGB Histogram" })}
        </Typography>
        <Stack direction="row" spacing={0.4} alignItems="center">
          {CHANNEL_ORDER.map((ch) => {
            const active = enabledChannels[ch];
            const color = palette[ch];
            return (
              <Tooltip
                key={ch}
                title={t(`application:photoPro.channel_${ch}`, {
                  defaultValue: ch === "luma" ? "Luminance" : ch.toUpperCase(),
                })}
              >
                <Box
                  component="button"
                  type="button"
                  aria-pressed={active}
                  aria-label={CHANNEL_LABELS[ch]}
                  onClick={() => toggleChannel(ch)}
                  onMouseEnter={() => setHoveredChannel(ch)}
                  onMouseLeave={() => setHoveredChannel(null)}
                  sx={{
                    appearance: "none",
                    border: "1px solid",
                    borderColor: active ? alpha(color, 0.72) : palette.border,
                    bgcolor: active ? alpha(color, isDark ? 0.24 : 0.14) : "transparent",
                    color: active ? color : palette.textMuted,
                    borderRadius: 0.75,
                    px: 0.55,
                    py: 0.1,
                    fontSize: "0.62rem",
                    fontWeight: 700,
                    lineHeight: 1.4,
                    cursor: "pointer",
                    transition: "all 140ms ease",
                    opacity: active ? 1 : 0.55,
                  }}
                >
                  {CHANNEL_LABELS[ch]}
                </Box>
              </Tooltip>
            );
          })}
        </Stack>
      </Stack>

      <Box
        component="canvas"
        ref={canvasRef}
        sx={{
          display: "block",
          width: "100%",
          height: `${canvasHeight}px`,
          borderRadius: 0.5,
        }}
      />

      <Stack
        direction="row"
        alignItems="center"
        justifyContent="space-between"
        spacing={0.5}
        sx={{ mt: 0.5, fontVariantNumeric: "tabular-nums" }}
      >
        <Typography
          variant="caption"
          sx={{
            fontSize: "0.65rem",
            color: shadowClipHigh ? palette.warn : palette.textMuted,
            fontWeight: shadowClipHigh ? 600 : 400,
          }}
        >
          ◀ {formatClipPercent(histogram.shadowClipRatio)}
        </Typography>
        <Typography
          variant="caption"
          sx={{
            fontSize: "0.65rem",
            color: palette.textMuted,
          }}
        >
          {t("application:photoPro.meanLuma", {
            value: Math.round(histogram.meanLuminance),
            defaultValue: "μ {{value}}",
          })}
        </Typography>
        <Typography
          variant="caption"
          sx={{
            fontSize: "0.65rem",
            color: highlightClipHigh ? palette.warn : palette.textMuted,
            fontWeight: highlightClipHigh ? 600 : 400,
          }}
        >
          {formatClipPercent(histogram.highlightClipRatio)} ▶
        </Typography>
      </Stack>
    </Box>
  );
};

export default PhotoHistogramCanvas;
