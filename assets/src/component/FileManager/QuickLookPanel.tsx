import {
  alpha,
  Box,
  Button,
  Chip,
  Divider,
  IconButton,
  Paper,
  Stack,
  Tooltip,
  Typography,
  useTheme,
} from "@mui/material";
import i18next from "i18next";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { getFileEntityUrl } from "../../api/api.ts";
import { FileType, Metadata } from "../../api/explorer.ts";
import { setKeyboardSelected } from "../../redux/fileManagerSlice.ts";
import { closeQuickLook, closeSidebar, setQuickLook, setSidebar } from "../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../redux/hooks.ts";
import { downloadSingleFile } from "../../redux/thunks/download.ts";
import { getEntityContent, loadFileThumb, openFile, switchSidebarTarget } from "../../redux/thunks/file.ts";
import SessionManager from "../../session";
import { getPageNestTokens, PAGENEST_MONO_FONT_FAMILY } from "../../theme/pagenestTheme.ts";
import { copyToClipboard, fileExtension, getFileLinkedUri, sizeToString } from "../../util";
import FacebookCircularProgress from "../Common/CircularProgress.tsx";
import { NoWrapTypography } from "../Common/StyledComponents.tsx";
import TimeBadge from "../Common/TimeBadge.tsx";
import ArrowDown from "../Icons/ArrowDown.tsx";
import ChevronRight from "../Icons/ChevronRight.tsx";
import Clipboard from "../Icons/Clipboard.tsx";
import Dismiss from "../Icons/Dismiss.tsx";
import Info from "../Icons/Info.tsx";
import Open from "../Icons/Open.tsx";
import { estimateReadingStats } from "../Viewers/markdownOutline.ts";
import { formatReadingProgressBadge, readReadingProgress, writeReadingProgress } from "../Viewers/readingProgress.ts";
import useActionDisplayOpt from "./ContextMenu/useActionDisplayOpt.ts";
import FileIcon from "./Explorer/FileIcon.tsx";
import FileTag from "./Explorer/FileTag.tsx";
import { FileManagerIndex } from "./FileManager.tsx";
import {
  detectQuickLookKind,
  getOrderedExplorerFiles,
  stepSelectionIndex,
} from "./inspectorNavigation.ts";
import { getFileTags } from "./Sidebar/Tags.tsx";

const QUICK_LOOK_TEXT_MAX_BYTES = 512 * 1024;

const MarkdownEditor = lazy(() => import("../Viewers/MarkdownEditor/Editor.tsx"));
const Epub = lazy(() => import("../Viewers/EpubViewer/Epub.tsx"));

const QuickLookLoading = () => (
  <Box
    sx={{
      display: "flex",
      alignItems: "center",
      justifyContent: "center",
      height: "100%",
      minHeight: 240,
      width: "100%",
    }}
  >
    <FacebookCircularProgress />
  </Box>
);

