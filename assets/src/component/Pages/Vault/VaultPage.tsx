import {
  Alert,
  alpha,
  Box,
  Breadcrumbs,
  Button,
  Chip,
  Container,
  IconButton,
  LinearProgress,
  Link,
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
  useTheme,
} from "@mui/material";
import { useSnackbar } from "notistack";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { FileType } from "../../../api/explorer.ts";
import {
  fetchVaultItemBlob,
  sendCreateVaultFolder,
  sendDeleteVault,
  sendDeleteVaultItem,
  sendGetVault,
  sendListVaultItems,
  sendUpdateVaultItem,
  sendUpdateVaultKeys,
  sendUploadVaultItem,
  VaultDTO,
} from "../../../api/extVault.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { confirmOperation } from "../../../redux/thunks/dialog.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { sizeToString } from "../../../util";
import Nothing from "../../Common/Nothing.tsx";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import FileTypeIcon from "../../FileManager/Explorer/FileTypeIcon.tsx";
import { RadiusFrame } from "../../Frame/RadiusFrame.tsx";
import CloudArrowIUp from "../../Icons/CloudArrowIUp.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import Download from "../../Icons/Download.tsx";
import Edit from "../../Icons/Edit.tsx";
import Eye from "../../Icons/Eye.tsx";
import FolderAdd from "../../Icons/FolderAdd.tsx";
import FolderArrowRightOutlined from "../../Icons/FolderArrowRightOutlined.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import Info from "../../Icons/Info.tsx";
import LockClosed from "../../Icons/LockClosed.tsx";
import LockClosedKey from "../../Icons/LockClosedKey.tsx";
import ShieldFilled from "../../Icons/ShieldFilled.tsx";
import PageContainer from "../PageContainer.tsx";
import PageHeader from "../PageHeader.tsx";
import {
  decryptFilePNV1,
  decryptVaultMeta,
  encryptFilePNV1,
  encryptVaultMeta,
} from "./vaultCrypto.ts";
import {
  ChangePassphraseDialog,
  DestroyVaultDialog,
  MoveItemDialog,
  NewFolderDialog,
  RenameItemDialog,
  SecurityInfoDialog,
} from "./VaultDialogs.tsx";
import VaultLockedView from "./VaultLockedView.tsx";
import {
  classifyVaultPreviewKind,
  DecryptedVaultItem,
  extractFileExtension,
  formatAutoLockCountdown,
  resolvePreviewMimeType,
  sortDecryptedVaultItems,
  VaultBreadcrumb,
} from "./vaultLogic.ts";
import VaultPreviewDialog, { VaultPreviewPayload } from "./VaultPreviewDialog.tsx";
import VaultSetupView from "./VaultSetupView.tsx";

const MAX_INLINE_TEXT_PREVIEW_BYTES = 2 * 1024 * 1024;

