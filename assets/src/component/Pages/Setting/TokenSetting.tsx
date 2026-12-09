import {
  Alert,
  Box,
  Button,
  IconButton,
  Paper,
  Stack,
  Tooltip,
  Typography,
} from "@mui/material";
import { useSnackbar } from "notistack";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  CreatePATResponse,
  PATScopeInfo,
  PersonalAccessTokenDTO,
  sendListPATs,
  sendListPATScopes,
  sendRevokePAT,
} from "../../../api/extTokens.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { confirmOperation } from "../../../redux/thunks/dialog.ts";
import { PAGENEST_MONO_FONT_FAMILY } from "../../../theme/pagenestTheme.ts";
import { copyToClipboard } from "../../../util/index.ts";
import FacebookCircularProgress from "../../Common/CircularProgress.tsx";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import { SecondaryButton, SquareChip } from "../../Common/StyledComponents.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import Add from "../../Icons/Add.tsx";
import CopyOutlined from "../../Icons/CopyOutlined.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import Dismiss from "../../Icons/Dismiss.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import LockClosedKey from "../../Icons/LockClosedKey.tsx";
import CreateTokenDialog from "./CreateTokenDialog.tsx";
import { buildCliLoginCommand, computePatStatus, DEFAULT_PAT_SCOPES } from "./tokensLogic.ts";

