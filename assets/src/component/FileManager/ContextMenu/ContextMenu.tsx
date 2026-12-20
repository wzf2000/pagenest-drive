import { Box, Divider, ListItemIcon, ListItemText, Menu, MenuItem, styled, Typography, useTheme } from "@mui/material";
import { useCallback, useMemo } from "react";
import { useTranslation } from "react-i18next";
import { closeContextMenu } from "../../../redux/fileManagerSlice.ts";
import {
  CreateNewDialogType,
  openUploadTaskList,
  setBatchRenameDialog,
  setBatchImageOptimizeDialog,
  setCreateFileRequestDialog,
  setFilingRulesDialog,
  setFolderPresetDialog,
} from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { downloadFiles } from "../../../redux/thunks/download.ts";
import {
  batchGetDirectLinks,
  canToggleStar,
  copyFileDirectLinkReference,
  copyFileMarkdownReference,
  copySelectedToClipboard,
  createNew,
  cutSelectedToClipboard,
  deleteFile,
  dialogBasedMoveCopy,
  enterFolder,
  goToParent,
  goToSharedLink,
  newRemoteDownload,
  openShareDialog,
  openSidebar,
  pasteFromClipboard,
  renameFile,
  restoreFile,
  extractArchive,
  togglePinnedFolder,
  toggleStarredFiles,
} from "../../../redux/thunks/file.ts";
import { refreshFileList, uploadClicked, uploadFromClipboard } from "../../../redux/thunks/filemanager.ts";
import { openViewers } from "../../../redux/thunks/viewer.ts";
import AppFolder from "../../Icons/AppFolder.tsx";
import ArchiveArrow from "../../Icons/ArchiveArrow.tsx";
import ArrowSync from "../../Icons/ArrowSync.tsx";
import BinFullOutlined from "../../Icons/BinFullOutlined.tsx";
import Clipboard from "../../Icons/Clipboard.tsx";
import CloudDownloadOutlined from "../../Icons/CloudDownloadOutlined.tsx";
import CopyOutlined from "../../Icons/CopyOutlined.tsx";
import CutOutlined from "../../Icons/CutOutlined.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import DocumentTextOutlined from "../../Icons/DocumentTextOutlined.tsx";
import Download from "../../Icons/Download.tsx";
import Enter from "../../Icons/Enter.tsx";
import FileAdd from "../../Icons/FileAdd.tsx";
import FolderAdd from "../../Icons/FolderAdd.tsx";
import FolderArrowUp from "../../Icons/FolderArrowUp.tsx";
import FolderLink from "../../Icons/FolderLink.tsx";
import FolderOutlined from "../../Icons/FolderOutlined.tsx";
import HistoryOutlined from "../../Icons/HistoryOutlined.tsx";
import ImageEdit from "../../Icons/ImageEdit.tsx";
import Info from "../../Icons/Info.tsx";
import LinkOutlined from "../../Icons/LinkOutlined.tsx";
import Open from "../../Icons/Open.tsx";
import PinOutlined from "../../Icons/PinOutlined.tsx";
import RenameOutlined from "../../Icons/RenameOutlined.tsx";
import SettingsOutlined from "../../Icons/SettingsOutlined.tsx";
import ShareOutlined from "../../Icons/ShareOutlined.tsx";
import StarFilled from "../../Icons/StarFilled.tsx";
import StarOutlined from "../../Icons/StarOutlined.tsx";
import { resolveStarToggleIntent } from "../../Pages/Knowledge/knowledgeLogic.ts";
import { isFolderPinned } from "../folderPinLogic.ts";
import { FileType } from "../../../api/explorer.ts";
import { isMarkdownFileName } from "../../Viewers/MarkdownEditor/markdownLinks.ts";
import {
  isDocumentCachedOffline,
  removeOfflineDocument,
  resolveOfflineReadingKind,
  saveDocumentFromUrlForOffline,
} from "../../Viewers/offlineReadingCache.ts";
import { getFileEntityUrl } from "../../../api/api.ts";
import { getFileLinkedUri } from "../../../util";
import { enqueueSnackbar } from "notistack";
import { canCopyOrCutItems, hasDriveClipboardItems, isWritablePasteDestination } from "../clipboardLogic.ts";
import { ContextMenuTypes } from "../../../redux/fileManagerSlice.ts";
import Tag from "../../Icons/Tag.tsx";
import Upload from "../../Icons/Upload.tsx";
import WrenchSettings from "../../Icons/WrenchSettings.tsx";
import { SelectType } from "../../Uploader/core";
import { useReloadUploadMenu } from "../../Uploader/core/reload/useReloadUploadMenu.tsx";
import { CascadingSubmenu } from "./CascadingMenu.tsx";
import MoreMenuItems from "./MoreMenuItems.tsx";
import NewFileTemplateMenuItems from "./NewFileTemplateMenuItems.tsx";
import OpenWithMenuItems from "./OpenWithMenuItems.tsx";
import OrganizeMenuItems from "./OrganizeMenuItems.tsx";
import TagMenuItems from "./TagMenuItems.tsx";
import useActionDisplayOpt from "./useActionDisplayOpt.ts";

