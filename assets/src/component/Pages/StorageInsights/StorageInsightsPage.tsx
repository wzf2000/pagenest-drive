import {
  alpha,
  Alert,
  Box,
  Button,
  Chip,
  Container,
  Grid,
  IconButton,
  LinearProgress,
  Paper,
  Skeleton,
  Stack,
  Tab,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Tabs,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router-dom";
import {
  sendGetStorageInsights,
  StorageInsightFileDTO,
  StorageInsightsResponse,
} from "../../../api/extStorageInsights.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { sizeToString } from "../../../util";
import TimeBadge from "../../Common/TimeBadge.tsx";
import BinFullOutlined from "../../Icons/BinFullOutlined.tsx";
import Broom from "../../Icons/Broom.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import Open from "../../Icons/Open.tsx";
import Shield from "../../Icons/Shield.tsx";
import PageContainer from "../PageContainer.tsx";
import PageHeader from "../PageHeader.tsx";
import {
  buildHomeLocationUrl,
  computeDonutSegments,
  computeQuotaRatio,
  formatSharePercent,
  formatShortVirtualParent,
  getCategoryColor,
} from "./storageInsightsLogic.ts";

const DONUT_SIZE = 160;
const DONUT_CENTER = DONUT_SIZE / 2;
const DONUT_RADIUS = 62;
const DONUT_STROKE = 19;

const StorageInsightsPage = () => {
  const { t } = useTranslation("application");
  const theme = useTheme();
  const mode = theme.palette.mode === "dark" ? "dark" : "light";
  const tokens = useMemo(() => getPageNestTokens(mode), [mode]);
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const dispatch = useAppDispatch();
  const navigate = useNavigate();

  const [loading, setLoading] = useState(true);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [data, setData] = useState<StorageInsightsResponse | null>(null);
  const [activeTab, setActiveTab] = useState<"top" | "cold">("top");
  const [hoveredCat, setHoveredCat] = useState<string | null>(null);

  const loadInsights = useCallback(async () => {
    setLoading(true);
    setErrorMsg(null);
    try {
      const res = await dispatch(sendGetStorageInsights());
      setData(res);
    } catch (err) {
      setErrorMsg(
        err instanceof Error && err.message
          ? err.message
          : t("storageInsights.loadFailed", { defaultValue: "Failed to load storage insights" }),
      );
    } finally {
      setLoading(false);
    }
  }, [dispatch, t]);

  useEffect(() => {
    void loadInsights();
  }, [loadInsights]);

  const categories = useMemo(
    () =>
      [...(data?.categories ?? [])].sort((a, b) => {
        if (b.bytes !== a.bytes) return b.bytes - a.bytes;
        return a.key.localeCompare(b.key);
      }),
    [data?.categories],
  );
  const donutSegments = useMemo(
    () => computeDonutSegments(categories, DONUT_RADIUS, mode),
    [categories, mode],
  );
  const maxFolderBytes = useMemo(
    () => Math.max(1, ...(data?.top_folders ?? []).map((f) => f.bytes)),
    [data?.top_folders],
  );
  const quotaRatio = useMemo(
    () => computeQuotaRatio(data?.used_bytes ?? 0, data?.quota_bytes ?? 0),
    [data?.used_bytes, data?.quota_bytes],
  );

  const categoryLabel = useCallback(
    (key: string) => {
      switch (key) {
        case "documents":
          return t("storageInsights.catDocuments", { defaultValue: "Documents" });
        case "photos":
          return t("storageInsights.catPhotos", { defaultValue: "Photos" });
        case "video":
          return t("storageInsights.catVideo", { defaultValue: "Video" });
        case "audio":
          return t("storageInsights.catAudio", { defaultValue: "Audio" });
        case "archives":
          return t("storageInsights.catArchives", { defaultValue: "Archives" });
        default:
          return t("storageInsights.catOther", { defaultValue: "Other" });
      }
    },
    [t],
  );

  const activeHovered = donutSegments.find((s) => s.key === hoveredCat) ?? null;

  const renderFileRows = (items: StorageInsightFileDTO[], isCold: boolean) => {
    if (items.length === 0) {
      return (
        <Box sx={{ py: 5, px: 2, textAlign: "center" }}>
          <Typography variant="body2" color="text.secondary">
            {isCold
              ? t("storageInsights.coldEmpty", {
                  defaultValue: "No stale large files found over {{days}} days.",
                  days: data?.cold_days ?? 180,
                })
              : t("storageInsights.topFilesEmpty", { defaultValue: "No active files indexed yet." })}
          </Typography>
        </Box>
      );
    }

    if (isMobile) {
      return (
        <Stack spacing={1.25} sx={{ p: 1.5 }}>
          {items.map((item) => (
            <Paper
              key={item.id}
              variant="outlined"
              sx={{
                p: 1.5,
                borderRadius: 2,
                borderColor: tokens.border,
                bgcolor: tokens.surface,
              }}
            >
              <Stack spacing={1}>
                <Box sx={{ display: "flex", justifyContent: "space-between", alignItems: "flex-start", gap: 1 }}>
                  <Box sx={{ minWidth: 0, flex: 1 }}>
                    <Typography variant="body2" fontWeight={600} sx={{ wordBreak: "break-word" }}>
                      {item.name}
                    </Typography>
                    <Typography variant="caption" color="text.secondary" noWrap sx={{ display: "block", mt: 0.25 }}>
                      {formatShortVirtualParent(item.virtual_path)}
                    </Typography>
                  </Box>
                  <Typography
                    variant="body2"
                    fontWeight={600}
                    sx={{ fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap", color: tokens.textPrimary }}
                  >
                    {sizeToString(item.size)}
                  </Typography>
                </Box>

                <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", flexWrap: "wrap", gap: 1 }}>
                  <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
                    <Chip
                      size="small"
                      label={categoryLabel(item.category)}
                      sx={{
                        height: 20,
                        fontSize: "0.7rem",
                        bgcolor: alpha(getCategoryColor(item.category, mode), 0.14),
                        color: tokens.textPrimary,
                      }}
                    />
                    {isCold && item.days_stale ? (
                      <Chip
                        size="small"
                        color="warning"
                        variant="outlined"
                        label={t("storageInsights.daysStale", { defaultValue: "{{days}}d idle", days: item.days_stale })}
                        sx={{ height: 20, fontSize: "0.7rem", fontVariantNumeric: "tabular-nums" }}
                      />
                    ) : (
                      <TimeBadge variant="caption" color="text.secondary" datetime={item.updated_at} />
                    )}
                  </Stack>

                  <Stack direction="row" spacing={0.75} sx={{ flexWrap: "wrap" }}>
                    <Button
                      size="small"
                      variant="outlined"
                      startIcon={<FolderOutlined fontSize="small" />}
                      onClick={() => navigate(buildHomeLocationUrl(item.parent_uri))}
                      sx={{ py: 0.25, px: 1, fontSize: "0.75rem" }}
                    >
                      {t("storageInsights.locate", { defaultValue: "Locate" })}
                    </Button>
                    <Button
                      size="small"
                      variant="text"
                      startIcon={<Open fontSize="small" />}
                      onClick={() => navigate(buildHomeLocationUrl(item.parent_uri, item.id))}
                      sx={{ py: 0.25, px: 1, fontSize: "0.75rem" }}
                    >
                      {t("storageInsights.preview", { defaultValue: "Preview" })}
                    </Button>
                  </Stack>
                </Box>
              </Stack>
            </Paper>
          ))}
        </Stack>
      );
    }

    return (
      <TableContainer>
        <Table size="small" aria-label={isCold ? "cold-large-files" : "top-largest-files"}>
          <TableHead>
            <TableRow>
              <TableCell>{t("storageInsights.colFile", { defaultValue: "File & Location" })}</TableCell>
              <TableCell width={116}>{t("storageInsights.colCategory", { defaultValue: "Category" })}</TableCell>
              <TableCell width={120} align="right">
                {t("storageInsights.colSize", { defaultValue: "Size" })}
              </TableCell>
              <TableCell width={150}>
                {isCold
                  ? t("storageInsights.colStale", { defaultValue: "Last Updated" })
                  : t("storageInsights.colUpdated", { defaultValue: "Updated" })}
              </TableCell>
              <TableCell width={180} align="right">
                {t("storageInsights.colActions", { defaultValue: "Actions" })}
              </TableCell>
            </TableRow>
          </TableHead>
          <TableBody>
            {items.map((item) => (
              <TableRow key={item.id} hover sx={{ "&:last-child td": { borderBottom: 0 } }}>
                <TableCell sx={{ maxWidth: 360 }}>
                  <Typography variant="body2" fontWeight={500} noWrap title={item.name}>
                    {item.name}
                  </Typography>
                  <Typography variant="caption" color="text.secondary" noWrap sx={{ display: "block" }} title={item.virtual_path}>
                    {formatShortVirtualParent(item.virtual_path)}
                  </Typography>
                </TableCell>
                <TableCell>
                  <Chip
                    size="small"
                    label={categoryLabel(item.category)}
                    sx={{
                      height: 22,
                      fontSize: "0.72rem",
                      fontWeight: 500,
                      bgcolor: alpha(getCategoryColor(item.category, mode), 0.14),
                      color: tokens.textPrimary,
                    }}
                  />
                </TableCell>
                <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums", fontWeight: 600, whiteSpace: "nowrap" }}>
                  {sizeToString(item.size)}
                </TableCell>
                <TableCell sx={{ whiteSpace: "nowrap" }}>
                  <Stack direction="row" spacing={0.75} alignItems="center">
                    <TimeBadge variant="caption" color="text.secondary" datetime={item.updated_at} />
                    {isCold && item.days_stale ? (
                      <Chip
                        size="small"
                        color="warning"
                        variant="outlined"
                        label={t("storageInsights.daysStale", { defaultValue: "{{days}}d idle", days: item.days_stale })}
                        sx={{ height: 20, fontSize: "0.68rem", fontVariantNumeric: "tabular-nums" }}
                      />
                    ) : null}
                  </Stack>
                </TableCell>
                <TableCell align="right" sx={{ whiteSpace: "nowrap" }}>
                  <Tooltip title={t("storageInsights.locate", { defaultValue: "Locate" })}>
                    <IconButton
                      size="small"
                      aria-label={`${t("storageInsights.locate", { defaultValue: "Locate" })} ${item.name}`}
                      onClick={() => navigate(buildHomeLocationUrl(item.parent_uri))}
                    >
                      <FolderOutlined fontSize="small" />
                    </IconButton>
                  </Tooltip>
                  <Tooltip title={t("storageInsights.preview", { defaultValue: "Preview" })}>
                    <IconButton
                      size="small"
                      aria-label={`${t("storageInsights.preview", { defaultValue: "Preview" })} ${item.name}`}
                      onClick={() => navigate(buildHomeLocationUrl(item.parent_uri, item.id))}
                    >
                      <Open fontSize="small" />
                    </IconButton>
                  </Tooltip>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </TableContainer>
    );
  };

  return (
    <PageContainer>
      <Container maxWidth="lg" sx={{ pb: 6 }}>
        <PageHeader
          title={t("storageInsights.title", { defaultValue: "Storage Insights" })}
          onRefresh={() => void loadInsights()}
          loading={loading}
          secondaryAction={
            <Chip
              size="small"
              icon={<Shield fontSize="small" />}
              label={t("storageInsights.vaultExcludedBadge", { defaultValue: "Vault excluded" })}
              variant="outlined"
              sx={{
                borderColor: tokens.borderStrong,
                color: tokens.textSecondary,
                height: 26,
                fontSize: "0.75rem",
              }}
            />
          }
        />

        {errorMsg && (
          <Alert severity="error" sx={{ mb: 2 }}>
            {errorMsg}
          </Alert>
        )}

        {/* Top KPI Summary Strip */}
        <Grid container spacing={1.5} sx={{ mb: 2 }}>
          <Grid item xs={6} sm={6} lg={3}>
            <Paper
              variant="outlined"
              sx={{
                p: { xs: 1.5, sm: 1.75 },
                height: "100%",
                borderRadius: 2.5,
                borderColor: tokens.border,
                bgcolor: tokens.surface,
              }}
            >
              <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 500 }}>
                {t("storageInsights.kpiUsedQuota", { defaultValue: "Account Storage" })}
              </Typography>
              {loading && !data ? (
                <Skeleton width="65%" height={36} sx={{ mt: 0.5 }} />
              ) : (
                <>
                  <Typography
                    variant="h5"
                    sx={{ mt: 0.5, fontWeight: 700, fontVariantNumeric: "tabular-nums", letterSpacing: "-0.02em" }}
                  >
                    {sizeToString(data?.used_bytes ?? 0)}
                  </Typography>
                  <LinearProgress
                    variant="determinate"
                    value={quotaRatio}
                    sx={{
                      mt: 1.25,
                      height: 6,
                      borderRadius: 99,
                      bgcolor: tokens.surfaceSubtle,
                      "& .MuiLinearProgress-bar": {
                        borderRadius: 99,
                        bgcolor: quotaRatio >= 90 ? tokens.warning : tokens.primary,
                      },
                    }}
                  />
                  <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 0.75, fontVariantNumeric: "tabular-nums" }}>
                    {data && data.quota_bytes > 0
                      ? `${sizeToString(data.used_bytes)} / ${sizeToString(data.quota_bytes)} (${quotaRatio}%)`
                      : t("storageInsights.quotaUnlimited", { defaultValue: "No fixed quota" })}
                  </Typography>
                </>
              )}
            </Paper>
          </Grid>

          <Grid item xs={6} sm={6} lg={3}>
            <Paper
              variant="outlined"
              sx={{
                p: { xs: 1.5, sm: 1.75 },
                height: "100%",
                borderRadius: 2.5,
                borderColor: tokens.border,
                bgcolor: tokens.surface,
              }}
            >
              <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 500 }}>
                {t("storageInsights.kpiActiveLibrary", { defaultValue: "Active Library" })}
              </Typography>
              {loading && !data ? (
                <Skeleton width="55%" height={36} sx={{ mt: 0.5 }} />
              ) : (
                <>
                  <Typography
                    variant="h5"
                    sx={{ mt: 0.5, fontWeight: 700, fontVariantNumeric: "tabular-nums", letterSpacing: "-0.02em" }}
                  >
                    {(data?.file_count ?? 0).toLocaleString()}
                  </Typography>
                  <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 1, fontVariantNumeric: "tabular-nums" }}>
                    {t("storageInsights.kpiLibraryMeta", {
                      defaultValue: "{{folders}} folders · {{size}} indexed",
                      folders: (data?.folder_count ?? 0).toLocaleString(),
                      size: sizeToString(data?.analyzed_bytes ?? 0),
                    })}
                  </Typography>
                </>
              )}
            </Paper>
          </Grid>

          <Grid item xs={6} sm={6} lg={3}>
            <Paper
              variant="outlined"
              sx={{
                p: { xs: 1.5, sm: 1.75 },
                height: "100%",
                borderRadius: 2.5,
                borderColor: tokens.border,
                bgcolor: tokens.surface,
              }}
            >
              <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 500 }}>
                {t("storageInsights.kpiTrash", { defaultValue: "Recycle Bin Estimate" })}
              </Typography>
              {loading && !data ? (
                <Skeleton width="60%" height={36} sx={{ mt: 0.5 }} />
              ) : (
                <>
                  <Typography
                    variant="h5"
                    sx={{
                      mt: 0.5,
                      fontWeight: 700,
                      fontVariantNumeric: "tabular-nums",
                      letterSpacing: "-0.02em",
                      color: (data?.trash_bytes ?? 0) > 0 ? tokens.warning : tokens.textPrimary,
                    }}
                  >
                    {sizeToString(data?.trash_bytes ?? 0)}
                  </Typography>
                  <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 1, fontVariantNumeric: "tabular-nums" }}>
                    {t("storageInsights.kpiTrashCount", {
                      defaultValue: "{{count}} files awaiting cleanup",
                      count: data?.trash_count ?? 0,
                    })}
                  </Typography>
                </>
              )}
            </Paper>
          </Grid>

          <Grid item xs={6} sm={6} lg={3}>
            <Paper
              variant="outlined"
              sx={{
                p: { xs: 1.5, sm: 1.75 },
                height: "100%",
                borderRadius: 2.5,
                borderColor: tokens.border,
                bgcolor: tokens.surface,
              }}
            >
              <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 500 }}>
                {t("storageInsights.kpiColdFiles", {
                  defaultValue: "Cold Large Files ({{days}}d+)",
                  days: data?.cold_days ?? 180,
                })}
              </Typography>
              {loading && !data ? (
                <Skeleton width="60%" height={36} sx={{ mt: 0.5 }} />
              ) : (
                <>
                  <Typography
                    variant="h5"
                    sx={{ mt: 0.5, fontWeight: 700, fontVariantNumeric: "tabular-nums", letterSpacing: "-0.02em" }}
                  >
                    {sizeToString(data?.cold_total_bytes ?? 0)}
                  </Typography>
                  <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 1, fontVariantNumeric: "tabular-nums" }}>
                    {t("storageInsights.kpiColdMeta", {
                      defaultValue: "{{count}} files ≥ {{min}}",
                      count: data?.cold_total_count ?? 0,
                      min: sizeToString(data?.cold_min_bytes ?? 5 * 1024 * 1024),
                    })}
                  </Typography>
                </>
              )}
            </Paper>
          </Grid>
        </Grid>

        {/* Actionable Cleanup Banner */}
        <Paper
          variant="outlined"
          sx={{
            mb: 2,
            px: 2,
            py: 1.25,
            borderRadius: 2.5,
            borderColor: tokens.border,
            bgcolor: tokens.surfaceSubtle,
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
            flexWrap: "wrap",
            gap: 1.25,
          }}
        >
          <Box sx={{ minWidth: 200, flex: 1 }}>
            <Typography variant="body2" fontWeight={600}>
              {t("storageInsights.reclaimBannerTitle", {
                defaultValue: "Quick Space Reclamation",
              })}
            </Typography>
            <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
              {t("storageInsights.reclaimBannerSub", {
                defaultValue: "Up to {{size}} estimated across Recycle Bin and cold large files. Zero-knowledge /vault is never scanned.",
                size: sizeToString(data?.reclaimable_hint_bytes ?? 0),
              })}
            </Typography>
          </Box>
          <Box sx={{ display: "flex", alignItems: "center", gap: 1, flexWrap: "wrap" }}>
            <Button
              size="small"
              variant="outlined"
              startIcon={<Broom fontSize="small" />}
              onClick={() => navigate("/duplicates")}
            >
              {t("storageInsights.openDuplicates", { defaultValue: "Duplicate Cleaner" })}
            </Button>
            <Box sx={{ width: "1px", height: 18, bgcolor: "divider", flexShrink: 0, display: { xs: "none", sm: "block" } }} />
            <Button
              size="small"
              variant="contained"
              startIcon={<BinFullOutlined fontSize="small" />}
              onClick={() => navigate("/home?path=cloudreve%3A%2F%2Ftrash")}
            >
              {t("storageInsights.openTrash", { defaultValue: "Open Recycle Bin" })}
            </Button>
          </Box>
        </Paper>

        {/* Charts Row: Pure Native SVG Donut + Horizontal Folder Ranking */}
        <Grid container spacing={2.5} sx={{ mb: 2.5 }}>
          <Grid item xs={12} md={5}>
            <Paper
              variant="outlined"
              sx={{
                p: 2.5,
                height: "100%",
                borderRadius: 2.5,
                borderColor: tokens.border,
                bgcolor: tokens.surface,
                display: "flex",
                flexDirection: "column",
              }}
            >
              <Typography variant="subtitle1" fontWeight={600} sx={{ mb: 0.5 }}>
                {t("storageInsights.categoryChartTitle", { defaultValue: "Storage by Category" })}
              </Typography>
              <Typography variant="caption" color="text.secondary" sx={{ mb: 2 }}>
                {t("storageInsights.categoryChartSub", { defaultValue: "Live breakdown across 6 canonical file groups" })}
              </Typography>

              <Box sx={{ display: "flex", justifyContent: "center", my: 0.5 }}>
                <Box sx={{ position: "relative", width: DONUT_SIZE, height: DONUT_SIZE }}>
                  <svg
                    width={DONUT_SIZE}
                    height={DONUT_SIZE}
                    viewBox={`0 0 ${DONUT_SIZE} ${DONUT_SIZE}`}
                    role="img"
                    aria-label={t("storageInsights.categoryChartTitle", { defaultValue: "Storage by Category" })}
                  >
                    {/* Track Ring */}
                    <circle
                      cx={DONUT_CENTER}
                      cy={DONUT_CENTER}
                      r={DONUT_RADIUS}
                      fill="none"
                      stroke={tokens.surfaceSubtle}
                      strokeWidth={DONUT_STROKE}
                    />
                    {donutSegments.map((seg) => (
                      <circle
                        key={seg.key}
                        cx={DONUT_CENTER}
                        cy={DONUT_CENTER}
                        r={DONUT_RADIUS}
                        fill="none"
                        stroke={seg.color}
                        strokeWidth={hoveredCat === seg.key ? DONUT_STROKE + 4 : DONUT_STROKE}
                        strokeDasharray={seg.strokeDasharray}
                        strokeDashoffset={seg.strokeDashoffset}
                        transform={`rotate(-90 ${DONUT_CENTER} ${DONUT_CENTER})`}
                        opacity={hoveredCat && hoveredCat !== seg.key ? 0.35 : 1}
                        style={{
                          transition: "stroke-width 180ms ease, opacity 180ms ease",
                          cursor: "pointer",
                        }}
                        onMouseEnter={() => setHoveredCat(seg.key)}
                        onMouseLeave={() => setHoveredCat(null)}
                      />
                    ))}
                  </svg>
                  <Box
                    sx={{
                      position: "absolute",
                      inset: 0,
                      display: "flex",
                      flexDirection: "column",
                      alignItems: "center",
                      justifyContent: "center",
                      pointerEvents: "none",
                      px: 2,
                      textAlign: "center",
                    }}
                  >
                    <Typography variant="caption" color="text.secondary" noWrap sx={{ maxWidth: 112 }}>
                      {activeHovered
                        ? categoryLabel(activeHovered.key)
                        : t("storageInsights.donutTotalLabel", { defaultValue: "Analyzed" })}
                    </Typography>
                    <Typography variant="subtitle1" fontWeight={700} sx={{ fontVariantNumeric: "tabular-nums", lineHeight: 1.25 }}>
                      {sizeToString(activeHovered ? activeHovered.bytes : (data?.analyzed_bytes ?? 0))}
                    </Typography>
                    {activeHovered && (
                      <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                        {formatSharePercent(activeHovered.fraction)}
                      </Typography>
                    )}
                  </Box>
                </Box>
              </Box>

              <Stack spacing={0.4} sx={{ mt: 1.25 }}>
                {categories.map((cat) => {
                  const color = getCategoryColor(cat.key, mode);
                  const isHighlighted = hoveredCat === cat.key;
                  return (
                    <Box
                      key={cat.key}
                      onMouseEnter={() => setHoveredCat(cat.key)}
                      onMouseLeave={() => setHoveredCat(null)}
                      sx={{
                        display: "flex",
                        alignItems: "center",
                        justifyContent: "space-between",
                        gap: 1.5,
                        px: 1,
                        py: 0.35,
                        borderRadius: 1.5,
                        bgcolor: isHighlighted ? tokens.sageHover : "transparent",
                        transition: "background-color 140ms ease",
                        cursor: cat.bytes > 0 ? "pointer" : "default",
                      }}
                    >
                      <Box sx={{ display: "flex", alignItems: "center", gap: 1, minWidth: 0 }}>
                        <Box
                          sx={{
                            width: 10,
                            height: 10,
                            borderRadius: 0.75,
                            bgcolor: color,
                            flexShrink: 0,
                          }}
                        />
                        <Typography variant="body2" fontWeight={isHighlighted ? 600 : 500} noWrap>
                          {categoryLabel(cat.key)}
                        </Typography>
                        <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                          ({cat.count})
                        </Typography>
                      </Box>
                      <Box sx={{ display: "flex", alignItems: "center", gap: 1.5, flexShrink: 0, fontVariantNumeric: "tabular-nums" }}>
                        <Typography variant="caption" color="text.secondary" sx={{ minWidth: 38, textAlign: "right" }}>
                          {formatSharePercent(cat.share)}
                        </Typography>
                        <Typography variant="body2" fontWeight={600} sx={{ minWidth: 66, textAlign: "right" }}>
                          {sizeToString(cat.bytes)}
                        </Typography>
                      </Box>
                    </Box>
                  );
                })}
              </Stack>
            </Paper>
          </Grid>

          <Grid item xs={12} md={7}>
            <Paper
              variant="outlined"
              sx={{
                p: 2.5,
                height: "100%",
                borderRadius: 2.5,
                borderColor: tokens.border,
                bgcolor: tokens.surface,
              }}
            >
              <Typography variant="subtitle1" fontWeight={600} sx={{ mb: 0.5 }}>
                {t("storageInsights.topFoldersTitle", { defaultValue: "Largest Directories" })}
              </Typography>
              <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 2 }}>
                {t("storageInsights.topFoldersSub", { defaultValue: "Top 10 folders ranked by recursive size — click any row to browse" })}
              </Typography>

              {loading && !data ? (
                <Stack spacing={1.5}>
                  {[...Array(5)].map((_, idx) => (
                    <Skeleton key={idx} variant="rounded" height={34} />
                  ))}
                </Stack>
              ) : (data?.top_folders ?? []).length === 0 ? (
                <Box sx={{ py: 8, textAlign: "center" }}>
                  <Typography variant="body2" color="text.secondary">
                    {t("storageInsights.topFoldersEmpty", { defaultValue: "No populated directories yet." })}
                  </Typography>
                </Box>
              ) : (
                <Stack spacing={1.5}>
                  {(data?.top_folders ?? []).map((folder, index) => {
                    const widthPct = Math.max(2, Math.round((folder.bytes / maxFolderBytes) * 100));
                    return (
                      <Box
                        key={folder.id}
                        role="button"
                        tabIndex={0}
                        onClick={() => navigate(buildHomeLocationUrl(folder.file_uri))}
                        onKeyDown={(e) => {
                          if (e.key === "Enter" || e.key === " ") {
                            e.preventDefault();
                            navigate(buildHomeLocationUrl(folder.file_uri));
                          }
                        }}
                        sx={{
                          p: 1,
                          mx: -1,
                          borderRadius: 1.5,
                          cursor: "pointer",
                          transition: "background-color 140ms ease",
                          "&:hover": { bgcolor: tokens.sageHover },
                        }}
                      >
                        <Box sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 1.5, mb: 0.6 }}>
                          <Box sx={{ display: "flex", alignItems: "center", gap: 1, minWidth: 0 }}>
                            <Typography
                              variant="caption"
                              color="text.secondary"
                              sx={{ width: 18, fontVariantNumeric: "tabular-nums", flexShrink: 0 }}
                            >
                              {index + 1}.
                            </Typography>
                            <FolderOutlined fontSize="small" sx={{ color: tokens.primary, flexShrink: 0 }} />
                            <Typography variant="body2" fontWeight={500} noWrap title={folder.virtual_path}>
                              {folder.virtual_path}
                            </Typography>
                          </Box>
                          <Box sx={{ display: "flex", alignItems: "center", gap: 1.25, flexShrink: 0, fontVariantNumeric: "tabular-nums" }}>
                            <Typography variant="caption" color="text.secondary" sx={{ display: { xs: "none", sm: "inline" } }}>
                              {t("storageInsights.filesCountLabel", { defaultValue: "{{count}} files", count: folder.file_count })}
                            </Typography>
                            <Typography variant="body2" fontWeight={600} sx={{ minWidth: 68, textAlign: "right" }}>
                              {sizeToString(folder.bytes)}
                            </Typography>
                          </Box>
                        </Box>
                        <Box sx={{ display: "flex", alignItems: "center", gap: 1.25, pl: 3.25 }}>
                          <Box
                            sx={{
                              flex: 1,
                              height: 7,
                              borderRadius: 99,
                              bgcolor: tokens.surfaceSubtle,
                              overflow: "hidden",
                            }}
                          >
                            <Box
                              sx={{
                                width: `${widthPct}%`,
                                height: "100%",
                                borderRadius: 99,
                                bgcolor: index === 0 ? tokens.primary : index === 1 ? tokens.primaryLight : tokens.secondary,
                                transition: "width 280ms ease",
                              }}
                            />
                          </Box>
                          <Typography variant="caption" color="text.secondary" sx={{ minWidth: 38, textAlign: "right", fontVariantNumeric: "tabular-nums" }}>
                            {formatSharePercent(folder.share)}
                          </Typography>
                        </Box>
                      </Box>
                    );
                  })}
                </Stack>
              )}
            </Paper>
          </Grid>
        </Grid>

        {/* Bottom Tabs: Top 20 Largest Files & Cold Large Files */}
        <Paper
          variant="outlined"
          sx={{
            borderRadius: 2.5,
            borderColor: tokens.border,
            bgcolor: tokens.surface,
            overflow: "hidden",
          }}
        >
          <Box
            sx={{
              px: 2,
              pt: 1,
              borderBottom: `1px solid ${tokens.border}`,
              display: "flex",
              alignItems: "center",
              justifyContent: "space-between",
              flexWrap: "wrap",
              gap: 1,
            }}
          >
            <Tabs
              value={activeTab}
              onChange={(_, val: "top" | "cold") => setActiveTab(val)}
              variant="scrollable"
              scrollButtons="auto"
            >
              <Tab
                value="top"
                label={`${t("storageInsights.tabTopFiles", { defaultValue: "Largest Files" })} (${data?.top_files?.length ?? 0})`}
              />
              <Tab
                value="cold"
                label={`${t("storageInsights.tabColdFiles", { defaultValue: "Cold Large Files" })} (${data?.cold_total_count ?? 0})`}
              />
            </Tabs>
          </Box>
          {loading && !data ? (
            <Box sx={{ p: 3 }}>
              <Stack spacing={1.25}>
                {[...Array(4)].map((_, idx) => (
                  <Skeleton key={idx} variant="rounded" height={40} />
                ))}
              </Stack>
            </Box>
          ) : activeTab === "top" ? (
            renderFileRows(data?.top_files ?? [], false)
          ) : (
            renderFileRows(data?.cold_files ?? [], true)
          )}
        </Paper>
      </Container>
    </PageContainer>
  );
};

export default StorageInsightsPage;
