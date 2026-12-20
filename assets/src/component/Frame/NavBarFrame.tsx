import { Box, useMediaQuery, useTheme } from "@mui/material";
import { createContext, lazy, Suspense, useEffect } from "react";
import { DndProvider } from "react-dnd";
import { HTML5Backend } from "react-dnd-html5-backend";
import { useLocation } from "react-router-dom";
import { setMobileDrawerOpen } from "../../redux/globalStateSlice.ts";
import { useAppDispatch } from "../../redux/hooks.ts";
import ContextMenu from "../FileManager/ContextMenu/ContextMenu.tsx";
import Dialogs from "../FileManager/Dialogs/Dialogs.tsx";
import DragLayer from "../FileManager/Dnd/DragLayer.tsx";
import { FileManagerIndex } from "../FileManager/FileManager.tsx";
import CommandPalette from "../FileManager/Search/CommandPalette.tsx";
import { ensureReadingSyncOnlineListener } from "../Viewers/readingSync.ts";

const ShortcutsHelpDialog = lazy(() => import("../Dialogs/ShortcutsHelpDialog.tsx"));
const OnboardingTourDialog = lazy(() => import("../Pages/Guide/OnboardingTourDialog.tsx"));
import Uploader from "../Uploader/Uploader.tsx";
import AppDrawer from "./NavBar/AppDrawer.tsx";
import Main from "./NavBar/AppMain.tsx";
import MobileBottomNav from "./NavBar/MobileBottomNav.tsx";
import { shouldShowMobileBottomNav } from "./NavBar/mobileNavLogic.ts";
import SplitHandle from "./NavBar/SplitHandle.tsx";
import TopAppBar from "./NavBar/TopAppBar.tsx";
import MusicPlayer from "../Viewers/MusicPlayer/MusicPlayer.tsx";
import { useAppSelector } from "../../redux/hooks.ts";
import SessionManager from "../../session";

export enum PageVariant {
  default,
  dashboard,
}

export interface NavBarFrameProps {
  variant?: PageVariant;
}

export const PageVariantContext = createContext(PageVariant.default);

export const AutoNavbarFrame = () => {
  const path = useLocation().pathname;
  return <NavBarFrame variant={path.startsWith("/admin") ? PageVariant.dashboard : PageVariant.default} />;
};

const NavBarFrame = ({ variant }: NavBarFrameProps) => {
  const theme = useTheme();
  const dispatch = useAppDispatch();
  const musicPlayer = useAppSelector((state) => state.globalState.musicPlayer);
  const isTouch = useMediaQuery("(pointer: coarse)");
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const location = useLocation();
  const showBottomNav = shouldShowMobileBottomNav(
    isMobile,
    variant === PageVariant.dashboard,
    Boolean(SessionManager.currentLoginOrNull()),
  );

  useEffect(() => {
    ensureReadingSyncOnlineListener();
  }, []);

  useEffect(() => {
    if (isMobile) {
      dispatch(setMobileDrawerOpen(false));
    }
  }, [location]);
  return (
    <PageVariantContext.Provider value={variant ?? PageVariant.default}>
      <Box
        sx={{
          bgcolor: (theme) => theme.palette.background.default,
          color: (theme) => theme.palette.text.primary,
          display: "flex",
          minHeight: "100vh",
        }}
      >
        <DndProvider backend={HTML5Backend}>
          {!isMobile && variant != PageVariant.dashboard && !isTouch && <DragLayer />}
          {!isMobile && !isTouch && <SplitHandle />}
          <TopAppBar />
          {!isMobile && <AppDrawer />}
          {variant != PageVariant.dashboard && <ContextMenu fmIndex={FileManagerIndex.main} />}
          <Dialogs />
          <Uploader />
          <CommandPalette />
          <Suspense fallback={null}>
            <ShortcutsHelpDialog />
            <OnboardingTourDialog />
          </Suspense>
          <Main />
          {musicPlayer && <MusicPlayer hasMobileBottomNav={showBottomNav} />}
          {showBottomNav && <MobileBottomNav />}
        </DndProvider>
      </Box>
    </PageVariantContext.Provider>
  );
};

export default NavBarFrame;
