import {
  Alert,
  alpha,
  Box,
  Button,
  Chip,
  Divider,
  LinearProgress,
  Paper,
  Stack,
  Typography,
  useTheme,
} from "@mui/material";
import { useSnackbar } from "notistack";
import React, { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { sendUpdateVaultKeys, VaultDTO } from "../../../api/extVault.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens, PAGENEST_MONO_FONT_FAMILY } from "../../../theme/pagenestTheme.ts";
import { sizeToString } from "../../../util";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import { FilledTextField } from "../../Common/StyledComponents.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import LockClosed from "../../Icons/LockClosed.tsx";
import LockClosedKey from "../../Icons/LockClosedKey.tsx";
import {
  evaluatePassphraseStrength,
  resetVaultPasswordWithRecoveryKey,
  unlockVaultWithPassword,
  VaultCryptoError,
} from "./vaultCrypto.ts";

interface VaultLockedViewProps {
  vault: VaultDTO;
  onUnlocked: (masterKey: CryptoKey, updatedVault?: VaultDTO) => void;
  onOpenDestroy: () => void;
}

const VaultLockedView: React.FC<VaultLockedViewProps> = ({ vault, onUnlocked, onOpenDestroy }) => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const { enqueueSnackbar } = useSnackbar();

  const [mode, setMode] = useState<"passphrase" | "recovery">("passphrase");
  const [passphrase, setPassphrase] = useState("");
  const [recoveryKey, setRecoveryKey] = useState("");
  const [newPassphrase, setNewPassphrase] = useState("");
  const [confirmNewPassphrase, setConfirmNewPassphrase] = useState("");
  const [busy, setBusy] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const newStrength = useMemo(() => evaluatePassphraseStrength(newPassphrase), [newPassphrase]);

  const handleUnlock = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!passphrase || busy) return;
    setErrorMsg(null);
    setBusy(true);
    try {
      const masterKey = await unlockVaultWithPassword(passphrase, vault, false);
      setPassphrase("");
      onUnlocked(masterKey);
    } catch (err) {
      if (err instanceof VaultCryptoError && err.code === "INVALID_PASSPHRASE") {
        setErrorMsg(t("vault.wrongPassphrase"));
      } else {
        setErrorMsg(err instanceof Error ? err.message : t("vault.wrongPassphrase"));
      }
    } finally {
      setBusy(false);
    }
  };

  const handleRecoverReset = async (e: React.FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setErrorMsg(null);
    if (!newStrength.lengthOk) {
      setErrorMsg(t("vault.passphraseTooShort"));
      return;
    }
    if (newPassphrase !== confirmNewPassphrase) {
      setErrorMsg(t("vault.passphraseMismatch"));
      return;
    }
    setBusy(true);
    try {
      const { masterKey, keyUpdatePayload } = await resetVaultPasswordWithRecoveryKey(
        recoveryKey,
        newPassphrase,
        vault,
      );
      const res = await dispatch(sendUpdateVaultKeys(keyUpdatePayload));
      setRecoveryKey("");
      setNewPassphrase("");
      setConfirmNewPassphrase("");
      enqueueSnackbar(t("vault.recoverSuccess"), { variant: "success", action: DefaultCloseAction });
      onUnlocked(masterKey, res.vault);
    } catch (err) {
      if (err instanceof VaultCryptoError && err.code === "INVALID_RECOVERY_KEY") {
        setErrorMsg(t("vault.invalidRecoveryKey"));
      } else {
        setErrorMsg(err instanceof Error ? err.message : t("vault.invalidRecoveryKey"));
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <Box sx={{ display: "flex", justifyContent: "center", py: { xs: 2, md: 5 } }}>
      <Paper
        elevation={0}
        sx={{
          width: "100%",
          maxWidth: 520,
          p: { xs: 2.5, sm: 3.5 },
          borderRadius: "12px",
          border: `1px solid ${tokens.border}`,
          bgcolor: tokens.surface,
        }}
      >
        <Stack direction="row" spacing={1.75} alignItems="center" sx={{ mb: 2 }}>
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
            {mode === "passphrase" ? <LockClosed /> : <LockClosedKey />}
          </Box>
          <Box sx={{ minWidth: 0 }}>
            <Typography variant="h6" fontWeight={700} noWrap>
              {vault.name}
            </Typography>
            <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" sx={{ mt: 0.25 }}>
              <Chip
                size="small"
                label={`${vault.kdf_algo} · ${vault.kdf_iterations.toLocaleString()}`}
                sx={{ height: 20, fontSize: "0.7rem", fontVariantNumeric: "tabular-nums" }}
              />
              <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                {t("vault.quotaUsage", { used: sizeToString(vault.used_bytes) })}
              </Typography>
            </Stack>
          </Box>
        </Stack>

        <Typography variant="body2" color="text.secondary" sx={{ mb: 2.5 }}>
          {mode === "passphrase" ? t("vault.lockedSubtitle") : t("vault.recoveryResetSubtitle")}
        </Typography>

        {errorMsg && (
          <Alert severity="error" sx={{ mb: 2 }} onClose={() => setErrorMsg(null)}>
            {errorMsg}
          </Alert>
        )}

        {mode === "passphrase" ? (
          <Box component="form" onSubmit={handleUnlock}>
            <Stack spacing={2}>
              <FilledTextField
                type="password"
                label={t("vault.passphraseLabel")}
                value={passphrase}
                onChange={(e) => setPassphrase(e.target.value)}
                fullWidth
                size="small"
                autoFocus
                required
                autoComplete="current-password"
              />
              <Button
                type="submit"
                variant="contained"
                fullWidth
                disabled={busy || !passphrase}
                startIcon={<LockClosed fontSize="small" />}
              >
                {busy ? t("vault.unlockingBtn") : t("vault.unlockPassphraseBtn")}
              </Button>
              <Button
                type="button"
                variant="text"
                size="small"
                disabled={busy}
                onClick={() => {
                  setErrorMsg(null);
                  setMode("recovery");
                }}
                sx={{ alignSelf: "flex-start" }}
              >
                {t("vault.forgotPassphraseToggle")}
              </Button>
            </Stack>
          </Box>
        ) : (
          <Box component="form" onSubmit={handleRecoverReset}>
            <Stack spacing={2}>
              <FilledTextField
                label={t("vault.recoveryKeyInputLabel")}
                value={recoveryKey}
                onChange={(e) => setRecoveryKey(e.target.value)}
                fullWidth
                size="small"
                multiline
                minRows={2}
                required
                inputProps={{ style: { fontFamily: PAGENEST_MONO_FONT_FAMILY, fontSize: "0.84rem" } }}
              />
              <FilledTextField
                type="password"
                label={t("vault.newPassphraseLabel")}
                value={newPassphrase}
                onChange={(e) => setNewPassphrase(e.target.value)}
                fullWidth
                size="small"
                required
                autoComplete="new-password"
              />
              {newPassphrase.length > 0 && (
                <LinearProgress
                  variant="determinate"
                  value={(newStrength.score / 4) * 100}
                  sx={{ height: 4, borderRadius: 2 }}
                />
              )}
              <FilledTextField
                type="password"
                label={t("vault.confirmNewPassphraseLabel")}
                value={confirmNewPassphrase}
                onChange={(e) => setConfirmNewPassphrase(e.target.value)}
                fullWidth
                size="small"
                required
                autoComplete="new-password"
              />
              <Stack direction="row" spacing={1}>
                <Button
                  type="button"
                  variant="outlined"
                  disabled={busy}
                  onClick={() => {
                    setErrorMsg(null);
                    setMode("passphrase");
                  }}
                >
                  {t("vault.backToPassphraseUnlock")}
                </Button>
                <Button
                  type="submit"
                  variant="contained"
                  fullWidth
                  disabled={busy || !recoveryKey.trim() || !newPassphrase || !confirmNewPassphrase}
                >
                  {busy ? t("vault.unlockingBtn") : t("vault.recoverAndResetBtn")}
                </Button>
              </Stack>
            </Stack>
          </Box>
        )}

        <Divider sx={{ my: 2.5 }} />

        <Stack direction="row" justifyContent="flex-end">
          <Button
            size="small"
            color="error"
            variant="text"
            startIcon={<DeleteOutlined fontSize="small" />}
            disabled={busy}
            onClick={onOpenDestroy}
          >
            {t("vault.destroyVaultLink")}
          </Button>
        </Stack>
      </Paper>
    </Box>
  );
};

export default VaultLockedView;
