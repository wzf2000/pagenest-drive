import { Box, Stack, useMediaQuery, useTheme } from "@mui/material";
import { useEffect } from "react";
import { useHotkeys } from "react-hotkeys-hook";
import { useStore } from "react-redux";
import useNavigation from "../../hooks/useNavigation.tsx";
import { clearSelected, Layouts, setKeyboardSelected } from "../../redux/fileManagerSlice.ts";
import {
  clearFileClipboard,
  closeQuickLook,
  closeSidebar,
  CreateNewDialogType,
  resetDialogs,
  setQuickLook,
} from "../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../redux/hooks.ts";
import { useKeybindings } from "../../hooks/useKeybindings.ts";
import { RootState } from "../../redux/store.ts";
import {
  canToggleStar,
  copySelectedToClipboard,
  createNew,
  cutSelectedToClipboard,
  openSidebar,
  pasteFromClipboard,
  renameFile,
  switchSidebarTarget,
  toggleStarredFiles,
} from "../../redux/thunks/file.ts";
import { isInputOrEditorTarget, isMacKeyPlatform, matchesKeybinding } from "../../util/keybindings.ts";
import { canCopyOrCutItems, isWritablePasteDestination } from "./clipboardLogic.ts";
import { NavigatorCapability } from "../../api/explorer.ts";
import { resolveStarShortcut } from "../Pages/Knowledge/knowledgeLogic.ts";
import { resetFm, selectAll, shortCutDelete } from "../../redux/thunks/filemanager.ts";
import Boolset from "../../util/boolset.ts";
import { hasActiveBlockingOverlay } from "../Uploader/clipboardPaste.ts";
import ImageViewer from "../Viewers/ImageViewer/ImageViewer.tsx";
import { hasDriveClipboardItems, resolveClipboardShortcut } from "./clipboardLogic.ts";
import { canShowInfo } from "./ContextMenu/useActionDisplayOpt.ts";
import Explorer from "./Explorer/Explorer.tsx";
import FloatingActionDock from "./FloatingActionDock.tsx";
import { FmIndexContext } from "./FmIndexContext.tsx";
import {
  getOrderedExplorerFiles,
  resolveExplorerNavigationStep,
  resolveQuickLookShortcut,
  stepSelectionIndex,
} from "./inspectorNavigation.ts";
import PaginationFooter from "./Pagination/PaginationFooter.tsx";
import QuickLookPanel from "./QuickLookPanel.tsx";
import { ReadMe } from "./ReadMe/ReadMe.tsx";
import ShareBurnBanner from "./ShareDelivery/ShareBurnBanner.tsx";
import { useActiveShareDelivery } from "./ShareDelivery/useActiveShareDelivery.ts";
import Sidebar from "./Sidebar/Sidebar.tsx";
import SidebarDialog from "./Sidebar/SidebarDialog.tsx";
import NavHeader from "./TopBar/NavHeader.tsx";

export const FileManagerIndex = {
  main: 0,
  selector: 1,
};

export interface FileManagerProps {
  index?: number;
  initialPath?: string;
  skipRender?: boolean;
}

