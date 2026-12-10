import {
  Alert,
  Box,
  Chip,
  Divider,
  Paper,
  Skeleton,
  Stack,
  Tooltip,
  Typography,
  useTheme,
} from "@mui/material";
import dayjs from "dayjs";
import { useSnackbar } from "notistack";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router-dom";
import {
  sendListMySessions,
  sendRevokeMySession,
  sendRevokeOtherMySessions,
  SessionDTO,
} from "../../../../api/extSecurity.ts";
import { useAppDispatch } from "../../../../redux/hooks.ts";
import { closeMusicPlayer } from "../../../../redux/globalStateSlice.ts";
import { confirmOperation } from "../../../../redux/thunks/dialog.ts";
import SessionManager from "../../../../session";
import { getPageNestTokens } from "../../../../theme/pagenestTheme.ts";
import { getLoginMethodBadge } from "../../../Admin/Security/securityRiskLogic.ts";
import Nothing from "../../../Common/Nothing.tsx";
import { DefaultCloseAction } from "../../../Common/Snackbar/snackbar.tsx";
import { SecondaryButton } from "../../../Common/StyledComponents.tsx";
import TimeBadge from "../../../Common/TimeBadge.tsx";
import PhoneLaptopOutlined from "../../../Icons/PhoneLaptopOutlined.tsx";
import SignOut from "../../../Icons/SignOut.tsx";

