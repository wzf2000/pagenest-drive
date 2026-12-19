import {
  alpha,
  Box,
  Button,
  CircularProgress,
  IconButton,
  InputBase,
  Tooltip,
  Typography,
  useTheme,
} from "@mui/material";
import React, { memo, useCallback, useContext, useMemo, useRef, useState } from "react";
import { useDrop } from "react-dnd";
import { useTranslation } from "react-i18next";
import { FileResponse, FileType } from "../../../../api/explorer.ts";
import { ContextMenuTypes } from "../../../../redux/fileManagerSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../../redux/hooks.ts";
import { openFileContextMenu, processDnd } from "../../../../redux/thunks/file.ts";
import { fileHovered, openEmptyContextMenu } from "../../../../redux/thunks/filemanager.ts";
import { getPageNestTokens } from "../../../../theme/pagenestTheme.ts";
import { mergeRefs, sizeToString } from "../../../../util";
import ChevronRight from "../../../Icons/ChevronRight.tsx";
import Dismiss from "../../../Icons/Dismiss.tsx";
import SearchOutlined from "@mui/icons-material/SearchOutlined";
import {
  getCrUriParent,
  isClipboardItemCut,
  isSelfOrDescendant,
  isWritablePasteDestination,
  normalizeCrUriPath,
} from "../../clipboardLogic.ts";
import { DragItem, DropEffect, useFileDrag } from "../../Dnd/DndWrappedFile.tsx";
import { FileManagerIndex } from "../../FileManager.tsx";
import { FmIndexContext } from "../../FmIndexContext.tsx";
import FileSmallIcon from "../FileSmallIcon.tsx";
import StarFilled from "../../../Icons/StarFilled.tsx";
import { isFileStarred } from "../../../Pages/Knowledge/knowledgeLogic.ts";
import { filterColumnFiles, getColumnLabel, orderColumnFiles } from "./columnsLogic.ts";

interface ColumnItemRowProps {
  file: FileResponse;
  columnIndex: number;
  isExpandedFolder: boolean;
  onSelectItem: (file: FileResponse, e?: React.MouseEvent<HTMLElement>) => void;
  onOpenFolder: (folder: FileResponse) => void;
  onOpenFile: (file: FileResponse) => void;
}

