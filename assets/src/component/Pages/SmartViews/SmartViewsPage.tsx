import {
  alpha,
  Box,
  Button,
  Chip,
  CircularProgress,
  Container,
  Divider,
  IconButton,
  List,
  ListItem,
  ListItemButton,
  ListItemText,
  Pagination,
  Paper,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate, useParams } from "react-router-dom";
import {
  SearchFileItem,
  SearchStats,
  sendDeleteSmartView,
  sendGetSearchStats,
  sendListSmartViewFiles,
  sendListSmartViews,
  sendTriggerSearchReindex,
  sendUpdateSmartView,
  SmartViewDTO,
} from "../../../api/extSearch.ts";
import { increaseSmartViewGeneration } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { Viewers } from "../../../redux/siteConfigSlice.ts";
import { confirmOperation } from "../../../redux/thunks/dialog.ts";
import { builtInViewers, openViewers } from "../../../redux/thunks/viewer.ts";
import { sizeToString } from "../../../util";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import FileIcon from "../../FileManager/Explorer/FileIcon.tsx";
import { FileManagerIndex } from "../../FileManager/FileManager.tsx";
import { parseSnippetSegments } from "../../FileManager/Search/fullTextHighlight.ts";
import Add from "../../Icons/Add.tsx";
import ArrowClockwise from "../../Icons/ArrowClockwise.tsx";
import Broom from "../../Icons/Broom.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import Edit from "../../Icons/Edit.tsx";
import Filter from "../../Icons/Filter.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import PinOutlined from "../../Icons/PinOutlined.tsx";
import Sparkle from "../../Icons/Sparkle.tsx";
import PageContainer from "../PageContainer.tsx";
import PageHeader from "../PageHeader.tsx";
import SmartViewDialog from "./SmartViewDialog.tsx";

