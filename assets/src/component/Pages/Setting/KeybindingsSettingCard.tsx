import { KeyboardOutlined, RestartAltRounded } from "@mui/icons-material";
import {
  Alert,
  alpha,
  Box,
  Button,
  Chip,
  IconButton,
  Paper,
  Stack,
  Tooltip,
  Typography,
  useTheme,
} from "@mui/material";
import React, { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useKeybindings } from "../../../hooks/useKeybindings.ts";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import {
  DEFAULT_KEYBINDINGS,
  eventToBindingString,
  formatBindingTokens,
  isMacKeyPlatform,
  KEYBINDING_DEFINITIONS,
  type KeybindingActionId,
  type KeybindingCategory,
  resetActionKeybinding,
  resetAllKeybindings,
  setActionKeybinding,
} from "../../../util/keybindings.ts";

const KeybindingsSettingCard: React.FC = () => {
  const { t } = useTranslation("application");
  const theme = useTheme();
  const isDark = theme.palette.mode === "dark";
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const keybindings = useKeybindings();
  const isMac = useMemo(() => isMacKeyPlatform(), []);

  const [recordingId, setRecordingId] = useState<KeybindingActionId | null>(null);
  const [conflictState, setConflictState] = useState<{
    actionId: KeybindingActionId;
    candidate: string;
    conflictWith: KeybindingActionId;
  } | null>(null);

  useEffect(() => {
    if (!recordingId) return;
    const handleCapture = (e: KeyboardEvent) => {
      e.preventDefault();
      e.stopPropagation();
      if (e.key === "Escape") {
        setRecordingId(null);
        return;
      }
      const next = eventToBindingString(e, isMac);
      if (!next) return;
      const result = setActionKeybinding(recordingId, next);
      if (result.ok) {
        setConflictState(null);
        setRecordingId(null);
      } else if (result.error === "conflict" && result.conflictWith) {
        setConflictState({
          actionId: recordingId,
          candidate: next,
          conflictWith: result.conflictWith,
        });
        setRecordingId(null);
      }
    };
    window.addEventListener("keydown", handleCapture, true);
    return () => window.removeEventListener("keydown", handleCapture, true);
  }, [isMac, recordingId]);

  const hasAnyCustom = useMemo(
    () => KEYBINDING_DEFINITIONS.some((def) => keybindings[def.id] !== DEFAULT_KEYBINDINGS[def.id]),
    [keybindings],
  );

  const labelForAction = (id: KeybindingActionId) => {
    const def = KEYBINDING_DEFINITIONS.find((d) => d.id === id);
    return def ? t(def.labelKey) : id;
  };

  const categories: Array<{ id: KeybindingCategory; titleKey: string; defaultTitle: string }> = [
    { id: "navigation", titleKey: "shortcuts.catNavigation", defaultTitle: "Navigation" },
    { id: "files", titleKey: "shortcuts.catFiles", defaultTitle: "Files & Editing" },
    { id: "workspace", titleKey: "shortcuts.catWorkspace", defaultTitle: "Workspace" },
  ];

  return (
    <Box id="keybindings" sx={{ scrollMarginTop: 88 }}>
      <Paper
        elevation={0}
        sx={{
          p: { xs: 2, sm: 2.5 },
          borderRadius: 2.5,
          border: `1px solid ${tokens.border}`,
          bgcolor: tokens.surface,
        }}
      >
        <Stack
          direction={{ xs: "column", sm: "row" }}
          spacing={1.5}
          justifyContent="space-between"
          alignItems={{ xs: "flex-start", sm: "center" }}
          sx={{ mb: 2 }}
        >
          <Stack direction="row" spacing={1.25} alignItems="center">
            <KeyboardOutlined fontSize="small" sx={{ color: tokens.primary }} />
            <Box>
              <Typography variant="subtitle1" fontWeight={600}>
                {t("shortcuts.settingsTitle", { defaultValue: "Keyboard Shortcuts" })}
              </Typography>
              <Typography variant="caption" color="text.secondary">
                {t("shortcuts.settingsSubtitle", {
                  defaultValue:
                    "Click any shortcut badge to record a new key combination. Stored locally in this browser.",
                })}
              </Typography>
            </Box>
          </Stack>
          <Button
            size="small"
            variant="outlined"
            startIcon={<RestartAltRounded fontSize="small" />}
            disabled={!hasAnyCustom && !conflictState}
            onClick={() => {
              resetAllKeybindings();
              setConflictState(null);
              setRecordingId(null);
            }}
            sx={{ textTransform: "none", flexShrink: 0 }}
          >
            {t("shortcuts.resetAll", { defaultValue: "Reset All to Defaults" })}
          </Button>
        </Stack>

        {conflictState && (
          <Alert severity="warning" onClose={() => setConflictState(null)} sx={{ mb: 2 }}>
            {t("shortcuts.conflictAlert", {
              defaultValue: "Shortcut {{keys}} is already assigned to \"{{target}}\". Existing binding was preserved.",
              keys: formatBindingTokens(conflictState.candidate, isMac).join(isMac ? "" : " + "),
              target: labelForAction(conflictState.conflictWith),
            })}
          </Alert>
        )}

        <Stack spacing={2.5}>
          {categories.map((cat) => {
            const defs = KEYBINDING_DEFINITIONS.filter((d) => d.category === cat.id);
            return (
              <Box key={cat.id}>
                <Typography
                  variant="overline"
                  sx={{
                    color: tokens.primary,
                    fontWeight: 700,
                    letterSpacing: "0.08em",
                    display: "block",
                    mb: 0.75,
                  }}
                >
                  {t(cat.titleKey, { defaultValue: cat.defaultTitle })}
                </Typography>
                <Box
                  sx={{
                    borderRadius: 2,
                    border: `1px solid ${tokens.border}`,
                    overflow: "hidden",
                  }}
                >
                  {defs.map((def, idx) => {
                    const current = keybindings[def.id];
                    const isCustom = current !== def.defaultBinding;
                    const isRecording = recordingId === def.id;
                    const isConflictTarget =
                      conflictState?.actionId === def.id || conflictState?.conflictWith === def.id;
                    const capTokens = formatBindingTokens(current, isMac);

                    return (
                      <Stack
                        key={def.id}
                        direction={{ xs: "column", sm: "row" }}
                        alignItems={{ xs: "flex-start", sm: "center" }}
                        justifyContent="space-between"
                        spacing={1}
                        sx={{
                          px: { xs: 1.5, sm: 2 },
                          py: 1.25,
                          borderTop: idx > 0 ? `1px solid ${tokens.border}` : "none",
                          bgcolor: isConflictTarget
                            ? alpha(theme.palette.warning.main, isDark ? 0.14 : 0.08)
                            : isRecording
                              ? alpha(tokens.primary, isDark ? 0.16 : 0.08)
                              : "transparent",
                        }}
                      >
                        <Box sx={{ minWidth: 0 }}>
                          <Stack direction="row" spacing={0.75} alignItems="center" sx={{ flexWrap: "wrap" }}>
                            <Typography variant="body2" fontWeight={600}>
                              {t(def.labelKey)}
                            </Typography>
                            {isCustom && (
                              <Chip
                                size="small"
                                label={t("shortcuts.customizedBadge", { defaultValue: "Custom" })}
                                sx={{
                                  height: 18,
                                  fontSize: "0.65rem",
                                  fontWeight: 600,
                                  bgcolor: alpha(tokens.primary, 0.14),
                                  color: tokens.primary,
                                }}
                              />
                            )}
                          </Stack>
                          <Typography variant="caption" color="text.secondary">
                            {t(def.descKey)}
                          </Typography>
                        </Box>

                        <Stack
                          direction="row"
                          spacing={0.75}
                          alignItems="center"
                          sx={{ flexShrink: 0, alignSelf: { xs: "flex-end", sm: "center" } }}
                        >
                          <Button
                            size="small"
                            variant={isRecording ? "contained" : "outlined"}
                            disableElevation
                            onClick={() => {
                              setConflictState(null);
                              setRecordingId(isRecording ? null : def.id);
                            }}
                            sx={{
                              minWidth: 112,
                              textTransform: "none",
                              borderColor: isConflictTarget ? theme.palette.warning.main : tokens.borderStrong,
                              py: 0.35,
                              px: 1.25,
                            }}
                          >
                            {isRecording ? (
                              <Typography variant="caption" fontWeight={600}>
                                {t("shortcuts.recordingPrompt", { defaultValue: "Press keys… (Esc)" })}
                              </Typography>
                            ) : (
                              <Stack direction="row" spacing={0.5} alignItems="center">
                                {capTokens.map((tok, i) => (
                                  <Box
                                    key={`${def.id}-${tok}-${i}`}
                                    component="kbd"
                                    sx={{
                                      px: 0.65,
                                      py: 0.15,
                                      borderRadius: "4px",
                                      fontFamily: '"JetBrains Mono", ui-monospace, SFMono-Regular, monospace',
                                      fontSize: "0.72rem",
                                      fontWeight: 600,
                                      bgcolor: isDark ? "rgba(255,255,255,0.08)" : "rgba(28,33,30,0.05)",
                                      border: `1px solid ${tokens.borderStrong}`,
                                      color: theme.palette.text.primary,
                                    }}
                                  >
                                    {tok}
                                  </Box>
                                ))}
                              </Stack>
                            )}
                          </Button>
                          <Tooltip title={t("shortcuts.resetOne", { defaultValue: "Reset to default" })}>
                            <span>
                              <IconButton
                                size="small"
                                disabled={!isCustom}
                                onClick={() => {
                                  resetActionKeybinding(def.id);
                                  setConflictState(null);
                                }}
                              >
                                <RestartAltRounded fontSize="small" />
                              </IconButton>
                            </span>
                          </Tooltip>
                        </Stack>
                      </Stack>
                    );
                  })}
                </Box>
              </Box>
            );
          })}
        </Stack>
      </Paper>
    </Box>
  );
};

export default KeybindingsSettingCard;
