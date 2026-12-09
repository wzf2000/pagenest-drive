import { Alert, Box, Button, CircularProgress, Stack, Typography } from "@mui/material";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router-dom";
import { sendExchangeOIDCCode } from "../../../api/extAdminOps.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { refreshUserSession } from "../../../redux/thunks/session.ts";
import PageTitle from "../../../router/PageTitle.tsx";
import { useQuery } from "../../../util";

const OidcCallback = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const navigate = useNavigate();
  const query = useQuery();
  const consumedRef = useRef(false);

  const errorParam = query.get("error");
  const code = query.get("code");
  const [errorMsg, setErrorMsg] = useState<string | null>(errorParam || null);

  useEffect(() => {
    if (errorParam) {
      setErrorMsg(errorParam);
      return;
    }
    if (!code) {
      setErrorMsg(t("login.oidcMissingCode"));
      return;
    }
    if (consumedRef.current) {
      return;
    }
    consumedRef.current = true;

    dispatch(sendExchangeOIDCCode(code))
      .then((res) => {
        dispatch(refreshUserSession(res, res.redirect || "/home"));
      })
      .catch((err: unknown) => {
        const msg = err instanceof Error ? err.message : t("login.oidcCallbackFailed");
        setErrorMsg(msg);
      });
  }, [code, dispatch, errorParam, t]);

  return (
    <Box sx={{ py: 2 }}>
      <PageTitle title={t("login.signIn")} />
      {errorMsg ? (
        <Stack spacing={2}>
          <Typography variant="h6">{t("login.oidcCallbackFailed")}</Typography>
          <Alert severity="error" sx={{ border: (theme) => `1px solid ${theme.palette.divider}` }}>
            {errorMsg}
          </Alert>
          <Button variant="outlined" onClick={() => navigate("/session", { replace: true })}>
            {t("login.backToSignIn")}
          </Button>
        </Stack>
      ) : (
        <Stack spacing={2} alignItems="center" sx={{ py: 4 }}>
          <CircularProgress size={28} />
          <Typography variant="body2" color="text.secondary">
            {t("login.oidcCallbackSigningIn")}
          </Typography>
        </Stack>
      )}
    </Box>
  );
};

export default OidcCallback;
