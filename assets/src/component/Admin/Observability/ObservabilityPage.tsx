import { LoadingButton } from "@mui/lab";
import {
  Alert,
  Box,
  Button,
  Checkbox,
  Chip,
  Container,
  DialogContent,
  Divider,
  Grid,
  IconButton,
  LinearProgress,
  MenuItem,
  Pagination,
  Paper,
  Skeleton,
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
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  DeadLetterTaskDTO,
  fetchRawMetricsText,
  ObservabilitySummaryDTO,
  sendDeleteDeadLetter,
  sendGetObservabilitySummary,
  sendListDeadLetters,
  sendRetryDeadLetter,
  sendRetryDeadLettersBatch,
  sendRotateMetricsToken,
} from "../../../api/extAdminOps.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { confirmOperation } from "../../../redux/thunks/dialog.ts";
import { copyToClipboard } from "../../../util";
import Nothing from "../../Common/Nothing.tsx";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import {
  DenseSelect,
  SecondaryButton,
  StyledTableContainerPaper,
} from "../../Common/StyledComponents.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import ArrowClockwiseFilled from "../../Icons/ArrowClockwiseFilled.tsx";
import CopyOutlined from "../../Icons/CopyOutlined.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import Pulse from "../../Icons/Pulse.tsx";
import PageContainer from "../../Pages/PageContainer.tsx";
import PageHeader from "../../Pages/PageHeader.tsx";
import { formatStorageBytes } from "../Scrub/scrubLogic.ts";
import {
  buildPrometheusScrapeConfig,
  computePolicyDistribution,
  formatCacheStats,
} from "./observabilityLogic.ts";

const PAGE_SIZE = 15;

