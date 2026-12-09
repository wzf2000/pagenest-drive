import {
  Box,
  DialogContent,
  FormControlLabel,
  InputAdornment,
  Stack,
  Switch,
  Typography,
  useTheme,
} from "@mui/material";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { sendCreateSpace, sendUpdateSpace, SpaceDTO } from "../../../api/extSpaces.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { FilledTextField } from "../../Common/StyledComponents.tsx";
import DraggableDialog from "../../Dialogs/DraggableDialog.tsx";
import { normalizeSpaceSlugDraft, SPACE_ACCENT_COLORS } from "./spaceLogic.ts";

export interface SpaceDialogProps {
  open: boolean;
  editing?: SpaceDTO | null;
  onClose: () => void;
  onSaved: (space: SpaceDTO) => void;
}

const BYTES_PER_GIB = 1024 * 1024 * 1024;

const SpaceDialog = ({ open, editing, onClose, onSaved }: SpaceDialogProps) => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();

  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  const [slugTouched, setSlugTouched] = useState(false);
  const [description, setDescription] = useState("");
  const [color, setColor] = useState(SPACE_ACCENT_COLORS[0]);
  const [quotaGb, setQuotaGb] = useState("0");
  const [archived, setArchived] = useState(false);
  const [saving, setSaving] = useState(false);
  const [errorText, setErrorText] = useState("");

  useEffect(() => {
    if (!open) return;
    setErrorText("");
    if (editing) {
      setName(editing.name);
      setSlug(editing.slug);
      setSlugTouched(true);
      setDescription(editing.description ?? "");
      setColor(editing.color || SPACE_ACCENT_COLORS[0]);
      setQuotaGb(editing.storage_quota > 0 ? String(Math.round((editing.storage_quota / BYTES_PER_GIB) * 100) / 100) : "0");
      setArchived(Boolean(editing.archived));
    } else {
      setName("");
      setSlug("");
      setSlugTouched(false);
      setDescription("");
      setColor(SPACE_ACCENT_COLORS[0]);
      setQuotaGb("0");
      setArchived(false);
    }
  }, [open, editing]);

  const handleNameChange = (val: string) => {
    setName(val);
    if (!editing && !slugTouched) {
      setSlug(normalizeSpaceSlugDraft(val));
    }
  };

  const handleAccept = async () => {
    const cleanName = name.trim();
    if (!cleanName) {
      setErrorText(t("application:spaces.nameRequired"));
      return;
    }
    const parsedGb = Number(quotaGb);
    const quotaBytes = Number.isFinite(parsedGb) && parsedGb > 0 ? Math.round(parsedGb * BYTES_PER_GIB) : 0;

    setSaving(true);
    setErrorText("");
    try {
      let saved: SpaceDTO;
      if (editing) {
        saved = await dispatch(
          sendUpdateSpace(editing.id, {
            name: cleanName,
            description: description.trim(),
            color,
            storage_quota: quotaBytes,
            archived,
          }),
        );
      } else {
        saved = await dispatch(
          sendCreateSpace({
            name: cleanName,
            slug: slug.trim() || undefined,
            description: description.trim(),
            color,
            storage_quota: quotaBytes,
          }),
        );
      }
      onSaved(saved);
    } catch (err: any) {
      setErrorText(err?.message || t("application:spaces.saveFailed"));
    } finally {
      setSaving(false);
    }
  };

  return (
    <DraggableDialog
      title={t(editing ? "application:spaces.editTitle" : "application:spaces.createTitle")}
      showActions
      showCancel
      loading={saving}
      onAccept={handleAccept}
      dialogProps={{
        open,
        onClose: () => !saving && onClose(),
        fullWidth: true,
        maxWidth: "xs",
      }}
    >
      <DialogContent>
        <Stack spacing={2} sx={{ pt: 0.5 }}>
          <FilledTextField
            label={t("application:spaces.nameLabel")}
            value={name}
            onChange={(e) => handleNameChange(e.target.value)}
            fullWidth
            required
            autoFocus
            inputProps={{ maxLength: 128 }}
          />
          <FilledTextField
            label={t("application:spaces.slugLabel")}
            helperText={t("application:spaces.slugHelper")}
            value={slug}
            disabled={Boolean(editing)}
            onChange={(e) => {
              setSlugTouched(true);
              setSlug(e.target.value.toLowerCase());
            }}
            fullWidth
            inputProps={{ maxLength: 80 }}
          />
          <FilledTextField
            label={t("application:spaces.descriptionLabel")}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            fullWidth
            multiline
            minRows={2}
            inputProps={{ maxLength: 2000 }}
          />
          <FilledTextField
            label={t("application:spaces.quotaLabel")}
            helperText={t("application:spaces.quotaHelper")}
            type="number"
            value={quotaGb}
            onChange={(e) => setQuotaGb(e.target.value)}
            fullWidth
            InputProps={{
              endAdornment: <InputAdornment position="end">GiB</InputAdornment>,
            }}
            inputProps={{ min: 0, step: 0.5 }}
          />
          <Box>
            <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.75, fontWeight: 500 }}>
              {t("application:spaces.colorLabel")}
            </Typography>
            <Stack direction="row" spacing={1}>
              {SPACE_ACCENT_COLORS.map((swatch) => {
                const selected = color === swatch;
                return (
                  <Box
                    key={swatch}
                    onClick={() => setColor(swatch)}
                    role="button"
                    tabIndex={0}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        setColor(swatch);
                      }
                    }}
                    sx={{
                      width: 24,
                      height: 24,
                      borderRadius: "6px",
                      bgcolor: swatch,
                      cursor: "pointer",
                      border: selected
                        ? `2px solid ${theme.palette.text.primary}`
                        : `1px solid ${theme.palette.divider}`,
                      transition: "transform 0.12s ease",
                      transform: selected ? "scale(1.1)" : "none",
                    }}
                  />
                );
              })}
            </Stack>
          </Box>
          {editing && (
            <FormControlLabel
              control={<Switch checked={archived} onChange={(e) => setArchived(e.target.checked)} size="small" />}
              label={t("application:spaces.archivedLabel")}
            />
          )}
          {errorText && (
            <Typography variant="caption" color="error">
              {errorText}
            </Typography>
          )}
        </Stack>
      </DialogContent>
    </DraggableDialog>
  );
};

export default SpaceDialog;
