import {
  AddRounded,
  AutoDeleteRounded,
  DeleteOutlineRounded,
  EditOutlined,
  HistoryRounded,
  LinkOffRounded,
  PlayArrowRounded,
  PreviewRounded,
  StorageRounded,
  SwapHorizRounded,
} from "@mui/icons-material";
import { LoadingButton } from "@mui/lab";
import {
  Alert,
  alpha,
  Box,
  Button,
  Checkbox,
  Chip,
  Container,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  FormControlLabel,
  Grid,
  IconButton,
  InputLabel,
  MenuItem,
  Pagination,
  Paper,
  Select,
  Skeleton,
  Stack,
  Switch,
  Tab,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Tabs,
  TextField,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import React, { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { getStoragePolicyList } from "../../../api/api.ts";
import { StoragePolicy } from "../../../api/dashboard.ts";
import {
  LifecyclePolicyDTO,
  LifecycleRuleType,
  LifecycleRunDTO,
  LifecycleStatsDTO,
  sendCreateLifecyclePolicy,
  sendDeleteLifecyclePolicy,
  sendDryRunLifecyclePolicy,
  sendListLifecyclePolicies,
  sendListLifecycleRuns,
  sendRunLifecyclePolicy,
  sendUpdateLifecyclePolicy,
} from "../../../api/extLifecycle.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import TimeBadge from "../../Common/TimeBadge.tsx";
import PageContainer from "../../Pages/PageContainer.tsx";
import PageHeader from "../../Pages/PageHeader.tsx";
import {
  buildLifecyclePayload,
  DEFAULT_LIFECYCLE_DRAFT,
  formatLifecycleBytes,
  formatRuleFilterSummary,
  type LifecyclePolicyDraft,
  validateLifecycleDraft,
} from "./lifecycleLogic.ts";

const RUNS_PAGE_SIZE = 15;

const LifecyclePage: React.FC = () => {
  const { t } = useTranslation(["dashboard", "common"]);
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);

  const [activeTab, setActiveTab] = useState<"policies" | "runs">("policies");
  const [loading, setLoading] = useState(true);
  const [policies, setPolicies] = useState<LifecyclePolicyDTO[]>([]);
  const [storagePolicies, setStoragePolicies] = useState<StoragePolicy[]>([]);
  const [stats, setStats] = useState<LifecycleStatsDTO>({
    total_policies: 0,
    enabled_policies: 0,
    total_runs: 0,
    reclaimed_bytes: 0,
    last_run_at: 0,
  });

  const [runs, setRuns] = useState<LifecycleRunDTO[]>([]);
  const [runsPage, setRunsPage] = useState(1);
  const [runsTotal, setRunsTotal] = useState(0);
  const [runsFilterPolicyId, setRunsFilterPolicyId] = useState<string>("");
  const [loadingRuns, setLoadingRuns] = useState(false);

  const [editorOpen, setEditorOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [draft, setDraft] = useState<LifecyclePolicyDraft>(DEFAULT_LIFECYCLE_DRAFT);
  const [savingPolicy, setSavingPolicy] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);

  const [busyPolicyId, setBusyPolicyId] = useState<string | null>(null);
  const [previewRun, setPreviewRun] = useState<LifecycleRunDTO | null>(null);
  const [confirmRunPolicy, setConfirmRunPolicy] = useState<LifecyclePolicyDTO | null>(null);
  const [confirmDeletePolicy, setConfirmDeletePolicy] = useState<LifecyclePolicyDTO | null>(null);

  const policyNameMap = useMemo(() => {
    const out: Record<number, string> = {};
    for (const p of storagePolicies) {
      out[p.id] = p.name;
    }
    return out;
  }, [storagePolicies]);

  const loadPolicies = useCallback(async () => {
    setLoading(true);
    try {
      const [polRes, spRes] = await Promise.all([
        dispatch(sendListLifecyclePolicies()),
        dispatch(getStoragePolicyList({ page: 1, page_size: 200, order_by: "id", order_direction: "asc" })),
      ]);
      setPolicies(polRes.items ?? []);
      setStats(
        polRes.stats ?? {
          total_policies: 0,
          enabled_policies: 0,
          total_runs: 0,
          reclaimed_bytes: 0,
          last_run_at: 0,
        },
      );
      setStoragePolicies(spRes.policies ?? []);
    } catch {
      // Handled by global interceptor.
    } finally {
      setLoading(false);
    }
  }, [dispatch]);

  const loadRuns = useCallback(
    async (page = runsPage, filterPolicyId = runsFilterPolicyId) => {
      setLoadingRuns(true);
      try {
        const res = await dispatch(
          sendListLifecycleRuns({
            policy_id: filterPolicyId || undefined,
            page,
            page_size: RUNS_PAGE_SIZE,
          }),
        );
        setRuns(res.items ?? []);
        setRunsTotal(res.pagination?.total_items ?? 0);
      } catch {
        // Handled globally.
      } finally {
        setLoadingRuns(false);
      }
    },
    [dispatch, runsFilterPolicyId, runsPage],
  );

  useEffect(() => {
    void loadPolicies();
    void loadRuns(1, "");
  }, []);

  const ruleLabel = (ruleType: LifecycleRuleType) => {
    switch (ruleType) {
      case "trash_cleanup":
        return t("dashboard:lifecycle.ruleTrash", { defaultValue: "Trash Cleanup" });
      case "expired_share_cleanup":
        return t("dashboard:lifecycle.ruleShare", { defaultValue: "Expired Share Cleanup" });
      case "storage_tier_migrate":
        return t("dashboard:lifecycle.ruleMigrate", { defaultValue: "Storage Tier Migrate" });
    }
  };

  const ruleAccent = (ruleType: LifecycleRuleType) => {
    switch (ruleType) {
      case "trash_cleanup":
        return theme.palette.mode === "dark" ? "#D88282" : "#A64B4B";
      case "expired_share_cleanup":
        return theme.palette.mode === "dark" ? "#E0A44B" : "#B3741A";
      case "storage_tier_migrate":
        return theme.palette.mode === "dark" ? "#73A9C6" : "#34627A";
    }
  };

  const ruleIcon = (ruleType: LifecycleRuleType) => {
    switch (ruleType) {
      case "trash_cleanup":
        return <AutoDeleteRounded sx={{ fontSize: 15 }} />;
      case "expired_share_cleanup":
        return <LinkOffRounded sx={{ fontSize: 15 }} />;
      case "storage_tier_migrate":
        return <SwapHorizRounded sx={{ fontSize: 15 }} />;
    }
  };

  const openCreateDialog = () => {
    setEditingId(null);
    setFormError(null);
    setDraft(DEFAULT_LIFECYCLE_DRAFT);
    setEditorOpen(true);
  };

  const openEditDialog = (policy: LifecyclePolicyDTO) => {
    setEditingId(policy.id);
    setFormError(null);
    setDraft({
      name: policy.name,
      enabled: policy.enabled,
      rule_type: policy.rule_type,
      schedule_cron: policy.schedule_cron ?? "",
      filter: {
        older_than_days: String(policy.filter?.older_than_days ?? 0),
        path_prefix: policy.filter?.path_prefix ?? "",
        extensions_text: (policy.filter?.extensions ?? []).join(", "),
        min_size_mb: policy.filter?.min_size_bytes
          ? String(Number((policy.filter.min_size_bytes / (1024 * 1024)).toFixed(2)))
          : "0",
        target_policy_id: policy.filter?.target_policy_id ? String(policy.filter.target_policy_id) : "",
        include_exhausted_shares: Boolean(policy.filter?.include_exhausted_shares),
        batch_limit: String(policy.filter?.batch_limit ?? 100),
      },
    });
    setEditorOpen(true);
  };

  const handleSavePolicy = async () => {
    const errKey = validateLifecycleDraft(draft);
    if (errKey) {
      setFormError(t(`dashboard:lifecycle.err_${errKey}`, { defaultValue: errKey }));
      return;
    }
    setFormError(null);
    setSavingPolicy(true);
    try {
      const payload = buildLifecyclePayload(draft);
      if (editingId) {
        await dispatch(sendUpdateLifecyclePolicy(editingId, payload as any));
      } else {
        await dispatch(sendCreateLifecyclePolicy(payload as any));
      }
      enqueueSnackbar({
        message: t("dashboard:lifecycle.saved", { defaultValue: "Lifecycle policy saved" }),
        variant: "success",
      });
      setEditorOpen(false);
      await loadPolicies();
    } catch {
      // Handled globally.
    } finally {
      setSavingPolicy(false);
    }
  };

  const handleToggleEnabled = async (policy: LifecyclePolicyDTO) => {
    setBusyPolicyId(policy.id);
    try {
      await dispatch(
        sendUpdateLifecyclePolicy(policy.id, {
          name: policy.name,
          enabled: !policy.enabled,
          rule_type: policy.rule_type,
          schedule_cron: policy.schedule_cron,
          filter: policy.filter,
        }),
      );
      await loadPolicies();
    } catch {
      // Handled globally.
    } finally {
      setBusyPolicyId(null);
    }
  };

  const handleDryRun = async (policy: LifecyclePolicyDTO) => {
    setBusyPolicyId(policy.id);
    try {
      const run = await dispatch(sendDryRunLifecyclePolicy(policy.id));
      setPreviewRun(run);
      await Promise.all([loadPolicies(), loadRuns(1, runsFilterPolicyId)]);
    } catch {
      // Handled globally.
    } finally {
      setBusyPolicyId(null);
    }
  };

  const handleConfirmRun = async () => {
    if (!confirmRunPolicy) return;
    const target = confirmRunPolicy;
    setConfirmRunPolicy(null);
    setBusyPolicyId(target.id);
    try {
      const run = await dispatch(sendRunLifecyclePolicy(target.id));
      setPreviewRun(run);
      enqueueSnackbar({
        message: t("dashboard:lifecycle.runCompleted", {
          defaultValue: "Lifecycle policy executed ({{count}} affected)",
          count: run.affected_count,
        }),
        variant: run.status === "completed" ? "success" : "warning",
      });
      await Promise.all([loadPolicies(), loadRuns(1, runsFilterPolicyId)]);
    } catch {
      // Handled globally.
    } finally {
      setBusyPolicyId(null);
    }
  };

  const handleConfirmDelete = async () => {
    if (!confirmDeletePolicy) return;
    const target = confirmDeletePolicy;
    setConfirmDeletePolicy(null);
    setBusyPolicyId(target.id);
    try {
      await dispatch(sendDeleteLifecyclePolicy(target.id));
      enqueueSnackbar({
        message: t("dashboard:lifecycle.deleted", { defaultValue: "Lifecycle policy deleted" }),
        variant: "success",
      });
      await loadPolicies();
    } catch {
      // Handled globally.
    } finally {
      setBusyPolicyId(null);
    }
  };

  const kpis = [
    {
      label: t("dashboard:lifecycle.kpiTotal", { defaultValue: "Policies" }),
      value: `${stats.enabled_policies} / ${stats.total_policies}`,
      sub: t("dashboard:lifecycle.kpiEnabledSub", { defaultValue: "enabled / total" }),
      accent: tokens.primary,
    },
    {
      label: t("dashboard:lifecycle.kpiRuns", { defaultValue: "Recorded Runs" }),
      value: String(stats.total_runs),
      sub: t("dashboard:lifecycle.kpiRunsSub", { defaultValue: "dry-run & live" }),
      accent: theme.palette.mode === "dark" ? "#73A9C6" : "#34627A",
    },
    {
      label: t("dashboard:lifecycle.kpiReclaimed", { defaultValue: "Reclaimed / Migrated" }),
      value: formatLifecycleBytes(stats.reclaimed_bytes),
      sub: t("dashboard:lifecycle.kpiReclaimedSub", { defaultValue: "live runs only" }),
      accent: theme.palette.mode === "dark" ? "#7CB096" : "#355848",
    },
    {
      label: t("dashboard:lifecycle.kpiLastRun", { defaultValue: "Latest Execution" }),
      value: stats.last_run_at > 0 ? <TimeBadge datetime={new Date(stats.last_run_at).toISOString()} /> : "—",
      sub: t("dashboard:lifecycle.kpiManualFirst", { defaultValue: "manual-first safety" }),
      accent: theme.palette.mode === "dark" ? "#E0A44B" : "#B3741A",
    },
  ];

  const totalRunPages = Math.max(1, Math.ceil(runsTotal / RUNS_PAGE_SIZE));

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <PageHeader
          title={t("dashboard:lifecycle.title", { defaultValue: "Data Lifecycle Governance" })}
          loading={loading}
          onRefresh={() => {
            void loadPolicies();
            void loadRuns(runsPage, runsFilterPolicyId);
          }}
          secondaryAction={
            <Button variant="contained" size="small" startIcon={<AddRounded />} onClick={openCreateDialog}>
              {t("dashboard:lifecycle.newPolicy", { defaultValue: "New Policy" })}
            </Button>
          }
        />

        <Typography variant="body2" color="text.secondary" sx={{ mt: -2.5, mb: 2.5, maxWidth: 740 }}>
          {t("dashboard:lifecycle.subtitle", {
            defaultValue:
              "Configure trash retention, expired share cleanup, and safe local storage tier migration. Every policy supports read-only Dry-Run preview and records full audit logs. Zero-knowledge /vault items are strictly excluded.",
          })}
        </Typography>

        {/* KPI Cards */}
        <Grid container spacing={2} sx={{ mb: 3 }}>
          {kpis.map((kpi) => (
            <Grid item xs={6} md={3} key={kpi.label}>
              <Paper
                elevation={0}
                sx={{
                  p: 2,
                  height: "100%",
                  borderRadius: 2.5,
                  bgcolor: tokens.surface,
                  border: `1px solid ${tokens.border}`,
                  borderTop: `2px solid ${kpi.accent}`,
                }}
              >
                <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.75 }}>
                  {kpi.label}
                </Typography>
                <Typography variant="h5" fontWeight={600} sx={{ fontVariantNumeric: "tabular-nums", lineHeight: 1.2 }}>
                  {kpi.value}
                </Typography>
                <Typography variant="caption" color="text.disabled">
                  {kpi.sub}
                </Typography>
              </Paper>
            </Grid>
          ))}
        </Grid>

        {/* Tabs */}
        <Stack
          direction={{ xs: "column", sm: "row" }}
          alignItems={{ xs: "stretch", sm: "center" }}
          justifyContent="space-between"
          spacing={1.5}
          sx={{ mb: 2, borderBottom: `1px solid ${tokens.border}` }}
        >
          <Tabs value={activeTab} onChange={(_e, val) => setActiveTab(val)}>
            <Tab
              value="policies"
              icon={<StorageRounded fontSize="small" />}
              iconPosition="start"
              label={`${t("dashboard:lifecycle.tabPolicies", { defaultValue: "Policies" })} (${policies.length})`}
              sx={{ textTransform: "none" }}
            />
            <Tab
              value="runs"
              icon={<HistoryRounded fontSize="small" />}
              iconPosition="start"
              label={`${t("dashboard:lifecycle.tabRuns", { defaultValue: "Execution History" })} (${runsTotal})`}
              sx={{ textTransform: "none" }}
            />
          </Tabs>

          {activeTab === "runs" && (
            <Stack direction="row" alignItems="center" spacing={1} sx={{ pb: { xs: 1.5, sm: 0 }, flexWrap: "wrap" }}>
              <FormControl size="small" sx={{ minWidth: 180 }}>
                <InputLabel id="lifecycle-runs-filter-label">
                  {t("dashboard:lifecycle.filterByPolicy", { defaultValue: "Policy" })}
                </InputLabel>
                <Select
                  labelId="lifecycle-runs-filter-label"
                  value={runsFilterPolicyId}
                  label={t("dashboard:lifecycle.filterByPolicy", { defaultValue: "Policy" })}
                  onChange={(e) => {
                    const nextId = e.target.value;
                    setRunsFilterPolicyId(nextId);
                    setRunsPage(1);
                    void loadRuns(1, nextId);
                  }}
                >
                  <MenuItem value="">{t("dashboard:lifecycle.allPolicies", { defaultValue: "All policies" })}</MenuItem>
                  {policies.map((p) => (
                    <MenuItem key={p.id} value={p.id}>
                      {p.name}
                    </MenuItem>
                  ))}
                </Select>
              </FormControl>
            </Stack>
          )}
        </Stack>

        {activeTab === "policies" ? (
          loading ? (
            <Stack spacing={1.5}>
              {[1, 2, 3].map((k) => (
                <Skeleton key={k} variant="rounded" height={84} />
              ))}
            </Stack>
          ) : policies.length === 0 ? (
            <Paper
              elevation={0}
              sx={{
                p: 5,
                textAlign: "center",
                borderRadius: 2.5,
                bgcolor: tokens.surface,
                border: `1px dashed ${tokens.border}`,
              }}
            >
              <StorageRounded sx={{ fontSize: 36, color: "text.disabled", mb: 1 }} />
              <Typography variant="subtitle1" fontWeight={600} gutterBottom>
                {t("dashboard:lifecycle.emptyTitle", { defaultValue: "No lifecycle policies yet" })}
              </Typography>
              <Typography variant="body2" color="text.secondary" sx={{ maxWidth: 460, mx: "auto", mb: 2 }}>
                {t("dashboard:lifecycle.emptyDesc", {
                  defaultValue:
                    "No automatic cleanup runs until you explicitly create and enable a policy. Start by creating a rule and previewing it with Dry-Run.",
                })}
              </Typography>
              <Button variant="outlined" startIcon={<AddRounded />} onClick={openCreateDialog}>
                {t("dashboard:lifecycle.createFirst", { defaultValue: "Create First Policy" })}
              </Button>
            </Paper>
          ) : (
            <Stack spacing={1.5}>
              {policies.map((policy) => {
                const accent = ruleAccent(policy.rule_type);
                const busy = busyPolicyId === policy.id;
                return (
                  <Paper
                    key={policy.id}
                    elevation={0}
                    sx={{
                      p: { xs: 2, sm: 2.25 },
                      borderRadius: 2.5,
                      bgcolor: tokens.surface,
                      border: `1px solid ${tokens.border}`,
                      borderLeft: `3px solid ${accent}`,
                    }}
                  >
                    <Stack
                      direction={{ xs: "column", md: "row" }}
                      alignItems={{ xs: "stretch", md: "center" }}
                      justifyContent="space-between"
                      spacing={1.5}
                    >
                      <Box sx={{ minWidth: 0, flex: 1 }}>
                        <Stack direction="row" alignItems="center" spacing={1} sx={{ flexWrap: "wrap", rowGap: 0.75, mb: 0.5 }}>
                          <Typography variant="subtitle1" fontWeight={600} noWrap>
                            {policy.name}
                          </Typography>
                          <Chip
                            size="small"
                            icon={ruleIcon(policy.rule_type)}
                            label={ruleLabel(policy.rule_type)}
                            sx={{
                              height: 22,
                              bgcolor: alpha(accent, 0.12),
                              color: accent,
                              fontWeight: 500,
                              "& .MuiChip-icon": { color: accent },
                            }}
                          />
                          {policy.schedule_cron && (
                            <Chip
                              size="small"
                              variant="outlined"
                              label={policy.schedule_cron}
                              sx={{ height: 22, fontFamily: "monospace", fontSize: "0.72rem" }}
                            />
                          )}
                          {policy.last_run_status && (
                            <Chip
                              size="small"
                              variant="outlined"
                              color={policy.last_run_status === "completed" ? "success" : "warning"}
                              label={policy.last_run_status}
                              sx={{ height: 22 }}
                            />
                          )}
                        </Stack>
                        <Typography variant="body2" color="text.secondary">
                          {formatRuleFilterSummary(policy.rule_type, policy.filter, policyNameMap)}
                        </Typography>
                        {policy.last_run_at > 0 && (
                          <Typography variant="caption" color="text.disabled" sx={{ display: "inline-flex", alignItems: "center", gap: 0.5, mt: 0.5 }}>
                            {t("dashboard:lifecycle.lastRun", { defaultValue: "Last run:" })}
                            <TimeBadge datetime={new Date(policy.last_run_at).toISOString()} />
                          </Typography>
                        )}
                      </Box>

                      <Stack
                        direction="row"
                        alignItems="center"
                        spacing={0.75}
                        sx={{ flexWrap: "wrap", rowGap: 0.75 }}
                      >
                        <FormControlLabel
                          control={
                            <Switch
                              size="small"
                              checked={policy.enabled}
                              disabled={busy}
                              onChange={() => void handleToggleEnabled(policy)}
                            />
                          }
                          label={
                            <Typography variant="caption" color="text.secondary">
                              {policy.enabled
                                ? t("dashboard:lifecycle.enabled", { defaultValue: "Enabled" })
                                : t("dashboard:lifecycle.paused", { defaultValue: "Paused" })}
                            </Typography>
                          }
                          sx={{ mr: 0.5 }}
                        />
                        {!isMobile && (
                          <Box aria-hidden sx={{ width: "1px", height: "18px", bgcolor: tokens.border, mx: 0.5 }} />
                        )}
                        <LoadingButton
                          size="small"
                          variant="outlined"
                          loading={busy}
                          startIcon={<PreviewRounded />}
                          onClick={() => void handleDryRun(policy)}
                        >
                          {t("dashboard:lifecycle.dryRun", { defaultValue: "Dry-Run" })}
                        </LoadingButton>
                        <Button
                          size="small"
                          variant="contained"
                          color="primary"
                          disabled={busy}
                          startIcon={<PlayArrowRounded />}
                          onClick={() => setConfirmRunPolicy(policy)}
                        >
                          {t("dashboard:lifecycle.runNow", { defaultValue: "Run Now" })}
                        </Button>
                        <Tooltip title={t("dashboard:lifecycle.edit", { defaultValue: "Edit" })}>
                          <IconButton size="small" onClick={() => openEditDialog(policy)} aria-label="edit policy">
                            <EditOutlined fontSize="small" />
                          </IconButton>
                        </Tooltip>
                        <Tooltip title={t("dashboard:lifecycle.delete", { defaultValue: "Delete" })}>
                          <IconButton
                            size="small"
                            color="error"
                            onClick={() => setConfirmDeletePolicy(policy)}
                            aria-label="delete policy"
                          >
                            <DeleteOutlineRounded fontSize="small" />
                          </IconButton>
                        </Tooltip>
                      </Stack>
                    </Stack>
                  </Paper>
                );
              })}
            </Stack>
          )
        ) : (
          /* Execution History Tab: Desktop Table + 390px Mobile Cards */
          <Box>
            {loadingRuns ? (
              <Skeleton variant="rounded" height={240} />
            ) : runs.length === 0 ? (
              <Paper
                elevation={0}
                sx={{
                  p: 4,
                  textAlign: "center",
                  borderRadius: 2.5,
                  bgcolor: tokens.surface,
                  border: `1px solid ${tokens.border}`,
                }}
              >
                <Typography variant="body2" color="text.secondary">
                  {t("dashboard:lifecycle.noRuns", { defaultValue: "No lifecycle executions recorded yet." })}
                </Typography>
              </Paper>
            ) : isMobile ? (
              <Stack spacing={1.25}>
                {runs.map((run) => (
                  <Paper
                    key={run.id}
                    elevation={0}
                    onClick={() => setPreviewRun(run)}
                    sx={{
                      p: 1.75,
                      borderRadius: 2,
                      bgcolor: tokens.surface,
                      border: `1px solid ${tokens.border}`,
                      cursor: "pointer",
                    }}
                  >
                    <Stack direction="row" justifyContent="space-between" alignItems="center" sx={{ mb: 0.75, gap: 1 }}>
                      <Typography variant="subtitle2" fontWeight={600} noWrap>
                        {run.policy_name || run.policy_id}
                      </Typography>
                      <Chip
                        size="small"
                        label={run.dry_run ? "DRY-RUN" : run.status.toUpperCase()}
                        color={run.dry_run ? "info" : run.status === "completed" ? "success" : "error"}
                        variant="outlined"
                        sx={{ height: 20, fontSize: "0.68rem" }}
                      />
                    </Stack>
                    <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                      {ruleLabel(run.rule_type)} · {t("dashboard:lifecycle.colMatched", { defaultValue: "Matched" })}:{" "}
                      {run.matched_count} / {t("dashboard:lifecycle.colAffected", { defaultValue: "Affected" })}:{" "}
                      {run.affected_count} · {formatLifecycleBytes(run.reclaimed_bytes)}
                    </Typography>
                    <Typography variant="caption" color="text.disabled">
                      <TimeBadge datetime={new Date(run.started_at).toISOString()} />
                    </Typography>
                  </Paper>
                ))}
              </Stack>
            ) : (
              <TableContainer
                component={Paper}
                elevation={0}
                sx={{ borderRadius: 2.5, bgcolor: tokens.surface, border: `1px solid ${tokens.border}` }}
              >
                <Table size="small">
                  <TableHead>
                    <TableRow>
                      <TableCell>{t("dashboard:lifecycle.colPolicy", { defaultValue: "Policy" })}</TableCell>
                      <TableCell>{t("dashboard:lifecycle.colMode", { defaultValue: "Mode" })}</TableCell>
                      <TableCell>{t("dashboard:lifecycle.colStatus", { defaultValue: "Status" })}</TableCell>
                      <TableCell align="right">{t("dashboard:lifecycle.colMatched", { defaultValue: "Matched" })}</TableCell>
                      <TableCell align="right">{t("dashboard:lifecycle.colAffected", { defaultValue: "Affected" })}</TableCell>
                      <TableCell align="right">{t("dashboard:lifecycle.colBytes", { defaultValue: "Bytes" })}</TableCell>
                      <TableCell>{t("dashboard:lifecycle.colStarted", { defaultValue: "Started" })}</TableCell>
                      <TableCell align="right">{t("dashboard:lifecycle.colDetail", { defaultValue: "Details" })}</TableCell>
                    </TableRow>
                  </TableHead>
                  <TableBody>
                    {runs.map((run) => (
                      <TableRow key={run.id} hover>
                        <TableCell>
                          <Typography variant="body2" fontWeight={500}>
                            {run.policy_name || run.policy_id}
                          </Typography>
                          <Typography variant="caption" color="text.secondary">
                            {ruleLabel(run.rule_type)}
                          </Typography>
                        </TableCell>
                        <TableCell>
                          <Chip
                            size="small"
                            label={run.dry_run ? "Dry-Run" : "Live"}
                            color={run.dry_run ? "info" : "warning"}
                            variant="outlined"
                            sx={{ height: 22 }}
                          />
                        </TableCell>
                        <TableCell>
                          <Chip
                            size="small"
                            label={run.status}
                            color={run.status === "completed" ? "success" : run.status === "failed" ? "error" : "default"}
                            sx={{ height: 22 }}
                          />
                        </TableCell>
                        <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                          {run.matched_count}
                        </TableCell>
                        <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                          {run.affected_count}
                        </TableCell>
                        <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                          {formatLifecycleBytes(run.reclaimed_bytes)}
                        </TableCell>
                        <TableCell>
                          <TimeBadge datetime={new Date(run.started_at).toISOString()} />
                        </TableCell>
                        <TableCell align="right">
                          <Button size="small" onClick={() => setPreviewRun(run)}>
                            {t("dashboard:lifecycle.inspect", { defaultValue: "Inspect" })}
                          </Button>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </TableContainer>
            )}

            {totalRunPages > 1 && (
              <Stack alignItems="center" sx={{ mt: 2 }}>
                <Pagination
                  count={totalRunPages}
                  page={runsPage}
                  onChange={(_e, next) => {
                    setRunsPage(next);
                    void loadRuns(next, runsFilterPolicyId);
                  }}
                />
              </Stack>
            )}
          </Box>
        )}
      </Container>

      {/* Create / Edit Policy Dialog */}
      <Dialog open={editorOpen} onClose={() => setEditorOpen(false)} fullWidth maxWidth="sm">
        <DialogTitle>
          {editingId
            ? t("dashboard:lifecycle.editPolicyTitle", { defaultValue: "Edit Lifecycle Policy" })
            : t("dashboard:lifecycle.createPolicyTitle", { defaultValue: "New Lifecycle Policy" })}
        </DialogTitle>
        <DialogContent>
          <Stack spacing={2} sx={{ pt: 1 }}>
            {formError && <Alert severity="error">{formError}</Alert>}
            <TextField
              label={t("dashboard:lifecycle.fieldName", { defaultValue: "Policy Name" })}
              fullWidth
              size="small"
              value={draft.name}
              onChange={(e) => setDraft((d) => ({ ...d, name: e.target.value }))}
            />
            <FormControl size="small" fullWidth>
              <InputLabel id="lifecycle-rule-type-label">
                {t("dashboard:lifecycle.fieldRuleType", { defaultValue: "Rule Type" })}
              </InputLabel>
              <Select
                labelId="lifecycle-rule-type-label"
                label={t("dashboard:lifecycle.fieldRuleType", { defaultValue: "Rule Type" })}
                value={draft.rule_type}
                onChange={(e) => setDraft((d) => ({ ...d, rule_type: e.target.value as LifecycleRuleType }))}
              >
                <MenuItem value="trash_cleanup">{ruleLabel("trash_cleanup")}</MenuItem>
                <MenuItem value="expired_share_cleanup">{ruleLabel("expired_share_cleanup")}</MenuItem>
                <MenuItem value="storage_tier_migrate">{ruleLabel("storage_tier_migrate")}</MenuItem>
              </Select>
            </FormControl>
            <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5}>
              <TextField
                label={t("dashboard:lifecycle.fieldOlderThan", { defaultValue: "Older than (days)" })}
                type="number"
                size="small"
                fullWidth
                inputProps={{ min: 0, max: 36500 }}
                value={draft.filter.older_than_days}
                onChange={(e) =>
                  setDraft((d) => ({ ...d, filter: { ...d.filter, older_than_days: e.target.value } }))
                }
              />
              <TextField
                label={t("dashboard:lifecycle.fieldBatchLimit", { defaultValue: "Batch limit" })}
                type="number"
                size="small"
                fullWidth
                inputProps={{ min: 1, max: 500 }}
                value={draft.filter.batch_limit}
                onChange={(e) => setDraft((d) => ({ ...d, filter: { ...d.filter, batch_limit: e.target.value } }))}
              />
            </Stack>

            {draft.rule_type === "expired_share_cleanup" ? (
              <FormControlLabel
                control={
                  <Checkbox
                    checked={draft.filter.include_exhausted_shares}
                    onChange={(e) =>
                      setDraft((d) => ({
                        ...d,
                        filter: { ...d.filter, include_exhausted_shares: e.target.checked },
                      }))
                    }
                  />
                }
                label={t("dashboard:lifecycle.fieldIncludeExhausted", {
                  defaultValue: "Also clean shares with 0 remaining downloads",
                })}
              />
            ) : (
              <>
                <TextField
                  label={t("dashboard:lifecycle.fieldPathPrefix", { defaultValue: "Path prefix (optional, /vault blocked)" })}
                  placeholder="/Archive"
                  size="small"
                  fullWidth
                  value={draft.filter.path_prefix}
                  onChange={(e) => setDraft((d) => ({ ...d, filter: { ...d.filter, path_prefix: e.target.value } }))}
                />
                <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5}>
                  <TextField
                    label={t("dashboard:lifecycle.fieldExtensions", { defaultValue: "Extensions (comma-separated)" })}
                    placeholder="mp4, zip, raw"
                    size="small"
                    fullWidth
                    value={draft.filter.extensions_text}
                    onChange={(e) =>
                      setDraft((d) => ({ ...d, filter: { ...d.filter, extensions_text: e.target.value } }))
                    }
                  />
                  <TextField
                    label={t("dashboard:lifecycle.fieldMinSizeMb", { defaultValue: "Min size (MB)" })}
                    type="number"
                    size="small"
                    fullWidth
                    inputProps={{ min: 0, step: 0.5 }}
                    value={draft.filter.min_size_mb}
                    onChange={(e) => setDraft((d) => ({ ...d, filter: { ...d.filter, min_size_mb: e.target.value } }))}
                  />
                </Stack>
              </>
            )}

            {draft.rule_type === "storage_tier_migrate" && (
              <FormControl size="small" fullWidth>
                <InputLabel id="lifecycle-target-policy-label">
                  {t("dashboard:lifecycle.fieldTargetPolicy", { defaultValue: "Target Storage Policy" })}
                </InputLabel>
                <Select
                  labelId="lifecycle-target-policy-label"
                  label={t("dashboard:lifecycle.fieldTargetPolicy", { defaultValue: "Target Storage Policy" })}
                  value={draft.filter.target_policy_id}
                  onChange={(e) =>
                    setDraft((d) => ({ ...d, filter: { ...d.filter, target_policy_id: e.target.value } }))
                  }
                >
                  {storagePolicies.map((sp) => (
                    <MenuItem key={sp.id} value={String(sp.id)}>
                      {sp.name} ({sp.type})
                    </MenuItem>
                  ))}
                </Select>
              </FormControl>
            )}

            <TextField
              label={t("dashboard:lifecycle.fieldCron", { defaultValue: "Schedule Cron (optional, 5 fields)" })}
              placeholder="0 3 * * *"
              size="small"
              fullWidth
              value={draft.schedule_cron}
              onChange={(e) => setDraft((d) => ({ ...d, schedule_cron: e.target.value }))}
              helperText={t("dashboard:lifecycle.cronHint", {
                defaultValue: "Leave blank for manual / dry-run execution only.",
              })}
            />

            <FormControlLabel
              control={
                <Switch
                  checked={draft.enabled}
                  onChange={(e) => setDraft((d) => ({ ...d, enabled: e.target.checked }))}
                />
              }
              label={t("dashboard:lifecycle.fieldEnabled", { defaultValue: "Enable policy" })}
            />
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setEditorOpen(false)}>
            {t("common:cancel", { defaultValue: "Cancel" })}
          </Button>
          <LoadingButton variant="contained" loading={savingPolicy} onClick={() => void handleSavePolicy()}>
            {t("dashboard:lifecycle.save", { defaultValue: "Save Policy" })}
          </LoadingButton>
        </DialogActions>
      </Dialog>

      {/* Dry-Run / Run Summary Preview Dialog */}
      <Dialog open={Boolean(previewRun)} onClose={() => setPreviewRun(null)} fullWidth maxWidth="md">
        <DialogTitle>
          <Stack direction="row" alignItems="center" spacing={1} sx={{ flexWrap: "wrap" }}>
            <Typography variant="h6" fontWeight={600}>
              {previewRun?.dry_run
                ? t("dashboard:lifecycle.previewTitle", { defaultValue: "Dry-Run Preview" })
                : t("dashboard:lifecycle.runResultTitle", { defaultValue: "Execution Summary" })}
            </Typography>
            {previewRun && (
              <Chip
                size="small"
                color={previewRun.dry_run ? "info" : previewRun.status === "completed" ? "success" : "error"}
                label={previewRun.dry_run ? "READ-ONLY" : previewRun.status.toUpperCase()}
              />
            )}
          </Stack>
        </DialogTitle>
        <DialogContent dividers>
          {previewRun && (
            <Stack spacing={2}>
              {previewRun.dry_run && (
                <Alert severity="info">
                  {t("dashboard:lifecycle.dryRunNotice", {
                    defaultValue: "Read-only preview: zero files, shares, or database records were modified.",
                  })}
                </Alert>
              )}
              <Grid container spacing={1.5}>
                <Grid item xs={6} sm={3}>
                  <Typography variant="caption" color="text.secondary">
                    {t("dashboard:lifecycle.colMatched", { defaultValue: "Matched" })}
                  </Typography>
                  <Typography variant="h6" fontWeight={600} sx={{ fontVariantNumeric: "tabular-nums" }}>
                    {previewRun.matched_count}
                  </Typography>
                </Grid>
                <Grid item xs={6} sm={3}>
                  <Typography variant="caption" color="text.secondary">
                    {t("dashboard:lifecycle.colAffected", { defaultValue: "Affected" })}
                  </Typography>
                  <Typography variant="h6" fontWeight={600} sx={{ fontVariantNumeric: "tabular-nums" }}>
                    {previewRun.affected_count}
                  </Typography>
                </Grid>
                <Grid item xs={6} sm={3}>
                  <Typography variant="caption" color="text.secondary">
                    {t("dashboard:lifecycle.skipped", { defaultValue: "Skipped" })}
                  </Typography>
                  <Typography variant="h6" fontWeight={600} sx={{ fontVariantNumeric: "tabular-nums" }}>
                    {previewRun.summary?.skipped_count ?? 0}
                  </Typography>
                </Grid>
                <Grid item xs={6} sm={3}>
                  <Typography variant="caption" color="text.secondary">
                    {t("dashboard:lifecycle.colBytes", { defaultValue: "Bytes" })}
                  </Typography>
                  <Typography variant="h6" fontWeight={600} sx={{ fontVariantNumeric: "tabular-nums" }}>
                    {formatLifecycleBytes(previewRun.reclaimed_bytes)}
                  </Typography>
                </Grid>
              </Grid>

              {previewRun.summary?.skipped_reasons &&
                Object.keys(previewRun.summary.skipped_reasons).length > 0 && (
                  <Stack direction="row" spacing={0.75} sx={{ flexWrap: "wrap", rowGap: 0.75 }}>
                    {Object.entries(previewRun.summary.skipped_reasons).map(([reason, count]) => (
                      <Chip key={reason} size="small" variant="outlined" label={`${reason}: ${count}`} />
                    ))}
                  </Stack>
                )}

              {previewRun.summary?.errors && previewRun.summary.errors.length > 0 && (
                <Alert severity="warning">
                  {previewRun.summary.errors.slice(0, 5).map((err, i) => (
                    <Typography key={i} variant="caption" sx={{ display: "block" }}>
                      {err}
                    </Typography>
                  ))}
                </Alert>
              )}

              <Box>
                <Typography variant="subtitle2" fontWeight={600} sx={{ mb: 1 }}>
                  {t("dashboard:lifecycle.sampleItems", { defaultValue: "Matched Sample Items (up to 50)" })}
                </Typography>
                {(previewRun.summary?.samples ?? []).length === 0 ? (
                  <Typography variant="body2" color="text.secondary">
                    {t("dashboard:lifecycle.noMatches", { defaultValue: "No items matched this policy." })}
                  </Typography>
                ) : (
                  <TableContainer
                    component={Paper}
                    elevation={0}
                    sx={{ border: `1px solid ${tokens.border}`, maxHeight: 300 }}
                  >
                    <Table size="small" stickyHeader>
                      <TableHead>
                        <TableRow>
                          <TableCell>{t("dashboard:lifecycle.colItem", { defaultValue: "Item" })}</TableCell>
                          <TableCell>{t("dashboard:lifecycle.colAction", { defaultValue: "Action" })}</TableCell>
                          <TableCell>{t("dashboard:lifecycle.colReason", { defaultValue: "Reason" })}</TableCell>
                          <TableCell align="right">{t("dashboard:lifecycle.colSize", { defaultValue: "Size" })}</TableCell>
                        </TableRow>
                      </TableHead>
                      <TableBody>
                        {previewRun.summary.samples.map((s, idx) => (
                          <TableRow key={`${s.id}-${idx}`}>
                            <TableCell>
                              <Typography variant="body2" noWrap sx={{ maxWidth: 260 }}>
                                {s.name || s.id}
                              </Typography>
                              {s.path && (
                                <Typography variant="caption" color="text.disabled" noWrap sx={{ display: "block", maxWidth: 260 }}>
                                  {s.path}
                                </Typography>
                              )}
                            </TableCell>
                            <TableCell>
                              <Chip size="small" variant="outlined" label={s.action || "—"} sx={{ height: 20 }} />
                            </TableCell>
                            <TableCell>
                              <Typography variant="caption" color="text.secondary">
                                {s.reason}
                              </Typography>
                            </TableCell>
                            <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                              {s.size ? formatLifecycleBytes(s.size) : "—"}
                            </TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  </TableContainer>
                )}
              </Box>
            </Stack>
          )}
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setPreviewRun(null)}>
            {t("common:close", { defaultValue: "Close" })}
          </Button>
        </DialogActions>
      </Dialog>

      {/* Run Confirmation Dialog */}
      <Dialog open={Boolean(confirmRunPolicy)} onClose={() => setConfirmRunPolicy(null)} maxWidth="xs" fullWidth>
        <DialogTitle>{t("dashboard:lifecycle.confirmRunTitle", { defaultValue: "Execute lifecycle policy?" })}</DialogTitle>
        <DialogContent>
          <Typography variant="body2" color="text.secondary">
            {t("dashboard:lifecycle.confirmRunDesc", {
              defaultValue:
                "This will apply \"{{name}}\" ({{rule}}) immediately and record an audit log entry. Consider running Dry-Run first if you haven't reviewed matched items.",
              name: confirmRunPolicy?.name ?? "",
              rule: confirmRunPolicy ? ruleLabel(confirmRunPolicy.rule_type) : "",
            })}
          </Typography>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setConfirmRunPolicy(null)}>
            {t("common:cancel", { defaultValue: "Cancel" })}
          </Button>
          <Button variant="contained" color="warning" onClick={() => void handleConfirmRun()}>
            {t("dashboard:lifecycle.confirmRunBtn", { defaultValue: "Execute Now" })}
          </Button>
        </DialogActions>
      </Dialog>

      {/* Delete Confirmation Dialog */}
      <Dialog open={Boolean(confirmDeletePolicy)} onClose={() => setConfirmDeletePolicy(null)} maxWidth="xs" fullWidth>
        <DialogTitle>{t("dashboard:lifecycle.confirmDeleteTitle", { defaultValue: "Delete policy?" })}</DialogTitle>
        <DialogContent>
          <Typography variant="body2" color="text.secondary">
            {t("dashboard:lifecycle.confirmDeleteDesc", {
              defaultValue: "Delete \"{{name}}\"? Historical run logs will be preserved for auditing.",
              name: confirmDeletePolicy?.name ?? "",
            })}
          </Typography>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setConfirmDeletePolicy(null)}>
            {t("common:cancel", { defaultValue: "Cancel" })}
          </Button>
          <Button variant="contained" color="error" onClick={() => void handleConfirmDelete()}>
            {t("dashboard:lifecycle.delete", { defaultValue: "Delete" })}
          </Button>
        </DialogActions>
      </Dialog>
    </PageContainer>
  );
};

export default LifecyclePage;
