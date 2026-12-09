import { Box, Button, Chip, Stack, Tooltip, useTheme } from "@mui/material";
import i18next from "i18next";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { getFileEntityUrl } from "../../api/api.ts";
import { useIntelligenceEnabled } from "../../api/extIntelligence.ts";
import { closePdfViewer } from "../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../redux/hooks.ts";
import SessionManager, { UserSettings } from "../../session";
import { getPageNestTokens } from "../../theme/pagenestTheme.ts";
import { getFileLinkedUri } from "../../util";
import Book from "../Icons/Book.tsx";
import Sparkle from "../Icons/Sparkle.tsx";
import TextBulletListSquareEdit from "../Icons/TextBulletListSquareEdit.tsx";
import DocumentAIDialog from "./DocumentAIDialog.tsx";
import ViewerDialog, { ViewerLoading } from "./ViewerDialog.tsx";
import { readReadingProgress, writeReadingProgress } from "./readingProgress.ts";
import {
  ensureReadingSyncOnlineListener,
  hydrateReadingProgress,
  scheduleReadingProgressSync,
} from "./readingSync.ts";
import {
  isDocumentCachedOffline,
  isOfflineCacheSupported,
  loadOfflineDocumentBlob,
  removeOfflineDocument,
  saveDocumentFromUrlForOffline,
} from "./offlineReadingCache.ts";
import ReadingAnnotationsDrawer from "./ReadingAnnotationsDrawer.tsx";
import type { ReadingAnnotationAnchor } from "../../api/extReading.ts";

const viewerBase = "/pdfviewer.html";

interface PdfReaderPrefs {
  warmPaper: boolean;
}

const readPdfPrefs = (): PdfReaderPrefs => {
  const saved = SessionManager.get(UserSettings.PdfReaderPrefs) as Partial<PdfReaderPrefs> | null;
  return {
    warmPaper: Boolean(saved?.warmPaper),
  };
};

interface PdfJsAppLike {
  page?: number;
  pagesCount?: number;
  initializedPromise?: Promise<void>;
  eventBus?: {
    on: (name: string, fn: (evt: any) => void) => void;
    off: (name: string, fn: (evt: any) => void) => void;
  };
  pdfSidebar?: {
    isOpen?: boolean;
    open: () => void;
    close: () => void;
    switchView: (view: number, forceOpen?: boolean) => void;
  };
}

