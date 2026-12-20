import { ListItemIcon, ListItemText, MenuProps, Typography, useMediaQuery, useTheme } from "@mui/material";
import { usePopupState } from "material-ui-popup-state/hooks";
import { useCallback, useContext } from "react";
import { useTranslation } from "react-i18next";
import { getExtShareCapabilities } from "../../../api/extShare.ts";
import { clearSelected } from "../../../redux/fileManagerSlice.ts";
import {
  setCreateFileRequestDialog,
  setFilingRulesDialog,
  setFolderPresetDialog,
} from "../../../redux/globalStateSlice.ts";
import { isVaultVirtualPath } from "../folderPresetLogic.ts";
import { canPinFolder, isFolderPinned } from "../folderPinLogic.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { createShareShortcut, isMacbook, togglePinnedFolder } from "../../../redux/thunks/file.ts";
import { inverseSelection, pinCurrentView, refreshFileList, selectAll } from "../../../redux/thunks/filemanager.ts";
import SessionManager from "../../../session";
import { Filesystem } from "../../../util/uri.ts";
import { KeyIndicator } from "../../Frame/NavBar/SearchBar.tsx";
import ArrowSync from "../../Icons/ArrowSync.tsx";
import Border from "../../Icons/Border.tsx";
import BorderAll from "../../Icons/BorderAll.tsx";
import BorderInside from "../../Icons/BorderInside.tsx";
import FolderLink from "../../Icons/FolderLink.tsx";
import FolderArrowUp from "../../Icons/FolderArrowUp.tsx";
import PinOutlined from "../../Icons/PinOutlined.tsx";
import SettingsOutlined from "../../Icons/SettingsOutlined.tsx";
import { DenseDivider, SquareMenu, SquareMenuItem } from "../ContextMenu/ContextMenu.tsx";
import { FmIndexContext } from "../FmIndexContext.tsx";