export const FileManager = ({ index = 0, initialPath, skipRender }: FileManagerProps) => {
  const dispatch = useAppDispatch();
  const store = useStore<RootState>();
  const keybindings = useKeybindings();
  const isMac = isMacKeyPlatform();
  const quickLookOpen = useAppSelector((state) => Boolean(state.globalState.quickLook?.open));
  const { isShare, delivery } = useActiveShareDelivery(index, initialPath);
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const isTablet = useMediaQuery(theme.breakpoints.down("md"));

  useNavigation(index, initialPath);

  useEffect(() => {
    if (index == FileManagerIndex.main) {
      dispatch(resetDialogs());
      return () => {
        dispatch(resetFm(index));
      };
    }
  }, []);

  useEffect(() => {
    if (index !== FileManagerIndex.main) {
      return;
    }

    const handleKeyDown = (e: KeyboardEvent) => {
      const state = store.getState();
      const fm = state.fileManager[FileManagerIndex.main];
      const gs = state.globalState;
      const hasPopoverOrMenu =
        typeof document !== "undefined" && Boolean(document.querySelector(".MuiPopover-root, .MuiMenu-root"));
      const hasBlockingOverlay =
        hasPopoverOrMenu ||
        hasActiveBlockingOverlay(
          { globalState: gs, fileManagerMain: fm },
          { documentRef: typeof document !== "undefined" ? document : null },
        );
      const contextMenuOpen = Boolean(fm?.contextMenuOpen);
      const activeElement = typeof document !== "undefined" ? document.activeElement : null;

      const navStep = resolveExplorerNavigationStep(e, {
        enabled: fm?.layout !== Layouts.columns,
        hasBlockingOverlay,
        contextMenuOpen,
        activeElement,
      });

      if (navStep !== null) {
        const orderedFiles = getOrderedExplorerFiles(fm?.list?.files, fm?.layout, fm?.list?.mixed_type);
        const anchorPath =
          gs.quickLook?.open && gs.quickLook.file ? gs.quickLook.file.path : fm?.keyboardNav?.path;
        const stepped = stepSelectionIndex(orderedFiles, fm?.selected, navStep, anchorPath);
        if (stepped) {
          e.preventDefault();
          dispatch(setKeyboardSelected({ index: FileManagerIndex.main, value: stepped.file }));
          if (gs.sidebarOpen) {
            const cap = new Boolset(stepped.file.capability);
            if (canShowInfo(cap)) {
              dispatch(switchSidebarTarget(stepped.file));
            }
          }
          if (gs.quickLook?.open) {
            dispatch(setQuickLook({ open: true, file: stepped.file }));
          }
        }
        return;
      }

      const selectedFiles = fm?.selected ? Object.values(fm.selected) : [];
      const hasNativeTextSelection =
        typeof window !== "undefined" && Boolean(window.getSelection?.()?.toString().trim());
      const inEditable = isInputOrEditorTarget(e.target) || isInputOrEditorTarget(activeElement);

      if (!hasBlockingOverlay && !contextMenuOpen && !inEditable) {
        if (selectedFiles.length > 0 && !hasNativeTextSelection) {
          const { canCopy, canCut } = canCopyOrCutItems(selectedFiles, fm?.pure_path);
          if (canCopy && matchesKeybinding(e, keybindings.copy, isMac)) {
            e.preventDefault();
            dispatch(copySelectedToClipboard(index, selectedFiles));
            return;
          }
          if (canCut && matchesKeybinding(e, keybindings.cut, isMac)) {
            e.preventDefault();
            dispatch(cutSelectedToClipboard(index, selectedFiles));
            return;
          }
        }

        if (
          hasDriveClipboardItems(gs.fileClipboard) &&
          fm?.list?.parent &&
          isWritablePasteDestination(
            fm?.pure_path,
            fm.list.parent,
            new Boolset(fm.list.parent.capability).enabled(NavigatorCapability.create_file) &&
              Boolean(fm.list.parent.owned),
          ).writable &&
          matchesKeybinding(e, keybindings.paste, isMac)
        ) {
          e.preventDefault();
          void dispatch(pasteFromClipboard(index));
          return;
        }

        if (
          selectedFiles.length === 1 &&
          selectedFiles[0].owned &&
          new Boolset(selectedFiles[0].capability).enabled(NavigatorCapability.rename_file) &&
          matchesKeybinding(e, keybindings.rename, isMac)
        ) {
          e.preventDefault();
          void dispatch(renameFile(index, selectedFiles[0]));
          return;
        }

        if (
          fm?.list?.parent &&
          fm.list.parent.owned &&
          new Boolset(fm.list.parent.capability).enabled(NavigatorCapability.create_file) &&
          matchesKeybinding(e, keybindings.new_folder, isMac)
        ) {
          e.preventDefault();
          dispatch(createNew(index, CreateNewDialogType.folder));
          return;
        }

        if (matchesKeybinding(e, keybindings.toggle_inspector, isMac)) {
          e.preventDefault();
          if (gs.sidebarOpen) {
            dispatch(closeSidebar());
          } else {
            const inspectTarget =
              (fm?.keyboardNav?.path && fm?.selected?.[fm.keyboardNav.path]) ||
              selectedFiles[0] ||
              fm?.list?.parent;
            if (inspectTarget && canShowInfo(new Boolset(inspectTarget.capability))) {
              dispatch(openSidebar(index, inspectTarget));
            }
          }
          return;
        }

        if (
          selectedFiles.length > 0 &&
          canToggleStar(selectedFiles) &&
          matchesKeybinding(e, keybindings.toggle_star, isMac)
        ) {
          e.preventDefault();
          dispatch(toggleStarredFiles(index, selectedFiles));
          return;
        }
      }

      if (
        !hasBlockingOverlay &&
        !contextMenuOpen &&
        !inEditable &&
        e.key === "Escape" &&
        !gs.quickLook?.open &&
        hasDriveClipboardItems(gs.fileClipboard)
      ) {
        e.preventDefault();
        dispatch(clearFileClipboard());
        return;
      }

      const targetFile =
        (fm?.keyboardNav?.path && fm?.selected?.[fm.keyboardNav.path]) || selectedFiles[0];

      if (!hasBlockingOverlay && !contextMenuOpen && !inEditable && matchesKeybinding(e, keybindings.quick_look, isMac)) {
        if (gs.quickLook?.open) {
          e.preventDefault();
          dispatch(closeQuickLook());
          return;
        }
        if (targetFile) {
          e.preventDefault();
          dispatch(setQuickLook({ open: true, file: targetFile }));
          return;
        }
      }

      if (
        gs.quickLook?.open &&
        resolveQuickLookShortcut(e, {
          enabled: true,
          hasBlockingOverlay,
          contextMenuOpen,
          activeElement,
          quickLookOpen: true,
          hasTargetFile: Boolean(targetFile),
        }) === "close"
      ) {
        e.preventDefault();
        dispatch(closeQuickLook());
      }
    };

    window.addEventListener("keydown", handleKeyDown);
    return () => {
      window.removeEventListener("keydown", handleKeyDown);
    };
  }, [index, dispatch, store, keybindings, isMac]);

  const selectAllRef = useHotkeys<HTMLElement>(
    ["Control+a", "Meta+a"],
    () => {
      dispatch(selectAll(index));
    },
    { enabled: index == FileManagerIndex.main, preventDefault: true },
  );

  const delRef = useHotkeys<HTMLElement>(
    ["meta+backspace", "delete"],
    () => {
      dispatch(shortCutDelete(index));
    },
    { enabled: index == FileManagerIndex.main, preventDefault: true },
  );

  const escRef = useHotkeys<HTMLElement>(
    "esc",
    () => {
      const hasClipboard = hasDriveClipboardItems(store.getState().globalState.fileClipboard);
      if (hasClipboard) {
        dispatch(clearFileClipboard());
      } else {
        dispatch(clearSelected({ index, value: {} }));
      }
    },
    { enabled: index == FileManagerIndex.main && !quickLookOpen, preventDefault: true },
  );

  if (skipRender) {
    return null;
  }

  return (
    <FmIndexContext.Provider value={index}>
      <Box
        sx={{
          position: "relative",
          display: "flex",
          flexDirection: "column",
          flexGrow: 1,
          minHeight: 0,
          overflow: "hidden",
        }}
      >
        <Stack
          data-pagenest-fm-root="true"
          onClick={(e) => {
            e.currentTarget.focus();
          }}
          ref={(ref) => {
            selectAllRef(ref);
            delRef(ref);
            escRef(ref);
          }}
          direction={"column"}
          sx={{
            flexGrow: 1,
            minHeight: 0,
            mb: index == FileManagerIndex.main && !isMobile ? 1 : 0,
            overflow: "hidden",
            "&:focus": {
              outline: "none",
            },
          }}
          tabIndex={0}
          spacing={1}
        >
          <NavHeader />
          {index == FileManagerIndex.main && isShare && (
            <ShareBurnBanner visible={Boolean(delivery?.burn_after_reading)} />
          )}
          <Box sx={{ display: "flex", flexGrow: 1, minHeight: 0, overflow: "hidden" }}>
            <Explorer />
            {index == FileManagerIndex.main && (isTablet ? <SidebarDialog /> : <Sidebar />)}
            {index == FileManagerIndex.main && <ReadMe />}
          </Box>
          <PaginationFooter />
        </Stack>
        {index == FileManagerIndex.main && <FloatingActionDock />}
        {index == FileManagerIndex.main && <QuickLookPanel />}
      </Box>
      {index == FileManagerIndex.main && <ImageViewer />}
    </FmIndexContext.Provider>
  );
};
