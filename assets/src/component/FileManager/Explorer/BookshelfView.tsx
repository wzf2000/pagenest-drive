import {
  alpha,
  Box,
  Button,
  Chip,
  LinearProgress,
  Paper,
  Skeleton,
  Stack,
  Typography,
  useTheme,
} from "@mui/material";
import React, { memo, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
// @ts-ignore
import Highlighter from "react-highlight-words";
import { FileType, Metadata } from "../../../api/explorer.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { loadFileThumb, openFile } from "../../../redux/thunks/file.ts";
import { navigateReconcile } from "../../../redux/thunks/filemanager.ts";
import SessionManager from "../../../session";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { fileExtension, fileNameNoExt, mergeRefs, sizeToString } from "../../../util";
import TimeBadge from "../../Common/TimeBadge.tsx";
import Book from "../../Icons/Book.tsx";
import BookInformation from "../../Icons/BookInformation.tsx";
import Open from "../../Icons/Open.tsx";
import StarFilled from "../../Icons/StarFilled.tsx";
import { isFileStarred } from "../../Pages/Knowledge/knowledgeLogic.ts";
import {
  formatReadingProgressBadge,
  getRecentReadingEntries,
  readReadingProgress,
} from "../../Viewers/readingProgress.ts";
import DndWrappedFile from "../Dnd/DndWrappedFile.tsx";
import { FileManagerIndex } from "../FileManager.tsx";
import { FmIndexContext } from "../FmIndexContext.tsx";
import {
  classifyBookshelfFile,
  DocumentShelfCategory,
  filterBookshelfFiles,
} from "../inspectorNavigation.ts";
import { FileBlockProps } from "./Explorer.tsx";
import FileIcon from "./FileIcon.tsx";
import FileSmallIcon from "./FileSmallIcon.tsx";
import FileTagSummary from "./FileTagSummary.tsx";
import { useFileBlockState } from "./GridView/GridFile.tsx";
import { FmFile, loadingPlaceHolderNumb } from "./GridView/GridView.tsx";
import UploadingTag from "./UploadingTag.tsx";
import { useKeyboardScrollIntoView } from "./useKeyboardScrollIntoView.ts";

const CATEGORY_OPTIONS: DocumentShelfCategory[] = ["all", "documents", "books", "notes", "folders"];
type BookshelfFileKind = ReturnType<typeof classifyBookshelfFile>;

const getSpineColor = (kind: BookshelfFileKind, isDark: boolean): string => {
  switch (kind) {
    case "markdown":
      return isDark ? "#7CB096" : "#355848";
    case "epub":
      return isDark ? "#D29B78" : "#8C5A3C";
    case "pdf":
      return isDark ? "#73A9C6" : "#34627A";
    case "text":
      return isDark ? "#C4A77D" : "#7A6348";
    case "folder":
      return isDark ? "#8EA89A" : "#4B7562";
    default:
      return isDark ? "#59635D" : "#A29D90";
  }
};

const BookshelfCard = memo((props: FileBlockProps) => {
  const { file, isDragging, isDropOver, search, showThumb } = props;
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const isDark = theme.palette.mode === "dark";

  const {
    fmIndex,
    isSelected,
    isCut,
    isLoadingIndicator,
    noThumb,
    uploading,
    ref,
    inView,
    fileTag,
    onClick,
    onDoubleClicked,
    hoverStateOff,
    hoverStateOn,
    onContextMenu,
    setRefFunc,
    fileDisabled,
  } = useFileBlockState(props);

  const [thumbSrc, setThumbSrc] = useState<string | null>(null);
  const kind = useMemo(() => classifyBookshelfFile(file), [file]);
  const spineColor = useMemo(() => getSpineColor(kind, isDark), [kind, isDark]);
  const ext = useMemo(() => fileExtension(file.name)?.toUpperCase(), [file.name]);

  const readingProgress = useMemo(() => {
    if (isLoadingIndicator || file.type !== FileType.file) {
      return null;
    }
    return readReadingProgress(SessionManager, file.id);
  }, [file.id, file.type, isLoadingIndicator]);

  const progressBadge = useMemo(() => formatReadingProgressBadge(readingProgress), [readingProgress]);

  useEffect(() => {
    let cancelled = false;
    if (!inView) {
      return;
    }
    if (isLoadingIndicator) {
      if (file.first) {
        dispatch(navigateReconcile(fmIndex, { next_page: true }));
      }
      return;
    }
    if (!showThumb || file.type === FileType.folder || noThumb) {
      return;
    }
    dispatch(loadFileThumb(0, file)).then((url) => {
      if (!cancelled && url) {
        setThumbSrc(url);
      }
    });
    return () => {
      cancelled = true;
    };
  }, [inView, isLoadingIndicator, showThumb, file.path, noThumb, dispatch, fmIndex]);

  const combinedRef = useCallback(
    (node: HTMLDivElement | null) => {
      setRefFunc(node);
      ref(node);
    },
    [ref, setRefFunc],
  );

  if (isLoadingIndicator) {
    return (
      <Paper
        ref={combinedRef}
        elevation={0}
        sx={{
          borderRadius: 2,
          border: `1px solid ${tokens.border}`,
          bgcolor: tokens.surface,
          p: 1.5,
          height: 232,
          display: "flex",
          flexDirection: "column",
          justifyContent: "space-between",
        }}
      >
        <Skeleton variant="rounded" height={124} />
        <Box>
          <Skeleton variant="text" width="80%" />
          <Skeleton variant="text" width="48%" />
        </Box>
      </Paper>
    );
  }

  if (file.type === FileType.folder) {
    return (
      <Paper
        ref={combinedRef}
        elevation={0}
        onClick={onClick}
        onDoubleClick={onDoubleClicked}
        onContextMenu={onContextMenu}
        onMouseEnter={hoverStateOn}
        onMouseLeave={hoverStateOff}
        onMouseDown={(e) => e.stopPropagation()}
        data-pagenest-explorer-item="true"
        data-file-path={file.path}
        sx={{
          position: "relative",
          opacity: isCut ? 0.52 : isDragging || fileDisabled ? 0.5 : 1,
          borderRadius: 2,
          border: `1px ${isCut ? "dashed" : "solid"} ${isSelected ? tokens.primary : isCut ? tokens.borderStrong : tokens.border}`,
          borderLeft: `4px solid ${spineColor}`,
          bgcolor: isSelected ? alpha(tokens.primary, isDark ? 0.16 : 0.08) : tokens.surface,
          px: 1.5,
          py: 1.25,
          cursor: "pointer",
          transition: "background-color 160ms ease, border-color 160ms ease, transform 160ms ease",
          boxShadow: isDropOver && !isDragging ? `0 0 0 2px ${tokens.primaryLight}` : "none",
          "&:hover": {
            bgcolor: isSelected ? alpha(tokens.primary, isDark ? 0.2 : 0.11) : tokens.surfaceSubtle,
          },
        }}
      >
        <Stack direction="row" alignItems="center" spacing={1.25}>
          <FileIcon
            file={file}
            type={file.type}
            hideShareBadge={Boolean(file?.shared && !file?.metadata?.[Metadata.share_redirect])}
            sx={{ p: 0 }}
            fontSize="small"
          />
          <Box sx={{ minWidth: 0, flexGrow: 1 }}>
            <Typography
              variant="body2"
              fontWeight={600}
              noWrap
              sx={{ color: tokens.textPrimary }}
            >
              {file.name}
            </Typography>
            <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
              <TimeBadge variant="caption" datetime={file.updated_at} />
            </Typography>
          </Box>
        </Stack>
      </Paper>
    );
  }

  const displayTitle = fileNameNoExt(file.name) || file.name;
  const isEditorialDoc = kind === "markdown" || kind === "pdf" || kind === "epub" || kind === "text";

  return (
    <Paper
      ref={combinedRef}
      elevation={0}
      onClick={onClick}
      onDoubleClick={onDoubleClicked}
      onContextMenu={onContextMenu}
      onMouseEnter={hoverStateOn}
      onMouseLeave={hoverStateOff}
      onMouseDown={(e) => e.stopPropagation()}
      data-pagenest-explorer-item="true"
      data-file-path={file.path}
      sx={{
        position: "relative",
        opacity: isCut ? 0.52 : isDragging || fileDisabled ? 0.5 : 1,
        borderRadius: 2,
        border: `1px ${isCut ? "dashed" : "solid"} ${isSelected ? tokens.primary : isCut ? tokens.borderStrong : tokens.border}`,
        bgcolor: isSelected ? alpha(tokens.primary, isDark ? 0.16 : 0.07) : tokens.surface,
        overflow: "hidden",
        display: "flex",
        flexDirection: "column",
        cursor: "pointer",
        transition: "background-color 160ms ease, border-color 160ms ease, box-shadow 160ms ease",
        "&:hover": {
          borderColor: isSelected ? tokens.primary : tokens.borderStrong,
          boxShadow: isDark
            ? "0 8px 24px rgba(0, 0, 0, 0.28)"
            : "0 8px 20px rgba(28, 33, 30, 0.07)",
        },
        "&:hover .bookshelf-open-btn": {
          opacity: 1,
        },
      }}
    >
      {/* Colored editorial book spine */}
      <Box
        sx={{
          position: "absolute",
          left: 0,
          top: 0,
          bottom: 0,
          width: 4,
          bgcolor: spineColor,
          zIndex: 1,
        }}
      />

      {/* Cover zone */}
      <Box
        sx={{
          position: "relative",
          height: 132,
          pl: "4px",
          bgcolor: tokens.surfaceSubtle,
          borderBottom: `1px solid ${tokens.border}`,
          overflow: "hidden",
          display: "flex",
          flexDirection: "column",
          justifyContent: "space-between",
        }}
      >
        {thumbSrc ? (
          <Box
            component="img"
            src={thumbSrc}
            alt={file.name}
            onError={() => setThumbSrc(null)}
            sx={{
              width: "100%",
              height: "100%",
              objectFit: "cover",
              display: "block",
            }}
          />
        ) : (
          <Box
            sx={{
              p: 1.5,
              height: "100%",
              display: "flex",
              flexDirection: "column",
              justifyContent: "space-between",
              backgroundImage: isEditorialDoc
                ? `linear-gradient(135deg, ${alpha(spineColor, isDark ? 0.14 : 0.08)} 0%, transparent 72%)`
                : undefined,
            }}
          >
            <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={0.5}>
              <Stack direction="row" alignItems="center" spacing={0.5}>
                <FileSmallIcon file={file} selected={!!isSelected} />
                <Typography
                  variant="caption"
                  sx={{
                    fontWeight: 700,
                    fontSize: "0.6875rem",
                    letterSpacing: "0.06em",
                    color: spineColor,
                  }}
                >
                  {ext || t("fileManager.file")}
                </Typography>
              </Stack>
              <Stack direction="row" alignItems="center" spacing={0.5}>
                {isFileStarred(file) && (
                  <StarFilled sx={{ fontSize: 14, color: "warning.main", flexShrink: 0 }} />
                )}
                {progressBadge && (
                  <Chip
                    size="small"
                    label={progressBadge}
                    sx={{
                      height: 18,
                      fontSize: "0.6875rem",
                      fontVariantNumeric: "tabular-nums",
                      bgcolor: alpha(spineColor, 0.14),
                      color: isDark ? tokens.textPrimary : spineColor,
                    }}
                  />
                )}
              </Stack>
            </Stack>

            <Typography
              variant="subtitle2"
              sx={{
                fontFamily: isEditorialDoc
                  ? '"Georgia", "Noto Serif SC", "Songti SC", serif'
                  : undefined,
                fontWeight: 600,
                lineHeight: 1.35,
                color: tokens.textPrimary,
                display: "-webkit-box",
                WebkitLineClamp: 3,
                WebkitBoxOrient: "vertical",
                overflow: "hidden",
                wordBreak: "break-word",
              }}
            >
              {search?.name ? (
                <Highlighter
                  highlightClassName="highlight-marker"
                  searchWords={search.name}
                  autoEscape={true}
                  textToHighlight={displayTitle}
                />
              ) : (
                displayTitle
              )}
            </Typography>
          </Box>
        )}

        {thumbSrc && isFileStarred(file) && (
          <Box
            sx={{
              position: "absolute",
              top: 8,
              left: 10,
              width: 22,
              height: 22,
              borderRadius: "50%",
              bgcolor: "rgba(20, 24, 22, 0.72)",
              display: "flex",
              alignItems: "center",
              justifyContent: "center",
            }}
          >
            <StarFilled sx={{ fontSize: 13, color: "#E8B04B" }} />
          </Box>
        )}
        {thumbSrc && progressBadge && (
          <Chip
            size="small"
            label={progressBadge}
            sx={{
              position: "absolute",
              top: 8,
              right: 8,
              height: 20,
              fontSize: "0.6875rem",
              fontVariantNumeric: "tabular-nums",
              bgcolor: "rgba(20, 24, 22, 0.76)",
              color: "#FFFFFF",
            }}
          />
        )}

        {readingProgress && readingProgress.percent > 0 && (
          <LinearProgress
            variant="determinate"
            value={Math.max(2, Math.min(100, readingProgress.percent))}
            sx={{
              position: "absolute",
              left: "4px",
              right: 0,
              bottom: 0,
              height: 3,
              bgcolor: alpha(spineColor, 0.14),
              "& .MuiLinearProgress-bar": {
                bgcolor: spineColor,
              },
            }}
          />
        )}
      </Box>

      {/* Folio footer metadata */}
      <Box
        sx={{
          pl: 1.75,
          pr: 1.25,
          py: 1.1,
          display: "flex",
          flexDirection: "column",
          gap: 0.75,
          flexGrow: 1,
          justifyContent: "space-between",
        }}
      >
        <Box>
          <Typography
            variant="body2"
            fontWeight={600}
            sx={{
              color: tokens.textPrimary,
              display: "-webkit-box",
              WebkitLineClamp: 2,
              WebkitBoxOrient: "vertical",
              overflow: "hidden",
              wordBreak: "break-word",
              lineHeight: 1.35,
            }}
          >
            {file.name}
          </Typography>
          {readingProgress?.chapterTitle && (
            <Typography variant="caption" color="text.secondary" noWrap sx={{ display: "block", mt: 0.25 }}>
              {readingProgress.chapterTitle}
            </Typography>
          )}
        </Box>

        <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={0.5} sx={{ minWidth: 0 }}>
          <Typography
            variant="caption"
            color="text.secondary"
            sx={{
              fontVariantNumeric: "tabular-nums",
              whiteSpace: "nowrap",
              minWidth: 0,
              overflow: "hidden",
              textOverflow: "ellipsis",
            }}
          >
            {sizeToString(file.size)} · <TimeBadge variant="caption" datetime={file.updated_at} />
          </Typography>
          <Stack direction="row" alignItems="center" spacing={0.5} sx={{ flexShrink: 0 }}>
            {uploading && <UploadingTag />}
            {fileTag && <FileTagSummary max={1} tags={fileTag} />}
            <Button
              className="bookshelf-open-btn"
              size="small"
              variant="text"
              startIcon={<Open sx={{ fontSize: 13 }} />}
              onClick={(e) => {
                e.stopPropagation();
                dispatch(openFile(fmIndex, file));
              }}
              sx={{
                display: { xs: isSelected ? "inline-flex" : "none", sm: "inline-flex" },
                minWidth: 0,
                px: { xs: 0.5, sm: 0.75 },
                py: 0.15,
                fontSize: "0.7rem",
                lineHeight: 1.4,
                "& .MuiButton-startIcon": { mr: { xs: 0.25, sm: 0.5 } },
                opacity: isSelected ? 1 : 0,
                transition: "opacity 150ms ease",
              }}
            >
              {isEditorialDoc ? t("fileManager.read") : t("fileManager.open")}
            </Button>
          </Stack>
        </Stack>
      </Box>
    </Paper>
  );
});

const BookshelfView = React.forwardRef(({ ...rest }: { [key: string]: any }, ref) => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const fmIndex = useContext(FmIndexContext);

  const files = useAppSelector((state) => state.fileManager[fmIndex].list?.files);
  const mixedType = useAppSelector((state) => state.fileManager[fmIndex].list?.mixed_type);
  const pagination = useAppSelector((state) => state.fileManager[fmIndex].list?.pagination);
  const showThumb = useAppSelector((state) => state.fileManager[fmIndex].showThumb);
  const search_params = useAppSelector((state) => state.fileManager[fmIndex]?.search_params);

  const [category, setCategory] = useState<DocumentShelfCategory>("all");
  const containerRef = useRef<HTMLDivElement | null>(null);
  const mergedRef = useCallback(
    (node: HTMLDivElement | null) => {
      mergeRefs(containerRef, ref)(node);
    },
    [ref],
  );
  useKeyboardScrollIntoView(containerRef, fmIndex);

  const categoryCounts = useMemo(() => {
    const all = files ?? [];
    return {
      all: all.length,
      documents: filterBookshelfFiles(all, "documents").length,
      books: filterBookshelfFiles(all, "books").length,
      notes: filterBookshelfFiles(all, "notes").length,
      folders: filterBookshelfFiles(all, "folders").length,
    };
  }, [files]);

  const filteredFiles = useMemo(() => {
    return filterBookshelfFiles(files ?? [], category);
  }, [files, category]);

  const recentEntries = useMemo(() => {
    if (!files || category === "folders") {
      return [];
    }
    return getRecentReadingEntries(filteredFiles, SessionManager, 4);
  }, [files, filteredFiles, category]);

  const { folders, regularFiles, placeholders } = useMemo(() => {
    const folderList: FmFile[] = [];
    const fileList: FmFile[] = [];
    filteredFiles.forEach((item) => {
      if (item.type === FileType.folder && !mixedType) {
        folderList.push(item);
      } else {
        fileList.push(item);
      }
    });

    const placeholderList: FmFile[] = [];
    if (files && files.length > 0 && pagination && pagination.next_token) {
      for (let i = 0; i < loadingPlaceHolderNumb; i++) {
        const id = `loadingPlaceholder-${pagination.next_token}-${i}`;
        placeholderList.push({
          ...files[0],
          path: files[0].path + "/" + id,
          id,
          first: i === 0,
          placeholder: true,
        });
      }
    }
    return { folders: folderList, regularFiles: fileList, placeholders: placeholderList };
  }, [filteredFiles, files, mixedType, pagination]);

  return (
    <Box
      ref={mergedRef}
      {...rest}
      sx={{
        px: { xs: 2, sm: 2.5 },
        py: { xs: 1.5, sm: 2.5 },
        minHeight: "100%",
        bgcolor: alpha(tokens.canvas, theme.palette.mode === "dark" ? 0.35 : 0.6),
      }}
    >
      <Stack spacing={2.5}>
        {/* Study shelf header & category tabs */}
        <Stack
          direction={{ xs: "column", sm: "row" }}
          alignItems={{ xs: "flex-start", sm: "center" }}
          justifyContent="space-between"
          spacing={1.25}
          sx={{
            pb: 1.5,
            borderBottom: `1px solid ${tokens.border}`,
          }}
        >
          <Stack direction="row" alignItems="center" spacing={1}>
            <BookInformation fontSize="small" sx={{ color: tokens.primary }} />
            <Typography variant="subtitle1" fontWeight={600} sx={{ color: tokens.textPrimary }}>
              {t("fileManager.bookshelfView")}
            </Typography>
            <Chip
              size="small"
              label={t("fileManager.bookshelfDocumentsCount", { count: categoryCounts.documents })}
              sx={{
                height: 22,
                fontSize: "0.75rem",
                fontVariantNumeric: "tabular-nums",
                bgcolor: alpha(tokens.primary, 0.1),
                color: tokens.primary,
              }}
            />
          </Stack>
          <Stack direction="row" spacing={0.75} useFlexGap sx={{ flexWrap: "wrap" }}>
            {CATEGORY_OPTIONS.map((opt) => {
              const active = category === opt;
              const count = categoryCounts[opt];
              return (
                <Chip
                  key={opt}
                  clickable
                  size="small"
                  variant={active ? "filled" : "outlined"}
                  color={active ? "primary" : "default"}
                  onClick={() => setCategory(opt)}
                  label={`${t(`fileManager.shelfFilter_${opt}`)} (${count})`}
                  sx={{
                    fontVariantNumeric: "tabular-nums",
                    borderColor: active ? tokens.primary : tokens.border,
                  }}
                />
              );
            })}
          </Stack>
        </Stack>

        {/* Continue reading strip */}
        {recentEntries.length > 0 && (
          <Box>
            <Stack direction="row" alignItems="center" spacing={0.75} sx={{ mb: 1.25 }}>
              <Book fontSize="small" sx={{ color: tokens.secondary }} />
              <Typography variant="body2" fontWeight={600} sx={{ color: tokens.textSecondary }}>
                {t("fileManager.continueReading")}
              </Typography>
            </Stack>
            <Box
              sx={{
                display: "grid",
                gridTemplateColumns: {
                  xs: "1fr",
                  sm: "repeat(auto-fill, minmax(240px, 1fr))",
                },
                gap: 1.5,
              }}
            >
              {recentEntries.map(({ file, progress }) => {
                const badge = formatReadingProgressBadge(progress);
                return (
                  <Paper
                    key={`resume-${file.id}`}
                    elevation={0}
                    onClick={() => dispatch(openFile(fmIndex, file))}
                    sx={{
                      p: 1.25,
                      borderRadius: 2,
                      border: `1px solid ${tokens.border}`,
                      bgcolor: tokens.surface,
                      cursor: "pointer",
                      display: "flex",
                      flexDirection: "column",
                      gap: 0.75,
                      transition: "border-color 150ms ease, background-color 150ms ease",
                      "&:hover": {
                        borderColor: tokens.primary,
                        bgcolor: tokens.sageHover,
                      },
                    }}
                  >
                    <Stack direction="row" alignItems="center" spacing={1}>
                      <FileSmallIcon file={file} selected={false} />
                      <Typography variant="body2" fontWeight={600} noWrap sx={{ flexGrow: 1 }}>
                        {file.name}
                      </Typography>
                      {badge && (
                        <Chip
                          size="small"
                          label={badge}
                          sx={{
                            height: 20,
                            fontSize: "0.6875rem",
                            fontVariantNumeric: "tabular-nums",
                            bgcolor: alpha(tokens.primary, 0.12),
                            color: tokens.primary,
                          }}
                        />
                      )}
                    </Stack>
                    {progress.chapterTitle && (
                      <Typography variant="caption" color="text.secondary" noWrap>
                        {progress.chapterTitle}
                      </Typography>
                    )}
                    <LinearProgress
                      variant="determinate"
                      value={Math.max(4, Math.min(100, progress.percent))}
                      sx={{
                        height: 3,
                        borderRadius: 2,
                        bgcolor: alpha(tokens.primary, 0.12),
                      }}
                    />
                  </Paper>
                );
              })}
            </Box>
          </Box>
        )}

        {/* Folders section */}
        {folders.length > 0 && (
          <Box>
            <Typography variant="body2" fontWeight={600} sx={{ mb: 1.25, color: tokens.textSecondary }}>
              {t("fileManager.folders")}
            </Typography>
            <Box
              sx={{
                display: "grid",
                gridTemplateColumns: "repeat(auto-fill, minmax(210px, 1fr))",
                gap: 1.5,
              }}
            >
              {folders.map((folder, idx) => (
                <DndWrappedFile
                  key={folder.id}
                  component={BookshelfCard}
                  search={search_params}
                  index={idx}
                  showThumb={false}
                  file={folder}
                />
              ))}
            </Box>
          </Box>
        )}

        {/* Books & Documents shelf */}
        {regularFiles.length > 0 && (
          <Box>
            {!mixedType && (
              <Typography variant="body2" fontWeight={600} sx={{ mb: 1.25, color: tokens.textSecondary }}>
                {t("fileManager.shelfLibraryItems")}
              </Typography>
            )}
            <Box
              sx={{
                display: "grid",
                gridTemplateColumns: {
                  xs: "repeat(auto-fill, minmax(170px, 1fr))",
                  md: "repeat(auto-fill, minmax(215px, 1fr))",
                },
                gap: 2,
              }}
            >
              {regularFiles.map((file, idx) => (
                <DndWrappedFile
                  key={file.id}
                  component={BookshelfCard}
                  search={search_params}
                  index={folders.length + idx}
                  showThumb={showThumb}
                  file={file}
                />
              ))}
              {placeholders.map((ph, idx) => (
                <DndWrappedFile
                  key={ph.id}
                  component={BookshelfCard}
                  search={search_params}
                  index={folders.length + regularFiles.length + idx}
                  showThumb={showThumb}
                  file={ph}
                />
              ))}
            </Box>
          </Box>
        )}

        {filteredFiles.length === 0 && (
          <Paper
            elevation={0}
            sx={{
              p: 4,
              borderRadius: 2,
              border: `1px dashed ${tokens.borderStrong}`,
              bgcolor: tokens.surface,
              textAlign: "center",
            }}
          >
            <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }}>
              {t("fileManager.shelfEmptyFiltered")}
            </Typography>
            {category !== "all" && (
              <Button size="small" variant="outlined" onClick={() => setCategory("all")}>
                {t("fileManager.shelfFilter_all")}
              </Button>
            )}
          </Paper>
        )}
      </Stack>
    </Box>
  );
});

export default BookshelfView;
