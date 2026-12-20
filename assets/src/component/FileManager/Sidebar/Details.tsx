import { Box, Button, Chip, CircularProgress, Divider, Link, List, ListItemButton, ListItemText, Stack, Typography } from "@mui/material";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { getFileInfo } from "../../../api/api.ts";
import { BacklinkItemDTO, sendGetDocumentBacklinks } from "../../../api/extDocs.ts";
import { isAITextExtractableFile, useIntelligenceEnabled } from "../../../api/extIntelligence.ts";
import { FileResponse, FileType, Metadata } from "../../../api/explorer.ts";
import {
  setDirectLinkManagementDialog,
  setFilingRulesDialog,
  setManageShareDialog,
  setMarkdownViewer,
  setQuickLook,
  setShareLinkDialog,
  setVersionControlDialog,
} from "../../../redux/globalStateSlice.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { downloadSingleFile } from "../../../redux/thunks/download.ts";
import {
  copyFileDirectLinkReference,
  copyFileMarkdownReference,
  loadFileThumb,
  openFile,
} from "../../../redux/thunks/file.ts";
import SessionManager from "../../../session";
import { copyToClipboard, sizeToString } from "../../../util";
import CrUri, { Filesystem } from "../../../util/uri.ts";
import TimeBadge from "../../Common/TimeBadge.tsx";
import ArrowDown from "../../Icons/ArrowDown.tsx";
import BranchForkLink from "../../Icons/BranchForkLink.tsx";
import CopyOutlined from "../../Icons/CopyOutlined.tsx";
import DocumentTextOutlined from "../../Icons/DocumentTextOutlined.tsx";
import Eye from "../../Icons/Eye.tsx";
import HistoryOutlined from "../../Icons/HistoryOutlined.tsx";
import LinkOutlined from "../../Icons/LinkOutlined.tsx";
import Open from "../../Icons/Open.tsx";
import SettingsOutlined from "../../Icons/SettingsOutlined.tsx";
import ShareOutlined from "../../Icons/ShareOutlined.tsx";
import Sparkle from "../../Icons/Sparkle.tsx";
import DocumentAIDialog, { DocumentAITab } from "../../Viewers/DocumentAIDialog.tsx";
import { formatWikilinkReference, isMarkdownFileName } from "../../Viewers/MarkdownEditor/markdownLinks.ts";
import { formatReadingProgressBadge, readReadingProgress } from "../../Viewers/readingProgress.ts";
import { DisplayOption } from "../ContextMenu/useActionDisplayOpt.ts";
import { FileManagerIndex } from "../FileManager.tsx";
import { detectQuickLookKind, summarizeShareAndVersions } from "../inspectorNavigation.ts";
import BasicInfo from "./BasicInfo.tsx";
import CustomProps from "./CustomProps/CustomProps.tsx";
import Data from "./Data.tsx";
import DiscussionSection from "./DiscussionSection.tsx";
import MediaInfo from "./MediaInfo.tsx";
import StructuredMetaCard from "./StructuredMetaCard.tsx";
import Tags from "./Tags.tsx";

export interface DetailsProps {
  inPhotoViewer?: boolean;
  target: FileResponse;
  setTarget: (target: FileResponse | undefined | null) => void;
  targetDisplayOptions?: DisplayOption;
}

const InfoBlock = ({ title, children }: { title: string; children: React.ReactNode }) => {
  return (
    <Box>
      <Typography variant={"body2"}>{title}</Typography>
      <Typography variant={"body2"} color={"text.secondary"}>
        {children}
      </Typography>
    </Box>
  );
};

