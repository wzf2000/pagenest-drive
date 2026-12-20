import {
  alpha,
  Box,
  Button,
  Chip,
  CircularProgress,
  Divider,
  IconButton,
  InputBase,
  List,
  ListItemButton,
  ListItemText,
  Stack,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  Typography,
  useTheme,
} from "@mui/material";
import i18next from "i18next";
import { enqueueSnackbar } from "notistack";
import React, { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { getFileEntityUrl, getFileInfo, sendCreateFile } from "../../api/api.ts";
import { sendGetDocumentBacklinks } from "../../api/extDocs.ts";
import { sendGetReadingHub } from "../../api/extReading.ts";
import { sendFullTextSearch } from "../../api/extSearch.ts";
import { sendListStarredFiles } from "../../api/extStars.ts";
import { FileResponse, FileType } from "../../api/explorer.ts";
import { useAppDispatch, useAppSelector } from "../../redux/hooks.ts";
import { getEntityContent } from "../../redux/thunks/file.ts";
import { saveFile } from "../../redux/thunks/viewer.ts";
import SessionManager from "../../session";
import { getPageNestTokens } from "../../theme/pagenestTheme.ts";
import { getFileLinkedUri, sizeToString } from "../../util";
import CrUri, { Filesystem } from "../../util/uri.ts";
import { FileManagerIndex } from "../FileManager/FileManager.tsx";
import Dismiss from "../Icons/Dismiss.tsx";
import DocumentTextOutlined from "../Icons/DocumentTextOutlined.tsx";
import Search from "../Icons/Search.tsx";
import { isVaultPath } from "./offlineReadingCache.ts";
import {
  buildNewReadingNoteTemplate,
  deriveReadingNoteFilename,
  filterCompanionDocs,
  isCompanionEditableMarkdown,
  isCompanionPdf,
  isCompanionPlainText,
  isCompanionReadableFileName,
  type CompanionDocCandidate,
} from "./splitReaderLogic.ts";

const MarkdownEditor = lazy(() => import("./MarkdownEditor/Editor.tsx"));

export interface SplitReaderCompanionProps {
  sourceFile: FileResponse;
  sourceIsMarkdown?: boolean;
  onClose: () => void;
}

type PickerSourceTab = "folder" | "starred" | "recent" | "backlinks";

const SplitReaderCompanion: React.FC<SplitReaderCompanionProps> = ({
  sourceFile,
  sourceIsMarkdown = false,
  onClose,
}) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const currentFolderFiles = useAppSelector((state) => state.fileManager[FileManagerIndex.main]?.list?.files ?? []);
  const isLogin = Boolean(SessionManager.currentLoginOrNull());

  const [tab, setTab] = useState<PickerSourceTab>("folder");
  const [filterQuery, setFilterQuery] = useState("");
  const [starredDocs, setStarredDocs] = useState<CompanionDocCandidate[]>([]);
  const [recentDocs, setRecentDocs] = useState<CompanionDocCandidate[]>([]);
  const [backlinkDocs, setBacklinkDocs] = useState<CompanionDocCandidate[]>([]);
  const [searchDocs, setSearchDocs] = useState<CompanionDocCandidate[]>([]);
  const [pickerLoading, setPickerLoading] = useState(false);

  const [companionFile, setCompanionFile] = useState<FileResponse | null>(null);
  const [docLoading, setDocLoading] = useState(false);
  const [docMode, setDocMode] = useState<"read" | "edit">("read");
  const [content, setContent] = useState("");
  const [savedContent, setSavedContent] = useState("");
  const [pdfSrc, setPdfSrc] = useState("");
  const [saving, setSaving] = useState(false);
  const [creatingNote, setCreatingNote] = useState(false);

  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const folderDocs = useMemo<CompanionDocCandidate[]>(() => {
    return currentFolderFiles
      .filter((f) => f.type === FileType.file && isCompanionReadableFileName(f.name))
      .map((f) => ({
        id: f.id,
        name: f.name,
        path: f.path,
        virtualPath: f.path.replace(/^cloudreve:\/\/my/, "") || `/${f.name}`,
        size: f.size,
        updatedAt: f.updated_at,
        primaryEntity: f.primary_entity,
        source: "folder",
      }));
  }, [currentFolderFiles]);

  useEffect(() => {
    if (companionFile || !isLogin) return;
    let cancelled = false;
    const loadTab = async () => {
      if (tab === "folder") return;
      setPickerLoading(true);
      try {
        if (tab === "starred") {
          const res = await dispatch(sendListStarredFiles({ page: 1, page_size: 40, sort: "updated_at", order: "desc" }));
          if (!cancelled) {
            setStarredDocs(
              (res.items ?? []).map((it) => ({
                id: it.id,
                name: it.name,
                path: it.path,
                virtualPath: it.virtual_path || `/${it.name}`,
                size: it.size,
                updatedAt: it.updated_at,
                primaryEntity: it.primary_entity,
                source: "starred",
              })),
            );
          }
        } else if (tab === "recent") {
          const res = await dispatch(sendGetReadingHub(30));
          if (!cancelled) {
            setRecentDocs(
              (res.continue_reading ?? [])
                .filter((it) => it.file_name && it.file_uri)
                .map((it) => ({
                  id: it.file_id,
                  name: it.file_name ?? "",
                  path: it.file_uri ?? "",
                  virtualPath: it.virtual_path || `/${it.file_name ?? ""}`,
                  subtitle: it.location_summary,
                  source: "recent",
                })),
            );
          }
        } else if (tab === "backlinks" && sourceIsMarkdown && sourceFile.id) {
          const res = await dispatch(sendGetDocumentBacklinks(sourceFile.id, true));
          if (!cancelled) {
            setBacklinkDocs(
              (res.items ?? []).map((it) => ({
                id: it.file_id,
                name: it.file_name,
                path: it.file_uri,
                virtualPath: it.virtual_path || `/${it.file_name}`,
                size: it.size,
                updatedAt: it.updated_at,
                subtitle: it.snippet,
                source: "backlink",
              })),
            );
          }
        }
      } catch {
        // Non-fatal in companion picker.
      } finally {
        if (!cancelled) {
          setPickerLoading(false);
        }
      }
    };
    void loadTab();
    return () => {
      cancelled = true;
    };
  }, [companionFile, dispatch, isLogin, sourceFile.id, sourceIsMarkdown, tab]);

  // Remote full-text search fallback when typing >= 2 chars in picker
  useEffect(() => {
    if (companionFile || !isLogin) return;
    const q = filterQuery.trim();
    if (q.length < 2) {
      setSearchDocs([]);
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(async () => {
      try {
        const res = await dispatch(sendFullTextSearch({ q: `${q} ext:md,markdown,mdx,txt,pdf`, page: 1, page_size: 12 }));
        if (!cancelled) {
          setSearchDocs(
            (res.items ?? []).map((it) => ({
              id: it.id,
              name: it.name,
              path: it.path,
              virtualPath: it.virtual_path || `/${it.name}`,
              size: it.size,
              updatedAt: it.updated_at,
              primaryEntity: it.primary_entity,
              source: "search",
            })),
          );
        }
      } catch {
        if (!cancelled) setSearchDocs([]);
      }
    }, 240);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [companionFile, dispatch, filterQuery, isLogin]);

  const activeCandidates = useMemo(() => {
    const base =
      tab === "starred"
        ? starredDocs
        : tab === "recent"
          ? recentDocs
          : tab === "backlinks"
            ? backlinkDocs
            : folderDocs;
    const merged = filterQuery.trim().length >= 2 ? [...base, ...searchDocs] : base;
    return filterCompanionDocs(merged, filterQuery, sourceFile.id);
  }, [backlinkDocs, filterQuery, folderDocs, recentDocs, searchDocs, sourceFile.id, starredDocs, tab]);

  const openCompanionFile = useCallback(
    async (file: FileResponse, initialMode: "read" | "edit" = "read") => {
      setCompanionFile(file);
      setDocLoading(true);
      setPdfSrc("");
      setContent("");
      setSavedContent("");
      setDocMode(initialMode);

      try {
        if (isCompanionPdf(file.name)) {
          const urlRes = await dispatch(
            getFileEntityUrl({
              uris: [getFileLinkedUri(file)],
              entity: file.primary_entity,
            }),
          );
          const fileUrl = urlRes?.urls?.[0]?.url;
          if (!mountedRef.current) return;
          if (fileUrl) {
            const search = new URLSearchParams();
            search.set("file", fileUrl);
            search.set("lng", i18next.language);
            search.set("darkMode", theme.palette.mode === "dark" ? "2" : "1");
            setPdfSrc(`/pdfviewer.html?${search.toString()}`);
          } else {
            setCompanionFile(null);
          }
        } else {
          const raw = await dispatch(getEntityContent(file, file.primary_entity));
          if (!mountedRef.current) return;
          const text = new TextDecoder().decode(raw);
          setContent(text);
          setSavedContent(text);
        }
      } catch {
        if (mountedRef.current) {
          enqueueSnackbar({
            message: t("application:splitReader.loadFailed", { defaultValue: "Failed to load companion document" }),
            variant: "error",
          });
          setCompanionFile(null);
        }
      } finally {
        if (mountedRef.current) {
          setDocLoading(false);
        }
      }
    },
    [dispatch, t, theme.palette.mode],
  );

  const handleSelectCandidate = useCallback(
    async (cand: CompanionDocCandidate) => {
      try {
        const info = await dispatch(getFileInfo({ id: cand.id }));
        await openCompanionFile(info, "read");
      } catch {
        enqueueSnackbar({
          message: t("application:splitReader.loadFailed", { defaultValue: "Failed to load companion document" }),
          variant: "error",
        });
      }
    },
    [dispatch, openCompanionFile, t],
  );

  const canCreateNote = useMemo(() => {
    if (!isLogin || !sourceFile?.path || isVaultPath(sourceFile.path)) return false;
    try {
      return new CrUri(sourceFile.path).fs() === Filesystem.my;
    } catch {
      return false;
    }
  }, [isLogin, sourceFile?.path]);

  const derivedNoteName = useMemo(() => deriveReadingNoteFilename(sourceFile?.name), [sourceFile?.name]);

  const handleCreateReadingNote = useCallback(async () => {
    if (!canCreateNote || creatingNote) return;
    setCreatingNote(true);
    let targetUri = "";
    try {
      const parentUri = new CrUri(sourceFile.path).parent();
      targetUri = parentUri.join(derivedNoteName).toString();
      const created = await dispatch(
        sendCreateFile({
          uri: targetUri,
          type: "file",
          err_on_conflict: true,
        }),
      );
      const template = buildNewReadingNoteTemplate(sourceFile.name);
      const updated = await dispatch(saveFile(targetUri, template, created.primary_entity, false, true));
      const targetFile = updated ?? created;
      if (!mountedRef.current) return;
      setCompanionFile(targetFile);
      setContent(template);
      setSavedContent(template);
      setDocMode("edit");
      enqueueSnackbar({
        message: t("application:splitReader.noteCreated", {
          name: derivedNoteName,
          defaultValue: "Created {{name}}",
        }),
        variant: "success",
      });
    } catch {
      // If note already exists in the directory, open it seamlessly instead of failing.
      if (targetUri) {
        try {
          const existing = await dispatch(getFileInfo({ uri: targetUri }));
          if (mountedRef.current && existing) {
            await openCompanionFile(existing, "edit");
            return;
          }
        } catch {
          // Ignore secondary failure.
        }
      }
      if (mountedRef.current) {
        enqueueSnackbar({
          message: t("application:splitReader.createNoteFailed", { defaultValue: "Could not create reading note" }),
          variant: "error",
        });
      }
    } finally {
      if (mountedRef.current) {
        setCreatingNote(false);
      }
    }
  }, [canCreateNote, creatingNote, derivedNoteName, dispatch, openCompanionFile, sourceFile.name, sourceFile.path, t]);

  const isDirty = content !== savedContent;
  const isEditableMd = Boolean(companionFile && isCompanionEditableMarkdown(companionFile.name) && companionFile.owned !== false);
  const isPlainText = Boolean(companionFile && isCompanionPlainText(companionFile.name));
  const isPdf = Boolean(companionFile && isCompanionPdf(companionFile.name));

  const handleSaveNote = useCallback(async () => {
    if (!companionFile || !isEditableMd || saving || !isDirty) return;
    setSaving(true);
    try {
      const updated = await dispatch(
        saveFile(getFileLinkedUri(companionFile), content, companionFile.primary_entity, false, true),
      );
      if (mountedRef.current) {
        if (updated) {
          setCompanionFile(updated);
        }
        setSavedContent(content);
        enqueueSnackbar({
          message: t("application:fileManager.fileSaved", { defaultValue: "File saved" }),
          variant: "success",
        });
      }
    } catch {
      if (mountedRef.current) {
        enqueueSnackbar({
          message: t("application:splitReader.saveFailed", { defaultValue: "Failed to save note" }),
          variant: "error",
        });
      }
    } finally {
      if (mountedRef.current) {
        setSaving(false);
      }
    }
  }, [companionFile, content, dispatch, isDirty, isEditableMd, saving, t]);

  const handleEditorKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "s") {
      e.preventDefault();
      e.stopPropagation();
      void handleSaveNote();
    }
  };

  return (
    <Box
      data-pagenest-split-companion="true"
      sx={{
        display: "flex",
        flexDirection: "column",
        height: "100%",
        minWidth: 0,
        minHeight: 0,
        bgcolor: tokens.surfaceSubtle,
      }}
    >
      {/* Companion Toolbar */}
      <Box
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          flexWrap: "wrap",
          gap: 0.75,
          px: 1.5,
          py: 0.75,
          borderBottom: `1px solid ${tokens.border}`,
          bgcolor: tokens.surface,
          flexShrink: 0,
        }}
      >
        <Stack direction="row" spacing={0.75} alignItems="center" sx={{ minWidth: 0, flexGrow: 1 }}>
          <DocumentTextOutlined fontSize="small" color="primary" />
          <Typography variant="caption" fontWeight={600} noWrap sx={{ color: "text.primary" }}>
            {companionFile
              ? companionFile.name
              : t("application:splitReader.companionTitle", { defaultValue: "Companion Pane" })}
          </Typography>
          {isDirty && isEditableMd && (
            <Chip
              size="small"
              color="warning"
              variant="outlined"
              label={t("application:splitReader.unsaved", { defaultValue: "Unsaved" })}
              sx={{ height: 18, fontSize: "0.625rem" }}
            />
          )}
        </Stack>

        <Stack direction="row" spacing={0.75} alignItems="center" sx={{ flexShrink: 0, flexWrap: "wrap" }}>
          {companionFile && isEditableMd && (
            <ToggleButtonGroup
              size="small"
              exclusive
              value={docMode}
              onChange={(_e, val) => val && setDocMode(val)}
              sx={{ height: 26 }}
            >
              <ToggleButton value="read" sx={{ px: 1, py: 0, fontSize: "0.7rem", textTransform: "none" }}>
                {t("application:splitReader.modeRead", { defaultValue: "Read" })}
              </ToggleButton>
              <ToggleButton value="edit" sx={{ px: 1, py: 0, fontSize: "0.7rem", textTransform: "none" }}>
                {t("application:splitReader.modeSource", { defaultValue: "Edit" })}
              </ToggleButton>
            </ToggleButtonGroup>
          )}
          {companionFile && isEditableMd && docMode === "edit" && (
            <Button
              size="small"
              variant="contained"
              disableElevation
              disabled={saving || !isDirty}
              onClick={() => void handleSaveNote()}
              sx={{ minWidth: 0, height: 26, px: 1.25, fontSize: "0.72rem", textTransform: "none" }}
            >
              {saving
                ? t("application:splitReader.saving", { defaultValue: "Saving..." })
                : t("application:fileManager.save", { defaultValue: "Save" })}
            </Button>
          )}
          {companionFile && (
            <Button
              size="small"
              variant="outlined"
              onClick={() => {
                setCompanionFile(null);
                setPdfSrc("");
              }}
              sx={{ minWidth: 0, height: 26, px: 1, fontSize: "0.72rem", textTransform: "none" }}
            >
              {t("application:splitReader.switchDoc", { defaultValue: "Switch" })}
            </Button>
          )}
          <Tooltip title={t("application:splitReader.closeSplit", { defaultValue: "Close split pane" })}>
            <IconButton size="small" onClick={onClose} aria-label="close split reader">
              <Dismiss sx={{ fontSize: 16 }} />
            </IconButton>
          </Tooltip>
        </Stack>
      </Box>

      {/* Body: Picker or Active Companion Document */}
      {!companionFile ? (
        <Box sx={{ display: "flex", flexDirection: "column", flexGrow: 1, minHeight: 0, overflow: "hidden", p: 2, gap: 1.5 }}>
          {canCreateNote && (
            <Box
              sx={{
                p: 1.5,
                borderRadius: 1.5,
                border: `1px solid ${alpha(tokens.primary, 0.28)}`,
                bgcolor: alpha(tokens.primary, theme.palette.mode === "dark" ? 0.12 : 0.06),
                display: "flex",
                alignItems: "center",
                justifyContent: "space-between",
                gap: 1.5,
                flexWrap: "wrap",
              }}
            >
              <Box sx={{ minWidth: 0 }}>
                <Typography variant="body2" fontWeight={600}>
                  {t("application:splitReader.newNoteTitle", { defaultValue: "Quick Reading Note" })}
                </Typography>
                <Typography variant="caption" color="text.secondary" noWrap sx={{ display: "block" }}>
                  {derivedNoteName}
                </Typography>
              </Box>
              <Button
                size="small"
                variant="contained"
                disableElevation
                disabled={creatingNote}
                onClick={() => void handleCreateReadingNote()}
                sx={{ textTransform: "none", flexShrink: 0 }}
              >
                {creatingNote ? (
                  <CircularProgress size={14} color="inherit" sx={{ mr: 0.75 }} />
                ) : null}
                {t("application:splitReader.newNoteAction", { defaultValue: "New Reading Note" })}
              </Button>
            </Box>
          )}

          <Box
            sx={{
              display: "flex",
              alignItems: "center",
              gap: 1,
              px: 1.25,
              py: 0.5,
              borderRadius: 1,
              border: `1px solid ${tokens.border}`,
              bgcolor: tokens.surface,
            }}
          >
            <Search sx={{ fontSize: 18, color: "text.secondary" }} />
            <InputBase
              fullWidth
              value={filterQuery}
              onChange={(e) => setFilterQuery(e.target.value)}
              placeholder={t("application:splitReader.searchPlaceholder", {
                defaultValue: "Filter Markdown, PDF, or text files...",
              })}
              sx={{ fontSize: "0.85rem" }}
            />
          </Box>

          <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
            {(["folder", "starred", "recent", ...(sourceIsMarkdown ? (["backlinks"] as const) : [])] as PickerSourceTab[]).map(
              (key) => (
                <Chip
                  key={key}
                  size="small"
                  clickable
                  variant={tab === key ? "filled" : "outlined"}
                  color={tab === key ? "primary" : "default"}
                  label={t(`application:splitReader.tab_${key}`, {
                    defaultValue:
                      key === "folder"
                        ? "Current Folder"
                        : key === "starred"
                          ? "Starred"
                          : key === "recent"
                            ? "Recent"
                            : "Backlinks",
                  })}
                  onClick={() => setTab(key)}
                />
              ),
            )}
          </Stack>

          <Divider />

          <Box sx={{ flexGrow: 1, overflowY: "auto", minHeight: 0 }}>
            {pickerLoading ? (
              <Box sx={{ py: 4, display: "flex", justifyContent: "center" }}>
                <CircularProgress size={22} />
              </Box>
            ) : activeCandidates.length === 0 ? (
              <Typography variant="caption" color="text.secondary" sx={{ display: "block", py: 3, textAlign: "center" }}>
                {t("application:splitReader.emptyPicker", {
                  defaultValue: "No matching companion documents found.",
                })}
              </Typography>
            ) : (
              <List dense disablePadding>
                {activeCandidates.map((cand) => (
                  <ListItemButton
                    key={cand.id}
                    onClick={() => void handleSelectCandidate(cand)}
                    sx={{ borderRadius: 1, mb: 0.25, px: 1.25, py: 0.75 }}
                  >
                    <ListItemText
                      primary={
                        <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                          <Typography variant="body2" fontWeight={500} noWrap>
                            {cand.name}
                          </Typography>
                          {cand.size !== undefined && (
                            <Typography variant="caption" color="text.disabled" sx={{ flexShrink: 0, fontVariantNumeric: "tabular-nums" }}>
                              {sizeToString(cand.size)}
                            </Typography>
                          )}
                        </Stack>
                      }
                      secondary={
                        <Typography variant="caption" color="text.secondary" noWrap>
                          {cand.subtitle || cand.virtualPath}
                        </Typography>
                      }
                    />
                  </ListItemButton>
                ))}
              </List>
            )}
          </Box>
        </Box>
      ) : docLoading ? (
        <Box sx={{ flexGrow: 1, display: "flex", alignItems: "center", justifyContent: "center" }}>
          <CircularProgress size={26} />
        </Box>
      ) : isPdf ? (
        <Box
          component="iframe"
          src={pdfSrc}
          sx={{ width: "100%", height: "100%", border: "none", flexGrow: 1, bgcolor: tokens.canvas }}
        />
      ) : isEditableMd && docMode === "edit" ? (
        <Box sx={{ display: "flex", flexDirection: "column", flexGrow: 1, minHeight: 0, p: 1.5, gap: 0.75 }}>
          <Box
            component="textarea"
            value={content}
            onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) => setContent(e.target.value)}
            onKeyDown={handleEditorKeyDown}
            placeholder={t("application:splitReader.editorPlaceholder", {
              defaultValue: "Write reading notes in Markdown... (Cmd/Ctrl+S to save)",
            })}
            sx={{
              flexGrow: 1,
              width: "100%",
              minHeight: 0,
              resize: "none",
              border: `1px solid ${tokens.border}`,
              borderRadius: 1.5,
              p: 2,
              outline: "none",
              fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
              fontSize: "0.875rem",
              lineHeight: 1.7,
              color: theme.palette.text.primary,
              bgcolor: theme.palette.mode === "dark" ? "#151A17" : "#FDFCF8",
              "&:focus": {
                borderColor: tokens.primary,
              },
            }}
          />
          <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ px: 0.5 }}>
            <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
              {content.length} chars · {content.split(/\r?\n/).length} lines
            </Typography>
            <Typography variant="caption" color="text.secondary">
              {t("application:splitReader.shortcutHint", { defaultValue: "⌘/Ctrl+S to save" })}
            </Typography>
          </Stack>
        </Box>
      ) : isPlainText ? (
        <Box sx={{ flexGrow: 1, overflowY: "auto", p: 2, bgcolor: tokens.canvas }}>
          <Box
            component="pre"
            sx={{
              m: 0,
              whiteSpace: "pre-wrap",
              wordBreak: "break-word",
              fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
              fontSize: "0.84rem",
              lineHeight: 1.65,
              color: theme.palette.text.primary,
            }}
          >
            {content}
          </Box>
        </Box>
      ) : (
        <Box sx={{ flexGrow: 1, overflowY: "auto", p: 2, bgcolor: tokens.canvas }}>
          <Box
            className={`pagenest-markdown-reader pagenest-md-font-serif pagenest-md-size-sm${theme.palette.mode === "dark" ? " pagenest-md-dark" : ""}`}
            sx={{
              maxWidth: "68ch",
              mx: "auto",
              minHeight: "100%",
              borderRadius: 1.5,
              border: `1px solid ${tokens.border}`,
              bgcolor: theme.palette.mode === "dark" ? "#181E1B" : "#FAF9F5",
              px: 2.5,
              py: 2.5,
            }}
          >
            <Suspense fallback={<CircularProgress size={22} />}>
              <MarkdownEditor
                key={`companion-${companionFile.id}-${theme.palette.mode}-${content.length}`}
                value={content}
                initialValue={content}
                readOnly
                displayOnly
                darkMode={theme.palette.mode === "dark"}
                onChange={() => {}}
              />
            </Suspense>
          </Box>
        </Box>
      )}
    </Box>
  );
};

export default SplitReaderCompanion;
