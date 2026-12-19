import { alpha, Box, Chip, IconButton, Stack, Tooltip, Typography, useTheme } from "@mui/material";
import { useContext, useMemo } from "react";
import { useTranslation } from "react-i18next";
import { Metadata } from "../../../api/explorer.ts";
import { setFolderPresetDialog } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import SessionManager from "../../../session";
import CrUri, { Filesystem } from "../../../util/uri.ts";
import Edit from "../../Icons/Edit.tsx";
import { FmIndexContext } from "../FmIndexContext.tsx";
import {
  FOLDER_BANNER_PALETTE,
  getAssetMetadataTemplate,
  isVaultVirtualPath,
  parseFolderPreferences,
} from "../folderPresetLogic.ts";

const FolderBanner = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const dispatch = useAppDispatch();
  const fmIndex = useContext(FmIndexContext);
  const parent = useAppSelector((state) => state.fileManager[fmIndex]?.list?.parent);
  const currentPath = useAppSelector((state) => state.fileManager[fmIndex]?.path);
  const isLogin = Boolean(SessionManager.currentLoginOrNull());

  const prefs = useMemo(() => parseFolderPreferences(parent?.metadata), [parent?.metadata]);

  const canEdit = useMemo(() => {
    if (!isLogin || !parent || !parent.owned) return false;
    if (parent.metadata?.[Metadata.restore_uri] || parent.metadata?.[Metadata.share_redirect]) return false;
    if (isVaultVirtualPath(currentPath)) return false;
    try {
      return new CrUri(parent.path || currentPath || "").fs() === Filesystem.my;
    } catch {
      return false;
    }
  }, [currentPath, isLogin, parent]);

  if (!parent || !prefs.hasBanner) {
    return null;
  }

  const colorKey = prefs.bannerColor || "sage";
  const palette = FOLDER_BANNER_PALETTE[colorKey];
  const isDark = theme.palette.mode === "dark";
  const bg = isDark ? palette.darkBg : palette.lightBg;
  const border = isDark ? palette.darkBorder : palette.lightBorder;
  const accent = isDark ? palette.darkAccent : palette.lightAccent;
  const tpl = getAssetMetadataTemplate(prefs.template);

  return (
    <Box
      data-pagenest-folder-banner="true"
      sx={{
        mx: { xs: 1.5, sm: 2 },
        mt: 1.5,
        mb: 0.5,
        px: { xs: 1.5, sm: 2.25 },
        py: 1.5,
        borderRadius: 2,
        border: `1px solid ${border}`,
        borderLeft: `3px solid ${accent}`,
        bgcolor: bg,
      }}
    >
      <Stack direction="row" spacing={1.5} alignItems="flex-start" justifyContent="space-between">
        <Box sx={{ minWidth: 0, flexGrow: 1 }}>
          <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
            <Typography variant="subtitle1" sx={{ fontWeight: 600, color: accent, lineHeight: 1.3 }}>
              {parent.name}
            </Typography>
            {tpl && (
              <Chip
                size="small"
                variant="outlined"
                label={t(tpl.labelKey, { defaultValue: tpl.id })}
                sx={{
                  height: 20,
                  fontSize: "0.7rem",
                  color: accent,
                  borderColor: alpha(accent, 0.35),
                  bgcolor: alpha(accent, isDark ? 0.14 : 0.06),
                }}
              />
            )}
            {prefs.view && (
              <Chip
                size="small"
                variant="outlined"
                label={t(`application:folderPreset.view_${prefs.view}`, { defaultValue: prefs.view })}
                sx={{
                  height: 20,
                  fontSize: "0.7rem",
                  color: "text.secondary",
                  borderColor: border,
                }}
              />
            )}
          </Stack>
          {prefs.bannerDesc && (
            <Typography
              variant="body2"
              color="text.secondary"
              sx={{ mt: 0.5, maxWidth: "72ch", lineHeight: 1.5, whiteSpace: "pre-wrap" }}
            >
              {prefs.bannerDesc}
            </Typography>
          )}
        </Box>
        {canEdit && (
          <Tooltip title={t("application:folderPreset.editBanner", { defaultValue: "Edit folder appearance" })}>
            <IconButton
              size="small"
              onClick={() => dispatch(setFolderPresetDialog({ open: true, target: parent }))}
              sx={{
                color: accent,
                flexShrink: 0,
                "&:hover": { bgcolor: alpha(accent, 0.12) },
              }}
            >
              <Edit fontSize="small" />
            </IconButton>
          </Tooltip>
        )}
      </Stack>
    </Box>
  );
};

export default FolderBanner;
