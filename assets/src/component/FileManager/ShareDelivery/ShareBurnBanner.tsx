import { alpha, Box, Chip, Stack, Typography, useTheme } from "@mui/material";
import { useTranslation } from "react-i18next";
import Timer from "../../Icons/Timer.tsx";

export interface ShareBurnBannerProps {
  visible?: boolean;
}

const ShareBurnBanner = ({ visible }: ShareBurnBannerProps) => {
  const { t } = useTranslation();
  const theme = useTheme();
  if (!visible) {
    return null;
  }

  return (
    <Box
      data-pagenest-burn-banner="true"
      sx={{
        px: 2,
        py: 1,
        borderRadius: "8px",
        border: `1px solid ${alpha(theme.palette.warning.main, 0.4)}`,
        bgcolor: alpha(theme.palette.warning.main, theme.palette.mode === "dark" ? 0.14 : 0.08),
      }}
    >
      <Stack direction="row" spacing={1.25} alignItems="center" flexWrap="wrap">
        <Chip
          size="small"
          color="warning"
          icon={<Timer fontSize="small" />}
          label={t("application:shareDelivery.burnBannerBadge")}
          sx={{ height: 22, fontWeight: 600 }}
        />
        <Typography variant="body2" color="text.primary" sx={{ fontWeight: 500 }}>
          {t("application:shareDelivery.burnBannerMessage")}
        </Typography>
      </Stack>
    </Box>
  );
};

export default ShareBurnBanner;
