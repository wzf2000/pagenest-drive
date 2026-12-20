import { LoadingButton } from "@mui/lab";
import {
  alpha,
  Box,
  Button,
  ButtonGroup,
  Chip,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  LinearProgress,
  List,
  ListItemButton,
  ListItemText,
  Menu,
  Paper,
  Popover,
  Stack,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import React, { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { getFileInfo } from "../../../api/api.ts";
import { DocMatchDTO, sendResolveDocumentLink } from "../../../api/extDocs.ts";
import { useIntelligenceEnabled } from "../../../api/extIntelligence.ts";
import { closeMarkdownViewer, setMarkdownViewer } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { getEntityContent } from "../../../redux/thunks/file.ts";
import { saveMarkdown } from "../../../redux/thunks/viewer.ts";
import SessionManager, { UserSettings } from "../../../session";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { getFileLinkedUri } from "../../../util";
import { SquareMenuItem } from "../../FileManager/ContextMenu/ContextMenu.tsx";
import useActionDisplayOpt, { canUpdate } from "../../FileManager/ContextMenu/useActionDisplayOpt.ts";
import CaretDown from "../../Icons/CaretDown.tsx";
import Sparkle from "../../Icons/Sparkle.tsx";
import TextBulletListSquareEdit from "../../Icons/TextBulletListSquareEdit.tsx";
import TextEditStyle from "../../Icons/TextEditStyle.tsx";
import DocumentAIDialog from "../DocumentAIDialog.tsx";
import ViewerDialog, { ViewerLoading } from "../ViewerDialog.tsx";
import { estimateReadingStats, extractMarkdownOutline, MarkdownHeadingItem } from "../markdownOutline.ts";
import { parseMarkdownAnchorHref, transformWikilinksForDisplay } from "./markdownLinks.ts";
import { createMarkdownImagePreviewHandler, uploadMarkdownPastedImage } from "./uploadPastedImage.ts";
import { clampScrollRatio, readReadingProgress, writeReadingProgress } from "../readingProgress.ts";
import {
  ensureReadingSyncOnlineListener,
  enqueuePendingAnnotation,
  hydrateReadingProgress,
  scheduleReadingProgressSync,
} from "../readingSync.ts";
import {
  isDocumentCachedOffline,
  isOfflineCacheSupported,
  isVaultPath,
  loadOfflineDocumentText,
  removeOfflineDocument,
  saveDocumentBlobForOffline,
} from "../offlineReadingCache.ts";
import ReadingAnnotationsDrawer from "../ReadingAnnotationsDrawer.tsx";
import {
  sendCreateReadingAnnotation,
  type ReadingAnnotationAnchor,
  type ReadingAnnotationDTO,
} from "../../../api/extReading.ts";
import HighlightToolbar from "../HighlightToolbar.tsx";
import { extractQuoteContext, type HighlightColor, type RectLike } from "../highlightLogic.ts";
import { computeSplitRatioFromPointer, readSavedSplitRatio, saveSplitRatio } from "../splitReaderLogic.ts";
import {
  applyMarkdownHighlights,
  clearMarkdownHighlights,
  findMarkdownAnnotationAtPoint,
  isSelectionInsideSkippableMarkdownNode,
  pulseMarkdownAnnotation,
} from "./markdownHighlighter.ts";

const MarkdownEditor = lazy(() => import("./Editor.tsx"));
const SplitReaderCompanion = lazy(() => import("../SplitReaderCompanion.tsx"));

type MarkdownMode = "read" | "edit";
type MarkdownFont = "serif" | "sans";
type MarkdownSize = "sm" | "md" | "lg";
type MarkdownWidth = "editorial" | "wide";

interface MarkdownReaderPrefs {
  mode: MarkdownMode;
  fontFamily: MarkdownFont;
  fontSize: MarkdownSize;
  width: MarkdownWidth;
  tocOpen: boolean;
}

const DEFAULT_MARKDOWN_PREFS: MarkdownReaderPrefs = {
  mode: "read",
  fontFamily: "serif",
  fontSize: "md",
  width: "editorial",
  tocOpen: true,
};

const readMarkdownPrefs = (): MarkdownReaderPrefs => {
  const saved = SessionManager.get(UserSettings.MarkdownReaderPrefs) as Partial<MarkdownReaderPrefs> | null;
  if (!saved || typeof saved !== "object") {
    return DEFAULT_MARKDOWN_PREFS;
  }
  return {
    mode: saved.mode === "edit" ? "edit" : "read",
    fontFamily: saved.fontFamily === "sans" ? "sans" : "serif",
    fontSize: saved.fontSize === "sm" || saved.fontSize === "lg" ? saved.fontSize : "md",
    width: saved.width === "wide" ? "wide" : "editorial",
    tocOpen: typeof saved.tocOpen === "boolean" ? saved.tocOpen : true,
  };
};

const normalizeHeadingText = (raw: string | null | undefined): string =>
  (raw ?? "").replace(/\s+/g, " ").trim();

const MarkdownViewer = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isCompact = useMediaQuery(theme.breakpoints.down("md"));
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const viewerState = useAppSelector((state) => state.globalState.markdownViewer);

  const displayOpt = useActionDisplayOpt(viewerState?.file ? [viewerState?.file] : []);
  const supportUpdate = canUpdate(displayOpt);
  const [loading, setLoading] = useState(false);
  const [value, setValue] = useState("");
  const [changedValue, setChangedValue] = useState("");
  const [loaded, setLoaded] = useState(false);
  const [saved, setSaved] = useState(true);
  const [anchorEl, setAnchorEl] = useState<null | HTMLElement>(null);
  const [prefAnchorEl, setPrefAnchorEl] = useState<null | HTMLElement>(null);
  const [prefs, setPrefs] = useState<MarkdownReaderPrefs>(readMarkdownPrefs);
  const [scrollPercent, setScrollPercent] = useState(0);
  const [activeHeadingIdx, setActiveHeadingIdx] = useState<number>(0);
  const [annotationsOpen, setAnnotationsOpen] = useState(false);
  const [annotationCount, setAnnotationCount] = useState(0);
  const [annotations, setAnnotations] = useState<ReadingAnnotationDTO[]>([]);
  const [externalItemsVersion, setExternalItemsVersion] = useState(0);
  const [focusedAnnotationId, setFocusedAnnotationId] = useState<string | null>(null);
  const [mdSelection, setMdSelection] = useState<{
    quote: string;
    prefix: string;
    suffix: string;
    viewportRect: RectLike;
  } | null>(null);
  const [highlightBusy, setHighlightBusy] = useState(false);
  const [drawerPrefill, setDrawerPrefill] = useState<{
    seq: number;
    quote: string;
    color?: HighlightColor;
    anchor?: ReadingAnnotationAnchor;
    type?: "highlight" | "note";
  } | null>(null);
  const readerPaperRef = useRef<HTMLDivElement | null>(null);
  const splitContainerRef = useRef<HTMLDivElement | null>(null);
  const [splitOpen, setSplitOpen] = useState(false);
  const [splitRatio, setSplitRatio] = useState<number>(() => readSavedSplitRatio());
  const [draggingSplit, setDraggingSplit] = useState(false);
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
  const aiEnabled = useIntelligenceEnabled();
  const [aiOpen, setAiOpen] = useState(false);
  const [offlineCached, setOfflineCached] = useState(false);
  const [offlineBusy, setOfflineBusy] = useState(false);
  const [chromeHidden, setChromeHidden] = useState(false);
  const [imageUploading, setImageUploading] = useState(false);
  const [ambiguousLinks, setAmbiguousLinks] = useState<{
    target: string;
    heading?: string;
    matches: DocMatchDTO[];
  } | null>(null);
  const lastScrollTopRef = useRef(0);
  const pasteSeqRef = useRef(0);
  const pendingHeadingRef = useRef<string | undefined>(undefined);

  useEffect(() => {
    ensureReadingSyncOnlineListener();
  }, []);

  useEffect(() => {
    setOfflineCached(isDocumentCachedOffline(viewerState?.file?.id));
  }, [viewerState?.file?.id]);

  const saveFunction = useRef(() => {});
  const articleScrollRef = useRef<HTMLDivElement | null>(null);
  const saveProgressTimerRef = useRef<number | null>(null);
  const latestProgressRef = useRef<{ percent: number; scrollRatio: number; headingText?: string } | null>(null);

  const effectiveMode: MarkdownMode = supportUpdate ? prefs.mode : "read";
  const displayMarkdown = useMemo(() => transformWikilinksForDisplay(changedValue), [changedValue]);
  const outline = useMemo(() => extractMarkdownOutline(changedValue), [changedValue]);
  const stats = useMemo(() => estimateReadingStats(changedValue), [changedValue]);
  const currentDocLinkedUri = viewerState?.file ? getFileLinkedUri(viewerState.file) : "";
  const imagePreviewHandler = useMemo(
    () => (currentDocLinkedUri ? createMarkdownImagePreviewHandler(dispatch, currentDocLinkedUri) : undefined),
    [dispatch, currentDocLinkedUri],
  );

  const updatePrefs = useCallback((patch: Partial<MarkdownReaderPrefs>) => {
    setPrefs((prev) => {
      const next = { ...prev, ...patch };
      SessionManager.set(UserSettings.MarkdownReaderPrefs, next);
      return next;
    });
  }, []);

  const flushReadingProgress = useCallback(() => {
    if (saveProgressTimerRef.current !== null) {
      window.clearTimeout(saveProgressTimerRef.current);
      saveProgressTimerRef.current = null;
    }
    if (viewerState?.file && latestProgressRef.current) {
      const rec = writeReadingProgress(SessionManager, viewerState.file.id, {
        kind: "markdown",
        percent: latestProgressRef.current.percent,
        scrollRatio: latestProgressRef.current.scrollRatio,
        headingText: latestProgressRef.current.headingText,
      });
      scheduleReadingProgressSync(viewerState.file, rec, 200);
    }
  }, [viewerState?.file]);

  const loadContent = useCallback(() => {
    if (!viewerState || !viewerState.open) {
      return;
    }

    setLoaded(false);
    setScrollPercent(0);
    setActiveHeadingIdx(0);
    latestProgressRef.current = null;

    if (typeof navigator !== "undefined" && navigator.onLine === false) {
      void loadOfflineDocumentText(viewerState.file.id).then((cachedText) => {
        if (cachedText !== null) {
          setValue(cachedText);
          setChangedValue(cachedText);
          setLoaded(true);
          return;
        }
        onClose();
      });
      return;
    }

    dispatch(getEntityContent(viewerState.file, viewerState.version))
      .then((res) => {
        const content = new TextDecoder().decode(res);
        setValue(content);
        setChangedValue(content);
        setLoaded(true);
      })
      .catch(async () => {
        const cachedText = await loadOfflineDocumentText(viewerState.file.id);
        if (cachedText !== null) {
          setValue(cachedText);
          setChangedValue(cachedText);
          setLoaded(true);
          return;
        }
        onClose();
      });
  }, [viewerState, dispatch]);

  useEffect(() => {
    if (!viewerState || !viewerState.open) {
      flushReadingProgress();
      setSplitOpen(false);
      return;
    }

    setSaved(true);
    loadContent();

    return () => {
      flushReadingProgress();
    };
  }, [viewerState?.open, viewerState?.file?.id, viewerState?.version]);

  // Restore scroll position once loaded in read mode (merging remote cross-device progress)
  useEffect(() => {
    if (!loaded || !viewerState?.open || !viewerState.file) {
      return;
    }
    let cancelled = false;
    let raf1 = 0;
    let raf2 = 0;
    let timer = 0;

    const applyProgress = (savedProgress: ReturnType<typeof readReadingProgress>) => {
      if (cancelled || !savedProgress) {
        return;
      }
      setScrollPercent(savedProgress.percent);
      if (typeof savedProgress.scrollRatio !== "number" || savedProgress.scrollRatio <= 0) {
        return;
      }
      const ratio = savedProgress.scrollRatio;
      window.clearTimeout(timer);
      timer = window.setTimeout(() => {
        raf1 = window.requestAnimationFrame(() => {
          raf2 = window.requestAnimationFrame(() => {
            const el = articleScrollRef.current;
            if (!el) return;
            const maxScroll = Math.max(0, el.scrollHeight - el.clientHeight);
            if (maxScroll > 0) {
              el.scrollTo({ top: Math.round(ratio * maxScroll), behavior: "auto" });
            }
          });
        });
      }, 120);
    };

    applyProgress(readReadingProgress(SessionManager, viewerState.file.id));
    void hydrateReadingProgress(viewerState.file, "markdown").then((merged) => {
      if (!cancelled && merged) {
        applyProgress(merged);
      }
    });

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
      window.cancelAnimationFrame(raf1);
      window.cancelAnimationFrame(raf2);
    };
  }, [loaded, effectiveMode, viewerState?.open, viewerState?.file?.id]);

  const onClose = useCallback(() => {
    flushReadingProgress();
    setPrefAnchorEl(null);
    dispatch(closeMarkdownViewer());
  }, [dispatch, flushReadingProgress]);

  const openMore = useCallback((e: React.MouseEvent<HTMLElement>) => {
    setAnchorEl(e.currentTarget);
  }, []);

  const onSave = useCallback(
    (saveAs?: boolean) => {
      if (!viewerState?.file) {
        return;
      }

      setLoading(true);
      dispatch(saveMarkdown(changedValue, viewerState.file, viewerState.version, saveAs))
        .then(() => {
          setSaved(true);
        })
        .finally(() => {
          setLoading(false);
        });
    },
    [changedValue, viewerState, dispatch],
  );

  const onChange = useCallback(
    (v: string) => {
      if (effectiveMode === "read") {
        return;
      }
      setChangedValue(v);
      setSaved(false);
    },
    [effectiveMode],
  );

  const scrollToHeadingText = useCallback((headingText?: string) => {
    const container = articleScrollRef.current;
    const raw = (headingText || "").trim().toLowerCase();
    if (!container || !raw) {
      return;
    }
    const normalizedTarget = decodeURIComponent(raw).replace(/^#/, "").replace(/[-_]+/g, " ").trim();
    const headings = Array.from(container.querySelectorAll("h1,h2,h3,h4,h5,h6")) as HTMLElement[];
    const match = headings.find((h) => {
      const txt = (h.textContent || "").trim().toLowerCase();
      const slug = txt.replace(/\s+/g, "-").replace(/[^\p{L}\p{N}-]/gu, "");
      return txt === normalizedTarget || txt.replace(/[-_]+/g, " ") === normalizedTarget || slug === raw;
    });
    if (match) {
      match.scrollIntoView({ behavior: "smooth", block: "start" });
    }
  }, []);

  useEffect(() => {
    if (!loaded || !pendingHeadingRef.current) {
      return;
    }
    const targetHeading = pendingHeadingRef.current;
    pendingHeadingRef.current = undefined;
    const timer = window.setTimeout(() => {
      scrollToHeadingText(targetHeading);
    }, 180);
    return () => window.clearTimeout(timer);
  }, [loaded, scrollToHeadingText]);

  const openDocumentById = useCallback(
    async (fileId: string, heading?: string) => {
      if (!saved && supportUpdate) {
        const proceed = window.confirm(
          t("application:markdown.discardUnsavedAndNavigate", {
            defaultValue: "You have unsaved changes. Leave this document anyway?",
          }),
        );
        if (!proceed) {
          return;
        }
      }
      try {
        const targetFile = await dispatch(getFileInfo({ id: fileId }));
        pendingHeadingRef.current = heading;
        setAmbiguousLinks(null);
        dispatch(
          setMarkdownViewer({
            open: true,
            file: targetFile,
            version: targetFile.primary_entity,
          }),
        );
      } catch {
        enqueueSnackbar({
          message: t("application:markdown.openTargetFailed", {
            defaultValue: "Failed to open linked document",
          }),
          variant: "error",
        });
      }
    },
    [dispatch, saved, supportUpdate, t],
  );

  const handleImageUploadSingle = useCallback(
    async (imageFile: File): Promise<string> => {
      if (!viewerState?.file) {
        throw new Error("Document unavailable");
      }
      setImageUploading(true);
      try {
        pasteSeqRef.current += 1;
        const result = await uploadMarkdownPastedImage(dispatch, imageFile, viewerState.file, pasteSeqRef.current);
        enqueueSnackbar({
          message: t("application:markdown.imageArchived", {
            path: result.relativePath,
            defaultValue: "Image archived to {{path}}",
          }),
          variant: "success",
        });
        return result.relativePath;
      } catch (e) {
        enqueueSnackbar({
          message: t("application:markdown.imageArchiveFailed", {
            msg: e instanceof Error ? e.message : String(e),
            defaultValue: "Image upload failed: {{msg}}",
          }),
          variant: "error",
        });
        throw e;
      } finally {
        setImageUploading(false);
      }
    },
    [dispatch, viewerState?.file, t],
  );

  const handlePasteImageFiles = useCallback(
    (files: File[], insertMarkdown: (snippet: string) => void) => {
      if (!viewerState?.file || !supportUpdate) {
        return;
      }
      void (async () => {
        for (const imageFile of files) {
          try {
            const relPath = await handleImageUploadSingle(imageFile);
            const syntax = `![${viewerState.file.name.replace(/\.[^.]+$/, "") || "image"}](${relPath})\n`;
            insertMarkdown(syntax);
            setSaved(false);
          } catch {
            break;
          }
        }
      })();
    },
    [viewerState?.file, supportUpdate, handleImageUploadSingle],
  );

  const handleReaderClickCapture = useCallback(
    (e: React.MouseEvent<HTMLDivElement>) => {
      if (effectiveMode !== "read" || !viewerState?.file) {
        return;
      }
      const anchor = (e.target as HTMLElement | null)?.closest?.("a[href]") as HTMLAnchorElement | null;
      if (!anchor) {
        return;
      }
      const rawHref = anchor.getAttribute("href");
      if (!rawHref) {
        return;
      }
      const parsed = parseMarkdownAnchorHref(rawHref, getFileLinkedUri(viewerState.file));
      if (parsed.kind === "external") {
        if (rawHref.startsWith("#")) {
          e.preventDefault();
          e.stopPropagation();
          scrollToHeadingText(rawHref.slice(1));
        }
        return;
      }
      e.preventDefault();
      e.stopPropagation();

      if (parsed.kind === "relative_doc") {
        void (async () => {
          try {
            const targetFile = await dispatch(getFileInfo({ uri: parsed.targetUri }, true));
            if (targetFile?.id) {
              await openDocumentById(targetFile.id, parsed.heading);
              return;
            }
          } catch {
            // Fall through to link resolver by stem/basename.
          }
          enqueueSnackbar({
            message: t("application:markdown.linkTargetNotFound", {
              target: rawHref,
              defaultValue: "Linked document \"{{target}}\" was not found",
            }),
            variant: "warning",
          });
        })();
        return;
      }

      if (parsed.kind === "wikilink") {
        void (async () => {
          try {
            const resolved = await dispatch(sendResolveDocumentLink(parsed.target, getFileLinkedUri(viewerState.file)));
            const matches = resolved?.matches ?? [];
            if (matches.length === 1) {
              await openDocumentById(matches[0].file_id, parsed.heading);
              return;
            }
            if (matches.length > 1) {
              setAmbiguousLinks({
                target: parsed.target,
                heading: parsed.heading,
                matches,
              });
              return;
            }
            enqueueSnackbar({
              message: t("application:markdown.wikilinkNotFound", {
                target: parsed.target,
                defaultValue: "No Markdown note matched [[{{target}}]]",
              }),
              variant: "warning",
            });
          } catch {
            enqueueSnackbar({
              message: t("application:markdown.wikilinkNotFound", {
                target: parsed.target,
                defaultValue: "No Markdown note matched [[{{target}}]]",
              }),
              variant: "warning",
            });
          }
        })();
      }
    },
    [effectiveMode, viewerState?.file, dispatch, openDocumentById, scrollToHeadingText, t],
  );

  const onSaveShortcut = useCallback(() => {
    if (!saved && supportUpdate) {
      onSave(false);
    }
  }, [saved, supportUpdate, onSave]);

  useEffect(() => {
    saveFunction.current = () => {
      if (!saved && supportUpdate) {
        onSave(false);
      }
    };
  }, [saved, supportUpdate, onSave]);

  const handleArticleScroll = useCallback(() => {
    const el = articleScrollRef.current;
    if (!el || !viewerState?.file) {
      return;
    }
    const maxScroll = el.scrollHeight - el.clientHeight;
    const rawRatio = maxScroll > 8 ? el.scrollTop / maxScroll : 0;
    const scrollRatio = clampScrollRatio(rawRatio);
    const pct = maxScroll > 8 ? Math.max(0, Math.min(100, Math.round(rawRatio * 100))) : 0;
    setScrollPercent(pct);

    let currentChapter: string | undefined;
    const headingEls = el.querySelectorAll<HTMLElement>("h1, h2, h3, h4, h5, h6");
    const containerTop = el.getBoundingClientRect().top;
    let matchedHeadingIdx = 0;
    for (let i = 0; i < headingEls.length; i++) {
      const rect = headingEls[i].getBoundingClientRect();
      if (rect.top - containerTop <= 110) {
        matchedHeadingIdx = i;
        currentChapter = normalizeHeadingText(headingEls[i].textContent) || currentChapter;
      } else {
        break;
      }
    }
    if (outline.length > 0 && matchedHeadingIdx < outline.length) {
      setActiveHeadingIdx(matchedHeadingIdx);
      currentChapter = outline[matchedHeadingIdx]?.text ?? currentChapter;
    }

    latestProgressRef.current = {
      percent: pct,
      scrollRatio,
      headingText: currentChapter,
    };

    if (isCompact) {
      const delta = el.scrollTop - lastScrollTopRef.current;
      if (el.scrollTop > 80 && delta > 14) {
        setChromeHidden(true);
      } else if (el.scrollTop < 32 || delta < -24) {
        setChromeHidden(false);
      }
      lastScrollTopRef.current = el.scrollTop;
    }

    if (saveProgressTimerRef.current !== null) {
      window.clearTimeout(saveProgressTimerRef.current);
    }
    saveProgressTimerRef.current = window.setTimeout(() => {
      if (viewerState?.file && latestProgressRef.current) {
        const rec = writeReadingProgress(SessionManager, viewerState.file.id, {
          kind: "markdown",
          percent: latestProgressRef.current.percent,
          scrollRatio: latestProgressRef.current.scrollRatio,
          headingText: latestProgressRef.current.headingText,
        });
        scheduleReadingProgressSync(viewerState.file, rec);
      }
    }, 320);
  }, [isCompact, outline, viewerState?.file]);

  const toggleOfflineCache = useCallback(async () => {
    if (!viewerState?.file || !loaded || offlineBusy) return;
    setOfflineBusy(true);
    try {
      if (offlineCached) {
        await removeOfflineDocument(viewerState.file.id);
        setOfflineCached(false);
      } else {
        const blob = new Blob([changedValue], { type: "text/markdown;charset=utf-8" });
        await saveDocumentBlobForOffline(viewerState.file, "markdown", blob);
        setOfflineCached(true);
      }
    } catch {
      // Non-fatal in unsupported contexts.
    } finally {
      setOfflineBusy(false);
    }
  }, [changedValue, loaded, offlineBusy, offlineCached, viewerState?.file]);

  const getCurrentAnchor = useCallback((): ReadingAnnotationAnchor => {
    const cur = latestProgressRef.current;
    return {
      scrollRatio: cur?.scrollRatio ?? 0,
      headingText: cur?.headingText ?? outline[activeHeadingIdx]?.text,
      headingIndex: activeHeadingIdx,
    };
  }, [activeHeadingIdx, outline]);

  const jumpToHeading = useCallback(
    (item: MarkdownHeadingItem, outlineIdx: number) => {
      const container = articleScrollRef.current;
      if (!container) {
        return;
      }
      setActiveHeadingIdx(outlineIdx);
      const headingEls = container.querySelectorAll<HTMLElement>("h1, h2, h3, h4, h5, h6");
      let sameTextCount = 0;
      let targetEl: HTMLElement | null = null;
      for (let i = 0; i < headingEls.length; i++) {
        if (normalizeHeadingText(headingEls[i].textContent) === item.text) {
          if (sameTextCount === item.occurrenceIndex) {
            targetEl = headingEls[i];
            break;
          }
          sameTextCount += 1;
        }
      }
      if (targetEl) {
        const containerTop = container.getBoundingClientRect().top;
        const targetTop = targetEl.getBoundingClientRect().top;
        const offset = Math.max(0, container.scrollTop + (targetTop - containerTop) - 20);
        container.scrollTo({ top: offset, behavior: "smooth" });
      }
    },
    [],
  );

  const jumpToAnnotationAnchor = useCallback(
    (anchor: ReadingAnnotationAnchor, annotationId?: string) => {
      if (annotationId && effectiveMode === "read" && pulseMarkdownAnnotation(readerPaperRef.current, annotationId)) {
        return;
      }
      if (anchor.headingText) {
        const idx = outline.findIndex((o) => o.text === anchor.headingText);
        if (idx >= 0) {
          jumpToHeading(outline[idx], idx);
          return;
        }
      }
      if (typeof anchor.scrollRatio === "number" && articleScrollRef.current) {
        const el = articleScrollRef.current;
        const maxScroll = Math.max(0, el.scrollHeight - el.clientHeight);
        el.scrollTo({ top: Math.round(anchor.scrollRatio * maxScroll), behavior: "smooth" });
      }
    },
    [effectiveMode, jumpToHeading, outline],
  );

  // Clear stale selection toolbar when switching mode or closing/changing file.
  useEffect(() => {
    setMdSelection(null);
    setFocusedAnnotationId(null);
  }, [effectiveMode, viewerState?.file?.id, viewerState?.open]);

  // Render non-invasive inline highlight overlay rects in read mode (never mutates Lexical DOM).
  useEffect(() => {
    if (!loaded || effectiveMode !== "read" || !viewerState?.open) {
      clearMarkdownHighlights(readerPaperRef.current);
      return;
    }
    const root = readerPaperRef.current;
    if (!root) return;
    const render = () => applyMarkdownHighlights(root, annotations);
    const t1 = window.setTimeout(render, 220);
    const t2 = window.setTimeout(render, 650);
    const t3 = window.setTimeout(render, 1200);
    const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(() => window.requestAnimationFrame(render)) : null;
    ro?.observe(root);
    window.addEventListener("resize", render);
    return () => {
      window.clearTimeout(t1);
      window.clearTimeout(t2);
      window.clearTimeout(t3);
      ro?.disconnect();
      window.removeEventListener("resize", render);
      clearMarkdownHighlights(root);
    };
  }, [annotations, annotationsOpen, displayMarkdown, effectiveMode, loaded, prefs.fontFamily, prefs.fontSize, prefs.width, prefs.tocOpen, theme.palette.mode, viewerState?.open]);

  const handleReaderSelectionCheck = useCallback(() => {
    if (effectiveMode !== "read" || !loaded) {
      setMdSelection(null);
      return;
    }
    const root = readerPaperRef.current;
    const sel = window.getSelection?.();
    if (!root || !sel || sel.isCollapsed || sel.rangeCount === 0) {
      setMdSelection(null);
      return;
    }
    const quote = sel.toString().replace(/\s+/g, " ").trim();
    if (!quote) {
      setMdSelection(null);
      return;
    }
    const range = sel.getRangeAt(0);
    if (!root.contains(range.startContainer) || !root.contains(range.endContainer)) {
      setMdSelection(null);
      return;
    }
    if (isSelectionInsideSkippableMarkdownNode(range.startContainer) || isSelectionInsideSkippableMarkdownNode(range.endContainer)) {
      setMdSelection(null);
      return;
    }
    const rect = range.getBoundingClientRect();
    if (rect.width <= 0 && rect.height <= 0) {
      setMdSelection(null);
      return;
    }
    const blockEl =
      (range.startContainer.nodeType === Node.ELEMENT_NODE
        ? (range.startContainer as Element)
        : range.startContainer.parentElement
      )?.closest("p, li, blockquote, h1, h2, h3, h4, h5, h6") ?? root;
    const blockText = (blockEl.textContent ?? "").replace(/\s+/g, " ");
    const idx = blockText.indexOf(quote);
    const ctx = idx >= 0 ? extractQuoteContext(blockText, idx, idx + quote.length) : { prefix: "", suffix: "" };
    setMdSelection({
      quote,
      prefix: ctx.prefix,
      suffix: ctx.suffix,
      viewportRect: { left: rect.left, top: rect.top, width: rect.width, height: rect.height },
    });
  }, [effectiveMode, loaded]);

  const handleReaderHighlightClick = useCallback((e: React.MouseEvent<HTMLDivElement>) => {
    if (effectiveMode !== "read") return;
    const selected = window.getSelection?.()?.toString().trim();
    if (selected) return;
    const annId = findMarkdownAnnotationAtPoint(readerPaperRef.current, e.clientX, e.clientY);
    if (annId) {
      setFocusedAnnotationId(annId);
      setAnnotationsOpen(true);
    }
  }, [effectiveMode]);

  const handleQuickMdHighlight = useCallback(
    async (color: HighlightColor) => {
      if (!mdSelection || !viewerState?.file || highlightBusy) return;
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
      const curAnchor = getCurrentAnchor();
      const payload = {
        file_id: viewerState.file.id,
        file_name: viewerState.file.name,
        file_uri: viewerState.file.path,
        kind: "markdown" as const,
        type: "highlight" as const,
        color,
        quote: mdSelection.quote,
        anchor: {
          ...curAnchor,
          prefix: mdSelection.prefix,
          suffix: mdSelection.suffix,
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
        window.getSelection?.()?.removeAllRanges?.();
        setMdSelection(null);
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
        window.getSelection?.()?.removeAllRanges?.();
        setMdSelection(null);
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
    [dispatch, getCurrentAnchor, highlightBusy, mdSelection, t, viewerState?.file],
  );

  const handleMdHighlightWithNote = useCallback(
    (color: HighlightColor) => {
      if (!mdSelection) return;
      const curAnchor = getCurrentAnchor();
      setDrawerPrefill({
        seq: Date.now(),
        quote: mdSelection.quote,
        color,
        type: "highlight",
        anchor: {
          ...curAnchor,
          prefix: mdSelection.prefix,
          suffix: mdSelection.suffix,
        },
      });
      setAnnotationsOpen(true);
      setMdSelection(null);
    },
    [getCurrentAnchor, mdSelection],
  );

  const handleCopyMdQuote = useCallback(() => {
    if (!mdSelection?.quote) return;
    void navigator.clipboard?.writeText(mdSelection.quote).then(() => {
      enqueueSnackbar({
        message: t("application:highlight.copiedToast", { defaultValue: "Quote copied" }),
        variant: "success",
      });
    });
    setMdSelection(null);
  }, [mdSelection, t]);

  const showTocDrawer = loaded && outline.length > 0 && prefs.tocOpen && !isCompact;

  return (
    <ViewerDialog
      file={viewerState?.file}
      loading={loading}
      readOnly={!supportUpdate || effectiveMode === "read"}
      actions={
        <Stack direction="row" spacing={1} alignItems="center" sx={{ flexWrap: "wrap" }}>
          {supportUpdate && (
            <ToggleButtonGroup
              size="small"
              exclusive
              value={effectiveMode}
              onChange={(_e, val) => val && updatePrefs({ mode: val })}
              sx={{ height: 30 }}
            >
              <ToggleButton value="read" sx={{ px: 1.25, py: 0.25, fontSize: "0.75rem", textTransform: "none" }}>
                {t("fileManager.readerModeRead")}
              </ToggleButton>
              <ToggleButton value="edit" sx={{ px: 1.25, py: 0.25, fontSize: "0.75rem", textTransform: "none" }}>
                {t("fileManager.readerModeEdit")}
              </ToggleButton>
            </ToggleButtonGroup>
          )}
          {outline.length > 0 && (
            <Tooltip title={t("application:fileManager.readerOutline")}>
              <Button
                size="small"
                variant={prefs.tocOpen ? "contained" : "outlined"}
                disableElevation
                startIcon={<TextBulletListSquareEdit fontSize="small" />}
                onClick={() => updatePrefs({ tocOpen: !prefs.tocOpen })}
                sx={{ minWidth: 0, textTransform: "none" }}
              >
                {t("application:fileManager.readerOutline")}
              </Button>
            </Tooltip>
          )}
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
          {loaded && (
            <Chip
              size="small"
              variant="outlined"
              label={`${t("application:fileManager.readingTimeMinutes", { minutes: stats.minutes })} · ${scrollPercent}%`}
              sx={{ fontVariantNumeric: "tabular-nums" }}
            />
          )}
          {!isCompact && viewerState?.file && (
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
          {isOfflineCacheSupported() && loaded && !isVaultPath(viewerState?.file?.path) && (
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
          {imageUploading && (
            <Chip
              size="small"
              color="primary"
              variant="outlined"
              icon={<CircularProgress size={12} />}
              label={t("application:markdown.uploadingImage", { defaultValue: "Archiving image..." })}
              sx={{ height: 24 }}
            />
          )}
          {supportUpdate && effectiveMode === "edit" && (
            <ButtonGroup disabled={loading || !loaded || saved} disableElevation variant="contained" size="small">
              <LoadingButton loading={loading} variant={"contained"} onClick={() => onSave(false)}>
                <span>{t("fileManager.save")}</span>
              </LoadingButton>
              <Button size="small" onClick={openMore}>
                <CaretDown sx={{ fontSize: "12px!important" }} />
              </Button>
            </ButtonGroup>
          )}
        </Stack>
      }
      fullScreenToggle
      immersiveMobile
      chromeHidden={chromeHidden}
      onChromeHiddenChange={setChromeHidden}
      dialogProps={{
        open: !!(viewerState && viewerState.open),
        onClose: onClose,
        fullWidth: true,
        maxWidth: splitOpen && !isCompact ? false : "lg",
        PaperProps:
          splitOpen && !isCompact
            ? {
                sx: {
                  width: "calc(100vw - 24px)",
                  maxWidth: "1680px",
                  height: "calc(100vh - 24px)",
                  maxHeight: "calc(100vh - 24px)",
                },
              }
            : undefined,
        sx: {
          "& .MuiDialog-container": {
            pr: annotationsOpen ? { xs: 0, md: "380px" } : 0,
            transition: "padding-right 200ms ease",
          },
        },
      }}
    >
      <LinearProgress variant="determinate" value={scrollPercent} sx={{ height: 2, flexShrink: 0 }} />
      <Popover
        open={Boolean(prefAnchorEl)}
        anchorEl={prefAnchorEl}
        onClose={() => setPrefAnchorEl(null)}
        anchorOrigin={{ vertical: "bottom", horizontal: "left" }}
      >
        <Stack spacing={1.5} sx={{ p: 2, width: 264 }}>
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
          <Box>
            <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.75 }}>
              {t("application:fileManager.readerFontSize")}
            </Typography>
            <ToggleButtonGroup
              size="small"
              fullWidth
              exclusive
              value={prefs.fontSize}
              onChange={(_e, val) => val && updatePrefs({ fontSize: val })}
            >
              <ToggleButton value="sm">{t("application:fileManager.readerSizeSmall")}</ToggleButton>
              <ToggleButton value="md">{t("application:fileManager.readerSizeMedium")}</ToggleButton>
              <ToggleButton value="lg">{t("application:fileManager.readerSizeLarge")}</ToggleButton>
            </ToggleButtonGroup>
          </Box>
          <Divider />
          <Box>
            <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.75 }}>
              {t("application:fileManager.readerMeasure")}
            </Typography>
            <ToggleButtonGroup
              size="small"
              fullWidth
              exclusive
              value={prefs.width}
              onChange={(_e, val) => val && updatePrefs({ width: val })}
            >
              <ToggleButton value="editorial">{t("application:fileManager.readerMeasureEditorial")}</ToggleButton>
              <ToggleButton value="wide">{t("application:fileManager.readerMeasureWide")}</ToggleButton>
            </ToggleButtonGroup>
          </Box>
        </Stack>
      </Popover>

      <Menu
        anchorEl={anchorEl}
        open={Boolean(anchorEl)}
        onClose={() => setAnchorEl(null)}
        slotProps={{
          paper: {
            sx: {
              minWidth: 150,
            },
          },
        }}
      >
        <SquareMenuItem onClick={() => onSave(true)} dense>
          <ListItemText>{t("modals.saveAs")}</ListItemText>
        </SquareMenuItem>
      </Menu>

      {!loaded && <ViewerLoading />}
      {loaded && (
        <Box
          ref={splitContainerRef}
          sx={{
            display: "flex",
            flexGrow: 1,
            minHeight: "calc(100vh - 180px)",
            maxHeight: splitOpen && !isCompact ? "calc(100vh - 80px)" : "calc(100vh - 76px)",
            overflow: "hidden",
            bgcolor: tokens.canvas,
            position: "relative",
          }}
        >
          <Box
            sx={{
              display: "flex",
              width: splitOpen && !isCompact ? `${splitRatio * 100}%` : "100%",
              flexShrink: splitOpen && !isCompact ? 0 : 1,
              flexGrow: splitOpen && !isCompact ? 0 : 1,
              minWidth: 0,
              overflow: "hidden",
            }}
          >
          {showTocDrawer && !splitOpen && (
            <Box
              sx={{
                width: 244,
                flexShrink: 0,
                borderRight: `1px solid ${tokens.border}`,
                bgcolor: tokens.surfaceSubtle,
                overflowY: "auto",
                p: 1.25,
              }}
            >
              <Typography
                variant="caption"
                color="text.secondary"
                sx={{
                  px: 1,
                  py: 0.5,
                  display: "block",
                  fontWeight: 600,
                  letterSpacing: "0.04em",
                  textTransform: "uppercase",
                }}
              >
                {t("application:fileManager.readerOutline")}
              </Typography>
              <List dense disablePadding>
                {outline.map((item, idx) => {
                  const isActive = idx === activeHeadingIdx;
                  return (
                    <ListItemButton
                      key={`${item.slug}-${item.occurrenceIndex}-${idx}`}
                      selected={isActive}
                      onClick={() => jumpToHeading(item, idx)}
                      sx={{
                        borderRadius: 1,
                        py: 0.45,
                        pl: 1 + Math.max(0, item.level - 1) * 1.25,
                        mb: 0.25,
                        "&.Mui-selected": {
                          bgcolor: alpha(tokens.primary, 0.14),
                          color: tokens.primary,
                        },
                      }}
                    >
                      <ListItemText
                        primary={item.text}
                        primaryTypographyProps={{
                          variant: "caption",
                          noWrap: true,
                          fontWeight: isActive || item.level <= 2 ? 600 : 400,
                        }}
                      />
                    </ListItemButton>
                  );
                })}
              </List>
            </Box>
          )}

          <Box
            ref={articleScrollRef}
            onScroll={handleArticleScroll}
            onClickCapture={handleReaderClickCapture}
            sx={{
              flexGrow: 1,
              minWidth: 0,
              overflowY: "auto",
              overscrollBehavior: "contain",
              p: effectiveMode === "read" ? { xs: 1.5, sm: 3.5 } : 0,
              bgcolor: effectiveMode === "read" ? tokens.canvas : tokens.surface,
            }}
          >
            {effectiveMode === "read" ? (
              <Paper
                ref={readerPaperRef}
                onMouseUp={handleReaderSelectionCheck}
                onKeyUp={handleReaderSelectionCheck}
                onClick={handleReaderHighlightClick}
                elevation={0}
                className={`pagenest-markdown-reader pagenest-md-font-${prefs.fontFamily} pagenest-md-size-${prefs.fontSize}${theme.palette.mode === "dark" ? " pagenest-md-dark" : ""}`}
                sx={{
                  position: "relative",
                  maxWidth: prefs.width === "wide" ? "98ch" : "74ch",
                  mx: "auto",
                  minHeight: "100%",
                  borderRadius: 2,
                  border: `1px solid ${tokens.border}`,
                  bgcolor: theme.palette.mode === "dark" ? "#181E1B" : "#FAF9F5",
                  px: { xs: 2, sm: 5 },
                  py: { xs: 2.5, sm: 4 },
                }}
              >
                <Suspense fallback={<ViewerLoading />}>
                  <MarkdownEditor
                    key={`${viewerState?.file?.id}-read-${theme.palette.mode}-${changedValue.length}`}
                    value={displayMarkdown}
                    readOnly
                    displayOnly
                    darkMode={theme.palette.mode === "dark"}
                    initialValue={displayMarkdown}
                    onChange={onChange}
                    onSaveShortcut={onSaveShortcut}
                    imagePreviewHandler={imagePreviewHandler}
                  />
                </Suspense>
              </Paper>
            ) : (
              <Suspense fallback={<ViewerLoading />}>
                <MarkdownEditor
                  key={`${viewerState?.file?.id}-edit-${theme.palette.mode}`}
                  value={changedValue}
                  readOnly={!supportUpdate}
                  darkMode={theme.palette.mode === "dark"}
                  initialValue={value}
                  onChange={onChange}
                  onSaveShortcut={onSaveShortcut}
                  imageUploadHandler={supportUpdate ? handleImageUploadSingle : undefined}
                  imagePreviewHandler={imagePreviewHandler}
                  onPasteImageFiles={supportUpdate ? handlePasteImageFiles : undefined}
                />
              </Suspense>
            )}
          </Box>
          </Box>
          {splitOpen && !isCompact && viewerState?.file && (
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
                    sourceIsMarkdown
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
      <Dialog open={Boolean(ambiguousLinks)} onClose={() => setAmbiguousLinks(null)} maxWidth="xs" fullWidth>
        <DialogTitle>
          {t("application:markdown.chooseMatchedNote", {
            target: ambiguousLinks?.target ?? "",
            defaultValue: "Choose note matching [[{{target}}]]",
          })}
        </DialogTitle>
        <DialogContent dividers sx={{ p: 0 }}>
          <List dense disablePadding>
            {(ambiguousLinks?.matches ?? []).map((item) => (
              <ListItemButton key={item.file_id} onClick={() => void openDocumentById(item.file_id, ambiguousLinks?.heading)}>
                <ListItemText primary={item.file_name} secondary={item.virtual_path} />
              </ListItemButton>
            ))}
          </List>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setAmbiguousLinks(null)}>{t("common:cancel")}</Button>
        </DialogActions>
      </Dialog>
      <HighlightToolbar
        open={Boolean(mdSelection && effectiveMode === "read" && loaded)}
        selectionRect={mdSelection?.viewportRect ?? null}
        busy={highlightBusy}
        onHighlight={(color) => void handleQuickMdHighlight(color)}
        onHighlightWithNote={handleMdHighlightWithNote}
        onCopyQuote={handleCopyMdQuote}
      />
      <ReadingAnnotationsDrawer
        open={annotationsOpen}
        onClose={() => setAnnotationsOpen(false)}
        file={viewerState?.file}
        kind="markdown"
        getCurrentAnchor={getCurrentAnchor}
        getSelectedQuote={() => window.getSelection?.()?.toString() ?? ""}
        onJumpToAnchor={jumpToAnnotationAnchor}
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

export default MarkdownViewer;
