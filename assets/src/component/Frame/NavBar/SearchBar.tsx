import { alpha, Box, Button, IconButton, styled, Typography, useMediaQuery, useTheme } from "@mui/material";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { setSearchPopup } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { useKeybindings } from "../../../hooks/useKeybindings.ts";
import { formatBindingLabel, isMacKeyPlatform } from "../../../util/keybindings.ts";
import Search from "../../Icons/Search.tsx";

export const KeyIndicator = styled("code")(({ theme }) => ({
  backgroundColor: theme.palette.mode === "light" ? theme.palette.grey[100] : theme.palette.grey[900],
  border: `1px solid ${theme.palette.divider}`,
  boxShadow:
    theme.palette.mode === "light"
      ? "0 1px 0 rgba(28, 33, 30, 0.08)"
      : "0 1px 0 rgba(0, 0, 0, 0.35)",
  padding: theme.spacing(0.1, 0.6),
  borderRadius: 5,
  fontSize: "0.75rem",
  lineHeight: 1.4,
  display: "inline-flex",
  alignItems: "center",
}));

const SearchButton = styled(Button)(({ theme }) => ({
  backgroundColor: theme.palette.background.paper,
  color: theme.palette.text.secondary,
  border: `1px solid ${theme.palette.divider}`,
  justifyContent: "space-between",
  minWidth: 248,
  paddingLeft: theme.spacing(1.5),
  paddingRight: theme.spacing(1.25),
  height: "100%",
  "&:hover": {
    border: `1px solid ${theme.palette.primary.main}`,
    backgroundColor: alpha(theme.palette.primary.main, 0.04),
  },
}));

const SearchBar = () => {
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const { t } = useTranslation();

  const keybindings = useKeybindings();
  const shortcutLabel = useMemo(
    () => formatBindingLabel(keybindings.command_palette, isMacKeyPlatform()),
    [keybindings.command_palette],
  );

  if (isMobile) {
    return (
      <IconButton
        aria-label={t("application:navbar.commandPaletteTrigger")}
        onClick={() => dispatch(setSearchPopup(true))}
      >
        <Search />
      </IconButton>
    );
  }

  return (
    <SearchButton
      onClick={() => dispatch(setSearchPopup(true))}
      variant="outlined"
      aria-label={t("application:navbar.commandPaletteTrigger")}
    >
      <Box sx={{ display: "inline-flex", alignItems: "center", gap: 1, minWidth: 0 }}>
        <Search color="primary" fontSize="small" />
        <Typography variant="body2" color="text.secondary" noWrap>
          {t("application:navbar.commandPaletteTrigger")}
        </Typography>
      </Box>
      <KeyIndicator sx={{ ml: 2, color: "text.secondary" }}>{shortcutLabel}</KeyIndicator>
    </SearchButton>
  );
};

export default SearchBar;
