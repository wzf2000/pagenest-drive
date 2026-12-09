import { LoadingButton } from "@mui/lab";
import {
  Alert,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  IconButton,
  Paper,
  Stack,
  Tab,
  Tabs,
  Typography,
  useTheme,
} from "@mui/material";
import i18next from "i18next";
import { enqueueSnackbar } from "notistack";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { FileResponse } from "../../api/explorer.ts";
import {
  AIAskHistoryTurn,
  sendAIAsk,
  sendAISuggestTags,
  sendAISummarize,
} from "../../api/extIntelligence.ts";
import { useAppDispatch } from "../../redux/hooks.ts";
import { patchTags } from "../../redux/thunks/file.ts";
import { getPageNestTokens } from "../../theme/pagenestTheme.ts";
import { copyToClipboard } from "../../util";
import { DefaultCloseAction } from "../Common/Snackbar/snackbar.tsx";
import { DenseFilledTextField } from "../Common/StyledComponents.tsx";
import { getUniqueTagsFromFiles } from "../FileManager/Dialogs/Tags.tsx";
import { FileManagerIndex } from "../FileManager/FileManager.tsx";
import CopyOutlined from "../Icons/CopyOutlined.tsx";
import Dismiss from "../Icons/Dismiss.tsx";
import Sparkle from "../Icons/Sparkle.tsx";

export type DocumentAITab = "summary" | "tags" | "ask";

export interface DocumentAIDialogProps {
  open: boolean;
  onClose: () => void;
  file?: FileResponse;
  initialTab?: DocumentAITab;
}

