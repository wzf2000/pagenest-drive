import {
  Box,
  Chip,
  FormControlLabel,
  Stack,
  Switch,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
  useTheme,
} from "@mui/material";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { ShareDeliveryDTO, ShareDeliveryMode } from "../../../api/extShareDelivery.ts";
import SessionManager from "../../../session";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { FilledTextField } from "../../Common/StyledComponents.tsx";
import { renderWatermarkTemplatePreview } from "../../FileManager/Dialogs/Share/shareDeliveryLogic.ts";

export interface ShareDeliveryFieldsProps {
  value: ShareDeliveryDTO;
  onChange: (next: ShareDeliveryDTO) => void;
  shareId?: string;
  disabled?: boolean;
}

export const defaultShareDeliveryConfig = (): ShareDeliveryDTO => ({
  delivery_mode: "default",
  watermark_enabled: false,
  watermark_text: "{viewer} · {ip} · {date}",
  burn_after_reading: false,
  notify_on_download: false,
  allow_review_comments: false,
  allow_picks: false,
});

const ShareDeliveryFields = ({ value, onChange, shareId, disabled }: ShareDeliveryFieldsProps) => {
  const { t } = useTranslation();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const actor = SessionManager.currentLoginOrNull()?.user;

  const previewText = useMemo(
    () =>
      renderWatermarkTemplatePreview(value.watermark_text, {
        viewer: actor?.nickname || actor?.email || "Guest",
        email: actor?.email || "viewer@example.test",
        ip: "198.51.100.10",
        shareId: shareId || "share",
      }),
    [value.watermark_text, actor?.nickname, actor?.email, shareId],
  );

  const handleModeChange = (_: React.MouseEvent<HTMLElement>, mode: ShareDeliveryMode | null) => {
    if (!mode) return;
    onChange({ ...value, delivery_mode: mode });
  };

  return (
    <Stack spacing={1.75}>
      <Box>
        <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.75, fontWeight: 600 }}>
          {t("application:shareDelivery.modeLabel")}
        </Typography>
        <ToggleButtonGroup
          exclusive
          fullWidth
          size="small"
          disabled={disabled}
          value={value.delivery_mode || "default"}
          onChange={handleModeChange}
        >
          <ToggleButton value="default">{t("application:shareDelivery.modes.default")}</ToggleButton>
          <ToggleButton value="gallery">{t("application:shareDelivery.modes.gallery")}</ToggleButton>
          <ToggleButton value="reading">{t("application:shareDelivery.modes.reading")}</ToggleButton>
        </ToggleButtonGroup>
        <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 0.5 }}>
          {t(`application:shareDelivery.modeHints.${value.delivery_mode || "default"}`)}
        </Typography>
      </Box>

      <Box
        sx={{
          p: 1.5,
          borderRadius: "8px",
          border: `1px solid ${tokens.border}`,
          bgcolor: tokens.surfaceSubtle,
        }}
      >
        <FormControlLabel
          control={
            <Switch
              size="small"
              disabled={disabled}
              checked={Boolean(value.watermark_enabled)}
              onChange={(e) => onChange({ ...value, watermark_enabled: e.target.checked })}
            />
          }
          label={
            <Typography variant="body2" fontWeight={500}>
              {t("application:shareDelivery.watermarkEnabled")}
            </Typography>
          }
        />
        {value.watermark_enabled && (
          <Stack spacing={1} sx={{ mt: 1 }}>
            <FilledTextField
              size="small"
              fullWidth
              disabled={disabled}
              label={t("application:shareDelivery.watermarkTemplate")}
              helperText={t("application:shareDelivery.watermarkTokensHint")}
              value={value.watermark_text}
              onChange={(e) => onChange({ ...value, watermark_text: e.target.value })}
              inputProps={{ maxLength: 255 }}
            />
            <Stack direction="row" spacing={1} alignItems="center">
              <Typography variant="caption" color="text.secondary">
                {t("application:shareDelivery.watermarkPreview")}:
              </Typography>
              <Chip size="small" label={previewText} variant="outlined" />
            </Stack>
          </Stack>
        )}
      </Box>

      <FormControlLabel
        control={
          <Switch
            size="small"
            disabled={disabled}
            checked={Boolean(value.burn_after_reading)}
            onChange={(e) => onChange({ ...value, burn_after_reading: e.target.checked })}
          />
        }
        label={
          <Box>
            <Typography variant="body2" fontWeight={500}>
              {t("application:shareDelivery.burnAfterReading")}
            </Typography>
            <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
              {t("application:shareDelivery.burnAfterReadingHint")}
            </Typography>
          </Box>
        }
      />

      <FormControlLabel
        control={
          <Switch
            size="small"
            disabled={disabled}
            checked={Boolean(value.notify_on_download)}
            onChange={(e) => onChange({ ...value, notify_on_download: e.target.checked })}
          />
        }
        label={
          <Box>
            <Typography variant="body2" fontWeight={500}>
              {t("application:shareDelivery.notifyOnDownload")}
            </Typography>
            <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
              {t("application:shareDelivery.notifyOnDownloadHint")}
            </Typography>
          </Box>
        }
      />

      <Box
        sx={{
          p: 1.5,
          borderRadius: "8px",
          border: `1px solid ${tokens.border}`,
          bgcolor: tokens.surfaceSubtle,
        }}
      >
        <Typography variant="caption" color="text.secondary" sx={{ display: "block", mb: 0.75, fontWeight: 600 }}>
          {t("application:shareDelivery.reviewSectionTitle")}
        </Typography>
        <Stack spacing={1}>
          <FormControlLabel
            control={
              <Switch
                size="small"
                disabled={disabled}
                checked={Boolean(value.allow_review_comments)}
                onChange={(e) => onChange({ ...value, allow_review_comments: e.target.checked })}
              />
            }
            label={
              <Box>
                <Typography variant="body2" fontWeight={500}>
                  {t("application:shareDelivery.allowReviewComments")}
                </Typography>
                <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
                  {t("application:shareDelivery.allowReviewCommentsHint")}
                </Typography>
              </Box>
            }
          />
          <FormControlLabel
            control={
              <Switch
                size="small"
                disabled={disabled}
                checked={Boolean(value.allow_picks)}
                onChange={(e) => onChange({ ...value, allow_picks: e.target.checked })}
              />
            }
            label={
              <Box>
                <Typography variant="body2" fontWeight={500}>
                  {t("application:shareDelivery.allowPicks")}
                </Typography>
                <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
                  {t("application:shareDelivery.allowPicksHint")}
                </Typography>
              </Box>
            }
          />
        </Stack>
      </Box>
    </Stack>
  );
};

export default ShareDeliveryFields;
