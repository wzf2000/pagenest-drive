import {
  Box,
  Button,
  Chip,
  DialogContent,
  Divider,
  FormControl,
  FormControlLabel,
  Grid,
  IconButton,
  InputLabel,
  MenuItem,
  Select,
  Stack,
  Switch,
  TextField,
  Typography,
  useTheme,
} from "@mui/material";
import { enqueueSnackbar } from "notistack";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  sendCreateSmartView,
  sendUpdateSmartView,
  SmartViewDTO,
} from "../../../api/extSearch.ts";
import { increaseSmartViewGeneration } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { DefaultCloseAction } from "../../Common/Snackbar/snackbar.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import Add from "../../Icons/Add.tsx";
import DeleteOutlined from "../../Icons/DeleteOutlined.tsx";
import {
  createDefaultSmartViewFormState,
  serializeSmartViewForm,
  SMART_VIEW_DEFAULT_COLORS,
  smartViewDTOToFormState,
  SmartViewFormState,
} from "./smartViewLogic.ts";
import { getSmartViewMetadataSuggestions } from "../../FileManager/folderPresetLogic.ts";

export interface SmartViewDialogProps {
  open: boolean;
  onClose: () => void;
  editingView?: SmartViewDTO | null;
  onSaved?: (saved: SmartViewDTO) => void;
}

const ICON_OPTIONS = ["filter", "doc", "markdown", "pdf", "database", "code", "sparkles"];

