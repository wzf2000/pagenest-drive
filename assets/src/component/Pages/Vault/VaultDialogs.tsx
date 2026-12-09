import {
  Alert,
  Box,
  Checkbox,
  DialogContent,
  Divider,
  FormControlLabel,
  LinearProgress,
  Stack,
  Typography,
  useTheme,
} from "@mui/material";
import React, { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { VaultDTO } from "../../../api/extVault.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { DenseSelect, FilledTextField } from "../../Common/StyledComponents.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import { SquareMenuItem } from "../../FileManager/ContextMenu/ContextMenu.tsx";
import LockClosed from "../../Icons/LockClosed.tsx";
import ShieldFilled from "../../Icons/ShieldFilled.tsx";
import Warning from "../../Icons/Warning.tsx";
import { changeVaultPassword, evaluatePassphraseStrength, VaultCryptoError } from "./vaultCrypto.ts";
import { DecryptedVaultItem, filterValidMoveTargets, validateVaultItemName } from "./vaultLogic.ts";

const AUTO_LOCK_OPTIONS = [5, 15, 30, 60];

export const NewFolderDialog: React.FC<{
  open: boolean;
  saving: boolean;
  onClose: () => void;
  onSubmit: (folderName: string) => Promise<void>;
}> = ({ open, saving, onClose, onSubmit }) => {
  const { t } = useTranslation("application");
  const [name, setName] = useState("");
  const [err, setErr] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setName("");
      setErr(null);
    }
  }, [open]);

  const handleConfirm = async () => {
    const clean = validateVaultItemName(name);
    if (!clean) {
      setErr(t("vault.invalidItemName"));
      return;
    }
    setErr(null);
    await onSubmit(clean);
  };

  return (
    <DraggableDialog
      title={t("vault.newFolderTitle")}
      showActions
      showCancel
      loading={saving}
      okText="application:vault.createBtn"
      onAccept={handleConfirm}
      dialogProps={{
        open,
        onClose: () => !saving && onClose(),
        fullWidth: true,
        maxWidth: "xs",
      }}
    >
      <DialogContent>
        <Stack spacing={1.5} sx={{ mt: 0.5 }}>
          {err && <Alert severity="error">{err}</Alert>}
          <FilledTextField
            label={t("vault.folderNamePrompt")}
            value={name}
            onChange={(e) => setName(e.target.value)}
            autoFocus
            fullWidth
            size="small"
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                handleConfirm();
              }
            }}
          />
        </Stack>
      </DialogContent>
    </DraggableDialog>
  );
};

export const RenameItemDialog: React.FC<{
  item: DecryptedVaultItem | null;
  saving: boolean;
  onClose: () => void;
  onSubmit: (item: DecryptedVaultItem, newName: string) => Promise<void>;
}> = ({ item, saving, onClose, onSubmit }) => {
  const { t } = useTranslation("application");
  const [name, setName] = useState("");
  const [err, setErr] = useState<string | null>(null);

  useEffect(() => {
    if (item) {
      setName(item.name);
      setErr(null);
    }
  }, [item]);

  const handleConfirm = async () => {
    if (!item) return;
    const clean = validateVaultItemName(name);
    if (!clean) {
      setErr(t("vault.invalidItemName"));
      return;
    }
    setErr(null);
    await onSubmit(item, clean);
  };

  return (
    <DraggableDialog
      title={t("vault.renameTitle")}
      showActions
      showCancel
      loading={saving}
      okText="application:vault.saveBtn"
      onAccept={handleConfirm}
      dialogProps={{
        open: Boolean(item),
        onClose: () => !saving && onClose(),
        fullWidth: true,
        maxWidth: "xs",
      }}
    >
      <DialogContent>
        <Stack spacing={1.5} sx={{ mt: 0.5 }}>
          {err && <Alert severity="error">{err}</Alert>}
          <FilledTextField
            label={t("vault.itemNameLabel")}
            value={name}
            onChange={(e) => setName(e.target.value)}
            autoFocus
            fullWidth
            size="small"
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                handleConfirm();
              }
            }}
          />
        </Stack>
      </DialogContent>
    </DraggableDialog>
  );
};

