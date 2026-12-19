import {
  alpha,
  Box,
  Button,
  Chip,
  DialogContent,
  Drawer,
  IconButton,
  Paper,
  Stack,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import { useCallback, useContext, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { getFileEntityUrl } from "../../../api/api.ts";
import {
  FileCommentDTO,
  sendDeletePublicSharePick,
  sendGetPublicShareReview,
  sendUpsertPublicSharePick,
} from "../../../api/extCollaboration.ts";
import { FileResponse, FileType } from "../../../api/explorer.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { downloadSingleFile } from "../../../redux/thunks/download.ts";
import { loadFileThumb } from "../../../redux/thunks/file.ts";
import { navigateToPath } from "../../../redux/thunks/filemanager.ts";
import { openViewers } from "../../../redux/thunks/viewer.ts";
import SessionManager from "../../../session";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { fileExtension, sizeToString } from "../../../util";
import CrUri from "../../../util/uri.ts";
import { FilledTextField } from "../../Common/StyledComponents.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import CommentMultiple from "../../Icons/CommentMultiple.tsx";
import Download from "../../Icons/Download.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import ImageOutlined from "../../Icons/ImageOutlined.tsx";
import StarFilled from "../../Icons/StarFilled.tsx";
import StarOutlined from "../../Icons/StarOutlined.tsx";
import { FileManagerIndex } from "../FileManager.tsx";
import { FmIndexContext } from "../FmIndexContext.tsx";
import { isImageFilename } from "../Dialogs/Share/shareDeliveryLogic.ts";
import {
  filterPickedFiles,
  getOrCreateGuestToken,
  hasAnyReviewFeature,
  readSavedGuestName,
  saveGuestName,
} from "./reviewLogic.ts";
import ShareReviewPanel from "./ShareReviewPanel.tsx";
import { useActiveShareDelivery } from "./useActiveShareDelivery.ts";

const GalleryCard = ({
  file,
  fmIndex,
  allowPicks,
  picked,
  pickCount,
  onTogglePick,
  onEditNote,
  onOpen,
  onDownload,
}: {
  file: FileResponse;
  fmIndex: number;
  allowPicks: boolean;
  picked: boolean;
  pickCount: number;
  onTogglePick: (f: FileResponse) => void;
  onEditNote: (f: FileResponse) => void;
  onOpen: (f: FileResponse) => void;
  onDownload: (f: FileResponse) => void;
}) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const [thumbSrc, setThumbSrc] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    const tryFallbackImage = async () => {
      if ((file.size ?? 0) > 8 * 1024 * 1024) return;
      try {
        const res = await dispatch(getFileEntityUrl({ uris: [file.path], download: false }));
        const url = res?.urls?.[0]?.url;
        if (!cancelled && url) {
          setThumbSrc(url);
        }
      } catch {
        // Keep placeholder icon gracefully.
      }
    };
    dispatch(loadFileThumb(fmIndex, file))
      .then((src) => {
        if (!cancelled && src) {
          setThumbSrc(src);
        } else if (!cancelled) {
          void tryFallbackImage();
        }
      })
      .catch(() => {
        if (!cancelled) {
          void tryFallbackImage();
        }
      });
    return () => {
      cancelled = true;
    };
  }, [dispatch, fmIndex, file]);

  return (
    <Paper
      elevation={0}
      onClick={() => onOpen(file)}
      sx={{
        cursor: "pointer",
        overflow: "hidden",
        borderRadius: "10px",
        border: `1px solid ${picked ? tokens.primary : tokens.border}`,
        bgcolor: tokens.surface,
        transition: "transform 0.15s ease, border-color 0.15s ease",
        "&:hover": {
          borderColor: tokens.primary,
          "& .gallery-caption": {
            bgcolor: tokens.sageHover,
          },
        },
      }}
    >
      <Box
        sx={{
          aspectRatio: "4 / 3",
          display: "flex",
          alignItems: "center",
          justifyContent: "center",
          bgcolor: tokens.surfaceSubtle,
          overflow: "hidden",
          position: "relative",
        }}
      >
        {thumbSrc ? (
          <Box
            component="img"
            src={thumbSrc}
            alt={file.name}
            loading="lazy"
            onError={() => setThumbSrc(null)}
            sx={{ width: "100%", height: "100%", objectFit: "cover" }}
          />
        ) : (
          <ImageOutlined sx={{ fontSize: 36, color: "text.secondary" }} />
        )}
        {allowPicks && (
          <Stack
            direction="row"
            spacing={0.5}
            alignItems="center"
            onClick={(e) => e.stopPropagation()}
            sx={{ position: "absolute", top: 8, right: 8 }}
          >
            <Chip
              size="small"
              clickable
              icon={picked ? <StarFilled sx={{ fontSize: 14 }} /> : <StarOutlined sx={{ fontSize: 14 }} />}
              label={pickCount > 0 ? String(pickCount) : t("application:shareReview.pick")}
              onClick={() => onTogglePick(file)}
              sx={{
                bgcolor: picked
                  ? tokens.primary
                  : theme.palette.mode === "dark"
                    ? "rgba(20, 24, 22, 0.82)"
                    : "rgba(255, 255, 255, 0.90)",
                color: picked
                  ? "#fff"
                  : theme.palette.mode === "dark"
                    ? "#E8ECE8"
                    : "#1C211E",
                border: `1px solid ${
                  picked
                    ? tokens.primary
                    : theme.palette.mode === "dark"
                      ? "rgba(232, 236, 232, 0.18)"
                      : "rgba(28, 33, 30, 0.12)"
                }`,
                backdropFilter: "blur(6px)",
                fontWeight: 600,
                fontVariantNumeric: "tabular-nums",
                "& .MuiChip-icon": {
                  color: picked
                    ? "#fff"
                    : theme.palette.mode === "dark"
                      ? "#D6B260"
                      : "#8A6D1F",
                },
                "&:hover": {
                  bgcolor: picked
                    ? tokens.primary
                    : theme.palette.mode === "dark"
                      ? "rgba(28, 34, 31, 0.95)"
                      : "#fff",
                },
              }}
            />
          </Stack>
        )}
      </Box>
      <Stack
        className="gallery-caption"
        direction="row"
        alignItems="center"
        justifyContent="space-between"
        spacing={1}
        sx={{ px: 1.5, py: 1, borderTop: `1px solid ${tokens.border}` }}
      >
        <Box sx={{ minWidth: 0 }}>
          <Typography variant="body2" fontWeight={500} noWrap>
            {file.name}
          </Typography>
          <Stack direction="row" spacing={0.75} alignItems="center">
            <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
              {sizeToString(file.size)}
            </Typography>
            {allowPicks && picked && (
              <Typography
                variant="caption"
                color="primary"
                onClick={(e) => {
                  e.stopPropagation();
                  onEditNote(file);
                }}
                sx={{ cursor: "pointer", textDecoration: "underline" }}
              >
                {t("application:shareReview.editNote")}
              </Typography>
            )}
          </Stack>
        </Box>
        <Tooltip title={t("application:fileManager.download")}>
          <IconButton
            size="small"
            onClick={(e) => {
              e.stopPropagation();
              onDownload(file);
            }}
          >
            <Download fontSize="small" />
          </IconButton>
        </Tooltip>
      </Stack>
    </Paper>
  );
};

