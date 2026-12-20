import {
  CheckCircleOutlineRounded,
  CompareArrowsRounded,
  DownloadRounded,
  ErrorOutlineRounded,
  HealthAndSafetyOutlined,
  ShieldOutlined,
  UploadFileOutlined,
} from "@mui/icons-material";
import { LoadingButton } from "@mui/lab";
import {
  Alert,
  alpha,
  Box,
  Button,
  Chip,
  Container,
  Grid,
  Paper,
  Skeleton,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Typography,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  downloadAdminConfigSnapshot,
  sendDiffConfigSnapshot,
  sendGetSnapshotHealth,
  type SnapshotDiffResponseDTO,
  type SnapshotHealthResponseDTO,
} from "../../../api/extSnapshot.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import PageContainer from "../../Pages/PageContainer.tsx";
import PageHeader from "../../Pages/PageHeader.tsx";
import {
  filterDiffModules,
  formatDiffValue,
  formatSnapshotBytes,
  validateSnapshotJsonInput,
} from "./backupLogic.ts";

const EXPORT_MODULES = [
  "site_settings",
  "storage_policies",
  "groups",
  "smart_views",
  "folder_filing_rules",
  "lifecycle_policies",
  "webhooks",
  "risk_control",
] as const;

const BackupPage: React.FC = () => {
  const { t } = useTranslation(["dashboard", "common"]);
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isDark = theme.palette.mode === "dark";
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const fileInputRef = useRef<HTMLInputElement>(null);

  const [health, setHealth] = useState<SnapshotHealthResponseDTO | null>(null);
  const [loadingHealth, setLoadingHealth] = useState(true);
  const [exporting, setExporting] = useState(false);

  const [dragOver, setDragOver] = useState(false);
  const [diffLoading, setDiffLoading] = useState(false);
  const [diffError, setDiffError] = useState<string | null>(null);
  const [diffFileName, setDiffFileName] = useState<string>("");
  const [diffResult, setDiffResult] = useState<SnapshotDiffResponseDTO | null>(null);
  const [selectedModule, setSelectedModule] = useState<string>("all");
  const [changeFilter, setChangeFilter] = useState<"all" | "added" | "modified" | "removed">("all");

  const loadHealth = useCallback(async () => {
    setLoadingHealth(true);
    try {
      const res = await dispatch(sendGetSnapshotHealth());
      setHealth(res);
    } catch {
      setHealth(null);
    } finally {
      setLoadingHealth(false);
    }
  }, [dispatch]);

  useEffect(() => {
    void loadHealth();
  }, [loadHealth]);

  const handleExportSnapshot = useCallback(async () => {
    if (exporting) return;
    setExporting(true);
    try {
      const filename = await downloadAdminConfigSnapshot();
      enqueueSnackbar({
        message: t("dashboard:backup.exportSuccess", {
          defaultValue: "Snapshot downloaded: {{filename}}",
          filename,
        }),
        variant: "success",
      });
    } catch {
      enqueueSnackbar({
        message: t("dashboard:backup.exportFailed", {
          defaultValue: "Failed to export configuration snapshot",
        }),
        variant: "error",
      });
    } finally {
      setExporting(false);
    }
  }, [exporting, t]);

  const processSnapshotFile = useCallback(
    async (file: File) => {
      setDiffError(null);
      setDiffFileName(file.name);
      if (file.size > 5 * 1024 * 1024) {
        setDiffError(t("dashboard:backup.err_too_large", { defaultValue: "Snapshot file exceeds 5 MiB limit." }));
        return;
      }
      setDiffLoading(true);
      try {
        const raw = await file.text();
        const check = validateSnapshotJsonInput(raw, file.size);
        if (!check.ok) {
          setDiffResult(null);
          setDiffError(
            t(`dashboard:backup.err_${check.error}`, {
              defaultValue: `Invalid snapshot file (${check.error}).`,
            }),
          );
          return;
        }
        const res = await dispatch(sendDiffConfigSnapshot(raw));
        setDiffResult(res);
        setSelectedModule("all");
        setChangeFilter("all");
      } catch {
        setDiffResult(null);
        setDiffError(
          t("dashboard:backup.diffRequestFailed", {
            defaultValue: "Unable to compare snapshot against current configuration.",
          }),
        );
      } finally {
        setDiffLoading(false);
      }
    },
    [dispatch, t],
  );

  const handleDrop = useCallback(
    (e: React.DragEvent<HTMLDivElement>) => {
      e.preventDefault();
      setDragOver(false);
      const file = e.dataTransfer.files?.[0];
      if (file) {
        void processSnapshotFile(file);
      }
    },
    [processSnapshotFile],
  );

  const visibleModules = useMemo(
    () => (diffResult ? filterDiffModules(diffResult.modules, selectedModule, changeFilter) : []),
    [changeFilter, diffResult, selectedModule],
  );

  const moduleLabel = useCallback(
    (mod: string) =>
      t(`dashboard:backup.mod_${mod}`, {
        defaultValue: mod.replace(/_/g, " "),
      }),
    [t],
  );

  const changeColor = (change: "added" | "modified" | "removed") => {
    if (change === "added") return isDark ? "#8FCBAE" : "#355848";
    if (change === "modified") return isDark ? "#E6B464" : "#B3741A";
    return isDark ? "#E09090" : "#A64B4B";
  };

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <PageHeader
          title={t("dashboard:backup.title", { defaultValue: "Config Snapshot & Health" })}
          loading={loadingHealth}
          onRefresh={() => void loadHealth()}
        />

        <Typography variant="body2" color="text.secondary" sx={{ mt: -2.5, mb: 3, maxWidth: 740 }}>
          {t("dashboard:backup.subtitle", {
            defaultValue:
              "Inspect database health, download secret-redacted configuration snapshots, and run read-only diffs before upgrades or migrations. Passwords, sessions, PATs, and zero-knowledge vaults are strictly excluded.",
          })}
        </Typography>

        <Stack spacing={3}>
          {/* 1. Database & System Health Card */}
          <Paper
            elevation={0}
            sx={{
              p: { xs: 2, sm: 2.5 },
              borderRadius: 2.5,
              border: `1px solid ${tokens.border}`,
              bgcolor: tokens.surface,
            }}
          >
            <Stack
              direction={{ xs: "column", sm: "row" }}
              spacing={1.5}
              alignItems={{ xs: "flex-start", sm: "center" }}
              justifyContent="space-between"
              sx={{ mb: 2 }}
            >
              <Stack direction="row" spacing={1} alignItems="center" sx={{ flexWrap: "wrap", rowGap: 0.75 }}>
                <HealthAndSafetyOutlined fontSize="small" sx={{ color: tokens.primary }} />
                <Typography variant="h6" fontWeight={600}>
                  {t("dashboard:backup.healthTitle", { defaultValue: "Database & System Health" })}
                </Typography>
                {health && (
                  <Chip
                    size="small"
                    icon={
                      health.status === "ok" ? (
                        <CheckCircleOutlineRounded sx={{ fontSize: 15 }} />
                      ) : (
                        <ErrorOutlineRounded sx={{ fontSize: 15 }} />
                      )
                    }
                    color={health.status === "ok" ? "success" : "warning"}
                    label={
                      health.status === "ok"
                        ? t("dashboard:backup.statusOk", { defaultValue: "Healthy" })
                        : t("dashboard:backup.statusDegraded", { defaultValue: "Needs Attention" })
                    }
                  />
                )}
              </Stack>

              {health && (
                <Stack direction="row" spacing={1} alignItems="center" sx={{ flexWrap: "wrap", rowGap: 0.75 }}>
                  <Chip
                    size="small"
                    variant="outlined"
                    label={`${t("dashboard:backup.dialectLabel", { defaultValue: "Dialect" })}: ${health.dialect.toUpperCase()}`}
                    sx={{ fontFamily: "monospace", fontWeight: 600 }}
                  />
                  <Chip
                    size="small"
                    variant="outlined"
                    color={health.schema_up_to_date ? "success" : "warning"}
                    label={`Schema: ${health.schema_version || "unknown"}`}
                    sx={{ fontFamily: "monospace", fontWeight: 600 }}
                  />
                </Stack>
              )}
            </Stack>

            {loadingHealth && !health ? (
              <Grid container spacing={1.5}>
                {Array.from({ length: 6 }).map((_, idx) => (
                  <Grid item xs={6} sm={4} md={2} key={idx}>
                    <Skeleton variant="rounded" height={68} />
                  </Grid>
                ))}
              </Grid>
            ) : !health ? (
              <Alert severity="error">
                {t("dashboard:backup.healthLoadError", { defaultValue: "Failed to load health report." })}
              </Alert>
            ) : (
              <Stack spacing={2.5}>
                <Grid container spacing={1.5}>
                  <Grid item xs={12} sm={4}>
                    <Box
                      sx={{
                        p: 1.5,
                        borderRadius: 2,
                        border: `1px solid ${tokens.border}`,
                        bgcolor: tokens.surfaceSubtle,
                      }}
                    >
                      <Typography variant="caption" color="text.secondary">
                        {t("dashboard:backup.integrityLabel", { defaultValue: "Integrity / Probe" })}
                      </Typography>
                      <Typography
                        variant="body2"
                        fontWeight={600}
                        sx={{
                          mt: 0.25,
                          color: health.integrity_ok ? theme.palette.success.main : theme.palette.warning.main,
                          fontFamily: "monospace",
                        }}
                      >
                        {health.integrity_check || "—"}
                      </Typography>
                    </Box>
                  </Grid>
                  <Grid item xs={6} sm={4}>
                    <Box
                      sx={{
                        p: 1.5,
                        borderRadius: 2,
                        border: `1px solid ${tokens.border}`,
                        bgcolor: tokens.surfaceSubtle,
                      }}
                    >
                      <Typography variant="caption" color="text.secondary">
                        {t("dashboard:backup.dbVersionLabel", { defaultValue: "Engine Version" })}
                      </Typography>
                      <Typography variant="body2" fontWeight={600} sx={{ mt: 0.25, fontFamily: "monospace" }} noWrap>
                        {health.db_version || "—"}
                      </Typography>
                    </Box>
                  </Grid>
                  <Grid item xs={6} sm={4}>
                    <Box
                      sx={{
                        p: 1.5,
                        borderRadius: 2,
                        border: `1px solid ${tokens.border}`,
                        bgcolor: tokens.surfaceSubtle,
                      }}
                    >
                      <Typography variant="caption" color="text.secondary">
                        {t("dashboard:backup.trackedBytesLabel", { defaultValue: "Tracked Storage" })}
                      </Typography>
                      <Typography
                        variant="body2"
                        fontWeight={600}
                        sx={{ mt: 0.25, fontVariantNumeric: "tabular-nums" }}
                      >
                        {formatSnapshotBytes(health.total_tracked_bytes)}
                      </Typography>
                    </Box>
                  </Grid>
                </Grid>

                {/* Core tables grid */}
                <Box>
                  <Typography variant="overline" sx={{ color: tokens.primary, fontWeight: 700, letterSpacing: "0.08em" }}>
                    {t("dashboard:backup.tableCountsTitle", { defaultValue: "Core Table Counts" })}
                  </Typography>
                  <Grid container spacing={1.25} sx={{ mt: 0.25 }}>
                    {health.tables.map((row) => (
                      <Grid item xs={6} sm={4} md={2} key={row.table}>
                        <Box
                          sx={{
                            px: 1.5,
                            py: 1.15,
                            borderRadius: 2,
                            border: `1px solid ${tokens.border}`,
                          }}
                        >
                          <Typography variant="caption" color="text.secondary" noWrap sx={{ display: "block", fontFamily: "monospace" }}>
                            {row.table}
                          </Typography>
                          <Typography variant="subtitle1" fontWeight={600} sx={{ fontVariantNumeric: "tabular-nums", lineHeight: 1.25 }}>
                            {row.available ? row.count.toLocaleString() : "—"}
                          </Typography>
                        </Box>
                      </Grid>
                    ))}
                  </Grid>
                </Box>

                {/* Storage policy breakdown */}
                {health.storage_policies.length > 0 && (
                  <Box>
                    <Typography variant="overline" sx={{ color: tokens.primary, fontWeight: 700, letterSpacing: "0.08em" }}>
                      {t("dashboard:backup.storagePoliciesTitle", { defaultValue: "Storage Policy Summary" })}
                    </Typography>
                    <TableContainer sx={{ mt: 0.75, overflowX: "auto", border: `1px solid ${tokens.border}`, borderRadius: 2 }}>
                      <Table size="small">
                        <TableHead>
                          <TableRow>
                            <TableCell>{t("dashboard:backup.colPolicyName", { defaultValue: "Policy" })}</TableCell>
                            <TableCell>{t("dashboard:backup.colType", { defaultValue: "Driver" })}</TableCell>
                            <TableCell align="right">{t("dashboard:backup.colEntities", { defaultValue: "Entities" })}</TableCell>
                            <TableCell align="right">{t("dashboard:backup.colUsed", { defaultValue: "Tracked Size" })}</TableCell>
                          </TableRow>
                        </TableHead>
                        <TableBody>
                          {health.storage_policies.map((p) => (
                            <TableRow key={p.id} hover>
                              <TableCell sx={{ fontWeight: 500 }}>{p.name}</TableCell>
                              <TableCell sx={{ fontFamily: "monospace" }}>{p.type}</TableCell>
                              <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                                {p.entity_count.toLocaleString()}
                              </TableCell>
                              <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                                {formatSnapshotBytes(p.total_bytes)}
                              </TableCell>
                            </TableRow>
                          ))}
                        </TableBody>
                      </Table>
                    </TableContainer>
                  </Box>
                )}

                <Typography variant="caption" color="text.secondary" sx={{ fontFamily: "monospace" }}>
                  App {health.app_version} · {health.go_version} · {new Date(health.checked_at).toLocaleString()}
                </Typography>
              </Stack>
            )}
          </Paper>

          {/* 2. Snapshot Export Card */}
          <Paper
            elevation={0}
            sx={{
              p: { xs: 2, sm: 2.5 },
              borderRadius: 2.5,
              border: `1px solid ${tokens.border}`,
              bgcolor: tokens.surface,
            }}
          >
            <Stack
              direction={{ xs: "column", md: "row" }}
              spacing={2}
              alignItems={{ xs: "flex-start", md: "center" }}
              justifyContent="space-between"
            >
              <Box sx={{ flex: 1, minWidth: 0 }}>
                <Stack direction="row" spacing={1} alignItems="center" sx={{ mb: 0.75 }}>
                  <ShieldOutlined fontSize="small" sx={{ color: tokens.primary }} />
                  <Typography variant="h6" fontWeight={600}>
                    {t("dashboard:backup.exportTitle", { defaultValue: "Configuration Snapshot Export" })}
                  </Typography>
                </Stack>
                <Typography variant="body2" color="text.secondary" sx={{ mb: 1.5 }}>
                  {t("dashboard:backup.exportDesc", {
                    defaultValue:
                      "Downloads a structured JSON snapshot (format v1) with sensitive secrets automatically redacted and an audit log entry recorded.",
                  })}
                </Typography>
                <Stack direction="row" spacing={0.75} sx={{ flexWrap: "wrap", rowGap: 0.75 }}>
                  {EXPORT_MODULES.map((m) => (
                    <Chip key={m} size="small" variant="outlined" label={moduleLabel(m)} />
                  ))}
                </Stack>
              </Box>
              <LoadingButton
                variant="contained"
                disableElevation
                loading={exporting}
                startIcon={<DownloadRounded />}
                onClick={() => void handleExportSnapshot()}
                sx={{ textTransform: "none", flexShrink: 0 }}
              >
                {t("dashboard:backup.downloadBtn", { defaultValue: "Download .json Snapshot" })}
              </LoadingButton>
            </Stack>
            <Alert severity="info" sx={{ mt: 2 }}>
              {t("dashboard:backup.redactionNotice", {
                defaultValue:
                  "Fields containing secret, key, token, password, private, or credential are replaced with redacted: true. User password hashes, active sessions, PATs, and zero-knowledge vaults are never queried or exported.",
              })}
            </Alert>
          </Paper>

          {/* 3. Read-Only Diff Card */}
          <Paper
            id="snapshot-diff"
            elevation={0}
            sx={{
              p: { xs: 2, sm: 2.5 },
              borderRadius: 2.5,
              border: `1px solid ${tokens.border}`,
              bgcolor: tokens.surface,
              scrollMarginTop: 76,
            }}
          >
            <Stack direction="row" spacing={1} alignItems="center" sx={{ mb: 0.75, flexWrap: "wrap", rowGap: 0.5 }}>
              <CompareArrowsRounded fontSize="small" sx={{ color: tokens.primary }} />
              <Typography variant="h6" fontWeight={600}>
                {t("dashboard:backup.diffTitle", { defaultValue: "Read-Only Snapshot Diff" })}
              </Typography>
              <Chip
                size="small"
                variant="outlined"
                label={t("dashboard:backup.readOnlyBadge", { defaultValue: "Read-only · No Writes" })}
              />
            </Stack>
            <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
              {t("dashboard:backup.diffDesc", {
                defaultValue:
                  "Upload or drop a previously exported snapshot JSON (max 5 MiB) to inspect added, modified, and removed configuration items against the current instance.",
              })}
            </Typography>

            <input
              ref={fileInputRef}
              type="file"
              accept="application/json,.json"
              style={{ display: "none" }}
              onChange={(e) => {
                const file = e.target.files?.[0];
                if (file) {
                  void processSnapshotFile(file);
                }
                e.target.value = "";
              }}
            />

            <Box
              onDragOver={(e) => {
                e.preventDefault();
                setDragOver(true);
              }}
              onDragLeave={() => setDragOver(false)}
              onDrop={handleDrop}
              onClick={() => fileInputRef.current?.click()}
              sx={{
                p: 3,
                textAlign: "center",
                borderRadius: 2,
                cursor: "pointer",
                border: `1.5px dashed ${dragOver ? tokens.primary : tokens.borderStrong}`,
                bgcolor: dragOver ? alpha(tokens.primary, isDark ? 0.14 : 0.06) : tokens.surfaceSubtle,
                transition: "border-color 140ms ease, background-color 140ms ease",
                "&:hover": {
                  borderColor: tokens.primary,
                },
              }}
            >
              <UploadFileOutlined sx={{ fontSize: 28, color: tokens.primary, mb: 0.75 }} />
              <Typography variant="body2" fontWeight={600}>
                {diffLoading
                  ? t("dashboard:backup.comparing", { defaultValue: "Comparing snapshot…" })
                  : diffFileName
                    ? t("dashboard:backup.selectedFile", {
                        defaultValue: "Loaded: {{name}} (click or drop another .json file)",
                        name: diffFileName,
                      })
                    : t("dashboard:backup.dropHint", {
                        defaultValue: "Drop a snapshot .json file here, or click to select",
                      })}
              </Typography>
              <Typography variant="caption" color="text.secondary">
                {t("dashboard:backup.dropSubHint", { defaultValue: "Format v1 · Maximum 5 MiB" })}
              </Typography>
            </Box>

            {diffError && (
              <Alert severity="error" sx={{ mt: 2 }}>
                {diffError}
              </Alert>
            )}

            {diffResult && (
              <Stack spacing={2} sx={{ mt: 2.5 }}>
                {/* Summary KPI chips & filter bar */}
                <Stack direction="row" spacing={1} alignItems="center" sx={{ flexWrap: "wrap", rowGap: 1 }}>
                  <Chip
                    size="small"
                    clickable
                    onClick={() => setChangeFilter("all")}
                    variant={changeFilter === "all" ? "filled" : "outlined"}
                    label={`${t("dashboard:backup.filterAll", { defaultValue: "All" })} (${
                      diffResult.summary.added + diffResult.summary.modified + diffResult.summary.removed
                    })`}
                    sx={{ fontVariantNumeric: "tabular-nums" }}
                  />
                  <Chip
                    size="small"
                    clickable
                    onClick={() => setChangeFilter("added")}
                    variant={changeFilter === "added" ? "filled" : "outlined"}
                    color={changeFilter === "added" ? "success" : "default"}
                    label={`${t("dashboard:backup.added", { defaultValue: "Added" })}: ${diffResult.summary.added}`}
                    sx={{ fontVariantNumeric: "tabular-nums" }}
                  />
                  <Chip
                    size="small"
                    clickable
                    onClick={() => setChangeFilter("modified")}
                    variant={changeFilter === "modified" ? "filled" : "outlined"}
                    color={changeFilter === "modified" ? "warning" : "default"}
                    label={`${t("dashboard:backup.modified", { defaultValue: "Modified" })}: ${diffResult.summary.modified}`}
                    sx={{ fontVariantNumeric: "tabular-nums" }}
                  />
                  <Chip
                    size="small"
                    clickable
                    onClick={() => setChangeFilter("removed")}
                    variant={changeFilter === "removed" ? "filled" : "outlined"}
                    color={changeFilter === "removed" ? "error" : "default"}
                    label={`${t("dashboard:backup.removed", { defaultValue: "Removed" })}: ${diffResult.summary.removed}`}
                    sx={{ fontVariantNumeric: "tabular-nums" }}
                  />
                  <Box sx={{ display: { xs: "none", sm: "block" }, width: "1px", height: 18, bgcolor: tokens.borderStrong, mx: 0.25 }} />
                  <Chip
                    size="small"
                    variant="outlined"
                    label={`${t("dashboard:backup.unchanged", { defaultValue: "Unchanged" })}: ${diffResult.summary.unchanged}`}
                    sx={{ fontVariantNumeric: "tabular-nums" }}
                  />
                </Stack>

                <Stack direction="row" spacing={0.75} sx={{ flexWrap: "wrap", rowGap: 0.75 }}>
                  <Chip
                    size="small"
                    clickable
                    label={t("dashboard:backup.allModules", { defaultValue: "All Modules" })}
                    variant={selectedModule === "all" ? "filled" : "outlined"}
                    color={selectedModule === "all" ? "primary" : "default"}
                    onClick={() => setSelectedModule("all")}
                  />
                  {diffResult.modules
                    .filter((m) => m.added + m.modified + m.removed > 0)
                    .map((m) => (
                      <Chip
                        key={m.module}
                        size="small"
                        clickable
                        variant={selectedModule === m.module ? "filled" : "outlined"}
                        color={selectedModule === m.module ? "primary" : "default"}
                        label={`${moduleLabel(m.module)} (${m.added + m.modified + m.removed})`}
                        onClick={() => setSelectedModule(m.module)}
                        sx={{ fontVariantNumeric: "tabular-nums" }}
                      />
                    ))}
                </Stack>

                {visibleModules.length === 0 ? (
                  <Alert severity="success">
                    {t("dashboard:backup.noDiff", {
                      defaultValue: "No configuration differences match the current filter.",
                    })}
                  </Alert>
                ) : (
                  <Stack spacing={2}>
                    {visibleModules.map((mod) => (
                      <Box
                        key={mod.module}
                        sx={{
                          border: `1px solid ${tokens.border}`,
                          borderRadius: 2,
                          overflow: "hidden",
                        }}
                      >
                        <Box
                          sx={{
                            px: 2,
                            py: 1,
                            bgcolor: tokens.surfaceSubtle,
                            borderBottom: `1px solid ${tokens.border}`,
                          }}
                        >
                          <Typography variant="subtitle2" fontWeight={600}>
                            {moduleLabel(mod.module)}
                          </Typography>
                        </Box>
                        {mod.items.map((item, idx) => {
                          const accent = changeColor(item.change);
                          return (
                            <Box
                              key={`${mod.module}-${item.key}`}
                              sx={{
                                px: 2,
                                py: 1.25,
                                borderTop: idx > 0 ? `1px solid ${tokens.border}` : "none",
                              }}
                            >
                              <Stack
                                direction="row"
                                spacing={1}
                                alignItems="center"
                                sx={{ mb: item.fields && item.fields.length > 0 ? 0.75 : 0, flexWrap: "wrap" }}
                              >
                                <Chip
                                  size="small"
                                  label={item.change.toUpperCase()}
                                  sx={{
                                    height: 20,
                                    fontSize: "0.66rem",
                                    fontWeight: 700,
                                    bgcolor: alpha(accent, 0.14),
                                    color: accent,
                                  }}
                                />
                                <Typography variant="body2" fontWeight={600}>
                                  {item.label || item.key}
                                </Typography>
                                {item.label && item.label !== item.key && (
                                  <Typography variant="caption" color="text.secondary" sx={{ fontFamily: "monospace" }}>
                                    #{item.key}
                                  </Typography>
                                )}
                              </Stack>
                              {item.fields && item.fields.length > 0 && (
                                <Stack spacing={0.5} sx={{ pl: { xs: 0, sm: 1 } }}>
                                  {item.fields.map((fc) => (
                                    <Stack
                                      key={`${item.key}-${fc.field}`}
                                      direction={{ xs: "column", sm: "row" }}
                                      spacing={{ xs: 0.25, sm: 1 }}
                                      alignItems={{ xs: "flex-start", sm: "baseline" }}
                                      sx={{ fontFamily: "monospace", fontSize: "0.75rem" }}
                                    >
                                      <Typography variant="caption" fontWeight={700} sx={{ fontFamily: "monospace", minWidth: 140 }}>
                                        {fc.field}
                                      </Typography>
                                      <Box sx={{ wordBreak: "break-word", color: "text.secondary" }}>
                                        {fc.before !== undefined && (
                                          <Box component="span" sx={{ color: changeColor("removed"), mr: 0.75 }}>
                                            {formatDiffValue(fc.before)}
                                          </Box>
                                        )}
                                        {fc.before !== undefined && fc.after !== undefined && (
                                          <Box component="span" sx={{ mr: 0.75 }}>
                                            →
                                          </Box>
                                        )}
                                        {fc.after !== undefined && (
                                          <Box component="span" sx={{ color: changeColor("added") }}>
                                            {formatDiffValue(fc.after)}
                                          </Box>
                                        )}
                                      </Box>
                                    </Stack>
                                  ))}
                                </Stack>
                              )}
                            </Box>
                          );
                        })}
                      </Box>
                    ))}
                  </Stack>
                )}

                <Stack direction="row" justifyContent="space-between" sx={{ flexWrap: "wrap", gap: 1 }}>
                  <Typography variant="caption" color="text.secondary" sx={{ fontFamily: "monospace" }}>
                    Baseline: {diffResult.baseline_exported_at || "—"} ({diffResult.baseline_schema_version}) → Current:{" "}
                    {diffResult.current_schema_version}
                  </Typography>
                  <Button
                    size="small"
                    onClick={() => {
                      setDiffResult(null);
                      setDiffFileName("");
                      setDiffError(null);
                    }}
                    sx={{ textTransform: "none" }}
                  >
                    {t("dashboard:backup.clearDiff", { defaultValue: "Clear Comparison" })}
                  </Button>
                </Stack>
              </Stack>
            )}
          </Paper>
        </Stack>
      </Container>
    </PageContainer>
  );
};

export default BackupPage;
