import { LoadingButton } from "@mui/lab";
import {
  Alert,
  Box,
  Button,
  Chip,
  Container,
  Divider,
  IconButton,
  LinearProgress,
  Paper,
  Skeleton,
  Stack,
  Tooltip,
  Typography,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useParams } from "react-router-dom";
import {
  CollectSubmissionReceipt,
  PublicFileRequestInfo,
  sendGetPublicCollect,
  sendUnlockPublicCollect,
  sendUploadPublicCollect,
} from "../../../api/extFileRequests.ts";
import { brandName } from "../../../brand.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import PageTitle from "../../../router/PageTitle.tsx";
import { copyToClipboard, sizeToString } from "../../../util";
import Logo from "../../Common/Logo.tsx";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import { DenseFilledTextField, SecondaryButton } from "../../Common/StyledComponents.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import CheckmarkCircleFilled from "../../Icons/CheckmarkCircleFilled.tsx";
import CloudArrowIUp from "../../Icons/CloudArrowIUp.tsx";
import CopyOutlined from "../../Icons/CopyOutlined.tsx";
import Dismiss from "../../Icons/Dismiss.tsx";
import DismissCircleFilled from "../../Icons/DismissCircleFilled.tsx";
import FolderArrowUp from "../../Icons/FolderArrowUp.tsx";
import LockClosed from "../../Icons/LockClosed.tsx";
import { computeRemainingUploads, validateQueuedCollectFile } from "./collectValidation.ts";

interface QueuedUploadItem {
  id: string;
  file: File;
  status: "pending" | "uploading" | "done" | "error";
  progress: number;
  error?: string;
  receipt?: CollectSubmissionReceipt;
}