export const SquareMenu = styled(Menu)(() => ({
  "& .MuiPaper-root": {
    minWidth: "200px",
  },
}));

export const SquareMenuItem = styled(MenuItem)<{ hoverColor?: string }>(({ theme, hoverColor }) => ({
  "&:hover .MuiListItemIcon-root": {
    color: hoverColor ?? theme.palette.primary.main,
  },
}));

export const DenseDivider = styled(Divider)(() => ({
  margin: "4px 0 !important",
}));

export const EmptyMenu = () => {
  const { t } = useTranslation();
  return (
    <Box sx={{ py: 0.5, px: 1, display: "flex", alignItems: "center" }} color={"text.secondary"}>
      <Info sx={{ mr: 1 }} />
      <Typography variant="body2">{t("fileManager.noActionsCanBeDone")}</Typography>
    </Box>
  );
};

export interface ContextMenuProps {
  fmIndex: number;
}

const ContextMenu = ({ fmIndex = 0 }: ContextMenuProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const contextMenuOpen = useAppSelector((state) => state.fileManager[fmIndex].contextMenuOpen);
  const contextMenuType = useAppSelector((state) => state.fileManager[fmIndex].contextMenuType);
  const contextMenuPos = useAppSelector((state) => state.fileManager[fmIndex].contextMenuPos);
  const selected = useAppSelector((state) => state.fileManager[fmIndex].selected);
  const targetOverwrite = useAppSelector((state) => state.fileManager[fmIndex].contextMenuTargets);

  const targets = useMemo(() => {
    const targetsMap = targetOverwrite ?? selected;
    return Object.keys(targetsMap).map((key) => targetsMap[key]);
  }, [targetOverwrite, selected]);

  const parent = useAppSelector((state) => state.fileManager[fmIndex].list?.parent);
  const reloadFolder = useAppSelector((state) => state.fileManager[fmIndex].pure_path);
  const reloadPolicy = useAppSelector((state) => state.fileManager[fmIndex].list?.storage_policy);
  const fileClipboard = useAppSelector((state) => state.globalState.fileClipboard);

  const displayOpt = useActionDisplayOpt(targets, contextMenuType, parent, fmIndex);
  const { canCopy: canClipboardCopy, canCut: canClipboardCut } = useMemo(
    () => (fmIndex === 0 && targets.length > 0 ? canCopyOrCutItems(targets, reloadFolder) : { canCopy: false, canCut: false }),
    [fmIndex, targets, reloadFolder],
  );
  const showPasteHere = useMemo(
    () =>
      fmIndex === 0 &&
      contextMenuType === ContextMenuTypes.empty &&
      hasDriveClipboardItems(fileClipboard) &&
      isWritablePasteDestination(reloadFolder, parent, Boolean(displayOpt.showCreateFile)).writable,
    [fmIndex, contextMenuType, fileClipboard, reloadFolder, parent, displayOpt.showCreateFile],
  );
  const onClose = useCallback(() => {
    dispatch(closeContextMenu({ index: fmIndex, value: undefined }));
  }, [dispatch]);

  const reloadUpload = useReloadUploadMenu({
    active: fmIndex === 0,
    open: fmIndex === 0 && Boolean(contextMenuOpen),
    anchor: contextMenuPos,
    folderUri: reloadFolder,
    policy: reloadPolicy,
    mayUpload: fmIndex === 0 && Boolean(displayOpt.showUpload),
    selected: fmIndex === 0 && targets.length === 1 ? targets[0] : undefined,
    close: onClose,
    openUploadPanel: () => dispatch(openUploadTaskList()),
  });

  const showOpenWithCascading = displayOpt.showOpenWithCascading && displayOpt.showOpenWithCascading();
  const showOpenWith = displayOpt.showOpenWith && displayOpt.showOpenWith();
  let part1 =
    displayOpt.showOpen ||
    showOpenWithCascading ||
    showOpenWith ||
    displayOpt.showEnter ||
    displayOpt.showDownload ||
    displayOpt.showRemoteDownload ||
    displayOpt.showTorrentRemoteDownload ||
    displayOpt.showExtractArchive ||
    displayOpt.showUpload ||
    reloadUpload.resumeVisible;
  const showSingleFileCopyRef =
    targets.length === 1 &&
    targets[0]?.type === FileType.file &&
    (Boolean(displayOpt.showDirectLink) || isMarkdownFileName(targets[0].name));
  const showStarAction = fmIndex === 0 && canToggleStar(targets);
  const starIntent = showStarAction ? resolveStarToggleIntent(targets) : "star";
  const showOfflineAction = fmIndex === 0 && Boolean(displayOpt.showOfflineToggle) && Boolean(targets[0]);
  const targetIsOfflineCached = showOfflineAction ? isDocumentCachedOffline(targets[0]?.id) : false;
  const handleToggleOfflineCache = useCallback(async () => {
    const file = targets[0];
    onClose();
    if (!file) return;
    const kind = resolveOfflineReadingKind(file.name, file.type);
    if (!kind) return;
    try {
      if (isDocumentCachedOffline(file.id)) {
        await removeOfflineDocument(file.id);
        enqueueSnackbar({
          message: t("application:offlinePack.removedToast", {
            defaultValue: "Removed from offline reading pack",
          }),
          variant: "success",
        });
      } else {
        const res = await dispatch(getFileEntityUrl({ uris: [getFileLinkedUri(file)] }));
        const url = res?.urls?.[0]?.url;
        if (!url) throw new Error("Missing download URL");
        await saveDocumentFromUrlForOffline(file, kind, url);
        enqueueSnackbar({
          message: t("application:offlinePack.savedToast", {
            defaultValue: "Saved to offline reading pack",
          }),
          variant: "success",
        });
      }
    } catch {
      enqueueSnackbar({
        message: t("application:offlinePack.saveFailedToast", {
          defaultValue: "Failed to save document offline",
        }),
        variant: "error",
      });
    }
  }, [dispatch, onClose, t, targets]);
  let part2 =
    displayOpt.showCreateFolder ||
    displayOpt.showCreateFile ||
    showPasteHere ||
    displayOpt.showShare ||
    showStarAction ||
    showOfflineAction ||
    displayOpt.showCreateFileRequest ||
    displayOpt.showFilingRules ||
    displayOpt.showFolderPreset ||
    displayOpt.showFolderPin ||
    displayOpt.showRename ||
    displayOpt.showBatchRename ||
    displayOpt.showBatchImageOptimize ||
    displayOpt.showCopy ||
    canClipboardCopy ||
    canClipboardCut ||
    displayOpt.showDirectLink ||
    showSingleFileCopyRef;
  let part3 =
    displayOpt.showTags || displayOpt.showOrganize || displayOpt.showMore || displayOpt.showNewFileFromTemplate;
  let part4 = displayOpt.showInfo || displayOpt.showGoToParent || displayOpt.showGoToSharedLink;
  let part5 = displayOpt.showRestore || displayOpt.showDelete || displayOpt.showRefresh;
  const showDivider1 = part1 && part2;
  const showDivider2 = part2 && part3;
  const showDivider3 = part3 && part4;
  const showDivider4 = part4 && part5;

  const part1Elements = part1 ? (
    <>
      {displayOpt.showUpload && (
        <SquareMenuItem onClick={() => dispatch(uploadClicked(0, SelectType.File))}>
          <ListItemIcon>
            <Upload fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.uploadFiles")}</ListItemText>
        </SquareMenuItem>
      )}
      {reloadUpload.startVisible && (
        <SquareMenuItem onClick={reloadUpload.start} data-testid="upload-reload-start">
          <ListItemIcon>
            <Upload fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:uploader.reload.start")}</ListItemText>
        </SquareMenuItem>
      )}
      {reloadUpload.resumeVisible && (
        <SquareMenuItem onClick={reloadUpload.resume} data-testid="upload-reload-resume">
          <ListItemIcon>
            <ArrowSync fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:uploader.reload.resume")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showEnter && (
        <SquareMenuItem onClick={() => dispatch(enterFolder(0, targets[0]))}>
          <ListItemIcon>
            <Enter fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.enter")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showUpload && (
        <SquareMenuItem onClick={() => dispatch(uploadClicked(0, SelectType.Directory))}>
          <ListItemIcon>
            <FolderArrowUp fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.uploadFolder")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showUpload && (
        <SquareMenuItem onClick={() => dispatch(uploadFromClipboard(0))}>
          <ListItemIcon>
            <Clipboard fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:uploader.uploadFromClipboard")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showRemoteDownload && (
        <SquareMenuItem onClick={() => dispatch(newRemoteDownload(0))}>
          <ListItemIcon>
            <CloudDownloadOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.newRemoteDownloads")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showOpen && (
        <SquareMenuItem onClick={() => dispatch(openViewers(fmIndex, targets[0]))}>
          <ListItemIcon>
            <Open fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.open")}</ListItemText>
        </SquareMenuItem>
      )}
      {showOpenWithCascading && (
        <CascadingSubmenu
          popupId={"openWith"}
          title={t("application:fileManager.openWith")}
          icon={<AppFolder fontSize="small" />}
        >
          <OpenWithMenuItems displayOpt={displayOpt} targets={targets} />
        </CascadingSubmenu>
      )}
      {showOpenWith && (
        <SquareMenuItem onClick={() => dispatch(openViewers(fmIndex, targets[0], targets[0].size, undefined, true))}>
          <ListItemIcon>
            <AppFolder fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.openWith")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showDownload && (
        <SquareMenuItem onClick={() => dispatch(downloadFiles(fmIndex, targets))}>
          <ListItemIcon>
            <Download fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.download")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showExtractArchive && (
        <SquareMenuItem onClick={() => dispatch(extractArchive(fmIndex, targets[0]))}>
          <ListItemIcon>
            <ArchiveArrow fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.extractArchive")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showTorrentRemoteDownload && (
        <SquareMenuItem onClick={() => dispatch(newRemoteDownload(fmIndex, targets[0]))}>
          <ListItemIcon>
            <CloudDownloadOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.createRemoteDownloadForTorrent")}</ListItemText>
        </SquareMenuItem>
      )}
    </>
  ) : undefined;

  const part2Elements = part2 ? (
    <>
      {displayOpt.showCreateFolder && (
        <SquareMenuItem onClick={() => dispatch(createNew(fmIndex, CreateNewDialogType.folder))}>
          <ListItemIcon>
            <FolderAdd fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.newFolder")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showCreateFile && (
        <SquareMenuItem onClick={() => dispatch(createNew(fmIndex, CreateNewDialogType.file))}>
          <ListItemIcon>
            <FileAdd fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.newFile")}</ListItemText>
        </SquareMenuItem>
      )}
      {showPasteHere && (
        <SquareMenuItem onClick={() => dispatch(pasteFromClipboard(fmIndex))}>
          <ListItemIcon>
            <Clipboard fontSize="small" />
          </ListItemIcon>
          <ListItemText>
            {t("application:fileManager.clipboardPasteHere", { defaultValue: "Paste Here" })}
          </ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showShare && (
        <SquareMenuItem onClick={() => dispatch(openShareDialog(fmIndex, targets[0]))}>
          <ListItemIcon>
            <ShareOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.share")}</ListItemText>
        </SquareMenuItem>
      )}
      {showStarAction && (
        <SquareMenuItem onClick={() => dispatch(toggleStarredFiles(fmIndex, targets))}>
          <ListItemIcon>
            {starIntent === "unstar" ? (
              <StarFilled fontSize="small" sx={{ color: "warning.main" }} />
            ) : (
              <StarOutlined fontSize="small" />
            )}
          </ListItemIcon>
          <ListItemText>
            {starIntent === "unstar"
              ? t("application:knowledge.unstarAction", { defaultValue: "Remove Star" })
              : t("application:knowledge.starAction", { defaultValue: "Star" })}
          </ListItemText>
        </SquareMenuItem>
      )}
      {showOfflineAction && (
        <SquareMenuItem onClick={() => void handleToggleOfflineCache()}>
          <ListItemIcon>
            <CloudDownloadOutlined fontSize="small" color={targetIsOfflineCached ? "success" : undefined} />
          </ListItemIcon>
          <ListItemText>
            {targetIsOfflineCached
              ? t("application:offlinePack.menuRemove", { defaultValue: "Remove Offline Cache" })
              : t("application:offlinePack.menuSave", { defaultValue: "Save for Offline Reading" })}
          </ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showCreateFileRequest && (
        <SquareMenuItem
          onClick={() => {
            onClose();
            dispatch(setCreateFileRequestDialog({ open: true, uri: targets[0].path }));
          }}
        >
          <ListItemIcon>
            <FolderArrowUp fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.createFileRequest")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showFilingRules && (
        <SquareMenuItem
          onClick={() => {
            onClose();
            dispatch(setFilingRulesDialog({ open: true, uri: targets[0].path }));
          }}
        >
          <ListItemIcon>
            <SettingsOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>
            {t("application:fileManager.filingRules", { defaultValue: "Auto-Filing Rules" })}
          </ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showFolderPreset && (
        <SquareMenuItem
          onClick={() => {
            onClose();
            dispatch(setFolderPresetDialog({ open: true, target: targets[0] }));
          }}
        >
          <ListItemIcon>
            <SettingsOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>
            {t("application:folderPreset.menuLabel", { defaultValue: "Folder Appearance & Defaults" })}
          </ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showFolderPin && targets[0] && (
        <SquareMenuItem onClick={() => void dispatch(togglePinnedFolder(fmIndex, targets[0]))}>
          <ListItemIcon>
            <PinOutlined
              fontSize="small"
              color={isFolderPinned(targets[0]) ? "primary" : undefined}
            />
          </ListItemIcon>
          <ListItemText>
            {isFolderPinned(targets[0])
              ? t("application:pinnedFolders.unpinAction", { defaultValue: "Unpin from Quick Access" })
              : t("application:pinnedFolders.pinAction", { defaultValue: "Pin to Quick Access" })}
          </ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showRename && (
        <SquareMenuItem onClick={() => dispatch(renameFile(fmIndex, targets[0]))}>
          <ListItemIcon>
            <RenameOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.rename")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showBatchRename && (
        <SquareMenuItem
          onClick={() => {
            onClose();
            dispatch(setBatchRenameDialog({ open: true, files: targets, index: fmIndex }));
          }}
        >
          <ListItemIcon>
            <RenameOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>
            {t("application:fileManager.batchRename", { defaultValue: "Batch Rename" })}
          </ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showBatchImageOptimize && (
        <SquareMenuItem
          onClick={() => {
            onClose();
            dispatch(setBatchImageOptimizeDialog({ open: true, files: targets, index: fmIndex }));
          }}
        >
          <ListItemIcon>
            <ImageEdit fontSize="small" />
          </ListItemIcon>
          <ListItemText>
            {t("application:imageOptimizer.menuItem", { defaultValue: "Batch Optimize Images" })}
          </ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showCopy && (
        <SquareMenuItem onClick={() => dispatch(dialogBasedMoveCopy(fmIndex, targets, true))}>
          <ListItemIcon>
            <CopyOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.copy")}</ListItemText>
        </SquareMenuItem>
      )}
      {canClipboardCopy && (
        <SquareMenuItem onClick={() => dispatch(copySelectedToClipboard(fmIndex, targets))}>
          <ListItemIcon>
            <CopyOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>
            {t("application:fileManager.clipboardCopyAction", { defaultValue: "Copy to Clipboard" })}
          </ListItemText>
        </SquareMenuItem>
      )}
      {canClipboardCut && (
        <SquareMenuItem onClick={() => dispatch(cutSelectedToClipboard(fmIndex, targets))}>
          <ListItemIcon>
            <CutOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>
            {t("application:fileManager.clipboardCutAction", { defaultValue: "Cut" })}
          </ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showDirectLink && (
        <SquareMenuItem onClick={() => dispatch(batchGetDirectLinks(fmIndex, targets))}>
          <ListItemIcon>
            <LinkOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.getSourceLink")}</ListItemText>
        </SquareMenuItem>
      )}
      {showSingleFileCopyRef && targets[0] && (
        <SquareMenuItem onClick={() => dispatch(copyFileMarkdownReference(fmIndex, targets[0]))}>
          <ListItemIcon>
            <DocumentTextOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>
            {t("application:fileManager.copyMarkdownRef", { defaultValue: "Copy Markdown Reference" })}
          </ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showDirectLink && targets.length === 1 && targets[0]?.type === FileType.file && (
        <SquareMenuItem onClick={() => dispatch(copyFileDirectLinkReference(fmIndex, targets[0]))}>
          <ListItemIcon>
            <CopyOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>
            {t("application:fileManager.copyDirectLinkRef", { defaultValue: "Copy Direct Link" })}
          </ListItemText>
        </SquareMenuItem>
      )}
    </>
  ) : undefined;

  const part3Elements = part3 ? (
    <>
      {displayOpt.showTags && (
        <CascadingSubmenu popupId={"tags"} title={t("application:fileManager.tags")} icon={<Tag fontSize="small" />}>
          <TagMenuItems displayOpt={displayOpt} targets={targets} />
        </CascadingSubmenu>
      )}
      {displayOpt.showOrganize && (
        <CascadingSubmenu
          popupId={"organize"}
          title={t("application:fileManager.organize")}
          icon={<BinFullOutlined fontSize="small" />}
        >
          <OrganizeMenuItems displayOpt={displayOpt} targets={targets} />
        </CascadingSubmenu>
      )}
      {displayOpt.showMore && (
        <CascadingSubmenu
          popupId={"more"}
          title={t("application:fileManager.moreActions")}
          icon={<WrenchSettings fontSize="small" />}
        >
          <MoreMenuItems displayOpt={displayOpt} targets={targets} />
        </CascadingSubmenu>
      )}
      {displayOpt.showNewFileFromTemplate && <NewFileTemplateMenuItems displayOpt={displayOpt} targets={targets} />}
    </>
  ) : undefined;

  const part4Elements = part4 ? (
    <>
      {displayOpt.showGoToSharedLink && (
        <SquareMenuItem onClick={() => dispatch(goToSharedLink(fmIndex, targets[0]))}>
          <ListItemIcon>
            <FolderLink fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.goToSharedLink")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showGoToParent && (
        <SquareMenuItem onClick={() => dispatch(goToParent(0, targets[0]))}>
          <ListItemIcon>
            <FolderOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.openParentFolder")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showInfo && (
        <SquareMenuItem onClick={() => dispatch(openSidebar(fmIndex, targets[0]))}>
          <ListItemIcon>
            <Info fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.viewDetails")}</ListItemText>
        </SquareMenuItem>
      )}
    </>
  ) : undefined;

  const part5Elements = part5 ? (
    <>
      {displayOpt.showRestore && (
        <SquareMenuItem onClick={() => dispatch(restoreFile(fmIndex, targets))}>
          <ListItemIcon>
            <HistoryOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.restore")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showDelete && (
        <SquareMenuItem hoverColor={theme.palette.error.light} onClick={() => dispatch(deleteFile(fmIndex, targets))}>
          <ListItemIcon>
            <DeleteOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.delete")}</ListItemText>
        </SquareMenuItem>
      )}
      {displayOpt.showRefresh && (
        <SquareMenuItem onClick={() => dispatch(refreshFileList(fmIndex))}>
          <ListItemIcon>
            <ArrowSync fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.refresh")}</ListItemText>
        </SquareMenuItem>
      )}
    </>
  ) : undefined;

  const allParts = [part1Elements, part2Elements, part3Elements, part4Elements, part5Elements].filter(
    (p) => p != undefined,
  );

  return (
    <>
      <SquareMenu
        keepMounted
        onClose={onClose}
        disableAutoFocusItem
        open={Boolean(contextMenuOpen)}
        anchorReference="anchorPosition"
        anchorPosition={{
          top: contextMenuPos?.y ?? 0,
          left: contextMenuPos?.x ?? 0,
        }}
        MenuListProps={{
          dense: true,
        }}
        componentsProps={{
          root: {
            onContextMenu: (e) => {
              e.preventDefault();
            },
          },
        }}
      >
        {allParts.map((part, index) => (
          <>
            {part}
            {index < allParts.length - 1 && <DenseDivider />}
          </>
        ))}
        {allParts.length == 0 && <EmptyMenu />}
      </SquareMenu>
      {reloadUpload.input}
    </>
  );
};

export default ContextMenu;
