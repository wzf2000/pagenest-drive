import { alpha, Box, Button, Chip, Fade, IconButton, Slide, Tooltip, Typography, useMediaQuery, useTheme } from "@mui/material";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { clearFileClipboard } from "../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../redux/hooks.ts";
import { pasteFromClipboard } from "../../redux/thunks/file.ts";
import { getPageNestTokens } from "../../theme/pagenestTheme.ts";
import CopyOutlined from "../Icons/CopyOutlined.tsx";
import CutOutlined from "../Icons/CutOutlined.tsx";
import Dismiss from "../Icons/Dismiss.tsx";
import { isWritablePasteDestination } from "./clipboardLogic.ts";
import { FileManagerIndex } from "./FileManager.tsx";
import { isMacPlatform } from "./Search/commandPaletteLogic.ts";
import useActionDisplayOpt from "./ContextMenu/useActionDisplayOpt.ts";
import { ContextMenuTypes } from "../../redux/fileManagerSlice.ts";

const FileClipboardPill = () => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const isCompact = useMediaQuery(theme.breakpoints.down("md"));

  const fileClipboard = useAppSelector((state) => state.globalState.fileClipboard);
  const selected = useAppSelector((state) => state.fileManager[FileManagerIndex.main]?.selected);
  const currentPath = useAppSelector(
    (state) => state.fileManager[FileManagerIndex.main]?.pure_path ?? state.fileManager[FileManagerIndex.main]?.path,
  );
  const parent = useAppSelector((state) => state.fileManager[FileManagerIndex.main]?.list?.parent);
  const emptyOpt = useActionDisplayOpt([], ContextMenuTypes.empty, parent, FileManagerIndex.main);

  const items = fileClipboard?.items ?? [];
  const mode = fileClipboard?.mode ?? null;
  const open = Boolean(mode && items.length > 0);
  const hasSelected = Boolean(selected && Object.keys(selected).length > 0);

  const isMac = useMemo(
    () =>
      typeof navigator !== "undefined" ? isMacPlatform(navigator.platform, navigator.userAgent) : false,
    [],
  );
  const pasteShortcut = isMac ? "⌘V" : "Ctrl+V";

  const destStatus = useMemo(
    () => isWritablePasteDestination(currentPath, parent, Boolean(emptyOpt.showCreateFile)),
    [currentPath, parent, emptyOpt.showCreateFile],
  );

  const isCut = mode === "cut";
  const accentColor = isCut ? tokens.warning : tokens.primary;

  const summaryText = useMemo(() => {
    if (items.length === 1) {
      return t(isCut ? "fileManager.clipboardCutSingle" : "fileManager.clipboardCopiedSingle", {
        name: items[0].name,
        defaultValue: isCut ? `Cut "${items[0].name}"` : `Copied "${items[0].name}"`,
      });
    }
    return t(isCut ? "fileManager.clipboardCutCount" : "fileManager.clipboardCopiedCount", {
      count: items.length,
      defaultValue: isCut ? `Cut ${items.length} items` : `Copied ${items.length} items`,
    });
  }, [items, isCut, t]);

  const pasteDisabledReason = destStatus.writable
    ? ""
    : t(
        destStatus.reason === "trash_restricted"
          ? "fileManager.clipboardPasteTrashBlocked"
          : "fileManager.clipboardPasteReadonlyBlocked",
        {
          defaultValue:
            destStatus.reason === "trash_restricted"
              ? "Cannot paste items into Trash"
              : "Cannot paste into a read-only folder",
        },
      );

  const bottomOffset = hasSelected ? (isMobile ? 76 : 80) : isMobile ? 16 : 22;

  return (
    <Box
      sx={{
        position: "absolute",
        right: isMobile ? 12 : 20,
        left: isMobile ? 12 : "auto",
        bottom: bottomOffset,
        display: "flex",
        justifyContent: isMobile ? "center" : "flex-end",
        pointerEvents: "none",
        zIndex: (muiTheme) => muiTheme.zIndex.appBar - 1,
        transition: "bottom 180ms ease",
      }}
    >
      <Slide direction="up" in={open} mountOnEnter unmountOnExit timeout={{ enter: 180, exit: 140 }}>
        <Box sx={{ pointerEvents: "auto", maxWidth: "100%" }}>
          <Fade in={open} timeout={{ enter: 180, exit: 120 }}>
            <Box
              role="status"
              aria-live="polite"
              data-testid="file-clipboard-pill"
              onClick={(e) => e.stopPropagation()}
              onContextMenu={(e) => e.stopPropagation()}
              sx={{
                display: "inline-flex",
                alignItems: "center",
                gap: 1,
                px: 1.25,
                py: 0.75,
                borderRadius: 999,
                maxWidth: isMobile ? "100%" : 440,
                bgcolor: alpha(tokens.surface, 0.94),
                backdropFilter: "blur(14px)",
                WebkitBackdropFilter: "blur(14px)",
                border: `1px ${isCut ? "dashed" : "solid"} ${alpha(accentColor, theme.palette.mode === "dark" ? 0.55 : 0.42)}`,
                boxShadow: theme.shadows[6],
              }}
            >
              <Box
                sx={{
                  width: 26,
                  height: 26,
                  borderRadius: "50%",
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "center",
                  flexShrink: 0,
                  bgcolor: alpha(accentColor, theme.palette.mode === "dark" ? 0.2 : 0.12),
                  color: accentColor,
                }}
              >
                {isCut ? <CutOutlined sx={{ fontSize: 15 }} /> : <CopyOutlined sx={{ fontSize: 15 }} />}
              </Box>

              <Tooltip title={items.map((f) => f.name).join(", ")}>
                <Typography
                  variant="caption"
                  sx={{
                    fontWeight: 600,
                    color: tokens.textPrimary,
                    minWidth: 0,
                    overflow: "hidden",
                    textOverflow: "ellipsis",
                    whiteSpace: "nowrap",
                    fontVariantNumeric: "tabular-nums",
                  }}
                >
                  {summaryText}
                </Typography>
              </Tooltip>

              <Tooltip title={pasteDisabledReason || `${t("fileManager.clipboardPaste", { defaultValue: "Paste" })} (${pasteShortcut})`}>
                <span>
                  <Button
                    size="small"
                    variant="contained"
                    disabled={!destStatus.writable}
                    onClick={() => dispatch(pasteFromClipboard(FileManagerIndex.main))}
                    sx={{
                      borderRadius: 999,
                      px: 1.25,
                      py: 0.35,
                      minHeight: 28,
                      minWidth: 0,
                      fontSize: "0.75rem",
                      fontWeight: 600,
                      textTransform: "none",
                      whiteSpace: "nowrap",
                      boxShadow: "none",
                      bgcolor: tokens.primary,
                      color: tokens.primaryContrast,
                      "&:hover": {
                        bgcolor: tokens.primaryDark,
                        boxShadow: "none",
                      },
                    }}
                  >
                    {t("fileManager.clipboardPaste", { defaultValue: "Paste" })}
                    {!isMobile && (
                      <Chip
                        label={pasteShortcut}
                        size="small"
                        sx={{
                          ml: 0.75,
                          height: 18,
                          fontSize: "0.66rem",
                          fontWeight: 600,
                          bgcolor: alpha(tokens.primaryContrast, 0.18),
                          color: "inherit",
                          "& .MuiChip-label": { px: 0.6 },
                        }}
                      />
                    )}
                  </Button>
                </span>
              </Tooltip>

              <Tooltip title={`${t("fileManager.clipboardClear", { defaultValue: "Clear" })} (Esc)`}>
                <IconButton
                  size="small"
                  aria-label={t("fileManager.clipboardClear", { defaultValue: "Clear" })}
                  onClick={() => dispatch(clearFileClipboard())}
                  sx={{
                    width: 26,
                    height: 26,
                    color: tokens.textSecondary,
                    "&:hover": {
                      color: tokens.textPrimary,
                      bgcolor: tokens.surfaceSubtle,
                    },
                  }}
                >
                  <Dismiss sx={{ fontSize: 15 }} />
                </IconButton>
              </Tooltip>
            </Box>
          </Fade>
        </Box>
      </Slide>
    </Box>
  );
};

export default FileClipboardPill;