const PdfViewer = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const viewerState = useAppSelector((state) => state.globalState.pdfViewer);

  const [loading, setLoading] = useState(false);
  const [src, setSrc] = useState("");
  const [pageInfo, setPageInfo] = useState<{ page: number; totalPages: number } | null>(null);
  const [prefs, setPrefs] = useState<PdfReaderPrefs>(readPdfPrefs);
  const [annotationsOpen, setAnnotationsOpen] = useState(false);
  const [annotationCount, setAnnotationCount] = useState(0);
  const aiEnabled = useIntelligenceEnabled();
  const [aiOpen, setAiOpen] = useState(false);
  const [offlineCached, setOfflineCached] = useState(false);
  const [offlineBusy, setOfflineBusy] = useState(false);
  const entityUrlRef = useRef<string>("");
  const blobUrlRef = useRef<string | null>(null);

  useEffect(() => {
    ensureReadingSyncOnlineListener();
  }, []);

  useEffect(() => {
    setOfflineCached(isDocumentCachedOffline(viewerState?.file?.id));
  }, [viewerState?.file?.id]);

  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const cleanupRef = useRef<(() => void) | null>(null);

  const applyWarmTintToIframe = useCallback(
    (warm: boolean) => {
      try {
        const docEl = iframeRef.current?.contentDocument?.documentElement;
        if (docEl) {
          docEl.classList.toggle("pagenest-paper-tint", warm && theme.palette.mode === "light");
        }
      } catch {
        // Ignore cross-origin edge cases safely.
      }
    },
    [theme.palette.mode],
  );

  const toggleWarmPaper = useCallback(() => {
    setPrefs((prev) => {
      const next = { warmPaper: !prev.warmPaper };
      SessionManager.set(UserSettings.PdfReaderPrefs, next);
      applyWarmTintToIframe(next.warmPaper);
      return next;
    });
  }, [applyWarmTintToIframe]);

  const toggleOutlineSidebar = useCallback(() => {
    try {
      const app = (iframeRef.current?.contentWindow as any)?.PDFViewerApplication as PdfJsAppLike | undefined;
      if (!app?.pdfSidebar) {
        return;
      }
      if (app.pdfSidebar.isOpen) {
        app.pdfSidebar.close();
      } else {
        app.pdfSidebar.switchView(2, true);
        app.pdfSidebar.open();
      }
    } catch {
      // Ignore if iframe is still initializing.
    }
  }, []);

  useEffect(() => {
    cleanupRef.current?.();
    cleanupRef.current = null;
    setPageInfo(null);

    if (!viewerState || !viewerState.open) {
      setLoading(false);
      return;
    }

    let cancelled = false;
    setSrc("");
    setLoading(true);

    const saved = readReadingProgress(SessionManager, viewerState.file.id);
    if (saved?.page) {
      setPageInfo({ page: saved.page, totalPages: saved.totalPages ?? 0 });
    }

    const openWithUrl = (fileUrl: string, initialPage?: number) => {
      const search = new URLSearchParams();
      search.set("file", fileUrl);
      search.set("lng", i18next.language);
      search.set("darkMode", theme.palette.mode == "dark" ? "2" : "1");
      const hash = initialPage && initialPage > 1 ? `#page=${initialPage}` : "";
      setSrc(`${viewerBase}?${search.toString()}${hash}`);
    };

    Promise.all([
      hydrateReadingProgress(viewerState.file, "pdf").catch(() => saved),
      dispatch(
        getFileEntityUrl({
          uris: [getFileLinkedUri(viewerState.file)],
          entity: viewerState.version,
        }),
      ).catch(() => null),
    ]).then(async ([mergedProgress, res]) => {
      if (cancelled) return;
      const targetPage = mergedProgress?.page ?? saved?.page;
      if (mergedProgress?.page) {
        setPageInfo({ page: mergedProgress.page, totalPages: mergedProgress.totalPages ?? 0 });
      }
      if (res?.urls?.[0]?.url) {
        entityUrlRef.current = res.urls[0].url;
        openWithUrl(res.urls[0].url, targetPage);
        return;
      }
      const cachedBlob = await loadOfflineDocumentBlob(viewerState.file.id);
      if (cachedBlob && !cancelled) {
        if (blobUrlRef.current) URL.revokeObjectURL(blobUrlRef.current);
        const objUrl = URL.createObjectURL(cachedBlob);
        blobUrlRef.current = objUrl;
        entityUrlRef.current = objUrl;
        openWithUrl(objUrl, targetPage);
        return;
      }
      if (!cancelled) {
        setLoading(false);
        onClose();
      }
    });

    return () => {
      cancelled = true;
      cleanupRef.current?.();
      cleanupRef.current = null;
      if (blobUrlRef.current) {
        URL.revokeObjectURL(blobUrlRef.current);
        blobUrlRef.current = null;
      }
    };
  }, [viewerState, theme.palette.mode]);

  const handleIframeLoad = useCallback(() => {
    setLoading(false);
    applyWarmTintToIframe(prefs.warmPaper);

    cleanupRef.current?.();
    cleanupRef.current = null;

    if (!viewerState?.file) {
      return;
    }

    const fileId = viewerState.file.id;
    let disposed = false;
    let pollAttempts = 0;
    let boundApp: PdfJsAppLike | null = null;

    const persistPageState = (page?: number, totalPages?: number) => {
      if (!page || page < 1) {
        return;
      }
      const total = totalPages && totalPages > 0 ? totalPages : 0;
      const percent = total > 0 ? Math.min(100, Math.round((page / total) * 100)) : 0;
      setPageInfo({ page, totalPages: total });
      const rec = writeReadingProgress(SessionManager, fileId, {
        kind: "pdf",
        percent,
        page,
        totalPages: total || undefined,
      });
      scheduleReadingProgressSync(viewerState.file, rec);
    };

    const onPageChanging = (evt: any) => {
      const nextPage = typeof evt?.pageNumber === "number" ? evt.pageNumber : boundApp?.page;
      persistPageState(nextPage, boundApp?.pagesCount);
    };

    const onPagesLoaded = (evt: any) => {
      const count = typeof evt?.pagesCount === "number" ? evt.pagesCount : boundApp?.pagesCount;
      persistPageState(boundApp?.page, count);
    };

    const bindToApp = (app: PdfJsAppLike) => {
      if (disposed || !app?.eventBus) {
        return false;
      }
      boundApp = app;
      app.eventBus.on("pagechanging", onPageChanging);
      app.eventBus.on("pagesloaded", onPagesLoaded);
      if (app.page) {
        persistPageState(app.page, app.pagesCount);
      }
      return true;
    };

    const timer = window.setInterval(() => {
      pollAttempts += 1;
      try {
        const app = (iframeRef.current?.contentWindow as any)?.PDFViewerApplication as PdfJsAppLike | undefined;
        if (app && bindToApp(app)) {
          window.clearInterval(timer);
          return;
        }
      } catch {
        // Ignore transient access error while frame settles.
      }
      if (pollAttempts > 30) {
        window.clearInterval(timer);
      }
    }, 100);

    cleanupRef.current = () => {
      disposed = true;
      window.clearInterval(timer);
      if (boundApp?.eventBus) {
        boundApp.eventBus.off("pagechanging", onPageChanging);
        boundApp.eventBus.off("pagesloaded", onPagesLoaded);
      }
    };
  }, [applyWarmTintToIframe, prefs.warmPaper, viewerState?.file]);

  const onClose = useCallback(() => {
    cleanupRef.current?.();
    cleanupRef.current = null;
    dispatch(closePdfViewer());
  }, [dispatch]);

  const progressLabel = useMemo(() => {
    if (!pageInfo || pageInfo.page < 1) {
      return null;
    }
    if (pageInfo.totalPages > 0) {
      const pct = Math.round((pageInfo.page / pageInfo.totalPages) * 100);
      return `${t("application:fileManager.pdfPageShort", { page: pageInfo.page, total: pageInfo.totalPages })} (${pct}%)`;
    }
    return t("application:fileManager.pdfPageOnly", { page: pageInfo.page });
  }, [pageInfo, t]);

  const toggleOfflineCache = useCallback(async () => {
    if (!viewerState?.file || !entityUrlRef.current || offlineBusy) return;
    setOfflineBusy(true);
    try {
      if (offlineCached) {
        await removeOfflineDocument(viewerState.file.id);
        setOfflineCached(false);
      } else {
        await saveDocumentFromUrlForOffline(viewerState.file, "pdf", entityUrlRef.current);
        setOfflineCached(true);
      }
    } catch {
      // Non-fatal in unsupported contexts.
    } finally {
      setOfflineBusy(false);
    }
  }, [offlineBusy, offlineCached, viewerState?.file]);

  const jumpToPdfAnchor = useCallback((anchor: ReadingAnnotationAnchor) => {
    if (!anchor.page || anchor.page < 1) return;
    try {
      const app = (iframeRef.current?.contentWindow as any)?.PDFViewerApplication as PdfJsAppLike | undefined;
      if (app) {
        app.page = anchor.page;
      }
    } catch {
      // Ignore if iframe is still initializing.
    }
  }, []);

  const getPdfSelectedQuote = useCallback(() => {
    try {
      return iframeRef.current?.contentWindow?.getSelection?.()?.toString() ?? "";
    } catch {
      return "";
    }
  }, []);

  return (
    <ViewerDialog
      file={viewerState?.file}
      loading={loading}
      fullScreenToggle
      immersiveMobile
      actions={
        <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
          {progressLabel && (
            <Chip
              size="small"
              variant="outlined"
              label={progressLabel}
              sx={{ fontVariantNumeric: "tabular-nums" }}
            />
          )}
          <Tooltip title={t("application:fileManager.readerOutline")}>
            <span>
              <Button
                size="small"
                variant="outlined"
                disabled={!src || loading}
                startIcon={<TextBulletListSquareEdit fontSize="small" />}
                onClick={toggleOutlineSidebar}
                sx={{ minWidth: 0, textTransform: "none" }}
              >
                {t("application:fileManager.readerOutline")}
              </Button>
            </span>
          </Tooltip>
          {theme.palette.mode === "light" && (
            <Tooltip title={t("application:fileManager.pdfWarmPaper")}>
              <Button
                size="small"
                variant={prefs.warmPaper ? "contained" : "outlined"}
                disableElevation
                startIcon={<Book fontSize="small" />}
                onClick={toggleWarmPaper}
                sx={{ minWidth: 0, textTransform: "none" }}
              >
                {t("application:fileManager.readerThemePaper")}
              </Button>
            </Tooltip>
          )}
          <Button
            size="small"
            variant={annotationsOpen ? "contained" : "outlined"}
            disableElevation
            onClick={() => setAnnotationsOpen((v) => !v)}
            sx={{ minWidth: 0, textTransform: "none" }}
          >
            {t("reading.notesButton", { defaultValue: "Notes" })}
            {annotationCount > 0 ? ` (${annotationCount})` : ""}
          </Button>
          {aiEnabled && viewerState?.file && (
            <Button
              size="small"
              variant="outlined"
              startIcon={<Sparkle fontSize="small" />}
              onClick={() => setAiOpen(true)}
              sx={{ minWidth: 0, textTransform: "none" }}
            >
              {t("application:aiAssistant.actionShort", { defaultValue: "AI" })}
            </Button>
          )}
          {isOfflineCacheSupported() && src && (
            <Button
              size="small"
              variant={offlineCached ? "contained" : "outlined"}
              color={offlineCached ? "success" : "inherit"}
              disableElevation
              disabled={offlineBusy}
              onClick={toggleOfflineCache}
              sx={{ minWidth: 0, textTransform: "none" }}
            >
              {offlineCached
                ? t("reading.offlineSaved", { defaultValue: "Offline ✓" })
                : t("reading.saveOffline", { defaultValue: "Offline" })}
            </Button>
          )}
        </Stack>
      }
      dialogProps={{
        open: !!(viewerState && viewerState.open),
        onClose: onClose,
        fullWidth: true,
        maxWidth: "lg",
      }}
    >
      {(!src || loading) && <ViewerLoading />}
      {src && (
        <Box
          ref={iframeRef}
          onLoad={handleIframeLoad}
          src={src}
          sx={{
            width: "100%",
            height: loading ? 0 : "100%",
            border: "none",
            flexGrow: loading ? 0 : 1,
            minHeight: loading ? 0 : "calc(100vh - 180px)",
            bgcolor: tokens.canvas,
          }}
          component={"iframe"}
        />
      )}
      <ReadingAnnotationsDrawer
        open={annotationsOpen}
        onClose={() => setAnnotationsOpen(false)}
        file={viewerState?.file}
        kind="pdf"
        getCurrentAnchor={() => ({
          page: pageInfo?.page ?? 1,
        })}
        getSelectedQuote={getPdfSelectedQuote}
        onJumpToAnchor={jumpToPdfAnchor}
        onCountChange={setAnnotationCount}
      />
      {aiEnabled && <DocumentAIDialog open={aiOpen} onClose={() => setAiOpen(false)} file={viewerState?.file} />}
    </ViewerDialog>
  );
};

export default PdfViewer;
