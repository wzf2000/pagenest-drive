import {
  alpha,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  IconButton,
  LinearProgress,
  Stack,
  Typography,
  useTheme,
} from "@mui/material";
import React, { useCallback, useContext, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useLocation, useNavigate } from "react-router-dom";
import { setSearchPopup } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import SessionManager from "../../../session";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { PageVariant, PageVariantContext } from "../../Frame/NavBarFrame.tsx";
import Dismiss from "../../Icons/Dismiss.tsx";
import {
  markOnboardingDismissed,
  ONBOARDING_STEPS,
  REPLAY_TOUR_EVENT,
  shouldAutoOpenOnboarding,
} from "./guideData.ts";

const OnboardingTourDialog: React.FC = () => {
  const { t } = useTranslation("application");
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const location = useLocation();
  const navigate = useNavigate();
  const dispatch = useAppDispatch();
  const pageVariant = useContext(PageVariantContext);

  const userId = SessionManager.currentLoginOrNull()?.user?.id;
  const [open, setOpen] = useState(false);
  const [stepIdx, setStepIdx] = useState(0);

  useEffect(() => {
    const canAutoOpen = shouldAutoOpenOnboarding({
      userId,
      pathname: location.pathname,
      isDashboard: pageVariant === PageVariant.dashboard,
    });
    if (!canAutoOpen) {
      return;
    }
    const timer = window.setTimeout(() => {
      setStepIdx(0);
      setOpen(true);
    }, 650);
    return () => window.clearTimeout(timer);
  }, [userId, location.pathname, pageVariant]);

  useEffect(() => {
    const onReplay = () => {
      setStepIdx(0);
      setOpen(true);
    };
    window.addEventListener(REPLAY_TOUR_EVENT, onReplay);
    return () => window.removeEventListener(REPLAY_TOUR_EVENT, onReplay);
  }, []);

  const handleClose = useCallback(() => {
    markOnboardingDismissed(userId);
    setOpen(false);
  }, [userId]);

  const current = ONBOARDING_STEPS[stepIdx] ?? ONBOARDING_STEPS[0];
  const progressPct = Math.round(((stepIdx + 1) / ONBOARDING_STEPS.length) * 100);

  const handleStepAction = useCallback(() => {
    markOnboardingDismissed(userId);
    setOpen(false);
    if (current.actionType === "commandPalette") {
      dispatch(setSearchPopup(true));
      return;
    }
    if (current.actionRoute) {
      navigate(current.actionRoute);
    }
  }, [current, dispatch, navigate, userId]);

  const handleOpenFullGuide = useCallback(() => {
    markOnboardingDismissed(userId);
    setOpen(false);
    navigate("/guide");
  }, [navigate, userId]);

  return (
    <Dialog
      open={open}
      onClose={handleClose}
      fullWidth
      maxWidth="sm"
      PaperProps={{
        sx: {
          bgcolor: tokens.surface,
          border: `1px solid ${tokens.border}`,
          backgroundImage: "none",
          borderRadius: 2,
          overflow: "hidden",
        },
      }}
    >
      <LinearProgress variant="determinate" value={progressPct} sx={{ height: 3 }} />
      <DialogTitle
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          px: { xs: 2, sm: 3 },
          pb: 1,
          bgcolor: tokens.canvas,
        }}
      >
        <Stack direction="row" spacing={1} alignItems="center" sx={{ minWidth: 0 }}>
          <Chip
            size="small"
            label={current.badge}
            color="primary"
            variant="outlined"
            sx={{ fontVariantNumeric: "tabular-nums", fontWeight: 600, flexShrink: 0 }}
          />
          <Typography
            variant="subtitle1"
            noWrap
            sx={{ fontWeight: 700, fontSize: { xs: "0.95rem", sm: "1rem" } }}
          >
            {t("guide.tourWelcomeHeader")}
          </Typography>
        </Stack>
        <IconButton size="small" onClick={handleClose} aria-label="close">
          <Dismiss fontSize="small" />
        </IconButton>
      </DialogTitle>
      <Divider />
      <DialogContent sx={{ py: 2.5 }}>
        <Stack spacing={2}>
          <Box>
            <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
              <Typography variant="h6" sx={{ fontWeight: 700 }}>
                {t(current.titleKey)}
              </Typography>
              {current.shortcutHint && (
                <Chip
                  size="small"
                  label={current.shortcutHint}
                  sx={{
                    fontFamily: "monospace",
                    fontSize: "0.75rem",
                    bgcolor: alpha(theme.palette.primary.main, 0.1),
                    color: theme.palette.primary.main,
                  }}
                />
              )}
            </Stack>
            <Typography variant="body2" color="text.secondary" sx={{ mt: 0.75, lineHeight: 1.65 }}>
              {t(current.descKey)}
            </Typography>
          </Box>

          <Stack
            spacing={1}
            sx={{
              p: 1.75,
              borderRadius: 1.5,
              border: `1px solid ${tokens.border}`,
              bgcolor: tokens.canvas,
            }}
          >
            {current.highlightsKeys.map((key, idx) => (
              <Stack key={key} direction="row" spacing={1.25} alignItems="flex-start">
                <Box
                  sx={{
                    width: 20,
                    height: 20,
                    borderRadius: "50%",
                    flexShrink: 0,
                    mt: 0.15,
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "center",
                    fontSize: "0.72rem",
                    fontWeight: 700,
                    bgcolor: alpha(theme.palette.primary.main, 0.14),
                    color: theme.palette.primary.main,
                  }}
                >
                  {idx + 1}
                </Box>
                <Typography variant="body2" sx={{ lineHeight: 1.55 }}>
                  {t(key)}
                </Typography>
              </Stack>
            ))}
          </Stack>

          <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
            {current.actionLabelKey && (
              <Button size="small" variant="outlined" onClick={handleStepAction} sx={{ textTransform: "none" }}>
                {t(current.actionLabelKey)}
              </Button>
            )}
            <Button size="small" variant="text" onClick={handleOpenFullGuide} sx={{ textTransform: "none" }}>
              {t("guide.openFullGuide")}
            </Button>
          </Stack>
        </Stack>
      </DialogContent>
      <Divider />
      <DialogActions sx={{ px: 2.5, py: 1.5, justifyContent: "space-between" }}>
        <Button size="small" color="inherit" onClick={handleClose} sx={{ textTransform: "none" }}>
          {t("guide.tourSkip")}
        </Button>
        <Stack direction="row" spacing={1}>
          {stepIdx > 0 && (
            <Button
              size="small"
              variant="outlined"
              onClick={() => setStepIdx((i) => Math.max(0, i - 1))}
              sx={{ textTransform: "none" }}
            >
              {t("guide.tourPrev")}
            </Button>
          )}
          {stepIdx < ONBOARDING_STEPS.length - 1 ? (
            <Button
              size="small"
              variant="contained"
              disableElevation
              onClick={() => setStepIdx((i) => Math.min(ONBOARDING_STEPS.length - 1, i + 1))}
              sx={{ textTransform: "none" }}
            >
              {t("guide.tourNext")}
            </Button>
          ) : (
            <Button size="small" variant="contained" disableElevation onClick={handleClose} sx={{ textTransform: "none" }}>
              {t("guide.tourFinish")}
            </Button>
          )}
        </Stack>
      </DialogActions>
    </Dialog>
  );
};

export default OnboardingTourDialog;
