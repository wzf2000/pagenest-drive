import { alpha, Box, Divider, IconButton, Stack, styled, Tooltip, Typography, useMediaQuery, useTheme } from "@mui/material";
import React, { forwardRef } from "react";
import { useTranslation } from "react-i18next";
import { FileResponse } from "../../../api/explorer.ts";
import { clearSelected, ContextMenuTypes } from "../../../redux/fileManagerSlice.ts";
import { setBatchImageOptimizeDialog, setBatchRenameDialog, setSidebar } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { downloadFiles } from "../../../redux/thunks/download.ts";
import {
  canToggleStar,
  copySelectedToClipboard,
  cutSelectedToClipboard,
  deleteFile,
  dialogBasedMoveCopy,
  openFileContextMenu,
  openShareDialog,
  renameFile,
  toggleStarredFiles,
} from "../../../redux/thunks/file.ts";
import { openViewers } from "../../../redux/thunks/viewer.ts";
import { canCopyOrCutItems } from "../../FileManager/clipboardLogic.ts";
import useActionDisplayOpt from "../../FileManager/ContextMenu/useActionDisplayOpt.ts";
import { FileManagerIndex } from "../../FileManager/FileManager.tsx";
import CopyOutlined from "../../Icons/CopyOutlined.tsx";
import CutOutlined from "../../Icons/CutOutlined.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import Dismiss from "../../Icons/Dismiss.tsx";
import Download from "../../Icons/Download.tsx";
import FolderArrowRightOutlined from "../../Icons/FolderArrowRightOutlined.tsx";
import ImageEdit from "../../Icons/ImageEdit.tsx";
import Info from "../../Icons/Info.tsx";
import MoreHorizontal from "../../Icons/MoreHorizontal.tsx";
import Open from "../../Icons/Open.tsx";
import RenameOutlined from "../../Icons/RenameOutlined.tsx";
import ShareOutlined from "../../Icons/ShareOutlined.tsx";
import StarFilled from "../../Icons/StarFilled.tsx";
import StarOutlined from "../../Icons/StarOutlined.tsx";
import { resolveStarToggleIntent } from "../../Pages/Knowledge/knowledgeLogic.ts";

export interface FileSelectedActionsProps {
  targets: FileResponse[];
}

const DockSurface = styled(Box)(({ theme }) => ({
  display: "inline-flex",
  alignItems: "center",
  gap: theme.spacing(0.5),
  padding: theme.spacing(0.65, 1),
  borderRadius: 999,
  backgroundColor:
    theme.palette.mode === "light"
      ? alpha(theme.palette.background.paper, 0.94)
      : alpha(theme.palette.background.paper, 0.94),
  backdropFilter: "blur(14px)",
  WebkitBackdropFilter: "blur(14px)",
  border: `1px solid ${theme.palette.divider}`,
  boxShadow: theme.shadows[6],
  maxWidth: "calc(100vw - 24px)",
}));

const DockIconButton = styled(IconButton)(({ theme }) => ({
  borderRadius: 999,
  width: 34,
  height: 34,
  color: theme.palette.text.primary,
  transition: theme.transitions.create(["background-color", "color", "transform"], {
    duration: theme.transitions.duration.shortest,
  }),
  "&:hover": {
    backgroundColor: theme.palette.action.hover,
    color: theme.palette.primary.main,
  },
  "&:active": {
    transform: "scale(0.95)",
  },
}));

const DockDangerButton = styled(DockIconButton)(({ theme }) => ({
  "&:hover": {
    backgroundColor: alpha(theme.palette.error.main, theme.palette.mode === "light" ? 0.1 : 0.18),
    color: theme.palette.error.main,
  },
}));

const SelectionCountPill = styled(Box)(({ theme }) => ({
  display: "inline-flex",
  alignItems: "center",
  padding: theme.spacing(0.25, 1),
  borderRadius: 999,
  backgroundColor: theme.palette.action.selected,
  color: theme.palette.primary.main,
  fontSize: "0.8rem",
  fontWeight: 600,
  fontVariantNumeric: "tabular-nums",
  whiteSpace: "nowrap",
  userSelect: "none",
}));

