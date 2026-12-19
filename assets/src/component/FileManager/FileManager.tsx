import { Box, Stack, useMediaQuery, useTheme } from "@mui/material";
import { useEffect } from "react";
import { useHotkeys } from "react-hotkeys-hook";
import { useStore } from "react-redux";
import useNavigation from "../../hooks/useNavigation.tsx";
import { clearSelected, Layouts, setKeyboardSelected } from "../../redux/fileManagerSlice.ts";
import { clearFileClipboard, closeQuickLook, resetDialogs, setQuickLook } from "../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../redux/hooks.ts";
import { RootState } from "../../redux/store.ts";
import {
  canToggleStar,
  copySelectedToClipboard,
  cutSelectedToClipboard,
  switchSidebarTarget,
  toggleStarredFiles,
} from "../../redux/thunks/file.ts";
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
      const clipboardAction = resolveClipboardShortcut(e, {
        enabled: true,
        hasBlockingOverlay,
        contextMenuOpen,
        activeElement,
        hasSelection: selectedFiles.length > 0,
        hasClipboard: hasDriveClipboardItems(gs.fileClipboard),
        hasNativeTextSelection,
      });

      if (clipboardAction === "copy") {
        e.preventDefault();
        dispatch(copySelectedToClipboard(index, selectedFiles));
        return;
      }
      if (clipboardAction === "cut") {
        e.preventDefault();
        dispatch(cutSelectedToClipboard(index, selectedFiles));
        return;
      }
      if (clipboardAction === "clear_clipboard" && !gs.quickLook?.open) {
        e.preventDefault();
        dispatch(clearFileClipboard());
        return;
      }

      if (
        resolveStarShortcut(e, {
          enabled: true,
          hasBlockingOverlay,
          contextMenuOpen,
          activeElement,
          hasSelection: selectedFiles.length > 0 && canToggleStar(selectedFiles),
        }) === "toggle_star"
      ) {
        e.preventDefault();
        dispatch(toggleStarredFiles(index, selectedFiles));
        return;
      }

      const targetFile =
        (fm?.keyboardNav?.path && fm?.selected?.[fm.keyboardNav.path]) || selectedFiles[0];

      const qlAction = resolveQuickLookShortcut(e, {
        enabled: true,
        hasBlockingOverlay,
        contextMenuOpen,
        activeElement,
        quickLookOpen: Boolean(gs.quickLook?.open),
        hasTargetFile: Boolean(targetFile),
      });

      if (qlAction === "open" && targetFile) {
        e.preventDefault();
        dispatch(setQuickLook({ open: true, file: targetFile }));
      } else if (qlAction === "close") {
        e.preventDefault();
        dispatch(closeQuickLook());
      }
    };

    window.addEventListener("keydown", handleKeyDown);
    return () => {
      window.removeEventListener("keydown", handleKeyDown);
    };
  }, [index, dispatch, store]);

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
