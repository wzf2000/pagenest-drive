import {
  Box,
  Button,
  Chip,
  Divider,
  LinearProgress,
  Popover,
  Stack,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  Typography,
} from "@mui/material";
import React, { Suspense, useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { getFileEntityUrl } from "../../../api/api.ts";
import { useIntelligenceEnabled } from "../../../api/extIntelligence.ts";
import { closeEpubViewer } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import SessionManager, { UserSettings } from "../../../session";
import { getFileLinkedUri } from "../../../util";
import Sparkle from "../../Icons/Sparkle.tsx";
import TextEditStyle from "../../Icons/TextEditStyle.tsx";
import DocumentAIDialog from "../DocumentAIDialog.tsx";
import ViewerDialog, { ViewerLoading } from "../ViewerDialog.tsx";
import { readReadingProgress, writeReadingProgress } from "../readingProgress.ts";
import {
  ensureReadingSyncOnlineListener,
  hydrateReadingProgress,
  scheduleReadingProgressSync,
} from "../readingSync.ts";
import {
  isDocumentCachedOffline,
  isOfflineCacheSupported,
  isVaultPath,
  loadOfflineDocumentBlob,
  removeOfflineDocument,
  saveDocumentFromUrlForOffline,
} from "../offlineReadingCache.ts";
import ReadingAnnotationsDrawer from "../ReadingAnnotationsDrawer.tsx";
import type { EpubFontFamily, EpubProgressInfo, EpubThemePreset } from "./Epub.tsx";

const Epub = React.lazy(() => import("./Epub.tsx"));

interface EpubReaderPrefs {
  themePreset: EpubThemePreset;
  fontFamily: EpubFontFamily;
  fontSizePct: number;
}

const DEFAULT_EPUB_PREFS: EpubReaderPrefs = {
  themePreset: "auto",
  fontFamily: "serif",
  fontSizePct: 100,
};

const readEpubPrefs = (): EpubReaderPrefs => {
  const saved = SessionManager.get(UserSettings.EpubReaderPrefs) as Partial<EpubReaderPrefs> | null;
  if (!saved || typeof saved !== "object") {
    return DEFAULT_EPUB_PREFS;
  }
  return {
    themePreset: saved.themePreset ?? DEFAULT_EPUB_PREFS.themePreset,
    fontFamily: saved.fontFamily ?? DEFAULT_EPUB_PREFS.fontFamily,
    fontSizePct:
      typeof saved.fontSizePct === "number" && saved.fontSizePct >= 85 && saved.fontSizePct <= 150
        ? saved.fontSizePct
        : DEFAULT_EPUB_PREFS.fontSizePct,
  };
};

const EpubViewer = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const viewerState = useAppSelector((state) => state.globalState.epubViewer);

  const [loading, setLoading] = useState(false);
  const [src, setSrc] = useState("");
  const [currentLocation, setLocation] = useState<string | null>(null);
  const [progressInfo, setProgressInfo] = useState<EpubProgressInfo>({ percent: 0 });
  const [prefs, setPrefs] = useState<EpubReaderPrefs>(readEpubPrefs);
  const [prefAnchorEl, setPrefAnchorEl] = useState<HTMLElement | null>(null);
  const [annotationsOpen, setAnnotationsOpen] = useState(false);
  const [annotationCount, setAnnotationCount] = useState(0);
  const aiEnabled = useIntelligenceEnabled();
  const [aiOpen, setAiOpen] = useState(false);
  const [offlineCached, setOfflineCached] = useState(false);
  const [offlineBusy, setOfflineBusy] = useState(false);
  const blobUrlRef = useRef<string | null>(null);

  useEffect(() => {
    ensureReadingSyncOnlineListener();
  }, []);

  useEffect(() => {
    setOfflineCached(isDocumentCachedOffline(viewerState?.file?.id));
  }, [viewerState?.file?.id]);

  const updatePrefs = useCallback((patch: Partial<EpubReaderPrefs>) => {
    setPrefs((prev) => {
      const next = { ...prev, ...patch };
      SessionManager.set(UserSettings.EpubReaderPrefs, next);
      return next;
    });
  }, []);

  const locationChanged = useCallback(
    (epubcifi: string) => {
      setLocation(epubcifi);
      if (viewerState?.file) {
        SessionManager.set(`${UserSettings.BookLocationPrefix}_${viewerState.file.id}`, epubcifi);
        const rec = writeReadingProgress(SessionManager, viewerState.file.id, {
          kind: "epub",
          cfi: epubcifi,
          percent: progressInfo.percent,
          chapterTitle: progressInfo.chapterTitle,
        });
        scheduleReadingProgressSync(viewerState.file, rec);
      }
    },
    [viewerState?.file, progressInfo.percent, progressInfo.chapterTitle],
  );

  const onProgressChange = useCallback(
    (info: EpubProgressInfo) => {
      setProgressInfo(info);
      if (viewerState?.file) {
        const rec = writeReadingProgress(SessionManager, viewerState.file.id, {
          kind: "epub",
          cfi: currentLocation ?? undefined,
          percent: info.percent,
          chapterTitle: info.chapterTitle,
        });
        scheduleReadingProgressSync(viewerState.file, rec);
      }
    },
    [viewerState?.file, currentLocation],
  );

  useEffect(() => {
    if (!viewerState || !viewerState.open) {
      setLocation(null);
      setProgressInfo({ percent: 0 });
      setPrefAnchorEl(null);
      return;
    }

    let cancelled = false;
    setSrc("");
    setLoading(true);
    const localProgress = readReadingProgress(SessionManager, viewerState.file.id);

    const applyProgressAndSrc = (unified: typeof localProgress, targetUrl: string) => {
      setSrc(targetUrl);
      const legacy = SessionManager.get(`${UserSettings.BookLocationPrefix}_${viewerState.file.id}`);
      if (unified?.cfi) {
        setLocation(unified.cfi);
      } else if (legacy) {
        setLocation(legacy);
      }
      if (unified) {
        setProgressInfo({
          percent: unified.percent,
          chapterTitle: unified.chapterTitle,
        });
      }
    };

    const offlineFirst = typeof navigator !== "undefined" && navigator.onLine === false;
    if (offlineFirst) {
      void loadOfflineDocumentBlob(viewerState.file.id)
        .then((cachedBlob) => {
          if (cancelled) return;
          if (!cachedBlob) {
            onClose();
            return;
          }
          if (blobUrlRef.current) URL.revokeObjectURL(blobUrlRef.current);
          blobUrlRef.current = URL.createObjectURL(cachedBlob);
          applyProgressAndSrc(localProgress, blobUrlRef.current);
        })
        .finally(() => {
          if (!cancelled) setLoading(false);
        });
      return () => {
        cancelled = true;
        if (blobUrlRef.current) {
          URL.revokeObjectURL(blobUrlRef.current);
          blobUrlRef.current = null;
        }
      };
    }

    Promise.all([
      hydrateReadingProgress(viewerState.file, "epub").catch(() => localProgress),
      dispatch(
        getFileEntityUrl({
          uris: [getFileLinkedUri(viewerState.file)],
          entity: viewerState.version,
        }),
      ).catch(() => null),
    ])
      .then(async ([unified, res]) => {
        if (cancelled) {
          return;
        }
        let targetUrl = res?.urls?.[0]?.url ?? "";
        if (!targetUrl) {
          const cachedBlob = await loadOfflineDocumentBlob(viewerState.file.id);
          if (cachedBlob && !cancelled) {
            if (blobUrlRef.current) URL.revokeObjectURL(blobUrlRef.current);
            blobUrlRef.current = URL.createObjectURL(cachedBlob);
            targetUrl = blobUrlRef.current;
          }
        }
        if (!targetUrl) {
          if (!cancelled) onClose();
          return;
        }
        applyProgressAndSrc(unified, targetUrl);
      })
      .finally(() => {
        if (!cancelled) {
          setLoading(false);
        }
      });

    return () => {
      cancelled = true;
      if (blobUrlRef.current) {
        URL.revokeObjectURL(blobUrlRef.current);
        blobUrlRef.current = null;
      }
    };
  }, [viewerState]);

  const onClose = useCallback(() => {
    setPrefAnchorEl(null);
    dispatch(closeEpubViewer());
  }, [dispatch]);

  const toggleOfflineCache = useCallback(async () => {
    if (!viewerState?.file || !src || offlineBusy) return;
    setOfflineBusy(true);
    try {
      if (offlineCached) {
        await removeOfflineDocument(viewerState.file.id);
        setOfflineCached(false);
      } else {
        await saveDocumentFromUrlForOffline(viewerState.file, "epub", src);
        setOfflineCached(true);
      }
    } catch {
      // Non-fatal in unsupported contexts.
    } finally {
      setOfflineBusy(false);
    }
  }, [offlineBusy, offlineCached, src, viewerState?.file]);

  return (
    <>
      <ViewerDialog
        file={viewerState?.file}
        loading={loading}
        immersiveMobile
        actions={
          <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
            <Chip
              size="small"
              variant="outlined"
              label={
                progressInfo.chapterTitle
                  ? `${progressInfo.chapterTitle} · ${progressInfo.percent}%`
                  : `${progressInfo.percent}%`
              }
              sx={{
                maxWidth: { xs: 140, sm: 260 },
                fontVariantNumeric: "tabular-nums",
              }}
            />
            <Tooltip title={t("application:fileManager.readerPreferences")}>
              <Button
                size="small"
                variant="outlined"
                startIcon={<TextEditStyle fontSize="small" />}
                onClick={(e) => setPrefAnchorEl(e.currentTarget)}
                sx={{ minWidth: 0, textTransform: "none" }}
              >
                Aa
              </Button>
            </Tooltip>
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
          fullScreen: true,
          maxWidth: "lg",
        }}
      >
        <LinearProgress
          variant="determinate"
          value={progressInfo.percent}
          sx={{ height: 2, flexShrink: 0 }}
        />
        <Popover
          open={Boolean(prefAnchorEl)}
          anchorEl={prefAnchorEl}
          onClose={() => setPrefAnchorEl(null)}
          anchorOrigin={{ vertical: "bottom", horizontal: "left" }}
        >
          <Stack spacing={1.5} sx={{ p: 2, width: 280 }}>
            <Box>
              <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.75 }}>
                {t("application:fileManager.readerTheme")}
              </Typography>
              <ToggleButtonGroup
                size="small"
                fullWidth
                exclusive
                value={prefs.themePreset}
                onChange={(_e, val) => val && updatePrefs({ themePreset: val })}
              >
                <ToggleButton value="auto">{t("application:fileManager.readerThemeAuto")}</ToggleButton>
                <ToggleButton value="paper">{t("application:fileManager.readerThemePaper")}</ToggleButton>
                <ToggleButton value="sepia">{t("application:fileManager.readerThemeSepia")}</ToggleButton>
                <ToggleButton value="slate">{t("application:fileManager.readerThemeSlate")}</ToggleButton>
              </ToggleButtonGroup>
            </Box>
            <Divider />
            <Box>
              <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.75 }}>
                {t("application:fileManager.readerFont")}
              </Typography>
              <ToggleButtonGroup
                size="small"
                fullWidth
                exclusive
                value={prefs.fontFamily}
                onChange={(_e, val) => val && updatePrefs({ fontFamily: val })}
              >
                <ToggleButton value="serif">{t("application:fileManager.readerFontSerif")}</ToggleButton>
                <ToggleButton value="sans">{t("application:fileManager.readerFontSans")}</ToggleButton>
              </ToggleButtonGroup>
            </Box>
            <Divider />
            <Stack direction="row" alignItems="center" justifyContent="space-between">
              <Typography variant="caption" color="text.secondary">
                {t("application:fileManager.readerFontSize")}
              </Typography>
              <Stack direction="row" spacing={1} alignItems="center">
                <Button
                  size="small"
                  variant="outlined"
                  disabled={prefs.fontSizePct <= 85}
                  onClick={() => updatePrefs({ fontSizePct: Math.max(85, prefs.fontSizePct - 10) })}
                  sx={{ minWidth: 32, px: 1 }}
                >
                  A-
                </Button>
                <Typography variant="body2" sx={{ fontVariantNumeric: "tabular-nums", minWidth: 42, textAlign: "center" }}>
                  {prefs.fontSizePct}%
                </Typography>
                <Button
                  size="small"
                  variant="outlined"
                  disabled={prefs.fontSizePct >= 150}
                  onClick={() => updatePrefs({ fontSizePct: Math.min(150, prefs.fontSizePct + 10) })}
                  sx={{ minWidth: 32, px: 1 }}
                >
                  A+
                </Button>
              </Stack>
            </Stack>
          </Stack>
        </Popover>
        {!src && <ViewerLoading />}
        {src && (
          <Suspense fallback={<ViewerLoading />}>
            <Box
              sx={{
                width: "100%",
                flexGrow: 1,
                minHeight: "calc(100vh - 140px)",
                position: "relative",
              }}
            >
              <Epub
                loadingView={<ViewerLoading />}
                location={currentLocation}
                locationChanged={locationChanged}
                themePreset={prefs.themePreset}
                fontFamily={prefs.fontFamily}
                fontSizePct={prefs.fontSizePct}
                onProgressChange={onProgressChange}
                epubInitOptions={{
                  openAs: "epub",
                }}
                showToc={true}
                url={src}
              />
            </Box>
          </Suspense>
        )}
        <ReadingAnnotationsDrawer
          open={annotationsOpen}
          onClose={() => setAnnotationsOpen(false)}
          file={viewerState?.file}
          kind="epub"
          getCurrentAnchor={() => ({
            cfi: currentLocation ?? undefined,
            chapterTitle: progressInfo.chapterTitle,
          })}
          onJumpToAnchor={(anchor) => {
            if (anchor.cfi) {
              setLocation(anchor.cfi);
            }
          }}
          onCountChange={setAnnotationCount}
        />
        {aiEnabled && <DocumentAIDialog open={aiOpen} onClose={() => setAiOpen(false)} file={viewerState?.file} />}
      </ViewerDialog>
    </>
  );
};

export default EpubViewer;