const SmartViewDialog = ({ open, onClose, editingView, onSaved }: SmartViewDialogProps) => {
  const { t } = useTranslation("application");
  const theme = useTheme();
  const dispatch = useAppDispatch();

  const [form, setForm] = useState<SmartViewFormState>(createDefaultSmartViewFormState());
  const [submitting, setSubmitting] = useState(false);

  const isEditingExisting = Boolean(editingView && !editingView.is_preset);

  useEffect(() => {
    if (!open) return;
    if (editingView) {
      const initial = smartViewDTOToFormState(editingView);
      if (editingView.is_preset) {
        initial.name = `${editingView.name} (${t("smartViews.copySuffix")})`;
      }
      setForm(initial);
    } else {
      setForm(createDefaultSmartViewFormState());
    }
  }, [open, editingView, t]);

  const handleSave = async () => {
    const serialized = serializeSmartViewForm(form, true);
    if (!serialized.valid || !serialized.payload) {
      const errMsgMap: Record<string, string> = {
        name_required: t("smartViews.errNameRequired"),
        name_too_long: t("smartViews.errNameTooLong"),
        negative_bound: t("smartViews.errNegativeBound"),
        min_exceeds_max: t("smartViews.errMinExceedsMax"),
      };
      enqueueSnackbar(errMsgMap[serialized.error ?? "name_required"] ?? t("smartViews.errInvalid"), {
        variant: "warning",
        action: DefaultCloseAction,
      });
      return;
    }

    setSubmitting(true);
    try {
      let saved: SmartViewDTO;
      if (isEditingExisting && editingView) {
        saved = await dispatch(sendUpdateSmartView(editingView.id, serialized.payload));
      } else {
        saved = await dispatch(sendCreateSmartView(serialized.payload));
      }
      dispatch(increaseSmartViewGeneration());
      enqueueSnackbar(
        isEditingExisting ? t("smartViews.updatedSuccess") : t("smartViews.createdSuccess"),
        { variant: "success", action: DefaultCloseAction },
      );
      onSaved?.(saved);
      onClose();
    } catch {
      // Request layer handles API error notifications.
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <DraggableDialog
      title={isEditingExisting ? t("smartViews.editDialogTitle") : t("smartViews.createDialogTitle")}
      showActions
      showCancel
      loading={submitting}
      okText={isEditingExisting ? t("smartViews.saveAction") : t("smartViews.createAction")}
      onAccept={handleSave}
      dialogProps={{
        open,
        onClose: () => !submitting && onClose(),
        fullWidth: true,
        maxWidth: "sm",
      }}
    >
      <DialogContent sx={{ pt: 1 }}>
        <Stack spacing={2}>
          <Grid container spacing={1.5}>
            <Grid item xs={12} sm={8}>
              <TextField
                fullWidth
                size="small"
                autoFocus
                required
                label={t("smartViews.fieldName")}
                value={form.name}
                onChange={(e) => setForm((prev) => ({ ...prev, name: e.target.value }))}
                placeholder={t("smartViews.fieldNamePlaceholder")}
                slotProps={{ htmlInput: { maxLength: 64 } }}
              />
            </Grid>
            <Grid item xs={12} sm={4}>
              <FormControl fullWidth size="small">
                <InputLabel>{t("smartViews.fieldIcon")}</InputLabel>
                <Select
                  label={t("smartViews.fieldIcon")}
                  value={form.icon}
                  onChange={(e) => setForm((prev) => ({ ...prev, icon: e.target.value }))}
                >
                  {ICON_OPTIONS.map((ic) => (
                    <MenuItem key={ic} value={ic}>
                      {t(`smartViews.icons.${ic}`, { defaultValue: ic })}
                    </MenuItem>
                  ))}
                </Select>
              </FormControl>
            </Grid>
          </Grid>

          <Stack direction="row" alignItems="center" justifyContent="space-between" flexWrap="wrap" gap={1}>
            <Stack direction="row" spacing={0.75} alignItems="center">
              <Typography variant="caption" color="text.secondary">
                {t("smartViews.fieldColor")}:
              </Typography>
              {SMART_VIEW_DEFAULT_COLORS.map((hex) => (
                <Box
                  key={hex}
                  onClick={() => setForm((prev) => ({ ...prev, color: hex }))}
                  sx={{
                    width: 20,
                    height: 20,
                    borderRadius: "50%",
                    bgcolor: hex,
                    cursor: "pointer",
                    border:
                      form.color === hex
                        ? `2px solid ${theme.palette.text.primary}`
                        : `1px solid ${theme.palette.divider}`,
                  }}
                />
              ))}
            </Stack>
            <FormControlLabel
              control={
                <Switch
                  size="small"
                  checked={form.pinned}
                  onChange={(e) => setForm((prev) => ({ ...prev, pinned: e.target.checked }))}
                />
              }
              label={<Typography variant="body2">{t("smartViews.fieldPinned")}</Typography>}
            />
          </Stack>

          <Divider />

          <Stack spacing={1.5}>
            <TextField
              fullWidth
              size="small"
              label={t("smartViews.fieldKeyword")}
              value={form.keyword}
              onChange={(e) => setForm((prev) => ({ ...prev, keyword: e.target.value }))}
              placeholder={t("smartViews.fieldKeywordPlaceholder")}
            />
            <FormControlLabel
              control={
                <Switch
                  size="small"
                  checked={form.fullText}
                  onChange={(e) => setForm((prev) => ({ ...prev, fullText: e.target.checked }))}
                />
              }
              label={<Typography variant="body2">{t("smartViews.fieldFullText")}</Typography>}
            />
          </Stack>

          <Grid container spacing={1.5}>
            <Grid item xs={12} sm={6}>
              <FormControl fullWidth size="small">
                <InputLabel>{t("smartViews.fieldCategory")}</InputLabel>
                <Select
                  label={t("smartViews.fieldCategory")}
                  value={form.category}
                  onChange={(e) => setForm((prev) => ({ ...prev, category: e.target.value }))}
                >
                  <MenuItem value="">{t("smartViews.categoryAny")}</MenuItem>
                  <MenuItem value="document">{t("smartViews.categoryDocument")}</MenuItem>
                  <MenuItem value="image">{t("smartViews.categoryImage")}</MenuItem>
                  <MenuItem value="video">{t("smartViews.categoryVideo")}</MenuItem>
                  <MenuItem value="audio">{t("smartViews.categoryAudio")}</MenuItem>
                  <MenuItem value="code">{t("smartViews.categoryCode")}</MenuItem>
                </Select>
              </FormControl>
            </Grid>
            <Grid item xs={12} sm={6}>
              <TextField
                fullWidth
                size="small"
                label={t("smartViews.fieldExtensions")}
                value={form.extensionsText}
                onChange={(e) => setForm((prev) => ({ ...prev, extensionsText: e.target.value }))}
                placeholder="md, pdf, docx"
              />
            </Grid>
          </Grid>

          <Grid container spacing={1.5}>
            <Grid item xs={12} sm={4}>
              <TextField
                fullWidth
                size="small"
                type="number"
                label={t("smartViews.fieldMinSizeMB")}
                value={form.minSizeMB}
                onChange={(e) => setForm((prev) => ({ ...prev, minSizeMB: e.target.value }))}
                slotProps={{ htmlInput: { min: 0, step: "any" } }}
              />
            </Grid>
            <Grid item xs={12} sm={4}>
              <TextField
                fullWidth
                size="small"
                type="number"
                label={t("smartViews.fieldMaxSizeMB")}
                value={form.maxSizeMB}
                onChange={(e) => setForm((prev) => ({ ...prev, maxSizeMB: e.target.value }))}
                slotProps={{ htmlInput: { min: 0, step: "any" } }}
              />
            </Grid>
            <Grid item xs={12} sm={4}>
              <TextField
                fullWidth
                size="small"
                type="number"
                label={t("smartViews.fieldModifiedDays")}
                value={form.modifiedDays}
                onChange={(e) => setForm((prev) => ({ ...prev, modifiedDays: e.target.value }))}
                slotProps={{ htmlInput: { min: 0 } }}
              />
            </Grid>
          </Grid>

          <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap">
            <Typography variant="caption" color="text.secondary">
              {t("smartViews.quickDays")}:
            </Typography>
            {[7, 30, 90].map((d) => (
              <Chip
                key={d}
                size="small"
                variant={form.modifiedDays === String(d) ? "filled" : "outlined"}
                color={form.modifiedDays === String(d) ? "primary" : "default"}
                label={t("smartViews.lastNDays", { days: d })}
                onClick={() =>
                  setForm((prev) => ({
                    ...prev,
                    modifiedDays: prev.modifiedDays === String(d) ? "" : String(d),
                  }))
                }
              />
            ))}
          </Stack>

          <TextField
            fullWidth
            size="small"
            label={t("smartViews.fieldTags")}
            value={form.tagsText}
            onChange={(e) => setForm((prev) => ({ ...prev, tagsText: e.target.value }))}
            placeholder={t("smartViews.fieldTagsPlaceholder")}
          />

          <Box>
            <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ mb: 0.75 }}>
              <Typography variant="caption" color="text.secondary">
                {t("smartViews.fieldMetadata")}
              </Typography>
              <Button
                size="small"
                startIcon={<Add fontSize="small" />}
                onClick={() =>
                  setForm((prev) => ({
                    ...prev,
                    metadataRows: [...prev.metadataRows, { key: "", value: "" }],
                  }))
                }
              >
                {t("smartViews.addMetadataRule")}
              </Button>
            </Stack>
            <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap sx={{ mb: 1 }}>
              {getSmartViewMetadataSuggestions().map((sug) => (
                <Chip
                  key={sug.key}
                  size="small"
                  variant="outlined"
                  label={t(sug.labelKey.replace(/^application:/, ""), { defaultValue: sug.key.replace(/^ext:meta:/, "") })}
                  onClick={() =>
                    setForm((prev) => ({
                      ...prev,
                      metadataRows: [...prev.metadataRows, { key: sug.key, value: sug.sampleValue }],
                    }))
                  }
                />
              ))}
            </Stack>
            {form.metadataRows.map((row, idx) => (
              <Stack key={idx} direction="row" spacing={1} alignItems="center" sx={{ mb: 1 }}>
                <TextField
                  size="small"
                  fullWidth
                  placeholder={t("smartViews.metadataKeyPlaceholder")}
                  value={row.key}
                  onChange={(e) =>
                    setForm((prev) => ({
                      ...prev,
                      metadataRows: prev.metadataRows.map((r, i) =>
                        i === idx ? { ...r, key: e.target.value } : r,
                      ),
                    }))
                  }
                />
                <TextField
                  size="small"
                  fullWidth
                  placeholder={t("smartViews.metadataValuePlaceholder")}
                  value={row.value}
                  onChange={(e) =>
                    setForm((prev) => ({
                      ...prev,
                      metadataRows: prev.metadataRows.map((r, i) =>
                        i === idx ? { ...r, value: e.target.value } : r,
                      ),
                    }))
                  }
                />
                <IconButton
                  size="small"
                  onClick={() =>
                    setForm((prev) => ({
                      ...prev,
                      metadataRows: prev.metadataRows.filter((_, i) => i !== idx),
                    }))
                  }
                >
                  <DeleteOutlined fontSize="small" />
                </IconButton>
              </Stack>
            ))}
          </Box>

          <Grid container spacing={1.5}>
            <Grid item xs={6}>
              <FormControl fullWidth size="small">
                <InputLabel>{t("smartViews.fieldSortBy")}</InputLabel>
                <Select
                  label={t("smartViews.fieldSortBy")}
                  value={form.sortBy}
                  onChange={(e) => setForm((prev) => ({ ...prev, sortBy: e.target.value }))}
                >
                  <MenuItem value="updated_at">{t("smartViews.sortUpdatedAt")}</MenuItem>
                  <MenuItem value="created_at">{t("smartViews.sortCreatedAt")}</MenuItem>
                  <MenuItem value="size">{t("smartViews.sortSize")}</MenuItem>
                  <MenuItem value="name">{t("smartViews.sortName")}</MenuItem>
                </Select>
              </FormControl>
            </Grid>
            <Grid item xs={6}>
              <FormControl fullWidth size="small">
                <InputLabel>{t("smartViews.fieldSortDirection")}</InputLabel>
                <Select
                  label={t("smartViews.fieldSortDirection")}
                  value={form.sortDirection}
                  onChange={(e) => setForm((prev) => ({ ...prev, sortDirection: e.target.value }))}
                >
                  <MenuItem value="desc">{t("smartViews.sortDesc")}</MenuItem>
                  <MenuItem value="asc">{t("smartViews.sortAsc")}</MenuItem>
                </Select>
              </FormControl>
            </Grid>
          </Grid>
        </Stack>
      </DialogContent>
    </DraggableDialog>
  );
};

export default SmartViewDialog;
