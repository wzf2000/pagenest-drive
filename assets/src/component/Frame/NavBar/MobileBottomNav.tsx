import { BottomNavigation, BottomNavigationAction, Paper, useTheme } from "@mui/material";
import React, { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { useLocation, useNavigate } from "react-router-dom";
import { setMobileDrawerOpen, setSearchPopup } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import Book from "../../Icons/Book.tsx";
import Home from "../../Icons/Home.tsx";
import MoreHorizontal from "../../Icons/MoreHorizontal.tsx";
import PeopleTeam from "../../Icons/PeopleTeam.tsx";
import Search from "../../Icons/Search.tsx";
import { resolveMobileNavTab, type MobileNavTab } from "./mobileNavLogic.ts";

const MobileBottomNav: React.FC = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const location = useLocation();
  const navigate = useNavigate();
  const dispatch = useAppDispatch();

  const activeTab = useMemo(() => resolveMobileNavTab(location.pathname), [location.pathname]);

  const handleChange = (_event: React.SyntheticEvent, next: MobileNavTab) => {
    switch (next) {
      case "files":
        navigate("/home");
        break;
      case "library":
        navigate("/smart-views");
        break;
      case "search":
        dispatch(setSearchPopup(true));
        break;
      case "spaces":
        navigate("/spaces");
        break;
      case "more":
        dispatch(setMobileDrawerOpen(true));
        break;
    }
  };

  return (
    <Paper
      elevation={0}
      sx={{
        position: "fixed",
        bottom: 0,
        left: 0,
        right: 0,
        zIndex: (th) => th.zIndex.appBar + 1,
        bgcolor: tokens.surface,
        borderTop: `1px solid ${tokens.border}`,
        pb: "env(safe-area-inset-bottom)",
      }}
    >
      <BottomNavigation
        showLabels
        value={activeTab}
        onChange={handleChange}
        sx={{
          height: 58,
          bgcolor: "transparent",
          "& .MuiBottomNavigationAction-root": {
            minWidth: 0,
            px: 0.5,
            color: theme.palette.text.secondary,
          },
          "& .Mui-selected": {
            color: `${theme.palette.primary.main} !important`,
          },
          "& .MuiBottomNavigationAction-label": {
            fontSize: "0.7rem",
            mt: 0.25,
          },
        }}
      >
        <BottomNavigationAction
          value="files"
          label={t("reading.mobileTabFiles", { defaultValue: "Files" })}
          icon={<Home fontSize="small" />}
        />
        <BottomNavigationAction
          value="library"
          label={t("reading.mobileTabLibrary", { defaultValue: "Library" })}
          icon={<Book fontSize="small" />}
        />
        <BottomNavigationAction
          value="search"
          label={t("reading.mobileTabSearch", { defaultValue: "Search" })}
          icon={<Search fontSize="small" />}
        />
        <BottomNavigationAction
          value="spaces"
          label={t("reading.mobileTabSpaces", { defaultValue: "Spaces" })}
          icon={<PeopleTeam fontSize="small" />}
        />
        <BottomNavigationAction
          value="more"
          label={t("reading.mobileTabMore", { defaultValue: "More" })}
          icon={<MoreHorizontal fontSize="small" />}
        />
      </BottomNavigation>
    </Paper>
  );
};

export default MobileBottomNav;
