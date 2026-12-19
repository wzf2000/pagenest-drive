import {
  Box,
  Button,
  DialogActions,
  DialogContent,
  FormControl,
  InputLabel,
  MenuItem,
  Select,
  Stack,
  TextField,
  Typography,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { sendUpdateFolderPreferences } from "../../../api/extFolderPrefs.ts";
import { setLayout, setSortOption, updateFolderMetadata } from "../../../redux/fileManagerSlice.ts";
import { closeFolderPresetDialog } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { navigateReconcile } from "../../../redux/thunks/filemanager.ts";
import SessionManager, { UserSettings } from "../../../session";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import { FileManagerIndex } from "../FileManager.tsx";
import {
  ASSET_METADATA_TEMPLATES,
  FOLDER_BANNER_COLORS,
  FOLDER_BANNER_PALETTE,
  parseFolderPreferences,
  type FolderBannerColor,
  type FolderPresetSort,
  type FolderPresetSortDir,
  type FolderPresetView,
  type MetadataTemplateId,
} from "../folderPresetLogic.ts";

const VIEW_OPTIONS: FolderPresetView[] = ["", "grid", "list", "gallery", "bookshelf", "columns"];
const SORT_OPTIONS: FolderPresetSort[] = ["", "name", "size", "updated_at", "created_at"];
const SORT_DIR_OPTIONS: FolderPresetSortDir[] = ["", "asc", "desc"];

const FolderPresetDialog = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const dispatch = useAppDispatch();

  const open = Boolean(useAppSelector((state) => state.globalState.folderPresetDialogOpen));
  const target = useAppSelector((state) => state.globalState.folderPresetDialogTarget);
  const currentParent = useAppSelector((state) => state.fileManager[FileManagerIndex.main]?.list?.parent);

  const [view, setView] = useState<FolderPresetView>("");
  const [sort, setSort] = useState<FolderPresetSort>("");
  const [sortDir, setSortDir] = useState<FolderPresetSortDir>("");
  const [bannerColor, setBannerColor] = useState<FolderBannerColor>("");
  const [bannerDesc, setBannerDesc] = useState("");
  const [template, setTemplate] = useState<MetadataTemplateId>("");
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (!open || !target) return;
    const prefs = parseFolderPreferences(target.metadata);
    setView(prefs.view);
    setSort(prefs.sort);
    setSortDir(prefs.sortDir);
    setBannerColor(prefs.bannerColor);
    setBannerDesc(prefs.bannerDesc);
    setTemplate(prefs.template);
  }, [open, target]);

  const onClose = () => {
    if (!saving) {
      dispatch(closeFolderPresetDialog());
    }
  };

  const applyLocallyAfterSave = (
    nextMetadata: Record<string, string>,
    nextPrefs: { view: string; sort: string; sort_dir: string },
    wasReset: boolean,
  ) => {
    if (!target) return;
    dispatch(
      updateFolderMetadata({
        index: FileManagerIndex.main,
        value: { id: target.id, path: target.path, metadata: nextMetadata },
      }),
    );

    const isCurrentFolder = currentParent && (currentParent.id === target.id || currentParent.path === target.path);
    if (isCurrentFolder) {
      const globalLayout = SessionManager.getWithFallback(UserSettings.Layout) || "grid";
      const globalSort = SessionManager.getWithFallback(UserSettings.SortBy) || "created_at";
      const globalSortDir = SessionManager.getWithFallback(UserSettings.SortDirection) || "asc";
      dispatch(
        setLayout({
          index: FileManagerIndex.main,
          value: wasReset ? globalLayout : nextPrefs.view || globalLayout,
        }),
      );
      if (nextPrefs.sort || wasReset) {
        const effSort = wasReset ? globalSort : nextPrefs.sort || globalSort;
        const effDir = wasReset
          ? globalSortDir
          : nextPrefs.sort_dir || (effSort === "name" ? "asc" : "desc");
        dispatch(setSortOption({ index: FileManagerIndex.main, value: [effSort, effDir] }));
        void dispatch(navigateReconcile(FileManagerIndex.main));
      }
    }
  };

  const handleSave = async () => {
    if (!target || saving) return;
    setSaving(true);
    try {
      const res = await dispatch(
        sendUpdateFolderPreferences({
          uri: target.path,
          view,
          sort,
          sort_dir: sort ? sortDir : "",
          banner_color: bannerColor,
          banner_desc: bannerDesc.trim(),
          template,
        }),
      );
      applyLocallyAfterSave(res.metadata, res.preferences, false);
      enqueueSnackbar(t("application:folderPreset.savedSuccess", { defaultValue: "Folder preferences saved" }), {
        variant: "success",
        action: DefaultCloseAction,
      });
      dispatch(closeFolderPresetDialog());
    } catch {
      // Request layer shows error feedback.
    } finally {
      setSaving(false);
    }
  };

  const handleReset = async () => {
    if (!target || saving) return;
    setSaving(true);
    try {
      const res = await dispatch(
        sendUpdateFolderPreferences({
          uri: target.path,
          reset: true,
        }),
      );
      applyLocallyAfterSave(res.metadata, res.preferences, true);
      enqueueSnackbar(t("application:folderPreset.resetSuccess", { defaultValue: "Folder preferences cleared" }), {
        variant: "success",
        action: DefaultCloseAction,
      });
      dispatch(closeFolderPresetDialog());
    } catch {
      // Request layer shows error feedback.
    } finally {
      setSaving(false);
    }
  };

  const getViewLabel = (v: FolderPresetView) => {
    if (!v) return t("application:folderPreset.followGlobal", { defaultValue: "Follow global default" });
    return t(`application:folderPreset.view_${v}`, { defaultValue: v });
  };

  const getSortLabel = (s: FolderPresetSort) => {
    if (!s) return t("application:folderPreset.followGlobal", { defaultValue: "Follow global default" });
    return t(`application:folderPreset.sort_${s}`, { defaultValue: s });
  };

  const getSortDirLabel = (d: FolderPresetSortDir) => {
    if (!d) return t("application:folderPreset.dirAuto", { defaultValue: "Auto" });
    return d === "asc"
      ? t("application:folderPreset.dirAsc", { defaultValue: "Ascending" })
      : t("application:folderPreset.dirDesc", { defaultValue: "Descending" });
  };

  return (
    <DraggableDialog
      title={t("application:folderPreset.dialogTitle", { defaultValue: "Folder Appearance & Defaults" })}
      dialogProps={{
        open,
        onClose,
        fullWidth: true,
        maxWidth: "sm",
      }}
    >
      <DialogContent sx={{ pt: 1 }}>
        <Stack spacing={2.25}>
          {target && (
            <Typography variant="caption" color="text.secondary" noWrap>
              {target.name}
            </Typography>
          )}

          <FormControl fullWidth size="small">
            <InputLabel>{t("application:folderPreset.defaultViewLabel", { defaultValue: "Default View" })}</InputLabel>
            <Select
              label={t("application:folderPreset.defaultViewLabel", { defaultValue: "Default View" })}
              value={view}
              onChange={(e) => setView(e.target.value as FolderPresetView)}
            >
              {VIEW_OPTIONS.map((v) => (
                <MenuItem key={v || "default"} value={v}>
                  {getViewLabel(v)}
                </MenuItem>
              ))}
            </Select>
          </FormControl>

          <Stack direction={{ xs: "column", sm: "row" }} spacing={1.5}>
            <FormControl fullWidth size="small">
              <InputLabel>{t("application:folderPreset.defaultSortLabel", { defaultValue: "Default Sort" })}</InputLabel>
              <Select
                label={t("application:folderPreset.defaultSortLabel", { defaultValue: "Default Sort" })}
                value={sort}
                onChange={(e) => setSort(e.target.value as FolderPresetSort)}
              >
                {SORT_OPTIONS.map((s) => (
                  <MenuItem key={s || "default"} value={s}>
                    {getSortLabel(s)}
                  </MenuItem>
                ))}
              </Select>
            </FormControl>
            <FormControl fullWidth size="small" disabled={!sort}>
              <InputLabel>{t("application:folderPreset.sortDirLabel", { defaultValue: "Direction" })}</InputLabel>
              <Select
                label={t("application:folderPreset.sortDirLabel", { defaultValue: "Direction" })}
                value={sortDir}
                onChange={(e) => setSortDir(e.target.value as FolderPresetSortDir)}
              >
                {SORT_DIR_OPTIONS.map((d) => (
                  <MenuItem key={d || "auto"} value={d}>
                    {getSortDirLabel(d)}
                  </MenuItem>
                ))}
              </Select>
            </FormControl>
          </Stack>

          <Box>
            <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 1 }}>
              {t("application:folderPreset.bannerColorLabel", { defaultValue: "Editorial Top Banner" })}
            </Typography>
            <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
              <Button
                size="small"
                variant={bannerColor === "" ? "contained" : "outlined"}
                disableElevation
                onClick={() => setBannerColor("")}
                sx={{ textTransform: "none", borderRadius: 1.5 }}
              >
                {t("application:folderPreset.bannerOff", { defaultValue: "Off" })}
              </Button>
              {FOLDER_BANNER_COLORS.map((c) => {
                const pal = FOLDER_BANNER_PALETTE[c];
                const bg = theme.palette.mode === "dark" ? pal.darkBg : pal.lightBg;
                const border = theme.palette.mode === "dark" ? pal.darkBorder : pal.lightBorder;
                const accent = theme.palette.mode === "dark" ? pal.darkAccent : pal.lightAccent;
                const selected = bannerColor === c;
                return (
                  <Button
                    key={c}
                    size="small"
                    variant="outlined"
                    onClick={() => setBannerColor(c)}
                    sx={{
                      textTransform: "none",
                      borderRadius: 1.5,
                      bgcolor: bg,
                      color: accent,
                      borderColor: selected ? accent : border,
                      borderWidth: selected ? 2 : 1,
                      fontWeight: selected ? 600 : 500,
                      "&:hover": {
                        bgcolor: bg,
                        borderColor: accent,
                      },
                    }}
                  >
                    {t(`application:folderPreset.color_${c}`, { defaultValue: c })}
                  </Button>
                );
              })}
            </Stack>
          </Box>

          <TextField
            fullWidth
            size="small"
            multiline
            minRows={2}
            maxRows={4}
            label={t("application:folderPreset.bannerDescLabel", { defaultValue: "Folder Description" })}
            placeholder={t("application:folderPreset.bannerDescPlaceholder", {
              defaultValue: "Optional short subtitle shown in the folder banner...",
            })}
            value={bannerDesc}
            onChange={(e) => setBannerDesc(e.target.value)}
            helperText={`${[...bannerDesc].length}/240`}
            slotProps={{ htmlInput: { maxLength: 240 } }}
          />

          <FormControl fullWidth size="small">
            <InputLabel>{t("application:folderPreset.templateLabel", { defaultValue: "Asset Metadata Template" })}</InputLabel>
            <Select
              label={t("application:folderPreset.templateLabel", { defaultValue: "Asset Metadata Template" })}
              value={template}
              onChange={(e) => setTemplate(e.target.value as MetadataTemplateId)}
            >
              <MenuItem value="">{t("application:folderPreset.templateNone", { defaultValue: "None" })}</MenuItem>
              {ASSET_METADATA_TEMPLATES.map((tpl) => (
                <MenuItem key={tpl.id} value={tpl.id}>
                  {t(tpl.labelKey, { defaultValue: tpl.id })}
                </MenuItem>
              ))}
            </Select>
          </FormControl>

          <Typography variant="caption" color="text.secondary">
            {t("application:folderPreset.hintNote", {
              defaultValue: "Presets apply only inside this folder and do not overwrite your global view preference.",
            })}
          </Typography>
        </Stack>
      </DialogContent>
      <DialogActions sx={{ px: 3, pb: 2, justifyContent: "space-between", flexWrap: "wrap", gap: 1 }}>
        <Button size="small" color="inherit" disabled={saving} onClick={() => void handleReset()} sx={{ textTransform: "none" }}>
          {t("application:folderPreset.resetAction", { defaultValue: "Reset to Default" })}
        </Button>
        <Stack direction="row" spacing={1}>
          <Button size="small" disabled={saving} onClick={onClose} sx={{ textTransform: "none" }}>
            {t("common:cancel")}
          </Button>
          <Button size="small" variant="contained" disableElevation disabled={saving} onClick={() => void handleSave()} sx={{ textTransform: "none" }}>
            {t("application:fileManager.save")}
          </Button>
        </Stack>
      </DialogActions>
    </DraggableDialog>
  );
};

export default FolderPresetDialog;
