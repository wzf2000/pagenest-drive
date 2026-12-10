import { Box, Chip, Stack, Typography, useMediaQuery, useTheme } from "@mui/material";
import React, { useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useStore } from "react-redux";
import { getFileList } from "../../../../api/api.ts";
import { FileResponse, FileType, ListResponse } from "../../../../api/explorer.ts";
import {
  addSelected,
  Layouts,
  removeSelected,
  setKeyboardSelected,
  setSelected,
} from "../../../../redux/fileManagerSlice.ts";
import { setQuickLook } from "../../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../../redux/hooks.ts";
import { RootState } from "../../../../redux/store.ts";
import { openFile, switchSidebarTarget } from "../../../../redux/thunks/file.ts";
import { navigateToPath } from "../../../../redux/thunks/filemanager.ts";
import { getPageNestTokens } from "../../../../theme/pagenestTheme.ts";
import Boolset from "../../../../util/boolset.ts";
import ChevronRight from "../../../Icons/ChevronRight.tsx";
import { hasActiveBlockingOverlay } from "../../../Uploader/clipboardPaste.ts";
import { normalizeCrUriPath } from "../../clipboardLogic.ts";
import { canShowInfo } from "../../ContextMenu/useActionDisplayOpt.ts";
import { FileManagerIndex } from "../../FileManager.tsx";
import { FmIndexContext } from "../../FmIndexContext.tsx";
import ColumnPane from "./ColumnPane.tsx";
import {
  buildColumnPathChain,
  computeColumnsNavCursor,
  getColumnLabel,
  orderColumnFiles,
  resolveActiveColumnIndex,
} from "./columnsLogic.ts";

interface CachedColumnEntry {
  list?: ListResponse;
  loading: boolean;
  loadingMore?: boolean;
  error?: string;
}

