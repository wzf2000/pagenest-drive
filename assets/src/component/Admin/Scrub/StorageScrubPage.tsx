import { LoadingButton } from "@mui/lab";
import {
  Alert,
  Box,
  Checkbox,
  Chip,
  Container,
  DialogContent,
  Divider,
  FormControlLabel,
  Grid,
  MenuItem,
  Pagination,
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
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { getStoragePolicyList } from "../../../api/api.ts";
import { StoragePolicy } from "../../../api/dashboard.ts";
import { PolicyType } from "../../../api/explorer.ts";
import {
  ScrubRunDTO,
  sendGetScrubRun,
  sendListScrubRuns,
  sendTriggerScrub,
} from "../../../api/extAdminOps.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import Nothing from "../../Common/Nothing.tsx";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import {
  DenseSelect,
  SecondaryButton,
  StyledTableContainerPaper,
} from "../../Common/StyledComponents.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import Play from "../../Icons/Play.tsx";
import WrenchSettings from "../../Icons/WrenchSettings.tsx";
import PageContainer from "../../Pages/PageContainer.tsx";
import PageHeader from "../../Pages/PageHeader.tsx";
import {
  formatStorageBytes,
  hasSelectedRepairAction,
  normalizeRepairOptions,
  ScrubRepairOptions,
  summarizeScrubMetrics,
} from "./scrubLogic.ts";

const PAGE_SIZE = 10;

