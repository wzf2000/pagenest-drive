import { KeyboardOutlined, TuneRounded } from "@mui/icons-material";
import {
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Grid,
  IconButton,
  Stack,
  Typography,
  useTheme,
} from "@mui/material";
import React, { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router-dom";
import { useKeybindings } from "../../hooks/useKeybindings.ts";
import { useAppSelector } from "../../redux/hooks.ts";
import SessionManager from "../../session";
import { getPageNestTokens } from "../../theme/pagenestTheme.ts";
import {
  formatBindingTokens,
  isInputOrEditorTarget,
  isMacKeyPlatform,
  KEYBINDING_DEFINITIONS,
  type KeybindingCategory,
  matchesKeybinding,
} from "../../util/keybindings.ts";
import { hasActiveBlockingOverlay } from "../Uploader/clipboardPaste.ts";
import Dismiss from "../Icons/Dismiss.tsx";

const KeycapGroup: React.FC<{ binding: string; isMac: boolean }> = ({ binding, isMac }) => {
  const theme = useTheme();
  const isDark = theme.palette.mode === "dark";
  const tokens = formatBindingTokens(binding, isMac);

  return (
    <Stack direction="row" spacing={0.5} alignItems="center" flexShrink={0}>
      {tokens.map((tok, i) => (
        <Box
          key={`${tok}-${i}`}
          component="kbd"
          sx={{
            px: 0.75,
            py: 0.2,
            minWidth: 22,
            textAlign: "center",
            borderRadius: "5px",
            fontFamily: '"JetBrains Mono", ui-monospace, SFMono-Regular, monospace',
            fontSize: "0.72rem",
            fontWeight: 600,
            lineHeight: 1.4,
            color: theme.palette.text.primary,
            bgcolor: isDark ? "rgba(255,255,255,0.08)" : "rgba(28,33,30,0.05)",
            border: `1px solid ${theme.palette.divider}`,
            boxShadow: isDark
              ? "0 1px 0 rgba(0,0,0,0.45)"
              : "0 1px 0 rgba(28,33,30,0.08)",
          }}
        >
          {tok}
        </Box>
      ))}
    </Stack>
  );
};

const ShortcutsHelpDialog: React.FC = () => {
  const { t } = useTranslation("application");
  const navigate = useNavigate();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const keybindings = useKeybindings();
  const globalState = useAppSelector((s) => s.globalState);
  const fmMain = useAppSelector((s) => s.fileManager[0]);
  const isMac = useMemo(() => isMacKeyPlatform(), []);

  const [open, setOpen] = useState(false);

  useEffect(() => {
    const handleGlobalKeyDown = (e: KeyboardEvent) => {
      if (isInputOrEditorTarget(e.target) || isInputOrEditorTarget(document.activeElement)) {
        return;
      }

      if (matchesKeybinding(e, keybindings.shortcut_help, isMac)) {
        if (!open) {
          const blocked = hasActiveBlockingOverlay(
            { globalState, fileManagerMain: fmMain },
            { documentRef: document },
          );
          if (blocked) return;
        }
        e.preventDefault();
        setOpen((prev) => !prev);
        return;
      }

      if (!open && SessionManager.currentLoginOrNull() && matchesKeybinding(e, keybindings.open_knowledge, isMac)) {
        const blocked = hasActiveBlockingOverlay(
          { globalState, fileManagerMain: fmMain },
          { documentRef: document },
        );
        if (blocked) return;
        e.preventDefault();
        navigate("/knowledge");
      }
    };

    window.addEventListener("keydown", handleGlobalKeyDown);
    return () => window.removeEventListener("keydown", handleGlobalKeyDown);
  }, [fmMain, globalState, isMac, keybindings.open_knowledge, keybindings.shortcut_help, navigate, open]);

  const categories: Array<{ id: KeybindingCategory; titleKey: string; defaultTitle: string }> = [
    { id: "navigation", titleKey: "shortcuts.catNavigation", defaultTitle: "Navigation" },
    { id: "workspace", titleKey: "shortcuts.catWorkspace", defaultTitle: "Workspace" },
    { id: "files", titleKey: "shortcuts.catFiles", defaultTitle: "Files & Editing" },
  ];

  const leftCats = categories.filter((c) => c.id === "navigation" || c.id === "workspace");
  const rightCats = categories.filter((c) => c.id === "files");

  const renderCategory = (cat: (typeof categories)[number]) => {
    const defs = KEYBINDING_DEFINITIONS.filter((d) => d.category === cat.id);
    return (
      <Box key={cat.id} sx={{ mb: 2.25, "&:last-child": { mb: 0 } }}>
        <Typography
          variant="overline"
          sx={{
            color: tokens.primary,
            fontWeight: 700,
            letterSpacing: "0.08em",
            display: "block",
            mb: 1,
          }}
        >
          {t(cat.titleKey, { defaultValue: cat.defaultTitle })}
        </Typography>
        <Stack spacing={0.25}>
          {defs.map((def, idx) => (
            <Stack
              key={def.id}
              direction="row"
              alignItems="center"
              justifyContent="space-between"
              spacing={1.5}
              sx={{
                py: 0.9,
                px: 0.5,
                borderTop: idx > 0 ? `1px solid ${tokens.border}` : "none",
              }}
            >
              <Box sx={{ minWidth: 0 }}>
                <Typography variant="body2" fontWeight={500} noWrap>
                  {t(def.labelKey)}
                </Typography>
                <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
                  {t(def.descKey)}
                </Typography>
              </Box>
              <KeycapGroup binding={keybindings[def.id]} isMac={isMac} />
            </Stack>
          ))}
        </Stack>
      </Box>
    );
  };

  return (
    <Dialog
      open={open}
      onClose={() => setOpen(false)}
      maxWidth="md"
      fullWidth
      aria-labelledby="pagenest-shortcuts-help-title"
    >
      <DialogTitle
        id="pagenest-shortcuts-help-title"
        sx={{
          display: "flex",
          alignItems: "flex-start",
          justifyContent: "space-between",
          gap: 1.5,
          pb: 1.5,
          borderBottom: `1px solid ${tokens.border}`,
        }}
      >
        <Stack direction="row" spacing={1.25} alignItems="flex-start" sx={{ minWidth: 0 }}>
          <KeyboardOutlined fontSize="small" sx={{ color: tokens.primary, mt: 0.45, flexShrink: 0 }} />
          <Box sx={{ minWidth: 0 }}>
            <Typography variant="h6" fontWeight={600} sx={{ lineHeight: 1.25 }}>
              {t("shortcuts.modalTitle", { defaultValue: "Keyboard Shortcuts" })}
            </Typography>
            <Typography variant="caption" color="text.secondary" sx={{ display: "block", mt: 0.25, lineHeight: 1.45 }}>
              {t("shortcuts.modalSubtitle", {
                defaultValue: "Press ? anywhere outside inputs to open this reference.",
              })}
            </Typography>
          </Box>
        </Stack>
        <IconButton size="small" onClick={() => setOpen(false)} aria-label="close" sx={{ mt: -0.25, flexShrink: 0 }}>
          <Dismiss fontSize="small" />
        </IconButton>
      </DialogTitle>

      <DialogContent sx={{ pt: 2.5 }}>
        <Grid container spacing={3}>
          <Grid item xs={12} md={6}>
            {leftCats.map(renderCategory)}
          </Grid>
          <Grid item xs={12} md={6}>
            {rightCats.map(renderCategory)}
          </Grid>
        </Grid>
      </DialogContent>

      <DialogActions
        sx={{
          px: 3,
          py: 1.75,
          borderTop: `1px solid ${tokens.border}`,
          justifyContent: "space-between",
          flexWrap: "wrap",
          gap: 1,
        }}
      >
        <Typography variant="caption" color="text.secondary" sx={{ lineHeight: 1.5 }}>
          {t("shortcuts.fixedHint", {
            defaultValue: "Also: ↑ / ↓ navigate, Esc close, Alt+← / → seek audio.",
          })
            .split(/(Alt\+←\s*\/\s*→)/g)
            .map((part, idx) =>
              /^Alt\+/.test(part) ? (
                <Box key={idx} component="span" sx={{ whiteSpace: "nowrap" }}>
                  {part}
                </Box>
              ) : (
                <React.Fragment key={idx}>{part}</React.Fragment>
              ),
            )}
        </Typography>
        <Button
          size="small"
          variant="outlined"
          startIcon={<TuneRounded fontSize="small" />}
          onClick={() => {
            setOpen(false);
            navigate("/settings?tab=preference#keybindings");
          }}
          sx={{ textTransform: "none" }}
        >
          {t("shortcuts.customizeButton", { defaultValue: "Customize in Settings" })}
        </Button>
      </DialogActions>
    </Dialog>
  );
};

export default ShortcutsHelpDialog;