const ActiveSessionsCard = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const dispatch = useAppDispatch();
  const navigate = useNavigate();
  const { enqueueSnackbar } = useSnackbar();

  const [loading, setLoading] = useState(true);
  const [sessions, setSessions] = useState<SessionDTO[]>([]);
  const [loadError, setLoadError] = useState(false);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [revokingOthers, setRevokingOthers] = useState(false);

  const loadSessions = useCallback(async () => {
    setLoading(true);
    setLoadError(false);
    try {
      const res = await dispatch(sendListMySessions());
      setSessions(res.items ?? []);
    } catch {
      setLoadError(true);
    } finally {
      setLoading(false);
    }
  }, [dispatch]);

  useEffect(() => {
    void loadSessions();
  }, [loadSessions]);

  const otherSessionsCount = useMemo(
    () => sessions.filter((s) => !s.is_current).length,
    [sessions],
  );

  const handleRevokeOne = (session: SessionDTO) => {
    const promptKey = session.is_current
      ? "setting.sessionRevokeCurrentConfirm"
      : "setting.sessionRevokeConfirm";
    dispatch(
      confirmOperation(t(promptKey, { device: session.device_label || t("setting.sessionUnknownDevice") })),
    ).then(async () => {
      setBusyId(session.id);
      try {
        const res = await dispatch(sendRevokeMySession(session.id));
        if (res.is_current) {
          dispatch(closeMusicPlayer());
          SessionManager.signOutCurrent();
          navigate("/session");
          return;
        }
        setSessions((prev) => prev.filter((item) => item.id !== session.id));
        enqueueSnackbar({
          message: t("setting.sessionRevokedSuccess"),
          variant: "success",
          action: DefaultCloseAction,
        });
      } finally {
        setBusyId(null);
      }
    });
  };

  const handleRevokeOthers = () => {
    dispatch(confirmOperation(t("setting.sessionRevokeOthersConfirm", { count: otherSessionsCount }))).then(
      async () => {
        setRevokingOthers(true);
        try {
          const res = await dispatch(sendRevokeOtherMySessions());
          setSessions((prev) => prev.filter((item) => item.is_current));
          enqueueSnackbar({
            message: t("setting.sessionRevokeOthersSuccess", { count: res.revoked_count }),
            variant: "success",
            action: DefaultCloseAction,
          });
        } finally {
          setRevokingOthers(false);
        }
      },
    );
  };

  return (
    <Box>
      <Stack
        direction={{ xs: "column", sm: "row" }}
        alignItems={{ xs: "flex-start", sm: "center" }}
        justifyContent="space-between"
        spacing={1.5}
        sx={{ mb: 1.5 }}
      >
        <Typography variant="body2" color="text.secondary">
          {t("setting.activeSessionsDesc")}
        </Typography>
        <SecondaryButton
          size="small"
          variant="outlined"
          color="warning"
          disabled={loading || revokingOthers || otherSessionsCount === 0}
          startIcon={<SignOut fontSize="small" />}
          onClick={handleRevokeOthers}
          sx={{ flexShrink: 0, whiteSpace: "nowrap" }}
        >
          {t("setting.sessionRevokeOthers")}
        </SecondaryButton>
      </Stack>

      {loadError && (
        <Alert severity="info" sx={{ mb: 1.5 }}>
          {t("setting.sessionLoadUnavailable")}
        </Alert>
      )}

      <Paper
        variant="outlined"
        sx={{
          borderColor: tokens.border,
          backgroundColor: tokens.surface,
          overflow: "hidden",
        }}
      >
        {loading ? (
          <Stack spacing={1.5} sx={{ p: 2 }}>
            {[0, 1].map((idx) => (
              <Skeleton key={idx} variant="rounded" height={54} />
            ))}
          </Stack>
        ) : sessions.length === 0 ? (
          <Box sx={{ py: 3.5, px: 2, textAlign: "center" }}>
            <Nothing primary={t("setting.sessionEmpty")} />
          </Box>
        ) : (
          <Stack divider={<Divider sx={{ borderColor: tokens.border }} />}>
            {sessions.map((session) => {
              const methodMeta = getLoginMethodBadge(session.login_method);
              return (
                <Stack
                  key={session.id}
                  direction={{ xs: "column", sm: "row" }}
                  alignItems={{ xs: "flex-start", sm: "center" }}
                  justifyContent="space-between"
                  spacing={1.5}
                  sx={{
                    px: 2,
                    py: 1.5,
                    backgroundColor: session.is_current ? tokens.sageHover : "transparent",
                  }}
                >
                  <Stack direction="row" spacing={1.5} alignItems="flex-start" sx={{ minWidth: 0, flex: 1 }}>
                    <Box
                      sx={{
                        mt: 0.25,
                        p: 0.75,
                        borderRadius: 1,
                        backgroundColor: session.is_current ? tokens.sageSelected : tokens.surfaceSubtle,
                        color: session.is_current ? tokens.primary : tokens.textSecondary,
                        display: "flex",
                        alignItems: "center",
                        justifyContent: "center",
                        flexShrink: 0,
                      }}
                    >
                      <PhoneLaptopOutlined fontSize="small" />
                    </Box>
                    <Box sx={{ minWidth: 0, flex: 1 }}>
                      <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
                        <Typography variant="body2" fontWeight={600} sx={{ color: tokens.textPrimary }}>
                          {session.device_label || t("setting.sessionUnknownDevice")}
                        </Typography>
                        {session.is_current && (
                          <Chip
                            size="small"
                            label={t("setting.sessionCurrent")}
                            sx={{
                              height: 20,
                              fontSize: "0.7rem",
                              fontWeight: 600,
                              backgroundColor: tokens.sageSelected,
                              color: tokens.primary,
                            }}
                          />
                        )}
                        <Chip
                          size="small"
                          variant="outlined"
                          color={methodMeta.color}
                          label={t(`setting.sessionMethod_${methodMeta.methodKey}`)}
                          sx={{ height: 20, fontSize: "0.7rem" }}
                        />
                      </Stack>
                      <Stack
                        direction="row"
                        spacing={1.5}
                        flexWrap="wrap"
                        useFlexGap
                        sx={{ mt: 0.5, fontVariantNumeric: "tabular-nums" }}
                      >
                        <Typography variant="caption" color="text.secondary" sx={{ fontFamily: "monospace" }}>
                          {session.ip || "-"}
                        </Typography>
                        <Typography variant="caption" color="text.secondary">
                          {t("setting.sessionLastSeen")}{" "}
                          <TimeBadge datetime={dayjs.unix(session.last_seen_at)} variant="inherit" />
                        </Typography>
                        <Typography variant="caption" color="text.secondary">
                          {t("setting.sessionCreated")}{" "}
                          <TimeBadge datetime={dayjs.unix(session.created_at)} variant="inherit" />
                        </Typography>
                      </Stack>
                    </Box>
                  </Stack>

                  <Tooltip title={session.user_agent || ""} placement="top">
                    <Box sx={{ flexShrink: 0, alignSelf: { xs: "flex-end", sm: "center" } }}>
                      <SecondaryButton
                        size="small"
                        variant="outlined"
                        color={session.is_current ? "error" : "inherit"}
                        disabled={busyId === session.id}
                        onClick={() => handleRevokeOne(session)}
                        sx={{ whiteSpace: "nowrap" }}
                      >
                        {session.is_current ? t("setting.sessionSignOutHere") : t("setting.sessionRevoke")}
                      </SecondaryButton>
                    </Box>
                  </Tooltip>
                </Stack>
              );
            })}
          </Stack>
        )}
      </Paper>
    </Box>
  );
};

export default ActiveSessionsCard;