const FileSelectedActions = forwardRef(({ targets }: FileSelectedActionsProps, ref: React.Ref<HTMLDivElement>) => {
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const { t } = useTranslation();
  const displayOpt = useActionDisplayOpt(targets, ContextMenuTypes.file);
  const currentPath = useAppSelector(
    (state) => state.fileManager[FileManagerIndex.main]?.pure_path ?? state.fileManager[FileManagerIndex.main]?.path,
  );
  const { canCopy, canCut } = canCopyOrCutItems(targets, currentPath);
  const showStar = canToggleStar(targets);
  const starIntent = showStar ? resolveStarToggleIntent(targets) : "star";

  const onClearSelection = () => {
    dispatch(
      clearSelected({
        index: FileManagerIndex.main,
        value: undefined,
      }),
    );
  };

  const hasPrimaryActions =
    displayOpt.showOpen ||
    displayOpt.showDownload ||
    displayOpt.showShare ||
    showStar ||
    displayOpt.showCopy ||
    canCopy ||
    canCut ||
    displayOpt.showMove ||
    displayOpt.showRename ||
    displayOpt.showBatchRename ||
    displayOpt.showBatchImageOptimize ||
    displayOpt.showInfo ||
    displayOpt.showDelete;

  return (
    <DockSurface
      ref={ref}
      role="toolbar"
      aria-label={t("application:navbar.objectsSelected", { num: targets.length })}
      onClick={(e) => e.stopPropagation()}
    >
      <Tooltip title={`${t("application:fileManager.selectNone")} (Esc)`}>
        <DockIconButton size="small" onClick={onClearSelection} aria-label={t("application:fileManager.selectNone")}>
          <Dismiss fontSize="small" />
        </DockIconButton>
      </Tooltip>

      <SelectionCountPill>
        <Typography component="span" variant="caption" sx={{ fontWeight: 600, color: "inherit" }}>
          {t("application:navbar.objectsSelected", {
            num: targets.length,
          })}
        </Typography>
      </SelectionCountPill>

      {hasPrimaryActions && <Divider orientation="vertical" flexItem sx={{ mx: 0.5, my: 0.5 }} />}

      <Stack direction="row" spacing={0.25} alignItems="center">
        {!isMobile && displayOpt.showOpen && (
          <Tooltip title={t("application:fileManager.open")}>
            <DockIconButton size="small" onClick={() => dispatch(openViewers(FileManagerIndex.main, targets[0]))}>
              <Open fontSize="small" />
            </DockIconButton>
          </Tooltip>
        )}
        {displayOpt.showDownload && (
          <Tooltip title={t("application:fileManager.download")}>
            <DockIconButton size="small" onClick={() => dispatch(downloadFiles(FileManagerIndex.main, targets))}>
              <Download fontSize="small" />
            </DockIconButton>
          </Tooltip>
        )}
        {displayOpt.showShare && (
          <Tooltip title={t("application:fileManager.share")}>
            <DockIconButton size="small" onClick={() => dispatch(openShareDialog(FileManagerIndex.main, targets[0]))}>
              <ShareOutlined fontSize="small" />
            </DockIconButton>
          </Tooltip>
        )}
        {showStar && (
          <Tooltip
            title={`${
              starIntent === "unstar"
                ? t("application:knowledge.unstarAction", { defaultValue: "Remove Star" })
                : t("application:knowledge.starAction", { defaultValue: "Star" })
            } (S)`}
          >
            <DockIconButton
              size="small"
              aria-label={
                starIntent === "unstar"
                  ? t("application:knowledge.unstarAction", { defaultValue: "Remove Star" })
                  : t("application:knowledge.starAction", { defaultValue: "Star" })
              }
              onClick={() => dispatch(toggleStarredFiles(FileManagerIndex.main, targets))}
            >
              {starIntent === "unstar" ? (
                <StarFilled fontSize="small" sx={{ color: "warning.main" }} />
              ) : (
                <StarOutlined fontSize="small" />
              )}
            </DockIconButton>
          </Tooltip>
        )}
        {!isMobile && displayOpt.showCopy && (
          <Tooltip title={t("application:fileManager.copy")}>
            <DockIconButton
              size="small"
              onClick={() => dispatch(dialogBasedMoveCopy(FileManagerIndex.main, targets, true))}
            >
              <CopyOutlined fontSize="small" />
            </DockIconButton>
          </Tooltip>
        )}
        {canCopy && (
          <Tooltip title={`${t("application:fileManager.clipboardCopyAction", { defaultValue: "Copy to Clipboard" })} (⌘C)`}>
            <DockIconButton
              size="small"
              aria-label={t("application:fileManager.clipboardCopyAction", { defaultValue: "Copy to Clipboard" })}
              onClick={() => dispatch(copySelectedToClipboard(FileManagerIndex.main, targets))}
            >
              <CopyOutlined fontSize="small" />
            </DockIconButton>
          </Tooltip>
        )}
        {canCut && (
          <Tooltip title={`${t("application:fileManager.clipboardCutAction", { defaultValue: "Cut" })} (⌘X)`}>
            <DockIconButton
              size="small"
              aria-label={t("application:fileManager.clipboardCutAction", { defaultValue: "Cut" })}
              onClick={() => dispatch(cutSelectedToClipboard(FileManagerIndex.main, targets))}
            >
              <CutOutlined fontSize="small" />
            </DockIconButton>
          </Tooltip>
        )}
        {!isMobile && displayOpt.showMove && (
          <Tooltip title={t("application:fileManager.move")}>
            <DockIconButton
              size="small"
              onClick={() => dispatch(dialogBasedMoveCopy(FileManagerIndex.main, targets, false))}
            >
              <FolderArrowRightOutlined fontSize="small" />
            </DockIconButton>
          </Tooltip>
        )}
        {!isMobile && displayOpt.showRename && (
          <Tooltip title={t("application:fileManager.rename")}>
            <DockIconButton size="small" onClick={() => dispatch(renameFile(FileManagerIndex.main, targets[0]))}>
              <RenameOutlined fontSize="small" />
            </DockIconButton>
          </Tooltip>
        )}
        {displayOpt.showBatchRename && (
          <Tooltip title={t("application:fileManager.batchRename", { defaultValue: "Batch Rename" })}>
            <DockIconButton
              size="small"
              onClick={() => dispatch(setBatchRenameDialog({ open: true, files: targets, index: FileManagerIndex.main }))}
            >
              <RenameOutlined fontSize="small" />
            </DockIconButton>
          </Tooltip>
        )}
        {displayOpt.showBatchImageOptimize && (
          <Tooltip title={t("application:imageOptimizer.menuItem", { defaultValue: "Batch Optimize Images" })}>
            <DockIconButton
              size="small"
              aria-label={t("application:imageOptimizer.menuItem", { defaultValue: "Batch Optimize Images" })}
              onClick={() =>
                dispatch(setBatchImageOptimizeDialog({ open: true, files: targets, index: FileManagerIndex.main }))
              }
            >
              <ImageEdit fontSize="small" />
            </DockIconButton>
          </Tooltip>
        )}
        {!isMobile && displayOpt.showInfo && (
          <Tooltip title={t("application:fileManager.details")}>
            <DockIconButton
              size="small"
              onClick={() => dispatch(setSidebar({ open: true, target: targets[0] }))}
            >
              <Info fontSize="small" />
            </DockIconButton>
          </Tooltip>
        )}
        {displayOpt.showDelete && (
          <Tooltip title={t("application:fileManager.delete")}>
            <DockDangerButton size="small" onClick={() => dispatch(deleteFile(FileManagerIndex.main, targets))}>
              <DeleteOutlined fontSize="small" />
            </DockDangerButton>
          </Tooltip>
        )}
      </Stack>

      <Divider orientation="vertical" flexItem sx={{ mx: 0.5, my: 0.5 }} />

      <Tooltip title={t("application:navbar.showMore")}>
        <DockIconButton
          size="small"
          aria-label={t("application:navbar.showMore")}
          onClick={(e) => dispatch(openFileContextMenu(FileManagerIndex.main, targets[0], false, e))}
        >
          <MoreHorizontal fontSize="small" />
        </DockIconButton>
      </Tooltip>
    </DockSurface>
  );
});

export default FileSelectedActions;
