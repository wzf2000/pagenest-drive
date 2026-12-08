import { Box, Button, Chip, Divider, Link, Stack, Typography } from "@mui/material";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { FileResponse, FileType, Metadata } from "../../../api/explorer.ts";
import {
  setDirectLinkManagementDialog,
  setManageShareDialog,
  setQuickLook,
  setShareLinkDialog,
  setVersionControlDialog,
} from "../../../redux/globalStateSlice.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { downloadSingleFile } from "../../../redux/thunks/download.ts";
import { loadFileThumb, openFile } from "../../../redux/thunks/file.ts";
import SessionManager from "../../../session";
import { copyToClipboard, sizeToString } from "../../../util";
import TimeBadge from "../../Common/TimeBadge.tsx";
import ArrowDown from "../../Icons/ArrowDown.tsx";
import Eye from "../../Icons/Eye.tsx";
import HistoryOutlined from "../../Icons/HistoryOutlined.tsx";
import LinkOutlined from "../../Icons/LinkOutlined.tsx";
import Open from "../../Icons/Open.tsx";
import ShareOutlined from "../../Icons/ShareOutlined.tsx";
import { formatReadingProgressBadge, readReadingProgress } from "../../Viewers/readingProgress.ts";
import { DisplayOption } from "../ContextMenu/useActionDisplayOpt.ts";
import { FileManagerIndex } from "../FileManager.tsx";
import { detectQuickLookKind, summarizeShareAndVersions } from "../inspectorNavigation.ts";
import BasicInfo from "./BasicInfo.tsx";
import CustomProps from "./CustomProps/CustomProps.tsx";
import Data from "./Data.tsx";
import MediaInfo from "./MediaInfo.tsx";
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
      <MediaInfo target={target} />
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
                  {summary.totalShares > 0 ? t("application:fileManager.manage") : t("application:fileManager.create")}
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
      <Data target={target} />
    </Stack>
  );
};

export default Details;
