import {
  Alert,
  alpha,
  Box,
  Button,
  Chip,
  CircularProgress,
  Divider,
  Drawer,
  IconButton,
  Stack,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import React, { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import type { FileResponse } from "../../api/explorer.ts";
import {
  sendCreateReadingAnnotation,
  sendDeleteReadingAnnotation,
  sendExportReadingAnnotations,
  sendListReadingAnnotations,
  sendUpdateReadingAnnotation,
  type AnnotationColor,
  type AnnotationType,
  type ReadingAnnotationAnchor,
  type ReadingAnnotationDTO,
} from "../../api/extReading.ts";
import SessionManager from "../../session";
import { useAppDispatch } from "../../redux/hooks.ts";
import { getPageNestTokens } from "../../theme/pagenestTheme.ts";
import Dismiss from "../Icons/Dismiss.tsx";
import type { ReadingDocumentKind } from "./readingProgress.ts";
import { enqueuePendingAnnotation } from "./readingSync.ts";

export interface ReadingAnnotationsDrawerProps {
  open: boolean;
  onClose: () => void;
  file?: FileResponse;
  kind: ReadingDocumentKind;
  getCurrentAnchor: () => ReadingAnnotationAnchor;
  getSelectedQuote?: () => string;
  onJumpToAnchor?: (anchor: ReadingAnnotationAnchor, annotationId?: string) => void;
  onCountChange?: (count: number) => void;
  onAnnotationsChange?: (items: ReadingAnnotationDTO[]) => void;
  externalItemsVersion?: number;
  focusedAnnotationId?: string | null;
  prefill?: {
    seq: number;
    quote: string;
    color?: AnnotationColor;
    anchor?: ReadingAnnotationAnchor;
    type?: AnnotationType;
  } | null;
}

const COLOR_HEX: Record<AnnotationColor, string> = {
  sage: "#355848",
  amber: "#B45309",
  sky: "#0369A1",
  rose: "#BE123C",
};

const COLOR_OPTIONS: AnnotationColor[] = ["sage", "amber", "sky", "rose"];

const formatAnchorSummary = (anchor: ReadingAnnotationAnchor): string => {
  const parts: string[] = [];
  if (anchor.page && anchor.page > 0) {
    parts.push(`P.${anchor.page}`);
  }
  if (anchor.chapterTitle) {
    parts.push(anchor.chapterTitle);
  }
  if (anchor.headingText) {
    parts.push(anchor.headingText);
  }
  if (parts.length === 0 && typeof anchor.scrollRatio === "number") {
    parts.push(`${Math.round(anchor.scrollRatio * 100)}%`);
  }
  return parts.join(" · ");
};

const ReadingAnnotationsDrawer: React.FC<ReadingAnnotationsDrawerProps> = ({
  open,
  onClose,
  file,
  kind,
  getCurrentAnchor,
  getSelectedQuote,
  onJumpToAnchor,
  onCountChange,
  onAnnotationsChange,
  externalItemsVersion,
  focusedAnnotationId,
  prefill,
}) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isCompact = useMediaQuery(theme.breakpoints.down("sm"));
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const isLoggedIn = Boolean(SessionManager.currentLoginOrNull());

  const [items, setItems] = useState<ReadingAnnotationDTO[]>([]);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [statusMessage, setStatusMessage] = useState<{ severity: "success" | "info" | "error"; text: string } | null>(null);

  const [filterType, setFilterType] = useState<"all" | AnnotationType>("all");
  const [searchQuery, setSearchQuery] = useState("");
  const [newType, setNewType] = useState<AnnotationType>("highlight");
  const [newQuote, setNewQuote] = useState("");
  const [newNote, setNewNote] = useState("");
  const [newColor, setNewColor] = useState<AnnotationColor>("sage");
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editingNote, setEditingNote] = useState("");
  const [prefillAnchor, setPrefillAnchor] = useState<ReadingAnnotationAnchor | null>(null);
  const [flashedId, setFlashedId] = useState<string | null>(null);

  const loadAnnotations = useCallback(async () => {
    if (!file?.id || !isLoggedIn) {
      setItems([]);
      onCountChange?.(0);
      onAnnotationsChange?.([]);
      return;
    }
    setLoading(true);
    try {
      const res = await dispatch(sendListReadingAnnotations({ file_id: file.id, limit: 200 }));
      const list = res?.items ?? [];
      setItems(list);
      onCountChange?.(list.length);
      onAnnotationsChange?.(list);
    } catch {
      // Non-fatal: keep previous list.
    } finally {
      setLoading(false);
    }
  }, [dispatch, file?.id, isLoggedIn, onCountChange, onAnnotationsChange]);

  useEffect(() => {
    if (file?.id && isLoggedIn) {
      void loadAnnotations();
    }
  }, [file?.id, isLoggedIn, externalItemsVersion, loadAnnotations]);

  useEffect(() => {
    if (!prefill || !prefill.seq) return;
    setNewQuote(prefill.quote ?? "");
    setNewType(prefill.type ?? "highlight");
    if (prefill.color) {
      setNewColor(prefill.color);
    }
    setPrefillAnchor(prefill.anchor ?? null);
  }, [prefill?.seq]);

  useEffect(() => {
    if (!open || !focusedAnnotationId) return;
    setFilterType("all");
    setSearchQuery("");
    setFlashedId(focusedAnnotationId);
    const scrollTimer = window.setTimeout(() => {
      const card = document.querySelector<HTMLElement>(
        `[data-pn-drawer-ann-id="${CSS.escape(focusedAnnotationId)}"]`,
      );
      card?.scrollIntoView({ behavior: "smooth", block: "center" });
    }, 120);
    const clearTimer = window.setTimeout(() => {
      setFlashedId((prev) => (prev === focusedAnnotationId ? null : prev));
    }, 2200);
    return () => {
      window.clearTimeout(scrollTimer);
      window.clearTimeout(clearTimer);
    };
  }, [open, focusedAnnotationId]);

  useEffect(() => {
    if (open && getSelectedQuote) {
      const selected = getSelectedQuote().trim();
      if (selected && !newQuote) {
        setNewQuote(selected);
        setNewType("highlight");
      }
    }
  }, [open, getSelectedQuote]);

  const handleQuickBookmark = useCallback(async () => {
    if (!file?.id || !isLoggedIn) return;
    setSaving(true);
    setStatusMessage(null);
    const anchor = getCurrentAnchor();
    const payload = {
      file_id: file.id,
      file_name: file.name,
      file_uri: file.path,
      kind,
      type: "bookmark" as const,
      anchor,
      note: formatAnchorSummary(anchor) || t("reading.bookmarkLabel", { defaultValue: "Bookmark" }),
      color: "sage" as const,
    };
    const queueLocally = () => {
      const queued = enqueuePendingAnnotation(payload);
      const localDto: ReadingAnnotationDTO = {
        id: queued.localId,
        file_id: payload.file_id,
        file_name: payload.file_name,
        file_uri: payload.file_uri,
        kind: payload.kind,
        type: payload.type,
        anchor: payload.anchor,
        note: payload.note,
        color: payload.color,
        createdAt: queued.queuedAt,
        updatedAt: queued.queuedAt,
      };
      setItems((prev) => {
        const next = [...prev, localDto];
        onCountChange?.(next.length);
        onAnnotationsChange?.(next);
        return next;
      });
      setStatusMessage({
        severity: "info",
        text: t("reading.annotationQueuedOffline", {
          defaultValue: "Saved offline — will sync automatically when back online.",
        }),
      });
    };
    try {
      if (typeof navigator !== "undefined" && navigator.onLine === false) {
        queueLocally();
        return;
      }
      const created = await dispatch(sendCreateReadingAnnotation(payload));
      setItems((prev) => {
        const next = [...prev, created];
        onCountChange?.(next.length);
        onAnnotationsChange?.(next);
        return next;
      });
      setStatusMessage({
        severity: "success",
        text: t("reading.bookmarkAdded", { defaultValue: "Bookmark saved & synced" }),
      });
    } catch {
      if (typeof navigator !== "undefined" && navigator.onLine === false) {
        queueLocally();
      } else {
        setStatusMessage({
          severity: "error",
          text: t("reading.saveFailed", { defaultValue: "Failed to save annotation" }),
        });
      }
    } finally {
      setSaving(false);
    }
  }, [dispatch, file, getCurrentAnchor, isLoggedIn, kind, onAnnotationsChange, onCountChange, t]);

  const handleCreate = useCallback(async () => {
    if (!file?.id || !isLoggedIn) return;
    if (newType !== "bookmark" && !newQuote.trim() && !newNote.trim()) {
      return;
    }
    setSaving(true);
    setStatusMessage(null);
    const anchor = prefillAnchor ?? getCurrentAnchor();
    const payload = {
      file_id: file.id,
      file_name: file.name,
      file_uri: file.path,
      kind,
      type: newType,
      anchor,
      quote: newQuote.trim(),
      note: newNote.trim(),
      color: newColor,
    };
    const queueLocally = () => {
      const queued = enqueuePendingAnnotation(payload);
      const localDto: ReadingAnnotationDTO = {
        id: queued.localId,
        file_id: payload.file_id,
        file_name: payload.file_name,
        file_uri: payload.file_uri,
        kind: payload.kind,
        type: payload.type,
        anchor: payload.anchor,
        quote: payload.quote,
        note: payload.note,
        color: payload.color,
        createdAt: queued.queuedAt,
        updatedAt: queued.queuedAt,
      };
      setItems((prev) => {
        const next = [...prev, localDto];
        onCountChange?.(next.length);
        onAnnotationsChange?.(next);
        return next;
      });
      setNewQuote("");
      setNewNote("");
      setPrefillAnchor(null);
      setStatusMessage({
        severity: "info",
        text: t("reading.annotationQueuedOffline", {
          defaultValue: "Saved offline — will sync automatically when back online.",
        }),
      });
    };
    try {
      if (typeof navigator !== "undefined" && navigator.onLine === false) {
        queueLocally();
        return;
      }
      const created = await dispatch(sendCreateReadingAnnotation(payload));
      setItems((prev) => {
        const next = [...prev, created];
        onCountChange?.(next.length);
        onAnnotationsChange?.(next);
        return next;
      });
      setNewQuote("");
      setNewNote("");
      setPrefillAnchor(null);
      setStatusMessage({
        severity: "success",
        text: t("reading.annotationSaved", { defaultValue: "Annotation synced across devices" }),
      });
    } catch {
      if (typeof navigator !== "undefined" && navigator.onLine === false) {
        queueLocally();
      } else {
        setStatusMessage({
          severity: "error",
          text: t("reading.saveFailed", { defaultValue: "Failed to save annotation" }),
        });
      }
    } finally {
      setSaving(false);
    }
  }, [dispatch, file, getCurrentAnchor, isLoggedIn, kind, newColor, newNote, newQuote, newType, onAnnotationsChange, onCountChange, prefillAnchor, t]);

  const handleUpdateNote = useCallback(
    async (id: string) => {
      setSaving(true);
      try {
        const updated = await dispatch(sendUpdateReadingAnnotation(id, { note: editingNote }));
        setItems((prev) => {
          const next = prev.map((it) => (it.id === id ? updated : it));
          onAnnotationsChange?.(next);
          return next;
        });
        setEditingId(null);
      } catch {
        setStatusMessage({
          severity: "error",
          text: t("reading.saveFailed", { defaultValue: "Failed to save annotation" }),
        });
      } finally {
        setSaving(false);
      }
    },
    [dispatch, editingNote, t],
  );

  const handleDelete = useCallback(
    async (id: string) => {
      try {
        await dispatch(sendDeleteReadingAnnotation(id));
        setItems((prev) => {
          const next = prev.filter((it) => it.id !== id);
          onCountChange?.(next.length);
          onAnnotationsChange?.(next);
          return next;
        });
      } catch {
        setStatusMessage({
          severity: "error",
          text: t("reading.deleteFailed", { defaultValue: "Failed to delete annotation" }),
        });
      }
    },
    [dispatch, onCountChange, t],
  );

  const handleExportMarkdown = useCallback(
    async (mode: "download" | "copy") => {
      if (!file?.id || !isLoggedIn) return;
      setExporting(true);
      setStatusMessage(null);
      try {
        const res = await dispatch(
          sendExportReadingAnnotations({
            file_id: file.id,
            file_name: file.name,
          }),
        );
        if (mode === "copy") {
          await navigator.clipboard.writeText(res.markdown);
          setStatusMessage({
            severity: "success",
            text: t("reading.copiedMarkdown", { defaultValue: "Copied Frontmatter Markdown notes to clipboard" }),
          });
        } else {
          const blob = new Blob([res.markdown], { type: "text/markdown;charset=utf-8" });
          const url = URL.createObjectURL(blob);
          const a = document.createElement("a");
          a.href = url;
          a.download = res.filename || "reading-notes.md";
          document.body.appendChild(a);
          a.click();
          document.body.removeChild(a);
          URL.revokeObjectURL(url);
          setStatusMessage({
            severity: "success",
            text: t("reading.exportedMarkdown", {
              defaultValue: "Exported {{filename}}",
              filename: res.filename,
            }),
          });
        }
      } catch {
        setStatusMessage({
          severity: "error",
          text: t("reading.exportFailed", { defaultValue: "Failed to export reading notes" }),
        });
      } finally {
        setExporting(false);
      }
    },
    [dispatch, file, isLoggedIn, t],
  );

  const getAnnotationTypeLabel = useCallback(
    (tp: AnnotationType) => {
      switch (tp) {
        case "bookmark":
          return t("reading.typeBookmark", { defaultValue: "Bookmark" });
        case "highlight":
          return t("reading.typeHighlight", { defaultValue: "Highlight" });
        default:
          return t("reading.typeNote", { defaultValue: "Note" });
      }
    },
    [t],
  );

  const filteredItems = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return items.filter((item) => {
      if (filterType !== "all" && item.type !== filterType) {
        return false;
      }
      if (!q) return true;
      return (
        (item.quote ?? "").toLowerCase().includes(q) ||
        (item.note ?? "").toLowerCase().includes(q) ||
        formatAnchorSummary(item.anchor).toLowerCase().includes(q)
      );
    });
  }, [items, filterType, searchQuery]);

  return (
    <Drawer
      anchor="right"
      open={open}
      onClose={onClose}
      sx={{ zIndex: (th) => th.zIndex.modal + 10 }}
      slotProps={{
        backdrop: {
          sx: {
            bgcolor: isCompact ? undefined : "rgba(0, 0, 0, 0.06)",
          },
        },
      }}
      PaperProps={{
        sx: {
          width: isCompact ? "100vw" : 380,
          maxWidth: "100vw",
          bgcolor: tokens.surface,
          borderLeft: `1px solid ${tokens.border}`,
          boxShadow: isCompact ? undefined : theme.shadows[8],
          backgroundImage: "none",
          display: "flex",
          flexDirection: "column",
        },
      }}
    >
      <Box
        sx={{
          px: 2,
          py: 1.5,
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          borderBottom: `1px solid ${tokens.border}`,
          bgcolor: tokens.canvas,
        }}
      >
        <Box>
          <Typography variant="subtitle2" sx={{ fontWeight: 600 }}>
            {t("reading.annotationsTitle", { defaultValue: "Bookmarks & Notes" })}
          </Typography>
          <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
            {items.length} {t("reading.itemsCount", { defaultValue: "items synced" })}
          </Typography>
        </Box>
        <IconButton size="small" onClick={onClose}>
          <Dismiss fontSize="small" />
        </IconButton>
      </Box>

      {!isLoggedIn ? (
        <Box sx={{ p: 2.5 }}>
          <Alert severity="info">
            {t("reading.loginRequired", {
              defaultValue: "Sign in to sync reading progress, bookmarks, and highlights across devices.",
            })}
          </Alert>
        </Box>
      ) : (
        <Box sx={{ p: 2, overflowY: "auto", flex: 1, display: "flex", flexDirection: "column", gap: 1.5 }}>
          {statusMessage && (
            <Alert severity={statusMessage.severity} onClose={() => setStatusMessage(null)} sx={{ py: 0.25 }}>
              {statusMessage.text}
            </Alert>
          )}

          {/* Quick Actions */}
          <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
            <Button
              size="small"
              variant="contained"
              disabled={saving}
              onClick={handleQuickBookmark}
              sx={{ textTransform: "none" }}
            >
              {t("reading.addBookmarkHere", { defaultValue: "+ Bookmark Here" })}
            </Button>
            <Button
              size="small"
              variant="outlined"
              disabled={exporting}
              onClick={() => handleExportMarkdown("download")}
              sx={{ textTransform: "none" }}
            >
              {t("reading.exportMd", { defaultValue: "Export .md" })}
            </Button>
            <Button
              size="small"
              variant="outlined"
              disabled={exporting}
              onClick={() => handleExportMarkdown("copy")}
              sx={{ textTransform: "none" }}
            >
              {t("reading.copyMd", { defaultValue: "Copy MD" })}
            </Button>
          </Stack>

          {/* Add Highlight / Note Form */}
          <Box
            sx={{
              p: 1.5,
              borderRadius: 1.5,
              border: `1px solid ${tokens.border}`,
              bgcolor: tokens.canvas,
              display: "flex",
              flexDirection: "column",
              gap: 1,
            }}
          >
            <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
              <ToggleButtonGroup
                size="small"
                exclusive
                value={newType}
                onChange={(_, val) => val && setNewType(val)}
              >
                <ToggleButton value="highlight" sx={{ py: 0.25, px: 1, fontSize: "0.75rem", textTransform: "none" }}>
                  {t("reading.typeHighlight", { defaultValue: "Highlight" })}
                </ToggleButton>
                <ToggleButton value="note" sx={{ py: 0.25, px: 1, fontSize: "0.75rem", textTransform: "none" }}>
                  {t("reading.typeNote", { defaultValue: "Note" })}
                </ToggleButton>
                <ToggleButton value="bookmark" sx={{ py: 0.25, px: 1, fontSize: "0.75rem", textTransform: "none" }}>
                  {t("reading.typeBookmark", { defaultValue: "Bookmark" })}
                </ToggleButton>
              </ToggleButtonGroup>

              <Stack direction="row" spacing={0.5}>
                {COLOR_OPTIONS.map((c) => (
                  <Tooltip key={c} title={c}>
                    <Box
                      onClick={() => setNewColor(c)}
                      sx={{
                        width: 16,
                        height: 16,
                        borderRadius: "50%",
                        bgcolor: COLOR_HEX[c],
                        cursor: "pointer",
                        outline: newColor === c ? `2px solid ${theme.palette.text.primary}` : "none",
                        outlineOffset: 1,
                      }}
                    />
                  </Tooltip>
                ))}
              </Stack>
            </Stack>

            {newType !== "note" && (
              <TextField
                size="small"
                multiline
                minRows={2}
                maxRows={4}
                placeholder={t("reading.quotePlaceholder", {
                  defaultValue: "Excerpt or quote (auto-filled from selected text)...",
                })}
                value={newQuote}
                onChange={(e) => setNewQuote(e.target.value)}
              />
            )}
            <TextField
              size="small"
              multiline
              minRows={2}
              maxRows={4}
              placeholder={t("reading.notePlaceholder", {
                defaultValue: "Your thoughts, margin note, or takeaway...",
              })}
              value={newNote}
              onChange={(e) => setNewNote(e.target.value)}
            />
            <Button
              size="small"
              variant="contained"
              disabled={saving || (newType !== "bookmark" && !newQuote.trim() && !newNote.trim())}
              onClick={handleCreate}
              sx={{ alignSelf: "flex-end", textTransform: "none" }}
            >
              {t("reading.saveAnnotation", { defaultValue: "Save Annotation" })}
            </Button>
          </Box>

          <Divider />

          {/* Filter & Search */}
          <Stack direction="row" spacing={1} alignItems="center">
            <TextField
              size="small"
              fullWidth
              placeholder={t("reading.filterPlaceholder", { defaultValue: "Filter annotations..." })}
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
            />
          </Stack>
          <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap>
            {(["all", "bookmark", "highlight", "note"] as const).map((tp) => (
              <Chip
                key={tp}
                size="small"
                label={tp === "all" ? t("reading.filterAll", { defaultValue: "All" }) : getAnnotationTypeLabel(tp)}
                color={filterType === tp ? "primary" : "default"}
                variant={filterType === tp ? "filled" : "outlined"}
                onClick={() => setFilterType(tp)}
              />
            ))}
          </Stack>

          {/* List */}
          {loading ? (
            <Box sx={{ py: 4, display: "flex", justifyContent: "center" }}>
              <CircularProgress size={22} />
            </Box>
          ) : filteredItems.length === 0 ? (
            <Typography variant="body2" color="text.secondary" sx={{ textAlign: "center", py: 3 }}>
              {t("reading.emptyAnnotations", {
                defaultValue: "No bookmarks or notes yet. Add one at your current reading position.",
              })}
            </Typography>
          ) : (
            <Stack spacing={1.25}>
              {filteredItems.map((item) => {
                const accent = COLOR_HEX[item.color] || COLOR_HEX.sage;
                const loc = formatAnchorSummary(item.anchor);
                const isEditing = editingId === item.id;
                const isFocused = flashedId === item.id;
                return (
                  <Box
                    key={item.id}
                    data-pn-drawer-ann-id={item.id}
                    sx={{
                      p: 1.25,
                      borderRadius: 1.5,
                      border: `1px solid ${isFocused ? accent : tokens.border}`,
                      borderLeft: `3px solid ${accent}`,
                      bgcolor: alpha(accent, isFocused ? (theme.palette.mode === "dark" ? 0.22 : 0.12) : theme.palette.mode === "dark" ? 0.1 : 0.04),
                      boxShadow: isFocused ? `0 0 0 2px ${alpha(accent, 0.25)}` : "none",
                      transition: "box-shadow 200ms ease, background-color 200ms ease, border-color 200ms ease",
                    }}
                  >
                    <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                      <Stack direction="row" spacing={0.75} alignItems="center" minWidth={0}>
                        <Chip
                          size="small"
                          label={getAnnotationTypeLabel(item.type)}
                          sx={{ height: 20, fontSize: "0.68rem" }}
                        />
                        {loc && (
                          <Button
                            size="small"
                            variant="text"
                            onClick={() => onJumpToAnchor?.(item.anchor, item.id)}
                            sx={{
                              minWidth: 0,
                              px: 0.5,
                              py: 0,
                              fontSize: "0.75rem",
                              textTransform: "none",
                              justifyContent: "flex-start",
                              overflow: "hidden",
                              textOverflow: "ellipsis",
                              whiteSpace: "nowrap",
                            }}
                          >
                            {loc}
                          </Button>
                        )}
                      </Stack>
                      <Stack direction="row" spacing={0.25}>
                        <Button
                          size="small"
                          variant="text"
                          sx={{ minWidth: 0, px: 0.5, fontSize: "0.72rem" }}
                          onClick={() => {
                            setEditingId(item.id);
                            setEditingNote(item.note ?? "");
                          }}
                        >
                          {t("application:fileManager.edit")}
                        </Button>
                        <Button
                          size="small"
                          color="error"
                          variant="text"
                          sx={{ minWidth: 0, px: 0.5, fontSize: "0.72rem" }}
                          onClick={() => handleDelete(item.id)}
                        >
                          {t("application:fileManager.delete")}
                        </Button>
                      </Stack>
                    </Stack>

                    {item.quote && (
                      <Typography
                        variant="body2"
                        sx={{
                          mt: 0.75,
                          pl: 1,
                          borderLeft: `2px solid ${alpha(accent, 0.45)}`,
                          fontStyle: "italic",
                          color: "text.secondary",
                          whiteSpace: "pre-wrap",
                        }}
                      >
                        {item.quote}
                      </Typography>
                    )}

                    {isEditing ? (
                      <Stack spacing={0.75} sx={{ mt: 1 }}>
                        <TextField
                          size="small"
                          multiline
                          minRows={2}
                          value={editingNote}
                          onChange={(e) => setEditingNote(e.target.value)}
                        />
                        <Stack direction="row" spacing={0.75} justifyContent="flex-end">
                          <Button size="small" onClick={() => setEditingId(null)}>
                            {t("common:cancel")}
                          </Button>
                          <Button
                            size="small"
                            variant="contained"
                            disabled={saving}
                            onClick={() => handleUpdateNote(item.id)}
                          >
                            {t("application:fileManager.save")}
                          </Button>
                        </Stack>
                      </Stack>
                    ) : (
                      item.note && (
                        <Typography variant="body2" sx={{ mt: 0.75, whiteSpace: "pre-wrap" }}>
                          {item.note}
                        </Typography>
                      )
                    )}
                  </Box>
                );
              })}
            </Stack>
          )}
        </Box>
      )}
    </Drawer>
  );
};

export default ReadingAnnotationsDrawer;
