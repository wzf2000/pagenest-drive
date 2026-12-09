import {
  Alert,
  alpha,
  Box,
  Button,
  Checkbox,
  Divider,
  FormControlLabel,
  Grid,
  LinearProgress,
  Paper,
  Stack,
  Typography,
  useTheme,
} from "@mui/material";
import { useSnackbar } from "notistack";
import React, { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { sendCreateVault, VaultDTO } from "../../../api/extVault.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens, PAGENEST_MONO_FONT_FAMILY } from "../../../theme/pagenestTheme.ts";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import { DenseSelect, FilledTextField } from "../../Common/StyledComponents.tsx";
import { SquareMenuItem } from "../../FileManager/ContextMenu/ContextMenu.tsx";
import CopyOutlined from "../../Icons/CopyOutlined.tsx";
import Download from "../../Icons/Download.tsx";
import LockClosed from "../../Icons/LockClosed.tsx";
import LockClosedKey from "../../Icons/LockClosedKey.tsx";
import ShieldFilled from "../../Icons/ShieldFilled.tsx";
import Warning from "../../Icons/Warning.tsx";
import {
  createVaultEnvelopes,
  CreateVaultEnvelopePayload,
  DEFAULT_AUTO_LOCK_MINUTES,
  evaluatePassphraseStrength,
  formatRecoveryKeyTxt,
} from "./vaultCrypto.ts";

interface VaultSetupViewProps {
  onInitialized: (vault: VaultDTO, masterKey: CryptoKey) => void;
}

interface PendingSetupEnvelope {
  masterKey: CryptoKey;
  recoveryKey: string;
  payload: CreateVaultEnvelopePayload;
}

const AUTO_LOCK_OPTIONS = [5, 15, 30, 60];

const VaultSetupView: React.FC<VaultSetupViewProps> = ({ onInitialized }) => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const { enqueueSnackbar } = useSnackbar();

  const [vaultName, setVaultName] = useState(() => t("vault.vaultNameDefault"));
  const [passphrase, setPassphrase] = useState("");
  const [confirmPassphrase, setConfirmPassphrase] = useState("");
  const [autoLockMinutes, setAutoLockMinutes] = useState<number>(DEFAULT_AUTO_LOCK_MINUTES);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [deriving, setDeriving] = useState(false);
  const [submitting, setSubmitting] = useState(false);

  const [pending, setPending] = useState<PendingSetupEnvelope | null>(null);
  const [recoveryConfirmed, setRecoveryConfirmed] = useState(false);

  const strength = useMemo(() => evaluatePassphraseStrength(passphrase), [passphrase]);
  const strengthColor = useMemo(() => {
    if (strength.score <= 1) return theme.palette.error.main;
    if (strength.score === 2) return theme.palette.warning.main;
    if (strength.score === 3) return theme.palette.info.main;
    return theme.palette.success.main;
  }, [strength.score, theme]);

  const strengthLabel = useMemo(() => {
    switch (strength.label) {
      case "strong":
        return t("vault.strengthStrong");
      case "good":
        return t("vault.strengthGood");
      case "fair":
        return t("vault.strengthFair");
      default:
        return t("vault.strengthWeak");
    }
  }, [strength.label, t]);

  const handleGenerateStep = async (e: React.FormEvent) => {
    e.preventDefault();
    setErrorMsg(null);
    if (!strength.lengthOk) {
      setErrorMsg(t("vault.passphraseTooShort"));
      return;
    }
    if (passphrase !== confirmPassphrase) {
      setErrorMsg(t("vault.passphraseMismatch"));
      return;
    }
    if (!globalThis.crypto?.subtle) {
      setErrorMsg(t("vault.insecureContextError"));
      return;
    }
    setDeriving(true);
    try {
      const created = await createVaultEnvelopes(passphrase, {
        vaultName: vaultName.trim() || t("vault.vaultNameDefault"),
        autoLockMinutes,
      });
      setPending(created);
      setRecoveryConfirmed(false);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setDeriving(false);
    }
  };

  const handleCopyRecovery = async () => {
    if (!pending) return;
    try {
      await navigator.clipboard.writeText(pending.recoveryKey);
      enqueueSnackbar(t("vault.copiedRecoveryKey"), { variant: "success", action: DefaultCloseAction });
    } catch {
      // Clipboard fallback not fatal; user can copy manually or download .txt
    }
  };

  const handleDownloadRecoveryTxt = () => {
    if (!pending) return;
    const content = formatRecoveryKeyTxt({
      recoveryKey: pending.recoveryKey,
      vaultName: pending.payload.name,
    });
    const blob = new Blob([content], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    try {
      const a = document.createElement("a");
      a.href = url;
      a.download = "pagenest-vault-recovery-key.txt";
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
    } finally {
      URL.revokeObjectURL(url);
    }
  };

  const handleCreateVault = async () => {
    if (!pending || !recoveryConfirmed || submitting) return;
    setErrorMsg(null);
    setSubmitting(true);
    try {
      const res = await dispatch(sendCreateVault(pending.payload));
      if (res.vault) {
        const key = pending.masterKey;
        setPassphrase("");
        setConfirmPassphrase("");
        setPending(null);
        enqueueSnackbar(t("vault.vaultCreatedSuccess"), { variant: "success", action: DefaultCloseAction });
        onInitialized(res.vault, key);
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Stack spacing={3}>
      <Paper
        elevation={0}
        sx={{
          p: { xs: 2.5, md: 3.5 },
          borderRadius: "12px",
          border: `1px solid ${tokens.border}`,
          bgcolor: tokens.surface,
        }}
      >
        <Stack direction={{ xs: "column", sm: "row" }} spacing={2} alignItems={{ sm: "center" }} sx={{ mb: 2.5 }}>
          <Box
            sx={{
              width: 44,
              height: 44,
              borderRadius: "10px",
              display: "flex",
              alignItems: "center",
              justifyContent: "center",
              bgcolor: alpha(tokens.primary, 0.12),
              color: tokens.primary,
              flexShrink: 0,
            }}
          >
            <ShieldFilled />
          </Box>
          <Box>
            <Typography variant="h6" fontWeight={700}>
              {t("vault.setupTitle")}
            </Typography>
            <Typography variant="body2" color="text.secondary">
              {t("vault.setupSubtitle")}
            </Typography>
          </Box>
        </Stack>

        <Grid container spacing={2} sx={{ mb: 3 }}>
          {[
            { icon: <LockClosed fontSize="small" />, title: t("vault.setupBoundary1Title"), desc: t("vault.setupBoundary1Desc") },
            { icon: <LockClosedKey fontSize="small" />, title: t("vault.setupBoundary2Title"), desc: t("vault.setupBoundary2Desc") },
            { icon: <ShieldFilled fontSize="small" />, title: t("vault.setupBoundary3Title"), desc: t("vault.setupBoundary3Desc") },
          ].map((b, idx) => (
            <Grid item xs={12} md={4} key={idx}>
              <Box
                sx={{
                  p: 2,
                  height: "100%",
                  borderRadius: "10px",
                  bgcolor: tokens.surfaceSubtle,
                  border: `1px solid ${tokens.border}`,
                }}
              >
                <Stack direction="row" spacing={1} alignItems="center" sx={{ mb: 0.75, color: tokens.primary }}>
                  {b.icon}
                  <Typography variant="subtitle2" fontWeight={600} color="text.primary">
                    {b.title}
                  </Typography>
                </Stack>
                <Typography variant="caption" color="text.secondary" sx={{ display: "block", lineHeight: 1.55 }}>
                  {b.desc}
                </Typography>
              </Box>
            </Grid>
          ))}
        </Grid>

        <Divider sx={{ mb: 3 }} />

        {errorMsg && (
          <Alert severity="error" sx={{ mb: 2.5 }} onClose={() => setErrorMsg(null)}>
            {errorMsg}
          </Alert>
        )}

        {!pending ? (
          <Box component="form" onSubmit={handleGenerateStep} sx={{ maxWidth: 520 }}>
            <Stack spacing={2.25}>
              <FilledTextField
                label={t("vault.vaultNameLabel")}
                value={vaultName}
                onChange={(e) => setVaultName(e.target.value)}
                fullWidth
                size="small"
                inputProps={{ maxLength: 128 }}
              />

              <Box>
                <FilledTextField
                  type="password"
                  label={t("vault.passphraseLabel")}
                  value={passphrase}
                  onChange={(e) => setPassphrase(e.target.value)}
                  fullWidth
                  size="small"
                  required
                  autoComplete="new-password"
                />
                {passphrase.length > 0 && (
                  <Box sx={{ mt: 1 }}>
                    <Stack direction="row" justifyContent="space-between" sx={{ mb: 0.5 }}>
                      <Typography variant="caption" color="text.secondary">
                        {t("vault.strengthLabel")}
                      </Typography>
                      <Typography variant="caption" fontWeight={600} sx={{ color: strengthColor }}>
                        {strengthLabel}
                      </Typography>
                    </Stack>
                    <LinearProgress
                      variant="determinate"
                      value={(strength.score / 4) * 100}
                      sx={{
                        height: 5,
                        borderRadius: 3,
                        bgcolor: tokens.surfaceSubtle,
                        "& .MuiLinearProgress-bar": { bgcolor: strengthColor },
                      }}
                    />
                  </Box>
                )}
              </Box>

              <FilledTextField
                type="password"
                label={t("vault.passphraseConfirmLabel")}
                value={confirmPassphrase}
                onChange={(e) => setConfirmPassphrase(e.target.value)}
                fullWidth
                size="small"
                required
                autoComplete="new-password"
              />

              <Box>
                <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                  {t("vault.autoLockLabel")}
                </Typography>
                <DenseSelect
                  size="small"
                  value={autoLockMinutes}
                  onChange={(e) => setAutoLockMinutes(Number(e.target.value))}
                  sx={{ minWidth: 160 }}
                >
                  {AUTO_LOCK_OPTIONS.map((mins) => (
                    <SquareMenuItem key={mins} value={mins}>
                      {t("vault.autoLockOptionMinutes", { minutes: mins })}
                    </SquareMenuItem>
                  ))}
                </DenseSelect>
              </Box>

              <Box>
                <Button
                  type="submit"
                  variant="contained"
                  disabled={deriving || !passphrase || !confirmPassphrase}
                  startIcon={<LockClosedKey fontSize="small" />}
                >
                  {deriving ? t("vault.creatingVaultBtn") : t("vault.generateRecoveryStepBtn")}
                </Button>
              </Box>
            </Stack>
          </Box>
        ) : (
          <Stack spacing={2.5} sx={{ maxWidth: 760 }}>
            <Alert severity="warning" icon={<Warning fontSize="small" />} variant="outlined">
              <Typography variant="subtitle2" fontWeight={600} sx={{ mb: 0.25 }}>
                {t("vault.recoveryStepTitle")}
              </Typography>
              <Typography variant="caption" sx={{ display: "block" }}>
                {t("vault.recoveryStepWarning")}
              </Typography>
            </Alert>

            <Box
              sx={{
                p: 2.25,
                borderRadius: "10px",
                bgcolor: tokens.surfaceSubtle,
                border: `1px solid ${tokens.borderStrong}`,
              }}
            >
              <Typography variant="caption" color="text.secondary" fontWeight={600} sx={{ display: "block", mb: 1 }}>
                {t("vault.recoveryKeyLabel")}
              </Typography>
              <Typography
                component="div"
                sx={{
                  fontFamily: PAGENEST_MONO_FONT_FAMILY,
                  fontSize: { xs: "0.78rem", sm: "0.875rem" },
                  fontWeight: 600,
                  letterSpacing: "0.015em",
                  wordBreak: "break-word",
                  lineHeight: 1.7,
                  color: tokens.textPrimary,
                  userSelect: "all",
                }}
              >
                {pending.recoveryKey}
              </Typography>
              <Stack direction="row" spacing={1} sx={{ mt: 1.75 }} flexWrap="wrap">
                <Button
                  variant="outlined"
                  size="small"
                  startIcon={<CopyOutlined fontSize="small" />}
                  onClick={handleCopyRecovery}
                >
                  {t("vault.copyRecoveryKey")}
                </Button>
                <Button
                  variant="outlined"
                  size="small"
                  startIcon={<Download fontSize="small" />}
                  onClick={handleDownloadRecoveryTxt}
                >
                  {t("vault.downloadRecoveryKey")}
                </Button>
              </Stack>
            </Box>

            <FormControlLabel
              control={
                <Checkbox
                  checked={recoveryConfirmed}
                  onChange={(e) => setRecoveryConfirmed(e.target.checked)}
                />
              }
              label={<Typography variant="body2">{t("vault.confirmRecoverySaved")}</Typography>}
            />

            <Stack direction="row" spacing={1.25}>
              <Button
                variant="outlined"
                disabled={submitting}
                onClick={() => {
                  setPending(null);
                  setRecoveryConfirmed(false);
                }}
              >
                {t("common:back", { defaultValue: "Back" })}
              </Button>
              <Button
                variant="contained"
                disabled={!recoveryConfirmed || submitting}
                onClick={handleCreateVault}
                startIcon={<ShieldFilled fontSize="small" />}
              >
                {submitting ? t("vault.creatingVaultBtn") : t("vault.createVaultBtn")}
              </Button>
            </Stack>
          </Stack>
        )}
      </Paper>
    </Stack>
  );
};

export default VaultSetupView;