export const MoveItemDialog: React.FC<{
  item: DecryptedVaultItem | null;
  currentParentId: string;
  siblingFolders: DecryptedVaultItem[];
  parentChain: Array<{ id: string; name: string }>;
  saving: boolean;
  onClose: () => void;
  onSubmit: (item: DecryptedVaultItem, targetParentId: string) => Promise<void>;
}> = ({ item, currentParentId, siblingFolders, parentChain, saving, onClose, onSubmit }) => {
  const { t } = useTranslation("application");
  const [targetId, setTargetId] = useState<string>("");

  const targets = useMemo(() => {
    if (!item) return [];
    const options: Array<{ id: string; label: string }> = [];
    if (currentParentId !== "") {
      options.push({ id: "", label: t("vault.moveTargetRoot") });
    }
    for (const anc of parentChain) {
      if (anc.id !== "" && anc.id !== currentParentId && anc.id !== item.id) {
        options.push({ id: anc.id, label: anc.name });
      }
    }
    for (const sub of filterValidMoveTargets(siblingFolders, item.id, currentParentId)) {
      options.push({ id: sub.id, label: sub.name });
    }
    return options;
  }, [item, currentParentId, siblingFolders, parentChain, t]);

  useEffect(() => {
    if (item && targets.length > 0) {
      setTargetId(targets[0].id);
    } else {
      setTargetId("");
    }
  }, [item, targets]);

  return (
    <DraggableDialog
      title={t("vault.moveTitle")}
      showActions
      showCancel
      loading={saving}
      disabled={targets.length === 0}
      okText="application:vault.moveBtn"
      onAccept={async () => {
        if (item && targets.length > 0) {
          await onSubmit(item, targetId);
        }
      }}
      dialogProps={{
        open: Boolean(item),
        onClose: () => !saving && onClose(),
        fullWidth: true,
        maxWidth: "xs",
      }}
    >
      <DialogContent>
        <Stack spacing={1.5} sx={{ mt: 0.5 }}>
          {targets.length === 0 ? (
            <Alert severity="info" variant="outlined">
              {t("vault.moveNoOtherFolders")}
            </Alert>
          ) : (
            <Box>
              <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
                {t("vault.moveTargetSelect")}
              </Typography>
              <DenseSelect
                fullWidth
                size="small"
                value={targetId}
                onChange={(e) => setTargetId(String(e.target.value))}
              >
                {targets.map((opt) => (
                  <SquareMenuItem key={opt.id || "__root__"} value={opt.id}>
                    {opt.label}
                  </SquareMenuItem>
                ))}
              </DenseSelect>
            </Box>
          )}
        </Stack>
      </DialogContent>
    </DraggableDialog>
  );
};

export const ChangePassphraseDialog: React.FC<{
  open: boolean;
  vault: VaultDTO;
  saving: boolean;
  onClose: () => void;
  onSubmit: (payload: {
    autoLockMinutes: number;
    newMasterKey?: CryptoKey;
    keyUpdate?: {
      kdf_algo: string;
      kdf_iterations: number;
      kdf_salt: string;
      wrapped_key_password: string;
    };
  }) => Promise<void>;
}> = ({ open, vault, saving, onClose, onSubmit }) => {
  const { t } = useTranslation("application");
  const [currentPw, setCurrentPw] = useState("");
  const [newPw, setNewPw] = useState("");
  const [confirmPw, setConfirmPw] = useState("");
  const [autoLockMins, setAutoLockMins] = useState<number>(vault.auto_lock_minutes || 15);
  const [err, setErr] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setCurrentPw("");
      setNewPw("");
      setConfirmPw("");
      setAutoLockMins(vault.auto_lock_minutes || 15);
      setErr(null);
    }
  }, [open, vault.auto_lock_minutes]);

  const strength = useMemo(() => evaluatePassphraseStrength(newPw), [newPw]);

  const handleConfirm = async () => {
    setErr(null);
    const wantsPasswordChange = Boolean(currentPw || newPw || confirmPw);
    if (!wantsPasswordChange) {
      await onSubmit({ autoLockMinutes: autoLockMins });
      return;
    }
    if (!currentPw) {
      setErr(t("vault.wrongPassphrase"));
      return;
    }
    if (!strength.lengthOk) {
      setErr(t("vault.passphraseTooShort"));
      return;
    }
    if (newPw !== confirmPw) {
      setErr(t("vault.passphraseMismatch"));
      return;
    }
    try {
      const res = await changeVaultPassword(currentPw, newPw, vault);
      await onSubmit({
        autoLockMinutes: autoLockMins,
        newMasterKey: res.masterKey,
        keyUpdate: res.keyUpdatePayload,
      });
    } catch (e) {
      if (e instanceof VaultCryptoError && e.code === "INVALID_PASSPHRASE") {
        setErr(t("vault.wrongPassphrase"));
      } else {
        setErr(e instanceof Error ? e.message : String(e));
      }
    }
  };

  return (
    <DraggableDialog
      title={t("vault.changePassphraseTitle")}
      showActions
      showCancel
      loading={saving}
      okText="application:vault.changePassphraseBtn"
      onAccept={handleConfirm}
      dialogProps={{
        open,
        onClose: () => !saving && onClose(),
        fullWidth: true,
        maxWidth: "xs",
      }}
    >
      <DialogContent>
        <Stack spacing={2} sx={{ mt: 0.5 }}>
          {err && <Alert severity="error">{err}</Alert>}

          <Box>
            <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.5 }}>
              {t("vault.autoLockLabel")}
            </Typography>
            <DenseSelect
              fullWidth
              size="small"
              value={autoLockMins}
              onChange={(e) => setAutoLockMins(Number(e.target.value))}
            >
              {AUTO_LOCK_OPTIONS.map((m) => (
                <SquareMenuItem key={m} value={m}>
                  {t("vault.autoLockOptionMinutes", { minutes: m })}
                </SquareMenuItem>
              ))}
            </DenseSelect>
          </Box>

          <Divider />

          <FilledTextField
            type="password"
            label={t("vault.currentPassphraseLabel")}
            value={currentPw}
            onChange={(e) => setCurrentPw(e.target.value)}
            fullWidth
            size="small"
            autoComplete="current-password"
          />
          <FilledTextField
            type="password"
            label={t("vault.newPassphraseLabel")}
            value={newPw}
            onChange={(e) => setNewPw(e.target.value)}
            fullWidth
            size="small"
            autoComplete="new-password"
          />
          {newPw.length > 0 && (
            <LinearProgress
              variant="determinate"
              value={(strength.score / 4) * 100}
              sx={{ height: 4, borderRadius: 2 }}
            />
          )}
          <FilledTextField
            type="password"
            label={t("vault.confirmNewPassphraseLabel")}
            value={confirmPw}
            onChange={(e) => setConfirmPw(e.target.value)}
            fullWidth
            size="small"
            autoComplete="new-password"
          />
        </Stack>
      </DialogContent>
    </DraggableDialog>
  );
};

