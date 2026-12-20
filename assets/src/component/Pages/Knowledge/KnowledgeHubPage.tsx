import {
  alpha,
  Box,
  Button,
  Chip,
  CircularProgress,
  Container,
  Grid,
  IconButton,
  LinearProgress,
  Paper,
  Stack,
  Tab,
  Tabs,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import React, { lazy, Suspense, useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate, useSearchParams } from "react-router-dom";
import { getFileInfo } from "../../../api/api.ts";
import { FileType } from "../../../api/explorer.ts";
import { DocGraphResponse, sendGetDocumentGraph } from "../../../api/extDocs.ts";
import { ReadingHubResponse, sendGetReadingHub } from "../../../api/extReading.ts";
import { sendListStarredFiles, sendUnstarFiles, StarredFileItemDTO } from "../../../api/extStars.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { openViewers } from "../../../redux/thunks/viewer.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { sizeToString } from "../../../util";
import TimeBadge from "../../Common/TimeBadge.tsx";
import FileSmallIcon from "../../FileManager/Explorer/FileSmallIcon.tsx";
import { FileManagerIndex } from "../../FileManager/FileManager.tsx";
import Archive from "../../Icons/Archive.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import Open from "../../Icons/Open.tsx";
import StarFilled from "../../Icons/StarFilled.tsx";
import PageContainer from "../PageContainer.tsx";
import PageHeader from "../PageHeader.tsx";
import KnowledgeAnnotationsTab from "./KnowledgeAnnotationsTab.tsx";
import KnowledgeGraphTab from "./KnowledgeGraphTab.tsx";
import KnowledgeOfflineTab from "./KnowledgeOfflineTab.tsx";
import {
  deriveHomeFolderPath,
  formatReadingKindLabel,
  KnowledgeTabId,
  parseKnowledgeTab,
} from "./knowledgeLogic.ts";

const ExportKnowledgeVaultDialog = lazy(() => import("./ExportKnowledgeVaultDialog.tsx"));

const KnowledgeHubPage: React.FC = () => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const navigate = useNavigate();
  const theme = useTheme();
  const mode = theme.palette.mode;
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const tokens = useMemo(() => getPageNestTokens(mode), [mode]);
  const [searchParams, setSearchParams] = useSearchParams();

  const activeTab: KnowledgeTabId = parseKnowledgeTab(searchParams.get("tab"));

  const [hub, setHub] = useState<ReadingHubResponse | null>(null);
  const [starred, setStarred] = useState<StarredFileItemDTO[]>([]);
  const [starredTotal, setStarredTotal] = useState(0);
  const [graph, setGraph] = useState<DocGraphResponse | null>(null);

  const [loadingOverview, setLoadingOverview] = useState(false);
  const [loadingGraph, setLoadingGraph] = useState(false);
  const [unstarringId, setUnstarringId] = useState<string | null>(null);
  const [exportOpen, setExportOpen] = useState(false);

  const loadOverview = useCallback(async () => {
    setLoadingOverview(true);
    try {
      const [hubRes, starRes] = await Promise.all([
        dispatch(sendGetReadingHub(24)),
        dispatch(sendListStarredFiles({ page: 1, page_size: 48, sort: "updated_at", order: "desc" })),
      ]);
      setHub(hubRes);
      setStarred(starRes.items ?? []);
      setStarredTotal(starRes.total ?? 0);
    } catch {
      setHub(null);
      setStarred([]);
      setStarredTotal(0);
    } finally {
      setLoadingOverview(false);
    }
  }, [dispatch]);

  const loadGraph = useCallback(async () => {
    setLoadingGraph(true);
    try {
      const res = await dispatch(sendGetDocumentGraph(true));
      setGraph(res);
    } catch {
      setGraph(null);
    } finally {
      setLoadingGraph(false);
    }
  }, [dispatch]);

  useEffect(() => {
    void loadOverview();
    void loadGraph();
  }, [loadOverview, loadGraph]);

  const handleTabChange = (_e: React.SyntheticEvent, nextTab: KnowledgeTabId) => {
    const next = new URLSearchParams(searchParams);
    if (nextTab === "overview") {
      next.delete("tab");
    } else {
      next.set("tab", nextTab);
    }
    setSearchParams(next, { replace: true });
  };

  const handleLocateFolder = useCallback(
    (params: { parentUri?: string; virtualPath?: string; fileUri?: string }) => {
      if (params.parentUri) {
        navigate(deriveHomeFolderPath(params.parentUri, params.virtualPath));
        return;
      }
      if (params.virtualPath) {
        navigate(deriveHomeFolderPath(undefined, params.virtualPath));
        return;
      }
      if (params.fileUri && params.fileUri.startsWith("cloudreve://my")) {
        const rawPath = decodeURIComponent(params.fileUri.slice("cloudreve://my".length));
        navigate(deriveHomeFolderPath(undefined, rawPath));
        return;
      }
      navigate("/home");
    },
    [navigate],
  );

  const handleOpenFile = useCallback(
    async (params: { fileUri?: string; virtualPath?: string; name?: string }) => {
      if (params.fileUri) {
        try {
          const info = await dispatch(getFileInfo({ uri: params.fileUri }, true));
          if (info.type === FileType.folder) {
            navigate(`/home?path=${encodeURIComponent(info.path)}`);
            return;
          }
          dispatch(openViewers(FileManagerIndex.main, info));
          return;
        } catch {
          // Fall back to opening the parent folder.
        }
      }
      handleLocateFolder(params);
    },
    [dispatch, navigate, handleLocateFolder],
  );

  const handleUnstar = useCallback(
    async (item: StarredFileItemDTO) => {
      setUnstarringId(item.id);
      try {
        await dispatch(sendUnstarFiles({ file_id: item.id }));
        setStarred((prev) => prev.filter((x) => x.id !== item.id));
        setStarredTotal((prev) => Math.max(0, prev - 1));
        setHub((prev) =>
          prev
            ? {
                ...prev,
                stats: { ...prev.stats, starred_count: Math.max(0, prev.stats.starred_count - 1) },
              }
            : prev,
        );
        enqueueSnackbar({
          message: t("knowledge.starredRemoved", {
            defaultValue: "Removed {{count}} item(s) from starred",
            count: 1,
          }),
          variant: "success",
        });
      } catch {
        // Handled by global snackbar.
      } finally {
        setUnstarringId(null);
      }
    },
    [dispatch, t],
  );

  const handleRefresh = useCallback(() => {
    void loadOverview();
    void loadGraph();
  }, [loadOverview, loadGraph]);

  const kindColor = (kind: string) => {
    switch (kind) {
      case "pdf":
        return mode === "dark" ? "#73A9C6" : "#34627A";
      case "epub":
        return mode === "dark" ? "#D29B78" : "#8C5A3C";
      case "video":
        return mode === "dark" ? "#E0A44B" : "#B3741A";
      case "audio":
        return mode === "dark" ? "#7FB3B3" : "#3E6B6B";
      default:
        return tokens.primary;
    }
  };

  const kpis = [
    {
      label: t("knowledge.kpiReading", { defaultValue: "In Progress" }),
      value: hub?.stats.in_progress_count ?? 0,
      accent: tokens.primary,
    },
    {
      label: t("knowledge.kpiAnnotations", { defaultValue: "Highlights & Notes" }),
      value: hub?.stats.total_annotations ?? 0,
      accent: mode === "dark" ? "#E0A44B" : "#B3741A",
    },
    {
      label: t("knowledge.kpiStarred", { defaultValue: "Starred" }),
      value: hub?.stats.starred_count ?? starredTotal,
      accent: mode === "dark" ? "#D8A959" : "#9A6B1A",
    },
    {
      label: t("knowledge.kpiLinks", { defaultValue: "Bi-Links" }),
      value: graph?.stats.total_links ?? 0,
      accent: mode === "dark" ? "#73A9C6" : "#34627A",
    },
  ];

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <PageHeader
          title={t("navbar.knowledgeHub", { defaultValue: "Knowledge Hub" })}
          loading={loadingOverview || loadingGraph}
          onRefresh={handleRefresh}
          secondaryAction={
            <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap alignItems="center">
              <Button
                variant="contained"
                disableElevation
                size="small"
                startIcon={<Archive fontSize="small" />}
                onClick={() => setExportOpen(true)}
                data-testid="open-export-vault-dialog"
              >
                {t("knowledgeExport.buttonLabel", { defaultValue: "Export Vault (.zip)" })}
              </Button>
              <Button variant="outlined" size="small" onClick={() => navigate("/home")}>
                {t("knowledge.backToDrive", { defaultValue: "Back to Files" })}
              </Button>
            </Stack>
          }
        />

        <Typography
          variant="body2"
          color="text.secondary"
          sx={{
            mt: -2.5,
            mb: 2.5,
            maxWidth: 680,
            display: { xs: activeTab === "overview" ? "block" : "none", sm: "block" },
          }}
        >
          {t("knowledge.subtitle", {
            defaultValue:
              "Continue reading across devices, browse every highlight and note in one stream, and explore how your Markdown notes connect.",
          })}
        </Typography>

        {/* Compact editorial KPI cards */}
        <Grid
          container
          spacing={1.5}
          sx={{
            mb: 2.5,
            display: { xs: activeTab === "overview" ? "flex" : "none", sm: "flex" },
          }}
        >
          {kpis.map((kpi) => (
            <Grid item xs={6} sm={3} key={kpi.label}>
              <Paper
                elevation={0}
                sx={{
                  px: { xs: 1.75, sm: 2.25 },
                  py: { xs: 1.5, sm: 1.75 },
                  borderRadius: 2.5,
                  border: `1px solid ${tokens.border}`,
                  bgcolor: tokens.surface,
                  display: "flex",
                  flexDirection: "column",
                  gap: 0.4,
                }}
              >
                <Typography variant="caption" color="text.secondary" fontWeight={500} noWrap>
                  {kpi.label}
                </Typography>
                <Typography
                  variant="h5"
                  sx={{
                    fontWeight: 600,
                    fontVariantNumeric: "tabular-nums",
                    color: kpi.accent,
                    fontSize: { xs: "1.4rem", sm: "1.7rem" },
                    lineHeight: 1.15,
                  }}
                >
                  {kpi.value}
                </Typography>
              </Paper>
            </Grid>
          ))}
        </Grid>

        {/* Hub tabs */}
        <Box sx={{ borderBottom: `1px solid ${tokens.border}`, mb: { xs: 2, sm: 3 } }}>
          <Tabs
            value={activeTab}
            onChange={handleTabChange}
            variant={isMobile ? "scrollable" : "standard"}
            scrollButtons={false}
            allowScrollButtonsMobile={false}
            aria-label={t("navbar.knowledgeHub", { defaultValue: "Knowledge Hub" })}
            sx={{
              "& .MuiTab-root": {
                minWidth: { xs: "auto", sm: 90 },
                px: { xs: 1.25, sm: 2 },
                fontSize: { xs: "0.78rem", sm: "0.875rem" },
                whiteSpace: "nowrap",
              },
            }}
          >
            <Tab
              value="overview"
              label={t("knowledge.tabOverview", { defaultValue: "Continue & Starred" })}
            />
            <Tab
              value="annotations"
              label={t("knowledge.tabAnnotations", { defaultValue: "Highlights & Notes" })}
            />
            <Tab
              value="graph"
              label={t("knowledge.tabGraph", { defaultValue: "Link Graph" })}
            />
            <Tab
              value="offline"
              label={t("offlinePack.tabLabel", { defaultValue: "Offline Pack" })}
            />
          </Tabs>
        </Box>

        {/* Tab 1: Continue Reading & Starred */}
        {activeTab === "overview" && (
          <Stack spacing={4}>
            <Box>
              <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ mb: 1.75 }}>
                <Typography variant="h6" fontWeight={600}>
                  {t("knowledge.continueReadingTitle", { defaultValue: "Continue Reading & Watching" })}
                </Typography>
                {hub?.continue_reading && (
                  <Chip
                    size="small"
                    variant="outlined"
                    label={hub.continue_reading.length}
                    sx={{ fontVariantNumeric: "tabular-nums" }}
                  />
                )}
              </Stack>

              {loadingOverview && !hub ? (
                <Stack alignItems="center" sx={{ py: 5 }}>
                  <CircularProgress size={24} />
                </Stack>
              ) : !hub || hub.continue_reading.length === 0 ? (
                <Paper
                  elevation={0}
                  sx={{
                    py: 5,
                    px: 3,
                    textAlign: "center",
                    borderRadius: 2.5,
                    border: `1px dashed ${tokens.borderStrong}`,
                    bgcolor: tokens.surface,
                  }}
                >
                  <Typography variant="body2" color="text.secondary">
                    {t("knowledge.continueEmpty", {
                      defaultValue: "No active reading or playback progress yet. Open any Markdown, PDF, EPUB, or video file to sync automatically.",
                    })}
                  </Typography>
                </Paper>
              ) : (
                <Grid container spacing={1.75}>
                  {hub.continue_reading.map((item) => {
                    const accent = kindColor(item.kind);
                    return (
                      <Grid item xs={12} sm={6} md={4} lg={3} key={item.file_id}>
                        <Paper
                          elevation={0}
                          sx={{
                            height: "100%",
                            borderRadius: 2.5,
                            border: `1px solid ${tokens.border}`,
                            bgcolor: tokens.surface,
                            overflow: "hidden",
                            display: "flex",
                            flexDirection: "column",
                            transition: "border-color 140ms ease, box-shadow 140ms ease",
                            "&:hover": {
                              borderColor: tokens.borderStrong,
                              boxShadow:
                                mode === "dark"
                                  ? "0 8px 20px rgba(0,0,0,0.28)"
                                  : "0 8px 20px rgba(28,33,30,0.06)",
                            },
                          }}
                        >
                          <Box sx={{ p: 2, flexGrow: 1, display: "flex", flexDirection: "column", gap: 1 }}>
                            <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                              <Chip
                                size="small"
                                label={formatReadingKindLabel(item.kind)}
                                sx={{
                                  height: 20,
                                  fontSize: "0.68rem",
                                  fontWeight: 700,
                                  letterSpacing: "0.04em",
                                  bgcolor: alpha(accent, 0.14),
                                  color: accent,
                                }}
                              />
                              <Typography
                                variant="caption"
                                fontWeight={600}
                                sx={{ color: accent, fontVariantNumeric: "tabular-nums" }}
                              >
                                {item.percent}%
                              </Typography>
                            </Stack>

                            <Typography
                              variant="subtitle2"
                              fontWeight={600}
                              sx={{
                                fontFamily:
                                  item.kind === "video"
                                    ? undefined
                                    : '"Georgia", "Noto Serif SC", "Songti SC", serif',
                                display: "-webkit-box",
                                WebkitLineClamp: 2,
                                WebkitBoxOrient: "vertical",
                                overflow: "hidden",
                                lineHeight: 1.38,
                                cursor: "pointer",
                              }}
                              onClick={() =>
                                void handleOpenFile({
                                  fileUri: item.file_uri,
                                  virtualPath: item.virtual_path,
                                  name: item.file_name,
                                })
                              }
                            >
                              {item.file_name || item.file_id}
                            </Typography>

                            {item.location_summary && (
                              <Typography variant="caption" color="text.secondary" noWrap>
                                {item.location_summary}
                              </Typography>
                            )}

                            <Box sx={{ mt: "auto", pt: 0.75 }}>
                              <LinearProgress
                                variant="determinate"
                                value={Math.max(2, Math.min(100, item.percent))}
                                sx={{
                                  height: 5,
                                  borderRadius: 999,
                                  bgcolor: alpha(accent, 0.14),
                                  "& .MuiLinearProgress-bar": {
                                    borderRadius: 999,
                                    bgcolor: accent,
                                  },
                                }}
                              />
                            </Box>
                          </Box>

                          <Stack
                            direction="row"
                            alignItems="center"
                            justifyContent="space-between"
                            sx={{
                              px: 2,
                              py: 1,
                              borderTop: `1px solid ${tokens.border}`,
                              bgcolor: tokens.surfaceSubtle,
                            }}
                          >
                            <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                              {new Date(item.updatedAt).toLocaleDateString()}
                            </Typography>
                            <Stack direction="row" spacing={0.5}>
                              <Tooltip title={t("knowledge.openDocument", { defaultValue: "Open" })}>
                                <IconButton
                                  size="small"
                                  onClick={() =>
                                    void handleOpenFile({
                                      fileUri: item.file_uri,
                                      virtualPath: item.virtual_path,
                                      name: item.file_name,
                                    })
                                  }
                                >
                                  <Open fontSize="small" />
                                </IconButton>
                              </Tooltip>
                              <Tooltip title={t("knowledge.locateFolder", { defaultValue: "Locate" })}>
                                <IconButton
                                  size="small"
                                  onClick={() =>
                                    handleLocateFolder({
                                      parentUri: item.parent_uri,
                                      virtualPath: item.virtual_path,
                                      fileUri: item.file_uri,
                                    })
                                  }
                                >
                                  <FolderOutlined fontSize="small" />
                                </IconButton>
                              </Tooltip>
                            </Stack>
                          </Stack>
                        </Paper>
                      </Grid>
                    );
                  })}
                </Grid>
              )}
            </Box>

            <Box>
              <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ mb: 1.75 }}>
                <Typography variant="h6" fontWeight={600}>
                  {t("knowledge.starredSectionTitle", { defaultValue: "Starred Files" })}
                </Typography>
                <Chip
                  size="small"
                  variant="outlined"
                  label={starredTotal}
                  sx={{ fontVariantNumeric: "tabular-nums" }}
                />
              </Stack>

              {starred.length === 0 ? (
                <Paper
                  elevation={0}
                  sx={{
                    py: 5,
                    px: 3,
                    textAlign: "center",
                    borderRadius: 2.5,
                    border: `1px dashed ${tokens.borderStrong}`,
                    bgcolor: tokens.surface,
                  }}
                >
                  <Typography variant="body2" color="text.secondary">
                    {t("knowledge.starredEmpty", {
                      defaultValue: "No starred files yet. Select any file or folder in your Drive and press S (or use the context menu) to pin it here.",
                    })}
                  </Typography>
                </Paper>
              ) : (
                <Paper
                  elevation={0}
                  sx={{
                    borderRadius: 2.5,
                    border: `1px solid ${tokens.border}`,
                    bgcolor: tokens.surface,
                    overflow: "hidden",
                  }}
                >
                  {starred.map((item, idx) => (
                    <Stack
                      key={item.id}
                      direction={{ xs: "column", sm: "row" }}
                      alignItems={{ xs: "flex-start", sm: "center" }}
                      justifyContent="space-between"
                      spacing={1}
                      sx={{
                        px: { xs: 1.75, sm: 2.25 },
                        py: 1.25,
                        borderTop: idx > 0 ? `1px solid ${tokens.border}` : "none",
                        "&:hover": { bgcolor: tokens.sageHover },
                      }}
                    >
                      <Stack
                        direction="row"
                        spacing={1.25}
                        alignItems="center"
                        sx={{ minWidth: 0, flex: 1, cursor: "pointer" }}
                        onClick={() => {
                          if (item.type === FileType.folder) {
                            navigate(`/home?path=${encodeURIComponent(item.path)}`);
                          } else {
                            dispatch(openViewers(FileManagerIndex.main, item));
                          }
                        }}
                      >
                        <Box sx={{ flexShrink: 0 }}>
                          <FileSmallIcon variant="list" file={item} />
                        </Box>
                        <Box sx={{ minWidth: 0, flex: 1 }}>
                          <Typography variant="body2" fontWeight={600} noWrap>
                            {item.name}
                          </Typography>
                          <Typography variant="caption" color="text.secondary" noWrap sx={{ display: "block", fontFamily: "monospace" }}>
                            {item.virtual_path}
                          </Typography>
                        </Box>
                      </Stack>

                      <Stack direction="row" spacing={1.25} alignItems="center" flexShrink={0} sx={{ alignSelf: { xs: "flex-end", sm: "center" } }}>
                        <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                          {item.type === FileType.folder ? t("fileManager.folder") : sizeToString(item.size)}
                        </Typography>
                        <Box sx={{ display: { xs: "none", md: "block" } }}>
                          <TimeBadge variant="caption" datetime={item.updated_at} />
                        </Box>
                        <Tooltip title={t("knowledge.openDocument", { defaultValue: "Open" })}>
                          <IconButton
                            size="small"
                            onClick={() => {
                              if (item.type === FileType.folder) {
                                navigate(`/home?path=${encodeURIComponent(item.path)}`);
                              } else {
                                dispatch(openViewers(FileManagerIndex.main, item));
                              }
                            }}
                          >
                            <Open fontSize="small" />
                          </IconButton>
                        </Tooltip>
                        <Tooltip title={t("knowledge.locateFolder", { defaultValue: "Locate" })}>
                          <IconButton
                            size="small"
                            onClick={() =>
                              handleLocateFolder({
                                parentUri: item.parent_uri,
                                virtualPath: item.virtual_path,
                              })
                            }
                          >
                            <FolderOutlined fontSize="small" />
                          </IconButton>
                        </Tooltip>
                        <Tooltip title={t("knowledge.unstarAction", { defaultValue: "Remove Star" })}>
                          <IconButton
                            size="small"
                            disabled={unstarringId === item.id}
                            onClick={() => void handleUnstar(item)}
                          >
                            <StarFilled fontSize="small" sx={{ color: "warning.main" }} />
                          </IconButton>
                        </Tooltip>
                      </Stack>
                    </Stack>
                  ))}
                </Paper>
              )}
            </Box>
          </Stack>
        )}

        {/* Tab 2: Highlights & Annotations Stream */}
        {activeTab === "annotations" && (
          <KnowledgeAnnotationsTab
            onOpenFile={(p) => void handleOpenFile(p)}
            onLocateFolder={handleLocateFolder}
          />
        )}

        {/* Tab 3: Bi-directional Link Graph */}
        {activeTab === "graph" && (
          <KnowledgeGraphTab
            graph={graph}
            loading={loadingGraph}
            onRefresh={() => void loadGraph()}
            onOpenFile={(p) => void handleOpenFile(p)}
            onLocateFolder={handleLocateFolder}
          />
        )}

        {/* Tab 4: Offline Reading Pack */}
        {activeTab === "offline" && (
          <KnowledgeOfflineTab
            starredFiles={starred}
            onOpenFile={(p) => void handleOpenFile(p)}
            onLocateFolder={handleLocateFolder}
          />
        )}
      </Container>
      {exportOpen && (
        <Suspense fallback={null}>
          <ExportKnowledgeVaultDialog open={exportOpen} onClose={() => setExportOpen(false)} />
        </Suspense>
      )}
    </PageContainer>
  );
};

export default KnowledgeHubPage;
