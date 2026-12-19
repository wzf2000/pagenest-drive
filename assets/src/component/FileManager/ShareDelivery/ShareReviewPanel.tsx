import {
  alpha,
  Avatar,
  Box,
  Button,
  Chip,
  CircularProgress,
  Divider,
  IconButton,
  Stack,
  Typography,
  useTheme,
} from "@mui/material";
import React, { useCallback, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { FileCommentDTO, sendCreatePublicShareComment } from "../../../api/extCollaboration.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { FilledTextField } from "../../Common/StyledComponents.tsx";
import TimeBadge from "../../Common/TimeBadge.tsx";
import CommentMultiple from "../../Icons/CommentMultiple.tsx";
import Dismiss from "../../Icons/Dismiss.tsx";
import { authorInitials, formatTimestampSec } from "../Sidebar/commentsLogic.ts";

export interface ShareReviewPanelProps {
  shareId: string;
  password?: string;
  guestToken: string;
  guestName: string;
  onGuestNameChange: (name: string) => void;
  activeFileId?: string;
  activeFileName?: string;
  comments: FileCommentDTO[];
  loading?: boolean;
  onCommentPosted: () => Promise<void> | void;
  onClose?: () => void;
}

const ShareReviewPanel = ({
  shareId,
  password,
  guestToken,
  guestName,
  onGuestNameChange,
  activeFileId,
  activeFileName,
  comments,
  loading,
  onCommentPosted,
  onClose,
}: ShareReviewPanelProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);

  const [body, setBody] = useState("");
  const [replyParentId, setReplyParentId] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const handleSubmit = useCallback(async () => {
    const cleanName = guestName.trim();
    const cleanBody = body.trim();
    if (!cleanName || !cleanBody || submitting) return;
    setSubmitting(true);
    try {
      await dispatch(
        sendCreatePublicShareComment(shareId, {
          password,
          guest_token: guestToken,
          guest_name: cleanName,
          file_id: activeFileId || undefined,
          parent_id: replyParentId || undefined,
          body: cleanBody,
        }),
      );
      setBody("");
      setReplyParentId(null);
      await onCommentPosted();
    } finally {
      setSubmitting(false);
    }
  }, [activeFileId, body, dispatch, guestName, guestToken, onCommentPosted, password, replyParentId, shareId, submitting]);

  return (
    <Box
      data-pagenest-panel="share-review"
      sx={{
        width: { xs: 320, sm: 340 },
        maxWidth: "100vw",
        display: "flex",
        flexDirection: "column",
        height: "100%",
        bgcolor: tokens.surface,
      }}
    >
      <Stack
        direction="row"
        alignItems="center"
        justifyContent="space-between"
        sx={{ px: 2, py: 1.5, borderBottom: `1px solid ${tokens.border}` }}
      >
        <Stack direction="row" spacing={0.75} alignItems="center">
          <CommentMultiple fontSize="small" color="action" />
          <Typography variant="subtitle1" fontWeight={600}>
            {t("application:shareReview.commentsTitle")}
          </Typography>
        </Stack>
        {onClose && (
          <IconButton size="small" onClick={onClose} aria-label={t("common:close")}>
            <Dismiss fontSize="small" />
          </IconButton>
        )}
      </Stack>

      <Box sx={{ flexGrow: 1, overflowY: "auto", p: 2 }}>
        {loading && comments.length === 0 ? (
          <Box sx={{ py: 5, textAlign: "center" }}>
            <CircularProgress size={22} />
          </Box>
        ) : comments.length === 0 ? (
          <Typography variant="body2" color="text.secondary" sx={{ py: 3, textAlign: "center" }}>
            {t("application:shareReview.commentsEmpty")}
          </Typography>
        ) : (
          <Stack spacing={1.25}>
            {comments.map((cmt) => (
              <Box
                key={cmt.id}
                sx={{
                  p: 1.25,
                  borderRadius: "8px",
                  border: `1px solid ${tokens.border}`,
                  bgcolor: tokens.surfaceSubtle,
                }}
              >
                <Stack direction="row" spacing={1} alignItems="flex-start">
                  <Avatar
                    sx={{
                      width: 24,
                      height: 24,
                      fontSize: "0.7rem",
                      fontWeight: 600,
                      bgcolor: alpha(tokens.primary, 0.16),
                      color: tokens.primary,
                    }}
                  >
                    {authorInitials(cmt.author_name)}
                  </Avatar>
                  <Box sx={{ minWidth: 0, flexGrow: 1 }}>
                    <Stack direction="row" spacing={0.5} alignItems="center" justifyContent="space-between">
                      <Typography variant="caption" fontWeight={600} noWrap>
                        {cmt.author_name}
                      </Typography>
                      <TimeBadge variant="caption" color="text.secondary" datetime={cmt.created_at} />
                    </Stack>
                    {cmt.timestamp_sec != null && (
                      <Chip
                        size="small"
                        label={`@ ${formatTimestampSec(cmt.timestamp_sec)}`}
                        sx={{ mt: 0.5, height: 18, fontSize: "0.68rem", fontVariantNumeric: "tabular-nums" }}
                      />
                    )}
                    <Typography
                      variant="body2"
                      sx={{ mt: 0.5, fontSize: "0.8125rem", whiteSpace: "pre-wrap", wordBreak: "break-word" }}
                    >
                      {cmt.body}
                    </Typography>
                    {cmt.replies && cmt.replies.length > 0 && (
                      <Stack spacing={0.75} sx={{ mt: 0.75, pl: 1.25, borderLeft: `2px solid ${tokens.border}` }}>
                        {cmt.replies.map((rep) => (
                          <Box key={rep.id}>
                            <Stack direction="row" spacing={0.5} alignItems="center">
                              <Typography variant="caption" fontWeight={600}>
                                {rep.author_name}
                              </Typography>
                              <TimeBadge variant="caption" color="text.secondary" datetime={rep.created_at} />
                            </Stack>
                            <Typography variant="caption" sx={{ display: "block", whiteSpace: "pre-wrap" }}>
                              {rep.body}
                            </Typography>
                          </Box>
                        ))}
                      </Stack>
                    )}
                    <Button
                      size="small"
                      variant="text"
                      onClick={() => setReplyParentId(cmt.id)}
                      sx={{ mt: 0.25, p: 0, minWidth: 0, fontSize: "0.7rem", textTransform: "none" }}
                    >
                      {t("application:fileComments.reply")}
                    </Button>
                  </Box>
                </Stack>
              </Box>
            ))}
          </Stack>
        )}
      </Box>

      <Divider />
      <Stack spacing={1} sx={{ p: 2, bgcolor: tokens.surface }}>
        {activeFileName && (
          <Chip
            size="small"
            variant="outlined"
            label={t("application:shareReview.commentingOn", { name: activeFileName })}
            sx={{ alignSelf: "flex-start", maxWidth: "100%" }}
          />
        )}
        {replyParentId && (
          <Stack direction="row" alignItems="center" justifyContent="space-between">
            <Typography variant="caption" color="primary">
              {t("application:shareReview.replyingLabel")}
            </Typography>
            <Button size="small" onClick={() => setReplyParentId(null)} sx={{ minWidth: 0, p: 0, fontSize: "0.7rem" }}>
              {t("common:cancel")}
            </Button>
          </Stack>
        )}
        <FilledTextField
          size="small"
          fullWidth
          label={t("application:shareReview.guestNameLabel")}
          value={guestName}
          onChange={(e) => onGuestNameChange(e.target.value)}
          inputProps={{ maxLength: 64 }}
        />
        <FilledTextField
          size="small"
          fullWidth
          multiline
          minRows={2}
          maxRows={4}
          placeholder={t("application:shareReview.commentPlaceholder")}
          value={body}
          onChange={(e) => setBody(e.target.value)}
          inputProps={{ maxLength: 2000 }}
        />
        <Button
          variant="contained"
          disableElevation
          size="small"
          disabled={submitting || !guestName.trim() || !body.trim()}
          onClick={() => void handleSubmit()}
        >
          {t("application:shareReview.submitComment")}
        </Button>
      </Stack>
    </Box>
  );
};

export default ShareReviewPanel;
