import { LoadingButton } from "@mui/lab";
import {
  Alert,
  Box,
  Button,
  Chip,
  Container,
  Divider,
  FormControlLabel,
  Grid,
  MenuItem,
  Pagination,
  Paper,
  Skeleton,
  Stack,
  Switch,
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
import dayjs from "dayjs";
import { useSnackbar } from "notistack";
import { FormEvent, useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate, useSearchParams } from "react-router-dom";
import { AuditLogDTO } from "../../../api/extAdminOps.ts";
import {
  HotlinkDecision,
  RiskControlBulkAction,
  RiskControlConfig,
  sendAdminGetRiskControl,
  sendAdminListSessions,
  sendAdminRevokeSession,
  sendAdminRevokeUserSessions,
  sendAdminTestRiskControl,
  sendAdminUpdateRiskControl,
  SessionDTO,
} from "../../../api/extSecurity.ts";
import { closeMusicPlayer } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { confirmOperation } from "../../../redux/thunks/dialog.ts";
import SessionManager from "../../../session";
import { getPageNestTokens, PAGENEST_MONO_FONT_FAMILY } from "../../../theme/pagenestTheme.ts";
import Nothing from "../../Common/Nothing.tsx";
import ResponsiveTabs, { Tab } from "../../Common/ResponsiveTabs.tsx";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import {
  DenseFilledTextField,
  DenseSelect,
  SecondaryButton,
  StyledTableContainerPaper,
} from "../../Common/StyledComponents.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import LockClosed from "../../Icons/LockClosed.tsx";
import PhoneLaptopOutlined from "../../Icons/PhoneLaptopOutlined.tsx";
import Save from "../../Icons/Save.tsx";
import Search from "../../Icons/Search.tsx";
import ShieldFilled from "../../Icons/ShieldFilled.tsx";
import PageContainer from "../../Pages/PageContainer.tsx";
import PageHeader from "../../Pages/PageHeader.tsx";
import {
  AdminSessionFilterDraft,
  DEFAULT_RISK_CONTROL_CONFIG,
  formatRuleLines,
  getLoginMethodBadge,
  isSessionRevoked,
  parseDomainLines,
  parsePatternLines,
  sanitizeAdminSessionParams,
  validateRiskControlConfig,
} from "./securityRiskLogic.ts";

type SecurityTab = "sessions" | "risk";

const PAGE_SIZE = 20;

const SecurityAdminPage = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const dispatch = useAppDispatch();
  const navigate = useNavigate();
  const { enqueueSnackbar } = useSnackbar();
  const [searchParams, setSearchParams] = useSearchParams();

  const initialTab: SecurityTab = searchParams.get("tab") === "risk" ? "risk" : "sessions";
  const [activeTab, setActiveTab] = useState<SecurityTab>(initialTab);

  // Tab 1: Active Sessions State
  const [filter, setFilter] = useState<AdminSessionFilterDraft>({
    q: "",
    user_id: "",
    ip: "",
    include_revoked: false,
    page: 1,
    page_size: PAGE_SIZE,
  });
  const [sessions, setSessions] = useState<SessionDTO[]>([]);
  const [totalSessions, setTotalSessions] = useState(0);
  const [sessionsLoading, setSessionsLoading] = useState(true);
  const [sessionBusyKey, setSessionBusyKey] = useState<string | null>(null);

  // Tab 2: Risk Control State
  const [riskLoading, setRiskLoading] = useState(true);
  const [savingRisk, setSavingRisk] = useState(false);
  const [riskConfig, setRiskConfig] = useState<RiskControlConfig>(DEFAULT_RISK_CONTROL_CONFIG);
  const [allowlistText, setAllowlistText] = useState("");
  const [denylistText, setDenylistText] = useState("");
  const [uaDenylistText, setUaDenylistText] = useState("");
  const [recentEvents, setRecentEvents] = useState<AuditLogDTO[]>([]);
  const [validationField, setValidationField] = useState<string | null>(null);

  // Dry-run tester state
  const [testReferer, setTestReferer] = useState("https://example.org/embed");
  const [testUA, setTestUA] = useState("Mozilla/5.0");
  const [testSiteHost, setTestSiteHost] = useState(() =>
    typeof window !== "undefined" ? window.location.host : "",
  );
  const [testingRule, setTestingRule] = useState(false);
  const [testResult, setTestResult] = useState<HotlinkDecision | null>(null);

  const loadSessions = useCallback(
    async (target = filter) => {
      setSessionsLoading(true);
      try {
        const res = await dispatch(sendAdminListSessions(sanitizeAdminSessionParams(target)));
        setSessions(res.items ?? []);
        setTotalSessions(res.pagination?.total_items ?? (res.items?.length || 0));
      } finally {
        setSessionsLoading(false);
      }
    },
    [dispatch, filter],
  );

  const loadRiskControl = useCallback(async () => {
    setRiskLoading(true);
    try {
      const res = await dispatch(sendAdminGetRiskControl());
      const cfg = res.config ?? DEFAULT_RISK_CONTROL_CONFIG;
      setRiskConfig(cfg);
      setAllowlistText(formatRuleLines(cfg.referer_allowlist));
      setDenylistText(formatRuleLines(cfg.referer_denylist));
      setUaDenylistText(formatRuleLines(cfg.ua_denylist));
      setRecentEvents(res.recent_events ?? []);
    } finally {
      setRiskLoading(false);
    }
  }, [dispatch]);

  useEffect(() => {
    void loadSessions(filter);
  }, [filter.page, filter.include_revoked]);

  useEffect(() => {
    void loadRiskControl();
  }, [loadRiskControl]);

  const handleTabChange = (_event: React.SyntheticEvent, next: SecurityTab) => {
    setActiveTab(next);
    const params = new URLSearchParams(searchParams);
    params.set("tab", next);
    setSearchParams(params, { replace: true });
  };

  const handleFilterSubmit = (e: FormEvent) => {
    e.preventDefault();
    const next = { ...filter, page: 1 };
    setFilter(next);
    void loadSessions(next);
  };

  const handleFilterReset = () => {
    const reset: AdminSessionFilterDraft = {
      q: "",
      user_id: "",
      ip: "",
      include_revoked: false,
      page: 1,
      page_size: PAGE_SIZE,
    };
    setFilter(reset);
    void loadSessions(reset);
  };

  const handleRevokeSession = (item: SessionDTO) => {
    const targetName = item.user_email || item.user_nick || `#${item.user_numeric_id ?? ""}`;
    dispatch(
      confirmOperation(
        t("dashboard:security.confirmRevokeSession", {
          user: targetName,
          device: item.device_label || item.ip || "-",
        }),
      ),
    ).then(async () => {
      setSessionBusyKey(`one:${item.id}`);
      try {
        const res = await dispatch(sendAdminRevokeSession(item.id));
        if (res.is_current) {
          dispatch(closeMusicPlayer());
          SessionManager.signOutCurrent();
          navigate("/session");
          return;
        }
        enqueueSnackbar({
          message: t("dashboard:security.sessionRevoked"),
          variant: "success",
          action: DefaultCloseAction,
        });
        await loadSessions(filter);
      } finally {
        setSessionBusyKey(null);
      }
    });
  };

  const handleRevokeUserAll = (item: SessionDTO) => {
    const uid = item.user_id || String(item.user_numeric_id || "");
    if (!uid) return;
    const targetName = item.user_email || item.user_nick || uid;
    dispatch(confirmOperation(t("dashboard:security.confirmRevokeUser", { user: targetName }))).then(
      async () => {
        setSessionBusyKey(`user:${uid}`);
        try {
          const res = await dispatch(sendAdminRevokeUserSessions(uid));
          enqueueSnackbar({
            message: t("dashboard:security.userSessionsRevoked", { count: res.revoked_count }),
            variant: "success",
            action: DefaultCloseAction,
          });
          await loadSessions(filter);
        } finally {
          setSessionBusyKey(null);
        }
      },
    );
  };

  const buildDraftConfig = (): RiskControlConfig => ({
    ...riskConfig,
    referer_allowlist: parseDomainLines(allowlistText),
    referer_denylist: parseDomainLines(denylistText),
    ua_denylist: parsePatternLines(uaDenylistText),
  });

  const handleSaveRiskConfig = async () => {
    const draft = buildDraftConfig();
    const validation = validateRiskControlConfig(draft);
    if (!validation.ok) {
      setValidationField(validation.field);
      enqueueSnackbar({
        message: t(`dashboard:security.err_${validation.field}`),
        variant: "warning",
        action: DefaultCloseAction,
      });
      return;
    }
    setValidationField(null);
    setSavingRisk(true);
    try {
      const saved = await dispatch(sendAdminUpdateRiskControl(draft));
      setRiskConfig(saved);
      setAllowlistText(formatRuleLines(saved.referer_allowlist));
      setDenylistText(formatRuleLines(saved.referer_denylist));
      setUaDenylistText(formatRuleLines(saved.ua_denylist));
      enqueueSnackbar({
        message: t("dashboard:security.riskSaved"),
        variant: "success",
        action: DefaultCloseAction,
      });
    } finally {
      setSavingRisk(false);
    }
  };

  const handleRunDryTest = async () => {
    const draft = buildDraftConfig();
    setTestingRule(true);
    try {
      const decision = await dispatch(
        sendAdminTestRiskControl({
          referer: testReferer,
          user_agent: testUA,
          site_host: testSiteHost.trim() || undefined,
          config: draft,
        }),
      );
      setTestResult(decision);
    } finally {
      setTestingRule(false);
    }
  };

  const tabs: Tab<SecurityTab>[] = useMemo(
    () => [
      {
        value: "sessions",
        label: t("dashboard:security.tabSessions"),
        icon: <PhoneLaptopOutlined fontSize="small" />,
      },
      {
        value: "risk",
        label: t("dashboard:security.tabRiskControl"),
        icon: <ShieldFilled fontSize="small" />,
      },
    ],
    [t],
  );

  const totalPages = Math.max(1, Math.ceil(totalSessions / PAGE_SIZE));

  return (
    <PageContainer>
      <Container maxWidth="lg">
        <PageHeader
          title={t("dashboard:security.title")}
          secondaryAction={
            <SecondaryButton
              size="small"
              variant="outlined"
              startIcon={<ShieldFilled fontSize="small" />}
              onClick={() => navigate("/admin/audit")}
            >
              {t("dashboard:security.openAuditLog")}
            </SecondaryButton>
          }
        />

        <Typography variant="body2" color="text.secondary" sx={{ mt: -2.5, mb: 2 }}>
          {t("dashboard:security.subtitle")}
        </Typography>

        <Box sx={{ borderBottom: `1px solid ${tokens.border}`, mb: 2.5 }}>
          <ResponsiveTabs tabs={tabs} value={activeTab} onChange={handleTabChange} />
        </Box>

        {activeTab === "sessions" ? (
          <Box>
            <Paper
              variant="outlined"
              component="form"
              onSubmit={handleFilterSubmit}
              sx={{
                p: 2,
                mb: 2.5,
                boxShadow: "none",
                borderColor: tokens.border,
                backgroundColor: tokens.surface,
              }}
            >
              <Grid container spacing={1.5} alignItems="center">
                <Grid item xs={12} sm={6} md={3.5}>
                  <DenseFilledTextField
                    fullWidth
                    size="small"
                    placeholder={t("dashboard:security.searchPlaceholder")}
                    value={filter.q}
                    onChange={(e) => setFilter((prev) => ({ ...prev, q: e.target.value }))}
                  />
                </Grid>
                <Grid item xs={6} sm={3} md={2}>
                  <DenseFilledTextField
                    fullWidth
                    size="small"
                    placeholder={t("dashboard:security.userIdPlaceholder")}
                    value={filter.user_id}
                    onChange={(e) => setFilter((prev) => ({ ...prev, user_id: e.target.value }))}
                  />
                </Grid>
                <Grid item xs={6} sm={3} md={2}>
                  <DenseFilledTextField
                    fullWidth
                    size="small"
                    placeholder={t("dashboard:security.ipPlaceholder")}
                    value={filter.ip}
                    onChange={(e) => setFilter((prev) => ({ ...prev, ip: e.target.value }))}
                  />
                </Grid>
                <Grid item xs={12} sm={6} md={2.5}>
                  <FormControlLabel
                    control={
                      <Switch
                        size="small"
                        checked={filter.include_revoked}
                        onChange={(e) =>
                          setFilter((prev) => ({ ...prev, include_revoked: e.target.checked, page: 1 }))
                        }
                      />
                    }
                    label={
                      <Typography variant="body2" noWrap>
                        {t("dashboard:security.includeRevoked")}
                      </Typography>
                    }
                  />
                </Grid>
                <Grid item xs={12} sm={6} md={2}>
                  <Stack direction="row" spacing={1}>
                    <Button
                      fullWidth
                      type="submit"
                      variant="contained"
                      startIcon={<Search />}
                      sx={{ height: 36, whiteSpace: "nowrap" }}
                    >
                      {t("dashboard:security.filterApply")}
                    </Button>
                    <SecondaryButton
                      size="small"
                      variant="outlined"
                      onClick={handleFilterReset}
                      sx={{ height: 36, minWidth: 64, whiteSpace: "nowrap" }}
                    >
                      {t("dashboard:security.filterReset")}
                    </SecondaryButton>
                  </Stack>
                </Grid>
              </Grid>
            </Paper>

            <StyledTableContainerPaper>
              {isMobile ? (
                <Stack divider={<Divider />}>
                  {sessionsLoading ? (
                    [0, 1, 2, 3].map((idx) => (
                      <Box key={idx} sx={{ p: 1.5 }}>
                        <Skeleton height={58} />
                      </Box>
                    ))
                  ) : sessions.length === 0 ? (
                    <Box sx={{ py: 5, px: 2, textAlign: "center" }}>
                      <Nothing
                        primary={t("dashboard:security.sessionsEmptyTitle")}
                        secondary={t("dashboard:security.sessionsEmptyDesc")}
                      />
                    </Box>
                  ) : (
                    sessions.map((item) => {
                      const revoked = isSessionRevoked(item);
                      const methodMeta = getLoginMethodBadge(item.login_method);
                      const uid = item.user_id || String(item.user_numeric_id || "");
                      return (
                        <Box key={item.id} sx={{ p: 1.5, opacity: revoked ? 0.65 : 1 }}>
                          <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                            <Box sx={{ minWidth: 0 }}>
                              <Typography variant="body2" fontWeight={600} noWrap>
                                {item.user_nick || item.user_email || `#${item.user_numeric_id ?? ""}`}
                              </Typography>
                              {item.user_email && (
                                <Typography variant="caption" color="text.secondary" noWrap display="block">
                                  {item.user_email}
                                </Typography>
                              )}
                            </Box>
                            <Chip
                              size="small"
                              color={revoked ? "default" : "success"}
                              variant={revoked ? "outlined" : "filled"}
                              label={
                                revoked
                                  ? t("dashboard:security.statusRevoked")
                                  : t("dashboard:security.statusActive")
                              }
                            />
                          </Stack>

                          <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap sx={{ mt: 0.75 }}>
                            <Typography variant="caption" sx={{ color: tokens.textPrimary, fontWeight: 500 }}>
                              {item.device_label || t("dashboard:security.unknownDevice")}
                            </Typography>
                            <Chip
                              size="small"
                              variant="outlined"
                              color={methodMeta.color}
                              label={t(`application:setting.sessionMethod_${methodMeta.methodKey}`)}
                              sx={{ height: 20, fontSize: "0.7rem" }}
                            />
                            {item.is_current && (
                              <Chip
                                size="small"
                                label={t("dashboard:security.currentTag")}
                                sx={{
                                  height: 20,
                                  fontSize: "0.7rem",
                                  backgroundColor: tokens.sageSelected,
                                  color: tokens.primary,
                                }}
                              />
                            )}
                          </Stack>

                          <Stack
                            direction="row"
                            spacing={1.5}
                            justifyContent="space-between"
                            alignItems="center"
                            sx={{ mt: 0.75, fontVariantNumeric: "tabular-nums" }}
                          >
                            <Typography
                              variant="caption"
                              color="text.secondary"
                              sx={{ fontFamily: PAGENEST_MONO_FONT_FAMILY }}
                            >
                              {item.ip || "-"} · <TimeBadge datetime={dayjs.unix(item.last_seen_at)} variant="inherit" />
                            </Typography>
                            {!revoked && (
                              <Stack direction="row" spacing={0.75}>
                                <SecondaryButton
                                  size="small"
                                  variant="outlined"
                                  color="error"
                                  disabled={sessionBusyKey !== null}
                                  onClick={() => handleRevokeSession(item)}
                                  sx={{ minWidth: 0, px: 1 }}
                                >
                                  {t("dashboard:security.revokeOne")}
                                </SecondaryButton>
                                {uid && (
                                  <SecondaryButton
                                    size="small"
                                    variant="outlined"
                                    color="warning"
                                    disabled={sessionBusyKey !== null}
                                    onClick={() => handleRevokeUserAll(item)}
                                    sx={{ minWidth: 0, px: 1 }}
                                  >
                                    {t("dashboard:security.revokeUserAllShort")}
                                  </SecondaryButton>
                                )}
                              </Stack>
                            )}
                          </Stack>
                        </Box>
                      );
                    })
                  )}
                </Stack>
              ) : (
                <TableContainer>
                  <Table size="small" sx={{ "& th, & td": { px: 1.25 } }}>
                    <TableHead>
                      <TableRow>
                        <TableCell sx={{ whiteSpace: "nowrap" }}>{t("dashboard:security.colUser")}</TableCell>
                        <TableCell sx={{ whiteSpace: "nowrap" }}>{t("dashboard:security.colDevice")}</TableCell>
                        <TableCell sx={{ whiteSpace: "nowrap" }}>{t("dashboard:security.colMethod")}</TableCell>
                        <TableCell sx={{ whiteSpace: "nowrap" }}>{t("dashboard:security.colIp")}</TableCell>
                        <TableCell sx={{ whiteSpace: "nowrap" }}>{t("dashboard:security.colLastSeen")}</TableCell>
                        <TableCell sx={{ whiteSpace: "nowrap" }}>{t("dashboard:security.colStatus")}</TableCell>
                        <TableCell align="right" sx={{ whiteSpace: "nowrap" }}>
                          {t("dashboard:security.colActions")}
                        </TableCell>
                      </TableRow>
                    </TableHead>
                    <TableBody>
                      {sessionsLoading ? (
                        [0, 1, 2, 3, 4].map((idx) => (
                          <TableRow key={idx}>
                            <TableCell colSpan={7}>
                              <Skeleton height={34} />
                            </TableCell>
                          </TableRow>
                        ))
                      ) : sessions.length === 0 ? (
                        <TableRow>
                          <TableCell colSpan={7} align="center" sx={{ py: 5 }}>
                            <Nothing
                              primary={t("dashboard:security.sessionsEmptyTitle")}
                              secondary={t("dashboard:security.sessionsEmptyDesc")}
                            />
                          </TableCell>
                        </TableRow>
                      ) : (
                        sessions.map((item) => {
                          const revoked = isSessionRevoked(item);
                          const methodMeta = getLoginMethodBadge(item.login_method);
                          const uid = item.user_id || String(item.user_numeric_id || "");
                          return (
                            <TableRow key={item.id} hover sx={{ opacity: revoked ? 0.6 : 1 }}>
                              <TableCell>
                                <Typography variant="body2" fontWeight={500} noWrap sx={{ maxWidth: 155 }}>
                                  {item.user_nick || `#${item.user_numeric_id ?? ""}`}
                                </Typography>
                                {item.user_email && (
                                  <Tooltip title={item.user_email}>
                                    <Typography
                                      variant="caption"
                                      color="text.secondary"
                                      noWrap
                                      display="block"
                                      sx={{ maxWidth: 155 }}
                                    >
                                      {item.user_email}
                                    </Typography>
                                  </Tooltip>
                                )}
                              </TableCell>
                              <TableCell>
                                <Tooltip title={item.user_agent || ""}>
                                  <Stack direction="row" spacing={0.5} alignItems="center">
                                    <Typography variant="body2" noWrap sx={{ maxWidth: 160 }}>
                                      {item.device_label || t("dashboard:security.unknownDevice")}
                                    </Typography>
                                    {item.is_current && (
                                      <Chip
                                        size="small"
                                        label={t("dashboard:security.currentTag")}
                                        sx={{
                                          height: 20,
                                          fontSize: "0.7rem",
                                          fontWeight: 600,
                                          backgroundColor: tokens.sageSelected,
                                          color: tokens.primary,
                                        }}
                                      />
                                    )}
                                  </Stack>
                                </Tooltip>
                              </TableCell>
                              <TableCell>
                                <Chip
                                  size="small"
                                  variant="outlined"
                                  color={methodMeta.color}
                                  label={t(`application:setting.sessionMethod_${methodMeta.methodKey}`)}
                                  sx={{ height: 22 }}
                                />
                              </TableCell>
                              <TableCell sx={{ fontFamily: PAGENEST_MONO_FONT_FAMILY, fontSize: "0.8rem" }}>
                                {item.ip || "-"}
                              </TableCell>
                              <TableCell sx={{ fontVariantNumeric: "tabular-nums" }}>
                                <Typography variant="body2">
                                  <TimeBadge datetime={dayjs.unix(item.last_seen_at)} variant="inherit" />
                                </Typography>
                                <Typography variant="caption" color="text.secondary" display="block">
                                  <TimeBadge datetime={dayjs.unix(item.created_at)} variant="inherit" />
                                </Typography>
                              </TableCell>
                              <TableCell>
                                <Chip
                                  size="small"
                                  color={revoked ? "default" : "success"}
                                  variant={revoked ? "outlined" : "filled"}
                                  label={
                                    revoked
                                      ? t("dashboard:security.statusRevoked")
                                      : t("dashboard:security.statusActive")
                                  }
                                />
                              </TableCell>
                              <TableCell align="right">
                                {!revoked ? (
                                  <Stack direction="row" spacing={0.5} justifyContent="flex-end" flexWrap="nowrap">
                                    <SecondaryButton
                                      size="small"
                                      variant="outlined"
                                      color="error"
                                      disabled={sessionBusyKey !== null}
                                      onClick={() => handleRevokeSession(item)}
                                      sx={{ whiteSpace: "nowrap", minWidth: 0, px: 1 }}
                                    >
                                      {t("dashboard:security.revokeOne")}
                                    </SecondaryButton>
                                    {uid && (
                                      <SecondaryButton
                                        size="small"
                                        variant="outlined"
                                        color="warning"
                                        disabled={sessionBusyKey !== null}
                                        onClick={() => handleRevokeUserAll(item)}
                                        sx={{ whiteSpace: "nowrap", minWidth: 0, px: 1 }}
                                      >
                                        {t("dashboard:security.revokeUserAllShort")}
                                      </SecondaryButton>
                                    )}
                                  </Stack>
                                ) : (
                                  <Typography variant="caption" color="text.secondary">
                                    -
                                  </Typography>
                                )}
                              </TableCell>
                            </TableRow>
                          );
                        })
                      )}
                    </TableBody>
                  </Table>
                </TableContainer>
              )}

              {totalPages > 1 && (
                <Stack
                  direction="row"
                  alignItems="center"
                  justifyContent="space-between"
                  sx={{ px: 2, py: 1.5, borderTop: `1px solid ${tokens.border}` }}
                >
                  <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                    {t("dashboard:security.totalSessions", { count: totalSessions })}
                  </Typography>
                  <Pagination
                    size="small"
                    count={totalPages}
                    page={filter.page}
                    onChange={(_e, nextPage) => setFilter((prev) => ({ ...prev, page: nextPage }))}
                  />
                </Stack>
              )}
            </StyledTableContainerPaper>
          </Box>
        ) : (
          <Grid container spacing={2.5}>
            <Grid item xs={12} lg={7}>
              <Stack spacing={2.5}>
                <Paper
                  variant="outlined"
                  sx={{
                    p: 2.5,
                    boxShadow: "none",
                    borderColor: tokens.border,
                    backgroundColor: tokens.surface,
                  }}
                >
                  <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1.5} sx={{ mb: 1 }}>
                    <Stack direction="row" spacing={1} alignItems="center">
                      <LockClosed fontSize="small" color="primary" />
                      <Typography variant="subtitle1" fontWeight={600}>
                        {t("dashboard:security.hotlinkTitle")}
                      </Typography>
                    </Stack>
                    <Switch
                      checked={riskConfig.hotlink_enabled}
                      disabled={riskLoading}
                      onChange={(e) => setRiskConfig((prev) => ({ ...prev, hotlink_enabled: e.target.checked }))}
                    />
                  </Stack>
                  <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
                    {t("dashboard:security.hotlinkDesc")}
                  </Typography>

                  <Stack spacing={2}>
                    <FormControlLabel
                      control={
                        <Switch
                          size="small"
                          checked={riskConfig.allow_empty_referer}
                          disabled={riskLoading}
                          onChange={(e) =>
                            setRiskConfig((prev) => ({ ...prev, allow_empty_referer: e.target.checked }))
                          }
                        />
                      }
                      label={
                        <Box>
                          <Typography variant="body2" fontWeight={500}>
                            {t("dashboard:security.allowEmptyReferer")}
                          </Typography>
                          <Typography variant="caption" color="text.secondary" display="block">
                            {t("dashboard:security.allowEmptyRefererDesc")}
                          </Typography>
                        </Box>
                      }
                    />

                    <DenseFilledTextField
                      fullWidth
                      multiline
                      minRows={3}
                      label={t("dashboard:security.refererAllowlist")}
                      placeholder={t("dashboard:security.refererAllowlistPlaceholder")}
                      helperText={t("dashboard:security.refererAllowlistHelper")}
                      value={allowlistText}
                      disabled={riskLoading}
                      onChange={(e) => setAllowlistText(e.target.value)}
                      InputProps={{ sx: { fontFamily: PAGENEST_MONO_FONT_FAMILY, fontSize: "0.85rem" } }}
                    />

                    <DenseFilledTextField
                      fullWidth
                      multiline
                      minRows={2}
                      label={t("dashboard:security.refererDenylist")}
                      placeholder={t("dashboard:security.refererDenylistPlaceholder")}
                      helperText={t("dashboard:security.refererDenylistHelper")}
                      value={denylistText}
                      disabled={riskLoading}
                      onChange={(e) => setDenylistText(e.target.value)}
                      InputProps={{ sx: { fontFamily: PAGENEST_MONO_FONT_FAMILY, fontSize: "0.85rem" } }}
                    />

                    <DenseFilledTextField
                      fullWidth
                      multiline
                      minRows={2}
                      label={t("dashboard:security.uaDenylist")}
                      placeholder={t("dashboard:security.uaDenylistPlaceholder")}
                      helperText={t("dashboard:security.uaDenylistHelper")}
                      value={uaDenylistText}
                      disabled={riskLoading}
                      onChange={(e) => setUaDenylistText(e.target.value)}
                      InputProps={{ sx: { fontFamily: PAGENEST_MONO_FONT_FAMILY, fontSize: "0.85rem" } }}
                    />
                  </Stack>
                </Paper>

                <Paper
                  variant="outlined"
                  sx={{
                    p: 2.5,
                    boxShadow: "none",
                    borderColor: tokens.border,
                    backgroundColor: tokens.surface,
                  }}
                >
                  <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1.5} sx={{ mb: 1 }}>
                    <Stack direction="row" spacing={1} alignItems="center">
                      <ShieldFilled fontSize="small" color="primary" />
                      <Typography variant="subtitle1" fontWeight={600}>
                        {t("dashboard:security.bulkTitle")}
                      </Typography>
                    </Stack>
                    <Switch
                      checked={riskConfig.bulk_download_enabled}
                      disabled={riskLoading}
                      onChange={(e) =>
                        setRiskConfig((prev) => ({ ...prev, bulk_download_enabled: e.target.checked }))
                      }
                    />
                  </Stack>
                  <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
                    {t("dashboard:security.bulkDesc")}
                  </Typography>

                  <Grid container spacing={1.5}>
                    <Grid item xs={12} sm={6}>
                      <DenseFilledTextField
                        fullWidth
                        type="number"
                        label={t("dashboard:security.bulkWindowSeconds")}
                        error={validationField === "bulk_window_seconds"}
                        value={riskConfig.bulk_window_seconds}
                        disabled={riskLoading}
                        onChange={(e) =>
                          setRiskConfig((prev) => ({ ...prev, bulk_window_seconds: Number(e.target.value) }))
                        }
                        inputProps={{ min: 10, max: 86400 }}
                      />
                    </Grid>
                    <Grid item xs={12} sm={6}>
                      <DenseFilledTextField
                        fullWidth
                        type="number"
                        label={t("dashboard:security.bulkMaxDownloads")}
                        error={validationField === "bulk_max_downloads"}
                        value={riskConfig.bulk_max_downloads}
                        disabled={riskLoading}
                        onChange={(e) =>
                          setRiskConfig((prev) => ({ ...prev, bulk_max_downloads: Number(e.target.value) }))
                        }
                        inputProps={{ min: 1, max: 100000 }}
                      />
                    </Grid>
                    <Grid item xs={12} sm={6}>
                      <DenseFilledTextField
                        fullWidth
                        type="number"
                        label={t("dashboard:security.bulkMaxBytesMB")}
                        error={validationField === "bulk_max_bytes_mb"}
                        value={riskConfig.bulk_max_bytes_mb}
                        disabled={riskLoading}
                        onChange={(e) =>
                          setRiskConfig((prev) => ({ ...prev, bulk_max_bytes_mb: Number(e.target.value) }))
                        }
                        inputProps={{ min: 1, max: 1048576 }}
                      />
                    </Grid>
                    <Grid item xs={12} sm={6}>
                      <DenseFilledTextField
                        fullWidth
                        type="number"
                        label={t("dashboard:security.alertCooldownSeconds")}
                        error={validationField === "alert_cooldown_seconds"}
                        value={riskConfig.alert_cooldown_seconds}
                        disabled={riskLoading}
                        onChange={(e) =>
                          setRiskConfig((prev) => ({ ...prev, alert_cooldown_seconds: Number(e.target.value) }))
                        }
                        inputProps={{ min: 0, max: 86400 }}
                      />
                    </Grid>
                    <Grid item xs={12}>
                      <DenseSelect
                        fullWidth
                        size="small"
                        value={riskConfig.bulk_action}
                        disabled={riskLoading}
                        sx={{
                          "& .MuiSelect-select": {
                            pr: "32px !important",
                            overflow: "hidden",
                            textOverflow: "ellipsis",
                            whiteSpace: "nowrap",
                          },
                        }}
                        onChange={(e) =>
                          setRiskConfig((prev) => ({
                            ...prev,
                            bulk_action: e.target.value as RiskControlBulkAction,
                          }))
                        }
                      >
                        <MenuItem value="alert_only">{t("dashboard:security.bulkActionAlertOnly")}</MenuItem>
                        <MenuItem value="throttle">{t("dashboard:security.bulkActionThrottle")}</MenuItem>
                      </DenseSelect>
                    </Grid>
                  </Grid>

                  {riskConfig.bulk_download_enabled && riskConfig.bulk_action === "throttle" && (
                    <Alert severity="warning" sx={{ mt: 2 }}>
                      {t("dashboard:security.throttleWarning")}
                    </Alert>
                  )}

                  <Stack direction="row" spacing={1.5} justifyContent="flex-end" sx={{ mt: 2.5 }}>
                    <SecondaryButton variant="outlined" onClick={() => void loadRiskControl()} disabled={savingRisk}>
                      {t("dashboard:security.resetForm")}
                    </SecondaryButton>
                    <LoadingButton
                      variant="contained"
                      loading={savingRisk}
                      startIcon={<Save />}
                      onClick={() => void handleSaveRiskConfig()}
                    >
                      <span>{t("dashboard:security.saveConfig")}</span>
                    </LoadingButton>
                  </Stack>
                </Paper>
              </Stack>
            </Grid>

            <Grid item xs={12} lg={5}>
              <Stack spacing={2.5}>
                <Paper
                  variant="outlined"
                  sx={{
                    p: 2.5,
                    boxShadow: "none",
                    borderColor: tokens.border,
                    backgroundColor: tokens.surface,
                  }}
                >
                  <Typography variant="subtitle1" fontWeight={600} sx={{ mb: 0.5 }}>
                    {t("dashboard:security.dryRunTitle")}
                  </Typography>
                  <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
                    {t("dashboard:security.dryRunDesc")}
                  </Typography>
                  <Stack spacing={1.5}>
                    <DenseFilledTextField
                      fullWidth
                      label={t("dashboard:security.dryRunReferer")}
                      placeholder="https://external.example/article"
                      value={testReferer}
                      onChange={(e) => setTestReferer(e.target.value)}
                      InputProps={{ sx: { fontFamily: PAGENEST_MONO_FONT_FAMILY, fontSize: "0.85rem" } }}
                    />
                    <DenseFilledTextField
                      fullWidth
                      label={t("dashboard:security.dryRunUA")}
                      placeholder="Mozilla/5.0 ..."
                      value={testUA}
                      onChange={(e) => setTestUA(e.target.value)}
                      InputProps={{ sx: { fontFamily: PAGENEST_MONO_FONT_FAMILY, fontSize: "0.85rem" } }}
                    />
                    <DenseFilledTextField
                      fullWidth
                      label={t("dashboard:security.dryRunSiteHost")}
                      placeholder="pan.example.com"
                      value={testSiteHost}
                      onChange={(e) => setTestSiteHost(e.target.value)}
                      InputProps={{ sx: { fontFamily: PAGENEST_MONO_FONT_FAMILY, fontSize: "0.85rem" } }}
                    />
                    <Box>
                      <LoadingButton
                        variant="outlined"
                        loading={testingRule}
                        startIcon={<Search />}
                        onClick={() => void handleRunDryTest()}
                      >
                        <span>{t("dashboard:security.dryRunSubmit")}</span>
                      </LoadingButton>
                    </Box>

                    {testResult && (
                      <Alert severity={testResult.allowed ? "success" : "error"}>
                        <Typography variant="body2" fontWeight={600}>
                          {testResult.allowed
                            ? t("dashboard:security.dryRunAllowed")
                            : t("dashboard:security.dryRunBlocked")}
                        </Typography>
                        <Typography variant="caption" display="block" sx={{ mt: 0.25 }}>
                          {t("dashboard:security.dryRunReason")}:{" "}
                          {t(`dashboard:security.reason_${testResult.reason}`, {
                            defaultValue: testResult.reason,
                          })}
                        </Typography>
                        {testResult.matched_rule && (
                          <Typography
                            variant="caption"
                            display="block"
                            sx={{ fontFamily: PAGENEST_MONO_FONT_FAMILY }}
                          >
                            {t("dashboard:security.dryRunMatchedRule")}: {testResult.matched_rule}
                          </Typography>
                        )}
                      </Alert>
                    )}
                  </Stack>
                </Paper>

                <Paper
                  variant="outlined"
                  sx={{
                    p: 2.5,
                    boxShadow: "none",
                    borderColor: tokens.border,
                    backgroundColor: tokens.surface,
                  }}
                >
                  <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ mb: 1.5 }}>
                    <Typography variant="subtitle1" fontWeight={600}>
                      {t("dashboard:security.recentEventsTitle")}
                    </Typography>
                    <Typography variant="caption" color="text.secondary">
                      {recentEvents.length}
                    </Typography>
                  </Stack>

                  {riskLoading ? (
                    <Stack spacing={1}>
                      {[0, 1, 2].map((i) => (
                        <Skeleton key={i} height={42} />
                      ))}
                    </Stack>
                  ) : recentEvents.length === 0 ? (
                    <Typography variant="body2" color="text.secondary" sx={{ py: 2, textAlign: "center" }}>
                      {t("dashboard:security.recentEventsEmpty")}
                    </Typography>
                  ) : (
                    <Stack divider={<Divider sx={{ borderColor: tokens.border }} />}>
                      {recentEvents.map((ev) => (
                        <Box key={ev.id} sx={{ py: 1 }}>
                          <Stack direction="row" justifyContent="space-between" alignItems="center" spacing={1}>
                            <Chip
                              size="small"
                              variant="outlined"
                              color={ev.outcome === "denied" ? "error" : "warning"}
                              label={ev.action}
                              sx={{ fontFamily: PAGENEST_MONO_FONT_FAMILY, height: 20, fontSize: "0.7rem" }}
                            />
                            <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                              <TimeBadge datetime={ev.created_at} variant="inherit" />
                            </Typography>
                          </Stack>
                          <Typography variant="caption" color="text.secondary" display="block" noWrap sx={{ mt: 0.5 }}>
                            {ev.target_name || "-"} · {ev.ip_address || "-"}
                          </Typography>
                        </Box>
                      ))}
                    </Stack>
                  )}
                </Paper>
              </Stack>
            </Grid>
          </Grid>
        )}
      </Container>
    </PageContainer>
  );
};

export default SecurityAdminPage;
