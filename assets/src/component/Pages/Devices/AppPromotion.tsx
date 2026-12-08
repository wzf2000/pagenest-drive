import { Box, Button, Paper, Stack, Typography } from "@mui/material";
import { useTranslation } from "react-i18next";
import { brandMark, brandName } from "../../../brand.ts";
import { requestInstall, useInstallPrompt } from "../../../util/installPrompt.ts";

const AppPromotion = () => {
  const { t } = useTranslation();
  const prompt = useInstallPrompt();
  const standalone = window.matchMedia("(display-mode: standalone)").matches;

  return (
    <Paper variant="outlined" sx={{ p: { xs: 3, sm: 4 }, mt: 3, maxWidth: 650 }}>
      <Stack spacing={2.5}>
        <Stack direction="row" spacing={2} alignItems="center">
          <Box component="img" src={brandMark} alt="" width={68} height={68} sx={{ flexShrink: 0 }} />
          <Box>
            <Typography variant="h6" component="h2" fontWeight={650}>
              {t("setting.installDriveTitle", { brand: brandName })}
            </Typography>
            <Typography variant="body2" color="text.secondary">
              {t(standalone ? "setting.driveInstalled" : "setting.installDriveDescription")}
            </Typography>
          </Box>
        </Stack>
        {!standalone && (
          <>
            {prompt && (
              <Button
                variant="contained"
                sx={{ alignSelf: "start" }}
                onClick={() => void requestInstall(prompt).catch(() => undefined)}
              >
                {t("setting.installDrive")}
              </Button>
            )}
            <Stack spacing={1}>
              <Typography variant="body2">{t("setting.installDriveApple")}</Typography>
              <Typography variant="body2">{t("setting.installDriveBrowser")}</Typography>
            </Stack>
          </>
        )}
      </Stack>
    </Paper>
  );
};

export default AppPromotion;
