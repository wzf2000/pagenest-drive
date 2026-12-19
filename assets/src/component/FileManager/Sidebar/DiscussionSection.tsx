import {
  alpha,
  Avatar,
  Box,
  Button,
  Chip,
  CircularProgress,
  Collapse,
  Divider,
  IconButton,
  Stack,
  Tooltip,
  Typography,
  useTheme,
} from "@mui/material";
import React, { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  FileCommentDTO,
  sendCreateFileComment,
  sendDeleteFileComment,
  sendListFileComments,
  sendResolveFileComment,
} from "../../../api/extCollaboration.ts";
import { FileResponse } from "../../../api/explorer.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { openFile } from "../../../redux/thunks/file.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { FilledTextField } from "../../Common/StyledComponents.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import CheckmarkCircle from "../../Icons/CheckmarkCircle.tsx";
import CheckmarkCircleFilled from "../../Icons/CheckmarkCircleFilled.tsx";
import CommentMultiple from "../../Icons/CommentMultiple.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import { getActiveVideoCurrentTime, requestVideoSeek } from "../../Viewers/Video/videoPlaybackBridge.ts";
import { FileManagerIndex } from "../FileManager.tsx";
import {
  authorInitials,
  countUnresolvedThreads,
  filterCommentThreads,
  formatTimestampSec,
  isVideoFilename,
  parseTimestampInput,
} from "./commentsLogic.ts";

export interface DiscussionSectionProps {
  target: FileResponse;
}

