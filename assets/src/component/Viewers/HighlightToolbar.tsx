import { alpha, Box, Button, Paper, Portal, Stack, Tooltip, useTheme } from "@mui/material";
import React, { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { getPageNestTokens } from "../../theme/pagenestTheme.ts";
import {
  clampFloatingToolbarPosition,
  HIGHLIGHT_COLORS,
  HIGHLIGHT_PALETTE,
  type HighlightColor,
  type RectLike,
} from "./highlightLogic.ts";

export interface HighlightToolbarProps {
  open: boolean;
  selectionRect: RectLike | null;
  busy?: boolean;
  onHighlight: (color: HighlightColor) => void;
  onHighlightWithNote: (color: HighlightColor) => void;
  onCopyQuote: () => void;
  onDismiss?: () => void;
}

const HighlightToolbar: React.FC<HighlightToolbarProps> = ({
  open,
  selectionRect,
  busy = false,
  onHighlight,
  onHighlightWithNote,
  onCopyQuote,
}) => {
  const { t } = useTranslation();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);

  const pos = useMemo(() => {
    if (!open || !selectionRect || typeof window === "undefined") {
      return null;
    }
    return clampFloatingToolbarPosition(selectionRect, window.innerWidth, window.innerHeight, 300, 42, 10);
  }, [open, selectionRect]);

  if (!pos) {
    return null;
  }

  return (
    <Portal>
      <Paper
        elevation={6}
        data-pagenest-highlight-toolbar="true"
        onMouseDown={(e) => {
          // Preserve active text selection inside the document while clicking toolbar buttons.
          e.preventDefault();
          e.stopPropagation();
        }}
        sx={{
          position: "fixed",
          top: pos.top,
          left: pos.left,
          zIndex: (th) => th.zIndex.modal + 25,
          px: 1,
          py: 0.5,
          borderRadius: 999,
          border: `1px solid ${tokens.border}`,
          bgcolor: theme.palette.mode === "dark" ? alpha("#1C221F", 0.96) : alpha("#FFFFFF", 0.97),
          backdropFilter: "blur(8px)",
          boxShadow: theme.palette.mode === "dark" ? "0 8px 24px rgba(0,0,0,0.45)" : "0 8px 24px rgba(28,33,30,0.14)",
        }}
      >
        <Stack direction="row" spacing={0.75} alignItems="center">
          <Stack direction="row" spacing={0.5} alignItems="center" sx={{ px: 0.25 }}>
            {HIGHLIGHT_COLORS.map((color) => {
              const label = t(`application:highlight.color_${color}`, { defaultValue: color });
              return (
                <Tooltip key={color} title={`${t("application:highlight.quickHighlight", { defaultValue: "Highlight" })} (${label})`}>
                  <Box
                    component="button"
                    type="button"
                    aria-label={label}
                    disabled={busy}
                    data-pagenest-hl-color={color}
                    onClick={() => onHighlight(color)}
                    sx={{
                      width: 20,
                      height: 20,
                      p: 0,
                      borderRadius: "50%",
                      border: `1.5px solid ${theme.palette.mode === "dark" ? "rgba(255,255,255,0.22)" : "rgba(28,33,30,0.14)"}`,
                      bgcolor: HIGHLIGHT_PALETTE[color].accent,
                      cursor: busy ? "wait" : "pointer",
                      transition: "transform 120ms ease",
                      "&:hover": {
                        transform: "scale(1.16)",
                      },
                    }}
                  />
                </Tooltip>
              );
            })}
          </Stack>
          <Box sx={{ width: "1px", height: 18, bgcolor: tokens.border, flexShrink: 0 }} />
          <Button
            size="small"
            variant="text"
            disabled={busy}
            onClick={() => onHighlightWithNote("amber")}
            sx={{
              minWidth: 0,
              px: 0.85,
              py: 0.25,
              fontSize: "0.75rem",
              fontWeight: 500,
              textTransform: "none",
              color: theme.palette.text.primary,
              borderRadius: 999,
              whiteSpace: "nowrap",
            }}
          >
            {t("application:highlight.addNote", { defaultValue: "Note" })}
          </Button>
          <Box sx={{ width: "1px", height: 18, bgcolor: tokens.border, flexShrink: 0 }} />
          <Button
            size="small"
            variant="text"
            disabled={busy}
            onClick={onCopyQuote}
            sx={{
              minWidth: 0,
              px: 0.85,
              py: 0.25,
              fontSize: "0.75rem",
              fontWeight: 500,
              textTransform: "none",
              color: theme.palette.text.primary,
              borderRadius: 999,
              whiteSpace: "nowrap",
            }}
          >
            {t("application:highlight.copyQuote", { defaultValue: "Copy" })}
          </Button>
        </Stack>
      </Paper>
    </Portal>
  );
};

export default HighlightToolbar;