const MoreActionMenu = ({ onClose, ...rest }: MenuProps) => {
  const { t } = useTranslation();
  const fmIndex = useContext(FmIndexContext);
  const fs = useAppSelector((state) => state.fileManager[fmIndex].current_fs);
  const currentPath = useAppSelector((state) => state.fileManager[fmIndex].path);
  const currentParent = useAppSelector((state) => state.fileManager[fmIndex].list?.parent);
  const dispatch = useAppDispatch();
  const isLogin = !!SessionManager.currentLoginOrNull();
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));

  const mountPopupState = usePopupState({
    variant: "popover",
    popupId: "mount",
  });

  const onPinClicked = useCallback(() => {
    dispatch(pinCurrentView(fmIndex));
    onClose && onClose({}, "escapeKeyDown");
  }, [dispatch, onClose, fmIndex]);

  const onCreateFileRequestClicked = useCallback(() => {
    dispatch(setCreateFileRequestDialog({ open: true, uri: currentPath || "cloudreve://my" }));
    onClose && onClose({}, "escapeKeyDown");
  }, [dispatch, onClose, currentPath]);

  const onFilingRulesClicked = useCallback(() => {
    dispatch(setFilingRulesDialog({ open: true, uri: currentPath || "cloudreve://my" }));
    onClose && onClose({}, "escapeKeyDown");
  }, [dispatch, onClose, currentPath]);

  const onFolderPresetClicked = useCallback(() => {
    if (currentParent) {
      dispatch(setFolderPresetDialog({ open: true, target: currentParent }));
    }
    onClose && onClose({}, "escapeKeyDown");
  }, [dispatch, onClose, currentParent]);

  const onToggleFolderPinClicked = useCallback(() => {
    if (currentParent) {
      void dispatch(togglePinnedFolder(fmIndex, currentParent));
    }
    onClose && onClose({}, "escapeKeyDown");
  }, [dispatch, onClose, fmIndex, currentParent]);

  const onCreateShortcutClicked = useCallback(() => {
    // Dispatch now so the thunk captures the clicked share before an async
    // capability check (or a later navigation) can change the current folder.
    const supported = getExtShareCapabilities()
      .then((capabilities) => capabilities.saved_share_shortcuts === true)
      .catch(() => false);
    dispatch(createShareShortcut(fmIndex, supported)).catch(() => {
      // The authenticated API helper already presents the request failure.
    });
    onClose && onClose({}, "escapeKeyDown");
  }, [dispatch, onClose, fmIndex]);

  const onSelectAllClicked = useCallback(() => {
    onClose && onClose({}, "escapeKeyDown");
    dispatch(selectAll(fmIndex));
  }, [dispatch, onClose, fmIndex]);

  const onSelectNoneClicked = useCallback(() => {
    onClose && onClose({}, "escapeKeyDown");
    dispatch(clearSelected({ index: fmIndex, value: undefined }));
  }, [dispatch, onClose, fmIndex]);

  const onInverseSelectionClicked = useCallback(() => {
    onClose && onClose({}, "escapeKeyDown");
    dispatch(inverseSelection(fmIndex));
  }, [dispatch, onClose, fmIndex]);

  const onRefreshClicked = useCallback(() => {
    onClose && onClose({}, "escapeKeyDown");
    dispatch(refreshFileList(fmIndex));
  }, [dispatch, onClose, fmIndex]);

  return (
    <SquareMenu
      MenuListProps={{
        dense: true,
      }}
      anchorOrigin={{
        vertical: "bottom",
        horizontal: "right",
      }}
      transformOrigin={{
        vertical: "top",
        horizontal: "right",
      }}
      onClose={onClose}
      {...rest}
    >
      {isMobile && (
        <>
          <SquareMenuItem onClick={onRefreshClicked}>
            <ListItemIcon>
              <ArrowSync fontSize="small" />
            </ListItemIcon>
            <ListItemText>{t("application:fileManager.refresh")}</ListItemText>
          </SquareMenuItem>
        </>
      )}
      {isLogin && (
        <SquareMenuItem onClick={onPinClicked}>
          <ListItemIcon>
            <PinOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.pin")}</ListItemText>
        </SquareMenuItem>
      )}
      {isLogin && fs == Filesystem.my && (
        <SquareMenuItem onClick={onCreateFileRequestClicked}>
          <ListItemIcon>
            <FolderArrowUp fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.createFileRequest")}</ListItemText>
        </SquareMenuItem>
      )}
      {isLogin && fs == Filesystem.my && (
        <SquareMenuItem onClick={onFilingRulesClicked}>
          <ListItemIcon>
            <SettingsOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.filingRules", { defaultValue: "Auto-Filing Rules" })}</ListItemText>
        </SquareMenuItem>
      )}
      {isLogin && fs == Filesystem.my && currentParent?.owned && !isVaultVirtualPath(currentPath) && (
        <SquareMenuItem onClick={onFolderPresetClicked}>
          <ListItemIcon>
            <SettingsOutlined fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:folderPreset.menuLabel", { defaultValue: "Folder Appearance & Defaults" })}</ListItemText>
        </SquareMenuItem>
      )}
      {isLogin && fs == Filesystem.my && canPinFolder(currentParent) && (
        <SquareMenuItem onClick={onToggleFolderPinClicked}>
          <ListItemIcon>
            <PinOutlined fontSize="small" color={isFolderPinned(currentParent) ? "primary" : undefined} />
          </ListItemIcon>
          <ListItemText>
            {isFolderPinned(currentParent)
              ? t("application:pinnedFolders.unpinAction", { defaultValue: "Unpin from Quick Access" })
              : t("application:pinnedFolders.pinAction", { defaultValue: "Pin to Quick Access" })}
          </ListItemText>
        </SquareMenuItem>
      )}
      {isLogin && fs == Filesystem.share && (
        <SquareMenuItem onClick={onCreateShortcutClicked}>
          <ListItemIcon>
            <FolderLink fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.saveShortcut")}</ListItemText>
        </SquareMenuItem>
      )}
      {isLogin && <DenseDivider />}
      <SquareMenuItem onClick={onSelectAllClicked}>
        <ListItemIcon>
          <BorderAll fontSize="small" />
        </ListItemIcon>
        <ListItemText>{t("application:fileManager.selectAll")}</ListItemText>
        <Typography variant="body2" color="text.secondary">
          <KeyIndicator>{isMacbook ? "⌘" : "Ctrl"}</KeyIndicator>+<KeyIndicator>A</KeyIndicator>
        </Typography>
      </SquareMenuItem>
      <SquareMenuItem onClick={onSelectNoneClicked}>
        <ListItemIcon>
          <Border fontSize="small" />
        </ListItemIcon>
        <ListItemText>{t("application:fileManager.selectNone")}</ListItemText>
      </SquareMenuItem>
      <SquareMenuItem onClick={onInverseSelectionClicked}>
        <ListItemIcon>
          <BorderInside fontSize="small" />
        </ListItemIcon>
        <ListItemText>{t("application:fileManager.invertSelection")}</ListItemText>
      </SquareMenuItem>
    </SquareMenu>
  );
};

export default MoreActionMenu;