const Details = ({ target, inPhotoViewer, setTarget, targetDisplayOptions }: DetailsProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const [thumbSrc, setThumbSrc] = useState<string | null>(null);
  const thumbDisabled = target.metadata?.[Metadata.thumbDisabled];

  useEffect(() => {
    let cancelled = false;
    setThumbSrc(null);
    if (target.type === FileType.file && thumbDisabled === undefined) {
      dispatch(loadFileThumb(FileManagerIndex.main, target)).then((src) => {
        if (!cancelled) {
          setThumbSrc(src);
        }
      });
    }
    return () => {
      cancelled = true;
    };
  }, [target.path, thumbDisabled, dispatch]);

  const summary = useMemo(() => summarizeShareAndVersions(target), [target]);
  const quickLookKind = useMemo(() => detectQuickLookKind(target), [target]);
  const isMarkdown = target.type === FileType.file && isMarkdownFileName(target.name);
  const aiEnabled = useIntelligenceEnabled();
  const canRunAI = aiEnabled && target.type === FileType.file && isAITextExtractableFile(target.name);
  const [aiDialogState, setAiDialogState] = useState<{ open: boolean; tab: DocumentAITab }>({
    open: false,
    tab: "summary",
  });
  const canConfigureFilingRules = useMemo(() => {
    if (target.type !== FileType.folder || !target.owned) {
      return false;
    }
    try {
      const uri = new CrUri(target.path);
      return (
        uri.fs() === Filesystem.my &&
        (!target.metadata || (!target.metadata[Metadata.share_redirect] && !target.metadata[Metadata.restore_uri]))
      );
    } catch {
      return false;
    }
  }, [target]);

  const [backlinks, setBacklinks] = useState<BacklinkItemDTO[]>([]);
  const [backlinksLoading, setBacklinksLoading] = useState(false);

  useEffect(() => {
    let cancelled = false;
    if (!isMarkdown || !target.id) {
      setBacklinks([]);
      setBacklinksLoading(false);
      return;
    }
    setBacklinksLoading(true);
    dispatch(sendGetDocumentBacklinks(target.id, true))
      .then((res) => {
        if (!cancelled) {
          setBacklinks(res?.items ?? []);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setBacklinks([]);
        }
      })
      .finally(() => {
        if (!cancelled) {
          setBacklinksLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [dispatch, isMarkdown, target.id, target.updated_at]);
  const readingBadge = useMemo(() => {
    if (target.type !== FileType.file) {
      return null;
    }
    return formatReadingProgressBadge(readReadingProgress(SessionManager, target.id));
  }, [target.id, target.type, target.updated_at]);

  const showShareSection =
    Boolean(target.extended_info) &&
    (summary.totalShares > 0 ||
      summary.directLinksCount > 0 ||
      Boolean(targetDisplayOptions?.showShare) ||
      Boolean(targetDisplayOptions?.showDirectLink));

  const showVersionSection =
    target.type === FileType.file &&
    Boolean(target.extended_info) &&
    (summary.versionCount > 0 || Boolean(targetDisplayOptions?.showVersionControl));

  return (
    <Stack spacing={1.25}>
      {!inPhotoViewer && (
        <Box
          sx={{
            borderRadius: 1.5,
            border: "1px solid",
            borderColor: "divider",
            bgcolor: "background.default",
            overflow: "hidden",
          }}
        >
          {thumbSrc ? (
            <Box
              onClick={() => dispatch(setQuickLook({ open: true, file: target }))}
              sx={{
                position: "relative",
                cursor: "pointer",
                bgcolor: "background.default",
                "&:hover .ql-badge": {
                  opacity: 1,
                },
              }}
            >
              <Box
                onError={() => {
                  setThumbSrc(null);
                }}
                src={thumbSrc}
                alt={target.name}
                sx={{
                  display: "block",
                  width: "100%",
                  maxHeight: 196,
                  minHeight: 112,
                  objectFit: "cover",
                }}
                component={"img"}
              />
              <Box
                className="ql-badge"
                sx={{
                  position: "absolute",
                  right: 8,
                  bottom: 8,
                  px: 1,
                  py: 0.25,
                  borderRadius: 1,
                  bgcolor: "rgba(20, 24, 22, 0.72)",
                  color: "#FFFFFF",
                  fontSize: "0.75rem",
                  opacity: 0.85,
                  transition: "opacity 150ms ease",
                  display: "flex",
                  alignItems: "center",
                  gap: 0.5,
                }}
              >
                <Eye sx={{ fontSize: 14 }} />
                <span>{t("application:fileManager.quickLook")}</span>
              </Box>
            </Box>
          ) : (
            <Box sx={{ px: 1.5, py: 1.25 }}>
              <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                <Typography variant="caption" color="text.secondary" sx={{ textTransform: "uppercase", letterSpacing: "0.05em" }}>
                  {target.type === FileType.folder
                    ? t("application:fileManager.folder")
                    : t(`application:fileManager.quickLookKind_${quickLookKind}`, {
                        defaultValue: quickLookKind.toUpperCase(),
                      })}
                </Typography>
                {readingBadge && (
                  <Chip
                    size="small"
                    color="primary"
                    variant="outlined"
                    label={readingBadge}
                    sx={{ height: 20, fontSize: "0.6875rem", fontVariantNumeric: "tabular-nums" }}
                  />
                )}
              </Stack>
              <Typography
                variant="caption"
                color="text.secondary"
                sx={{ display: "block", mt: 0.5, fontVariantNumeric: "tabular-nums" }}
              >
                {t("application:fileManager.modified")}: <TimeBadge variant="caption" datetime={target.updated_at} />
              </Typography>
            </Box>
          )}
          <Divider />
          <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.75, p: 1 }}>
            {target.type === FileType.file && (
              <Button
                size="small"
                variant="outlined"
                startIcon={<Eye sx={{ fontSize: 15 }} />}
                onClick={() => dispatch(setQuickLook({ open: true, file: target }))}
                sx={{ textTransform: "none", px: 1, py: 0.25, minHeight: 28, fontSize: "0.75rem" }}
              >
                {t("application:fileManager.quickLook")}
              </Button>
            )}
            {(target.type === FileType.folder || targetDisplayOptions?.showOpen) && (
              <Button
                size="small"
                variant="outlined"
                startIcon={<Open sx={{ fontSize: 15 }} />}
                onClick={() => dispatch(openFile(FileManagerIndex.main, target))}
                sx={{ textTransform: "none", px: 1, py: 0.25, minHeight: 28, fontSize: "0.75rem" }}
              >
                {t("application:fileManager.open")}
              </Button>
            )}
            {target.type === FileType.file && targetDisplayOptions?.showDownload && (
              <Button
                size="small"
                variant="outlined"
                startIcon={<ArrowDown sx={{ fontSize: 15 }} />}
                onClick={() => dispatch(downloadSingleFile(target))}
                sx={{ textTransform: "none", px: 1, py: 0.25, minHeight: 28, fontSize: "0.75rem" }}
              >
                {t("application:fileManager.download")}
              </Button>
            )}
            {targetDisplayOptions?.showShare && (
              <Button
                size="small"
                variant="outlined"
                startIcon={<ShareOutlined sx={{ fontSize: 15 }} />}
                onClick={() => dispatch(setShareLinkDialog({ open: true, file: target }))}
                sx={{ textTransform: "none", px: 1, py: 0.25, minHeight: 28, fontSize: "0.75rem" }}
              >
                {t("application:fileManager.share")}
              </Button>
            )}
            {target.type === FileType.file && (targetDisplayOptions?.showDirectLink || isMarkdown) && (
              <Button
                size="small"
                variant="outlined"
                startIcon={<DocumentTextOutlined sx={{ fontSize: 15 }} />}
                onClick={() => dispatch(copyFileMarkdownReference(FileManagerIndex.main, target))}
                sx={{ textTransform: "none", px: 1, py: 0.25, minHeight: 28, fontSize: "0.75rem" }}
              >
                {t("application:fileManager.copyMarkdownRefShort", { defaultValue: "Markdown" })}
              </Button>
            )}
            {target.type === FileType.file && targetDisplayOptions?.showDirectLink && (
              <Button
                size="small"
                variant="outlined"
                startIcon={<CopyOutlined sx={{ fontSize: 15 }} />}
                onClick={() => dispatch(copyFileDirectLinkReference(FileManagerIndex.main, target))}
                sx={{ textTransform: "none", px: 1, py: 0.25, minHeight: 28, fontSize: "0.75rem" }}
              >
                {t("application:fileManager.copyDirectLinkShort", { defaultValue: "Direct Link" })}
              </Button>
            )}
            {isMarkdown && (
              <Button
                size="small"
                variant="outlined"
                startIcon={<BranchForkLink sx={{ fontSize: 15 }} />}
                onClick={() => copyToClipboard(formatWikilinkReference(target.name))}
                sx={{ textTransform: "none", px: 1, py: 0.25, minHeight: 28, fontSize: "0.75rem" }}
              >
                {t("application:fileManager.copyWikilinkShort", { defaultValue: "[[Link]]" })}
              </Button>
            )}
            {canConfigureFilingRules && (
              <Button
                size="small"
                variant="outlined"
                startIcon={<SettingsOutlined sx={{ fontSize: 15 }} />}
                onClick={() => dispatch(setFilingRulesDialog({ open: true, uri: target.path }))}
                sx={{ textTransform: "none", px: 1, py: 0.25, minHeight: 28, fontSize: "0.75rem" }}
              >
                {t("application:fileManager.filingRulesShort", { defaultValue: "Auto-File" })}
              </Button>
            )}
            {canRunAI && (
              <>
                <Button
                  size="small"
                  variant="outlined"
                  startIcon={<Sparkle sx={{ fontSize: 15 }} />}
                  onClick={() => setAiDialogState({ open: true, tab: "summary" })}
                  sx={{ textTransform: "none", px: 1, py: 0.25, minHeight: 28, fontSize: "0.75rem" }}
                >
                  {t("application:aiAssistant.actionSummarize", { defaultValue: "Summarize" })}
                </Button>
                <Button
                  size="small"
                  variant="outlined"
                  onClick={() => setAiDialogState({ open: true, tab: "ask" })}
                  sx={{ textTransform: "none", px: 1, py: 0.25, minHeight: 28, fontSize: "0.75rem" }}
                >
                  {t("application:aiAssistant.actionAsk", { defaultValue: "Ask AI" })}
                </Button>
              </>
            )}
          </Box>
        </Box>
      )}
      {thumbSrc && readingBadge && !inPhotoViewer && (
        <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
          <Chip
            size="small"
            color="primary"
            variant="outlined"
            label={`${t("application:fileManager.readingProgress")}: ${readingBadge}`}
            sx={{ fontVariantNumeric: "tabular-nums" }}
          />
        </Box>
      )}
      <MediaInfo target={target} previewSrc={thumbSrc} inPhotoViewer={inPhotoViewer} />
      <StructuredMetaCard target={target} setTarget={setTarget} />
      <CustomProps file={target} setTarget={setTarget} targetDisplayOptions={targetDisplayOptions} />
      <BasicInfo target={target} />
      <Tags target={target} />
      {showShareSection && (
        <Box>
          <Typography sx={{ pt: 1, pb: 0.5 }} color="textPrimary" fontWeight={500} variant={"subtitle1"}>
            {t("application:fileManager.linksAndShares")}
          </Typography>
          <Stack
            spacing={0.75}
            sx={{
              p: 1.25,
              borderRadius: 1,
              border: "1px solid",
              borderColor: "divider",
              bgcolor: "background.default",
              fontVariantNumeric: "tabular-nums",
            }}
          >
            <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
              <Stack direction="row" alignItems="center" spacing={0.75}>
                <ShareOutlined fontSize="small" color="action" />
                <Typography variant="body2">
                  {summary.totalShares > 0
                    ? t("application:fileManager.shareStatusSummary", {
                        active: summary.activeShares,
                        expired: summary.expiredShares,
                      })
                    : t("application:fileManager.noActiveShares")}
                </Typography>
              </Stack>
              <Stack direction="row" spacing={1} sx={{ flexShrink: 0 }}>
                {summary.primaryShareUrl && (
                  <Link
                    href="#"
                    variant="caption"
                    underline="hover"
                    onClick={(e) => {
                      e.preventDefault();
                      copyToClipboard(summary.primaryShareUrl!);
                    }}
                  >
                    {t("application:fileManager.copy")}
                  </Link>
                )}
                <Link
                  href="#"
                  variant="caption"
                  underline="hover"
                  onClick={(e) => {
                    e.preventDefault();
                    if (summary.totalShares > 0) {
                      dispatch(setManageShareDialog({ open: true, file: target }));
                    } else {
                      dispatch(setShareLinkDialog({ open: true, file: target }));
                    }
                  }}
                >
                  {summary.totalShares > 0 ? t("application:fileManager.manage") : t("application:modals.create")}
                </Link>
              </Stack>
            </Stack>
            {summary.totalShares > 0 && (
              <Typography variant="caption" color="text.secondary">
                {t("application:fileManager.shareMetrics", {
                  views: summary.totalShareViews,
                  downloads: summary.totalShareDownloads,
                })}
              </Typography>
            )}
            {target.type === FileType.file && (summary.directLinksCount > 0 || targetDisplayOptions?.showDirectLink) && (
              <>
                <Divider />
                <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                  <Stack direction="row" alignItems="center" spacing={0.75}>
                    <LinkOutlined fontSize="small" color="action" />
                    <Typography variant="body2">
                      {t("application:fileManager.directLinksCount", {
                        count: summary.directLinksCount,
                        downloads: summary.totalDirectLinkDownloads,
                      })}
                    </Typography>
                  </Stack>
                  <Stack direction="row" spacing={1} sx={{ flexShrink: 0 }}>
                    {summary.latestDirectLinkUrl && (
                      <Link
                        href="#"
                        variant="caption"
                        underline="hover"
                        onClick={(e) => {
                          e.preventDefault();
                          copyToClipboard(summary.latestDirectLinkUrl!);
                        }}
                      >
                        {t("application:fileManager.copy")}
                      </Link>
                    )}
                    <Link
                      href="#"
                      variant="caption"
                      underline="hover"
                      onClick={(e) => {
                        e.preventDefault();
                        dispatch(setDirectLinkManagementDialog({ open: true, file: target }));
                      }}
                    >
                      {t("application:fileManager.manage")}
                    </Link>
                  </Stack>
                </Stack>
              </>
            )}
          </Stack>
        </Box>
      )}
      {isMarkdown && (
        <Box>
          <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ pt: 1, pb: 0.5 }}>
            <Stack direction="row" alignItems="center" spacing={0.75}>
              <BranchForkLink fontSize="small" color="action" />
              <Typography color="textPrimary" fontWeight={500} variant={"subtitle1"}>
                {t("application:fileManager.backlinksTitle", {
                  count: backlinks.length,
                  defaultValue: "Backlinks ({{count}})",
                })}
              </Typography>
            </Stack>
            {backlinksLoading && <CircularProgress size={14} />}
          </Stack>
          <Box
            sx={{
              borderRadius: 1,
              border: "1px solid",
              borderColor: "divider",
              bgcolor: "background.default",
              overflow: "hidden",
            }}
          >
            {backlinks.length === 0 ? (
              <Typography variant="caption" color="text.secondary" sx={{ display: "block", p: 1.25 }}>
                {backlinksLoading
                  ? t("application:fileManager.loadingBacklinks", { defaultValue: "Scanning document links..." })
                  : t("application:fileManager.noBacklinks", {
                      defaultValue: "No Markdown notes link to this document yet.",
                    })}
              </Typography>
            ) : (
              <List dense disablePadding>
                {backlinks.map((bl, idx) => (
                  <Box key={bl.file_id}>
                    {idx > 0 && <Divider />}
                    <ListItemButton
                      sx={{ py: 0.75, px: 1.25, alignItems: "flex-start" }}
                      onClick={() => {
                        void dispatch(getFileInfo({ id: bl.file_id })).then((docFile) => {
                          dispatch(
                            setMarkdownViewer({
                              open: true,
                              file: docFile,
                              version: docFile.primary_entity,
                            }),
                          );
                        });
                      }}
                    >
                      <ListItemText
                        primary={
                          <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={0.75}>
                            <Typography variant="body2" fontWeight={500} noWrap>
                              {bl.file_name}
                            </Typography>
                            <Chip
                              size="small"
                              variant="outlined"
                              label={bl.match_type === "wikilink" ? "[[ ]]" : "./md"}
                              sx={{ height: 18, fontSize: "0.65rem", flexShrink: 0 }}
                            />
                          </Stack>
                        }
                        secondary={
                          <Stack spacing={0.25} sx={{ mt: 0.25 }}>
                            <Typography variant="caption" color="text.secondary" noWrap>
                              {bl.virtual_path}
                            </Typography>
                            {bl.snippet && (
                              <Typography
                                variant="caption"
                                color="text.secondary"
                                sx={{
                                  display: "-webkit-box",
                                  WebkitLineClamp: 2,
                                  WebkitBoxOrient: "vertical",
                                  overflow: "hidden",
                                }}
                              >
                                {bl.snippet}
                              </Typography>
                            )}
                          </Stack>
                        }
                      />
                    </ListItemButton>
                  </Box>
                ))}
              </List>
            )}
          </Box>
        </Box>
      )}
      {showVersionSection && (
        <Box>
          <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ pt: 1, pb: 0.5 }}>
            <Typography color="textPrimary" fontWeight={500} variant={"subtitle1"}>
              {t("application:fileManager.versionSummary")}
            </Typography>
            <Link
              href="#"
              variant="caption"
              underline="hover"
              onClick={(e) => {
                e.preventDefault();
                dispatch(setVersionControlDialog({ open: true, file: target }));
              }}
            >
              {t("application:fileManager.manageVersions")}
            </Link>
          </Stack>
          <Stack
            spacing={0.75}
            sx={{
              p: 1.25,
              borderRadius: 1,
              border: "1px solid",
              borderColor: "divider",
              bgcolor: "background.default",
              fontVariantNumeric: "tabular-nums",
            }}
          >
            <Stack direction="row" alignItems="center" spacing={0.75}>
              <HistoryOutlined fontSize="small" color="action" />
              <Typography variant="body2">
                {summary.versionCount > 0
                  ? t("application:fileManager.versionsCountSize", {
                      count: summary.versionCount,
                      size: sizeToString(summary.totalVersionBytes),
                    })
                  : t("application:fileManager.noVersionHistory")}
              </Typography>
            </Stack>
            {summary.recentVersions.map((ver) => (
              <Stack
                key={ver.id}
                direction="row"
                alignItems="center"
                justifyContent="space-between"
                spacing={1}
                sx={{ pl: 3.25 }}
              >
                <Stack direction="row" alignItems="center" spacing={0.75} sx={{ minWidth: 0 }}>
                  <TimeBadge variant="caption" datetime={ver.createdAt} />
                  {ver.isCurrent && (
                    <Chip
                      size="small"
                      label={t("application:fileManager.currentVersion")}
                      color="primary"
                      variant="outlined"
                      sx={{ height: 18, fontSize: "0.6875rem" }}
                    />
                  )}
                </Stack>
                <Typography variant="caption" color="text.secondary" sx={{ flexShrink: 0 }}>
                  {sizeToString(ver.size)}
                </Typography>
              </Stack>
            ))}
          </Stack>
        </Box>
      )}
      {target.type === FileType.file && !target.metadata?.[Metadata.restore_uri] && target.owned && (
        <DiscussionSection target={target} />
      )}
      {aiEnabled && (
        <DocumentAIDialog
          open={aiDialogState.open}
          initialTab={aiDialogState.tab}
          onClose={() => setAiDialogState((prev) => ({ ...prev, open: false }))}
          file={target}
        />
      )}
      <Data target={target} />
    </Stack>
  );
};

export default Details;
