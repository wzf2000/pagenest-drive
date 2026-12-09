import {
  alpha,
  Box,
  Button,
  Chip,
  Container,
  Divider,
  Grid,
  Paper,
  Stack,
  TextField,
  Typography,
  useTheme,
} from "@mui/material";
import React, { useCallback, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router-dom";
import { setSearchPopup } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch } from "../../../redux/hooks.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import PageHeader from "../PageHeader.tsx";
import {
  filterGuidePlaybooks,
  GUIDE_CATEGORIES,
  GUIDE_PLAYBOOKS,
  GUIDE_SHORTCUTS,
  REPLAY_TOUR_EVENT,
  type GuideCategory,
  type GuidePlaybook,
} from "./guideData.ts";

const CATEGORY_LABEL_KEY: Record<GuideCategory, string> = {
  all: "guide.catAll",
  workspace: "guide.catWorkspace",
  reading: "guide.catReading",
  writing: "guide.catWriting",
  automation: "guide.catAutomation",
  collaboration: "guide.catCollaboration",
  media: "guide.catMedia",
  security: "guide.catSecurity",
};

const GuidePage: React.FC = () => {
  const { t } = useTranslation("application");
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const navigate = useNavigate();
  const dispatch = useAppDispatch();

  const [category, setCategory] = useState<GuideCategory>("all");
  const [query, setQuery] = useState("");
  const [copiedId, setCopiedId] = useState<string | null>(null);

  const visiblePlaybooks = useMemo(
    () => filterGuidePlaybooks(GUIDE_PLAYBOOKS, category, query, (key) => t(key)),
    [category, query, t],
  );

  const handleCopySnippet = useCallback(async (id: string, code: string) => {
    try {
      await navigator.clipboard.writeText(code);
      setCopiedId(id);
      window.setTimeout(() => {
        setCopiedId((prev) => (prev === id ? null : prev));
      }, 1800);
    } catch {
      // Ignore clipboard permission errors cleanly.
    }
  }, []);

  const handlePlaybookAction = useCallback(
    (pb: GuidePlaybook) => {
      if (pb.actionType === "commandPalette") {
        dispatch(setSearchPopup(true));
        return;
      }
      if (pb.actionRoute) {
        navigate(pb.actionRoute);
      }
    },
    [dispatch, navigate],
  );

  return (
    <Box sx={{ flex: 1, overflowY: "auto", pb: 6 }}>
      <Container maxWidth="lg" sx={{ py: { xs: 2, sm: 3 } }}>
        <PageHeader title={t("guide.pageTitle")} />

        {/* Hero / Quick Actions */}
        <Paper
          elevation={0}
          sx={{
            p: { xs: 2, sm: 3 },
            mb: 3,
            borderRadius: 2,
            border: `1px solid ${tokens.border}`,
            bgcolor: tokens.surface,
          }}
        >
          <Stack
            direction={{ xs: "column", md: "row" }}
            spacing={2}
            justifyContent="space-between"
            alignItems={{ xs: "flex-start", md: "center" }}
          >
            <Box sx={{ maxWidth: 680 }}>
              <Typography variant="h6" sx={{ fontWeight: 700 }}>
                {t("guide.heroTitle")}
              </Typography>
              <Typography variant="body2" color="text.secondary" sx={{ mt: 0.75, lineHeight: 1.65 }}>
                {t("guide.heroSubtitle")}
              </Typography>
            </Box>
            <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
              <Button
                variant="contained"
                disableElevation
                size="small"
                onClick={() => window.dispatchEvent(new CustomEvent(REPLAY_TOUR_EVENT))}
                sx={{ textTransform: "none" }}
              >
                {t("guide.replayTour")}
              </Button>
              <Button
                variant="outlined"
                size="small"
                onClick={() => dispatch(setSearchPopup(true))}
                sx={{ textTransform: "none" }}
              >
                {t("guide.actionTryCommandPalette")}
              </Button>
            </Stack>
          </Stack>
        </Paper>

        {/* Keyboard Shortcuts Cheat Sheet */}
        <Paper
          elevation={0}
          sx={{
            p: { xs: 2, sm: 2.5 },
            mb: 3,
            borderRadius: 2,
            border: `1px solid ${tokens.border}`,
            bgcolor: tokens.canvas,
          }}
        >
          <Typography variant="subtitle2" sx={{ fontWeight: 700, mb: 1.5 }}>
            {t("guide.shortcutsTitle")}
          </Typography>
          <Grid container spacing={1.25}>
            {GUIDE_SHORTCUTS.map((sc) => (
              <Grid item xs={12} sm={6} md={4} key={sc.labelKey}>
                <Box
                  sx={{
                    p: 1.25,
                    borderRadius: 1.5,
                    border: `1px solid ${tokens.border}`,
                    bgcolor: tokens.surface,
                    height: "100%",
                  }}
                >
                  <Stack direction="row" spacing={0.5} alignItems="center" flexWrap="wrap" useFlexGap sx={{ mb: 0.5 }}>
                    {sc.keys.map((k) => (
                      <Chip
                        key={k}
                        size="small"
                        label={k}
                        sx={{
                          height: 22,
                          fontFamily: "monospace",
                          fontSize: "0.72rem",
                          fontWeight: 600,
                          bgcolor: alpha(theme.palette.primary.main, 0.1),
                          color: theme.palette.primary.main,
                        }}
                      />
                    ))}
                    <Typography variant="body2" sx={{ fontWeight: 600, ml: 0.5 }}>
                      {t(sc.labelKey)}
                    </Typography>
                  </Stack>
                  <Typography variant="caption" color="text.secondary" sx={{ display: "block", lineHeight: 1.5 }}>
                    {t(sc.descKey)}
                  </Typography>
                </Box>
              </Grid>
            ))}
          </Grid>
        </Paper>

        {/* Category Filter & Search */}
        <Stack
          direction={{ xs: "column", sm: "row" }}
          spacing={1.5}
          alignItems={{ xs: "stretch", sm: "center" }}
          justifyContent="space-between"
          sx={{ mb: 2.5 }}
        >
          <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
            {GUIDE_CATEGORIES.map((cat) => (
              <Chip
                key={cat}
                size="small"
                label={t(CATEGORY_LABEL_KEY[cat])}
                color={category === cat ? "primary" : "default"}
                variant={category === cat ? "filled" : "outlined"}
                onClick={() => setCategory(cat)}
              />
            ))}
          </Stack>
          <TextField
            size="small"
            placeholder={t("guide.searchPlaceholder")}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            sx={{ minWidth: { xs: "100%", sm: 240 } }}
          />
        </Stack>

        {/* Feature Playbooks */}
        {visiblePlaybooks.length === 0 ? (
          <Paper
            elevation={0}
            sx={{
              p: 4,
              textAlign: "center",
              borderRadius: 2,
              border: `1px solid ${tokens.border}`,
              bgcolor: tokens.surface,
            }}
          >
            <Typography variant="body2" color="text.secondary">
              {t("guide.emptyFilter")}
            </Typography>
          </Paper>
        ) : (
          <Grid container spacing={2.5}>
            {visiblePlaybooks.map((pb) => (
              <Grid item xs={12} md={6} key={pb.id}>
                <Paper
                  elevation={0}
                  sx={{
                    p: 2.5,
                    height: "100%",
                    borderRadius: 2,
                    border: `1px solid ${tokens.border}`,
                    bgcolor: tokens.surface,
                    display: "flex",
                    flexDirection: "column",
                    gap: 1.5,
                  }}
                >
                  <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                    <Typography variant="subtitle1" sx={{ fontWeight: 700 }}>
                      {t(pb.titleKey)}
                    </Typography>
                    <Chip
                      size="small"
                      label={pb.versionBadge}
                      variant="outlined"
                      sx={{ fontSize: "0.7rem", height: 22, fontVariantNumeric: "tabular-nums" }}
                    />
                  </Stack>

                  <Typography variant="body2" color="text.secondary" sx={{ lineHeight: 1.6 }}>
                    {t(pb.summaryKey)}
                  </Typography>

                  <Stack spacing={0.85}>
                    {pb.stepKeys.map((stepKey, idx) => (
                      <Stack key={stepKey} direction="row" spacing={1} alignItems="flex-start">
                        <Typography
                          variant="caption"
                          sx={{
                            fontWeight: 700,
                            color: theme.palette.primary.main,
                            mt: 0.15,
                            minWidth: 18,
                            fontVariantNumeric: "tabular-nums",
                          }}
                        >
                          {idx + 1}.
                        </Typography>
                        <Typography variant="body2" sx={{ lineHeight: 1.55 }}>
                          {t(stepKey)}
                        </Typography>
                      </Stack>
                    ))}
                  </Stack>

                  {pb.exampleCode && (
                    <Box
                      sx={{
                        mt: "auto",
                        borderRadius: 1.5,
                        border: `1px solid ${tokens.border}`,
                        bgcolor: tokens.canvas,
                        overflow: "hidden",
                      }}
                    >
                      <Stack
                        direction="row"
                        alignItems="center"
                        justifyContent="space-between"
                        sx={{ px: 1.25, py: 0.6, borderBottom: `1px solid ${tokens.border}` }}
                      >
                        <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 600 }}>
                          {pb.exampleTitleKey ? t(pb.exampleTitleKey) : t("guide.exampleLabel")}
                        </Typography>
                        <Button
                          size="small"
                          variant="text"
                          onClick={() => handleCopySnippet(pb.id, pb.exampleCode!)}
                          sx={{ minWidth: 0, px: 0.75, py: 0, fontSize: "0.72rem", textTransform: "none" }}
                        >
                          {copiedId === pb.id ? t("guide.copied") : t("guide.copyExample")}
                        </Button>
                      </Stack>
                      <Box
                        component="pre"
                        sx={{
                          m: 0,
                          p: 1.25,
                          fontFamily: "monospace",
                          fontSize: "0.76rem",
                          lineHeight: 1.55,
                          overflowX: "auto",
                          whiteSpace: "pre",
                        }}
                      >
                        {pb.exampleCode}
                      </Box>
                    </Box>
                  )}

                  <Divider />

                  <Stack direction="row" justifyContent="flex-end">
                    <Button
                      size="small"
                      variant="outlined"
                      onClick={() => handlePlaybookAction(pb)}
                      sx={{ textTransform: "none" }}
                    >
                      {t(pb.actionLabelKey)}
                    </Button>
                  </Stack>
                </Paper>
              </Grid>
            ))}
          </Grid>
        )}
      </Container>
    </Box>
  );
};

export default GuidePage;