const StorageScrubPage = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));

  const [policies, setPolicies] = useState<StoragePolicy[]>([]);
  const [selectedPolicyId, setSelectedPolicyId] = useState<string>("");
  const [runs, setRuns] = useState<ScrubRunDTO[]>([]);
  const [activeRun, setActiveRun] = useState<ScrubRunDTO | null>(null);
  const [page, setPage] = useState(1);
  const [totalRuns, setTotalRuns] = useState(0);
  const [loading, setLoading] = useState(true);
  const [runningScrub, setRunningScrub] = useState(false);
  const [detailTab, setDetailTab] = useState(0);

  const [repairOpen, setRepairOpen] = useState(false);
  const [repairOpts, setRepairOpts] = useState<ScrubRepairOptions>({
    fix_refcounts: true,
    quarantine_orphans: true,
    delete_orphans: false,
  });

  const loadData = useCallback(
    async (targetPage = page) => {
      setLoading(true);
      try {
        const [polRes, runRes] = await Promise.all([
          dispatch(getStoragePolicyList({ page: 1, page_size: 200, order_by: "id", order_direction: "asc" })),
          dispatch(sendListScrubRuns(targetPage, PAGE_SIZE)),
        ]);
        const localPolicies = (polRes.policies || []).filter((p) => p.type === PolicyType.local);
        setPolicies(localPolicies);
        const list = runRes.items || [];
        setRuns(list);
        setTotalRuns(runRes.pagination?.total_items ?? list.length);
        if (list.length > 0 && !activeRun) {
          setActiveRun(list[0]);
        }
      } catch {
        // handled
      } finally {
        setLoading(false);
      }
    },
    [dispatch, page, activeRun],
  );

  useEffect(() => {
    loadData(page);
  }, [page]);

  const triggerDryRun = async () => {
    setRunningScrub(true);
    try {
      const pid = selectedPolicyId ? Number(selectedPolicyId) : undefined;
      const run = await dispatch(sendTriggerScrub({ policy_id: pid, mode: "dry_run" }));
      setActiveRun(run);
      setPage(1);
      loadData(1);
      enqueueSnackbar(t("dashboard:scrub.dryRunComplete"), {
        variant: "success",
        action: DefaultCloseAction,
      });
    } catch {
      // handled
    } finally {
      setRunningScrub(false);
    }
  };

  const triggerRepair = async () => {
    if (!hasSelectedRepairAction(repairOpts)) {
      return;
    }
    setRunningScrub(true);
    try {
      const pid = selectedPolicyId ? Number(selectedPolicyId) : undefined;
      const run = await dispatch(
        sendTriggerScrub({
          policy_id: pid,
          mode: "repair",
          ...repairOpts,
        }),
      );
      setActiveRun(run);
      setRepairOpen(false);
      setPage(1);
      loadData(1);
      enqueueSnackbar(t("dashboard:scrub.repairComplete", { count: run.repaired_count }), {
        variant: "success",
        action: DefaultCloseAction,
      });
    } catch {
      // handled
    } finally {
      setRunningScrub(false);
    }
  };

  const selectRun = async (id: string) => {
    try {
      const full = await dispatch(sendGetScrubRun(id));
      setActiveRun(full);
    } catch {
      // handled
    }
  };

  const summary = summarizeScrubMetrics(activeRun);
  const policyLabel = (pid?: number) => {
    if (!pid) return t("dashboard:scrub.allLocalPolicies");
    return policies.find((p) => p.id === pid)?.name || `#${pid}`;
  };
  const totalPages = Math.max(1, Math.ceil(totalRuns / PAGE_SIZE));

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <PageHeader
          title={t("dashboard:nav.scrub")}
          loading={loading}
          onRefresh={() => loadData(page)}
        />

        <Typography variant="body2" color="text.secondary" sx={{ mt: -2.5, mb: 2.5 }}>
          {t("dashboard:scrub.subtitle")}
        </Typography>

        <Paper variant="outlined" sx={{ p: 2, mb: 2.5, boxShadow: "none" }}>
          <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5} alignItems={{ sm: "center" }}>
            <DenseSelect
              size="small"
              sx={{ minWidth: 260 }}
              displayEmpty
              value={selectedPolicyId}
              onChange={(e) => setSelectedPolicyId(String(e.target.value))}
            >
              <MenuItem value="">{t("dashboard:scrub.allLocalPolicies")}</MenuItem>
              {policies.map((p) => (
                <MenuItem key={p.id} value={String(p.id)}>
                  {p.name} (#{p.id})
                </MenuItem>
              ))}
            </DenseSelect>

            <LoadingButton
              variant="contained"
              startIcon={<Play />}
              loading={runningScrub}
              onClick={triggerDryRun}
            >
              {t("dashboard:scrub.dryRunButton")}
            </LoadingButton>

            <SecondaryButton
              variant="outlined"
              startIcon={<WrenchSettings />}
              disabled={runningScrub}
              onClick={() => setRepairOpen(true)}
            >
              {t("dashboard:scrub.repairButton")}
            </SecondaryButton>

            <Box sx={{ flexGrow: 1 }} />
            <Typography variant="caption" color="text.secondary">
              {t("dashboard:scrub.graceWindowHint")}
            </Typography>
          </Stack>
        </Paper>

        {activeRun && (
          <Box sx={{ mb: 3 }}>
            <Grid container spacing={2} sx={{ mb: 2.5 }}>
              <Grid item xs={6} md={3}>
                <Paper variant="outlined" sx={{ p: 2, boxShadow: "none" }}>
                  <Typography variant="caption" color="text.secondary">
                    {t("dashboard:scrub.metricScanned")}
                  </Typography>
                  <Typography variant="h5" sx={{ fontVariantNumeric: "tabular-nums", fontWeight: 600, mt: 0.5 }}>
                    {activeRun.scanned_entities} / {activeRun.scanned_files_on_disk}
                  </Typography>
                </Paper>
              </Grid>
              <Grid item xs={6} md={3}>
                <Paper variant="outlined" sx={{ p: 2, boxShadow: "none" }}>
                  <Typography variant="caption" color="text.secondary">
                    {t("dashboard:scrub.metricMissing")}
                  </Typography>
                  <Typography
                    variant="h5"
                    color={summary.missingCount > 0 ? "error.main" : "text.primary"}
                    sx={{ fontVariantNumeric: "tabular-nums", fontWeight: 600, mt: 0.5 }}
                  >
                    {summary.missingCount}
                  </Typography>
                </Paper>
              </Grid>
              <Grid item xs={6} md={3}>
                <Paper variant="outlined" sx={{ p: 2, boxShadow: "none" }}>
                  <Typography variant="caption" color="text.secondary">
                    {t("dashboard:scrub.metricDrifts")}
                  </Typography>
                  <Typography
                    variant="h5"
                    color={summary.driftCount > 0 ? "warning.main" : "text.primary"}
                    sx={{ fontVariantNumeric: "tabular-nums", fontWeight: 600, mt: 0.5 }}
                  >
                    {summary.driftCount}
                  </Typography>
                </Paper>
              </Grid>
              <Grid item xs={6} md={3}>
                <Paper variant="outlined" sx={{ p: 2, boxShadow: "none" }}>
                  <Typography variant="caption" color="text.secondary">
                    {t("dashboard:scrub.metricOrphans")}
                  </Typography>
                  <Typography
                    variant="h5"
                    color={summary.orphanCount > 0 ? "warning.main" : "text.primary"}
                    sx={{ fontVariantNumeric: "tabular-nums", fontWeight: 600, mt: 0.5 }}
                  >
                    {summary.orphanCount} ({formatStorageBytes(summary.orphanBytes)})
                  </Typography>
                </Paper>
              </Grid>
            </Grid>

            <StyledTableContainerPaper sx={{ mb: 2 }}>
              <Box sx={{ borderBottom: 1, borderColor: "divider", px: { xs: 1, sm: 2 } }}>
                <Tabs
                  value={detailTab}
                  onChange={(_, v) => setDetailTab(v)}
                  variant={isMobile ? "standard" : "scrollable"}
                  scrollButtons={false}
                  sx={{
                    minHeight: { xs: 36, sm: 40 },
                    "& .MuiTabs-flexContainer": {
                      flexWrap: { xs: "wrap", sm: "nowrap" },
                    },
                    "& .MuiTabs-indicator": {
                      display: { xs: "none", sm: "block" },
                    },
                    "& .MuiTab-root": {
                      minHeight: { xs: 36, sm: 40 },
                      px: { xs: 1, sm: 2 },
                      py: { xs: 0.75, sm: 1 },
                      minWidth: "auto",
                      fontSize: { xs: "0.78rem", sm: "0.875rem" },
                    },
                    "& .MuiTab-root.Mui-selected": {
                      borderBottom: { xs: "2px solid", sm: "none" },
                      borderColor: { xs: "primary.main", sm: "transparent" },
                    },
                  }}
                >
                  <Tab
                    label={`${t("dashboard:scrub.tabOrphans")} (${activeRun.summary?.orphans?.length ?? 0})`}
                  />
                  <Tab
                    label={`${t("dashboard:scrub.tabMissing")} (${activeRun.summary?.missing_physical?.length ?? 0})`}
                  />
                  <Tab
                    label={`${t("dashboard:scrub.tabDrifts")} (${activeRun.summary?.refcount_drifts?.length ?? 0})`}
                  />
                  <Tab
                    label={`${t("dashboard:scrub.tabRepaired")} (${activeRun.summary?.repaired?.length ?? 0})`}
                  />
                </Tabs>
              </Box>
              <TableContainer sx={{ maxHeight: 320 }}>
                <Table size="small" stickyHeader>
                  {detailTab === 0 && (
                    <>
                      <TableHead>
                        <TableRow>
                          <TableCell sx={{ width: "56%" }}>{t("dashboard:scrub.colPath")}</TableCell>
                          <TableCell align="right" sx={{ width: "18%", whiteSpace: "nowrap" }}>
                            {t("dashboard:scrub.colSize")}
                          </TableCell>
                          <TableCell align="right" sx={{ width: "26%", whiteSpace: "nowrap" }}>
                            {t("dashboard:scrub.colModified")}
                          </TableCell>
                        </TableRow>
                      </TableHead>
                      <TableBody>
                        {(activeRun.summary?.orphans || []).length === 0 ? (
                          <TableRow>
                            <TableCell colSpan={3} align="center" sx={{ py: 3 }}>
                              {t("dashboard:scrub.noFindings")}
                            </TableCell>
                          </TableRow>
                        ) : (
                          activeRun.summary!.orphans!.map((o, i) => (
                            <TableRow key={i}>
                              <TableCell sx={{ fontFamily: "monospace", fontSize: "0.75rem" }}>
                                {o.relative_path}
                              </TableCell>
                              <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                                {formatStorageBytes(o.size)}
                              </TableCell>
                              <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                                <TimeBadge datetime={o.modified_at} />
                              </TableCell>
                            </TableRow>
                          ))
                        )}
                      </TableBody>
                    </>
                  )}
                  {detailTab === 1 && (
                    <>
                      <TableHead>
                        <TableRow>
                          <TableCell sx={{ width: "16%", whiteSpace: "nowrap" }}>Entity ID</TableCell>
                          <TableCell sx={{ width: "60%" }}>{t("dashboard:scrub.colPath")}</TableCell>
                          <TableCell align="right" sx={{ width: "24%", whiteSpace: "nowrap" }}>
                            {t("dashboard:scrub.colSize")}
                          </TableCell>
                        </TableRow>
                      </TableHead>
                      <TableBody>
                        {(activeRun.summary?.missing_physical || []).length === 0 ? (
                          <TableRow>
                            <TableCell colSpan={3} align="center" sx={{ py: 3 }}>
                              {t("dashboard:scrub.noFindings")}
                            </TableCell>
                          </TableRow>
                        ) : (
                          activeRun.summary!.missing_physical!.map((m, i) => (
                            <TableRow key={i}>
                              <TableCell sx={{ fontVariantNumeric: "tabular-nums" }}>{m.entity_id}</TableCell>
                              <TableCell sx={{ fontFamily: "monospace", fontSize: "0.75rem" }}>
                                {m.source}
                              </TableCell>
                              <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                                {formatStorageBytes(m.size)}
                              </TableCell>
                            </TableRow>
                          ))
                        )}
                      </TableBody>
                    </>
                  )}
                  {detailTab === 2 && (
                    <>
                      <TableHead>
                        <TableRow>
                          <TableCell sx={{ width: "16%", whiteSpace: "nowrap" }}>Entity ID</TableCell>
                          <TableCell sx={{ width: "58%" }}>{t("dashboard:scrub.colPath")}</TableCell>
                          <TableCell align="right" sx={{ width: "26%", whiteSpace: "nowrap" }}>
                            {t("dashboard:scrub.colRecordedActual")}
                          </TableCell>
                        </TableRow>
                      </TableHead>
                      <TableBody>
                        {(activeRun.summary?.refcount_drifts || []).length === 0 ? (
                          <TableRow>
                            <TableCell colSpan={3} align="center" sx={{ py: 3 }}>
                              {t("dashboard:scrub.noFindings")}
                            </TableCell>
                          </TableRow>
                        ) : (
                          activeRun.summary!.refcount_drifts!.map((d, i) => (
                            <TableRow key={i}>
                              <TableCell sx={{ fontVariantNumeric: "tabular-nums" }}>{d.entity_id}</TableCell>
                              <TableCell sx={{ fontFamily: "monospace", fontSize: "0.75rem" }}>
                                {d.source}
                              </TableCell>
                              <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                                {d.recorded_ref_count} → {d.actual_link_count}
                              </TableCell>
                            </TableRow>
                          ))
                        )}
                      </TableBody>
                    </>
                  )}
                  {detailTab === 3 && (
                    <>
                      <TableHead>
                        <TableRow>
                          <TableCell sx={{ width: "22%", whiteSpace: "nowrap" }}>{t("dashboard:scrub.colRepairKind")}</TableCell>
                          <TableCell sx={{ width: "42%" }}>{t("dashboard:scrub.colPath")}</TableCell>
                          <TableCell sx={{ width: "36%" }}>{t("dashboard:scrub.colDetail")}</TableCell>
                        </TableRow>
                      </TableHead>
                      <TableBody>
                        {(activeRun.summary?.repaired || []).length === 0 ? (
                          <TableRow>
                            <TableCell colSpan={3} align="center" sx={{ py: 3 }}>
                              {t("dashboard:scrub.noFindings")}
                            </TableCell>
                          </TableRow>
                        ) : (
                          activeRun.summary!.repaired!.map((r, i) => (
                            <TableRow key={i}>
                              <TableCell>
                                <Chip size="small" label={r.kind} />
                              </TableCell>
                              <TableCell sx={{ fontFamily: "monospace", fontSize: "0.75rem" }}>
                                {r.target}
                              </TableCell>
                              <TableCell sx={{ fontFamily: "monospace", fontSize: "0.75rem" }}>
                                {r.detail}
                              </TableCell>
                            </TableRow>
                          ))
                        )}
                      </TableBody>
                    </>
                  )}
                </Table>
              </TableContainer>
            </StyledTableContainerPaper>
          </Box>
        )}

        <Typography variant="subtitle2" sx={{ mb: 1 }}>
          {t("dashboard:scrub.historyTitle")}
        </Typography>

        <StyledTableContainerPaper>
          {isMobile ? (
            <Stack divider={<Divider />}>
              {loading ? (
                [...Array(3)].map((_, i) => (
                  <Box key={i} sx={{ p: 1.5 }}>
                    <Skeleton height={44} />
                  </Box>
                ))
              ) : runs.length === 0 ? (
                <Box sx={{ py: 4, px: 2, textAlign: "center" }}>
                  <Nothing primary={t("dashboard:scrub.emptyTitle")} secondary={t("dashboard:scrub.emptyDesc")} />
                </Box>
              ) : (
                runs.map((r) => {
                  const s = summarizeScrubMetrics(r);
                  const isSelected = activeRun?.id === r.id;
                  return (
                    <Box
                      key={r.id}
                      onClick={() => selectRun(r.id)}
                      sx={{
                        p: 1.5,
                        cursor: "pointer",
                        bgcolor: isSelected ? theme.palette.action.selected : undefined,
                      }}
                    >
                      <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                        <Typography variant="caption" noWrap sx={{ fontFamily: "monospace", minWidth: 0 }}>
                          {r.id}
                        </Typography>
                        <Stack direction="row" spacing={0.5} sx={{ flexShrink: 0 }}>
                          <Chip
                            size="small"
                            variant="outlined"
                            color={r.mode === "repair" ? "warning" : "default"}
                            label={r.mode}
                          />
                          <Chip
                            size="small"
                            color={r.status === "completed" ? "success" : r.status === "failed" ? "error" : "default"}
                            label={r.status}
                          />
                        </Stack>
                      </Stack>
                      <Stack
                        direction="row"
                        alignItems="center"
                        justifyContent="space-between"
                        spacing={1}
                        sx={{ mt: 0.75, fontVariantNumeric: "tabular-nums" }}
                      >
                        <Typography variant="caption" color="text.secondary" noWrap>
                          {policyLabel(r.policy_id)} · {t("dashboard:scrub.colIssues")}: {s.totalIssues} ·{" "}
                          {t("dashboard:scrub.colRepaired")}: {r.repaired_count}
                        </Typography>
                        <Typography variant="caption" color="text.secondary" sx={{ flexShrink: 0 }}>
                          <TimeBadge datetime={r.started_at} />
                        </Typography>
                      </Stack>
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
                  <TableCell>Run</TableCell>
                  <TableCell>{t("dashboard:scrub.colPolicy")}</TableCell>
                  <TableCell>{t("dashboard:scrub.colMode")}</TableCell>
                  <TableCell>{t("dashboard:scrub.colStatus")}</TableCell>
                  <TableCell align="right">{t("dashboard:scrub.colIssues")}</TableCell>
                  <TableCell align="right">{t("dashboard:scrub.colRepaired")}</TableCell>
                  <TableCell>{t("dashboard:scrub.colStarted")}</TableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {loading ? (
                  [...Array(3)].map((_, i) => (
                    <TableRow key={i}>
                      <TableCell colSpan={7}>
                        <Skeleton height={28} />
                      </TableCell>
                    </TableRow>
                  ))
                ) : runs.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={7} align="center" sx={{ py: 4 }}>
                      <Nothing primary={t("dashboard:scrub.emptyTitle")} secondary={t("dashboard:scrub.emptyDesc")} />
                    </TableCell>
                  </TableRow>
                ) : (
                  runs.map((r) => {
                    const s = summarizeScrubMetrics(r);
                    return (
                      <TableRow
                        key={r.id}
                        hover
                        selected={activeRun?.id === r.id}
                        sx={{ cursor: "pointer" }}
                        onClick={() => selectRun(r.id)}
                      >
                        <TableCell sx={{ fontFamily: "monospace", fontSize: "0.75rem" }}>{r.id}</TableCell>
                        <TableCell>{policyLabel(r.policy_id)}</TableCell>
                        <TableCell>
                          <Chip
                            size="small"
                            variant="outlined"
                            color={r.mode === "repair" ? "warning" : "default"}
                            label={r.mode}
                          />
                        </TableCell>
                        <TableCell>
                          <Chip
                            size="small"
                            color={r.status === "completed" ? "success" : r.status === "failed" ? "error" : "default"}
                            label={r.status}
                          />
                        </TableCell>
                        <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                          {s.totalIssues}
                        </TableCell>
                        <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                          {r.repaired_count}
                        </TableCell>
                        <TableCell sx={{ fontVariantNumeric: "tabular-nums" }}>
                          <TimeBadge datetime={r.started_at} />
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
          title={t("dashboard:scrub.repairDialogTitle")}
          showActions
          showCancel
          loading={runningScrub}
          disabled={!hasSelectedRepairAction(repairOpts)}
          okText={t("dashboard:scrub.confirmRepairButton")}
          onAccept={triggerRepair}
          dialogProps={{
            open: repairOpen,
            onClose: () => setRepairOpen(false),
            maxWidth: "sm",
            fullWidth: true,
          }}
        >
          <DialogContent dividers>
            <Stack spacing={1.5}>
              <Typography variant="body2" color="text.secondary">
                {t("dashboard:scrub.repairDialogDesc")}
              </Typography>
              <FormControlLabel
                control={
                  <Checkbox
                    checked={repairOpts.fix_refcounts}
                    onChange={(e) =>
                      setRepairOpts((prev) => normalizeRepairOptions(prev, "fix_refcounts", e.target.checked))
                    }
                  />
                }
                label={t("dashboard:scrub.optFixRefcounts")}
              />
              <FormControlLabel
                control={
                  <Checkbox
                    checked={repairOpts.quarantine_orphans}
                    onChange={(e) =>
                      setRepairOpts((prev) =>
                        normalizeRepairOptions(prev, "quarantine_orphans", e.target.checked),
                      )
                    }
                  />
                }
                label={t("dashboard:scrub.optQuarantineOrphans")}
              />
              <FormControlLabel
                control={
                  <Checkbox
                    checked={repairOpts.delete_orphans}
                    onChange={(e) =>
                      setRepairOpts((prev) => normalizeRepairOptions(prev, "delete_orphans", e.target.checked))
                    }
                  />
                }
                label={t("dashboard:scrub.optDeleteOrphans")}
              />
              {repairOpts.delete_orphans && (
                <Alert severity="warning">{t("dashboard:scrub.deleteWarning")}</Alert>
              )}
            </Stack>
          </DialogContent>
        </DraggableDialog>
      </Container>
    </PageContainer>
  );
};

export default StorageScrubPage;