const QuickLookPanel = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);

  const quickLook = useAppSelector((state) => state.globalState.quickLook);
  const sidebarOpen = useAppSelector((state) => state.globalState.sidebarOpen);
  const fm = useAppSelector((state) => state.fileManager[FileManagerIndex.main]);

  const open = Boolean(quickLook?.open && quickLook?.file);
  const file = quickLook?.file;
  const kind = useMemo(() => (file ? detectQuickLookKind(file) : "other"), [file]);
  const displayOpt = useActionDisplayOpt(file ? [file] : []);

  const orderedFiles = useMemo(
    () => getOrderedExplorerFiles(fm?.list?.files, fm?.layout, fm?.list?.mixed_type),
    [fm?.list?.files, fm?.layout, fm?.list?.mixed_type],
  );
  const currentIndex = useMemo(
    () => (file ? orderedFiles.findIndex((item) => item.path === file.path) : -1),
    [orderedFiles, file],
  );

  const [loading, setLoading] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [entityUrl, setEntityUrl] = useState<string | null>(null);
  const [thumbUrl, setThumbUrl] = useState<string | null>(null);
  const [textContent, setTextContent] = useState<string | null>(null);
  const [tooLargeForText, setTooLargeForText] = useState(false);
  const [epubLocation, setEpubLocation] = useState<string | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const requestSeqRef = useRef(0);

  const readingProgress = useMemo(() => {
    if (!file || file.type !== FileType.file) {
      return null;
    }
    return readReadingProgress(SessionManager, file.id);
  }, [file?.id, file?.type, open]);

  const readingBadge = useMemo(() => formatReadingProgressBadge(readingProgress), [readingProgress]);
  const tags = useMemo(() => (file ? getFileTags(file) : undefined), [file]);

  useEffect(() => {
    const seq = ++requestSeqRef.current;
    setLoading(false);
    setErrorMsg(null);
    setEntityUrl(null);
    setThumbUrl(null);
    setTextContent(null);
    setTooLargeForText(false);
    setEpubLocation(null);

    if (!open || !file) {
      return;
    }

    if (file.type === FileType.folder || kind === "other") {
      return;
    }

    if (kind === "image" && file.metadata?.[Metadata.thumbDisabled] === undefined) {
      dispatch(loadFileThumb(FileManagerIndex.main, file)).then((thumb) => {
        if (requestSeqRef.current === seq && thumb) {
          setThumbUrl(thumb);
        }
      });
    }

    if (kind === "markdown" || kind === "code") {
      if (file.size > QUICK_LOOK_TEXT_MAX_BYTES) {
        setTooLargeForText(true);
        return;
      }
      setLoading(true);
      dispatch(getEntityContent(file, quickLook?.version))
        .then((buf) => {
          if (requestSeqRef.current !== seq) {
            return;
          }
          setTextContent(new TextDecoder().decode(buf));
        })
        .catch(() => {
          if (requestSeqRef.current === seq) {
            setErrorMsg(t("application:fileManager.quickLookLoadFailed"));
          }
        })
        .finally(() => {
          if (requestSeqRef.current === seq) {
            setLoading(false);
          }
        });
      return;
    }

    if (kind === "image" || kind === "pdf" || kind === "epub" || kind === "video" || kind === "audio") {
      setLoading(true);
      if (kind === "epub") {
        const saved = readReadingProgress(SessionManager, file.id);
        if (saved?.cfi) {
          setEpubLocation(saved.cfi);
        }
      }
      dispatch(
        getFileEntityUrl({
          uris: [getFileLinkedUri(file)],
          entity: quickLook?.version,
        }),
      )
        .then((res) => {
          if (requestSeqRef.current !== seq) {
            return;
          }
          const resolvedUrl = res.urls?.[0]?.url ?? null;
          if (kind === "pdf" && resolvedUrl) {
            const search = new URLSearchParams();
            search.set("file", resolvedUrl);
            search.set("lng", i18next.language);
            search.set("darkMode", theme.palette.mode === "dark" ? "2" : "1");
            const saved = readReadingProgress(SessionManager, file.id);
            const hash = saved?.page && saved.page > 1 ? `#page=${saved.page}` : "";
            setEntityUrl(`/pdfviewer.html?${search.toString()}${hash}`);
          } else {
            setEntityUrl(resolvedUrl);
          }
        })
        .catch(() => {
          if (requestSeqRef.current === seq) {
            setErrorMsg(t("application:fileManager.quickLookLoadFailed"));
          }
        })
        .finally(() => {
          if (requestSeqRef.current === seq) {
            setLoading(false);
          }
        });
    }
  }, [open, file?.path, file?.id, quickLook?.version, kind, theme.palette.mode, dispatch, t]);

  const handleClose = useCallback(() => {
    dispatch(closeQuickLook());
  }, [dispatch]);

  const handleStep = useCallback(
    (direction: -1 | 1) => {
      if (!file || orderedFiles.length === 0) {
        return;
      }
      const next = stepSelectionIndex(orderedFiles, fm?.selected, direction, file.path);
      if (!next || next.file.path === file.path) {
        return;
      }
      dispatch(setKeyboardSelected({ index: FileManagerIndex.main, value: next.file }));
      if (sidebarOpen) {
        dispatch(switchSidebarTarget(next.file));
      }
      dispatch(setQuickLook({ open: true, file: next.file }));
    },
    [dispatch, file, fm?.selected, orderedFiles, sidebarOpen],
  );

  const handleOpenFull = useCallback(() => {
    if (!file) {
      return;
    }
    dispatch(closeQuickLook());
    if (displayOpt.showOpen || file.type === FileType.folder) {
      dispatch(openFile(FileManagerIndex.main, file));
    } else if (displayOpt.showDownload) {
      dispatch(downloadSingleFile(file));
    }
  }, [dispatch, displayOpt.showDownload, displayOpt.showOpen, file]);

  const handleToggleInspector = useCallback(() => {
    if (!file) {
      return;
    }
    if (sidebarOpen) {
      dispatch(closeSidebar());
    } else {
      dispatch(setSidebar({ open: true, target: file }));
    }
  }, [dispatch, file, sidebarOpen]);

  const markdownStats = useMemo(() => {
    if (kind !== "markdown" || textContent === null) {
      return null;
    }
    return estimateReadingStats(textContent);
  }, [kind, textContent]);

  const codeLineCount = useMemo(() => {
    if (kind !== "code" || textContent === null) {
      return 0;
    }
    return textContent ? textContent.split(/\r?\n/).length : 0;
  }, [kind, textContent]);

  if (!open || !file) {
    return null;
  }

  const extLabel =
    file.type === FileType.folder
      ? t("application:fileManager.folder")
      : fileExtension(file.name)?.toUpperCase() || t("application:fileManager.file");

  return (
    <Box
      sx={{
        position: "fixed",
        inset: 0,
        zIndex: (muiTheme) => muiTheme.zIndex.modal - 10,
        pointerEvents: "none",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        p: { xs: 1.5, sm: 3 },
      }}
    >
      <Paper
        role="dialog"
        aria-modal="false"
        aria-labelledby="pagenest-quicklook-title"
        data-pagenest-nonblocking-dialog="true"
        elevation={0}
        sx={{
          pointerEvents: "auto",
          width: "min(900px, calc(100vw - 24px))",
          height: "min(80vh, 720px)",
          maxHeight: "calc(100vh - 32px)",
          display: "flex",
          flexDirection: "column",
          borderRadius: 2.5,
          border: `1px solid ${tokens.borderStrong}`,
          bgcolor: tokens.surface,
          boxShadow:
            theme.palette.mode === "dark"
              ? "0 28px 72px rgba(0, 0, 0, 0.56)"
              : "0 24px 64px rgba(20, 24, 22, 0.18)",
          overflow: "hidden",
        }}
      >
        <Box
          sx={{
            px: 2,
            py: 1.25,
            display: "flex",
            alignItems: "center",
            gap: 1.25,
            borderBottom: `1px solid ${tokens.border}`,
            bgcolor: tokens.canvas,
            flexShrink: 0,
          }}
        >
          <FileIcon file={file} type={file.type} sx={{ p: 0 }} fontSize="small" />
          <Box sx={{ flexGrow: 1, minWidth: 0 }}>
            <NoWrapTypography id="pagenest-quicklook-title" variant="subtitle2" sx={{ fontWeight: 600 }}>
              {file.name}
            </NoWrapTypography>
            <Stack direction="row" spacing={1} alignItems="center" sx={{ mt: 0.25, flexWrap: "wrap" }}>
              <Chip
                size="small"
                label={extLabel}
                sx={{
                  height: 18,
                  fontSize: "0.6875rem",
                  fontWeight: 600,
                  bgcolor: alpha(tokens.primary, 0.1),
                  color: tokens.primary,
                }}
              />
              {file.type === FileType.file && (
                <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                  {sizeToString(file.size)}
                </Typography>
              )}
              {currentIndex >= 0 && orderedFiles.length > 0 && (
                <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                  {currentIndex + 1} / {orderedFiles.length}
                </Typography>
              )}
              {readingBadge && (
                <Chip
                  size="small"
                  variant="outlined"
                  label={readingBadge}
                  sx={{ height: 18, fontSize: "0.6875rem", fontVariantNumeric: "tabular-nums" }}
                />
              )}
              {markdownStats && (
                <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                  {t("application:fileManager.readingTimeMinutes", { minutes: markdownStats.minutes })}
                </Typography>
              )}
              {kind === "code" && codeLineCount > 0 && (
                <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                  {t("application:fileManager.linesCount", { count: codeLineCount })}
                </Typography>
              )}
            </Stack>
          </Box>
          <Stack direction="row" spacing={0.5} alignItems="center" sx={{ flexShrink: 0 }}>
            <Tooltip title={`${t("application:fileManager.previousItem")} (↑ / k)`}>
              <span>
                <IconButton
                  size="small"
                  disabled={currentIndex <= 0}
                  onClick={() => handleStep(-1)}
                  aria-label={t("application:fileManager.previousItem")}
                >
                  <ChevronRight fontSize="small" sx={{ transform: "rotate(180deg)" }} />
                </IconButton>
              </span>
            </Tooltip>
            <Tooltip title={`${t("application:fileManager.nextItem")} (↓ / j)`}>
              <span>
                <IconButton
                  size="small"
                  disabled={currentIndex < 0 || currentIndex >= orderedFiles.length - 1}
                  onClick={() => handleStep(1)}
                  aria-label={t("application:fileManager.nextItem")}
                >
                  <ChevronRight fontSize="small" />
                </IconButton>
              </span>
            </Tooltip>
            <Tooltip
              title={
                sidebarOpen
                  ? t("application:fileManager.closeInspector")
                  : t("application:fileManager.openInspector")
              }
            >
              <IconButton
                size="small"
                onClick={handleToggleInspector}
                color={sidebarOpen ? "primary" : "default"}
                aria-label={t("application:fileManager.openInspector")}
              >
                <Info fontSize="small" />
              </IconButton>
            </Tooltip>
            {(displayOpt.showOpen || file.type === FileType.folder) && (
              <Button
                size="small"
                variant="contained"
                disableElevation
                startIcon={<Open sx={{ fontSize: 15 }} />}
                onClick={handleOpenFull}
                sx={{ textTransform: "none", px: 1.25, py: 0.35, minHeight: 28, fontSize: "0.75rem" }}
              >
                {t("application:fileManager.open")}
              </Button>
            )}
            <Tooltip title={`${t("application:fileManager.closeQuickLook")} (Space / Esc)`}>
              <IconButton
                size="small"
                onClick={handleClose}
                aria-label={t("application:fileManager.closeQuickLook")}
              >
                <Dismiss fontSize="small" />
              </IconButton>
            </Tooltip>
          </Stack>
        </Box>

        <Box
          ref={scrollRef}
          sx={{
            flexGrow: 1,
            minHeight: 0,
            overflow: "auto",
            overscrollBehavior: "contain",
            display: "flex",
            flexDirection: "column",
            bgcolor: tokens.surface,
          }}
        >
          {loading && !thumbUrl && <QuickLookLoading />}

          {!loading && errorMsg && (
            <Stack spacing={1.5} alignItems="center" justifyContent="center" sx={{ flexGrow: 1, p: 4, textAlign: "center" }}>
              <Typography color="text.secondary" variant="body2">
                {errorMsg}
              </Typography>
              <Stack direction="row" spacing={1}>
                {(displayOpt.showOpen || file.type === FileType.folder) && (
                  <Button size="small" variant="outlined" startIcon={<Open fontSize="small" />} onClick={handleOpenFull}>
                    {t("application:fileManager.open")}
                  </Button>
                )}
                {displayOpt.showDownload && (
                  <Button
                    size="small"
                    variant="outlined"
                    startIcon={<ArrowDown fontSize="small" />}
                    onClick={() => dispatch(downloadSingleFile(file))}
                  >
                    {t("application:fileManager.download")}
                  </Button>
                )}
              </Stack>
            </Stack>
          )}

          {!errorMsg && kind === "image" && (entityUrl || thumbUrl) && (
            <Box
              sx={{
                flexGrow: 1,
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                p: 2,
                bgcolor: theme.palette.mode === "dark" ? "#0E1210" : tokens.canvas,
              }}
            >
              <Box
                component="img"
                src={entityUrl || thumbUrl || ""}
                alt={file.name}
                sx={{
                  maxWidth: "100%",
                  maxHeight: "100%",
                  objectFit: "contain",
                  borderRadius: 1,
                }}
              />
            </Box>
          )}

          {!errorMsg && !loading && kind === "markdown" && textContent !== null && (
            <Box
              className="pagenest-markdown-reader pagenest-md-font-serif pagenest-md-size-md"
              sx={{
                flexGrow: 1,
                px: { xs: 2, sm: 4 },
                py: 3,
                maxWidth: "74ch",
                width: "100%",
                mx: "auto",
              }}
            >
              <Suspense fallback={<QuickLookLoading />}>
                <MarkdownEditor
                  value={textContent}
                  initialValue={textContent}
                  readOnly
                  displayOnly
                  darkMode={theme.palette.mode === "dark"}
                  onChange={() => {}}
                />
              </Suspense>
            </Box>
          )}

          {!errorMsg && !loading && kind === "code" && textContent !== null && (
            <Box sx={{ flexGrow: 1, position: "relative", p: 2 }}>
              <Box sx={{ display: "flex", justifyContent: "flex-end", mb: 1 }}>
                <Button
                  size="small"
                  variant="outlined"
                  startIcon={<Clipboard sx={{ fontSize: 15 }} />}
                  onClick={() => copyToClipboard(textContent)}
                  sx={{ textTransform: "none" }}
                >
                  {t("application:fileManager.copy")}
                </Button>
              </Box>
              <Box
                component="pre"
                sx={{
                  m: 0,
                  p: 2,
                  borderRadius: 1.5,
                  border: `1px solid ${tokens.border}`,
                  bgcolor: tokens.canvas,
                  fontFamily: PAGENEST_MONO_FONT_FAMILY,
                  fontSize: "0.8125rem",
                  lineHeight: 1.6,
                  overflowX: "auto",
                  whiteSpace: "pre-wrap",
                  wordBreak: "break-word",
                }}
              >
                {textContent}
              </Box>
            </Box>
          )}

          {!errorMsg && !loading && tooLargeForText && (
            <Stack spacing={1.5} alignItems="center" justifyContent="center" sx={{ flexGrow: 1, p: 4, textAlign: "center" }}>
              <FileIcon file={file} type={file.type} />
              <Typography variant="subtitle1" fontWeight={600}>
                {file.name}
              </Typography>
              <Typography variant="body2" color="text.secondary" sx={{ maxWidth: 420 }}>
                {t("application:fileManager.quickLookTooLarge", { size: sizeToString(file.size) })}
              </Typography>
              <Stack direction="row" spacing={1}>
                {displayOpt.showOpen && (
                  <Button variant="contained" disableElevation size="small" onClick={handleOpenFull}>
                    {t("application:fileManager.open")}
                  </Button>
                )}
                {displayOpt.showDownload && (
                  <Button variant="outlined" size="small" onClick={() => dispatch(downloadSingleFile(file))}>
                    {t("application:fileManager.download")}
                  </Button>
                )}
              </Stack>
            </Stack>
          )}

          {!errorMsg && kind === "pdf" && entityUrl && (
            <Box
              component="iframe"
              src={entityUrl}
              title={file.name}
              sx={{
                width: "100%",
                flexGrow: 1,
                minHeight: 420,
                border: "none",
              }}
            />
          )}

          {!errorMsg && kind === "epub" && entityUrl && (
            <Box sx={{ width: "100%", flexGrow: 1, minHeight: 440, position: "relative" }}>
              <Suspense fallback={<QuickLookLoading />}>
                <Epub
                  loadingView={<QuickLookLoading />}
                  url={entityUrl}
                  location={epubLocation}
                  showToc={false}
                  epubInitOptions={{ openAs: "epub" }}
                  locationChanged={(loc: string) => {
                    setEpubLocation(loc);
                    writeReadingProgress(SessionManager, file.id, {
                      kind: "epub",
                      percent: readingProgress?.percent ?? 0,
                      cfi: loc,
                    });
                  }}
                />
              </Suspense>
            </Box>
          )}

          {!errorMsg && kind === "video" && entityUrl && (
            <Box
              sx={{
                flexGrow: 1,
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                p: 2,
                bgcolor: "#0D100F",
              }}
            >
              <Box
                component="video"
                controls
                playsInline
                preload="metadata"
                src={entityUrl}
                sx={{
                  maxWidth: "100%",
                  maxHeight: "100%",
                  borderRadius: 1,
                  outline: "none",
                }}
              />
            </Box>
          )}

          {!errorMsg && kind === "audio" && entityUrl && (
            <Stack spacing={2.5} alignItems="center" justifyContent="center" sx={{ flexGrow: 1, p: 4 }}>
              <Box
                sx={{
                  width: 88,
                  height: 88,
                  borderRadius: 3,
                  border: `1px solid ${tokens.border}`,
                  bgcolor: tokens.canvas,
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "center",
                }}
              >
                <FileIcon file={file} type={file.type} />
              </Box>
              <Box sx={{ textAlign: "center", maxWidth: 460 }}>
                <Typography variant="subtitle1" fontWeight={600}>
                  {file.metadata?.["music:title"] || file.name}
                </Typography>
                {(file.metadata?.["music:artist"] || file.metadata?.["music:album"]) && (
                  <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
                    {[file.metadata?.["music:artist"], file.metadata?.["music:album"]].filter(Boolean).join(" · ")}
                  </Typography>
                )}
              </Box>
              <Box
                component="audio"
                controls
                preload="metadata"
                src={entityUrl}
                sx={{ width: "min(520px, 100%)" }}
              />
            </Stack>
          )}

          {!errorMsg && (kind === "folder" || kind === "other") && (
            <Stack spacing={2} alignItems="center" justifyContent="center" sx={{ flexGrow: 1, p: 4, textAlign: "center" }}>
              <Box
                sx={{
                  width: 88,
                  height: 88,
                  borderRadius: 3,
                  border: `1px solid ${tokens.border}`,
                  bgcolor: tokens.canvas,
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "center",
                }}
              >
                <FileIcon file={file} type={file.type} />
              </Box>
              <Box sx={{ maxWidth: 480 }}>
                <Typography variant="h6" fontWeight={600} sx={{ wordBreak: "break-word" }}>
                  {file.name}
                </Typography>
                <Typography variant="body2" color="text.secondary" sx={{ mt: 0.75, fontVariantNumeric: "tabular-nums" }}>
                  {file.type === FileType.folder
                    ? t("application:fileManager.folder")
                    : `${sizeToString(file.size)} · ${extLabel}`}
                  {" · "}
                  <TimeBadge variant="body2" datetime={file.updated_at} />
                </Typography>
              </Box>
              {tags && tags.length > 0 && (
                <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.5, justifyContent: "center" }}>
                  {tags.map((tag) => (
                    <FileTag key={tag.key} tagColor={tag.value || undefined} label={tag.key} />
                  ))}
                </Box>
              )}
              <Stack direction="row" spacing={1}>
                {(displayOpt.showOpen || file.type === FileType.folder) && (
                  <Button
                    variant="contained"
                    disableElevation
                    size="small"
                    startIcon={<Open fontSize="small" />}
                    onClick={handleOpenFull}
                  >
                    {t("application:fileManager.open")}
                  </Button>
                )}
                {file.type === FileType.file && displayOpt.showDownload && (
                  <Button
                    variant="outlined"
                    size="small"
                    startIcon={<ArrowDown fontSize="small" />}
                    onClick={() => dispatch(downloadSingleFile(file))}
                  >
                    {t("application:fileManager.download")}
                  </Button>
                )}
              </Stack>
            </Stack>
          )}
        </Box>

        <Divider />
        <Box
          sx={{
            px: 2,
            py: 0.75,
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
            bgcolor: tokens.canvas,
            flexShrink: 0,
            gap: 2,
          }}
        >
          <Typography variant="caption" color="text.secondary">
            {t("application:fileManager.quickLookHint")}
          </Typography>
          <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
            {extLabel}
          </Typography>
        </Box>
      </Paper>
    </Box>
  );
};

export default QuickLookPanel;