const SmartViewsPage = () => {
  const { t } = useTranslation("application");
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const dispatch = useAppDispatch();
  const navigate = useNavigate();
  const { id: routeViewId } = useParams();

  const smartViewGeneration = useAppSelector((s) => s.globalState.smartViewGeneration ?? 0);

  const [views, setViews] = useState<SmartViewDTO[]>([]);
  const [viewsLoading, setViewsLoading] = useState(true);
  const [filesLoading, setFilesLoading] = useState(false);
  const [files, setFiles] = useState<SearchFileItem[]>([]);
  const [totalFiles, setTotalFiles] = useState(0);
  const [page, setPage] = useState(1);
  const pageSize = 20;

  const [stats, setStats] = useState<SearchStats | null>(null);
  const [reindexing, setReindexing] = useState(false);

  const [dialogOpen, setDialogOpen] = useState(false);
  const [editingView, setEditingView] = useState<SmartViewDTO | null>(null);

  const loadStats = useCallback(async () => {
    try {
      const res = await dispatch(sendGetSearchStats());
      setStats(res);
    } catch {
      // Ignore stats error so main view still loads.
    }
  }, [dispatch]);

  const loadViews = useCallback(async () => {
    setViewsLoading(true);
    try {
      const res = await dispatch(sendListSmartViews());
      setViews(res.items ?? []);
    } finally {
      setViewsLoading(false);
    }
  }, [dispatch]);

  useEffect(() => {
    loadViews();
    loadStats();
  }, [loadViews, loadStats, smartViewGeneration]);

  useEffect(() => {
    if (!stats?.reindexing) return undefined;
    const timer = window.setInterval(() => {
      loadStats();
    }, 1500);
    return () => window.clearInterval(timer);
  }, [stats?.reindexing, loadStats]);

  const activeViewId = useMemo(() => {
    if (routeViewId && views.some((v) => v.id === routeViewId)) {
      return routeViewId;
    }
    return views[0]?.id ?? "";
  }, [routeViewId, views]);

  const activeView = useMemo(
    () => views.find((v) => v.id === activeViewId) ?? null,
    [views, activeViewId],
  );

  const loadFiles = useCallback(
    async (viewId: string, targetPage: number) => {
      if (!viewId) {
        setFiles([]);
        setTotalFiles(0);
        return;
      }
      setFilesLoading(true);
      try {
        const res = await dispatch(sendListSmartViewFiles(viewId, targetPage, pageSize));
        setFiles(res.items ?? []);
        setTotalFiles(res.total ?? 0);
      } finally {
        setFilesLoading(false);
      }
    },
    [dispatch],
  );

  useEffect(() => {
    setPage(1);
  }, [activeViewId]);

  useEffect(() => {
    if (activeViewId) {
      loadFiles(activeViewId, page);
    }
  }, [activeViewId, page, loadFiles]);

  const handleSelectView = (id: string) => {
    navigate(`/smart-views/${encodeURIComponent(id)}`);
  };

  const handleReindex = async () => {
    setReindexing(true);
    try {
      const res = await dispatch(sendTriggerSearchReindex());
      if (res.stats) {
        setStats(res.stats);
      }
      enqueueSnackbar(
        res.started
          ? t("smartViews.reindexStarted")
          : t("smartViews.reindexAlreadyRunning"),
        { variant: "info", action: DefaultCloseAction },
      );
    } finally {
      setReindexing(false);
    }
  };

  const handleTogglePin = async (view: SmartViewDTO) => {
    if (view.is_preset) return;
    try {
      await dispatch(sendUpdateSmartView(view.id, { pinned: !view.pinned }));
      dispatch(increaseSmartViewGeneration());
      loadViews();
    } catch {
      // Handled by request layer.
    }
  };

  const handleDeleteView = (view: SmartViewDTO) => {
    if (view.is_preset) return;
    dispatch(confirmOperation(t("smartViews.deleteConfirm", { name: view.name }))).then(async () => {
      try {
        await dispatch(sendDeleteSmartView(view.id));
        dispatch(increaseSmartViewGeneration());
        enqueueSnackbar(t("smartViews.deletedSuccess"), {
          variant: "success",
          action: DefaultCloseAction,
        });
        if (activeViewId === view.id) {
          navigate("/smart-views");
        }
        loadViews();
      } catch {
        // Handled by request layer.
      }
    });
  };

  const getFileExt = (name: string) => {
    const idx = name.lastIndexOf(".");
    return idx > 0 ? name.slice(idx + 1).toLowerCase() : "";
  };

  const handleOpenItem = (item: SearchFileItem) => {
    const ext = getFileExt(item.name);
    const options = Viewers[ext];
    const targetHome = `/home?path=${encodeURIComponent(item.parent_uri)}`;
    if (!options || options.length === 0) {
      navigate(targetHome);
      return;
    }
    if (options.every((v) => v.id === builtInViewers.image)) {
      navigate(targetHome);
      return;
    }
    dispatch(openViewers(FileManagerIndex.main, item));
  };

  const formatViewName = (view: SmartViewDTO) => {
    if (view.is_preset) {
      return t(`smartViews.presets.${view.id}`, { defaultValue: view.name });
    }
    return view.name;
  };

  const filterSummaryTokens = useMemo(() => {
    if (!activeView) return [];
    const q = activeView.query;
    const tokens: string[] = [];
    if (q.keyword) {
      tokens.push(
        q.full_text
          ? `${t("smartViews.tokenFullText")}: "${q.keyword}"`
          : `${t("smartViews.tokenKeyword")}: "${q.keyword}"`,
      );
    }
    if (q.category) {
      tokens.push(t(`smartViews.category${q.category[0].toUpperCase()}${q.category.slice(1)}`, { defaultValue: q.category }));
    }
    if (q.extensions && q.extensions.length > 0) {
      tokens.push(q.extensions.map((e) => `.${e}`).join(" "));
    }
    if (q.min_size && q.min_size > 0) {
      tokens.push(`≥ ${sizeToString(q.min_size)}`);
    }
    if (q.max_size && q.max_size > 0) {
      tokens.push(`≤ ${sizeToString(q.max_size)}`);
    }
    if (q.modified_days && q.modified_days > 0) {
      tokens.push(t("smartViews.lastNDays", { days: q.modified_days }));
    }
    if (q.tags && q.tags.length > 0) {
      tokens.push(q.tags.map((tag) => `#${tag}`).join(" "));
    }
    const metaEntries = { ...(q.metadata ?? {}) };
    if (q.metadata_key) {
      metaEntries[q.metadata_key] = q.metadata_value ?? "";
    }
    for (const [k, v] of Object.entries(metaEntries)) {
      const shortKey = k.replace(/^ext:meta:/, "");
      tokens.push(v ? `${shortKey}: ${v}` : shortKey);
    }
    return tokens;
  }, [activeView, t]);

  const totalPages = Math.max(1, Math.ceil(totalFiles / pageSize));

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <PageHeader
          title={t("smartViews.pageTitle")}
          loading={viewsLoading || filesLoading}
          onRefresh={() => {
            loadViews();
            loadStats();
            if (activeViewId) loadFiles(activeViewId, page);
          }}
          secondaryAction={
            <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
              {stats && (
                <Chip
                  size="small"
                  variant="outlined"
                  icon={
                    stats.reindexing ? (
                      <CircularProgress size={12} color="inherit" />
                    ) : (
                      <Sparkle sx={{ fontSize: 14 }} />
                    )
                  }
                  label={
                    stats.reindexing
                      ? t("fullTextSearch.indexingInProgress")
                      : t("fullTextSearch.indexedStatus", {
                          count: stats.indexed_count,
                          provider: stats.provider,
                        })
                  }
                  sx={{ fontVariantNumeric: "tabular-nums" }}
                />
              )}
              <Button
                size="small"
                variant="outlined"
                disabled={reindexing || Boolean(stats?.reindexing)}
                startIcon={<ArrowClockwise fontSize="small" />}
                onClick={handleReindex}
              >
                {t("fullTextSearch.reindexButton")}
              </Button>
              <Button
                size="small"
                variant="outlined"
                startIcon={<Broom fontSize="small" />}
                onClick={() => navigate("/duplicates")}
              >
                {t("navbar.duplicateCleaner")}
              </Button>
              <Button
                size="small"
                variant="contained"
                startIcon={<Add fontSize="small" />}
                onClick={() => {
                  setEditingView(null);
                  setDialogOpen(true);
                }}
              >
                {t("smartViews.createButton")}
              </Button>
            </Stack>
          }
        />

        <Box
          sx={{
            display: "grid",
            gridTemplateColumns: { xs: "1fr", md: "280px minmax(0, 1fr)" },
            gap: 2,
            alignItems: "start",
          }}
        >
        {/* Views Rail */}
        <Paper
          elevation={0}
          sx={{
            border: `1px solid ${theme.palette.divider}`,
            borderRadius: 2,
            overflow: "hidden",
            bgcolor: theme.palette.background.paper,
          }}
        >
          <Box sx={{ px: 2, py: 1.25, borderBottom: `1px solid ${theme.palette.divider}` }}>
            <Typography variant="overline" color="text.secondary" sx={{ fontWeight: 700, letterSpacing: "0.06em" }}>
              {t("smartViews.viewsListTitle")}
            </Typography>
          </Box>
          <List dense disablePadding sx={{ p: 0.75 }}>
            {views.map((view) => {
              const selected = view.id === activeViewId;
              return (
                <ListItem
                  key={view.id}
                  disablePadding
                  sx={{
                    display: "flex",
                    alignItems: "center",
                    borderRadius: 1.5,
                    bgcolor: selected
                      ? theme.palette.mode === "light"
                        ? "#EAF0EC"
                        : alpha(theme.palette.primary.main, 0.18)
                      : undefined,
                  }}
                >
                  <ListItemButton
                    selected={selected}
                    onClick={() => handleSelectView(view.id)}
                    sx={{
                      flexGrow: 1,
                      minWidth: 0,
                      borderRadius: 1.5,
                      pr: !view.is_preset ? 0.5 : 1.5,
                      "&.Mui-selected": {
                        bgcolor: "transparent",
                        color: "primary.main",
                        "&:hover": {
                          bgcolor: "transparent",
                        },
                      },
                    }}
                  >
                    <Box
                      sx={{
                        width: 8,
                        height: 8,
                        borderRadius: "50%",
                        bgcolor: view.color || theme.palette.primary.main,
                        mr: 1.25,
                        flexShrink: 0,
                      }}
                    />
                    <ListItemText
                      primary={formatViewName(view)}
                      secondary={view.is_preset ? t("smartViews.presetTag") : undefined}
                      slotProps={{
                        primary: { variant: "body2", fontWeight: selected ? 600 : 500, noWrap: true },
                        secondary: { variant: "caption" },
                      }}
                    />
                  </ListItemButton>
                  {!view.is_preset && (
                    <Stack direction="row" spacing={0.25} sx={{ pr: 0.75, flexShrink: 0 }}>
                      <Tooltip title={view.pinned ? t("smartViews.unpinAction") : t("smartViews.pinAction")}>
                        <IconButton size="small" onClick={() => handleTogglePin(view)}>
                          <PinOutlined
                            sx={{
                              fontSize: 15,
                              color: view.pinned ? "primary.main" : "text.disabled",
                            }}
                          />
                        </IconButton>
                      </Tooltip>
                      <IconButton
                        size="small"
                        onClick={() => {
                          setEditingView(view);
                          setDialogOpen(true);
                        }}
                      >
                        <Edit sx={{ fontSize: 15 }} />
                      </IconButton>
                      <IconButton size="small" onClick={() => handleDeleteView(view)}>
                        <DeleteOutlined sx={{ fontSize: 15 }} />
                      </IconButton>
                    </Stack>
                  )}
                </ListItem>
              );
            })}
          </List>
        </Paper>

        {/* Active View Results */}
        <Paper
          elevation={0}
          sx={{
            border: `1px solid ${theme.palette.divider}`,
            borderRadius: 2,
            overflow: "hidden",
            bgcolor: theme.palette.background.paper,
          }}
        >
          {activeView && (
            <Box
              sx={{
                px: 2.5,
                py: 1.75,
                borderBottom: `1px solid ${theme.palette.divider}`,
                display: "flex",
                flexWrap: "wrap",
                alignItems: "center",
                justifyContent: "space-between",
                gap: 1.5,
              }}
            >
              <Box>
                <Stack direction="row" spacing={1} alignItems="center">
                  <Filter sx={{ fontSize: 18, color: activeView.color || "primary.main" }} />
                  <Typography variant="subtitle1" fontWeight={700}>
                    {formatViewName(activeView)}
                  </Typography>
                  <Chip
                    size="small"
                    label={t("smartViews.resultCount", { count: totalFiles })}
                    sx={{ fontVariantNumeric: "tabular-nums" }}
                  />
                </Stack>
                {filterSummaryTokens.length > 0 && (
                  <Stack direction="row" spacing={0.75} flexWrap="wrap" sx={{ mt: 1 }}>
                    {filterSummaryTokens.map((tok, idx) => (
                      <Chip key={idx} size="small" variant="outlined" label={tok} />
                    ))}
                  </Stack>
                )}
              </Box>
              <Stack direction="row" spacing={1}>
                <Button
                  size="small"
                  variant="outlined"
                  startIcon={activeView.is_preset ? <Add fontSize="small" /> : <Edit fontSize="small" />}
                  onClick={() => {
                    setEditingView(activeView);
                    setDialogOpen(true);
                  }}
                >
                  {activeView.is_preset
                    ? t("smartViews.saveAsCustom")
                    : t("smartViews.editRules")}
                </Button>
              </Stack>
            </Box>
          )}

          {filesLoading ? (
            <Box sx={{ py: 6, textAlign: "center" }}>
              <CircularProgress size={24} />
            </Box>
          ) : files.length === 0 ? (
            <Box sx={{ py: 6, px: 3, textAlign: "center" }}>
              <Typography variant="body2" color="text.secondary">
                {t("smartViews.emptyFiles")}
              </Typography>
            </Box>
          ) : isMobile ? (
            <Stack divider={<Divider />}>
              {files.map((item) => {
                const snippetSegs = parseSnippetSegments(item.snippet, item.snippet_text);
                return (
                  <Box
                    key={item.id}
                    onClick={() => handleOpenItem(item)}
                    sx={{ p: 1.5, cursor: "pointer" }}
                  >
                    <Stack direction="row" spacing={1.25} alignItems="flex-start">
                      <FileIcon
                        variant="default"
                        file={item}
                        sx={{ p: 0, pt: 0.25, flexShrink: 0 }}
                        iconProps={{ sx: { fontSize: 20, width: 22, height: 22 } }}
                      />
                      <Box sx={{ minWidth: 0, flexGrow: 1 }}>
                        <Typography variant="body2" fontWeight={600} noWrap>
                          {item.name}
                        </Typography>
                        {snippetSegs.length > 0 && (
                          <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 0.25 }}>
                            {snippetSegs.map((seg, i) =>
                              seg.highlighted ? (
                                <Box
                                  key={i}
                                  component="mark"
                                  sx={{
                                    bgcolor:
                                      theme.palette.mode === "light"
                                        ? "#EAF0EC"
                                        : alpha(theme.palette.primary.main, 0.25),
                                    color: "primary.main",
                                    px: 0.35,
                                    borderRadius: 0.5,
                                    fontWeight: 600,
                                  }}
                                >
                                  {seg.text}
                                </Box>
                              ) : (
                                <span key={i}>{seg.text}</span>
                              ),
                            )}
                          </Typography>
                        )}
                        <Stack
                          direction="row"
                          spacing={1}
                          alignItems="center"
                          justifyContent="space-between"
                          flexWrap="wrap"
                          useFlexGap
                          sx={{ mt: 1 }}
                        >
                          <Chip
                            size="small"
                            variant="outlined"
                            icon={<FolderOutlined sx={{ fontSize: 14 }} />}
                            label={item.parent_path || "/"}
                            onClick={(e) => {
                              e.stopPropagation();
                              navigate(`/home?path=${encodeURIComponent(item.parent_uri)}`);
                            }}
                            sx={{ maxWidth: 180 }}
                          />
                          <Typography
                            variant="caption"
                            color="text.secondary"
                            sx={{ fontVariantNumeric: "tabular-nums" }}
                          >
                            {sizeToString(item.size)} · <TimeBadge datetime={item.updated_at} variant="caption" />
                          </Typography>
                        </Stack>
                      </Box>
                    </Stack>
                  </Box>
                );
              })}
            </Stack>
          ) : (
            <TableContainer>
              <Table size="small">
                <TableHead>
                  <TableRow>
                    <TableCell>{t("smartViews.colName")}</TableCell>
                    <TableCell>{t("smartViews.colPath")}</TableCell>
                    <TableCell align="right">{t("smartViews.colSize")}</TableCell>
                    <TableCell align="right">{t("smartViews.colUpdated")}</TableCell>
                    <TableCell align="right">{t("smartViews.colActions")}</TableCell>
                  </TableRow>
                </TableHead>
                <TableBody>
                  {files.map((item) => {
                    const snippetSegs = parseSnippetSegments(item.snippet, item.snippet_text);
                    return (
                      <TableRow
                        key={item.id}
                        hover
                        sx={{ cursor: "pointer" }}
                        onClick={() => handleOpenItem(item)}
                      >
                        <TableCell>
                          <Stack direction="row" spacing={1.25} alignItems="flex-start">
                            <FileIcon
                              variant="default"
                              file={item}
                              sx={{ p: 0, pt: 0.25 }}
                              iconProps={{ sx: { fontSize: 20, width: 22, height: 22 } }}
                            />
                            <Box sx={{ minWidth: 0 }}>
                              <Typography variant="body2" fontWeight={600} noWrap>
                                {item.name}
                              </Typography>
                              {snippetSegs.length > 0 && (
                                <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 0.25 }}>
                                  {snippetSegs.map((seg, i) =>
                                    seg.highlighted ? (
                                      <Box
                                        key={i}
                                        component="mark"
                                        sx={{
                                          bgcolor:
                                            theme.palette.mode === "light"
                                              ? "#EAF0EC"
                                              : alpha(theme.palette.primary.main, 0.25),
                                          color: "primary.main",
                                          px: 0.35,
                                          borderRadius: 0.5,
                                          fontWeight: 600,
                                        }}
                                      >
                                        {seg.text}
                                      </Box>
                                    ) : (
                                      <span key={i}>{seg.text}</span>
                                    ),
                                  )}
                                </Typography>
                              )}
                            </Box>
                          </Stack>
                        </TableCell>
                        <TableCell>
                          <Tooltip title={t("navbar.openParentFolder")}>
                            <Chip
                              size="small"
                              variant="outlined"
                              icon={<FolderOutlined sx={{ fontSize: 14 }} />}
                              label={item.parent_path || "/"}
                              onClick={(e) => {
                                e.stopPropagation();
                                navigate(`/home?path=${encodeURIComponent(item.parent_uri)}`);
                              }}
                              sx={{ maxWidth: 220 }}
                            />
                          </Tooltip>
                        </TableCell>
                        <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap" }}>
                          {sizeToString(item.size)}
                        </TableCell>
                        <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap" }}>
                          <TimeBadge datetime={item.updated_at} variant="caption" />
                        </TableCell>
                        <TableCell align="right" onClick={(e) => e.stopPropagation()}>
                          <Tooltip title={t("navbar.openParentFolder")}>
                            <IconButton
                              size="small"
                              onClick={() => navigate(`/home?path=${encodeURIComponent(item.parent_uri)}`)}
                            >
                              <FolderOutlined fontSize="small" />
                            </IconButton>
                          </Tooltip>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </TableContainer>
          )}

          {totalPages > 1 && (
            <Box
              sx={{
                px: 2,
                py: 1.25,
                borderTop: `1px solid ${theme.palette.divider}`,
                display: "flex",
                justifyContent: "flex-end",
              }}
            >
              <Pagination
                size="small"
                count={totalPages}
                page={page}
                onChange={(_, nextPage) => setPage(nextPage)}
              />
            </Box>
          )}
        </Paper>
      </Box>

      </Container>

      <SmartViewDialog
        open={dialogOpen}
        onClose={() => setDialogOpen(false)}
        editingView={editingView}
        onSaved={(saved) => {
          loadViews();
          navigate(`/smart-views/${encodeURIComponent(saved.id)}`);
        }}
      />
    </PageContainer>
  );
};

export default SmartViewsPage;