const ObservabilityPage = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));

  const [summary, setSummary] = useState<ObservabilitySummaryDTO | null>(null);
  const [deadLetters, setDeadLetters] = useState<DeadLetterTaskDTO[]>([]);
  const [deadTotal, setDeadTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [statusFilter, setStatusFilter] = useState("");
  const [selectedIds, setSelectedIds] = useState<string[]>([]);

  const [loading, setLoading] = useState(true);
  const [rotatingToken, setRotatingToken] = useState(false);
  const [newPlainToken, setNewPlainToken] = useState<string | null>(null);
  const [retryingBatch, setRetryingBatch] = useState(false);
  const [retryingId, setRetryingId] = useState<string | null>(null);
  const [rawMetricsOpen, setRawMetricsOpen] = useState(false);
  const [rawMetricsText, setRawMetricsText] = useState("");
  const [rawMetricsLoading, setRawMetricsLoading] = useState(false);

  const loadAll = useCallback(
    async (targetPage = page, targetStatus = statusFilter) => {
      setLoading(true);
      try {
        const [sumRes, dlRes] = await Promise.all([
          dispatch(sendGetObservabilitySummary()),
          dispatch(sendListDeadLetters(targetPage, PAGE_SIZE, "", targetStatus)),
        ]);
        setSummary(sumRes);
        setDeadLetters(dlRes.items || []);
        setDeadTotal(dlRes.pagination?.total_items ?? (dlRes.items?.length || 0));
        setSelectedIds([]);
      } catch {
        // handled
      } finally {
        setLoading(false);
      }
    },
    [dispatch, page, statusFilter],
  );

  useEffect(() => {
    loadAll(page, statusFilter);
  }, [page, statusFilter]);

  const handleTokenAction = async (action: "rotate" | "revoke") => {
    setRotatingToken(true);
    try {
      const res = await dispatch(sendRotateMetricsToken(action));
      setNewPlainToken(res.token || null);
      loadAll(page, statusFilter);
      enqueueSnackbar(
        action === "rotate"
          ? t("dashboard:observability.tokenRotated")
          : t("dashboard:observability.tokenRevoked"),
        { variant: "success", action: DefaultCloseAction },
      );
    } catch {
      // handled
    } finally {
      setRotatingToken(false);
    }
  };

  const openRawMetrics = async () => {
    setRawMetricsOpen(true);
    setRawMetricsLoading(true);
    try {
      const text = await dispatch(fetchRawMetricsText() as any);
      setRawMetricsText(text);
    } catch (e: unknown) {
      setRawMetricsText(e instanceof Error ? e.message : "Failed to fetch metrics");
    } finally {
      setRawMetricsLoading(false);
    }
  };

  const handleRetryOne = async (id: string) => {
    setRetryingId(id);
    try {
      await dispatch(sendRetryDeadLetter(id));
      enqueueSnackbar(t("dashboard:observability.retryEnqueued"), {
        variant: "success",
        action: DefaultCloseAction,
      });
      loadAll(page, statusFilter);
    } catch {
      // handled
    } finally {
      setRetryingId(null);
    }
  };

  const handleRetryBatch = async () => {
    if (selectedIds.length === 0) return;
    setRetryingBatch(true);
    try {
      const res = await dispatch(sendRetryDeadLettersBatch(selectedIds));
      enqueueSnackbar(
        t("dashboard:observability.batchRetryResult", {
          retried: res.retried?.length || 0,
          failed: res.failed?.length || 0,
        }),
        { variant: "success", action: DefaultCloseAction },
      );
      loadAll(page, statusFilter);
    } catch {
      // handled
    } finally {
      setRetryingBatch(false);
    }
  };

  const handleDeleteOne = (item: DeadLetterTaskDTO) => {
    dispatch(confirmOperation(t("dashboard:observability.deleteConfirm", { id: item.id }))).then(async () => {
      try {
        await dispatch(sendDeleteDeadLetter(item.id));
        enqueueSnackbar(t("dashboard:observability.deleted"), { variant: "success", action: DefaultCloseAction });
        loadAll(page, statusFilter);
      } catch {
        // handled
      }
    });
  };

  const policyDist = computePolicyDistribution(summary?.storage_policies || []);
  const cacheStats = formatCacheStats(summary?.cache_l1);
  const scrapeYaml = buildPrometheusScrapeConfig(window.location.origin, newPlainToken || undefined);
  const totalPages = Math.max(1, Math.ceil(deadTotal / PAGE_SIZE));

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <PageHeader
          title={t("dashboard:nav.observability")}
          loading={loading}
          onRefresh={() => loadAll(page, statusFilter)}
          secondaryAction={
            <SecondaryButton size="small" startIcon={<Pulse />} onClick={openRawMetrics}>
              {t("dashboard:observability.inspectMetrics")}
            </SecondaryButton>
          }
        />

        <Typography variant="body2" color="text.secondary" sx={{ mt: -2.5, mb: 2.5 }}>
          {t("dashboard:observability.subtitle")}
        </Typography>

        <Grid container spacing={2} sx={{ mb: 3 }}>
          <Grid item xs={6} md={3}>
            <Paper variant="outlined" sx={{ p: 2, height: "100%", boxShadow: "none" }}>
              <Typography variant="caption" color="text.secondary">
                {t("dashboard:observability.kpiRuntime")}
              </Typography>
              <Typography variant="h6" sx={{ fontVariantNumeric: "tabular-nums", fontWeight: 600, mt: 0.5 }}>
                {summary ? `${summary.goroutines} goroutines` : <Skeleton width={120} />}
              </Typography>
              <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                {summary ? `${formatStorageBytes(summary.mem_alloc_bytes)} • ${Math.floor(summary.uptime_seconds)}s` : "-"}
              </Typography>
            </Paper>
          </Grid>
          <Grid item xs={6} md={3}>
            <Paper variant="outlined" sx={{ p: 2, height: "100%", boxShadow: "none" }}>
              <Typography variant="caption" color="text.secondary">
                {t("dashboard:observability.kpiFootprint")}
              </Typography>
              <Typography variant="h6" sx={{ fontVariantNumeric: "tabular-nums", fontWeight: 600, mt: 0.5 }}>
                {summary ? `${summary.files_total} files` : <Skeleton width={120} />}
              </Typography>
              <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                {summary ? `${summary.entities_total} entities • ${summary.users_total} users` : "-"}
              </Typography>
            </Paper>
          </Grid>
          <Grid item xs={6} md={3}>
            <Paper variant="outlined" sx={{ p: 2, height: "100%", boxShadow: "none" }}>
              <Typography variant="caption" color="text.secondary">
                {t("dashboard:observability.kpiL1Cache")}
              </Typography>
              <Typography variant="h6" sx={{ fontVariantNumeric: "tabular-nums", fontWeight: 600, mt: 0.5 }}>
                {cacheStats.hitRatePercent}% hit
              </Typography>
              <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                {cacheStats.entries}/{cacheStats.maxEntries} entries ({cacheStats.hits}/{cacheStats.misses})
              </Typography>
            </Paper>
          </Grid>
          <Grid item xs={6} md={3}>
            <Paper variant="outlined" sx={{ p: 2, height: "100%", boxShadow: "none" }}>
              <Typography variant="caption" color="text.secondary">
                {t("dashboard:observability.kpiDeadLetters")}
              </Typography>
              <Typography
                variant="h6"
                color={(summary?.dead_letter_total || 0) > 0 ? "error.main" : "text.primary"}
                sx={{ fontVariantNumeric: "tabular-nums", fontWeight: 600, mt: 0.5 }}
              >
                {summary ? summary.dead_letter_total : 0}
              </Typography>
              <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                {summary ? `Audit logs: ${summary.audit_logs_total}` : "-"}
              </Typography>
            </Paper>
          </Grid>
        </Grid>

        <Grid container spacing={2.5} sx={{ mb: 3 }}>
          <Grid item xs={12} md={6}>
            <Paper variant="outlined" sx={{ p: 2.5, height: "100%", boxShadow: "none" }}>
              <Typography variant="subtitle2" sx={{ mb: 1.5 }}>
                {t("dashboard:observability.policyDistributionTitle")}
              </Typography>
              <Stack spacing={1.5}>
                {policyDist.items.length === 0 ? (
                  <Typography variant="body2" color="text.secondary">
                    {t("dashboard:observability.noPolicies")}
                  </Typography>
                ) : (
                  policyDist.items.map((p) => (
                    <Box key={p.policy_id}>
                      <Stack direction="row" justifyContent="space-between" sx={{ mb: 0.5 }}>
                        <Typography variant="body2">
                          {p.policy_name} <Chip size="small" label={p.policy_type} sx={{ ml: 0.5 }} />
                        </Typography>
                        <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                          {formatStorageBytes(p.used_bytes)} • {p.entity_count} ({p.sharePercent}%)
                        </Typography>
                      </Stack>
                      <LinearProgress variant="determinate" value={p.sharePercent} sx={{ height: 6, borderRadius: 3 }} />
                    </Box>
                  ))
                )}
              </Stack>
            </Paper>
          </Grid>

          <Grid item xs={12} md={6}>
            <Paper variant="outlined" sx={{ p: 2.5, height: "100%", boxShadow: "none" }}>
              <Stack direction="row" justifyContent="space-between" alignItems="center" sx={{ mb: 1.5 }}>
                <Typography variant="subtitle2">{t("dashboard:observability.prometheusTitle")}</Typography>
                <Chip
                  size="small"
                  color={summary?.metrics_token_configured ? "success" : "default"}
                  label={
                    summary?.metrics_token_configured
                      ? t("dashboard:observability.tokenActive", { preview: summary.metrics_token_preview })
                      : t("dashboard:observability.tokenUnset")
                  }
                />
              </Stack>

              {newPlainToken && (
                <Alert
                  severity="success"
                  sx={{ mb: 1.5, border: (theme) => `1px solid ${theme.palette.divider}` }}
                  action={
                    <SecondaryButton
                      size="small"
                      startIcon={<CopyOutlined />}
                      onClick={() => copyToClipboard(newPlainToken)}
                    >
                      {t("dashboard:observability.copyToken")}
                    </SecondaryButton>
                  }
                >
                  <Typography variant="caption" sx={{ fontFamily: "monospace", wordBreak: "break-all" }}>
                    {newPlainToken}
                  </Typography>
                </Alert>
              )}

              <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap sx={{ mb: 1.5 }}>
                <LoadingButton
                  size="small"
                  variant="outlined"
                  loading={rotatingToken}
                  onClick={() => handleTokenAction("rotate")}
                >
                  {t("dashboard:observability.rotateTokenButton")}
                </LoadingButton>
                {summary?.metrics_token_configured && (
                  <Button
                    size="small"
                    color="error"
                    variant="text"
                    disabled={rotatingToken}
                    onClick={() => handleTokenAction("revoke")}
                  >
                    {t("dashboard:observability.revokeTokenButton")}
                  </Button>
                )}
                <Box sx={{ flexGrow: 1 }} />
                <SecondaryButton size="small" startIcon={<CopyOutlined />} onClick={() => copyToClipboard(scrapeYaml)}>
                  {t("dashboard:observability.copyYaml")}
                </SecondaryButton>
              </Stack>

              <Box
                component="pre"
                sx={{
                  m: 0,
                  p: 1.5,
                  borderRadius: 1,
                  border: (theme) => `1px solid ${theme.palette.divider}`,
                  bgcolor: "action.hover",
                  fontSize: "0.75rem",
                  overflowX: "auto",
                }}
              >
                {scrapeYaml}
              </Box>
            </Paper>
          </Grid>
        </Grid>

        <Typography variant="subtitle2" sx={{ mb: 1 }}>
          {t("dashboard:observability.queuesTitle")}
        </Typography>
        <StyledTableContainerPaper sx={{ mb: 3 }}>
          {isMobile ? (
            <Stack divider={<Divider />}>
              {(summary?.queues || []).map((q) => (
                <Box key={q.name} sx={{ p: 1.5 }}>
                  <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                    <Typography variant="body2" fontWeight={600} sx={{ fontFamily: "monospace" }}>
                      {q.name}
                    </Typography>
                    <Chip size="small" variant="outlined" label={q.default_lane || "default"} />
                  </Stack>
                  <Stack
                    direction="row"
                    spacing={1.5}
                    flexWrap="wrap"
                    useFlexGap
                    sx={{ mt: 0.75, fontVariantNumeric: "tabular-nums" }}
                  >
                    <Typography variant="caption" color="text.secondary">
                      {t("dashboard:observability.colWorkers")}: {q.busy_workers}/{q.worker_count}
                    </Typography>
                    <Typography variant="caption" color="text.secondary">
                      {t("dashboard:observability.colPending")}: {q.pending_tasks}
                    </Typography>
                    <Typography variant="caption" color="text.secondary">
                      {t("dashboard:observability.colSubmitted")}: {q.submitted_tasks}
                    </Typography>
                    <Typography variant="caption" color="text.secondary">
                      {t("dashboard:observability.colFailed")}: {q.failure_tasks}
                    </Typography>
                    <Typography variant="caption" color="text.secondary">
                      {t("dashboard:observability.colDeadLetters")}: {q.dead_letter_tasks}
                    </Typography>
                  </Stack>
                </Box>
              ))}
            </Stack>
          ) : (
            <TableContainer>
              <Table size="small">
                <TableHead>
                  <TableRow>
                    <TableCell>{t("dashboard:observability.colQueueName")}</TableCell>
                    <TableCell>{t("dashboard:observability.colLane")}</TableCell>
                    <TableCell align="right">{t("dashboard:observability.colWorkers")}</TableCell>
                    <TableCell align="right">{t("dashboard:observability.colPending")}</TableCell>
                    <TableCell align="right">{t("dashboard:observability.colSubmitted")}</TableCell>
                    <TableCell align="right">{t("dashboard:observability.colFailed")}</TableCell>
                    <TableCell align="right">{t("dashboard:observability.colDeadLetters")}</TableCell>
                  </TableRow>
                </TableHead>
                <TableBody>
                  {(summary?.queues || []).map((q) => (
                    <TableRow key={q.name}>
                      <TableCell sx={{ fontFamily: "monospace" }}>{q.name}</TableCell>
                      <TableCell>
                        <Chip size="small" variant="outlined" label={q.default_lane || "default"} />
                      </TableCell>
                      <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                        {q.busy_workers} / {q.worker_count}
                      </TableCell>
                      <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                        {q.pending_tasks}
                      </TableCell>
                      <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                        {q.submitted_tasks}
                      </TableCell>
                      <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                        {q.failure_tasks}
                      </TableCell>
                      <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                        {q.dead_letter_tasks}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </TableContainer>
          )}
        </StyledTableContainerPaper>

        <Stack direction="row" justifyContent="space-between" alignItems="center" sx={{ mb: 1.5 }} flexWrap="wrap" useFlexGap>
          <Typography variant="subtitle2">{t("dashboard:observability.deadLettersTitle")}</Typography>
          <Stack direction="row" spacing={1} alignItems="center">
            <DenseSelect
              size="small"
              displayEmpty
              value={statusFilter}
              onChange={(e) => {
                setStatusFilter(String(e.target.value));
                setPage(1);
              }}
              sx={{ minWidth: 150 }}
            >
              <MenuItem value="">{t("dashboard:observability.allDeadStatuses")}</MenuItem>
              <MenuItem value="error">error</MenuItem>
              <MenuItem value="canceled">canceled</MenuItem>
            </DenseSelect>
            <LoadingButton
              size="small"
              variant="contained"
              disabled={selectedIds.length === 0}
              loading={retryingBatch}
              startIcon={<ArrowClockwiseFilled />}
              onClick={handleRetryBatch}
            >
              {t("dashboard:observability.retryBatchButton", { count: selectedIds.length })}
            </LoadingButton>
          </Stack>
        </Stack>

        <StyledTableContainerPaper>
          {isMobile ? (
            <Stack divider={<Divider />}>
              {deadLetters.length === 0 ? (
                <Box sx={{ py: 4, px: 2, textAlign: "center" }}>
                  <Nothing
                    primary={t("dashboard:observability.emptyDeadTitle")}
                    secondary={t("dashboard:observability.emptyDeadDesc")}
                  />
                </Box>
              ) : (
                deadLetters.map((item) => {
                  const checked = selectedIds.includes(item.id);
                  return (
                    <Box key={item.id} sx={{ p: 1.5 }}>
                      <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                        <Stack direction="row" spacing={0.75} alignItems="center" sx={{ minWidth: 0 }}>
                          <Checkbox
                            size="small"
                            checked={checked}
                            onChange={(e) =>
                              setSelectedIds((prev) =>
                                e.target.checked ? [...prev, item.id] : prev.filter((id) => id !== item.id),
                              )
                            }
                            sx={{ p: 0.25 }}
                          />
                          <Typography variant="caption" noWrap sx={{ fontFamily: "monospace", minWidth: 0 }}>
                            {item.type}
                          </Typography>
                          <Chip size="small" color={item.status === "error" ? "error" : "warning"} label={item.status} />
                        </Stack>
                        <Stack direction="row" spacing={0.25} sx={{ flexShrink: 0 }}>
                          <IconButton
                            size="small"
                            color="primary"
                            disabled={retryingId === item.id}
                            onClick={() => handleRetryOne(item.id)}
                          >
                            <ArrowClockwiseFilled fontSize="small" />
                          </IconButton>
                          <IconButton size="small" color="error" onClick={() => handleDeleteOne(item)}>
                            <DeleteOutlined fontSize="small" />
                          </IconButton>
                        </Stack>
                      </Stack>
                      {item.error && (
                        <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 0.5, wordBreak: "break-word" }}>
                          {item.error}
                        </Typography>
                      )}
                      <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 0.5, fontVariantNumeric: "tabular-nums" }}>
                        #{item.id} · {t("dashboard:observability.colRetries")}: {item.retry_count} · <TimeBadge datetime={item.updated_at} />
                      </Typography>
                    </Box>
                  );
                })
              )}
            </Stack>
          ) : (
            <TableContainer>
            <Table size="small">
              <TableHead>
                <TableRow>
                  <TableCell padding="checkbox">
                    <Checkbox
                      size="small"
                      checked={deadLetters.length > 0 && selectedIds.length === deadLetters.length}
                      indeterminate={selectedIds.length > 0 && selectedIds.length < deadLetters.length}
                      onChange={(e) =>
                        setSelectedIds(e.target.checked ? deadLetters.map((d) => d.id) : [])
                      }
                    />
                  </TableCell>
                  <TableCell>ID</TableCell>
                  <TableCell>{t("dashboard:observability.colTaskType")}</TableCell>
                  <TableCell>{t("dashboard:observability.colTaskStatus")}</TableCell>
                  <TableCell align="right">{t("dashboard:observability.colRetries")}</TableCell>
                  <TableCell>{t("dashboard:observability.colTaskError")}</TableCell>
                  <TableCell>{t("dashboard:observability.colTaskUpdated")}</TableCell>
                  <TableCell align="right">{t("dashboard:observability.colActions")}</TableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {deadLetters.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={8} align="center" sx={{ py: 4 }}>
                      <Nothing
                        primary={t("dashboard:observability.emptyDeadTitle")}
                        secondary={t("dashboard:observability.emptyDeadDesc")}
                      />
                    </TableCell>
                  </TableRow>
                ) : (
                  deadLetters.map((item) => {
                    const checked = selectedIds.includes(item.id);
                    return (
                      <TableRow key={item.id} hover>
                        <TableCell padding="checkbox">
                          <Checkbox
                            size="small"
                            checked={checked}
                            onChange={(e) =>
                              setSelectedIds((prev) =>
                                e.target.checked ? [...prev, item.id] : prev.filter((id) => id !== item.id),
                              )
                            }
                          />
                        </TableCell>
                        <TableCell sx={{ fontFamily: "monospace", fontSize: "0.75rem" }}>{item.id}</TableCell>
                        <TableCell sx={{ fontFamily: "monospace" }}>{item.type}</TableCell>
                        <TableCell>
                          <Chip size="small" color={item.status === "error" ? "error" : "warning"} label={item.status} />
                        </TableCell>
                        <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                          {item.retry_count}
                        </TableCell>
                        <TableCell>
                          <Tooltip title={item.error || ""}>
                            <Typography variant="body2" noWrap sx={{ maxWidth: 280 }}>
                              {item.error || "-"}
                            </Typography>
                          </Tooltip>
                        </TableCell>
                        <TableCell sx={{ fontVariantNumeric: "tabular-nums" }}>
                          <TimeBadge datetime={item.updated_at} />
                        </TableCell>
                        <TableCell align="right">
                          <Tooltip title={t("dashboard:observability.retryOneTooltip")}>
                            <span>
                              <IconButton
                                size="small"
                                color="primary"
                                disabled={retryingId === item.id}
                                onClick={() => handleRetryOne(item.id)}
                              >
                                <ArrowClockwiseFilled fontSize="small" />
                              </IconButton>
                            </span>
                          </Tooltip>
                          <Tooltip title={t("dashboard:observability.deleteOneTooltip")}>
                            <IconButton size="small" color="error" onClick={() => handleDeleteOne(item)}>
                              <DeleteOutlined fontSize="small" />
                            </IconButton>
                          </Tooltip>
                        </TableCell>
                      </TableRow>
                    );
                  })
                )}
              </TableBody>
            </Table>
          </TableContainer>
          )}
        </StyledTableContainerPaper>

        {totalPages > 1 && (
          <Stack alignItems="center" sx={{ mt: 2 }}>
            <Pagination count={totalPages} page={page} onChange={(_, p) => setPage(p)} size="small" />
          </Stack>
        )}

        <DraggableDialog
          title="/metrics"
          showActions={false}
          dialogProps={{
            open: rawMetricsOpen,
            onClose: () => setRawMetricsOpen(false),
            maxWidth: "md",
            fullWidth: true,
          }}
        >
          <DialogContent dividers>
            {rawMetricsLoading ? (
              <Skeleton variant="rectangular" height={240} />
            ) : (
              <Box
                component="pre"
                sx={{
                  m: 0,
                  maxHeight: 420,
                  overflow: "auto",
                  fontSize: "0.75rem",
                  fontFamily: "monospace",
                }}
              >
                {rawMetricsText}
              </Box>
            )}
            <Divider sx={{ my: 1.5 }} />
            <Stack direction="row" justifyContent="flex-end" spacing={1}>
              <SecondaryButton size="small" startIcon={<CopyOutlined />} onClick={() => copyToClipboard(rawMetricsText)}>
                {t("dashboard:observability.copyRaw")}
              </SecondaryButton>
              <Button size="small" onClick={() => setRawMetricsOpen(false)}>
                {t("dashboard:observability.close")}
              </Button>
            </Stack>
          </DialogContent>
        </DraggableDialog>
      </Container>
    </PageContainer>
  );
};

export default ObservabilityPage;
