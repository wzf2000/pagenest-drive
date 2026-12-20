import {
  Alert,
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  IconButton,
  Stack,
  Switch,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
  useTheme,
} from "@mui/material";
import dayjs from "dayjs";
import { enqueueSnackbar } from "notistack";
import React, { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { PAGENEST_DARK_TOKENS, PAGENEST_LIGHT_TOKENS } from "../../theme/pagenestTheme.ts";
import { copyToClipboard } from "../../util";
import { encodeQrCode, qrMatrixToSvg, qrMatrixToSvgPath } from "../../util/qrCode.ts";
import CopyOutlined from "../Icons/CopyOutlined.tsx";
import Dismiss from "../Icons/Dismiss.tsx";
import Download from "../Icons/Download.tsx";

export interface ShareQrCardDialogProps {
  open: boolean;
  onClose: () => void;
  shareUrl: string;
  title: string;
  password?: string;
  expiresAt?: string;
}

function safeDownloadStem(title: string): string {
  const cleaned = (title || "pagenest-share")
    .replace(/[\\/:*?"<>|]+/g, "-")
    .replace(/\s+/g, "-")
    .replace(/-+/g, "-")
    .replace(/^-|-$/g, "")
    .slice(0, 48);
  return cleaned || "pagenest-share";
}

function triggerBlobDownload(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob);
  try {
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
  } finally {
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
}

function wrapCanvasText(ctx: CanvasRenderingContext2D, text: string, maxWidth: number, maxLines: number): string[] {
  const chars = Array.from(text || "");
  const lines: string[] = [];
  let line = "";
  for (let i = 0; i < chars.length; i++) {
    const next = line + chars[i];
    if (ctx.measureText(next).width > maxWidth && line.length > 0) {
      lines.push(line);
      line = chars[i];
      if (lines.length === maxLines - 1) {
        // Fill final line and truncate with ellipsis if needed
        let rest = line;
        for (let j = i + 1; j < chars.length; j++) {
          if (ctx.measureText(rest + chars[j] + "…").width > maxWidth) {
            lines.push(rest + "…");
            return lines;
          }
          rest += chars[j];
        }
        lines.push(rest);
        return lines;
      }
    } else {
      line = next;
    }
  }
  if (line) lines.push(line);
  return lines;
}

function drawRoundRect(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  r: number,
): void {
  ctx.beginPath();
  ctx.moveTo(x + r, y);
  ctx.lineTo(x + w - r, y);
  ctx.quadraticCurveTo(x + w, y, x + w, y + r);
  ctx.lineTo(x + w, y + h - r);
  ctx.quadraticCurveTo(x + w, y + h, x + w - r, y + h);
  ctx.lineTo(x + r, y + h);
  ctx.quadraticCurveTo(x, y + h, x, y + h - r);
  ctx.lineTo(x, y + r);
  ctx.quadraticCurveTo(x, y, x + r, y);
  ctx.closePath();
}

const ShareQrCardDialog: React.FC<ShareQrCardDialogProps> = ({
  open,
  onClose,
  shareUrl,
  title,
  password,
  expiresAt,
}) => {
  const { t } = useTranslation("application");
  const theme = useTheme();
  const [cardTheme, setCardTheme] = useState<"light" | "dark">(theme.palette.mode === "dark" ? "dark" : "light");
  const [showPassword, setShowPassword] = useState(Boolean(password));
  const [showExpiry, setShowExpiry] = useState(Boolean(expiresAt));
  const [exportingPng, setExportingPng] = useState(false);

  const tokens = cardTheme === "dark" ? PAGENEST_DARK_TOKENS : PAGENEST_LIGHT_TOKENS;

  const qrResult = useMemo(() => {
    if (!shareUrl) return { data: null, error: null as string | null };
    try {
      return { data: encodeQrCode(shareUrl), error: null as string | null };
    } catch (err) {
      return {
        data: null,
        error:
          err instanceof Error
            ? err.message
            : t("shareQr.encodeFailed", { defaultValue: "Share URL is too long to encode into a QR code." }),
      };
    }
  }, [shareUrl, t]);

  const expiryLabel = useMemo(() => {
    if (!expiresAt) return "";
    const parsed = dayjs(expiresAt);
    if (!parsed.isValid()) return "";
    return t("shareQr.validUntil", {
      defaultValue: "Valid until {{date}}",
      date: parsed.format("YYYY-MM-DD HH:mm"),
    });
  }, [expiresAt, t]);

  const qrPath = useMemo(() => (qrResult.data ? qrMatrixToSvgPath(qrResult.data.matrix, 4) : ""), [qrResult.data]);
  const qrViewDim = qrResult.data ? qrResult.data.size + 8 : 29;

  const handleDownloadSvg = () => {
    if (!qrResult.data) return;
    const svg = qrMatrixToSvg(qrResult.data.matrix, {
      quietZone: 4,
      sizePx: 512,
      moduleColor: "#1C211E",
      backgroundColor: "#FFFFFF",
      title: title || "PageNest Share",
    });
    triggerBlobDownload(new Blob([svg], { type: "image/svg+xml;charset=utf-8" }), `${safeDownloadStem(title)}-qr.svg`);
    enqueueSnackbar({
      message: t("shareQr.svgDownloaded", { defaultValue: "SVG QR code downloaded" }),
      variant: "success",
    });
  };

  const handleDownloadPng = async () => {
    if (!qrResult.data || exportingPng) return;
    setExportingPng(true);
    try {
      const width = 760;
      const height = 980;
      const canvas = document.createElement("canvas");
      canvas.width = width;
      canvas.height = height;
      const ctx = canvas.getContext("2d");
      if (!ctx) throw new Error("Canvas unavailable");

      // Outer backdrop
      ctx.fillStyle = cardTheme === "dark" ? "#0E1210" : "#ECEAE2";
      ctx.fillRect(0, 0, width, height);

      // Card body
      const pad = 44;
      const cardX = pad;
      const cardY = pad;
      const cardW = width - pad * 2;
      const cardH = height - pad * 2;
      drawRoundRect(ctx, cardX, cardY, cardW, cardH, 36);
      ctx.fillStyle = tokens.surface;
      ctx.fill();
      ctx.lineWidth = 2;
      ctx.strokeStyle = tokens.border;
      ctx.stroke();

      // Brand header dot + wordmark
      ctx.fillStyle = tokens.primary;
      drawRoundRect(ctx, cardX + 48, cardY + 50, 26, 26, 8);
      ctx.fill();
      ctx.fillStyle = tokens.textPrimary;
      ctx.font = '600 26px -apple-system, BlinkMacSystemFont, "Inter", "PingFang SC", sans-serif';
      ctx.fillText("PageNest Drive", cardX + 86, cardY + 73);

      // Share pill
      ctx.fillStyle = tokens.sageSelected;
      const tagLabel = t("shareQr.cardBadge", { defaultValue: "SHARED LINK" });
      ctx.font = '600 18px -apple-system, BlinkMacSystemFont, "Inter", sans-serif';
      const tagW = ctx.measureText(tagLabel).width + 32;
      drawRoundRect(ctx, cardX + cardW - 48 - tagW, cardY + 46, tagW, 36, 18);
      ctx.fill();
      ctx.fillStyle = tokens.primary;
      ctx.fillText(tagLabel, cardX + cardW - 48 - tagW + 16, cardY + 71);

      // White quiet-zone QR container
      const qrBoxSize = 440;
      const qrBoxX = (width - qrBoxSize) / 2;
      const qrBoxY = cardY + 126;
      drawRoundRect(ctx, qrBoxX, qrBoxY, qrBoxSize, qrBoxSize, 28);
      ctx.fillStyle = "#FFFFFF";
      ctx.fill();
      ctx.lineWidth = 2;
      ctx.strokeStyle = cardTheme === "dark" ? "#2E3833" : "#E5E2D9";
      ctx.stroke();

      const matrix = qrResult.data.matrix;
      const qz = 4;
      const totalMods = matrix.length + qz * 2;
      const modSize = (qrBoxSize - 36) / totalMods;
      const originX = qrBoxX + 18;
      const originY = qrBoxY + 18;
      ctx.fillStyle = "#1C211E";
      for (let r = 0; r < matrix.length; r++) {
        for (let c = 0; c < matrix.length; c++) {
          if (matrix[r][c]) {
            ctx.fillRect(
              Math.floor(originX + (c + qz) * modSize),
              Math.floor(originY + (r + qz) * modSize),
              Math.ceil(modSize),
              Math.ceil(modSize),
            );
          }
        }
      }

      // File Title
      ctx.fillStyle = tokens.textPrimary;
      ctx.font = '700 32px -apple-system, BlinkMacSystemFont, "Inter", "PingFang SC", sans-serif';
      ctx.textAlign = "center";
      const lines = wrapCanvasText(ctx, title || "Shared File", cardW - 108, 2);
      let cursorY = qrBoxY + qrBoxSize + 64;
      for (const ln of lines) {
        ctx.fillText(ln, width / 2, cursorY);
        cursorY += 42;
      }

      // Optional meta line (password / expiry)
      const metaParts: string[] = [];
      if (showPassword && password) {
        metaParts.push(`${t("shareQr.passwordLabel", { defaultValue: "Code" })}: ${password}`);
      }
      if (showExpiry && expiryLabel) {
        metaParts.push(expiryLabel);
      }
      if (metaParts.length > 0) {
        const metaText = metaParts.join("  ·  ");
        ctx.font = '600 22px "SF Mono", "JetBrains Mono", Menlo, monospace';
        const pillW = Math.min(cardW - 84, ctx.measureText(metaText).width + 44);
        drawRoundRect(ctx, (width - pillW) / 2, cursorY + 8, pillW, 48, 24);
        ctx.fillStyle = tokens.surfaceSubtle;
        ctx.fill();
        ctx.strokeStyle = tokens.borderStrong;
        ctx.lineWidth = 1.5;
        ctx.stroke();
        ctx.fillStyle = tokens.textPrimary;
        ctx.fillText(metaText, width / 2, cursorY + 40);
        cursorY += 74;
      }

      // Footer scan prompt
      ctx.font = '400 22px -apple-system, BlinkMacSystemFont, "Inter", "PingFang SC", sans-serif';
      ctx.fillStyle = tokens.textSecondary;
      ctx.fillText(t("shareQr.scanHint", { defaultValue: "Scan with your phone camera to open" }), width / 2, cardY + cardH - 48);

      const blob = await new Promise<Blob>((resolve, reject) => {
        canvas.toBlob((b) => (b ? resolve(b) : reject(new Error("PNG export failed"))), "image/png");
      });
      triggerBlobDownload(blob, `${safeDownloadStem(title)}-share-card.png`);
      enqueueSnackbar({
        message: t("shareQr.pngDownloaded", { defaultValue: "Share card PNG exported" }),
        variant: "success",
      });
    } catch {
      enqueueSnackbar({
        message: t("shareQr.exportFailed", { defaultValue: "Failed to export PNG share card" }),
        variant: "error",
      });
    } finally {
      setExportingPng(false);
    }
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      maxWidth="xs"
      fullWidth
      aria-labelledby="share-qr-card-title"
    >
      <DialogTitle
        id="share-qr-card-title"
        sx={{
          pb: 1.25,
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          gap: 1,
        }}
      >
        <Typography variant="subtitle1" fontWeight={600}>
          {t("shareQr.dialogTitle", { defaultValue: "QR Share Card" })}
        </Typography>
        <IconButton size="small" onClick={onClose} aria-label={t("shareQr.close", { defaultValue: "Close" })}>
          <Dismiss fontSize="small" />
        </IconButton>
      </DialogTitle>

      <DialogContent sx={{ pt: 0.5 }}>
        {qrResult.error ? (
          <Alert severity="warning" sx={{ mb: 2 }}>
            {qrResult.error}
          </Alert>
        ) : (
          <Box
            sx={{
              p: 2.25,
              borderRadius: 3,
              bgcolor: cardTheme === "dark" ? "#0E1210" : "#ECEAE2",
              mb: 2,
            }}
          >
            <Box
              data-testid="share-qr-card-preview"
              sx={{
                p: 2.5,
                borderRadius: 2.5,
                bgcolor: tokens.surface,
                border: `1px solid ${tokens.border}`,
                textAlign: "center",
              }}
            >
              <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", mb: 2 }}>
                <Box sx={{ display: "flex", alignItems: "center", gap: 0.9 }}>
                  <Box sx={{ width: 12, height: 12, borderRadius: 0.75, bgcolor: tokens.primary }} />
                  <Typography variant="caption" fontWeight={700} sx={{ color: tokens.textPrimary, letterSpacing: "0.01em" }}>
                    PageNest Drive
                  </Typography>
                </Box>
                <Box
                  sx={{
                    px: 1,
                    py: 0.2,
                    borderRadius: 99,
                    bgcolor: tokens.sageSelected,
                    color: tokens.primary,
                    fontSize: "0.625rem",
                    fontWeight: 700,
                    letterSpacing: "0.05em",
                  }}
                >
                  {t("shareQr.cardBadge", { defaultValue: "SHARED LINK" })}
                </Box>
              </Box>

              <Box
                sx={{
                  display: "inline-flex",
                  p: 1.25,
                  borderRadius: 2,
                  bgcolor: "#FFFFFF",
                  border: `1px solid ${cardTheme === "dark" ? "#2E3833" : "#E5E2D9"}`,
                  mb: 1.75,
                }}
              >
                <svg
                  width={186}
                  height={186}
                  viewBox={`0 0 ${qrViewDim} ${qrViewDim}`}
                  shapeRendering="crispEdges"
                  role="img"
                  aria-label={title}
                >
                  <rect width={qrViewDim} height={qrViewDim} fill="#FFFFFF" />
                  <path d={qrPath} fill="#1C211E" />
                </svg>
              </Box>

              <Typography
                variant="subtitle2"
                fontWeight={700}
                sx={{
                  color: tokens.textPrimary,
                  wordBreak: "break-word",
                  display: "-webkit-box",
                  WebkitLineClamp: 2,
                  WebkitBoxOrient: "vertical",
                  overflow: "hidden",
                }}
              >
                {title}
              </Typography>

              {((showPassword && password) || (showExpiry && expiryLabel)) && (
                <Box
                  sx={{
                    mt: 1.25,
                    px: 1.25,
                    py: 0.5,
                    borderRadius: 99,
                    display: "inline-block",
                    bgcolor: tokens.surfaceSubtle,
                    border: `1px solid ${tokens.borderStrong}`,
                    color: tokens.textPrimary,
                    fontSize: "0.75rem",
                    fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
                  }}
                >
                  {[
                    showPassword && password
                      ? `${t("shareQr.passwordLabel", { defaultValue: "Code" })}: ${password}`
                      : "",
                    showExpiry && expiryLabel ? expiryLabel : "",
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </Box>
              )}

              <Typography variant="caption" sx={{ display: "block", mt: 1.5, color: tokens.textSecondary }}>
                {t("shareQr.scanHint", { defaultValue: "Scan with your phone camera to open" })}
              </Typography>
            </Box>
          </Box>
        )}

        <Stack spacing={1}>
          <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", flexWrap: "wrap", gap: 1 }}>
            <Typography variant="caption" color="text.secondary" fontWeight={600}>
              {t("shareQr.cardStyle", { defaultValue: "Card Style" })}
            </Typography>
            <ToggleButtonGroup
              size="small"
              exclusive
              value={cardTheme}
              onChange={(_, val: "light" | "dark" | null) => {
                if (val) setCardTheme(val);
              }}
            >
              <ToggleButton value="light">{t("shareQr.stylePaper", { defaultValue: "Warm Paper" })}</ToggleButton>
              <ToggleButton value="dark">{t("shareQr.styleSlate", { defaultValue: "Slate Pine" })}</ToggleButton>
            </ToggleButtonGroup>
          </Box>

          {password && (
            <FormControlLabel
              control={<Switch size="small" checked={showPassword} onChange={(e) => setShowPassword(e.target.checked)} />}
              label={
                <Typography variant="body2">
                  {t("shareQr.showPassword", { defaultValue: "Show extraction code on card" })}
                </Typography>
              }
            />
          )}
          {expiryLabel && (
            <FormControlLabel
              control={<Switch size="small" checked={showExpiry} onChange={(e) => setShowExpiry(e.target.checked)} />}
              label={
                <Typography variant="body2">
                  {t("shareQr.showExpiry", { defaultValue: "Show expiry note on card" })}
                </Typography>
              }
            />
          )}
        </Stack>
      </DialogContent>

      <DialogActions
        sx={{
          px: 2.5,
          pb: 2,
          display: "flex",
          justifyContent: "space-between",
          flexWrap: "wrap",
          gap: 1,
        }}
      >
        <Button
          size="small"
          startIcon={<CopyOutlined fontSize="small" />}
          onClick={() => copyToClipboard(shareUrl)}
        >
          {t("shareQr.copyLink", { defaultValue: "Copy Link" })}
        </Button>
        <Box sx={{ display: "flex", gap: 1, flexWrap: "wrap" }}>
          <Button
            size="small"
            variant="outlined"
            disabled={!qrResult.data}
            onClick={handleDownloadSvg}
          >
            {t("shareQr.downloadSvg", { defaultValue: "Download SVG" })}
          </Button>
          <Button
            size="small"
            variant="contained"
            startIcon={<Download fontSize="small" />}
            disabled={!qrResult.data || exportingPng}
            onClick={() => void handleDownloadPng()}
          >
            {t("shareQr.exportPng", { defaultValue: "Export PNG" })}
          </Button>
        </Box>
      </DialogActions>
    </Dialog>
  );
};

export default ShareQrCardDialog;