const VaultPage: React.FC = () => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const { enqueueSnackbar } = useSnackbar();

  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const previewUrlRef = useRef<string | null>(null);
  const lastActivityRef = useRef<number>(Date.now());

  // Server metadata state (zero plaintext)
  const [loadingStatus, setLoadingStatus] = useState(true);
  const [vault, setVault] = useState<VaultDTO | null>(null);

  // Ephemeral in-memory-only master key (NEVER written to localStorage/sessionStorage/cookies)
  const [masterKey, setMasterKey] = useState<CryptoKey | null>(null);

  // Unlocked folder browsing state
  const [currentParentId, setCurrentParentId] = useState<string>("");
  const [breadcrumbs, setBreadcrumbs] = useState<VaultBreadcrumb[]>([]);
  const [items, setItems] = useState<DecryptedVaultItem[]>([]);
  const [itemsLoading, setItemsLoading] = useState(false);

  // Crypto / transfer progress state
  const [transferPhase, setTransferPhase] = useState<{ label: string; pct: number } | null>(null);
  const [dragActive, setDragActive] = useState(false);

  // Dialog states
  const [newFolderOpen, setNewFolderOpen] = useState(false);
  const [renamingItem, setRenamingItem] = useState<DecryptedVaultItem | null>(null);
  const [movingItem, setMovingItem] = useState<DecryptedVaultItem | null>(null);
  const [changePwOpen, setChangePwOpen] = useState(false);
  const [securityInfoOpen, setSecurityInfoOpen] = useState(false);
  const [destroyOpen, setDestroyOpen] = useState(false);
  const [dialogBusy, setDialogBusy] = useState(false);

  // Decrypted preview modal state
  const [preview, setPreview] = useState<VaultPreviewPayload | null>(null);

  // Auto-lock countdown display
  const [remainingMs, setRemainingMs] = useState<number>(0);

  const revokePreviewUrl = useCallback(() => {
    if (previewUrlRef.current) {
      URL.revokeObjectURL(previewUrlRef.current);
      previewUrlRef.current = null;
    }
  }, []);

  const closePreview = useCallback(() => {
    revokePreviewUrl();
    setPreview(null);
  }, [revokePreviewUrl]);

  const lockVault = useCallback(
    (showToast = false) => {
      closePreview();
      setMasterKey(null);
      setItems([]);
      setCurrentParentId("");
      setBreadcrumbs([]);
      setTransferPhase(null);
      setNewFolderOpen(false);
      setRenamingItem(null);
      setMovingItem(null);
      setChangePwOpen(false);
      if (showToast) {
        enqueueSnackbar(t("vault.vaultLockedToast"), { variant: "info", action: DefaultCloseAction });
      }
    },
    [closePreview, enqueueSnackbar, t],
  );

  // Clear ephemeral memory & revoke object URLs on unmount
  useEffect(() => {
    return () => {
      if (previewUrlRef.current) {
        URL.revokeObjectURL(previewUrlRef.current);
        previewUrlRef.current = null;
      }
      setMasterKey(null);
    };
  }, []);

  const refreshVaultStatus = useCallback(async () => {
    setLoadingStatus(true);
    try {
      const res = await dispatch(sendGetVault());
      setVault(res.exists && res.vault ? res.vault : null);
    } finally {
      setLoadingStatus(false);
    }
  }, [dispatch]);

  useEffect(() => {
    refreshVaultStatus();
  }, [refreshVaultStatus]);

  const loadDirectory = useCallback(
    async (key: CryptoKey, parentId: string) => {
      setItemsLoading(true);
      try {
        const res = await dispatch(sendListVaultItems(parentId));
        setVault((prev) =>
          prev
            ? {
                ...prev,
                used_bytes: res.used_bytes,
                quota_bytes: res.quota_bytes,
              }
            : prev,
        );
        const decrypted = await Promise.all(
          (res.items ?? []).map(async (raw): Promise<DecryptedVaultItem> => {
            try {
              const meta = await decryptVaultMeta(key, raw.encrypted_meta);
              return {
                ...raw,
                name: meta.name,
                mime: meta.mime,
                ext: meta.ext,
                origSize: meta.origSize,
              };
            } catch {
              return {
                ...raw,
                name: t("vault.metaDecryptError"),
                decryptError: true,
              };
            }
          }),
        );
        setItems(sortDecryptedVaultItems(decrypted));
        setCurrentParentId(res.parent_id || "");
      } finally {
        setItemsLoading(false);
      }
    },
    [dispatch, t],
  );

  // Idle auto-lock tracking while unlocked
  useEffect(() => {
    if (!masterKey || !vault) {
      setRemainingMs(0);
      return undefined;
    }
    const timeoutMs = Math.max(1, vault.auto_lock_minutes || 15) * 60_000;
    lastActivityRef.current = Date.now();
    setRemainingMs(timeoutMs);

    const markActive = () => {
      lastActivityRef.current = Date.now();
    };
    const events: Array<keyof WindowEventMap> = ["pointerdown", "keydown", "mousemove", "scroll"];
    for (const evt of events) {
      window.addEventListener(evt, markActive, { passive: true });
    }

    const timer = window.setInterval(() => {
      const elapsed = Date.now() - lastActivityRef.current;
      const rem = timeoutMs - elapsed;
      if (rem <= 0) {
        lockVault(true);
      } else {
        setRemainingMs(rem);
      }
    }, 1000);

    return () => {
      window.clearInterval(timer);
      for (const evt of events) {
        window.removeEventListener(evt, markActive);
      }
    };
  }, [masterKey, vault, lockVault]);

  const handleUnlocked = useCallback(
    async (key: CryptoKey, updatedVault?: VaultDTO) => {
      if (updatedVault) {
        setVault(updatedVault);
      }
      setMasterKey(key);
      setCurrentParentId("");
      setBreadcrumbs([]);
      await loadDirectory(key, "");
    },
    [loadDirectory],
  );

  const handleInitialized = useCallback(
    async (createdVault: VaultDTO, key: CryptoKey) => {
      setVault(createdVault);
      setMasterKey(key);
      setCurrentParentId("");
      setBreadcrumbs([]);
      await loadDirectory(key, "");
    },
    [loadDirectory],
  );

  const handleOpenFolder = async (folder: DecryptedVaultItem) => {
    if (!masterKey || !folder.is_folder) return;
    lastActivityRef.current = Date.now();
    setBreadcrumbs((prev) => [...prev, { id: folder.id, name: folder.name }]);
    await loadDirectory(masterKey, folder.id);
  };

  const handleNavigateBreadcrumb = async (targetIndex: number) => {
    if (!masterKey) return;
    lastActivityRef.current = Date.now();
    if (targetIndex < 0) {
      setBreadcrumbs([]);
      await loadDirectory(masterKey, "");
      return;
    }
    const next = breadcrumbs.slice(0, targetIndex + 1);
    setBreadcrumbs(next);
    await loadDirectory(masterKey, next[next.length - 1].id);
  };

  const handleCreateFolder = async (folderName: string) => {
    if (!masterKey) return;
    lastActivityRef.current = Date.now();
    setDialogBusy(true);
    try {
      const encMeta = await encryptVaultMeta(masterKey, { name: folderName });
      await dispatch(sendCreateVaultFolder(currentParentId, encMeta));
      setNewFolderOpen(false);
      await loadDirectory(masterKey, currentParentId);
    } finally {
      setDialogBusy(false);
    }
  };

  const handleUploadFiles = async (fileList: FileList | File[]) => {
    if (!masterKey || fileList.length === 0 || transferPhase) return;
    lastActivityRef.current = Date.now();
    const files = Array.from(fileList);
    let uploadedCount = 0;

    try {
      for (const file of files) {
        const metaPayload = {
          name: file.name,
          mime: file.type || resolvePreviewMimeType(file.name, file.type),
          ext: extractFileExtension(file.name),
          origSize: file.size,
        };
        const encMeta = await encryptVaultMeta(masterKey, metaPayload);

        setTransferPhase({
          label: t("vault.encryptingProgress", { name: file.name, pct: 0 }),
          pct: 0,
        });
        const encBlob = await encryptFilePNV1(masterKey, file, {
          onProgress: (done, total) => {
            const pct = total > 0 ? Math.round((done / total) * 100) : 100;
            setTransferPhase({
              label: t("vault.encryptingProgress", { name: file.name, pct }),
              pct,
            });
          },
        });

        setTransferPhase({
          label: t("vault.uploadingProgress", { name: file.name, pct: 0 }),
          pct: 0,
        });
        await dispatch(
          sendUploadVaultItem(currentParentId, encMeta, encBlob, (loaded, total) => {
            const pct = total && total > 0 ? Math.round((loaded / total) * 100) : 100;
            setTransferPhase({
              label: t("vault.uploadingProgress", { name: file.name, pct }),
              pct,
            });
          }),
        );
        uploadedCount++;
        lastActivityRef.current = Date.now();
      }
      enqueueSnackbar(t("vault.uploadSuccess", { count: uploadedCount }), {
        variant: "success",
        action: DefaultCloseAction,
      });
      await loadDirectory(masterKey, currentParentId);
    } finally {
      setTransferPhase(null);
      if (fileInputRef.current) {
        fileInputRef.current.value = "";
      }
    }
  };

  const decryptItemToBlob = async (item: DecryptedVaultItem): Promise<Blob> => {
    if (!masterKey) {
      throw new Error("Vault is locked");
    }
    lastActivityRef.current = Date.now();
    setTransferPhase({
      label: t("vault.decryptingProgress", { name: item.name }),
      pct: 30,
    });
    try {
      const cipherBlob = await dispatch(fetchVaultItemBlob(item.id));
      const mime = resolvePreviewMimeType(item.name, item.mime);
      const plainBlob = await decryptFilePNV1(masterKey, cipherBlob, {
        mime,
        onProgress: (done, total) => {
          const pct = total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 100;
          setTransferPhase({
            label: t("vault.decryptingProgress", { name: item.name }),
            pct,
          });
        },
      });
      return plainBlob;
    } finally {
      setTransferPhase(null);
    }
  };

  const handleDownloadItem = async (item: DecryptedVaultItem) => {
    if (item.is_folder) return;
    try {
      const plainBlob = await decryptItemToBlob(item);
      const url = URL.createObjectURL(plainBlob);
      try {
        const a = document.createElement("a");
        a.href = url;
        a.download = item.name;
        document.body.appendChild(a);
        a.click();
        document.body.removeChild(a);
        enqueueSnackbar(t("vault.downloadSuccess", { name: item.name }), {
          variant: "success",
          action: DefaultCloseAction,
        });
      } finally {
        URL.revokeObjectURL(url);
      }
    } catch {
      enqueueSnackbar(t("vault.previewFailed"), { variant: "error", action: DefaultCloseAction });
    }
  };

  const handlePreviewItem = async (item: DecryptedVaultItem) => {
    if (item.is_folder) return;
    try {
      const plainBlob = await decryptItemToBlob(item);
      const kind = classifyVaultPreviewKind(item.name, item.mime);
      revokePreviewUrl();

      if (kind === "markdown" || kind === "text") {
        const sliced =
          plainBlob.size > MAX_INLINE_TEXT_PREVIEW_BYTES
            ? plainBlob.slice(0, MAX_INLINE_TEXT_PREVIEW_BYTES)
            : plainBlob;
        const text = await sliced.text();
        setPreview({ item, kind, blobUrl: null, textContent: text });
        return;
      }

      if (kind === "unsupported") {
        setPreview({ item, kind, blobUrl: null, textContent: null });
        return;
      }

      const url = URL.createObjectURL(plainBlob);
      previewUrlRef.current = url;
      setPreview({ item, kind, blobUrl: url, textContent: null });
    } catch {
      enqueueSnackbar(t("vault.previewFailed"), { variant: "error", action: DefaultCloseAction });
    }
  };

  const handleRenameItem = async (item: DecryptedVaultItem, newName: string) => {
    if (!masterKey) return;
    lastActivityRef.current = Date.now();
    setDialogBusy(true);
    try {
      const nextMeta = {
        name: newName,
        mime: item.is_folder ? undefined : resolvePreviewMimeType(newName, item.mime),
        ext: item.is_folder ? undefined : extractFileExtension(newName),
        origSize: item.origSize,
      };
      const encMeta = await encryptVaultMeta(masterKey, nextMeta);
      await dispatch(sendUpdateVaultItem(item.id, { encrypted_meta: encMeta }));
      setRenamingItem(null);
      await loadDirectory(masterKey, currentParentId);
    } finally {
      setDialogBusy(false);
    }
  };

  const handleMoveItem = async (item: DecryptedVaultItem, targetParentId: string) => {
    if (!masterKey) return;
    lastActivityRef.current = Date.now();
    setDialogBusy(true);
    try {
      await dispatch(sendUpdateVaultItem(item.id, { parent_id: targetParentId }));
      setMovingItem(null);
      await loadDirectory(masterKey, currentParentId);
    } finally {
      setDialogBusy(false);
    }
  };

  const handleDeleteItem = (item: DecryptedVaultItem) => {
    if (!masterKey) return;
    const msg = item.is_folder
      ? t("vault.deleteFolderConfirm", { name: item.name })
      : t("vault.deleteItemConfirm", { name: item.name });
    dispatch(confirmOperation(msg)).then(async () => {
      lastActivityRef.current = Date.now();
      const res = await dispatch(sendDeleteVaultItem(item.id));
      enqueueSnackbar(t("vault.deletedToast", { count: res.deleted_count }), {
        variant: "success",
        action: DefaultCloseAction,
      });
      await loadDirectory(masterKey, currentParentId);
    });
  };

  const handleUpdatePassphraseAndSettings = async (payload: {
    autoLockMinutes: number;
    newMasterKey?: CryptoKey;
    keyUpdate?: {
      kdf_algo: string;
      kdf_iterations: number;
      kdf_salt: string;
      wrapped_key_password: string;
    };
  }) => {
    setDialogBusy(true);
    try {
      const res = await dispatch(
        sendUpdateVaultKeys({
          auto_lock_minutes: payload.autoLockMinutes,
          ...(payload.keyUpdate ?? {}),
        }),
      );
      if (res.vault) {
        setVault(res.vault);
      }
      if (payload.newMasterKey) {
        setMasterKey(payload.newMasterKey);
      }
      setChangePwOpen(false);
      enqueueSnackbar(t("vault.passphraseChangedToast"), { variant: "success", action: DefaultCloseAction });
    } finally {
      setDialogBusy(false);
    }
  };

  const handleConfirmDestroyVault = async () => {
    setDialogBusy(true);
    try {
      await dispatch(sendDeleteVault());
      setDestroyOpen(false);
      lockVault(false);
      setVault(null);
      enqueueSnackbar(t("vault.vaultDestroyed"), { variant: "success", action: DefaultCloseAction });
    } finally {
      setDialogBusy(false);
    }
  };

  const isUnlocked = Boolean(vault && masterKey);
  const siblingFolders = useMemo(() => items.filter((i) => i.is_folder), [items]);

  return (
    <PageContainer>
      <Container maxWidth="xl">
        <PageHeader
          title={t("vault.title")}
          secondaryAction={
            <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
              <Chip
                size="small"
                icon={<ShieldFilled sx={{ fontSize: "15px !important" }} />}
                label={t("vault.badgeZeroKnowledge")}
                sx={{
                  bgcolor: alpha(tokens.primary, 0.12),
                  color: tokens.primary,
                  fontWeight: 600,
                }}
              />
              <Chip
                size="small"
                variant="outlined"
                label={t("vault.badgeClientEncrypted")}
                sx={{ borderColor: tokens.borderStrong }}
              />
            </Stack>
          }
        />

        {loadingStatus ? (
          <Paper
            elevation={0}
            sx={{ p: 3, borderRadius: "12px", border: `1px solid ${tokens.border}`, bgcolor: tokens.surface }}
          >
            <Stack spacing={1.5}>
              <Skeleton variant="text" width="38%" height={32} />
              <Skeleton variant="rectangular" height={120} sx={{ borderRadius: "8px" }} />
            </Stack>
          </Paper>
        ) : !vault ? (
          <VaultSetupView onInitialized={handleInitialized} />
        ) : !isUnlocked ? (
          <VaultLockedView
            vault={vault}
            onUnlocked={handleUnlocked}
            onOpenDestroy={() => setDestroyOpen(true)}
          />
        ) : (
          <Stack spacing={2}>
            {/* Top Workspace Toolbar */}
            <Paper
              elevation={0}
              sx={{
                p: 2,
                borderRadius: "10px",
                border: `1px solid ${tokens.border}`,
                bgcolor: tokens.surface,
              }}
            >
              <Stack
                direction={{ xs: "column", md: "row" }}
                spacing={1.5}
                alignItems={{ xs: "flex-start", md: "center" }}
                justifyContent="space-between"
              >
                <Stack direction="row" spacing={1.25} alignItems="center" flexWrap="wrap">
                  <Typography variant="subtitle1" fontWeight={700}>
                    {vault.name}
                  </Typography>
                  <Chip
                    size="small"
                    variant="outlined"
                    label={t("vault.quotaUsage", { used: sizeToString(vault.used_bytes) })}
                    sx={{ height: 22, fontVariantNumeric: "tabular-nums" }}
                  />
                  <Chip
                    size="small"
                    icon={<LockClosed sx={{ fontSize: "13px !important" }} />}
                    label={t("vault.autoLockStatus", { countdown: formatAutoLockCountdown(remainingMs) })}
                    sx={{
                      height: 22,
                      fontVariantNumeric: "tabular-nums",
                      bgcolor: tokens.surfaceSubtle,
                    }}
                  />
                </Stack>

                <Stack direction="row" spacing={1} flexWrap="wrap">
                  <input
                    ref={fileInputRef}
                    type="file"
                    multiple
                    style={{ display: "none" }}
                    onChange={(e) => e.target.files && handleUploadFiles(e.target.files)}
                  />
                  <Button
                    variant="contained"
                    size="small"
                    disabled={Boolean(transferPhase)}
                    startIcon={<CloudArrowIUp fontSize="small" />}
                    onClick={() => fileInputRef.current?.click()}
                  >
                    {t("vault.uploadFilesBtn")}
                  </Button>
                  <Button
                    variant="outlined"
                    size="small"
                    disabled={Boolean(transferPhase)}
                    startIcon={<FolderAdd fontSize="small" />}
                    onClick={() => setNewFolderOpen(true)}
                  >
                    {t("vault.newFolderBtn")}
                  </Button>
                  <Button
                    variant="outlined"
                    size="small"
                    startIcon={<LockClosedKey fontSize="small" />}
                    onClick={() => setChangePwOpen(true)}
                  >
                    {t("vault.toolbarChangePassphrase")}
                  </Button>
                  <Button
                    variant="outlined"
                    size="small"
                    startIcon={<Info fontSize="small" />}
                    onClick={() => setSecurityInfoOpen(true)}
                  >
                    {t("vault.toolbarSecurityInfo")}
                  </Button>
                  <Button
                    variant="outlined"
                    size="small"
                    color="warning"
                    startIcon={<LockClosed fontSize="small" />}
                    onClick={() => lockVault(true)}
                  >
                    {t("vault.toolbarLockNow")}
                  </Button>
                </Stack>
              </Stack>
            </Paper>

            {/* Encrypted Workspace File Table + Dropzone */}
            <RadiusFrame
              withBorder
              onDragOver={(e: React.DragEvent) => {
                e.preventDefault();
                setDragActive(true);
              }}
              onDragLeave={() => setDragActive(false)}
              onDrop={(e: React.DragEvent) => {
                e.preventDefault();
                setDragActive(false);
                if (e.dataTransfer.files?.length > 0) {
                  handleUploadFiles(e.dataTransfer.files);
                }
              }}
              sx={{
                bgcolor: tokens.surface,
                borderColor: dragActive ? tokens.primary : tokens.border,
                borderStyle: dragActive ? "dashed" : "solid",
              }}
            >
              <Box
                sx={{
                  px: 2,
                  py: 1.25,
                  borderBottom: `1px solid ${tokens.border}`,
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "space-between",
                  flexWrap: "wrap",
                  gap: 1,
                }}
              >
                <Breadcrumbs separator="/">
                  {breadcrumbs.length === 0 ? (
                    <Typography variant="body2" fontWeight={600} color="text.primary">
                      {t("vault.rootBreadcrumb")}
                    </Typography>
                  ) : (
                    <Link
                      component="button"
                      variant="body2"
                      underline="hover"
                      onClick={() => handleNavigateBreadcrumb(-1)}
                    >
                      {t("vault.rootBreadcrumb")}
                    </Link>
                  )}
                  {breadcrumbs.map((bc, idx) =>
                    idx === breadcrumbs.length - 1 ? (
                      <Typography key={bc.id} variant="body2" fontWeight={600} color="text.primary">
                        {bc.name}
                      </Typography>
                    ) : (
                      <Link
                        key={bc.id}
                        component="button"
                        variant="body2"
                        underline="hover"
                        onClick={() => handleNavigateBreadcrumb(idx)}
                      >
                        {bc.name}
                      </Link>
                    ),
                  )}
                </Breadcrumbs>

                <Typography variant="caption" color="text.secondary">
                  {t("vault.dropHint")}
                </Typography>
              </Box>

              {transferPhase && (
                <Box sx={{ px: 2, py: 1, bgcolor: tokens.surfaceSubtle, borderBottom: `1px solid ${tokens.border}` }}>
                  <Stack direction="row" justifyContent="space-between" sx={{ mb: 0.5 }}>
                    <Typography variant="caption" fontWeight={600}>
                      {transferPhase.label}
                    </Typography>
                    <Typography variant="caption" sx={{ fontVariantNumeric: "tabular-nums" }}>
                      {transferPhase.pct}%
                    </Typography>
                  </Stack>
                  <LinearProgress variant="determinate" value={transferPhase.pct} />
                </Box>
              )}

              {itemsLoading && !transferPhase && <LinearProgress />}

              {items.length === 0 && !itemsLoading ? (
                <Box sx={{ py: 7, px: 2, textAlign: "center" }}>
                  <Nothing size={0.75} top={12} primary={t("vault.emptyTitle")} />
                  <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 1 }}>
                    {t("vault.emptyHint")}
                  </Typography>
                </Box>
              ) : (
                <TableContainer>
                  <Table size="small">
                    <TableHead>
                      <TableRow>
                        <TableCell>{t("vault.colName")}</TableCell>
                        <TableCell align="right">{t("vault.colOrigSize")}</TableCell>
                        <TableCell align="right">{t("vault.colCipherSize")}</TableCell>
                        <TableCell align="right">{t("vault.colUpdated")}</TableCell>
                        <TableCell align="right">{t("vault.colActions")}</TableCell>
                      </TableRow>
                    </TableHead>
                    <TableBody>
                      {items.map((item) => (
                        <TableRow
                          key={item.id}
                          hover
                          onClick={() => (item.is_folder ? handleOpenFolder(item) : handlePreviewItem(item))}
                          sx={{
                            cursor: "pointer",
                            "&:hover": { bgcolor: tokens.sageHover },
                          }}
                        >
                          <TableCell>
                            <Stack direction="row" spacing={1.25} alignItems="center">
                              {item.is_folder ? (
                                <FolderOutlined fontSize="small" color="action" />
                              ) : (
                                <FileTypeIcon name={item.name} fileType={FileType.file} sx={{ fontSize: 20 }} />
                              )}
                              <Typography
                                variant="body2"
                                fontWeight={item.is_folder ? 600 : 400}
                                color={item.decryptError ? "error.main" : "text.primary"}
                              >
                                {item.name}
                              </Typography>
                            </Stack>
                          </TableCell>
                          <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                            {item.is_folder
                              ? "-"
                              : item.origSize !== undefined
                                ? sizeToString(item.origSize)
                                : "-"}
                          </TableCell>
                          <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                            {item.is_folder ? "-" : sizeToString(item.cipher_size)}
                          </TableCell>
                          <TableCell align="right" sx={{ fontVariantNumeric: "tabular-nums" }}>
                            <TimeBadge variant="body2" datetime={new Date(item.updated_at).toISOString()} />
                          </TableCell>
                          <TableCell align="right" onClick={(e) => e.stopPropagation()}>
                            <Stack direction="row" spacing={0.25} justifyContent="flex-end">
                              {!item.is_folder && (
                                <>
                                  <Tooltip title={t("vault.actionPreview")}>
                                    <IconButton size="small" onClick={() => handlePreviewItem(item)}>
                                      <Eye fontSize="small" />
                                    </IconButton>
                                  </Tooltip>
                                  <Tooltip title={t("vault.actionDownload")}>
                                    <IconButton size="small" onClick={() => handleDownloadItem(item)}>
                                      <Download fontSize="small" />
                                    </IconButton>
                                  </Tooltip>
                                </>
                              )}
                              <Tooltip title={t("vault.actionRename")}>
                                <IconButton size="small" onClick={() => setRenamingItem(item)}>
                                  <Edit fontSize="small" />
                                </IconButton>
                              </Tooltip>
                              <Tooltip title={t("vault.actionMove")}>
                                <IconButton size="small" onClick={() => setMovingItem(item)}>
                                  <FolderArrowRightOutlined fontSize="small" />
                                </IconButton>
                              </Tooltip>
                              <Tooltip title={t("vault.actionDelete")}>
                                <IconButton size="small" color="error" onClick={() => handleDeleteItem(item)}>
                                  <DeleteOutlined fontSize="small" />
                                </IconButton>
                              </Tooltip>
                            </Stack>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </TableContainer>
              )}
            </RadiusFrame>

            <Alert severity="info" variant="outlined" icon={<LockClosed fontSize="small" />}>
              {t("vault.securityInfoKeyLifetime")}
            </Alert>
          </Stack>
        )}
      </Container>

      <NewFolderDialog
        open={newFolderOpen}
        saving={dialogBusy}
        onClose={() => setNewFolderOpen(false)}
        onSubmit={handleCreateFolder}
      />

      <RenameItemDialog
        item={renamingItem}
        saving={dialogBusy}
        onClose={() => setRenamingItem(null)}
        onSubmit={handleRenameItem}
      />

      <MoveItemDialog
        item={movingItem}
        currentParentId={currentParentId}
        siblingFolders={siblingFolders}
        parentChain={breadcrumbs}
        saving={dialogBusy}
        onClose={() => setMovingItem(null)}
        onSubmit={handleMoveItem}
      />

      {vault && (
        <ChangePassphraseDialog
          open={changePwOpen}
          vault={vault}
          saving={dialogBusy}
          onClose={() => setChangePwOpen(false)}
          onSubmit={handleUpdatePassphraseAndSettings}
        />
      )}

      <SecurityInfoDialog open={securityInfoOpen} onClose={() => setSecurityInfoOpen(false)} />

      <DestroyVaultDialog
        open={destroyOpen}
        destroying={dialogBusy}
        onClose={() => setDestroyOpen(false)}
        onConfirmDestroy={handleConfirmDestroyVault}
      />

      <VaultPreviewDialog preview={preview} onClose={closePreview} onDownload={handleDownloadItem} />
    </PageContainer>
  );
};

export default VaultPage;
