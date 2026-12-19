import {
  Box,
  Button,
  Chip,
  Collapse,
  FormControl,
  InputLabel,
  MenuItem,
  Select,
  Stack,
  TextField,
  Typography,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { FileResponse, FileType, Metadata } from "../../../api/explorer.ts";
import { sendUpdateFileMetadataTemplate } from "../../../api/extFolderPrefs.ts";
import { updateItemMetadata } from "../../../redux/fileManagerSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import SessionManager from "../../../session";
import CrUri, { Filesystem } from "../../../util/uri.ts";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import { FileManagerIndex } from "../FileManager.tsx";
import {
  ASSET_METADATA_TEMPLATES,
  detectActiveTemplate,
  extractMetaTemplateFields,
  getAssetMetadataTemplate,
  isVaultVirtualPath,
  type MetadataTemplateId,
} from "../folderPresetLogic.ts";

export interface StructuredMetaCardProps {
  target: FileResponse;
  setTarget: (target: FileResponse | undefined | null) => void;
}

const StructuredMetaCard = ({ target, setTarget }: StructuredMetaCardProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const parentFolder = useAppSelector((state) => state.fileManager[FileManagerIndex.main]?.list?.parent);
  const isLogin = Boolean(SessionManager.currentLoginOrNull());

  const existingFields = useMemo(() => extractMetaTemplateFields(target.metadata), [target.metadata]);
  const detectedTpl = useMemo(
    () => detectActiveTemplate(target.metadata, parentFolder?.metadata),
    [target.metadata, parentFolder?.metadata],
  );

  const [manualTpl, setManualTpl] = useState<MetadataTemplateId>("");
  const [pickerOpen, setPickerOpen] = useState(false);
  const [draft, setDraft] = useState<Record<string, string>>({});
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    setManualTpl("");
    setPickerOpen(false);
    setDraft(extractMetaTemplateFields(target.metadata));
  }, [target.id]);

  useEffect(() => {
    setDraft(extractMetaTemplateFields(target.metadata));
  }, [target.metadata]);

  const canRender = useMemo(() => {
    if (!isLogin || target.type !== FileType.file || !target.owned) return false;
    if (target.metadata?.[Metadata.restore_uri] || target.metadata?.[Metadata.share_redirect]) return false;
    if (isVaultVirtualPath(target.path)) return false;
    try {
      return new CrUri(target.path).fs() === Filesystem.my;
    } catch {
      return false;
    }
  }, [isLogin, target]);

  if (!canRender) {
    return null;
  }

  const activeTplId = manualTpl || detectedTpl;
  const activeTpl = getAssetMetadataTemplate(activeTplId);
  const hasExisting = Object.keys(existingFields).length > 0;
  const shouldShowForm = Boolean(activeTpl);

  const handleSave = async () => {
    if (!activeTpl || saving) return;
    setSaving(true);
    try {
      const fieldsPayload: Record<string, string> = {};
      const clearKeys: string[] = [];
      for (const f of activeTpl.fields) {
        const val = (draft[f.key] ?? "").trim();
        if (val) {
          fieldsPayload[f.key] = val;
        } else if (Object.prototype.hasOwnProperty.call(existingFields, f.key)) {
          clearKeys.push(f.key);
        }
      }
      if (Object.keys(fieldsPayload).length === 0 && clearKeys.length === 0) {
        enqueueSnackbar(t("application:metaTemplate.nothingToSave", { defaultValue: "No changes to save" }), {
          variant: "info",
          action: DefaultCloseAction,
        });
        return;
      }
      const res = await dispatch(
        sendUpdateFileMetadataTemplate({
          file_id: target.id,
          fields: fieldsPayload,
          clear: clearKeys,
        }),
      );
      setTarget({ ...target, metadata: res.metadata });
      dispatch(
        updateItemMetadata({
          index: FileManagerIndex.main,
          value: { id: target.id, path: target.path, metadata: res.metadata },
        }),
      );
      enqueueSnackbar(t("application:metaTemplate.savedSuccess", { defaultValue: "Properties saved" }), {
        variant: "success",
        action: DefaultCloseAction,
      });
    } catch {
      // Request layer shows error feedback.
    } finally {
      setSaving(false);
    }
  };

  const handleClearAll = async () => {
    const keys = Object.keys(existingFields);
    if (keys.length === 0 || saving) return;
    setSaving(true);
    try {
      const res = await dispatch(
        sendUpdateFileMetadataTemplate({
          file_id: target.id,
          clear: keys,
        }),
      );
      setTarget({ ...target, metadata: res.metadata });
      dispatch(
        updateItemMetadata({
          index: FileManagerIndex.main,
          value: { id: target.id, path: target.path, metadata: res.metadata },
        }),
      );
      setManualTpl("");
      setDraft({});
      enqueueSnackbar(t("application:metaTemplate.clearedSuccess", { defaultValue: "Properties cleared" }), {
        variant: "success",
        action: DefaultCloseAction,
      });
    } catch {
      // Request layer handles error notifications.
    } finally {
      setSaving(false);
    }
  };

  if (!shouldShowForm && !hasExisting) {
    return (
      <Box data-pagenest-meta-template="collapsed">
        <Button
          size="small"
          variant="text"
          onClick={() => setPickerOpen((v) => !v)}
          sx={{
            px: 0.5,
            py: 0.25,
            fontSize: "0.75rem",
            color: "text.secondary",
            textTransform: "none",
          }}
        >
          {t("application:metaTemplate.applyTemplateCollapsed", { defaultValue: "+ Apply metadata template" })}
        </Button>
        <Collapse in={pickerOpen}>
          <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap sx={{ pt: 0.75 }}>
            {ASSET_METADATA_TEMPLATES.map((tpl) => (
              <Chip
                key={tpl.id}
                size="small"
                variant="outlined"
                label={t(tpl.labelKey, { defaultValue: tpl.id })}
                onClick={() => {
                  setManualTpl(tpl.id);
                  setPickerOpen(false);
                }}
              />
            ))}
          </Stack>
        </Collapse>
      </Box>
    );
  }

  return (
    <Box data-pagenest-meta-template="expanded">
      <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ pt: 1, pb: 0.5 }} spacing={1}>
        <Typography color="textPrimary" fontWeight={500} variant="subtitle1">
          {t("application:metaTemplate.cardTitle", { defaultValue: "Structured Properties" })}
        </Typography>
        <FormControl size="small" variant="standard" sx={{ minWidth: 96 }}>
          <Select
            value={activeTplId}
            onChange={(e) => setManualTpl(e.target.value as MetadataTemplateId)}
            sx={{ fontSize: "0.75rem" }}
          >
            {ASSET_METADATA_TEMPLATES.map((tpl) => (
              <MenuItem key={tpl.id} value={tpl.id} sx={{ fontSize: "0.8rem" }}>
                {t(tpl.labelKey, { defaultValue: tpl.id })}
              </MenuItem>
            ))}
          </Select>
        </FormControl>
      </Stack>

      <Stack
        spacing={1.25}
        sx={{
          p: 1.25,
          borderRadius: 1.5,
          border: "1px solid",
          borderColor: "divider",
          bgcolor: "background.default",
        }}
      >
        {activeTpl?.fields.map((field) => {
          const val = draft[field.key] ?? "";
          if (field.kind === "select" && field.options) {
            return (
              <FormControl key={field.key} fullWidth size="small">
                <InputLabel>{t(field.labelKey, { defaultValue: field.key })}</InputLabel>
                <Select
                  label={t(field.labelKey, { defaultValue: field.key })}
                  value={val}
                  onChange={(e) => setDraft((prev) => ({ ...prev, [field.key]: String(e.target.value) }))}
                >
                  <MenuItem value="">
                    <em>—</em>
                  </MenuItem>
                  {field.options.map((opt) => (
                    <MenuItem key={opt.value} value={opt.value}>
                      {t(opt.labelKey, { defaultValue: opt.value })}
                    </MenuItem>
                  ))}
                </Select>
              </FormControl>
            );
          }
          return (
            <TextField
              key={field.key}
              fullWidth
              size="small"
              label={t(field.labelKey, { defaultValue: field.key })}
              value={val}
              onChange={(e) => setDraft((prev) => ({ ...prev, [field.key]: e.target.value }))}
              slotProps={{ htmlInput: { maxLength: 256 } }}
            />
          );
        })}

        <Stack direction="row" spacing={1} justifyContent="space-between" alignItems="center" flexWrap="wrap" useFlexGap>
          <Button
            size="small"
            color="inherit"
            disabled={saving || !hasExisting}
            onClick={() => void handleClearAll()}
            sx={{ minWidth: 0, textTransform: "none", fontSize: "0.75rem" }}
          >
            {t("application:metaTemplate.clearAction", { defaultValue: "Clear" })}
          </Button>
          <Button
            size="small"
            variant="contained"
            disableElevation
            disabled={saving}
            onClick={() => void handleSave()}
            sx={{ minWidth: 0, textTransform: "none", fontSize: "0.75rem" }}
          >
            {t("application:metaTemplate.saveAction", { defaultValue: "Save Properties" })}
          </Button>
        </Stack>
      </Stack>
    </Box>
  );
};

export default StructuredMetaCard;