const ColumnItemRow = memo(
  ({
    file,
    columnIndex,
    isExpandedFolder,
    onSelectItem,
    onOpenFolder,
    onOpenFile,
  }: ColumnItemRowProps) => {
    const dispatch = useAppDispatch();
    const theme = useTheme();
    const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
    const isDark = theme.palette.mode === "dark";
    const fmIndex = useContext(FmIndexContext);

    const isSelected = useAppSelector((state) => Boolean(state.fileManager[fmIndex]?.selected?.[file.path]));
    const globalDragging = useAppSelector((state) => state.globalState.dndState);
    const isCut = useAppSelector(
      (state) =>
        fmIndex === FileManagerIndex.main &&
        isClipboardItemCut(state.globalState.fileClipboard, file.path),
    );

    const [drag, drop, isDropOver, isDraggingSelf] = useFileDrag({
      file,
      includeSelected: true,
    });
    const isDragging =
      isDraggingSelf || (Boolean(globalDragging.dragging) && isSelected && Boolean(globalDragging.draggingWithSelected));

    const mergedRef = useCallback(
      (node: HTMLElement | null) => {
        mergeRefs(drop, drag)(node);
      },
      [drop, drag],
    );

    const fileDisabled = fmIndex === FileManagerIndex.selector && file.type === FileType.file;
    const isFolder = file.type === FileType.folder;

    const handleClick = useCallback(
      (e: React.MouseEvent<HTMLElement>) => {
        e.stopPropagation();
        if (fileDisabled) {
          return;
        }
        const multiModifier = e.ctrlKey || e.metaKey || e.shiftKey;
        if (isFolder && !multiModifier) {
          onOpenFolder(file);
          return;
        }
        onSelectItem(file, e);
      },
      [file, fileDisabled, isFolder, onOpenFolder, onSelectItem],
    );

    const handleDoubleClick = useCallback(
      (e: React.MouseEvent<HTMLElement>) => {
        e.stopPropagation();
        if (fileDisabled) {
          return;
        }
        if (isFolder) {
          onOpenFolder(file);
        } else {
          onOpenFile(file);
        }
      },
      [file, fileDisabled, isFolder, onOpenFile, onOpenFolder],
    );

    const handleContextMenu = useCallback(
      (e: React.MouseEvent<HTMLElement>) => {
        e.preventDefault();
        e.stopPropagation();
        dispatch(openFileContextMenu(fmIndex, file, false, e, ContextMenuTypes.file));
      },
      [dispatch, file, fmIndex],
    );

    const rowBg = isSelected
      ? alpha(tokens.primary, isDark ? 0.22 : 0.14)
      : isExpandedFolder
        ? tokens.sageHover
        : "transparent";

    return (
      <Box
        ref={mergedRef}
        role="option"
        aria-selected={isSelected || isExpandedFolder}
        data-pagenest-explorer-item="true"
        data-file-path={file.path}
        data-column-index={columnIndex}
        onClick={handleClick}
        onDoubleClick={handleDoubleClick}
        onContextMenu={handleContextMenu}
        onMouseEnter={() => dispatch(fileHovered(fmIndex, file, true))}
        onMouseLeave={() => dispatch(fileHovered(fmIndex, file, false))}
        sx={{
          position: "relative",
          display: "flex",
          alignItems: "center",
          gap: 0.75,
          px: 1,
          py: 0.65,
          minHeight: 36,
          mx: 0.75,
          my: 0.25,
          borderRadius: 1.5,
          cursor: fileDisabled ? "default" : "pointer",
          userSelect: "none",
          pointerEvents: fileDisabled ? "none" : "auto",
          opacity: isCut ? 0.52 : isDragging || fileDisabled ? 0.5 : 1,
          outline: isCut ? `1px dashed ${alpha(tokens.textSecondary, 0.52)}` : "none",
          outlineOffset: "-1px",
          bgcolor: rowBg,
          boxShadow: isDropOver && !isDragging ? `inset 0 0 0 2px ${tokens.primaryLight}` : "none",
          transition: "background-color 140ms ease, opacity 140ms ease, box-shadow 140ms ease",
          "&:hover": {
            bgcolor: isSelected
              ? alpha(tokens.primary, isDark ? 0.26 : 0.18)
              : isExpandedFolder
                ? tokens.sageSelected
                : tokens.surfaceSubtle,
          },
        }}
      >
        <Box
          sx={{
            position: "relative",
            width: 28,
            height: 24,
            flexShrink: 0,
            display: "block",
          }}
        >
          <FileSmallIcon variant="list" selected={isSelected} file={file} />
        </Box>

        <Tooltip title={file.name} enterDelay={700}>
          <Typography
            variant="body2"
            noWrap
            sx={{
              flexGrow: 1,
              minWidth: 0,
              fontSize: "0.84rem",
              fontWeight: isSelected || isExpandedFolder ? 600 : 450,
              color: isSelected ? tokens.primary : tokens.textPrimary,
            }}
          >
            {file.name}
          </Typography>
        </Tooltip>

        {isFileStarred(file) && (
          <StarFilled sx={{ fontSize: 13, color: "warning.main", flexShrink: 0 }} />
        )}

        {isFolder ? (
          <ChevronRight
            sx={{
              fontSize: 15,
              flexShrink: 0,
              color: isSelected || isExpandedFolder ? tokens.primary : tokens.textDisabled,
            }}
          />
        ) : (
          <Typography
            variant="caption"
            sx={{
              flexShrink: 0,
              fontSize: "0.7rem",
              color: tokens.textDisabled,
              fontVariantNumeric: "tabular-nums",
            }}
          >
            {sizeToString(file.size)}
          </Typography>
        )}
      </Box>
    );
  },
);

export interface ColumnPaneProps {
  columnPath: string;
  columnIndex: number;
  totalColumns: number;
  isActiveColumn: boolean;
  isMobile: boolean;
  nextColumnPath?: string;
  files: FileResponse[];
  loading: boolean;
  loadingMore?: boolean;
  hasMore: boolean;
  error?: string;
  mixedType?: boolean;
  paneRef?: (node: HTMLDivElement | null) => void;
  onFocusColumn: () => void;
  onLoadMore: () => void;
  onSelectItem: (file: FileResponse, orderedFiles: FileResponse[], e?: React.MouseEvent<HTMLElement>) => void;
  onOpenFolder: (folder: FileResponse) => void;
  onOpenFile: (file: FileResponse) => void;
}

