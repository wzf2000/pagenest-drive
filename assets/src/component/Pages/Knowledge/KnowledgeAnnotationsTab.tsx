import {
  alpha,
  Box,
  Button,
  Chip,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  IconButton,
  InputAdornment,
  Pagination,
  Paper,
  Stack,
  TextField,
  Tooltip,
  Typography,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import React, { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { sendCreateFile, sendUpdateFile } from "../../../api/api.ts";
import {
  AllAnnotationItemDTO,
  AnnotationColor,
  AnnotationType,
  sendExportAllReadingAnnotations,
  sendListAllReadingAnnotations,
} from "../../../api/extReading.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import type { ReadingDocumentKind } from "../../Viewers/readingProgress.ts";
import CopyOutlined from "../../Icons/CopyOutlined.tsx";
import Dismiss from "../../Icons/Dismiss.tsx";
import Download from "../../Icons/Download.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import Open from "../../Icons/Open.tsx";
import Save from "../../Icons/Save.tsx";
import Search from "../../Icons/Search.tsx";
import {
  ANNOTATION_COLORS,
  AnnotationFilterState,
  buildAnnotationExportPayload,
  buildSaveToDriveFolderUri,
  formatReadingKindLabel,
  getAnnotationAccentColor,
} from "./knowledgeLogic.ts";

export interface KnowledgeAnnotationsTabProps {
  onOpenFile: (params: { fileUri?: string; virtualPath?: string; name?: string }) => void;
  onLocateFolder: (params: { parentUri?: string; virtualPath?: string; fileUri?: string }) => void;
}

const PAGE_SIZE = 20;

const KnowledgeAnnotationsTab: React.FC<KnowledgeAnnotationsTabProps> = ({
  onOpenFile,
  onLocateFolder,
}) => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const mode = theme.palette.mode;
  const tokens = useMemo(() => getPageNestTokens(mode), [mode]);

  const [filter, setFilter] = useState<AnnotationFilterState>({
    q: "",
    type: "",
    color: "",
    kind: "",
  });
  const [debouncedQ, setDebouncedQ] = useState("");
  const [page, setPage] = useState(1);
  const [items, setItems] = useState<AllAnnotationItemDTO[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(false);
  const [exporting, setExporting] = useState(false);

  const [saveDialogOpen, setSaveDialogOpen] = useState(false);
  const [targetFolder, setTargetFolder] = useState("/Reading Notes");
  const [savingToDrive, setSavingToDrive] = useState(false);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedQ(filter.q);
      setPage(1);
    }, 220);
    return () => window.clearTimeout(timer);
  }, [filter.q]);

  const loadAnnotations = useCallback(async () => {
    setLoading(true);
    try {
      const res = await dispatch(
        sendListAllReadingAnnotations({
          q: debouncedQ || undefined,
          type: filter.type || undefined,
          color: filter.color || undefined,
          kind: filter.kind || undefined,
          page,
          page_size: PAGE_SIZE,
        }),
      );
      setItems(res.items ?? []);
      setTotal(res.total ?? 0);
    } catch {
      setItems([]);
      setTotal(0);
    } finally {
      setLoading(false);
    }
  }, [dispatch, debouncedQ, filter.type, filter.color, filter.kind, page]);

  useEffect(() => {
    void loadAnnotations();
  }, [loadAnnotations]);

  const handleExport = useCallback(
    async (action: "copy" | "download") => {
      setExporting(true);
      try {
        const res = await dispatch(
          sendExportAllReadingAnnotations(buildAnnotationExportPayload({ ...filter, q: debouncedQ })),
        );
        if (action === "copy") {
          await navigator.clipboard.writeText(res.markdown);
          enqueueSnackbar({
            message: t("knowledge.copiedExport", {
              defaultValue: "Copied {{count}} notes across {{docs}} documents",
              count: res.count,
              docs: res.doc_count,
            }),
            variant: "success",
          });
        } else {
          const blob = new Blob([res.markdown], { type: "text/markdown;charset=utf-8" });
          const url = URL.createObjectURL(blob);
          const a = document.createElement("a");
          a.href = url;
          a.download = res.filename || "pagenest-reading-notes.md";
          document.body.appendChild(a);
          a.click();
          document.body.removeChild(a);
          URL.revokeObjectURL(url);
          enqueueSnackbar({
            message: t("knowledge.downloadedExport", {
              defaultValue: "Downloaded {{filename}}",
              filename: res.filename,
            }),
            variant: "success",
          });
        }
      } catch {
        enqueueSnackbar({
          message: t("knowledge.exportFailed", { defaultValue: "Failed to export annotations" }),
          variant: "error",
        });
      } finally {
        setExporting(false);
      }
    },
    [dispatch, filter, debouncedQ, t],
  );

  const handleSaveToDrive = useCallback(async () => {
    setSavingToDrive(true);
    try {
      const res = await dispatch(
        sendExportAllReadingAnnotations(buildAnnotationExportPayload({ ...filter, q: debouncedQ })),
      );
      const folderUri = buildSaveToDriveFolderUri(targetFolder);
      if (folderUri !== "cloudreve://my") {
        try {
          await dispatch(sendCreateFile({ uri: folderUri, type: "folder", err_on_conflict: false }));
        } catch {
          // Folder may already exist.
        }
      }
      const fileName = res.filename || "pagenest-reading-notes.md";
      const fileUri = `${folderUri}/${encodeURIComponent(fileName)}`;
      await dispatch(sendCreateFile({ uri: fileUri, type: "file", err_on_conflict: false }));
      const blob = new Blob([res.markdown], { type: "text/markdown;charset=utf-8" });
      await dispatch(sendUpdateFile({ uri: fileUri }, blob));
      setSaveDialogOpen(false);
      enqueueSnackbar({
        message: t("knowledge.savedToDrive", {
          defaultValue: "Saved {{filename}} to Drive",
          filename: fileName,
        }),
        variant: "success",
      });
    } catch {
      enqueueSnackbar({
        message: t("knowledge.saveToDriveFailed", { defaultValue: "Failed to save Markdown note to Drive" }),
        variant: "error",
      });
    } finally {
      setSavingToDrive(false);
    }
  }, [dispatch, filter, debouncedQ, targetFolder, t]);

  const typeLabel = (tp: AnnotationType) => {
    switch (tp) {
      case "bookmark":
        return t("reading.typeBookmark", { defaultValue: "Bookmark" });
      case "highlight":
        return t("reading.typeHighlight", { defaultValue: "Highlight" });
      default:
        return t("reading.typeNote", { defaultValue: "Note" });
    }
  };

  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE));

  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 2.25 }}>
      {/* Filter & Export toolbar */}
      <Paper
        elevation={0}
        sx={{
          p: { xs: 1.5, sm: 2 },
          borderRadius: 2.5,
          border: `1px solid ${tokens.border}`,
          bgcolor: tokens.surface,
          display: "flex",
          flexDirection: "column",
          gap: 1.5,
        }}
      >
        <Stack
          direction={{ xs: "column", md: "row" }}
          spacing={1.25}
          alignItems={{ xs: "stretch", md: "center" }}
          justifyContent="space-between"
        >
          <TextField
            size="small"
            value={filter.q}
            onChange={(e) => setFilter((prev) => ({ ...prev, q: e.target.value }))}
            placeholder={t("knowledge.annotationsSearchPlaceholder", {
              defaultValue: "Search highlights, notes, or file names…",
            })}
            sx={{ flex: 1, maxWidth: { md: 420 } }}
            InputProps={{
              startAdornment: (
                <InputAdornment position="start">
                  <Search fontSize="small" />
                </InputAdornment>
              ),
              endAdornment: filter.q ? (
                <InputAdornment position="end">
                  <IconButton size="small" onClick={() => setFilter((prev) => ({ ...prev, q: "" }))}>
                    <Dismiss fontSize="small" />
                  </IconButton>
                </InputAdornment>
              ) : undefined,
            }}
          />

          <Stack
            direction="row"
            spacing={0.75}
            flexWrap="wrap"
            useFlexGap
            sx={{ alignItems: "center" }}
          >
            <Button
              size="small"
              variant="outlined"
              disabled={exporting || total === 0}
              startIcon={<CopyOutlined fontSize="small" />}
              onClick={() => void handleExport("copy")}
              sx={{ whiteSpace: "nowrap", flexShrink: 0, px: { xs: 1.1, sm: 1.5 }, fontSize: { xs: "0.75rem", sm: "0.8125rem" } }}
            >
              {t("knowledge.copyMarkdown", { defaultValue: "Copy Markdown" })}
            </Button>
            <Button
              size="small"
              variant="outlined"
              disabled={exporting || total === 0}
              startIcon={<Download fontSize="small" />}
              onClick={() => void handleExport("download")}
              sx={{ whiteSpace: "nowrap", flexShrink: 0, px: { xs: 1.1, sm: 1.5 }, fontSize: { xs: "0.75rem", sm: "0.8125rem" } }}
            >
              {t("knowledge.downloadMarkdown", { defaultValue: "Download .md" })}
            </Button>
            <Button
              size="small"
              variant="contained"
              disabled={exporting || total === 0}
              startIcon={<Save fontSize="small" />}
              onClick={() => setSaveDialogOpen(true)}
              sx={{ whiteSpace: "nowrap", flexShrink: 0, px: { xs: 1.1, sm: 1.5 }, fontSize: { xs: "0.75rem", sm: "0.8125rem" } }}
            >
              {t("knowledge.saveToDrive", { defaultValue: "Save to Drive" })}
            </Button>
          </Stack>
        </Stack>

        <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap alignItems="center">
          {/* Type pills */}
          {(["", "highlight", "note", "bookmark"] as const).map((tp) => {
            const active = filter.type === tp;
            return (
              <Chip
                key={`t-${tp || "all"}`}
                size="small"
                label={tp === "" ? t("knowledge.filterAll", { defaultValue: "All" }) : typeLabel(tp)}
                onClick={() => {
                  setFilter((prev) => ({ ...prev, type: tp }));
                  setPage(1);
                }}
                sx={{
                  bgcolor: active ? alpha(tokens.primary, mode === "dark" ? 0.24 : 0.14) : tokens.surfaceSubtle,
                  color: active ? (mode === "dark" ? tokens.textPrimary : tokens.primaryDark) : tokens.textSecondary,
                  border: `1px solid ${active ? alpha(tokens.primary, 0.4) : tokens.border}`,
                  fontWeight: active ? 600 : 500,
                }}
              />
            );
          })}

          <Box
            aria-hidden="true"
            sx={{
              width: "1px",
              height: 18,
              bgcolor: tokens.border,
              mx: 0.5,
              flexShrink: 0,
              display: { xs: "none", sm: "block" },
            }}
          />

          {/* Four color dots */}
          {ANNOTATION_COLORS.map((col: AnnotationColor) => {
            const hex = getAnnotationAccentColor(col, mode);
            const active = filter.color === col;
            return (
              <Tooltip key={`c-${col}`} title={col}>
                <IconButton
                  size="small"
                  onClick={() => {
                    setFilter((prev) => ({ ...prev, color: prev.color === col ? "" : col }));
                    setPage(1);
                  }}
                  aria-label={`color-${col}`}
                  sx={{
                    width: 26,
                    height: 26,
                    border: `2px solid ${active ? tokens.textPrimary : "transparent"}`,
                    bgcolor: alpha(hex, active ? 0.22 : 0.1),
                  }}
                >
                  <Box sx={{ width: 12, height: 12, borderRadius: "50%", bgcolor: hex }} />
                </IconButton>
              </Tooltip>
            );
          })}

          <Box
            aria-hidden="true"
            sx={{
              width: "1px",
              height: 18,
              bgcolor: tokens.border,
              mx: 0.5,
              flexShrink: 0,
              display: { xs: "none", sm: "block" },
            }}
          />

          {/* Document kind pills */}
          {(["", "markdown", "pdf", "epub"] as const).map((k: "" | ReadingDocumentKind) => {
            const active = filter.kind === k;
            return (
              <Chip
                key={`k-${k || "all"}`}
                size="small"
                variant={active ? "filled" : "outlined"}
                label={k === "" ? t("knowledge.filterAllFormats", { defaultValue: "All Formats" }) : formatReadingKindLabel(k)}
                onClick={() => {
                  setFilter((prev) => ({ ...prev, kind: k }));
                  setPage(1);
                }}
                sx={{
                  height: 24,
                  fontSize: "0.72rem",
                  bgcolor: active ? tokens.sageSelected : "transparent",
                  color: active ? tokens.primary : tokens.textSecondary,
                }}
              />
            );
          })}
        </Stack>
      </Paper>

      {/* Stream content */}
      {loading ? (
        <Stack alignItems="center" justifyContent="center" sx={{ py: 8 }} spacing={1.5}>
          <CircularProgress size={26} />
          <Typography variant="body2" color="text.secondary">
            {t("knowledge.loadingAnnotations", { defaultValue: "Loading highlights and notes…" })}
          </Typography>
        </Stack>
      ) : items.length === 0 ? (
        <Paper
          elevation={0}
          sx={{
            py: 8,
            px: 3,
            textAlign: "center",
            borderRadius: 2.5,
            border: `1px dashed ${tokens.borderStrong}`,
            bgcolor: tokens.surface,
          }}
        >
          <Typography variant="subtitle1" fontWeight={600}>
            {t("knowledge.annotationsEmptyTitle", { defaultValue: "No matching highlights or notes" })}
          </Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mt: 0.75 }}>
            {t("knowledge.annotationsEmptyDesc", {
              defaultValue: "Bookmarks, highlights, and margin notes saved across Markdown, PDF, and EPUB readers will stream here.",
            })}
          </Typography>
        </Paper>
      ) : (
        <Stack spacing={1.75}>
          {items.map((item) => {
            const accent = getAnnotationAccentColor(item.color, mode);
            const displayPath = item.virtual_path || item.file_name || item.file_id;
            return (
              <Paper
                key={item.id}
                elevation={0}
                sx={{
                  position: "relative",
                  borderRadius: 2.5,
                  border: `1px solid ${tokens.border}`,
                  bgcolor: tokens.surface,
                  overflow: "hidden",
                  pl: { xs: 2.25, sm: 2.75 },
                  pr: { xs: 2, sm: 2.5 },
                  py: { xs: 1.75, sm: 2.25 },
                  transition: "border-color 140ms ease",
                  "&:hover": {
                    borderColor: tokens.borderStrong,
                  },
                }}
              >
                <Box
                  sx={{
                    position: "absolute",
                    left: 0,
                    top: 0,
                    bottom: 0,
                    width: 4,
                    bgcolor: accent,
                  }}
                />
                <Stack spacing={1.15}>
                  <Stack direction="row" alignItems="center" justifyContent="space-between" flexWrap="wrap" gap={1}>
                    <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
                      <Chip
                        size="small"
                        label={formatReadingKindLabel(item.kind)}
                        sx={{
                          height: 20,
                          fontSize: "0.68rem",
                          fontWeight: 700,
                          letterSpacing: "0.04em",
                          bgcolor: alpha(accent, 0.14),
                          color: accent,
                        }}
                      />
                      <Chip
                        size="small"
                        variant="outlined"
                        label={typeLabel(item.type)}
                        sx={{ height: 20, fontSize: "0.7rem" }}
                      />
                      {item.location_label && (
                        <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                          {item.location_label}
                        </Typography>
                      )}
                    </Stack>
                    <Typography variant="caption" color="text.disabled" sx={{ fontVariantNumeric: "tabular-nums" }}>
                      {new Date(item.updatedAt).toLocaleDateString()}
                    </Typography>
                  </Stack>

                  {item.quote && (
                    <Box
                      component="blockquote"
                      sx={{
                        m: 0,
                        pl: 1.75,
                        borderLeft: `2px solid ${alpha(accent, 0.45)}`,
                        fontFamily: '"Georgia", "Noto Serif SC", "Songti SC", serif',
                        fontSize: "0.96rem",
                        lineHeight: 1.68,
                        color: tokens.textPrimary,
                        whiteSpace: "pre-wrap",
                      }}
                    >
                      {item.quote}
                    </Box>
                  )}

                  {item.note && (
                    <Typography
                      variant="body2"
                      sx={{
                        color: tokens.textSecondary,
                        lineHeight: 1.6,
                        whiteSpace: "pre-wrap",
                      }}
                    >
                      {item.note}
                    </Typography>
                  )}

                  <Stack
                    direction={{ xs: "column", sm: "row" }}
                    alignItems={{ xs: "flex-start", sm: "center" }}
                    justifyContent="space-between"
                    spacing={1}
                    sx={{ pt: 0.5, borderTop: `1px solid ${alpha(tokens.border, 0.7)}` }}
                  >
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      sx={{ fontFamily: "monospace", wordBreak: "break-all" }}
                    >
                      {displayPath}
                    </Typography>
                    <Stack direction="row" spacing={0.75} flexShrink={0}>
                      <Button
                        size="small"
                        startIcon={<Open fontSize="small" />}
                        onClick={() =>
                          onOpenFile({
                            fileUri: item.file_uri,
                            virtualPath: item.virtual_path,
                            name: item.file_name,
                          })
                        }
                        sx={{ whiteSpace: "nowrap" }}
                      >
                        {t("knowledge.openDocument", { defaultValue: "Open" })}
                      </Button>
                      <Button
                        size="small"
                        color="inherit"
                        startIcon={<FolderOutlined fontSize="small" />}
                        onClick={() =>
                          onLocateFolder({
                            parentUri: item.parent_uri,
                            virtualPath: item.virtual_path,
                            fileUri: item.file_uri,
                          })
                        }
                        sx={{ whiteSpace: "nowrap", color: tokens.textSecondary }}
                      >
                        {t("knowledge.locateFolder", { defaultValue: "Locate" })}
                      </Button>
                    </Stack>
                  </Stack>
                </Stack>
              </Paper>
            );
          })}

          {totalPages > 1 && (
            <Stack alignItems="center" sx={{ pt: 1 }}>
              <Pagination
                count={totalPages}
                page={page}
                onChange={(_e, next) => setPage(next)}
                color="primary"
                shape="rounded"
              />
            </Stack>
          )}
        </Stack>
      )}

      {/* Save to Drive dialog */}
      <Dialog open={saveDialogOpen} onClose={() => !savingToDrive && setSaveDialogOpen(false)} fullWidth maxWidth="xs">
        <DialogTitle>{t("knowledge.saveToDriveTitle", { defaultValue: "Save Reading Notes to Drive" })}</DialogTitle>
        <DialogContent>
          <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
            {t("knowledge.saveToDriveDesc", {
              defaultValue: "Choose a destination folder in your Drive. Filtered highlights will be exported as a YAML-frontmatter Markdown file.",
            })}
          </Typography>
          <TextField
            autoFocus
            fullWidth
            size="small"
            label={t("knowledge.targetFolderLabel", { defaultValue: "Destination Folder" })}
            value={targetFolder}
            onChange={(e) => setTargetFolder(e.target.value)}
            placeholder="/Reading Notes"
          />
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setSaveDialogOpen(false)} disabled={savingToDrive}>
            {t("common:cancel", { defaultValue: "Cancel" })}
          </Button>
          <Button variant="contained" onClick={() => void handleSaveToDrive()} disabled={savingToDrive}>
            {savingToDrive
              ? t("knowledge.saving", { defaultValue: "Saving…" })
              : t("knowledge.saveBtn", { defaultValue: "Save" })}
          </Button>
        </DialogActions>
      </Dialog>
    </Box>
  );
};

export default KnowledgeAnnotationsTab;
