import {
  Box,
  Button,
  Chip,
  Container,
  DialogContent,
  Divider,
  Drawer,
  Grid,
  IconButton,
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
  AuditLogDTO,
  downloadAuditExport,
  sendListAuditLogs,
} from "../../../api/extAdminOps.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import Nothing from "../../Common/Nothing.tsx";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import {
  DenseFilledTextField,
  DenseSelect,
  SecondaryButton,
  StyledTableContainerPaper,
} from "../../Common/StyledComponents.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import Dismiss from "../../Icons/Dismiss.tsx";
import Download from "../../Icons/Download.tsx";
import Search from "../../Icons/Search.tsx";
import ShieldFilled from "../../Icons/ShieldFilled.tsx";
import PageContainer from "../../Pages/PageContainer.tsx";
import PageHeader from "../../Pages/PageHeader.tsx";
import {
  AUDIT_CATEGORIES,
  AUDIT_OUTCOMES,
  AuditDatePreset,
  AuditFilterState,
  computeDatePresetRange,
  getOutcomeColorToken,
  normalizeAuditFilterParams,
} from "./auditLogLogic.ts";

const PAGE_SIZE = 25;

const AuditLogPage = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));

  const [filter, setFilter] = useState<AuditFilterState>({
    q: "",
    category: "",
    action: "",
    outcome: "",
    from: "",
    to: "",
    page: 1,
    page_size: PAGE_SIZE,
  });
  const [datePreset, setDatePreset] = useState<AuditDatePreset>("all");
  const [items, setItems] = useState<AuditLogDTO[]>([]);
  const [totalItems, setTotalItems] = useState(0);
  const [loading, setLoading] = useState(true);
  const [exporting, setExporting] = useState<"csv" | "json" | null>(null);
  const [selected, setSelected] = useState<AuditLogDTO | null>(null);

  const loadLogs = useCallback(
    async (targetFilter = filter) => {
      setLoading(true);
      try {
        const res = await dispatch(sendListAuditLogs(normalizeAuditFilterParams(targetFilter)));
        setItems(res.items || []);
        setTotalItems(res.pagination?.total_items ?? (res.items?.length || 0));
      } catch {
        // handled
      } finally {
        setLoading(false);
      }
    },
    [dispatch, filter],
  );

  useEffect(() => {
    loadLogs(filter);
  }, [filter.category, filter.outcome, filter.page, filter.from, filter.to]);

  const handleSearchSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const next = { ...filter, page: 1 };
    setFilter(next);
    loadLogs(next);
  };

  const applyDatePreset = (preset: AuditDatePreset) => {
    setDatePreset(preset);
    const { from, to } = computeDatePresetRange(preset);
    setFilter((prev) => ({ ...prev, from, to, page: 1 }));
  };

  const handleExport = async (format: "csv" | "json") => {
    setExporting(format);
    try {
      await dispatch(downloadAuditExport(normalizeAuditFilterParams(filter), format) as any);
      enqueueSnackbar(t("dashboard:audit.exportStarted", { format: format.toUpperCase() }), {
        variant: "success",
        action: DefaultCloseAction,
      });
    } catch (err: unknown) {
      enqueueSnackbar(err instanceof Error ? err.message : t("dashboard:audit.exportFailed"), {
        variant: "error",
        action: DefaultCloseAction,
      });
    } finally {
      setExporting(null);
    }
  };

  const totalPages = Math.max(1, Math.ceil(totalItems / PAGE_SIZE));

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <PageHeader
          title={t("dashboard:nav.audit")}
          loading={loading}
          onRefresh={() => loadLogs(filter)}
          secondaryAction={
            <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
              <SecondaryButton
                size="small"
                startIcon={<Download />}
                disabled={exporting !== null}
                onClick={() => handleExport("csv")}
              >
                {t("dashboard:audit.exportCsv")}
              </SecondaryButton>
              <SecondaryButton
                size="small"
                startIcon={<Download />}
                disabled={exporting !== null}
                onClick={() => handleExport("json")}
              >
                {t("dashboard:audit.exportJson")}
              </SecondaryButton>
            </Stack>
          }
        />

        <Typography variant="body2" color="text.secondary" sx={{ mt: -2.5, mb: 2.5 }}>
          {t("dashboard:audit.subtitle")}
        </Typography>

        <Paper
          variant="outlined"
          sx={{ p: 2, mb: 2.5, boxShadow: "none" }}
          component="form"
          onSubmit={handleSearchSubmit}
        >
          <Grid container spacing={1.5} alignItems="center">
            <Grid item xs={12} md={3.5}>
              <DenseFilledTextField
                fullWidth
                size="small"
                placeholder={t("dashboard:audit.searchPlaceholder")}
                value={filter.q}
                onChange={(e) => setFilter((prev) => ({ ...prev, q: e.target.value }))}
              />
            </Grid>
            <Grid item xs={6} sm={3} md={2}>
              <DenseSelect
                fullWidth
                size="small"
                displayEmpty
                value={filter.category}
                onChange={(e) =>
                  setFilter((prev) => ({ ...prev, category: String(e.target.value), page: 1 }))
                }
              >
                <MenuItem value="">{t("dashboard:audit.allCategories")}</MenuItem>
                {AUDIT_CATEGORIES.map((c) => (
                  <MenuItem key={c} value={c}>
                    {c}
                  </MenuItem>
                ))}
              </DenseSelect>
            </Grid>
            <Grid item xs={6} sm={3} md={2}>
              <DenseSelect
                fullWidth
                size="small"
                displayEmpty
                value={filter.outcome}
                onChange={(e) =>
                  setFilter((prev) => ({ ...prev, outcome: String(e.target.value), page: 1 }))
                }
              >
                <MenuItem value="">{t("dashboard:audit.allOutcomes")}</MenuItem>
                {AUDIT_OUTCOMES.map((o) => (
                  <MenuItem key={o} value={o}>
                    {o}
                  </MenuItem>
                ))}
              </DenseSelect>
            </Grid>
            <Grid item xs={6} sm={3} md={1.5}>
              <DenseFilledTextField
                fullWidth
                type="date"
                size="small"
                value={filter.from}
                onChange={(e) => {
                  setDatePreset("all");
                  setFilter((prev) => ({ ...prev, from: e.target.value, page: 1 }));
                }}
              />
            </Grid>
            <Grid item xs={6} sm={3} md={1.5}>
              <DenseFilledTextField
                fullWidth
                type="date"
                size="small"
                value={filter.to}
                onChange={(e) => {
                  setDatePreset("all");
                  setFilter((prev) => ({ ...prev, to: e.target.value, page: 1 }));
                }}
              />
            </Grid>
            <Grid item xs={12} md={1.5}>
              <Button
                fullWidth
                type="submit"
                variant="contained"
                startIcon={<Search />}
                sx={{ height: 36, whiteSpace: "nowrap" }}
              >
                {t("dashboard:audit.applyButton")}
              </Button>
            </Grid>
          </Grid>

          <Stack direction="row" spacing={1} sx={{ mt: 1.5 }} alignItems="center" flexWrap="wrap" useFlexGap>
            {(["all", "today", "7d", "30d"] as AuditDatePreset[]).map((preset) => (
              <Chip
                key={preset}
                size="small"
                clickable
                label={t(`dashboard:audit.range_${preset}`)}
                color={datePreset === preset && (preset !== "all" || (!filter.from && !filter.to)) ? "primary" : "default"}
                variant={datePreset === preset && (preset !== "all" || (!filter.from && !filter.to)) ? "filled" : "outlined"}
                onClick={() => applyDatePreset(preset)}
              />
            ))}
            <Box sx={{ flexGrow: 1 }} />
            <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
              {t("dashboard:audit.totalCount", { count: totalItems })}
            </Typography>
          </Stack>
        </Paper>

        <StyledTableContainerPaper>
          {isMobile ? (
            <Stack divider={<Divider />}>
              {loading ? (
                [...Array(5)].map((_, idx) => (
                  <Box key={idx} sx={{ p: 1.5 }}>
                    <Skeleton height={44} />
                  </Box>
                ))
              ) : items.length === 0 ? (
                <Box sx={{ py: 5, px: 2, textAlign: "center" }}>
                  <Nothing primary={t("dashboard:audit.emptyTitle")} secondary={t("dashboard:audit.emptyDesc")} />
                </Box>
              ) : (
                items.map((item) => (
                  <Box
                    key={item.id}
                    onClick={() => setSelected(item)}
                    sx={{ p: 1.5, cursor: "pointer" }}
                  >
                    <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                      <Stack direction="row" spacing={0.75} alignItems="center" sx={{ minWidth: 0 }}>
                        <Chip size="small" variant="outlined" label={item.category} sx={{ flexShrink: 0 }} />
                        <Typography variant="caption" noWrap sx={{ fontFamily: "monospace", minWidth: 0 }}>
                          {item.action}
                        </Typography>
                      </Stack>
                      <Chip
                        size="small"
                        color={getOutcomeColorToken(item.outcome)}
                        label={item.outcome}
                        sx={{ flexShrink: 0 }}
                      />
                    </Stack>
                    <Typography variant="body2" noWrap sx={{ mt: 0.75 }}>
                      {item.target_name || item.target_id || item.target_type || "-"}
                    </Typography>
                    <Stack
                      direction="row"
                      alignItems="center"
                      justifyContent="space-between"
                      spacing={1}
                      sx={{ mt: 0.5 }}
                    >
                      <Typography variant="caption" color="text.secondary" noWrap sx={{ minWidth: 0 }}>
                        {item.actor_email || (item.actor_user_id ? `#${item.actor_user_id}` : "-")}
                      </Typography>
                      <Typography
                        variant="caption"
                        color="text.secondary"
                        sx={{ fontVariantNumeric: "tabular-nums", flexShrink: 0 }}
                      >
                        <TimeBadge datetime={item.created_at} />
                      </Typography>
                    </Stack>
                  </Box>
                ))
              )}
            </Stack>
          ) : (
          <TableContainer>
            <Table size="small">
              <TableHead>
                <TableRow>
                  <TableCell>{t("dashboard:audit.colTime")}</TableCell>
                  <TableCell>{t("dashboard:audit.colActor")}</TableCell>
                  <TableCell>{t("dashboard:audit.colAction")}</TableCell>
                  <TableCell>{t("dashboard:audit.colTarget")}</TableCell>
                  <TableCell>{t("dashboard:audit.colOutcome")}</TableCell>
                  <TableCell>{t("dashboard:audit.colIp")}</TableCell>
                  <TableCell align="right">{t("dashboard:audit.colDetails")}</TableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {loading ? (
                  [...Array(6)].map((_, idx) => (
                    <TableRow key={idx}>
                      <TableCell colSpan={7}>
                        <Skeleton height={28} />
                      </TableCell>
                    </TableRow>
                  ))
                ) : items.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={7} align="center" sx={{ py: 5 }}>
                      <Nothing primary={t("dashboard:audit.emptyTitle")} secondary={t("dashboard:audit.emptyDesc")} />
                    </TableCell>
                  </TableRow>
                ) : (
                  items.map((item) => (
                    <TableRow
                      key={item.id}
                      hover
                      sx={{ cursor: "pointer" }}
                      onClick={() => setSelected(item)}
                    >
                      <TableCell sx={{ fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap" }}>
                        <TimeBadge datetime={item.created_at} />
                      </TableCell>
                      <TableCell>
                        <Typography variant="body2" noWrap sx={{ maxWidth: 200 }}>
                          {item.actor_email || (item.actor_user_id ? `#${item.actor_user_id}` : "-")}
                        </Typography>
                      </TableCell>
                      <TableCell>
                        <Stack direction="row" spacing={0.75} alignItems="center">
                          <Chip size="small" variant="outlined" label={item.category} />
                          <Typography variant="caption" sx={{ fontFamily: "monospace" }}>
                            {item.action}
                          </Typography>
                        </Stack>
                      </TableCell>
                      <TableCell>
                        <Typography variant="body2" noWrap sx={{ maxWidth: 240 }}>
                          {item.target_name || item.target_id || item.target_type || "-"}
                        </Typography>
                      </TableCell>
                      <TableCell>
                        <Chip
                          size="small"
                          color={getOutcomeColorToken(item.outcome)}
                          label={item.outcome}
                        />
                      </TableCell>
                      <TableCell sx={{ fontFamily: "monospace", fontSize: "0.75rem", fontVariantNumeric: "tabular-nums" }}>
                        {item.ip_address || "-"}
                      </TableCell>
                      <TableCell align="right">
                        <Tooltip title={t("dashboard:audit.inspectDetails")}>
                          <IconButton
                            size="small"
                            onClick={(e) => {
                              e.stopPropagation();
                              setSelected(item);
                            }}
                          >
                            <ShieldFilled fontSize="small" />
                          </IconButton>
                        </Tooltip>
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </TableContainer>
          )}
        </StyledTableContainerPaper>

        {totalPages > 1 && (
          <Stack alignItems="center" sx={{ mt: 2 }}>
            <Pagination
              count={totalPages}
              page={filter.page}
              onChange={(_, p) => setFilter((prev) => ({ ...prev, page: p }))}
              size="small"
            />
          </Stack>
        )}

        <Drawer anchor="right" open={!!selected} onClose={() => setSelected(null)}>
          {selected && (
            <Box sx={{ width: { xs: 340, sm: 460 }, p: 3 }}>
              <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ mb: 2 }}>
                <Typography variant="h6">{t("dashboard:audit.drawerTitle")}</Typography>
                <IconButton onClick={() => setSelected(null)} size="small">
                  <Dismiss fontSize="small" />
                </IconButton>
              </Stack>
              <Divider sx={{ mb: 2 }} />
              <Stack spacing={1.5}>
                <Box>
                  <Typography variant="caption" color="text.secondary">
                    {t("dashboard:audit.colAction")}
                  </Typography>
                  <Typography variant="body2" sx={{ fontFamily: "monospace" }}>
                    {selected.category} / {selected.action}
                  </Typography>
                </Box>
                <Box>
                  <Typography variant="caption" color="text.secondary">
                    {t("dashboard:audit.colTime")}
                  </Typography>
                  <Typography variant="body2" sx={{ fontVariantNumeric: "tabular-nums" }}>
                    {new Date(selected.created_at).toLocaleString()}
                  </Typography>
                </Box>
                <Box>
                  <Typography variant="caption" color="text.secondary">
                    {t("dashboard:audit.colActor")}
                  </Typography>
                  <Typography variant="body2">
                    {selected.actor_email || "-"} {selected.actor_user_id ? `(#${selected.actor_user_id})` : ""}
                  </Typography>
                </Box>
                <Box>
                  <Typography variant="caption" color="text.secondary">
                    {t("dashboard:audit.colTarget")}
                  </Typography>
                  <Typography variant="body2">
                    {[selected.target_type, selected.target_name, selected.target_id].filter(Boolean).join(" • ") || "-"}
                  </Typography>
                </Box>
                <Box>
                  <Typography variant="caption" color="text.secondary">
                    {t("dashboard:audit.correlationAndIp")}
                  </Typography>
                  <Typography variant="body2" sx={{ fontFamily: "monospace", wordBreak: "break-all" }}>
                    IP: {selected.ip_address || "-"}
                    {"\n"}CID: {selected.correlation_id || "-"}
                  </Typography>
                </Box>
                {selected.user_agent && (
                  <Box>
                    <Typography variant="caption" color="text.secondary">
                      User-Agent
                    </Typography>
                    <Typography variant="caption" sx={{ display: "block", wordBreak: "break-word" }}>
                      {selected.user_agent}
                    </Typography>
                  </Box>
                )}
                <Divider />
                <Box>
                  <Typography variant="caption" color="text.secondary" sx={{ mb: 0.5, display: "block" }}>
                    {t("dashboard:audit.payloadJson")}
                  </Typography>
                  <DialogContent
                    sx={{
                      p: 1.5,
                      borderRadius: 1,
                      border: (theme) => `1px solid ${theme.palette.divider}`,
                      bgcolor: "action.hover",
                      fontFamily: "monospace",
                      fontSize: "0.75rem",
                      whiteSpace: "pre-wrap",
                      wordBreak: "break-word",
                    }}
                  >
                    {JSON.stringify(selected.details || {}, null, 2)}
                  </DialogContent>
                </Box>
              </Stack>
            </Box>
          )}
        </Drawer>
      </Container>
    </PageContainer>
  );
};

export default AuditLogPage;