const ColumnPane = memo(
  ({
    columnPath,
    columnIndex,
    totalColumns,
    isActiveColumn,
    isMobile,
    nextColumnPath,
    files,
    loading,
    loadingMore,
    hasMore,
    error,
    mixedType,
    paneRef,
    onFocusColumn,
    onLoadMore,
    onSelectItem,
    onOpenFolder,
    onOpenFile,
  }: ColumnPaneProps) => {
    const { t } = useTranslation("application");
    const dispatch = useAppDispatch();
    const theme = useTheme();
    const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
    const fmIndex = useContext(FmIndexContext);

    const [filterOpen, setFilterOpen] = useState(false);
    const [filterQuery, setFilterQuery] = useState("");
    const filterInputRef = useRef<HTMLInputElement | null>(null);

    const orderedFiles = useMemo(() => orderColumnFiles(files, mixedType), [files, mixedType]);
    const visibleFiles = useMemo(
      () => filterColumnFiles(orderedFiles, filterQuery),
      [orderedFiles, filterQuery],
    );

    const nextColumnNorm = useMemo(
      () => (nextColumnPath ? normalizeCrUriPath(nextColumnPath) : ""),
      [nextColumnPath],
    );

    const columnNorm = useMemo(() => normalizeCrUriPath(columnPath), [columnPath]);

    const [{ canDropPane, isOverPane }, dropPane] = useDrop({
      accept: "file",
      canDrop: (item: DragItem) => {
        if (fmIndex === FileManagerIndex.selector || !item?.target) {
          return false;
        }
        if (!isWritablePasteDestination(columnPath).writable) {
          return false;
        }
        if (getCrUriParent(item.target.path) === columnNorm) {
          return false;
        }
        if (isSelfOrDescendant(item.target.path, columnPath)) {
          return false;
        }
        return true;
      },
      drop: (item: DragItem, monitor) => {
        if (monitor.didDrop()) {
          return undefined;
        }
        dispatch(
          processDnd(fmIndex, item, {
            uri: columnPath,
            dropEffect: DropEffect.move,
          }),
        );
        return { uri: columnPath, dropEffect: DropEffect.move };
      },
      collect: (monitor) => ({
        isOverPane: monitor.isOver({ shallow: true }),
        canDropPane: monitor.canDrop(),
      }),
    });

    const isPaneDropTarget = canDropPane && isOverPane;
    const isLastColumn = columnIndex === totalColumns - 1;

    const columnTitle = useMemo(() => {
      const rootLabel = t("navbar.myFiles", { defaultValue: "My Files" });
      return getColumnLabel(columnPath, rootLabel);
    }, [columnPath, t]);

    const setMergedRef = useCallback(
      (node: HTMLDivElement | null) => {
        dropPane(node);
        paneRef?.(node);
      },
      [dropPane, paneRef],
    );

    const handlePaneContextMenu = useCallback(
      (e: React.MouseEvent<HTMLElement>) => {
        if (!isLastColumn) {
          e.preventDefault();
          e.stopPropagation();
          return;
        }
        dispatch(openEmptyContextMenu(fmIndex, e));
      },
      [dispatch, fmIndex, isLastColumn],
    );

    const handleToggleFilter = useCallback(
      (e: React.MouseEvent) => {
        e.stopPropagation();
        setFilterOpen((prev) => {
          const next = !prev;
          if (!next) {
            setFilterQuery("");
          } else {
            window.setTimeout(() => filterInputRef.current?.focus(), 20);
          }
          return next;
        });
      },
      [],
    );

    return (
      <Box
        ref={setMergedRef}
        onClick={onFocusColumn}
        onContextMenu={handlePaneContextMenu}
        data-pagenest-column-path={columnPath}
        data-pagenest-column-index={columnIndex}
        sx={{
          width: isMobile ? "100%" : 260,
          minWidth: isMobile ? "100%" : 220,
          flexShrink: 0,
          height: "100%",
          display: "flex",
          flexDirection: "column",
          borderRight: isMobile ? "none" : `1px solid ${tokens.border}`,
          bgcolor: isPaneDropTarget
            ? alpha(tokens.primary, theme.palette.mode === "dark" ? 0.14 : 0.08)
            : "transparent",
          boxShadow: isPaneDropTarget ? `inset 0 0 0 2px ${tokens.primaryLight}` : "none",
          transition: "background-color 140ms ease, box-shadow 140ms ease",
          overflow: "hidden",
        }}
      >
        {/* Column Header */}
        <Box
          sx={{
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
            gap: 0.5,
            px: 1.5,
            py: 0.75,
            minHeight: 38,
            borderBottom: `1px solid ${tokens.border}`,
            bgcolor: isActiveColumn ? alpha(tokens.surfaceSubtle, 0.85) : tokens.surfaceSubtle,
          }}
        >
          <Box sx={{ display: "flex", alignItems: "center", gap: 0.75, minWidth: 0, flexGrow: 1 }}>
            <Box
              sx={{
                width: 6,
                height: 6,
                borderRadius: "50%",
                flexShrink: 0,
                bgcolor: isActiveColumn ? tokens.primary : "transparent",
                transition: "background-color 140ms ease",
              }}
            />
            <Typography
              variant="caption"
              noWrap
              sx={{
                fontWeight: 650,
                fontSize: "0.75rem",
                letterSpacing: "0.01em",
                color: isActiveColumn ? tokens.textPrimary : tokens.textSecondary,
              }}
            >
              {columnTitle}
            </Typography>
            <Typography
              variant="caption"
              sx={{
                fontSize: "0.68rem",
                color: tokens.textDisabled,
                fontVariantNumeric: "tabular-nums",
                flexShrink: 0,
              }}
            >
              {visibleFiles.length}
            </Typography>
          </Box>

          <Tooltip title={t("fileManager.columnsFilterHint", { defaultValue: "Filter column" })}>
            <IconButton
              size="small"
              onClick={handleToggleFilter}
              aria-label={t("fileManager.columnsFilterHint", { defaultValue: "Filter column" })}
              sx={{
                width: 24,
                height: 24,
                color: filterOpen || filterQuery ? tokens.primary : tokens.textSecondary,
              }}
            >
              {filterOpen ? <Dismiss sx={{ fontSize: 13 }} /> : <SearchOutlined sx={{ fontSize: 15 }} />}
            </IconButton>
          </Tooltip>
        </Box>

        {filterOpen && (
          <Box
            onClick={(e) => e.stopPropagation()}
            sx={{
              px: 1.25,
              py: 0.65,
              borderBottom: `1px solid ${tokens.border}`,
              bgcolor: tokens.surface,
            }}
          >
            <InputBase
              inputRef={filterInputRef}
              value={filterQuery}
              onChange={(e) => setFilterQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Escape") {
                  e.stopPropagation();
                  setFilterQuery("");
                  setFilterOpen(false);
                }
              }}
              placeholder={t("fileManager.columnsFilterPlaceholder", { defaultValue: "Filter items..." })}
              fullWidth
              sx={{
                fontSize: "0.78rem",
                px: 1,
                py: 0.3,
                borderRadius: 1,
                border: `1px solid ${tokens.borderStrong}`,
                bgcolor: tokens.surfaceSubtle,
              }}
            />
          </Box>
        )}

        {/* Scrollable Column List */}
        <Box
          role="listbox"
          aria-label={columnTitle}
          sx={{
            flexGrow: 1,
            minHeight: 0,
            overflowY: "auto",
            py: 0.5,
          }}
        >
          {loading && files.length === 0 ? (
            <Box
              sx={{
                height: "100%",
                minHeight: 140,
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
              }}
            >
              <CircularProgress size={22} />
            </Box>
          ) : error && files.length === 0 ? (
            <Box sx={{ p: 2, textAlign: "center" }}>
              <Typography variant="caption" color="error">
                {error}
              </Typography>
            </Box>
          ) : visibleFiles.length === 0 ? (
            <Box
              sx={{
                height: "100%",
                minHeight: 120,
                display: "flex",
                flexDirection: "column",
                alignItems: "center",
                justifyContent: "center",
                px: 2,
                textAlign: "center",
              }}
            >
              <Typography variant="caption" color="text.secondary">
                {filterQuery
                  ? t("fileManager.columnsNoFilterMatches", { defaultValue: "No matching items" })
                  : t("fileManager.columnsEmptyFolder", { defaultValue: "Empty folder" })}
              </Typography>
            </Box>
          ) : (
            <>
              {visibleFiles.map((file) => (
                <ColumnItemRow
                  key={file.id || file.path}
                  file={file}
                  columnIndex={columnIndex}
                  isExpandedFolder={
                    Boolean(nextColumnNorm) &&
                    file.type === FileType.folder &&
                    normalizeCrUriPath(file.path) === nextColumnNorm
                  }
                  onSelectItem={(f, e) => onSelectItem(f, visibleFiles, e)}
                  onOpenFolder={onOpenFolder}
                  onOpenFile={onOpenFile}
                />
              ))}
              {hasMore && (
                <Box sx={{ px: 1.25, py: 0.75, display: "flex", justifyContent: "center" }}>
                  <Button
                    size="small"
                    variant="text"
                    disabled={loadingMore}
                    onClick={(e) => {
                      e.stopPropagation();
                      onLoadMore();
                    }}
                    sx={{ textTransform: "none", fontSize: "0.75rem" }}
                  >
                    {loadingMore ? (
                      <CircularProgress size={14} />
                    ) : (
                      t("fileManager.columnsLoadMore", { defaultValue: "Load more" })
                    )}
                  </Button>
                </Box>
              )}
            </>
          )}
        </Box>
      </Box>
    );
  },
);

export default ColumnPane;