const ShareGalleryDelivery = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const fmIndex = useContext(FmIndexContext);
  const theme = useTheme();
  const isCompact = useMediaQuery(theme.breakpoints.down("md"));
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const files = useAppSelector((state) => state.fileManager[fmIndex]?.list?.files ?? []);
  const currentPath = useAppSelector((state) => state.fileManager[fmIndex]?.path);
  const { shareId, delivery } = useActiveShareDelivery(fmIndex);

  const allowPicks = Boolean(delivery?.allow_picks);
  const allowComments = Boolean(delivery?.allow_review_comments);
  const reviewEnabled = hasAnyReviewFeature(delivery);

  const password = useMemo(() => {
    try {
      return currentPath ? new CrUri(currentPath).password() : undefined;
    } catch {
      return undefined;
    }
  }, [currentPath]);

  const [guestToken] = useState(() => getOrCreateGuestToken());
  const [guestName, setGuestName] = useState(() => {
    const saved = readSavedGuestName();
    if (saved) return saved;
    const user = SessionManager.currentLoginOrNull()?.user;
    return user?.nickname || "";
  });

  const [comments, setComments] = useState<FileCommentDTO[]>([]);
  const [totalComments, setTotalComments] = useState(0);
  const [pickCounts, setPickCounts] = useState<Record<string, number>>({});
  const [myPicks, setMyPicks] = useState<Record<string, string>>({});
  const [onlyPicked, setOnlyPicked] = useState(false);
  const [reviewLoading, setReviewLoading] = useState(false);
  const [reviewOpen, setReviewOpen] = useState(false);
  const [noteTarget, setNoteTarget] = useState<FileResponse | null>(null);
  const [noteDraft, setNoteDraft] = useState("");
  const [noteSaving, setNoteSaving] = useState(false);

  const handleGuestNameChange = useCallback((name: string) => {
    setGuestName(name);
    saveGuestName(name);
  }, []);

  const loadReview = useCallback(async () => {
    if (!shareId || !reviewEnabled) return;
    setReviewLoading(true);
    try {
      const res = await dispatch(sendGetPublicShareReview(shareId, password, guestToken));
      if (res?.unlocked) {
        setComments(res.comments ?? []);
        setTotalComments(res.total_comments ?? 0);
        setPickCounts(res.pick_counts ?? {});
        const map: Record<string, string> = {};
        for (const p of res.my_picks ?? []) {
          map[p.file_id] = p.note ?? "";
        }
        setMyPicks(map);
      }
    } catch {
      // Quiet fail; share view remains usable.
    } finally {
      setReviewLoading(false);
    }
  }, [dispatch, guestToken, password, reviewEnabled, shareId]);

  useEffect(() => {
    void loadReview();
  }, [loadReview]);

  const pickedIds = useMemo(() => new Set(Object.keys(myPicks)), [myPicks]);

  const { folders, images, others } = useMemo(() => {
    const f: FileResponse[] = [];
    const img: FileResponse[] = [];
    const oth: FileResponse[] = [];
    for (const item of files) {
      if (item.type === FileType.folder) {
        f.push(item);
      } else if (isImageFilename(item.name)) {
        img.push(item);
      } else {
        oth.push(item);
      }
    }
    return { folders: f, images: img, others: oth };
  }, [files]);

  const visibleImages = useMemo(
    () => (allowPicks ? filterPickedFiles(images, pickedIds, onlyPicked) : images),
    [allowPicks, images, onlyPicked, pickedIds],
  );

  const handleTogglePick = useCallback(
    async (file: FileResponse) => {
      if (!shareId || !allowPicks) return;
      if (pickedIds.has(file.id)) {
        const res = await dispatch(sendDeletePublicSharePick(shareId, { password, guest_token: guestToken, file_id: file.id }));
        setMyPicks((prev) => {
          const next = { ...prev };
          delete next[file.id];
          return next;
        });
        setPickCounts((prev) => ({ ...prev, [file.id]: res?.pick_count ?? 0 }));
      } else {
        const res = await dispatch(
          sendUpsertPublicSharePick(shareId, {
            password,
            guest_token: guestToken,
            guest_name: guestName.trim() || "Guest",
            file_id: file.id,
          }),
        );
        setMyPicks((prev) => ({ ...prev, [file.id]: res?.pick?.note ?? "" }));
        setPickCounts((prev) => ({ ...prev, [file.id]: res?.pick_count ?? 1 }));
      }
    },
    [allowPicks, dispatch, guestName, guestToken, password, pickedIds, shareId],
  );

  const handleSaveNote = useCallback(async () => {
    if (!shareId || !noteTarget || noteSaving) return;
    setNoteSaving(true);
    try {
      const res = await dispatch(
        sendUpsertPublicSharePick(shareId, {
          password,
          guest_token: guestToken,
          guest_name: guestName.trim() || "Guest",
          file_id: noteTarget.id,
          note: noteDraft.trim(),
        }),
      );
      setMyPicks((prev) => ({ ...prev, [noteTarget.id]: res?.pick?.note ?? noteDraft.trim() }));
      setPickCounts((prev) => ({ ...prev, [noteTarget.id]: res?.pick_count ?? prev[noteTarget.id] ?? 1 }));
      setNoteTarget(null);
    } finally {
      setNoteSaving(false);
    }
  }, [dispatch, guestName, guestToken, noteDraft, noteSaving, noteTarget, password, shareId]);

  const handleOpenFile = useCallback(
    (file: FileResponse) => {
      const ext = fileExtension(file.name) ?? "";
      dispatch(openViewers(FileManagerIndex.main, file, file.size, ext));
    },
    [dispatch],
  );

  const handleDownload = useCallback(
    (file: FileResponse) => {
      dispatch(downloadSingleFile(file));
    },
    [dispatch],
  );

  return (
    <Box data-pagenest-delivery-mode="gallery" sx={{ p: { xs: 1.5, sm: 2.5 }, minHeight: "100%", display: "flex", gap: 2 }}>
      <Box sx={{ flexGrow: 1, minWidth: 0 }}>
        <Stack
          direction="row"
          alignItems="center"
          justifyContent="space-between"
          flexWrap="wrap"
          useFlexGap
          spacing={1}
          sx={{ mb: 2 }}
        >
          <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
            <Chip
              size="small"
              label={t("application:shareDelivery.modes.gallery")}
              sx={{
                bgcolor: alpha(tokens.primary, 0.12),
                color: tokens.primary,
                fontWeight: 600,
              }}
            />
            <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
              {t("application:shareDelivery.galleryCount", { count: visibleImages.length })}
            </Typography>
          </Stack>

          {reviewEnabled && (
            <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
              {allowPicks && (
                <Chip
                  size="small"
                  clickable
                  variant={onlyPicked ? "filled" : "outlined"}
                  color={onlyPicked ? "primary" : "default"}
                  icon={<StarFilled sx={{ fontSize: 14 }} />}
                  label={t("application:shareReview.pickedFilter", { count: pickedIds.size })}
                  onClick={() => setOnlyPicked((prev) => !prev)}
                  sx={{ fontVariantNumeric: "tabular-nums" }}
                />
              )}
              {allowComments && (
                <Button
                  size="small"
                  variant={reviewOpen ? "contained" : "outlined"}
                  disableElevation
                  startIcon={<CommentMultiple fontSize="small" />}
                  onClick={() => setReviewOpen((prev) => !prev)}
                  sx={{ textTransform: "none", fontVariantNumeric: "tabular-nums" }}
                >
                  {t("application:shareReview.commentsButton", { count: totalComments })}
                </Button>
              )}
            </Stack>
          )}
        </Stack>

        {folders.length > 0 && (
          <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap sx={{ mb: 2 }}>
            {folders.map((folder) => (
              <Chip
                key={folder.id}
                icon={<FolderOutlined fontSize="small" />}
                label={folder.name}
                clickable
                variant="outlined"
                onClick={() => dispatch(navigateToPath(fmIndex, folder.path))}
              />
            ))}
          </Stack>
        )}

        {visibleImages.length > 0 && (
          <Box
            sx={{
              display: "grid",
              gridTemplateColumns: {
                xs: "repeat(1, minmax(0, 1fr))",
                sm: "repeat(2, minmax(0, 1fr))",
                md: reviewOpen && !isCompact ? "repeat(2, minmax(0, 1fr))" : "repeat(3, minmax(0, 1fr))",
                lg: reviewOpen && !isCompact ? "repeat(3, minmax(0, 1fr))" : "repeat(4, minmax(0, 1fr))",
              },
              gap: 2,
            }}
          >
            {visibleImages.map((img) => (
              <GalleryCard
                key={img.id}
                file={img}
                fmIndex={fmIndex}
                allowPicks={allowPicks}
                picked={pickedIds.has(img.id)}
                pickCount={pickCounts[img.id] ?? 0}
                onTogglePick={(f) => void handleTogglePick(f)}
                onEditNote={(f) => {
                  setNoteTarget(f);
                  setNoteDraft(myPicks[f.id] ?? "");
                }}
                onOpen={handleOpenFile}
                onDownload={handleDownload}
              />
            ))}
          </Box>
        )}

        {allowPicks && onlyPicked && visibleImages.length === 0 && (
          <Typography variant="body2" color="text.secondary" sx={{ py: 5, textAlign: "center" }}>
            {t("application:shareReview.noPickedYet")}
          </Typography>
        )}

        {others.length > 0 && !onlyPicked && (
          <Box sx={{ mt: visibleImages.length > 0 ? 3 : 0 }}>
            <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 1, fontWeight: 600 }}>
              {t("application:shareDelivery.otherFiles")}
            </Typography>
            <Stack spacing={1}>
              {others.map((file) => (
                <Paper
                  key={file.id}
                  elevation={0}
                  onClick={() => handleOpenFile(file)}
                  sx={{
                    p: 1.25,
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "space-between",
                    cursor: "pointer",
                    border: `1px solid ${tokens.border}`,
                    borderRadius: "8px",
                    "&:hover": { bgcolor: tokens.sageHover },
                  }}
                >
                  <Typography variant="body2" noWrap>
                    {file.name}
                  </Typography>
                  <Stack direction="row" spacing={1} alignItems="center">
                    <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                      {sizeToString(file.size)}
                    </Typography>
                    <IconButton
                      size="small"
                      onClick={(e) => {
                        e.stopPropagation();
                        handleDownload(file);
                      }}
                    >
                      <Download fontSize="small" />
                    </IconButton>
                  </Stack>
                </Paper>
              ))}
            </Stack>
          </Box>
        )}
      </Box>

      {allowComments && reviewOpen && !isCompact && shareId && (
        <Paper
          elevation={0}
          sx={{
            flexShrink: 0,
            borderRadius: "10px",
            border: `1px solid ${tokens.border}`,
            overflow: "hidden",
            alignSelf: "flex-start",
            maxHeight: "78vh",
          }}
        >
          <ShareReviewPanel
            shareId={shareId}
            password={password}
            guestToken={guestToken}
            guestName={guestName}
            onGuestNameChange={handleGuestNameChange}
            comments={comments}
            loading={reviewLoading}
            onCommentPosted={loadReview}
            onClose={() => setReviewOpen(false)}
          />
        </Paper>
      )}

      {allowComments && isCompact && shareId && (
        <Drawer anchor="right" open={reviewOpen} onClose={() => setReviewOpen(false)}>
          <ShareReviewPanel
            shareId={shareId}
            password={password}
            guestToken={guestToken}
            guestName={guestName}
            onGuestNameChange={handleGuestNameChange}
            comments={comments}
            loading={reviewLoading}
            onCommentPosted={loadReview}
            onClose={() => setReviewOpen(false)}
          />
        </Drawer>
      )}

      <DraggableDialog
        title={t("application:shareReview.pickNoteTitle", { name: noteTarget?.name ?? "" })}
        showActions
        showCancel
        loading={noteSaving}
        onAccept={() => void handleSaveNote()}
        dialogProps={{
          open: Boolean(noteTarget),
          onClose: () => !noteSaving && setNoteTarget(null),
          fullWidth: true,
          maxWidth: "xs",
        }}
      >
        <DialogContent>
          <Stack spacing={1.25} sx={{ mt: 0.5 }}>
            <FilledTextField
              size="small"
              fullWidth
              label={t("application:shareReview.guestNameLabel")}
              value={guestName}
              onChange={(e) => handleGuestNameChange(e.target.value)}
            />
            <FilledTextField
              size="small"
              fullWidth
              multiline
              minRows={2}
              label={t("application:shareReview.pickNoteLabel")}
              value={noteDraft}
              onChange={(e) => setNoteDraft(e.target.value)}
              inputProps={{ maxLength: 500 }}
              autoFocus
            />
          </Stack>
        </DialogContent>
      </DraggableDialog>
    </Box>
  );
};

export default ShareGalleryDelivery;