const ColumnsView = React.forwardRef((_props: { [key: string]: any }, ref) => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const store = useStore<RootState>();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const fmIndex = useContext(FmIndexContext);

  const fm = useAppSelector((state) => state.fileManager[fmIndex]);
  const fileMutationVersion = useAppSelector((state) => state.globalState.fileMutationVersion);
  const sidebarOpen = useAppSelector((state) => state.globalState.sidebarOpen);
  const currentPath = fm.pure_path ?? fm.path ?? "";
  const activeList = fm.list;
  const activeLoading = fm.loading;
  const sortBy = fm.sortBy ?? "created_at";
  const sortDirection = fm.sortDirection ?? "asc";
  const pageSize = fm.pageSize;
  const selectedMap = fm.selected;
  const keyboardNav = fm.keyboardNav;

  const columnPaths = useMemo(() => buildColumnPathChain(currentPath), [currentPath]);
  const [columnCache, setColumnCache] = useState<Record<string, CachedColumnEntry>>({});
  const [focusedColumnPath, setFocusedColumnPath] = useState<string | null>(null);
  const lastRangeAnchorRef = useRef<{ colPath: string; filePath: string }>({ colPath: "", filePath: "" });

  const scrollContainerRef = useRef<HTMLDivElement | null>(null);
  const horizontalStripRef = useRef<HTMLDivElement | null>(null);
  const columnPaneRefs = useRef<Record<number, HTMLDivElement | null>>({});
  const pendingFocusFirstRef = useRef<string | null>(null);
  const pendingSelectParentRef = useRef<{ columnPath: string; file: FileResponse | null } | null>(null);
  const lastScrolledSeqRef = useRef<number>(0);

  const selectedFilePath = useMemo(() => {
    if (keyboardNav?.path && selectedMap?.[keyboardNav.path]) {
      return keyboardNav.path;
    }
    const keys = Object.keys(selectedMap ?? {});
    return keys[0] ?? null;
  }, [keyboardNav?.path, selectedMap]);

  const activeColIndex = useMemo(
    () => resolveActiveColumnIndex(columnPaths, focusedColumnPath, selectedFilePath),
    [columnPaths, focusedColumnPath, selectedFilePath],
  );

  // Sync Redux active list into local column cache for instant parent reuse on drill-down
  useEffect(() => {
    if (!currentPath || !activeList) {
      return;
    }
    const norm = normalizeCrUriPath(currentPath);
    if (!norm) {
      return;
    }
    setColumnCache((prev) => ({
      ...prev,
      [norm]: {
        list: activeList,
        loading: false,
      },
    }));

    // Handle pending selection when navigating into a child folder via ArrowRight/l
    if (pendingFocusFirstRef.current && pendingFocusFirstRef.current === norm) {
      pendingFocusFirstRef.current = null;
      const ordered = orderColumnFiles(activeList.files, activeList.mixed_type);
      if (ordered.length > 0) {
        setFocusedColumnPath(currentPath);
        dispatch(setKeyboardSelected({ index: fmIndex, value: ordered[0] }));
      }
    }

    // Handle pending selection when stepping back via ArrowLeft/h
    if (
      pendingSelectParentRef.current &&
      normalizeCrUriPath(pendingSelectParentRef.current.columnPath) === norm
    ) {
      const pending = pendingSelectParentRef.current;
      pendingSelectParentRef.current = null;
      setFocusedColumnPath(currentPath);
      if (pending.file) {
        dispatch(setKeyboardSelected({ index: fmIndex, value: pending.file }));
      }
    }
  }, [activeList, currentPath, dispatch, fmIndex]);

  // Reset focused column when path chain changes (unless user backed into an ancestor)
  useEffect(() => {
    if (columnPaths.length === 0) {
      return;
    }
    const deepest = columnPaths[columnPaths.length - 1];
    setFocusedColumnPath((prev) => {
      if (prev && columnPaths.some((p) => normalizeCrUriPath(p) === normalizeCrUriPath(prev))) {
        return prev;
      }
      return deepest;
    });
  }, [columnPaths]);

  // Fetch missing ancestor columns (0 .. n-2), and refresh all ancestor columns on mutations/sort changes
  useEffect(() => {
    if (columnPaths.length <= 1) {
      return;
    }
    const ancestorPaths = columnPaths.slice(0, -1);
    let cancelled = false;

    const toFetch = ancestorPaths.filter((colPath) => {
      const norm = normalizeCrUriPath(colPath);
      const cached = columnCache[norm];
      return !cached || (!cached.list && !cached.loading);
    });

    if (toFetch.length === 0) {
      return;
    }

    setColumnCache((prev) => {
      const next = { ...prev };
      for (const p of toFetch) {
        const norm = normalizeCrUriPath(p);
        next[norm] = { ...(next[norm] ?? {}), loading: true, error: undefined };
      }
      return next;
    });

    Promise.all(
      toFetch.map(async (colPath) => {
        const norm = normalizeCrUriPath(colPath);
        try {
          const res = await dispatch(
            getFileList({
              uri: colPath,
              page_size: pageSize,
              order_by: sortBy,
              order_direction: sortDirection,
            }),
          );
          if (!cancelled) {
            setColumnCache((prev) => ({
              ...prev,
              [norm]: { list: res, loading: false },
            }));
          }
        } catch (err: any) {
          if (!cancelled) {
            setColumnCache((prev) => ({
              ...prev,
              [norm]: {
                ...(prev[norm] ?? {}),
                loading: false,
                error: err?.message ?? t("fileManager.loadFailed", { defaultValue: "Failed to load folder" }),
              },
            }));
          }
        }
      }),
    );

    return () => {
      cancelled = true;
    };
  }, [columnPaths, sortBy, sortDirection, pageSize, dispatch, t]);

  // Refresh open ancestor columns whenever mutations, sorting, or page size change
  const lastMutationRef = useRef({ fileMutationVersion, sortBy, sortDirection, pageSize });
  useEffect(() => {
    const prev = lastMutationRef.current;
    const changed =
      prev.fileMutationVersion !== fileMutationVersion ||
      prev.sortBy !== sortBy ||
      prev.sortDirection !== sortDirection ||
      prev.pageSize !== pageSize;
    lastMutationRef.current = { fileMutationVersion, sortBy, sortDirection, pageSize };
    if (!changed || columnPaths.length <= 1) {
      return;
    }

    let cancelled = false;
    const ancestorPaths = columnPaths.slice(0, -1);
    Promise.all(
      ancestorPaths.map(async (colPath) => {
        const norm = normalizeCrUriPath(colPath);
        try {
          const res = await dispatch(
            getFileList({
              uri: colPath,
              page_size: pageSize,
              order_by: sortBy,
              order_direction: sortDirection,
            }),
          );
          if (!cancelled) {
            setColumnCache((prevCache) => ({
              ...prevCache,
              [norm]: { list: res, loading: false },
            }));
          }
        } catch {
          // Keep stale data on transient background refresh error
        }
      }),
    );
    return () => {
      cancelled = true;
    };
  }, [fileMutationVersion, sortBy, sortDirection, pageSize, columnPaths, dispatch]);

  // Auto horizontal smooth scroll to newly added / active column
  useEffect(() => {
    if (isMobile) {
      return;
    }
    const targetIdx = activeColIndex >= 0 ? activeColIndex : columnPaths.length - 1;
    const paneEl = columnPaneRefs.current[targetIdx];
    if (paneEl && typeof paneEl.scrollIntoView === "function") {
      paneEl.scrollIntoView({ behavior: "smooth", inline: "end", block: "nearest" });
    }
  }, [columnPaths.length, activeColIndex, isMobile, sidebarOpen]);

  // Keep active rightmost column visible when container resizes (e.g. Split Inspector opens/resizes)
  useEffect(() => {
    if (isMobile) {
      return;
    }
    const strip = horizontalStripRef.current;
    if (!strip || typeof ResizeObserver === "undefined") {
      return;
    }
    let lastWidth = strip.clientWidth;
    const ro = new ResizeObserver((entries) => {
      const w = entries[0]?.contentRect?.width ?? strip.clientWidth;
      if (Math.abs(w - lastWidth) < 2) {
        return;
      }
      lastWidth = w;
      const targetIdx = activeColIndex >= 0 ? activeColIndex : columnPaths.length - 1;
      const paneEl = columnPaneRefs.current[targetIdx];
      if (paneEl && typeof paneEl.scrollIntoView === "function") {
        paneEl.scrollIntoView({ behavior: "auto", inline: "end", block: "nearest" });
      }
    });
    ro.observe(strip);
    return () => ro.disconnect();
  }, [activeColIndex, columnPaths.length, isMobile]);

  // Keep keyboard-selected item scrolled into view vertically inside its column
  useEffect(() => {
    if (!keyboardNav || keyboardNav.seq === lastScrolledSeqRef.current) {
      return;
    }
    lastScrolledSeqRef.current = keyboardNav.seq;
    const root = scrollContainerRef.current;
    if (!root) {
      return;
    }
    const rows = root.querySelectorAll<HTMLElement>("[data-file-path]");
    for (let i = 0; i < rows.length; i++) {
      if (rows[i].getAttribute("data-file-path") === keyboardNav.path) {
        rows[i].scrollIntoView({ block: "nearest", inline: "nearest" });
        break;
      }
    }
  }, [keyboardNav]);

  const handleLoadMoreColumn = useCallback(
    async (colPath: string) => {
      const norm = normalizeCrUriPath(colPath);
      const entry = columnCache[norm];
      const list = norm === normalizeCrUriPath(currentPath) ? activeList ?? entry?.list : entry?.list;
      if (!list || entry?.loadingMore) {
        return;
      }
      const hasNextToken = Boolean(list.pagination?.next_token);
      const nextPage = (list.pagination?.page ?? 0) + 1;
      const totalItems = list.pagination?.total_items ?? 0;
      const hasMoreOffset = !list.pagination?.is_cursor && list.files.length < totalItems;
      if (!hasNextToken && !hasMoreOffset) {
        return;
      }

      setColumnCache((prev) => ({
        ...prev,
        [norm]: { ...(prev[norm] ?? { list }), loading: false, loadingMore: true },
      }));

      try {
        const res = await dispatch(
          getFileList({
            uri: colPath,
            page_size: pageSize,
            order_by: sortBy,
            order_direction: sortDirection,
            next_page_token: hasNextToken ? list.pagination.next_token : undefined,
            page: hasNextToken ? undefined : nextPage,
          }),
        );
        setColumnCache((prev) => {
          const existingFiles = prev[norm]?.list?.files ?? list.files;
          const seen = new Set(existingFiles.map((f) => f.path));
          const merged = [...existingFiles, ...res.files.filter((f) => !seen.has(f.path))];
          return {
            ...prev,
            [norm]: {
              list: { ...res, files: merged },
              loading: false,
              loadingMore: false,
            },
          };
        });
      } catch {
        setColumnCache((prev) => ({
          ...prev,
          [norm]: { ...(prev[norm] ?? { list }), loading: false, loadingMore: false },
        }));
      }
    },
    [activeList, columnCache, currentPath, dispatch, pageSize, sortBy, sortDirection],
  );

  const handleSelectItemInColumn = useCallback(
    (colPath: string, file: FileResponse, columnFiles: FileResponse[], e?: React.MouseEvent<HTMLElement>) => {
      setFocusedColumnPath(colPath);

      const ctrlKey = Boolean(e?.ctrlKey);
      const metaKey = Boolean(e?.metaKey);
      const shiftKey = Boolean(e?.shiftKey);
      const isMac = typeof navigator !== "undefined" && /mac|iphone|ipad/i.test(navigator.userAgent);
      const isCtrlSelection = (ctrlKey && !isMac) || (metaKey && isMac);
      const isRangeSelection =
        shiftKey && !ctrlKey && !metaKey && lastRangeAnchorRef.current.colPath === colPath;

      const state = store.getState();
      const { sidebarOpen, quickLook } = state.globalState;
      const selected = state.fileManager[fmIndex]?.selected ?? {};

      if (sidebarOpen) {
        const cap = new Boolset(file.capability);
        if (canShowInfo(cap)) {
          dispatch(switchSidebarTarget(file));
        }
      }

      if (fmIndex === FileManagerIndex.main && quickLook?.open && !isRangeSelection && !isCtrlSelection) {
        dispatch(setQuickLook({ open: true, file }));
      }

      if (isRangeSelection && columnFiles.length > 0) {
        const anchorIdx = columnFiles.findIndex((f) => f.path === lastRangeAnchorRef.current.filePath);
        const curIdx = columnFiles.findIndex((f) => f.path === file.path);
        if (anchorIdx >= 0 && curIdx >= 0) {
          const begin = Math.min(anchorIdx, curIdx);
          const end = Math.max(anchorIdx, curIdx);
          dispatch(setSelected({ index: fmIndex, value: columnFiles.slice(begin, end + 1) }));
          return;
        }
      }

      lastRangeAnchorRef.current = { colPath, filePath: file.path };

      if (isCtrlSelection && fmIndex !== FileManagerIndex.selector) {
        if (selected[file.path]) {
          dispatch(removeSelected({ index: fmIndex, value: file.path }));
        } else {
          dispatch(addSelected({ index: fmIndex, value: [file] }));
        }
        return;
      }

      dispatch(setSelected({ index: fmIndex, value: [file] }));
    },
    [dispatch, fmIndex, store],
  );

  const handleOpenFolder = useCallback(
    (folder: FileResponse) => {
      setFocusedColumnPath(folder.path);
      dispatch(openFile(fmIndex, folder));
    },
    [dispatch, fmIndex],
  );

  const handleOpenFile = useCallback(
    (file: FileResponse) => {
      dispatch(openFile(fmIndex, file));
    },
    [dispatch, fmIndex],
  );

  // Build ordered columns descriptor for rendering & keyboard navigation
  const resolvedColumns = useMemo(() => {
    const curNorm = normalizeCrUriPath(currentPath);
    return columnPaths.map((colPath) => {
      const norm = normalizeCrUriPath(colPath);
      const isDeepest = norm === curNorm;
      const entry = columnCache[norm];
      const list = isDeepest ? activeList ?? entry?.list : entry?.list;
      const files = list?.files ?? [];
      const loading = isDeepest ? activeLoading && !list : Boolean(entry?.loading);
      const loadingMore = Boolean(entry?.loadingMore);
      const pagination = list?.pagination;
      const hasMore = Boolean(
        pagination?.next_token ||
          (pagination && !pagination.is_cursor && pagination.total_items !== undefined && files.length < pagination.total_items),
      );
      return {
        path: colPath,
        files,
        orderedFiles: orderColumnFiles(files, list?.mixed_type),
        mixedType: list?.mixed_type,
        loading,
        loadingMore,
        hasMore,
        error: entry?.error,
      };
    });
  }, [activeList, activeLoading, columnCache, columnPaths, currentPath]);

  // 4-way keyboard navigation (Arrow/j/k/h/l/Enter) when ColumnsView is active
  useEffect(() => {
    if (fmIndex !== FileManagerIndex.main) {
      return;
    }

    const handleKeyDown = (e: KeyboardEvent) => {
      const state = store.getState();
      const fmState = state.fileManager[FileManagerIndex.main];
      if (fmState?.layout !== Layouts.columns) {
        return;
      }
      const gs = state.globalState;
      const hasPopoverOrMenu =
        typeof document !== "undefined" && Boolean(document.querySelector(".MuiPopover-root, .MuiMenu-root"));
      const hasBlockingOverlay =
        hasPopoverOrMenu ||
        hasActiveBlockingOverlay(
          { globalState: gs, fileManagerMain: fmState },
          { documentRef: typeof document !== "undefined" ? document : null },
        );

      const navResult = computeColumnsNavCursor(e, {
        enabled: true,
        hasBlockingOverlay,
        contextMenuOpen: Boolean(fmState?.contextMenuOpen),
        activeElement: typeof document !== "undefined" ? document.activeElement : null,
        columns: resolvedColumns.map((c) => ({ path: c.path, files: c.orderedFiles })),
        activeColIndex,
        activeFilePath: selectedFilePath,
      });

      if (!navResult) {
        return;
      }

      e.preventDefault();

      if (navResult.type === "select_item") {
        setFocusedColumnPath(navResult.columnPath);
        dispatch(setKeyboardSelected({ index: fmIndex, value: navResult.file }));
        if (gs.sidebarOpen) {
          const cap = new Boolset(navResult.file.capability);
          if (canShowInfo(cap)) {
            dispatch(switchSidebarTarget(navResult.file));
          }
        }
        if (gs.quickLook?.open) {
          dispatch(setQuickLook({ open: true, file: navResult.file }));
        }
        return;
      }

      if (navResult.type === "enter_folder") {
        pendingFocusFirstRef.current = normalizeCrUriPath(navResult.folder.path);
        setFocusedColumnPath(navResult.folder.path);
        dispatch(openFile(fmIndex, navResult.folder));
        return;
      }

      if (navResult.type === "focus_parent") {
        pendingSelectParentRef.current = {
          columnPath: navResult.columnPath,
          file: navResult.file,
        };
        setFocusedColumnPath(navResult.columnPath);
        dispatch(navigateToPath(fmIndex, navResult.columnPath));
        return;
      }

      if (navResult.type === "open_file") {
        dispatch(openFile(fmIndex, navResult.file));
      }
    };

    window.addEventListener("keydown", handleKeyDown);
    return () => {
      window.removeEventListener("keydown", handleKeyDown);
    };
  }, [activeColIndex, dispatch, fmIndex, resolvedColumns, selectedFilePath, store]);

  const setOuterRef = useCallback(
    (node: HTMLDivElement | null) => {
      scrollContainerRef.current = node;
      if (typeof ref === "function") {
        ref(node);
      } else if (ref && typeof ref === "object") {
        (ref as React.MutableRefObject<HTMLDivElement | null>).current = node;
      }
    },
    [ref],
  );

  const mobileDisplayColIndex = activeColIndex >= 0 ? activeColIndex : Math.max(0, resolvedColumns.length - 1);
  const visibleColumns = isMobile
    ? resolvedColumns.slice(mobileDisplayColIndex, mobileDisplayColIndex + 1)
    : resolvedColumns;

  const rootLabel = t("navbar.myFiles", { defaultValue: "My Files" });

  return (
    <Box
      ref={setOuterRef}
      data-testid="miller-columns-view"
      sx={{
        height: "100%",
        width: "100%",
        display: "flex",
        flexDirection: "column",
        overflow: "hidden",
      }}
    >
      {/* Mobile < sm ancestor trail bar for single-column degradation */}
      {isMobile && resolvedColumns.length > 0 && (
        <Stack
          direction="row"
          alignItems="center"
          spacing={0.5}
          sx={{
            px: 1.25,
            py: 0.75,
            borderBottom: `1px solid ${tokens.border}`,
            bgcolor: tokens.surfaceSubtle,
            overflowX: "auto",
            flexShrink: 0,
          }}
        >
          {resolvedColumns.map((col, idx) => {
            const label = getColumnLabel(col.path, rootLabel);
            const active = idx === mobileDisplayColIndex;
            return (
              <React.Fragment key={col.path}>
                {idx > 0 && <ChevronRight sx={{ fontSize: 13, color: tokens.textDisabled, flexShrink: 0 }} />}
                <Chip
                  size="small"
                  label={label}
                  onClick={(e) => {
                    e.stopPropagation();
                    setFocusedColumnPath(col.path);
                    dispatch(navigateToPath(fmIndex, col.path));
                  }}
                  sx={{
                    height: 24,
                    flexShrink: 0,
                    fontSize: "0.73rem",
                    fontWeight: active ? 650 : 500,
                    bgcolor: active ? tokens.sageSelected : tokens.surface,
                    color: active ? tokens.primary : tokens.textSecondary,
                    border: `1px solid ${active ? tokens.primary : tokens.border}`,
                  }}
                />
              </React.Fragment>
            );
          })}
        </Stack>
      )}

      {/* Horizontal Column Strip */}
      <Box
        ref={horizontalStripRef}
        sx={{
          flexGrow: 1,
          minHeight: 0,
          display: "flex",
          flexDirection: "row",
          overflowX: isMobile ? "hidden" : "auto",
          overflowY: "hidden",
          scrollbarGutter: "stable",
        }}
      >
        {visibleColumns.map((col, visibleIdx) => {
          const realIdx = isMobile ? mobileDisplayColIndex : visibleIdx;
          const nextCol = resolvedColumns[realIdx + 1];
          return (
            <ColumnPane
              key={col.path}
              columnPath={col.path}
              columnIndex={realIdx}
              totalColumns={resolvedColumns.length}
              isActiveColumn={realIdx === activeColIndex}
              isMobile={isMobile}
              nextColumnPath={nextCol?.path}
              files={col.files}
              loading={col.loading}
              loadingMore={col.loadingMore}
              hasMore={col.hasMore}
              error={col.error}
              mixedType={col.mixedType}
              paneRef={(node) => {
                columnPaneRefs.current[realIdx] = node;
              }}
              onFocusColumn={() => setFocusedColumnPath(col.path)}
              onLoadMore={() => handleLoadMoreColumn(col.path)}
              onSelectItem={(file, orderedFiles, e) => handleSelectItemInColumn(col.path, file, orderedFiles, e)}
              onOpenFolder={handleOpenFolder}
              onOpenFile={handleOpenFile}
            />
          );
        })}
        {!isMobile && (
          <Box
            sx={{
              flexGrow: 1,
              minWidth: 48,
              bgcolor: tokens.surfaceSubtle,
              opacity: 0.35,
            }}
          />
        )}
      </Box>
    </Box>
  );
});

export default ColumnsView;
