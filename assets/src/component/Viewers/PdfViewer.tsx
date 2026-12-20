import { Box, Button, Chip, CircularProgress, Stack, Tooltip, useMediaQuery, useTheme } from "@mui/material";
import i18next from "i18next";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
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
  enqueuePendingAnnotation,
  hydrateReadingProgress,
  scheduleReadingProgressSync,
} from "./readingSync.ts";
import {
  isDocumentCachedOffline,
  isOfflineCacheSupported,
  isVaultPath,
  loadOfflineDocumentBlob,
  removeOfflineDocument,
  saveDocumentFromUrlForOffline,
} from "./offlineReadingCache.ts";
import ReadingAnnotationsDrawer from "./ReadingAnnotationsDrawer.tsx";
import { enqueueSnackbar } from "notistack";
import {
  sendCreateReadingAnnotation,
  type ReadingAnnotationAnchor,
  type ReadingAnnotationDTO,
} from "../../api/extReading.ts";
import HighlightToolbar from "./HighlightToolbar.tsx";
import type { HighlightColor } from "./highlightLogic.ts";
import { computeSplitRatioFromPointer, readSavedSplitRatio, saveSplitRatio } from "./splitReaderLogic.ts";

const SplitReaderCompanion = lazy(() => import("./SplitReaderCompanion.tsx"));
import {
  capturePdfSelection,
  cleanupPdfHighlightArtifacts,
  findAnnotationAtPdfPoint,
  isSameOriginIframe,
  pulsePdfAnnotation,
  renderPdfPageHighlights,
  type PdfSelectionSnapshot,
} from "./pdfHighlightBridge.ts";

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
  const isDesktop = useMediaQuery(theme.breakpoints.up("md"));
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const viewerState = useAppSelector((state) => state.globalState.pdfViewer);

  const [splitOpen, setSplitOpen] = useState(false);
  const [splitRatio, setSplitRatio] = useState<number>(() => readSavedSplitRatio());
  const [draggingSplit, setDraggingSplit] = useState(false);
  const splitContainerRef = useRef<HTMLDivElement | null>(null);
  const latestSplitRatioRef = useRef<number>(splitRatio);

  const startSplitDrag = useCallback((e: React.MouseEvent<HTMLDivElement>) => {
    e.preventDefault();
    e.stopPropagation();
    const container = splitContainerRef.current;
    if (!container) return;
    setDraggingSplit(true);
    document.body.style.userSelect = "none";

    const onMouseMove = (moveEvt: MouseEvent) => {
      const rect = container.getBoundingClientRect();
      const next = computeSplitRatioFromPointer(moveEvt.clientX, rect.left, rect.width);
      latestSplitRatioRef.current = next;
      setSplitRatio(next);
    };

    const onMouseUp = () => {
      window.removeEventListener("mousemove", onMouseMove);
      document.body.style.userSelect = "";
      setDraggingSplit(false);
      saveSplitRatio(latestSplitRatioRef.current);
    };

    window.addEventListener("mousemove", onMouseMove);
    window.addEventListener("mouseup", onMouseUp, { once: true });
  }, []);

  const [loading, setLoading] = useState(false);
  const [src, setSrc] = useState("");
  const [pageInfo, setPageInfo] = useState<{ page: number; totalPages: number } | null>(null);
  const [prefs, setPrefs] = useState<PdfReaderPrefs>(readPdfPrefs);
  const [annotationsOpen, setAnnotationsOpen] = useState(false);
  const [annotationCount, setAnnotationCount] = useState(0);
  const [annotations, setAnnotations] = useState<ReadingAnnotationDTO[]>([]);
  const [externalItemsVersion, setExternalItemsVersion] = useState(0);
  const [focusedAnnotationId, setFocusedAnnotationId] = useState<string | null>(null);
  const [selectionSnap, setSelectionSnap] = useState<PdfSelectionSnapshot | null>(null);
  const [highlightBusy, setHighlightBusy] = useState(false);
  const [drawerPrefill, setDrawerPrefill] = useState<{
    seq: number;
    quote: string;
    color?: HighlightColor;
    anchor?: ReadingAnnotationAnchor;
    type?: "highlight" | "note";
  } | null>(null);
  const annotationsRef = useRef<ReadingAnnotationDTO[]>([]);
  annotationsRef.current = annotations;
  const aiEnabled = useIntelligenceEnabled();
  const [aiOpen, setAiOpen] = useState(false);
  const [offlineCached, setOfflineCached] = useState(false);
  const [offlineBusy, setOfflineBusy] = useState(false);
  const entityUrlRef = useRef<string>("");
  const blobUrlRef = useRef<string | null>(null);
  const iframeCleanupRef = useRef<(() => void) | null>(null);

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
    iframeCleanupRef.current?.();
    iframeCleanupRef.current = null;
    setSelectionSnap(null);
    setFocusedAnnotationId(null);
    setAnnotations([]);
    setPageInfo(null);

    if (!viewerState || !viewerState.open) {
      setLoading(false);
      setSplitOpen(false);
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

    const offlineFirst = typeof navigator !== "undefined" && navigator.onLine === false;
    if (offlineFirst) {
      void loadOfflineDocumentBlob(viewerState.file.id).then((cachedBlob) => {
        if (cancelled) return;
        if (cachedBlob) {
          if (blobUrlRef.current) URL.revokeObjectURL(blobUrlRef.current);
          const objUrl = URL.createObjectURL(cachedBlob);
          blobUrlRef.current = objUrl;
          entityUrlRef.current = objUrl;
          openWithUrl(objUrl, saved?.page);
        } else {
          setLoading(false);
          onClose();
        }
      });
      return () => {
        cancelled = true;
        cleanupRef.current?.();
        cleanupRef.current = null;
        iframeCleanupRef.current?.();
        iframeCleanupRef.current = null;
        setSelectionSnap(null);
        if (blobUrlRef.current) {
          URL.revokeObjectURL(blobUrlRef.current);
          blobUrlRef.current = null;
        }
      };
    }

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
      iframeCleanupRef.current?.();
      iframeCleanupRef.current = null;
      setSelectionSnap(null);
      if (blobUrlRef.current) {
        URL.revokeObjectURL(blobUrlRef.current);
        blobUrlRef.current = null;
      }
    };
  }, [viewerState, theme.palette.mode]);

  // Keep inline highlight overlay in sync whenever annotations change.
  useEffect(() => {
    const iframe = iframeRef.current;
    if (!iframe || loading || !isSameOriginIframe(iframe)) {
      return;
    }
    const doc = iframe.contentDocument;
    if (doc) {
      renderPdfPageHighlights(doc, annotations);
    }
  }, [annotations, loading, theme.palette.mode]);

  const handleIframeLoad = useCallback(() => {
    setLoading(false);
    applyWarmTintToIframe(prefs.warmPaper);

    cleanupRef.current?.();
    cleanupRef.current = null;
    iframeCleanupRef.current?.();
    iframeCleanupRef.current = null;

    if (!viewerState?.file) {
      return;
    }

    const fileId = viewerState.file.id;
    let disposed = false;
    let pollAttempts = 0;
    let boundApp: PdfJsAppLike | null = null;
    const iframe = iframeRef.current;
    const sameOrigin = isSameOriginIframe(iframe);
    const iframeDoc = sameOrigin ? iframe?.contentDocument : null;
    const iframeWin = sameOrigin ? iframe?.contentWindow : null;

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

    const refreshHighlights = () => {
      if (disposed || !iframeDoc) return;
      renderPdfPageHighlights(iframeDoc, annotationsRef.current);
    };

    const onPageChanging = (evt: any) => {
      const nextPage = typeof evt?.pageNumber === "number" ? evt.pageNumber : boundApp?.page;
      persistPageState(nextPage, boundApp?.pagesCount);
      setSelectionSnap(null);
    };

    const onPagesLoaded = (evt: any) => {
      const count = typeof evt?.pagesCount === "number" ? evt.pagesCount : boundApp?.pagesCount;
      persistPageState(boundApp?.page, count);
      window.setTimeout(refreshHighlights, 80);
    };

    const onPageRendered = () => {
      window.requestAnimationFrame(refreshHighlights);
    };

    const onScaleChanging = () => {
      setSelectionSnap(null);
      window.setTimeout(refreshHighlights, 60);
    };

    const bindToApp = (app: PdfJsAppLike) => {
      if (disposed || !app?.eventBus) {
        return false;
      }
      boundApp = app;
      app.eventBus.on("pagechanging", onPageChanging);
      app.eventBus.on("pagesloaded", onPagesLoaded);
      app.eventBus.on("pagerendered", onPageRendered);
      app.eventBus.on("textlayerrendered", onPageRendered);
      app.eventBus.on("scalechanging", onScaleChanging);
      if (app.page) {
        persistPageState(app.page, app.pagesCount);
      }
      refreshHighlights();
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

    if (iframe && iframeDoc && iframeWin) {
      let selTimer = 0;
      const updateSelection = () => {
        if (disposed) return;
        const snap = capturePdfSelection(iframe);
        setSelectionSnap(snap);
      };
      const scheduleSelection = () => {
        window.clearTimeout(selTimer);
        selTimer = window.setTimeout(updateSelection, 45);
      };
      const handleIframeClick = (e: MouseEvent) => {
        if (disposed) return;
        const selected = iframeWin.getSelection?.()?.toString().trim();
        if (selected) return;
        const annId = findAnnotationAtPdfPoint(iframeDoc, e.clientX, e.clientY);
        if (annId) {
          setFocusedAnnotationId(annId);
          setAnnotationsOpen(true);
        } else {
          setSelectionSnap(null);
        }
      };
      const handleIframeScroll = () => {
        setSelectionSnap(null);
      };
      const handleIframeKeyDown = (e: KeyboardEvent) => {
        if (e.key === "Escape") {
          setSelectionSnap(null);
        }
      };
      iframeDoc.addEventListener("mouseup", scheduleSelection);
      iframeDoc.addEventListener("keyup", scheduleSelection);
      iframeDoc.addEventListener("click", handleIframeClick);
      iframeDoc.addEventListener("keydown", handleIframeKeyDown);
      const viewerContainer = iframeDoc.getElementById("viewerContainer");
      viewerContainer?.addEventListener("scroll", handleIframeScroll, { passive: true });
      iframeCleanupRef.current = () => {
        window.clearTimeout(selTimer);
        iframeDoc.removeEventListener("mouseup", scheduleSelection);
        iframeDoc.removeEventListener("keyup", scheduleSelection);
        iframeDoc.removeEventListener("click", handleIframeClick);
        iframeDoc.removeEventListener("keydown", handleIframeKeyDown);
        viewerContainer?.removeEventListener("scroll", handleIframeScroll);
        cleanupPdfHighlightArtifacts(iframeDoc);
      };
    }

    cleanupRef.current = () => {
      disposed = true;
      window.clearInterval(timer);
      if (boundApp?.eventBus) {
        boundApp.eventBus.off("pagechanging", onPageChanging);
        boundApp.eventBus.off("pagesloaded", onPagesLoaded);
        boundApp.eventBus.off("pagerendered", onPageRendered);
        boundApp.eventBus.off("textlayerrendered", onPageRendered);
        boundApp.eventBus.off("scalechanging", onScaleChanging);
      }
      iframeCleanupRef.current?.();
      iframeCleanupRef.current = null;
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

  const jumpToPdfAnchor = useCallback((anchor: ReadingAnnotationAnchor, annotationId?: string) => {
    try {
      const iframe = iframeRef.current;
      const app = (iframe?.contentWindow as any)?.PDFViewerApplication as PdfJsAppLike | undefined;
      if (app && anchor.page && anchor.page >= 1) {
        app.page = anchor.page;
      }
      if (annotationId && iframe && isSameOriginIframe(iframe) && iframe.contentDocument) {
        const doc = iframe.contentDocument;
        window.setTimeout(() => {
          renderPdfPageHighlights(doc, annotationsRef.current);
          pulsePdfAnnotation(doc, annotationId);
        }, 220);
      }
    } catch {
      // Ignore if iframe is still initializing.
    }
  }, []);

  const handleQuickHighlight = useCallback(
    async (color: HighlightColor) => {
      if (!selectionSnap || !viewerState?.file || highlightBusy) return;
      if (!SessionManager.currentLoginOrNull()) {
        enqueueSnackbar({
          message: t("reading.loginRequired", {
            defaultValue: "Sign in to sync reading progress, bookmarks, and highlights across devices.",
          }),
          variant: "info",
        });
        return;
      }
      setHighlightBusy(true);
      const payload = {
        file_id: viewerState.file.id,
        file_name: viewerState.file.name,
        file_uri: viewerState.file.path,
        kind: "pdf" as const,
        type: "highlight" as const,
        color,
        quote: selectionSnap.quote,
        anchor: {
          page: selectionSnap.page,
          rects: selectionSnap.rects,
          prefix: selectionSnap.prefix,
          suffix: selectionSnap.suffix,
        },
      };
      const queueLocally = () => {
        const queued = enqueuePendingAnnotation(payload);
        const localDto: ReadingAnnotationDTO = {
          id: queued.localId,
          ...payload,
          createdAt: queued.queuedAt,
          updatedAt: queued.queuedAt,
        };
        setAnnotations((prev) => {
          const next = [...prev, localDto];
          setAnnotationCount(next.length);
          return next;
        });
        iframeRef.current?.contentWindow?.getSelection?.()?.removeAllRanges?.();
        setSelectionSnap(null);
        enqueueSnackbar({
          message: t("reading.annotationQueuedOffline", {
            defaultValue: "Saved offline — will sync automatically when back online.",
          }),
          variant: "info",
        });
      };
      try {
        if (typeof navigator !== "undefined" && navigator.onLine === false) {
          queueLocally();
          return;
        }
        const created = await dispatch(sendCreateReadingAnnotation(payload));
        setAnnotations((prev) => {
          const next = [...prev, created];
          setAnnotationCount(next.length);
          return next;
        });
        setExternalItemsVersion((v) => v + 1);
        iframeRef.current?.contentWindow?.getSelection?.()?.removeAllRanges?.();
        setSelectionSnap(null);
        enqueueSnackbar({
          message: t("application:highlight.savedToast", { defaultValue: "Highlight saved" }),
          variant: "success",
        });
      } catch {
        if (typeof navigator !== "undefined" && navigator.onLine === false) {
          queueLocally();
        }
      } finally {
        setHighlightBusy(false);
      }
    },
    [dispatch, highlightBusy, selectionSnap, t, viewerState?.file],
  );

  const handleHighlightWithNote = useCallback(
    (color: HighlightColor) => {
      if (!selectionSnap) return;
      setDrawerPrefill({
        seq: Date.now(),
        quote: selectionSnap.quote,
        color,
        type: "highlight",
        anchor: {
          page: selectionSnap.page,
          rects: selectionSnap.rects,
          prefix: selectionSnap.prefix,
          suffix: selectionSnap.suffix,
        },
      });
      setAnnotationsOpen(true);
      setSelectionSnap(null);
    },
    [selectionSnap],
  );

  const handleCopyQuote = useCallback(() => {
    if (!selectionSnap?.quote) return;
    void navigator.clipboard?.writeText(selectionSnap.quote).then(() => {
      enqueueSnackbar({
        message: t("application:highlight.copiedToast", { defaultValue: "Quote copied" }),
        variant: "success",
      });
    });
    setSelectionSnap(null);
  }, [selectionSnap, t]);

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
          {isDesktop && viewerState?.file && (
            <Tooltip title={t("application:splitReader.toggleTooltip", { defaultValue: "Side-by-side split reader" })}>
              <Button
                size="small"
                variant={splitOpen ? "contained" : "outlined"}
                disableElevation
                onClick={() => setSplitOpen((v) => !v)}
                sx={{ minWidth: 0, textTransform: "none" }}
              >
                {t("application:splitReader.toggleButton", { defaultValue: "Split View" })}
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
          {isOfflineCacheSupported() && src && !isVaultPath(viewerState?.file?.path) && (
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
        maxWidth: splitOpen && isDesktop ? false : "lg",
        PaperProps:
          splitOpen && isDesktop
            ? {
                sx: {
                  width: "calc(100vw - 24px)",
                  maxWidth: "1680px",
                  height: "calc(100vh - 24px)",
                  maxHeight: "calc(100vh - 24px)",
                },
              }
            : undefined,
      }}
    >
      {(!src || loading) && <ViewerLoading />}
      {src && (
        <Box
          ref={splitContainerRef}
          sx={{
            display: "flex",
            width: "100%",
            height: loading ? 0 : "100%",
            flexGrow: loading ? 0 : 1,
            minHeight: loading ? 0 : "calc(100vh - 180px)",
            overflow: "hidden",
            position: "relative",
          }}
        >
          <Box
            sx={{
              width: splitOpen && isDesktop ? `${splitRatio * 100}%` : "100%",
              flexShrink: splitOpen && isDesktop ? 0 : 1,
              flexGrow: splitOpen && isDesktop ? 0 : 1,
              minWidth: 0,
              display: "flex",
              flexDirection: "column",
            }}
          >
            <Box
              ref={iframeRef}
              onLoad={handleIframeLoad}
              src={src}
              sx={{
                width: "100%",
                height: "100%",
                border: "none",
                flexGrow: 1,
                minHeight: loading ? 0 : "calc(100vh - 180px)",
                bgcolor: tokens.canvas,
              }}
              component={"iframe"}
            />
          </Box>
          {splitOpen && isDesktop && viewerState?.file && (
            <>
              <Box
                role="separator"
                aria-orientation="vertical"
                aria-label="Resize split reader"
                onMouseDown={startSplitDrag}
                sx={{
                  width: 6,
                  flexShrink: 0,
                  cursor: "col-resize",
                  bgcolor: draggingSplit ? "primary.main" : tokens.border,
                  transition: draggingSplit ? "none" : "background-color 140ms ease",
                  "&:hover": {
                    bgcolor: "primary.main",
                  },
                }}
              />
              <Box sx={{ flexGrow: 1, minWidth: 0, height: "100%", display: "flex", flexDirection: "column" }}>
                <Suspense
                  fallback={
                    <Box sx={{ flex: 1, display: "flex", alignItems: "center", justifyContent: "center" }}>
                      <CircularProgress size={24} />
                    </Box>
                  }
                >
                  <SplitReaderCompanion
                    sourceFile={viewerState.file}
                    sourceIsMarkdown={false}
                    onClose={() => setSplitOpen(false)}
                  />
                </Suspense>
              </Box>
            </>
          )}
          {draggingSplit && (
            <Box sx={{ position: "fixed", inset: 0, zIndex: 1600, cursor: "col-resize" }} />
          )}
        </Box>
      )}
      <HighlightToolbar
        open={Boolean(selectionSnap && !loading)}
        selectionRect={selectionSnap?.viewportRect ?? null}
        busy={highlightBusy}
        onHighlight={(color) => void handleQuickHighlight(color)}
        onHighlightWithNote={handleHighlightWithNote}
        onCopyQuote={handleCopyQuote}
      />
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
        onAnnotationsChange={setAnnotations}
        externalItemsVersion={externalItemsVersion}
        focusedAnnotationId={focusedAnnotationId}
        prefill={drawerPrefill}
      />
      {aiEnabled && <DocumentAIDialog open={aiOpen} onClose={() => setAiOpen(false)} file={viewerState?.file} />}
    </ViewerDialog>
  );
};

export default PdfViewer;
