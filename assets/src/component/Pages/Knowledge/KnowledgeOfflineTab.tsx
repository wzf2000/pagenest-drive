import {
  CloudDoneOutlined,
  CloudDownloadOutlined,
  DeleteOutlineRounded,
  SyncOutlined,
} from "@mui/icons-material";
import {
  alpha,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  IconButton,
  LinearProgress,
  Paper,
  Stack,
  Tooltip,
  Typography,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import React, { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { getFileEntityUrl } from "../../../api/api.ts";
import type { StarredFileItemDTO } from "../../../api/extStars.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { getFileLinkedUri } from "../../../util";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import Open from "../../Icons/Open.tsx";
import { countPendingSyncItems, OFFLINE_SYNC_QUEUE_EVENT } from "../../Viewers/offlineQueue.ts";
import {
  batchCacheDocumentsForOffline,
  clearAllOfflineDocuments,
  computeOfflinePackSummary,
  estimateOfflineStorageQuota,
  formatOfflineBytes,
  hydrateOfflineManifestFromIDB,
  isOfflineCacheSupported,
  isVaultPath,
  listOfflineDocuments,
  OFFLINE_MANIFEST_EVENT,
  type OfflineBatchProgress,
  type OfflineCachedDocMeta,
  removeOfflineDocument,
  resolveOfflineReadingKind,
} from "../../Viewers/offlineReadingCache.ts";
import { flushAllOfflineSyncQueues } from "../../Viewers/readingSync.ts";
import { formatReadingKindLabel } from "./knowledgeLogic.ts";

export interface KnowledgeOfflineTabProps {
  starredFiles: StarredFileItemDTO[];
  onOpenFile: (params: { fileUri?: string; virtualPath?: string; name?: string }) => void;
  onLocateFolder: (params: { parentUri?: string; virtualPath?: string; fileUri?: string }) => void;
}

const KnowledgeOfflineTab: React.FC<KnowledgeOfflineTabProps> = ({
  starredFiles,
  onOpenFile,
  onLocateFolder,
}) => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const mode = theme.palette.mode;
  const tokens = useMemo(() => getPageNestTokens(mode), [mode]);

  const supported = isOfflineCacheSupported();
  const [docs, setDocs] = useState<OfflineCachedDocMeta[]>(() => listOfflineDocuments());
  const [quotaBytes, setQuotaBytes] = useState<number | null>(null);
  const [kindFilter, setKindFilter] = useState<"all" | "markdown" | "pdf" | "epub">("all");
  const [batchProgress, setBatchProgress] = useState<OfflineBatchProgress | null>(null);
  const [syncingQueue, setSyncingQueue] = useState(false);
  const [pendingCounts, setPendingCounts] = useState(() => countPendingSyncItems());
  const [clearConfirmOpen, setClearConfirmOpen] = useState(false);

  const refreshState = useCallback(async () => {
    setDocs(listOfflineDocuments());
    setPendingCounts(countPendingSyncItems());
    const est = await estimateOfflineStorageQuota();
    setQuotaBytes(est.quotaBytes);
  }, []);

  useEffect(() => {
    void hydrateOfflineManifestFromIDB().then(() => {
      void refreshState();
    });
    const onManifest = () => {
      setDocs(listOfflineDocuments());
    };
    const onQueue = () => {
      setPendingCounts(countPendingSyncItems());
    };
    window.addEventListener(OFFLINE_MANIFEST_EVENT, onManifest);
    window.addEventListener(OFFLINE_SYNC_QUEUE_EVENT, onQueue);
    return () => {
      window.removeEventListener(OFFLINE_MANIFEST_EVENT, onManifest);
      window.removeEventListener(OFFLINE_SYNC_QUEUE_EVENT, onQueue);
    };
  }, [refreshState]);

  const summary = useMemo(() => computeOfflinePackSummary(docs, quotaBytes), [docs, quotaBytes]);
  const eligibleStarred = useMemo(
    () => starredFiles.filter((f) => resolveOfflineReadingKind(f.name, f.type) !== null && !isVaultPath(f.path)),
    [starredFiles],
  );
  const filteredDocs = useMemo(
    () => (kindFilter === "all" ? docs : docs.filter((d) => d.kind === kindFilter)),
    [docs, kindFilter],
  );

  const handleBatchCacheStarred = useCallback(async () => {
    if (!supported || batchProgress || eligibleStarred.length === 0) return;
    const finalState = await batchCacheDocumentsForOffline(
      eligibleStarred,
      async (file) => {
        const res = await dispatch(getFileEntityUrl({ uris: [getFileLinkedUri(file)] }));
        return res?.urls?.[0]?.url ?? "";
      },
      (progress) => setBatchProgress(progress),
    );
    await refreshState();
    setTimeout(() => setBatchProgress(null), 900);
    enqueueSnackbar({
      message: t("offlinePack.batchDoneToast", {
        defaultValue: "Cached {{saved}} document(s){{failedSuffix}}",
        saved: finalState.saved,
        failedSuffix: finalState.failed > 0 ? ` (${finalState.failed} failed)` : "",
      }),
      variant: finalState.failed > 0 ? "warning" : "success",
    });
  }, [batchProgress, dispatch, eligibleStarred, refreshState, supported, t]);

  const handleRemoveOne = useCallback(
    async (fileId: string) => {
      await removeOfflineDocument(fileId);
      await refreshState();
      enqueueSnackbar({
        message: t("offlinePack.removedToast", { defaultValue: "Removed from offline reading pack" }),
        variant: "success",
      });
    },
    [refreshState, t],
  );

  const handleClearAll = useCallback(async () => {
    setClearConfirmOpen(false);
    await clearAllOfflineDocuments();
    await refreshState();
    enqueueSnackbar({
      message: t("offlinePack.clearedToast", { defaultValue: "Offline reading pack cleared" }),
      variant: "success",
    });
  }, [refreshState, t]);

  const handleFlushQueue = useCallback(async () => {
    if (syncingQueue) return;
    setSyncingQueue(true);
    try {
      const res = await flushAllOfflineSyncQueues();
      setPendingCounts(countPendingSyncItems());
      enqueueSnackbar({
        message: t("offlinePack.flushedToast", {
          defaultValue: "Synced {{progress}} progress update(s) and {{annotations}} annotation(s)",
          progress: res.progress,
          annotations: res.annotations,
        }),
        variant: "success",
      });
    } finally {
      setSyncingQueue(false);
    }
  }, [syncingQueue, t]);

  const kindAccent = (kind: string) => {
    if (kind === "pdf") return mode === "dark" ? "#73A9C6" : "#34627A";
    if (kind === "epub") return mode === "dark" ? "#D29B78" : "#8C5A3C";
    return tokens.primary;
  };

  return (
    <Stack spacing={2.5}>
      {/* Summary & Quota Card */}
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
          <Box sx={{ minWidth: 0, flex: 1 }}>
            <Stack direction="row" spacing={1} alignItems="center" sx={{ mb: 0.75, flexWrap: "wrap", rowGap: 0.5 }}>
              <CloudDoneOutlined fontSize="small" sx={{ color: tokens.primary }} />
              <Typography variant="subtitle1" fontWeight={600}>
                {t("offlinePack.title", { defaultValue: "Offline Reading Pack" })}
              </Typography>
              <Chip
                size="small"
                variant="outlined"
                label={`${summary.count} · ${formatOfflineBytes(summary.totalBytes)}`}
                sx={{ fontVariantNumeric: "tabular-nums" }}
              />
            </Stack>
            <Typography variant="body2" color="text.secondary">
              {t("offlinePack.subtitle", {
                defaultValue:
                  "Keep Markdown, PDF, and EPUB documents in local browser storage for instant offline reading. Zero-knowledge vault items are never cached.",
              })}
            </Typography>
          </Box>

          <Stack direction="row" spacing={1} sx={{ flexWrap: "wrap", rowGap: 1 }}>
            <Button
              variant="contained"
              size="small"
              disableElevation
              startIcon={<CloudDownloadOutlined fontSize="small" />}
              disabled={!supported || Boolean(batchProgress) || eligibleStarred.length === 0}
              onClick={() => void handleBatchCacheStarred()}
              sx={{ textTransform: "none" }}
            >
              {t("offlinePack.cacheAllStarred", {
                defaultValue: "Cache All Starred Docs ({{count}})",
                count: eligibleStarred.length,
              })}
            </Button>
            {pendingCounts.total > 0 && (
              <Button
                variant="outlined"
                size="small"
                startIcon={<SyncOutlined fontSize="small" />}
                disabled={syncingQueue}
                onClick={() => void handleFlushQueue()}
                sx={{ textTransform: "none" }}
              >
                {t("offlinePack.syncQueueAction", {
                  defaultValue: "Sync Pending ({{count}})",
                  count: pendingCounts.total,
                })}
              </Button>
            )}
            <Button
              variant="outlined"
              color="error"
              size="small"
              startIcon={<DeleteOutlineRounded fontSize="small" />}
              disabled={docs.length === 0 || Boolean(batchProgress)}
              onClick={() => setClearConfirmOpen(true)}
              sx={{ textTransform: "none" }}
            >
              {t("offlinePack.clearAll", { defaultValue: "Clear All" })}
            </Button>
          </Stack>
        </Stack>

        {/* Quota ratio meter */}
        <Box sx={{ mt: 2 }}>
          <Stack direction="row" justifyContent="space-between" alignItems="center" sx={{ mb: 0.75, flexWrap: "wrap", gap: 0.5 }}>
            <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
              {summary.quotaBytes
                ? t("offlinePack.quotaRatio", {
                    defaultValue: "Local Pack Size: {{used}} of {{quota}} browser quota ({{percent}}%)",
                    used: formatOfflineBytes(summary.totalBytes),
                    quota: formatOfflineBytes(summary.quotaBytes),
                    percent: summary.usagePercent,
                  })
                : t("offlinePack.quotaUnknown", {
                    defaultValue: "Local Pack Size: {{used}}",
                    used: formatOfflineBytes(summary.totalBytes),
                  })}
            </Typography>
            <Stack direction="row" spacing={0.75} alignItems="center">
              <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                MD {summary.byKind.markdown}
              </Typography>
              <Box sx={{ width: "1px", height: 12, bgcolor: tokens.borderStrong }} />
              <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                PDF {summary.byKind.pdf}
              </Typography>
              <Box sx={{ width: "1px", height: 12, bgcolor: tokens.borderStrong }} />
              <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                EPUB {summary.byKind.epub}
              </Typography>
            </Stack>
          </Stack>
          <LinearProgress
            variant="determinate"
            value={summary.quotaBytes ? Math.max(summary.totalBytes > 0 ? 1 : 0, Math.min(100, summary.usagePercent)) : 0}
            sx={{
              height: 6,
              borderRadius: 999,
              bgcolor: alpha(tokens.primary, 0.12),
              "& .MuiLinearProgress-bar": {
                borderRadius: 999,
                bgcolor: tokens.primary,
              },
            }}
          />
        </Box>

        {/* Live batch progress bar */}
        {batchProgress && (
          <Box sx={{ mt: 2, pt: 1.5, borderTop: `1px solid ${tokens.border}` }}>
            <Stack direction="row" justifyContent="space-between" sx={{ mb: 0.5 }}>
              <Typography variant="caption" fontWeight={600}>
                {batchProgress.currentName
                  ? t("offlinePack.cachingProgressItem", {
                      defaultValue: "Caching {{name}}…",
                      name: batchProgress.currentName,
                    })
                  : t("offlinePack.cachingDone", { defaultValue: "Finished caching starred documents" })}
              </Typography>
              <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                {batchProgress.done} / {batchProgress.total}
              </Typography>
            </Stack>
            <LinearProgress
              variant="determinate"
              value={batchProgress.total > 0 ? Math.round((batchProgress.done / batchProgress.total) * 100) : 100}
              sx={{ height: 6, borderRadius: 999 }}
            />
          </Box>
        )}
      </Paper>

      {/* Filter bar */}
      <Stack direction="row" spacing={1} alignItems="center" sx={{ flexWrap: "wrap", rowGap: 1 }}>
        {(["all", "markdown", "pdf", "epub"] as const).map((kind) => {
          const active = kindFilter === kind;
          const label =
            kind === "all"
              ? `${t("offlinePack.filterAll", { defaultValue: "All" })} (${docs.length})`
              : `${formatReadingKindLabel(kind)} (${summary.byKind[kind]})`;
          return (
            <Chip
              key={kind}
              size="small"
              label={label}
              clickable
              onClick={() => setKindFilter(kind)}
              variant={active ? "filled" : "outlined"}
              color={active ? "primary" : "default"}
              sx={{ fontVariantNumeric: "tabular-nums" }}
            />
          );
        })}
      </Stack>

      {/* Cached items list */}
      {!supported ? (
        <Paper
          elevation={0}
          sx={{
            p: 4,
            textAlign: "center",
            borderRadius: 2.5,
            border: `1px dashed ${tokens.borderStrong}`,
            bgcolor: tokens.surface,
          }}
        >
          <Typography variant="body2" color="text.secondary">
            {t("offlinePack.unsupportedBrowser", {
              defaultValue: "Cache Storage is unavailable in this browser context.",
            })}
          </Typography>
        </Paper>
      ) : filteredDocs.length === 0 ? (
        <Paper
          elevation={0}
          sx={{
            py: 5,
            px: 3,
            textAlign: "center",
            borderRadius: 2.5,
            border: `1px dashed ${tokens.borderStrong}`,
            bgcolor: tokens.surface,
          }}
        >
          <Typography variant="body2" color="text.secondary">
            {t("offlinePack.emptyState", {
              defaultValue:
                "No offline documents cached yet. Use the context menu on any Markdown, PDF, or EPUB file, toggle Offline in a reader, or cache all starred documents above.",
            })}
          </Typography>
        </Paper>
      ) : (
        <Paper
          elevation={0}
          sx={{
            borderRadius: 2.5,
            border: `1px solid ${tokens.border}`,
            bgcolor: tokens.surface,
            overflow: "hidden",
          }}
        >
          {filteredDocs.map((doc, idx) => {
            const accent = kindAccent(doc.kind);
            return (
              <Stack
                key={doc.fileId}
                direction={{ xs: "column", sm: "row" }}
                alignItems={{ xs: "flex-start", sm: "center" }}
                justifyContent="space-between"
                spacing={1}
                sx={{
                  px: { xs: 1.75, sm: 2.25 },
                  py: 1.35,
                  borderTop: idx > 0 ? `1px solid ${tokens.border}` : "none",
                  "&:hover": { bgcolor: tokens.sageHover },
                }}
              >
                <Stack
                  direction="row"
                  spacing={1.25}
                  alignItems="center"
                  sx={{ minWidth: 0, width: "100%", maxWidth: "100%", overflow: "hidden", flex: { sm: 1 }, cursor: "pointer" }}
                  onClick={() => onOpenFile({ fileUri: doc.path, name: doc.name })}
                >
                  <Chip
                    size="small"
                    label={formatReadingKindLabel(doc.kind)}
                    sx={{
                      height: 20,
                      fontSize: "0.68rem",
                      fontWeight: 700,
                      bgcolor: alpha(accent, 0.14),
                      color: accent,
                      flexShrink: 0,
                    }}
                  />
                  <Box sx={{ minWidth: 0, flex: 1, overflow: "hidden" }}>
                    <Typography variant="body2" fontWeight={600} noWrap>
                      {doc.name}
                    </Typography>
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      noWrap
                      sx={{
                        display: "block",
                        fontFamily: "monospace",
                        overflow: "hidden",
                        textOverflow: "ellipsis",
                        whiteSpace: "nowrap",
                      }}
                    >
                      {doc.path}
                    </Typography>
                  </Box>
                </Stack>

                <Stack
                  direction="row"
                  spacing={1.25}
                  alignItems="center"
                  flexShrink={0}
                  sx={{ alignSelf: { xs: "flex-end", sm: "center" } }}
                >
                  <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                    {formatOfflineBytes(doc.size)}
                  </Typography>
                  <Typography
                    variant="caption"
                    color="text.secondary"
                    sx={{ display: { xs: "none", md: "block" }, fontVariantNumeric: "tabular-nums" }}
                  >
                    {new Date(doc.savedAt).toLocaleString()}
                  </Typography>
                  <Tooltip title={t("knowledge.openDocument", { defaultValue: "Open" })}>
                    <IconButton size="small" onClick={() => onOpenFile({ fileUri: doc.path, name: doc.name })}>
                      <Open fontSize="small" />
                    </IconButton>
                  </Tooltip>
                  <Tooltip title={t("knowledge.locateFolder", { defaultValue: "Locate" })}>
                    <IconButton size="small" onClick={() => onLocateFolder({ fileUri: doc.path })}>
                      <FolderOutlined fontSize="small" />
                    </IconButton>
                  </Tooltip>
                  <Tooltip title={t("offlinePack.menuRemove", { defaultValue: "Remove Offline Cache" })}>
                    <IconButton size="small" color="error" onClick={() => void handleRemoveOne(doc.fileId)}>
                      <DeleteOutlineRounded fontSize="small" />
                    </IconButton>
                  </Tooltip>
                </Stack>
              </Stack>
            );
          })}
        </Paper>
      )}

      <Dialog open={clearConfirmOpen} onClose={() => setClearConfirmOpen(false)} maxWidth="xs" fullWidth>
        <DialogTitle>{t("offlinePack.clearConfirmTitle", { defaultValue: "Clear offline reading pack?" })}</DialogTitle>
        <DialogContent>
          <Typography variant="body2" color="text.secondary">
            {t("offlinePack.clearConfirmDesc", {
              defaultValue:
                "All locally cached documents will be removed from this browser. Original files in your Drive will remain untouched.",
            })}
          </Typography>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setClearConfirmOpen(false)}>
            {t("common:cancel", { defaultValue: "Cancel" })}
          </Button>
          <Button color="error" variant="contained" disableElevation onClick={() => void handleClearAll()}>
            {t("offlinePack.clearAll", { defaultValue: "Clear All" })}
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
};

export default KnowledgeOfflineTab;