const CollectPage = () => {
  const { token = "" } = useParams<{ token: string }>();
  const { t } = useTranslation();
  const theme = useTheme();
  const dispatch = useAppDispatch();
  const siteTitle = useAppSelector((state) => state.siteConfig.basic.config.title) || brandName;

  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const uploadLockRef = useRef(false);

  const [info, setInfo] = useState<PublicFileRequestInfo | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);

  const [passwordInput, setPasswordInput] = useState("");
  const [unlockedPassword, setUnlockedPassword] = useState("");
  const [unlocking, setUnlocking] = useState(false);

  const [submitterName, setSubmitterName] = useState("");
  const [submitterNote, setSubmitterNote] = useState("");

  const [isDraggingOver, setIsDraggingOver] = useState(false);
  const [queue, setQueue] = useState<QueuedUploadItem[]>([]);
  const [receipts, setReceipts] = useState<CollectSubmissionReceipt[]>([]);

  const fetchInfo = useCallback(
    async (pwd?: string) => {
      setLoading(true);
      setLoadError(null);
      try {
        const res = await dispatch(sendGetPublicCollect(token, pwd));
        setInfo(res);
      } catch (e: any) {
        setLoadError(e?.message || t("application:collect.loadFailed"));
      } finally {
        setLoading(false);
      }
    },
    [dispatch, t, token],
  );

  useEffect(() => {
    setUnlockedPassword("");
    setPasswordInput("");
    setQueue([]);
    setReceipts([]);
    if (token) {
      fetchInfo();
    }
  }, [fetchInfo, token]);

  const handleUnlock = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault();
      if (!passwordInput) return;
      setUnlocking(true);
      try {
        const res = await dispatch(sendUnlockPublicCollect(token, passwordInput));
        setUnlockedPassword(passwordInput);
        setInfo(res);
      } catch {
        // Error snackbar triggered in send
      } finally {
        setUnlocking(false);
      }
    },
    [dispatch, passwordInput, token],
  );

  const remainingSlots = useMemo(() => {
    if (!info) return null;
    if (typeof info.remaining_files === "number") {
      return Math.max(0, info.remaining_files);
    }
    return computeRemainingUploads(info.max_files, info.submitted_count, 0);
  }, [info]);

  const enqueueFiles = useCallback(
    (files: FileList | File[]) => {
      if (!info) return;
      const incoming = Array.from(files);
      if (incoming.length === 0) return;

      const activePendingCount = queue.filter((q) => q.status === "pending" || q.status === "uploading").length;
      let slotsLeft =
        remainingSlots === null ? null : Math.max(0, remainingSlots - activePendingCount);

      const accepted: QueuedUploadItem[] = [];
      for (const f of incoming) {
        const check = validateQueuedCollectFile(
          { name: f.name, size: f.size },
          {
            accepting_uploads: info.accepting_uploads,
            max_file_size: info.max_file_size,
            allowed_exts: info.allowed_exts,
          },
          slotsLeft,
        );
        if (!check.ok) {
          let errMsg = t("application:collect.validationFailed");
          if (check.reason === "not_accepting") errMsg = t("application:collect.closedOrExpired");
          else if (check.reason === "too_large")
            errMsg = t("application:collect.fileTooLarge", {
              name: f.name,
              max: sizeToString(info.max_file_size || 0),
            });
          else if (check.reason === "ext_not_allowed")
            errMsg = t("application:collect.extNotAllowed", {
              name: f.name,
              exts: (info.allowed_exts || []).join(", "),
            });
          else if (check.reason === "limit_reached") errMsg = t("application:collect.maxFilesReached");
          else if (check.reason === "invalid_name") errMsg = t("application:collect.invalidFileName");

          enqueueSnackbar(errMsg, { variant: "warning", action: DefaultCloseAction });
          continue;
        }
        if (slotsLeft !== null) {
          slotsLeft = Math.max(0, slotsLeft - 1);
        }
        accepted.push({
          id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
          file: f,
          status: "pending",
          progress: 0,
        });
      }

      if (accepted.length > 0) {
        setQueue((prev) => [...prev, ...accepted]);
      }
    },
    [info, queue, remainingSlots, t],
  );

  useEffect(() => {
    if (uploadLockRef.current || !info || !info.accepting_uploads) return;
    if (info.requires_password && !info.unlocked) return;

    const nextPending = queue.find((item) => item.status === "pending");
    if (!nextPending) return;

    uploadLockRef.current = true;
    const itemId = nextPending.id;

    const run = async () => {
      setQueue((prev) =>
        prev.map((q) => (q.id === itemId ? { ...q, status: "uploading", progress: 0, error: undefined } : q)),
      );

      const formData = new FormData();
      formData.append("file", nextPending.file);
      if (submitterName.trim()) {
        formData.append("submitter_name", submitterName.trim());
      }
      if (submitterNote.trim()) {
        formData.append("submitter_note", submitterNote.trim());
      }
      if (unlockedPassword) {
        formData.append("password", unlockedPassword);
      }

      try {
        const receipt = await dispatch(
          sendUploadPublicCollect(token, formData, unlockedPassword || undefined, (loaded, total) => {
            const pct = total && total > 0 ? Math.min(99, Math.round((loaded * 100) / total)) : 50;
            setQueue((prev) => prev.map((q) => (q.id === itemId ? { ...q, progress: pct } : q)));
          }),
        );
        setQueue((prev) =>
          prev.map((q) => (q.id === itemId ? { ...q, status: "done", progress: 100, receipt } : q)),
        );
        setReceipts((prev) => [receipt, ...prev]);
        setInfo((prev) => {
          if (!prev) return prev;
          const nextSubmitted = (prev.submitted_count ?? 0) + 1;
          const nextRemaining =
            typeof prev.remaining_files === "number" ? Math.max(0, prev.remaining_files - 1) : prev.remaining_files;
          const reached = prev.max_files ? nextSubmitted >= prev.max_files : prev.limit_reached;
          return {
            ...prev,
            submitted_count: nextSubmitted,
            remaining_files: nextRemaining,
            limit_reached: reached,
            accepting_uploads: prev.accepting_uploads && !reached,
          };
        });
      } catch (e: any) {
        const msg = e?.message || t("application:collect.uploadFailed");
        setQueue((prev) =>
          prev.map((q) => (q.id === itemId ? { ...q, status: "error", progress: 0, error: msg } : q)),
        );
        enqueueSnackbar(msg, { variant: "error", action: DefaultCloseAction });
      } finally {
        uploadLockRef.current = false;
      }
    };

    void run();
  }, [dispatch, info, queue, submitterName, submitterNote, t, token, unlockedPassword]);

  const handleDrop = useCallback(
    (e: React.DragEvent) => {
      e.preventDefault();
      e.stopPropagation();
      setIsDraggingOver(false);
      if (e.dataTransfer?.files?.length) {
        enqueueFiles(e.dataTransfer.files);
      }
    },
    [enqueueFiles],
  );

  const pageTitleText = info?.title
    ? `${info.title} · ${t("application:collect.pageTitleSuffix")}`
    : t("application:collect.pageTitleDefault");

  const unlockedAndOpen = !!info && (!info.requires_password || info.unlocked) && info.accepting_uploads;

  return (
    <Box
      sx={{
        minHeight: "100vh",
        height: "100vh",
        overflowY: "auto",
        bgcolor: theme.palette.background.default,
        py: { xs: 3, sm: 5 },
        px: 2,
      }}
    >
      <PageTitle title={pageTitleText} />

      <Container maxWidth="md">
        <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ mb: 3 }}>
          <Stack direction="row" spacing={1.5} alignItems="center">
            <Logo sx={{ height: 28, width: "auto" }} />
            <Typography variant="subtitle1" fontWeight={600} color="text.primary">
              {siteTitle}
            </Typography>
          </Stack>
          <Chip
            size="small"
            icon={<FolderArrowUp sx={{ fontSize: 16 }} />}
            label={t("application:collect.writeOnlyBadge")}
            variant="outlined"
            sx={{
              borderColor: theme.palette.divider,
              bgcolor: theme.palette.background.paper,
            }}
          />
        </Stack>

        <Paper
          elevation={0}
          sx={{
            p: { xs: 2.5, sm: 4 },
            borderRadius: 3,
            border: `1px solid ${theme.palette.divider}`,
            bgcolor: theme.palette.background.paper,
          }}
        >
          {loading ? (
            <Stack spacing={2}>
              <Skeleton variant="text" width="55%" height={40} />
              <Skeleton variant="text" width="80%" height={24} />
              <Skeleton variant="rounded" height={180} />
            </Stack>
          ) : loadError || !info ? (
            <Stack spacing={2} alignItems="center" sx={{ py: 5, textAlign: "center" }}>
              <DismissCircleFilled sx={{ fontSize: 48, color: "error.main" }} />
              <Typography variant="h6" fontWeight={600}>
                {t("application:collect.notFoundTitle")}
              </Typography>
              <Typography variant="body2" color="text.secondary" sx={{ maxWidth: 420 }}>
                {loadError || t("application:collect.notFoundDesc")}
              </Typography>
              <SecondaryButton onClick={() => fetchInfo(unlockedPassword || undefined)}>
                {t("application:fileManager.refresh")}
              </SecondaryButton>
            </Stack>
          ) : info.requires_password && !info.unlocked ? (
            <Box component="form" onSubmit={handleUnlock} sx={{ maxWidth: 420, mx: "auto", py: 3 }}>
              <Stack spacing={2.25} alignItems="center" textAlign="center">
                <Box
                  sx={{
                    width: 48,
                    height: 48,
                    borderRadius: 2.5,
                    bgcolor: theme.palette.action.hover,
                    color: theme.palette.primary.main,
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "center",
                  }}
                >
                  <LockClosed />
                </Box>
                <Typography variant="h5" fontWeight={600}>
                  {info.title}
                </Typography>
                {info.description && (
                  <Typography variant="body2" color="text.secondary">
                    {info.description}
                  </Typography>
                )}
                <Typography variant="body2" color="text.secondary">
                  {t("application:collect.passwordPrompt")}
                </Typography>
                <DenseFilledTextField
                  fullWidth
                  type="password"
                  autoFocus
                  label={t("application:fileRequests.passwordLabel")}
                  value={passwordInput}
                  onChange={(e) => setPasswordInput(e.target.value)}
                />
                <LoadingButton type="submit" fullWidth variant="contained" loading={unlocking} disabled={!passwordInput}>
                  {t("application:collect.unlockAction")}
                </LoadingButton>
              </Stack>
            </Box>
          ) : (
            <Stack spacing={3}>
              <Box>
                <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap sx={{ mb: 1 }}>
                  <Chip
                    size="small"
                    color={info.accepting_uploads ? "primary" : "default"}
                    label={
                      info.expired
                        ? t("application:fileRequests.statusExpired")
                        : info.limit_reached
                          ? t("application:fileRequests.statusLimitReached")
                          : info.accepting_uploads
                            ? t("application:collect.acceptingBadge")
                            : t("application:fileRequests.statusClosed")
                    }
                  />
                  {info.group_by_submitter && (
                    <Chip size="small" variant="outlined" label={t("application:collect.autoOrganizedBadge")} />
                  )}
                </Stack>
                <Typography variant="h5" fontWeight={600}>
                  {info.title}
                </Typography>
                {info.description && (
                  <Typography variant="body1" color="text.secondary" sx={{ mt: 1, whiteSpace: "pre-line" }}>
                    {info.description}
                  </Typography>
                )}
              </Box>

              <Box
                sx={{
                  p: 1.75,
                  borderRadius: 2,
                  bgcolor: theme.palette.background.default,
                  border: `1px solid ${theme.palette.divider}`,
                  fontVariantNumeric: "tabular-nums",
                }}
              >
                <Stack direction={{ xs: "column", sm: "row" }} spacing={2} divider={<Divider orientation="vertical" flexItem />}>
                  <Box sx={{ flex: 1 }}>
                    <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
                      {t("application:fileRequests.sizeLimit")}
                    </Typography>
                    <Typography variant="body2" fontWeight={600}>
                      {info.max_file_size && info.max_file_size > 0
                        ? sizeToString(info.max_file_size)
                        : t("application:fileRequests.unlimited")}
                    </Typography>
                  </Box>
                  <Box sx={{ flex: 1 }}>
                    <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
                      {t("application:collect.remainingSlots")}
                    </Typography>
                    <Typography variant="body2" fontWeight={600}>
                      {remainingSlots === null ? t("application:fileRequests.unlimited") : remainingSlots}
                    </Typography>
                  </Box>
                  <Box sx={{ flex: 1 }}>
                    <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
                      {t("application:fileRequests.expiry")}
                    </Typography>
                    <Typography variant="body2" fontWeight={600}>
                      {info.expires_at ? (
                        <TimeBadge datetime={info.expires_at} variant="body2" fontWeight={600} />
                      ) : (
                        t("application:fileRequests.neverExpires")
                      )}
                    </Typography>
                  </Box>
                </Stack>
                {info.allowed_exts && info.allowed_exts.length > 0 && (
                  <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap sx={{ mt: 1.5, pt: 1.5, borderTop: `1px solid ${theme.palette.divider}` }}>
                    <Typography variant="caption" color="text.secondary">
                      {t("application:collect.allowedFormats")}
                    </Typography>
                    {info.allowed_exts.map((ext) => (
                      <Chip key={ext} size="small" label={ext} variant="outlined" sx={{ height: 22 }} />
                    ))}
                  </Stack>
                )}
              </Box>

              {!info.accepting_uploads ? (
                <Alert severity="warning">
                  {info.expired
                    ? t("application:collect.expiredBanner")
                    : info.limit_reached
                      ? t("application:collect.maxFilesReached")
                      : t("application:collect.closedOrExpired")}
                </Alert>
              ) : (
                <>
                  <Stack direction={{ xs: "column", sm: "row" }} spacing={2}>
                    <DenseFilledTextField
                      fullWidth
                      label={t("application:collect.submitterNameLabel")}
                      placeholder={t("application:collect.submitterNamePlaceholder")}
                      value={submitterName}
                      onChange={(e) => setSubmitterName(e.target.value)}
                    />
                    <DenseFilledTextField
                      fullWidth
                      label={t("application:collect.submitterNoteLabel")}
                      placeholder={t("application:collect.submitterNotePlaceholder")}
                      value={submitterNote}
                      onChange={(e) => setSubmitterNote(e.target.value)}
                    />
                  </Stack>

                  <Box
                    onDragOver={(e) => {
                      e.preventDefault();
                      e.stopPropagation();
                      if (!isDraggingOver) setIsDraggingOver(true);
                    }}
                    onDragLeave={(e) => {
                      e.preventDefault();
                      e.stopPropagation();
                      setIsDraggingOver(false);
                    }}
                    onDrop={handleDrop}
                    onClick={() => unlockedAndOpen && fileInputRef.current?.click()}
                    role="button"
                    tabIndex={0}
                    onKeyDown={(e) => {
                      if ((e.key === "Enter" || e.key === " ") && unlockedAndOpen) {
                        e.preventDefault();
                        fileInputRef.current?.click();
                      }
                    }}
                    sx={{
                      p: { xs: 3, sm: 5 },
                      borderRadius: 2.5,
                      border: `1.5px dashed ${
                        isDraggingOver ? theme.palette.primary.main : theme.palette.divider
                      }`,
                      bgcolor: isDraggingOver ? theme.palette.action.hover : theme.palette.background.default,
                      textAlign: "center",
                      cursor: unlockedAndOpen ? "pointer" : "default",
                      transition: "background-color 160ms ease, border-color 160ms ease",
                      "&:hover": unlockedAndOpen
                        ? {
                            borderColor: theme.palette.primary.main,
                            bgcolor: theme.palette.action.hover,
                          }
                        : undefined,
                    }}
                  >
                    <input
                      ref={fileInputRef}
                      type="file"
                      multiple
                      hidden
                      accept={info.allowed_exts?.length ? info.allowed_exts.join(",") : undefined}
                      onChange={(e) => {
                        if (e.target.files) {
                          enqueueFiles(e.target.files);
                        }
                        e.target.value = "";
                      }}
                    />
                    <CloudArrowIUp sx={{ fontSize: 44, color: theme.palette.primary.main, mb: 1.25 }} />
                    <Typography variant="subtitle1" fontWeight={600}>
                      {t("application:collect.dropzoneTitle")}
                    </Typography>
                    <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5, mb: 2 }}>
                      {t("application:collect.dropzoneSubtitle")}
                    </Typography>
                    <Button
                      variant="contained"
                      onClick={(e) => {
                        e.stopPropagation();
                        fileInputRef.current?.click();
                      }}
                    >
                      {t("application:collect.selectFilesButton")}
                    </Button>
                  </Box>
                </>
              )}

              {queue.length > 0 && (
                <Stack spacing={1.25}>
                  <Typography variant="subtitle2" fontWeight={600}>
                    {t("application:collect.uploadQueueTitle")}
                  </Typography>
                  {queue.map((item) => (
                    <Box
                      key={item.id}
                      sx={{
                        p: 1.5,
                        borderRadius: 2,
                        border: `1px solid ${theme.palette.divider}`,
                        bgcolor: theme.palette.background.default,
                        fontVariantNumeric: "tabular-nums",
                      }}
                    >
                      <Stack direction="row" spacing={1.5} alignItems="center" justifyContent="space-between">
                        <Box sx={{ minWidth: 0, flex: 1 }}>
                          <Typography variant="body2" fontWeight={600} noWrap>
                            {item.file.name}
                          </Typography>
                          <Typography variant="caption" color={item.status === "error" ? "error" : "text.secondary"}>
                            {sizeToString(item.file.size)} ·{" "}
                            {item.status === "done"
                              ? t("application:collect.statusDone")
                              : item.status === "uploading"
                                ? `${item.progress}%`
                                : item.status === "error"
                                  ? item.error
                                  : t("application:collect.statusPending")}
                          </Typography>
                        </Box>
                        {item.status === "done" && <CheckmarkCircleFilled sx={{ color: "primary.main" }} fontSize="small" />}
                        {item.status === "error" && (
                          <Stack direction="row" spacing={0.5} alignItems="center">
                            <SecondaryButton
                              size="small"
                              onClick={() =>
                                setQueue((prev) =>
                                  prev.map((q) => (q.id === item.id ? { ...q, status: "pending", error: undefined } : q)),
                                )
                              }
                            >
                              {t("application:collect.retry")}
                            </SecondaryButton>
                            <IconButton
                              size="small"
                              onClick={() => setQueue((prev) => prev.filter((q) => q.id !== item.id))}
                            >
                              <Dismiss fontSize="small" />
                            </IconButton>
                          </Stack>
                        )}
                      </Stack>
                      {item.status === "uploading" && (
                        <LinearProgress
                          variant="determinate"
                          value={item.progress}
                          sx={{
                            mt: 1,
                            height: 6,
                            borderRadius: 3,
                            bgcolor: theme.palette.action.hover,
                            "& .MuiLinearProgress-bar": {
                              bgcolor: theme.palette.primary.main,
                            },
                          }}
                        />
                      )}
                    </Box>
                  ))}
                </Stack>
              )}

              {receipts.length > 0 && (
                <Stack spacing={1.25}>
                  <Divider />
                  <Typography variant="subtitle2" fontWeight={600}>
                    {t("application:collect.receiptsTitle")}
                  </Typography>
                  {receipts.map((rec) => (
                    <Box
                      key={rec.receipt_id}
                      sx={{
                        p: 1.75,
                        borderRadius: 2,
                        border: `1px solid ${theme.palette.primary.main}`,
                        bgcolor: theme.palette.background.default,
                        fontVariantNumeric: "tabular-nums",
                      }}
                    >
                      <Stack direction="row" spacing={1.5} alignItems="center" justifyContent="space-between">
                        <Stack direction="row" spacing={1.25} alignItems="center" sx={{ minWidth: 0 }}>
                          <CheckmarkCircleFilled sx={{ color: "primary.main", flexShrink: 0 }} fontSize="small" />
                          <Box sx={{ minWidth: 0 }}>
                            <Typography variant="body2" fontWeight={600} noWrap>
                              {rec.file_name}
                            </Typography>
                            <Typography variant="caption" color="text.secondary">
                              {t("application:collect.receiptIdLabel", { id: rec.receipt_id })} ·{" "}
                              {sizeToString(rec.file_size)}
                              {rec.submitter_name ? ` · ${rec.submitter_name}` : ""}
                            </Typography>
                          </Box>
                        </Stack>
                        <Tooltip title={t("application:fileManager.copyToClipboard")}>
                          <IconButton size="small" onClick={() => copyToClipboard(rec.receipt_id)}>
                            <CopyOutlined fontSize="small" />
                          </IconButton>
                        </Tooltip>
                      </Stack>
                    </Box>
                  ))}
                </Stack>
              )}

              <Typography variant="caption" color="text.secondary" sx={{ textAlign: "center", pt: 1 }}>
                {t("application:collect.privacyNote")}
              </Typography>
            </Stack>
          )}
        </Paper>
      </Container>
    </Box>
  );
};

export default CollectPage;