export const SecurityInfoDialog: React.FC<{
  open: boolean;
  onClose: () => void;
}> = ({ open, onClose }) => {
  const { t } = useTranslation("application");
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);

  const rows = [
    t("vault.securityInfoAlgo"),
    t("vault.securityInfoKdf"),
    t("vault.securityInfoFormat"),
    t("vault.securityInfoStorage"),
    t("vault.securityInfoIsolation"),
    t("vault.securityInfoKeyLifetime"),
  ];

  return (
    <DraggableDialog
      title={
        <Stack direction="row" spacing={1} alignItems="center">
          <ShieldFilled fontSize="small" color="primary" />
          <span>{t("vault.securityInfoTitle")}</span>
        </Stack>
      }
      showActions
      showCancel
      hideOk
      cancelText="common:close"
      dialogProps={{
        open,
        onClose,
        fullWidth: true,
        maxWidth: "sm",
      }}
    >
      <DialogContent>
        <Stack spacing={1.25} sx={{ mt: 0.5 }}>
          {rows.map((text, i) => (
            <Box
              key={i}
              sx={{
                p: 1.5,
                borderRadius: "8px",
                bgcolor: tokens.surfaceSubtle,
                border: `1px solid ${tokens.border}`,
                display: "flex",
                gap: 1.25,
                alignItems: "flex-start",
              }}
            >
              <LockClosed sx={{ fontSize: 16, mt: 0.25, color: tokens.primary, flexShrink: 0 }} />
              <Typography variant="body2" sx={{ lineHeight: 1.55 }}>
                {text}
              </Typography>
            </Box>
          ))}
        </Stack>
      </DialogContent>
    </DraggableDialog>
  );
};

export const DestroyVaultDialog: React.FC<{
  open: boolean;
  destroying: boolean;
  onClose: () => void;
  onConfirmDestroy: () => Promise<void>;
}> = ({ open, destroying, onClose, onConfirmDestroy }) => {
  const { t } = useTranslation("application");
  const [checked, setChecked] = useState(false);

  useEffect(() => {
    if (open) {
      setChecked(false);
    }
  }, [open]);

  return (
    <DraggableDialog
      title={
        <Stack direction="row" spacing={1} alignItems="center" color="error.main">
          <Warning fontSize="small" />
          <span>{t("vault.destroyVaultTitle")}</span>
        </Stack>
      }
      showActions
      showCancel
      loading={destroying}
      disabled={!checked}
      okText="application:vault.destroyVaultBtn"
      onAccept={onConfirmDestroy}
      dialogProps={{
        open,
        onClose: () => !destroying && onClose(),
        fullWidth: true,
        maxWidth: "xs",
      }}
    >
      <DialogContent>
        <Stack spacing={1.5} sx={{ mt: 0.5 }}>
          <Alert severity="error" variant="outlined">
            {t("vault.destroyVaultWarning")}
          </Alert>
          <FormControlLabel
            control={<Checkbox checked={checked} onChange={(e) => setChecked(e.target.checked)} color="error" />}
            label={<Typography variant="body2">{t("vault.destroyVaultConfirmLabel")}</Typography>}
          />
        </Stack>
      </DialogContent>
    </DraggableDialog>
  );
};