const DiscussionSection = ({ target }: DiscussionSectionProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);

  const [expanded, setExpanded] = useState(true);
  const [showResolved, setShowResolved] = useState(true);
  const [threads, setThreads] = useState<FileCommentDTO[]>([]);
  const [unresolvedCount, setUnresolvedCount] = useState(0);
  const [canComment, setCanComment] = useState(true);
  const [loading, setLoading] = useState(false);

  const [draft, setDraft] = useState("");
  const [timestampDraft, setTimestampDraft] = useState("");
  const [submitting, setSubmitting] = useState(false);

  const [replyTargetId, setReplyTargetId] = useState<string | null>(null);
  const [replyDraft, setReplyDraft] = useState("");
  const [replySubmitting, setReplySubmitting] = useState(false);

  const isVideo = useMemo(() => isVideoFilename(target.name), [target.name]);

  const loadComments = useCallback(async () => {
    if (!target.id) return;
    setLoading(true);
    try {
      const res = await dispatch(sendListFileComments(target.id, true, 1, 100));
      setThreads(res?.items ?? []);
      setUnresolvedCount(res?.unresolved_count ?? countUnresolvedThreads(res?.items ?? []));
      setCanComment(res?.can_comment ?? true);
    } catch {
      setThreads([]);
      setUnresolvedCount(0);
    } finally {
      setLoading(false);
    }
  }, [dispatch, target.id]);

  useEffect(() => {
    setDraft("");
    setTimestampDraft("");
    setReplyTargetId(null);
    setReplyDraft("");
    void loadComments();
  }, [loadComments]);

  const visibleThreads = useMemo(
    () => filterCommentThreads(threads, showResolved),
    [threads, showResolved],
  );

  const handleCaptureTimestamp = useCallback(() => {
    const sec = getActiveVideoCurrentTime(target.id);
    if (sec !== null) {
      setTimestampDraft(formatTimestampSec(sec));
    }
  }, [target.id]);

  const handleSeekTimestamp = useCallback(
    (sec: number) => {
      const handledLive = requestVideoSeek(target.id, sec);
      if (!handledLive) {
        dispatch(openFile(FileManagerIndex.main, target));
      }
    },
    [dispatch, target],
  );

  const handlePost = useCallback(async () => {
    const body = draft.trim();
    if (!body || submitting) return;
    const parsedTs = isVideo ? parseTimestampInput(timestampDraft) : null;
    setSubmitting(true);
    try {
      await dispatch(
        sendCreateFileComment(target.id, {
          body,
          ...(parsedTs !== null ? { timestamp_sec: parsedTs } : {}),
        }),
      );
      setDraft("");
      setTimestampDraft("");
      await loadComments();
    } finally {
      setSubmitting(false);
    }
  }, [dispatch, draft, isVideo, loadComments, submitting, target.id, timestampDraft]);

  const handleReply = useCallback(
    async (parentId: string) => {
      const body = replyDraft.trim();
      if (!body || replySubmitting) return;
      setReplySubmitting(true);
      try {
        await dispatch(sendCreateFileComment(target.id, { parent_id: parentId, body }));
        setReplyDraft("");
        setReplyTargetId(null);
        await loadComments();
      } finally {
        setReplySubmitting(false);
      }
    },
    [dispatch, loadComments, replyDraft, replySubmitting, target.id],
  );

  const handleToggleResolve = useCallback(
    async (cmt: FileCommentDTO) => {
      await dispatch(sendResolveFileComment(target.id, cmt.id, !cmt.resolved));
      await loadComments();
    },
    [dispatch, loadComments, target.id],
  );

  const handleDelete = useCallback(
    async (cmt: FileCommentDTO) => {
      await dispatch(sendDeleteFileComment(target.id, cmt.id));
      await loadComments();
    },
    [dispatch, loadComments, target.id],
  );

  return (
    <Box data-pagenest-section="discussion">
      <Stack
        direction="row"
        alignItems="center"
        justifyContent="space-between"
        onClick={() => setExpanded((prev) => !prev)}
        sx={{
          pt: 1,
          pb: 0.5,
          cursor: "pointer",
          userSelect: "none",
        }}
      >
        <Stack direction="row" alignItems="center" spacing={0.75} sx={{ minWidth: 0 }}>
          <CommentMultiple fontSize="small" color="action" />
          <Typography color="textPrimary" fontWeight={500} variant="subtitle1" noWrap>
            {t("application:fileComments.title")}
          </Typography>
          {unresolvedCount > 0 && (
            <Chip
              size="small"
              color="primary"
              variant="outlined"
              label={unresolvedCount}
              sx={{ height: 18, fontSize: "0.6875rem", fontVariantNumeric: "tabular-nums" }}
            />
          )}
        </Stack>
        <Stack direction="row" alignItems="center" spacing={0.5} onClick={(e) => e.stopPropagation()}>
          {loading && <CircularProgress size={13} />}
          <Chip
            size="small"
            clickable
            variant={showResolved ? "outlined" : "filled"}
            color={showResolved ? "default" : "primary"}
            label={
              showResolved
                ? t("application:fileComments.filterAll")
                : t("application:fileComments.filterUnresolved")
            }
            onClick={() => setShowResolved((prev) => !prev)}
            sx={{ height: 20, fontSize: "0.6875rem" }}
          />
        </Stack>
      </Stack>

      <Collapse in={expanded}>
        <Box
          sx={{
            borderRadius: "8px",
            border: `1px solid ${tokens.border}`,
            bgcolor: tokens.surfaceSubtle,
            overflow: "hidden",
          }}
        >
          {visibleThreads.length === 0 ? (
            <Typography variant="caption" color="text.secondary" sx={{ display: "block", p: 1.25 }}>
              {loading
                ? t("application:fileComments.loading")
                : t("application:fileComments.empty")}
            </Typography>
          ) : (
            <Stack divider={<Divider />} spacing={0}>
              {visibleThreads.map((cmt) => (
                <Box
                  key={cmt.id}
                  sx={{
                    p: 1.25,
                    opacity: cmt.resolved ? 0.72 : 1,
                    bgcolor: cmt.resolved ? "transparent" : tokens.surface,
                  }}
                >
                  <Stack direction="row" spacing={1} alignItems="flex-start">
                    <Avatar
                      sx={{
                        width: 24,
                        height: 24,
                        fontSize: "0.7rem",
                        fontWeight: 600,
                        bgcolor: cmt.is_guest ? alpha(theme.palette.warning.main, 0.2) : alpha(tokens.primary, 0.16),
                        color: cmt.is_guest ? theme.palette.warning.dark : tokens.primary,
                      }}
                    >
                      {authorInitials(cmt.author_name)}
                    </Avatar>
                    <Box sx={{ minWidth: 0, flexGrow: 1 }}>
                      <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={0.5}>
                        <Stack direction="row" alignItems="center" spacing={0.5} flexWrap="wrap" useFlexGap sx={{ minWidth: 0 }}>
                          <Typography variant="caption" fontWeight={600} noWrap>
                            {cmt.author_name}
                          </Typography>
                          {cmt.is_guest && (
                            <Chip
                              size="small"
                              variant="outlined"
                              label={t("application:fileComments.guestBadge")}
                              sx={{ height: 16, fontSize: "0.625rem" }}
                            />
                          )}
                          <TimeBadge variant="caption" color="text.secondary" datetime={cmt.created_at} />
                        </Stack>
                        <Stack direction="row" spacing={0.25} sx={{ flexShrink: 0 }}>
                          {cmt.can_resolve && (
                            <Tooltip
                              title={
                                cmt.resolved
                                  ? t("application:fileComments.reopen")
                                  : t("application:fileComments.resolve")
                              }
                            >
                              <IconButton size="small" onClick={() => handleToggleResolve(cmt)} sx={{ p: 0.25 }}>
                                {cmt.resolved ? (
                                  <CheckmarkCircleFilled sx={{ fontSize: 15, color: "success.main" }} />
                                ) : (
                                  <CheckmarkCircle sx={{ fontSize: 15 }} />
                                )}
                              </IconButton>
                            </Tooltip>
                          )}
                          {cmt.can_delete && (
                            <Tooltip title={t("application:fileManager.delete")}>
                              <IconButton size="small" onClick={() => handleDelete(cmt)} sx={{ p: 0.25 }}>
                                <DeleteOutlined sx={{ fontSize: 15 }} />
                              </IconButton>
                            </Tooltip>
                          )}
                        </Stack>
                      </Stack>

                      {(cmt.timestamp_sec != null || (cmt.anchor_x != null && cmt.anchor_y != null)) && (
                        <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap sx={{ mt: 0.5 }}>
                          {cmt.timestamp_sec != null && (
                            <Chip
                              size="small"
                              clickable
                              label={`@ ${formatTimestampSec(cmt.timestamp_sec)}`}
                              onClick={() => handleSeekTimestamp(cmt.timestamp_sec!)}
                              sx={{
                                height: 18,
                                fontSize: "0.6875rem",
                                fontVariantNumeric: "tabular-nums",
                                bgcolor: alpha(tokens.primary, 0.12),
                                color: tokens.primary,
                              }}
                            />
                          )}
                          {cmt.anchor_x != null && cmt.anchor_y != null && (
                            <Chip
                              size="small"
                              variant="outlined"
                              label={`${Math.round(cmt.anchor_x * 100)}%, ${Math.round(cmt.anchor_y * 100)}%`}
                              sx={{ height: 18, fontSize: "0.6875rem", fontVariantNumeric: "tabular-nums" }}
                            />
                          )}
                        </Stack>
                      )}

                      <Typography
                        variant="body2"
                        sx={{
                          mt: 0.5,
                          fontSize: "0.8125rem",
                          whiteSpace: "pre-wrap",
                          wordBreak: "break-word",
                          textDecoration: cmt.resolved ? "line-through" : "none",
                        }}
                      >
                        {cmt.body}
                      </Typography>

                      {cmt.replies && cmt.replies.length > 0 && (
                        <Stack
                          spacing={0.75}
                          sx={{
                            mt: 0.75,
                            pl: 1.25,
                            borderLeft: `2px solid ${tokens.border}`,
                          }}
                        >
                          {cmt.replies.map((rep) => (
                            <Box key={rep.id}>
                              <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={0.5}>
                                <Stack direction="row" alignItems="center" spacing={0.5} sx={{ minWidth: 0 }}>
                                  <Typography variant="caption" fontWeight={600} noWrap>
                                    {rep.author_name}
                                  </Typography>
                                  <TimeBadge variant="caption" color="text.secondary" datetime={rep.created_at} />
                                </Stack>
                                {rep.can_delete && (
                                  <IconButton size="small" onClick={() => handleDelete(rep)} sx={{ p: 0.2 }}>
                                    <DeleteOutlined sx={{ fontSize: 13 }} />
                                  </IconButton>
                                )}
                              </Stack>
                              <Typography
                                variant="caption"
                                sx={{ display: "block", whiteSpace: "pre-wrap", wordBreak: "break-word" }}
                              >
                                {rep.body}
                              </Typography>
                            </Box>
                          ))}
                        </Stack>
                      )}

                      {canComment && (
                        <Box sx={{ mt: 0.5 }}>
                          {replyTargetId === cmt.id ? (
                            <Stack spacing={0.75} sx={{ mt: 0.5 }}>
                              <FilledTextField
                                size="small"
                                fullWidth
                                multiline
                                minRows={1}
                                maxRows={3}
                                placeholder={t("application:fileComments.replyPlaceholder")}
                                value={replyDraft}
                                onChange={(e) => setReplyDraft(e.target.value)}
                              />
                              <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
                                <Button
                                  size="small"
                                  variant="contained"
                                  disableElevation
                                  disabled={replySubmitting || !replyDraft.trim()}
                                  onClick={() => handleReply(cmt.id)}
                                  sx={{ textTransform: "none", py: 0.25, fontSize: "0.75rem" }}
                                >
                                  {t("application:fileComments.sendReply")}
                                </Button>
                                <Button
                                  size="small"
                                  variant="text"
                                  onClick={() => {
                                    setReplyTargetId(null);
                                    setReplyDraft("");
                                  }}
                                  sx={{ textTransform: "none", py: 0.25, fontSize: "0.75rem" }}
                                >
                                  {t("common:cancel")}
                                </Button>
                              </Stack>
                            </Stack>
                          ) : (
                            <Button
                              size="small"
                              variant="text"
                              onClick={() => {
                                setReplyTargetId(cmt.id);
                                setReplyDraft("");
                              }}
                              sx={{ textTransform: "none", p: 0, minWidth: 0, fontSize: "0.7rem" }}
                            >
                              {t("application:fileComments.reply")}
                            </Button>
                          )}
                        </Box>
                      )}
                    </Box>
                  </Stack>
                </Box>
              ))}
            </Stack>
          )}

          {canComment && (
            <Box sx={{ p: 1.25, borderTop: `1px solid ${tokens.border}`, bgcolor: tokens.surface }}>
              <Stack spacing={0.75}>
                <FilledTextField
                  size="small"
                  fullWidth
                  multiline
                  minRows={2}
                  maxRows={4}
                  placeholder={t("application:fileComments.placeholder")}
                  value={draft}
                  onChange={(e) => setDraft(e.target.value)}
                />
                <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={0.75} flexWrap="wrap" useFlexGap>
                  {isVideo ? (
                    <Stack direction="row" spacing={0.5} alignItems="center">
                      <FilledTextField
                        size="small"
                        placeholder="00:00"
                        value={timestampDraft}
                        onChange={(e) => setTimestampDraft(e.target.value)}
                        sx={{ width: 78 }}
                        inputProps={{ "aria-label": t("application:fileComments.timestampLabel") }}
                      />
                      <Button
                        size="small"
                        variant="outlined"
                        onClick={handleCaptureTimestamp}
                        sx={{ textTransform: "none", fontSize: "0.7rem", px: 0.75, minHeight: 28 }}
                      >
                        {t("application:fileComments.captureTime")}
                      </Button>
                    </Stack>
                  ) : (
                    <Box />
                  )}
                  <Button
                    size="small"
                    variant="contained"
                    disableElevation
                    disabled={submitting || !draft.trim()}
                    onClick={handlePost}
                    sx={{ textTransform: "none", px: 1.5, minHeight: 28, fontSize: "0.75rem" }}
                  >
                    {t("application:fileComments.post")}
                  </Button>
                </Stack>
              </Stack>
            </Box>
          )}
        </Box>
      </Collapse>
    </Box>
  );
};

export default DiscussionSection;