const DocumentAIDialog = ({ open, onClose, file, initialTab = "summary" }: DocumentAIDialogProps) => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);

  const [tab, setTab] = useState<DocumentAITab>(initialTab);
  const [summaryLoading, setSummaryLoading] = useState(false);
  const [summaryText, setSummaryText] = useState("");
  const [summaryMeta, setSummaryMeta] = useState<{ model: string; truncated: boolean } | null>(null);

  const [tagsLoading, setTagsLoading] = useState(false);
  const [suggestedTags, setSuggestedTags] = useState<string[]>([]);
  const [selectedTags, setSelectedTags] = useState<string[]>([]);
  const [applyingTags, setApplyingTags] = useState(false);

  const [question, setQuestion] = useState("");
  const [askLoading, setAskLoading] = useState(false);
  const [turns, setTurns] = useState<AIAskHistoryTurn[]>([]);
  const [askModel, setAskModel] = useState<string>("");
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setTab(initialTab);
    setSummaryText("");
    setSummaryMeta(null);
    setSuggestedTags([]);
    setSelectedTags([]);
    setQuestion("");
    setTurns([]);
    setAskModel("");
    setErrorMsg(null);
  }, [open, file?.id, initialTab]);

  const runSummarize = useCallback(async () => {
    if (!file?.id) return;
    setSummaryLoading(true);
    setErrorMsg(null);
    try {
      const res = await dispatch(
        sendAISummarize({
          file_id: file.id,
          language: i18next.language,
        }),
      );
      setSummaryText(res.summary);
      setSummaryMeta({ model: res.model, truncated: res.truncated });
    } catch (e: unknown) {
      setErrorMsg(e instanceof Error ? e.message : t("aiAssistant.requestFailed"));
    } finally {
      setSummaryLoading(false);
    }
  }, [dispatch, file?.id, t]);

  const runSuggestTags = useCallback(async () => {
    if (!file?.id) return;
    setTagsLoading(true);
    setErrorMsg(null);
    try {
      const res = await dispatch(
        sendAISuggestTags({
          file_id: file.id,
          max_tags: 5,
          language: i18next.language,
        }),
      );
      setSuggestedTags(res.tags ?? []);
      setSelectedTags(res.tags ?? []);
    } catch (e: unknown) {
      setErrorMsg(e instanceof Error ? e.message : t("aiAssistant.requestFailed"));
    } finally {
      setTagsLoading(false);
    }
  }, [dispatch, file?.id, t]);

  useEffect(() => {
    if (!open || !file?.id) return;
    if (tab === "summary" && !summaryText && !summaryLoading) {
      void runSummarize();
    } else if (tab === "tags" && suggestedTags.length === 0 && !tagsLoading) {
      void runSuggestTags();
    }
  }, [open, file?.id, tab, summaryText, summaryLoading, suggestedTags.length, tagsLoading, runSummarize, runSuggestTags]);

  const toggleTag = (tag: string) => {
    setSelectedTags((prev) => (prev.includes(tag) ? prev.filter((item) => item !== tag) : [...prev, tag]));
  };

  const applySelectedTags = async () => {
    if (!file || selectedTags.length === 0) return;
    setApplyingTags(true);
    try {
      const existing = getUniqueTagsFromFiles([file]);
      const existingMap = new Map(existing.map((tg) => [tg.key.toLowerCase(), tg]));
      const merged = [...existing];
      for (const name of selectedTags) {
        if (!existingMap.has(name.toLowerCase())) {
          merged.push({ key: name, color: "" });
        }
      }
      await dispatch(patchTags(FileManagerIndex.main, [file], merged));
      enqueueSnackbar(t("aiAssistant.tagsApplied", { count: selectedTags.length }), {
        variant: "success",
        action: DefaultCloseAction,
      });
    } catch {
      // handled by request middleware
    } finally {
      setApplyingTags(false);
    }
  };

  const handleAsk = async () => {
    const q = question.trim();
    if (!file?.id || !q || askLoading) return;
    setAskLoading(true);
    setErrorMsg(null);
    const prevHistory = turns.slice(-6);
    setTurns((prev) => [...prev, { role: "user", content: q }]);
    setQuestion("");

    try {
      const res = await dispatch(
        sendAIAsk({
          file_id: file.id,
          question: q,
          history: prevHistory,
          language: i18next.language,
        }),
      );
      setTurns((prev) => [...prev, { role: "assistant", content: res.answer }]);
      setAskModel(res.model);
    } catch (e: unknown) {
      setErrorMsg(e instanceof Error ? e.message : t("aiAssistant.requestFailed"));
    } finally {
      setAskLoading(false);
    }
  };

  return (
    <Dialog open={open} onClose={onClose} maxWidth="sm" fullWidth>
      <DialogTitle sx={{ display: "flex", alignItems: "center", justifyContent: "space-between", pb: 1 }}>
        <Stack direction="row" spacing={1} alignItems="center" sx={{ minWidth: 0 }}>
          <Sparkle fontSize="small" color="primary" />
          <Box sx={{ minWidth: 0 }}>
            <Typography variant="subtitle1" fontWeight={600} noWrap>
              {t("aiAssistant.dialogTitle")}
            </Typography>
            {file?.name && (
              <Typography variant="caption" color="text.secondary" noWrap sx={{ display: "block" }}>
                {file.name}
              </Typography>
            )}
          </Box>
        </Stack>
        <IconButton size="small" onClick={onClose}>
          <Dismiss fontSize="small" />
        </IconButton>
      </DialogTitle>

      <Tabs
        value={tab}
        onChange={(_e, v) => setTab(v)}
        sx={{ px: 3, borderBottom: `1px solid ${tokens.border}` }}
      >
        <Tab value="summary" label={t("aiAssistant.tabSummary")} sx={{ textTransform: "none" }} />
        <Tab value="tags" label={t("aiAssistant.tabTags")} sx={{ textTransform: "none" }} />
        <Tab value="ask" label={t("aiAssistant.tabAsk")} sx={{ textTransform: "none" }} />
      </Tabs>

      <DialogContent sx={{ pt: 2 }}>
        {errorMsg && (
          <Alert severity="error" sx={{ mb: 2 }}>
            {errorMsg}
          </Alert>
        )}

        {tab === "summary" && (
          <Stack spacing={1.5}>
            <Stack direction="row" justifyContent="space-between" alignItems="center">
              <Stack direction="row" spacing={0.75} alignItems="center">
                {summaryMeta?.model && (
                  <Chip size="small" variant="outlined" label={summaryMeta.model} sx={{ height: 22 }} />
                )}
                {summaryMeta?.truncated && (
                  <Chip
                    size="small"
                    color="warning"
                    variant="outlined"
                    label={t("aiAssistant.excerptTruncated")}
                    sx={{ height: 22 }}
                  />
                )}
              </Stack>
              <Stack direction="row" spacing={1}>
                {summaryText && (
                  <Button
                    size="small"
                    variant="text"
                    startIcon={<CopyOutlined fontSize="small" />}
                    onClick={() => copyToClipboard(summaryText)}
                    sx={{ textTransform: "none" }}
                  >
                    {t("fileManager.copy")}
                  </Button>
                )}
                <LoadingButton
                  size="small"
                  variant="outlined"
                  loading={summaryLoading}
                  onClick={() => void runSummarize()}
                  sx={{ textTransform: "none" }}
                >
                  <span>{summaryText ? t("aiAssistant.regenerate") : t("aiAssistant.generateSummary")}</span>
                </LoadingButton>
              </Stack>
            </Stack>
            <Paper
              variant="outlined"
              sx={{
                p: 2,
                minHeight: 160,
                bgcolor: tokens.surfaceSubtle,
                whiteSpace: "pre-wrap",
                lineHeight: 1.65,
              }}
            >
              {summaryLoading ? (
                <Typography variant="body2" color="text.secondary">
                  {t("aiAssistant.generating")}
                </Typography>
              ) : summaryText ? (
                <Typography variant="body2">{summaryText}</Typography>
              ) : (
                <Typography variant="body2" color="text.secondary">
                  {t("aiAssistant.summaryEmpty")}
                </Typography>
              )}
            </Paper>
          </Stack>
        )}

        {tab === "tags" && (
          <Stack spacing={1.5}>
            <Stack direction="row" justifyContent="space-between" alignItems="center">
              <Typography variant="body2" color="text.secondary">
                {t("aiAssistant.tagsHint")}
              </Typography>
              <LoadingButton
                size="small"
                variant="outlined"
                loading={tagsLoading}
                onClick={() => void runSuggestTags()}
                sx={{ textTransform: "none" }}
              >
                <span>{t("aiAssistant.regenerate")}</span>
              </LoadingButton>
            </Stack>
            <Paper variant="outlined" sx={{ p: 2, minHeight: 100, bgcolor: tokens.surfaceSubtle }}>
              {tagsLoading ? (
                <Typography variant="body2" color="text.secondary">
                  {t("aiAssistant.generating")}
                </Typography>
              ) : suggestedTags.length === 0 ? (
                <Typography variant="body2" color="text.secondary">
                  {t("aiAssistant.tagsEmpty")}
                </Typography>
              ) : (
                <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                  {suggestedTags.map((tag) => {
                    const active = selectedTags.includes(tag);
                    return (
                      <Chip
                        key={tag}
                        label={tag}
                        color={active ? "primary" : "default"}
                        variant={active ? "filled" : "outlined"}
                        onClick={() => toggleTag(tag)}
                        clickable
                      />
                    );
                  })}
                </Stack>
              )}
            </Paper>
            {suggestedTags.length > 0 && (
              <Box sx={{ display: "flex", justifyContent: "flex-end" }}>
                <LoadingButton
                  size="small"
                  variant="contained"
                  disableElevation
                  disabled={selectedTags.length === 0}
                  loading={applyingTags}
                  onClick={() => void applySelectedTags()}
                  sx={{ textTransform: "none" }}
                >
                  <span>{t("aiAssistant.applyTags", { count: selectedTags.length })}</span>
                </LoadingButton>
              </Box>
            )}
          </Stack>
        )}

        {tab === "ask" && (
          <Stack spacing={1.5}>
            <Paper
              variant="outlined"
              sx={{
                p: 1.5,
                minHeight: 180,
                maxHeight: 320,
                overflowY: "auto",
                bgcolor: tokens.surfaceSubtle,
              }}
            >
              {turns.length === 0 ? (
                <Typography variant="body2" color="text.secondary">
                  {t("aiAssistant.askEmpty")}
                </Typography>
              ) : (
                <Stack spacing={1.25}>
                  {turns.map((turn, idx) => (
                    <Box
                      key={idx}
                      sx={{
                        p: 1.25,
                        borderRadius: 1.5,
                        bgcolor: turn.role === "user" ? tokens.surface : tokens.canvas,
                        border: `1px solid ${tokens.border}`,
                      }}
                    >
                      <Typography
                        variant="caption"
                        fontWeight={700}
                        color={turn.role === "user" ? "primary.main" : "text.secondary"}
                        sx={{ display: "block", mb: 0.4 }}
                      >
                        {turn.role === "user" ? t("aiAssistant.roleYou") : askModel || t("aiAssistant.roleAssistant")}
                      </Typography>
                      <Typography variant="body2" sx={{ whiteSpace: "pre-wrap", lineHeight: 1.6 }}>
                        {turn.content}
                      </Typography>
                    </Box>
                  ))}
                </Stack>
              )}
            </Paper>
            <Divider />
            <Stack direction="row" spacing={1} alignItems="flex-end">
              <DenseFilledTextField
                fullWidth
                multiline
                maxRows={3}
                placeholder={t("aiAssistant.askPlaceholder")}
                value={question}
                onChange={(e) => setQuestion(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && !e.shiftKey) {
                    e.preventDefault();
                    void handleAsk();
                  }
                }}
              />
              <LoadingButton
                variant="contained"
                disableElevation
                loading={askLoading}
                disabled={!question.trim()}
                onClick={() => void handleAsk()}
                sx={{ textTransform: "none", flexShrink: 0 }}
              >
                <span>{t("aiAssistant.askSubmit")}</span>
              </LoadingButton>
            </Stack>
          </Stack>
        )}
      </DialogContent>

      <DialogActions>
        <Button onClick={onClose}>{t("fileManager.close")}</Button>
      </DialogActions>
    </Dialog>
  );
};

export default DocumentAIDialog;