const TokenSetting = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const { enqueueSnackbar } = useSnackbar();

  const [loading, setLoading] = useState(true);
  const [tokens, setTokens] = useState<PersonalAccessTokenDTO[]>([]);
  const [scopes, setScopes] = useState<PATScopeInfo[]>(DEFAULT_PAT_SCOPES);
  const [createOpen, setCreateOpen] = useState(false);
  const [newTokenResult, setNewTokenResult] = useState<CreatePATResponse | null>(null);
  const [revokingId, setRevokingId] = useState<string | null>(null);

  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const [tokenList, scopeList] = await Promise.all([
        dispatch(sendListPATs()),
        dispatch(sendListPATScopes()).catch(() => DEFAULT_PAT_SCOPES),
      ]);
      setTokens(tokenList ?? []);
      if (scopeList && scopeList.length > 0) {
        setScopes(scopeList);
      }
    } finally {
      setLoading(false);
    }
  }, [dispatch]);

  useEffect(() => {
    void loadData();
  }, [loadData]);

  const currentOrigin = useMemo(() => {
    if (typeof window !== "undefined" && window.location?.origin) {
      return window.location.origin;
    }
    return "https://pan.example.com";
  }, []);

  const cliCommand = useMemo(() => {
    if (!newTokenResult?.plain_token) {
      return "";
    }
    return buildCliLoginCommand(currentOrigin, newTokenResult.plain_token);
  }, [currentOrigin, newTokenResult]);

  const handleCreated = (res: CreatePATResponse) => {
    setNewTokenResult(res);
    setTokens((prev) => [res.token, ...prev]);
    enqueueSnackbar({
      variant: "success",
      message: t("setting.patCreatedNotice"),
      action: DefaultCloseAction,
    });
  };

  const handleRevoke = (token: PersonalAccessTokenDTO) => {
    dispatch(confirmOperation(t("setting.patRevokeConfirm", { name: token.name }))).then(() => {
      setRevokingId(token.id);
      dispatch(sendRevokePAT(token.id))
        .then((res) => {
          setTokens((prev) => prev.map((item) => (item.id === token.id ? res.token : item)));
          enqueueSnackbar({
            variant: "success",
            message: t("setting.patRevokedNotice"),
            action: DefaultCloseAction,
          });
        })
        .finally(() => {
          setRevokingId(null);
        });
    });
  };

  return (
    <Stack spacing={2.5} sx={{ pb: 4 }}>
      <Paper
        elevation={0}
        sx={{
          p: 2.5,
          border: (theme) => `1px solid ${theme.palette.divider}`,
          borderRadius: 1,
        }}
      >
        <Stack
          direction={{ xs: "column", sm: "row" }}
          spacing={2}
          alignItems={{ xs: "flex-start", sm: "center" }}
          justifyContent="space-between"
        >
          <Box>
            <Stack direction="row" spacing={1} alignItems="center" sx={{ mb: 0.5 }}>
              <LockClosedKey fontSize="small" color="primary" />
              <Typography variant="subtitle1" fontWeight={600}>
                {t("setting.accessTokensTitle")}
              </Typography>
            </Stack>
            <Typography variant="body2" color="text.secondary">
              {t("setting.accessTokensDescription")}
            </Typography>
          </Box>
          <Button
            variant="contained"
            color="primary"
            startIcon={<Add />}
            onClick={() => setCreateOpen(true)}
            sx={{ flexShrink: 0 }}
          >
            {t("setting.createAccessToken")}
          </Button>
        </Stack>
      </Paper>

      {newTokenResult && (
        <Paper
          elevation={0}
          sx={{
            p: 2.5,
            border: (theme) => `1px solid ${theme.palette.primary.main}`,
            borderRadius: 1,
            backgroundColor: (theme) => theme.palette.background.paper,
          }}
        >
          <Stack spacing={1.75}>
            <Stack direction="row" alignItems="center" justifyContent="space-between">
              <Typography variant="subtitle2" fontWeight={600}>
                {t("setting.patOneTimeTitle", { name: newTokenResult.token.name })}
              </Typography>
              <IconButton
                size="small"
                aria-label={t("common:dismiss", { defaultValue: "Dismiss" })}
                onClick={() => setNewTokenResult(null)}
              >
                <Dismiss fontSize="small" />
              </IconButton>
            </Stack>

            <Alert severity="warning" variant="outlined">
              {t("setting.patOneTimeWarning")}
            </Alert>

            <Box>
              <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                {t("setting.patSecretLabel")}
              </Typography>
              <Stack direction={{ xs: "column", sm: "row" }} spacing={1} alignItems={{ sm: "center" }}>
                <Box
                  sx={{
                    flex: 1,
                    px: 1.5,
                    py: 1,
                    borderRadius: 1,
                    border: (theme) => `1px solid ${theme.palette.divider}`,
                    backgroundColor: (theme) => theme.palette.background.default,
                    fontFamily: PAGENEST_MONO_FONT_FAMILY,
                    fontSize: "0.82rem",
                    wordBreak: "break-all",
                    userSelect: "all",
                  }}
                >
                  {newTokenResult.plain_token}
                </Box>
                <SecondaryButton
                  size="small"
                  startIcon={<CopyOutlined fontSize="small" />}
                  onClick={() => copyToClipboard(newTokenResult.plain_token)}
                  sx={{ flexShrink: 0 }}
                >
                  {t("setting.patCopyToken")}
                </SecondaryButton>
              </Stack>
            </Box>

            <Box>
              <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                {t("setting.patCliQuickstartLabel")}
              </Typography>
              <Stack direction={{ xs: "column", sm: "row" }} spacing={1} alignItems={{ sm: "center" }}>
                <Box
                  sx={{
                    flex: 1,
                    px: 1.5,
                    py: 1,
                    borderRadius: 1,
                    border: (theme) => `1px solid ${theme.palette.divider}`,
                    backgroundColor: (theme) => theme.palette.background.default,
                    fontFamily: PAGENEST_MONO_FONT_FAMILY,
                    fontSize: "0.82rem",
                    wordBreak: "break-all",
                    userSelect: "all",
                  }}
                >
                  {cliCommand}
                </Box>
                <SecondaryButton
                  size="small"
                  startIcon={<CopyOutlined fontSize="small" />}
                  onClick={() => copyToClipboard(cliCommand)}
                  sx={{ flexShrink: 0 }}
                >
                  {t("setting.patCopyCliCommand")}
                </SecondaryButton>
              </Stack>
            </Box>
          </Stack>
        </Paper>
      )}

      {loading ? (
        <Box sx={{ py: 6, display: "flex", justifyContent: "center" }}>
          <FacebookCircularProgress />
        </Box>
      ) : tokens.length === 0 ? (
        <Paper
          elevation={0}
          sx={{
            p: 4,
            textAlign: "center",
            border: (theme) => `1px dashed ${theme.palette.divider}`,
            borderRadius: 1,
          }}
        >
          <LockClosedKey sx={{ fontSize: 36, color: "text.disabled", mb: 1 }} />
          <Typography variant="subtitle2" fontWeight={600} sx={{ mb: 0.5 }}>
            {t("setting.patEmptyTitle")}
          </Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
            {t("setting.patEmptyDescription")}
          </Typography>
          <SecondaryButton startIcon={<Add />} onClick={() => setCreateOpen(true)}>
            {t("setting.createAccessToken")}
          </SecondaryButton>
        </Paper>
      ) : (
        <Stack spacing={1.5}>
          {tokens.map((token) => {
            const status = computePatStatus(token);
            const statusColor =
              status === "active" ? "success" : status === "revoked" ? "error" : "warning";
            return (
              <Paper
                key={token.id}
                elevation={0}
                sx={{
                  p: 2,
                  border: (theme) => `1px solid ${theme.palette.divider}`,
                  borderRadius: 1,
                  opacity: status === "active" ? 1 : 0.78,
                  "&:hover": {
                    borderColor: (theme) => theme.palette.primary.light,
                  },
                }}
              >
                <Stack
                  direction={{ xs: "column", md: "row" }}
                  spacing={1.5}
                  alignItems={{ xs: "flex-start", md: "center" }}
                  justifyContent="space-between"
                >
                  <Box sx={{ minWidth: 0, flex: 1 }}>
                    <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap sx={{ mb: 1 }}>
                      <Typography variant="subtitle2" fontWeight={600}>
                        {token.name}
                      </Typography>
                      <SquareChip
                        size="small"
                        variant="outlined"
                        label={token.token_prefix}
                        sx={{
                          height: 22,
                          fontFamily: PAGENEST_MONO_FONT_FAMILY,
                          fontSize: "0.75rem",
                        }}
                      />
                      <SquareChip
                        size="small"
                        color={statusColor}
                        variant="outlined"
                        label={t(`setting.patStatus.${status}`)}
                        sx={{ height: 22, fontSize: "0.72rem" }}
                      />
                      <SquareChip
                        size="small"
                        variant="outlined"
                        icon={<FolderOutlined sx={{ fontSize: 14 }} />}
                        label={token.path_prefix || "/"}
                        sx={{
                          height: 22,
                          fontFamily: PAGENEST_MONO_FONT_FAMILY,
                          fontSize: "0.74rem",
                        }}
                      />
                    </Stack>

                    <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap sx={{ mb: 1 }}>
                      {token.scopes.map((scope) => (
                        <SquareChip
                          key={scope}
                          size="small"
                          label={scope}
                          sx={{
                            height: 22,
                            fontFamily: PAGENEST_MONO_FONT_FAMILY,
                            fontSize: "0.72rem",
                            backgroundColor: (theme) => theme.palette.action.hover,
                          }}
                        />
                      ))}
                    </Stack>

                    <Stack
                      direction="row"
                      spacing={2.5}
                      flexWrap="wrap"
                      useFlexGap
                      sx={{
                        color: "text.secondary",
                        fontSize: "0.75rem",
                        fontVariantNumeric: "tabular-nums",
                      }}
                    >
                      <Box component="span">
                        {t("setting.patLastUsed")}:{" "}
                        {token.last_used_at ? (
                          <>
                            <TimeBadge datetime={token.last_used_at} variant="caption" />
                            {token.last_used_ip ? ` (${token.last_used_ip})` : ""}
                          </>
                        ) : (
                          t("setting.neverUsed")
                        )}
                      </Box>
                      <Box component="span">
                        {t("setting.patExpiresAt")}:{" "}
                        {token.expires_at ? (
                          <TimeBadge datetime={token.expires_at} variant="caption" />
                        ) : (
                          t("setting.patExpiryNever")
                        )}
                      </Box>
                      <Box component="span">
                        {t("setting.createdAt")}: <TimeBadge datetime={token.created_at} variant="caption" />
                      </Box>
                    </Stack>
                  </Box>

                  {status !== "revoked" && (
                    <Tooltip title={t("setting.patRevokeAction")}>
                      <span>
                        <SecondaryButton
                          size="small"
                          color="error"
                          startIcon={<DeleteOutlined fontSize="small" />}
                          disabled={revokingId === token.id}
                          onClick={() => handleRevoke(token)}
                          sx={{ flexShrink: 0 }}
                        >
                          {t("setting.patRevokeAction")}
                        </SecondaryButton>
                      </span>
                    </Tooltip>
                  )}
                </Stack>
              </Paper>
            );
          })}
        </Stack>
      )}

      <CreateTokenDialog
        open={createOpen}
        scopes={scopes}
        onClose={() => setCreateOpen(false)}
        onCreated={handleCreated}
      />
    </Stack>
  );
};

export default TokenSetting;
