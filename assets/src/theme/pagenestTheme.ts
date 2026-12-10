import { alpha, createTheme, PaletteMode, Shadows, Theme, ThemeOptions } from "@mui/material/styles";
import { brandAccent, brandCanvasDark, brandCanvasLight } from "../brand.ts";

export interface PageNestPaletteTokens {
  canvas: string;
  surface: string;
  surfaceSubtle: string;
  primary: string;
  primaryLight: string;
  primaryDark: string;
  primaryContrast: string;
  secondary: string;
  secondaryLight: string;
  secondaryDark: string;
  sageHover: string;
  sageSelected: string;
  border: string;
  borderStrong: string;
  textPrimary: string;
  textSecondary: string;
  textDisabled: string;
  success: string;
  warning: string;
  error: string;
  info: string;
}

export const PAGENEST_LIGHT_TOKENS: PageNestPaletteTokens = {
  canvas: brandCanvasLight, // #F7F6F2 warm ivory paper
  surface: "#FFFFFF",
  surfaceSubtle: "#F1EFE9",
  primary: brandAccent, // #355848 forest green
  primaryLight: "#4B7562",
  primaryDark: "#254034",
  primaryContrast: "#FFFFFF",
  secondary: "#7A6348",
  secondaryLight: "#988063",
  secondaryDark: "#5A4732",
  sageHover: "#EAF0EC",
  sageSelected: "#DCE8E0",
  border: "#E5E2D9",
  borderStrong: "#D4CFC3",
  textPrimary: "#1C211E",
  textSecondary: "#59635D",
  textDisabled: "#8D9690",
  success: "#2E6B4E",
  warning: "#B3741A",
  error: "#B83B3B",
  info: "#34627A",
};

export const PAGENEST_DARK_TOKENS: PageNestPaletteTokens = {
  canvas: brandCanvasDark, // #141816 slate-pine canvas
  surface: "#1C221F",
  surfaceSubtle: "#232A26",
  primary: "#7CB096",
  primaryLight: "#9BC7B0",
  primaryDark: "#588B72",
  primaryContrast: "#101613",
  secondary: "#C4A77D",
  secondaryLight: "#D7BFA0",
  secondaryDark: "#9E825B",
  sageHover: "rgba(124, 176, 150, 0.10)",
  sageSelected: "rgba(124, 176, 150, 0.18)",
  border: "#2A332E",
  borderStrong: "#39453F",
  textPrimary: "#ECEFEA",
  textSecondary: "#9CA8A1",
  textDisabled: "#67736C",
  success: "#6CB88F",
  warning: "#E0A44B",
  error: "#E07070",
  info: "#73A9C6",
};

// Warm editorial neutral ramp so existing components referencing theme.palette.grey[*]
// harmonize with PageNest ivory (light) and slate-pine (dark) surfaces.
export const PAGENEST_GREY = {
  50: "#FAF9F6",
  100: "#F7F6F2",
  200: "#ECEAE3",
  300: "#DDDAD0",
  400: "#B8B4A8",
  500: "#8A8A82",
  600: "#5E6460",
  700: "#39423D",
  800: "#1C221F",
  900: "#141816",
  A100: "#F1EFE9",
  A200: "#DDDAD0",
  A400: "#78807B",
  A700: "#2A332E",
};

export const PAGENEST_FONT_FAMILY = [
  '"Inter"',
  '"Noto Sans SC"',
  '"PingFang SC"',
  '"Hiragino Sans GB"',
  "-apple-system",
  "BlinkMacSystemFont",
  '"Segoe UI"',
  '"Roboto"',
  "sans-serif",
].join(", ");

export const PAGENEST_MONO_FONT_FAMILY = [
  '"JetBrains Mono"',
  '"SF Mono"',
  '"Menlo"',
  '"Monaco"',
  '"Consolas"',
  "monospace",
].join(", ");

const buildEditorialShadows = (mode: PaletteMode): Shadows => {
  const hairline = mode === "light" ? "rgba(28, 33, 30, 0.06)" : "rgba(0, 0, 0, 0.36)";
  const soft = mode === "light" ? "rgba(28, 33, 30, 0.08)" : "rgba(0, 0, 0, 0.45)";
  const medium = mode === "light" ? "rgba(28, 33, 30, 0.12)" : "rgba(0, 0, 0, 0.56)";
  return [
    "none",
    `0 1px 2px 0 ${hairline}`,
    `0 2px 6px -1px ${soft}, 0 1px 2px -1px ${hairline}`,
    `0 4px 12px -2px ${soft}, 0 2px 4px -2px ${hairline}`,
    `0 8px 20px -4px ${medium}, 0 2px 6px -2px ${hairline}`,
    `0 10px 24px -4px ${medium}, 0 4px 8px -2px ${hairline}`,
    `0 12px 28px -6px ${medium}, 0 4px 10px -2px ${hairline}`,
    `0 14px 32px -6px ${medium}, 0 6px 12px -4px ${hairline}`,
    `0 16px 36px -8px ${medium}, 0 6px 14px -4px ${hairline}`,
    `0 18px 40px -8px ${medium}, 0 8px 16px -4px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 20px 44px -10px ${medium}, 0 8px 18px -6px ${hairline}`,
    `0 24px 48px -12px ${medium}, 0 10px 20px -6px ${hairline}`,
  ];
};

export const getPageNestTokens = (mode: PaletteMode): PageNestPaletteTokens =>
  mode === "dark" ? PAGENEST_DARK_TOKENS : PAGENEST_LIGHT_TOKENS;

export const buildPageNestThemeOptions = (
  themeConfig: ThemeOptions = {},
  extraComponents?: ThemeOptions["components"],
): ThemeOptions => {
  const mode: PaletteMode = themeConfig.palette?.mode === "dark" ? "dark" : "light";
  const tokens = getPageNestTokens(mode);
  const customPalette = themeConfig.palette ?? {};
  const customPrimary = customPalette.primary;
  const customSecondary = customPalette.secondary;

  const hoverBg =
    customPrimary && typeof customPrimary === "object" && "main" in customPrimary && customPrimary.main
      ? mode === "light"
        ? customPrimary.main.toLowerCase() === tokens.primary.toLowerCase()
          ? tokens.sageHover
          : alpha(customPrimary.main, 0.08)
        : alpha(customPrimary.main, 0.12)
      : tokens.sageHover;

  const selectedBg =
    customPrimary && typeof customPrimary === "object" && "main" in customPrimary && customPrimary.main
      ? mode === "light"
        ? customPrimary.main.toLowerCase() === tokens.primary.toLowerCase()
          ? tokens.sageSelected
          : alpha(customPrimary.main, 0.14)
        : alpha(customPrimary.main, 0.2)
      : tokens.sageSelected;

  return {
    ...themeConfig,
    palette: {
      mode,
      primary: {
        main: tokens.primary,
        light: tokens.primaryLight,
        dark: tokens.primaryDark,
        contrastText: tokens.primaryContrast,
      },
      secondary: {
        main: tokens.secondary,
        light: tokens.secondaryLight,
        dark: tokens.secondaryDark,
      },
      success: { main: tokens.success },
      warning: { main: tokens.warning },
      error: { main: tokens.error },
      info: { main: tokens.info },
      ...customPalette,
      ...(customPrimary ? { primary: customPrimary } : {}),
      ...(customSecondary ? { secondary: customSecondary } : {}),
      background: {
        default: tokens.canvas,
        paper: tokens.surface,
        ...customPalette.background,
      },
      text: {
        primary: tokens.textPrimary,
        secondary: tokens.textSecondary,
        disabled: tokens.textDisabled,
        ...customPalette.text,
      },
      grey: {
        ...PAGENEST_GREY,
        ...customPalette.grey,
      },
      divider: customPalette.divider ?? tokens.border,
      action: {
        hover: hoverBg,
        selected: selectedBg,
        focus: selectedBg,
        disabledBackground: mode === "light" ? "rgba(28, 33, 30, 0.06)" : "rgba(236, 239, 234, 0.08)",
        ...customPalette.action,
      },
    },
    shape: {
      borderRadius: 8,
      ...themeConfig.shape,
    },
    shadows: themeConfig.shadows ?? buildEditorialShadows(mode),
    typography: {
      fontFamily: PAGENEST_FONT_FAMILY,
      h4: {
        fontWeight: 600,
        letterSpacing: "-0.02em",
      },
      h5: {
        fontWeight: 600,
        letterSpacing: "-0.015em",
      },
      h6: {
        fontWeight: 600,
        letterSpacing: "-0.01em",
      },
      subtitle1: {
        fontWeight: 500,
      },
      subtitle2: {
        fontWeight: 600,
      },
      body1: {
        lineHeight: 1.55,
      },
      body2: {
        lineHeight: 1.5,
      },
      button: {
        fontWeight: 500,
        textTransform: "none",
      },
      caption: {
        fontVariantNumeric: "tabular-nums",
      },
      ...themeConfig.typography,
    },
    components: {
      MuiCssBaseline: {
        styleOverrides: {
          ":root": {
            colorScheme: mode,
          },
          body: {
            colorScheme: mode,
            overscrollBehavior: "none",
            backgroundColor: tokens.canvas,
            color: tokens.textPrimary,
            WebkitFontSmoothing: "antialiased",
            MozOsxFontSmoothing: "grayscale",
            fontFeatureSettings: '"cv02", "cv03", "cv04", "cv11"',
          },
          "code, pre, kbd, samp": {
            fontFamily: PAGENEST_MONO_FONT_FAMILY,
          },
        },
      },
      MuiPaper: {
        styleOverrides: {
          root: {
            backgroundImage: "none",
          },
        },
      },
      MuiCard: {
        defaultProps: {
          elevation: 0,
        },
        styleOverrides: {
          root: {
            borderRadius: 10,
            border: `1px solid ${tokens.border}`,
            boxShadow: "none",
            backgroundImage: "none",
          },
        },
      },
      MuiDivider: {
        styleOverrides: {
          root: {
            borderColor: tokens.border,
          },
        },
      },
      MuiTooltip: {
        defaultProps: {
          enterDelay: 500,
        },
        styleOverrides: {
          tooltip: {
            borderRadius: 6,
            fontSize: "0.75rem",
            backgroundColor: mode === "light" ? "#1C211E" : "#2D3631",
            color: "#F7F6F2",
          },
        },
      },
      MuiToggleButton: {
        styleOverrides: {
          root: {
            textTransform: "none",
            borderColor: tokens.border,
            color: tokens.textSecondary,
            "&:hover": {
              color: tokens.textPrimary,
              backgroundColor: alpha(tokens.textPrimary, mode === "light" ? 0.04 : 0.06),
            },
            "&.Mui-selected": {
              color: mode === "light" ? tokens.primaryDark : tokens.textPrimary,
              backgroundColor: alpha(tokens.primary, mode === "light" ? 0.12 : 0.24),
              borderColor: alpha(tokens.primary, mode === "light" ? 0.35 : 0.5),
              fontWeight: 600,
              "&:hover": {
                backgroundColor: alpha(tokens.primary, mode === "light" ? 0.18 : 0.3),
              },
            },
          },
        },
      },
      MuiButton: {
        styleOverrides: {
          root: {
            textTransform: "none",
            borderRadius: 8,
            fontWeight: 500,
          },
          outlined: {
            borderColor: tokens.borderStrong,
          },
        },
        defaultProps: {
          disableElevation: true,
        },
      },
      MuiIconButton: {
        styleOverrides: {
          root: {
            borderRadius: 8,
          },
        },
      },
      MuiListItemButton: {
        styleOverrides: {
          root: {
            borderRadius: 8,
          },
        },
      },
      MuiTab: {
        styleOverrides: {
          root: {
            textTransform: "none",
            fontWeight: 500,
          },
        },
      },
      MuiChip: {
        styleOverrides: {
          root: {
            borderRadius: 6,
            fontWeight: 500,
          },
        },
      },
      MuiSkeleton: {
        defaultProps: {
          animation: "wave",
        },
      },
      MuiSwitch: {
        styleOverrides: {
          thumb: {
            boxShadow:
              mode === "light"
                ? "0 1px 2px rgba(28, 33, 30, 0.30), 0 0 0 1px rgba(28, 33, 30, 0.16)"
                : "0 1px 2px rgba(0, 0, 0, 0.50)",
          },
          switchBase: {
            "&:not(.Mui-checked) + .MuiSwitch-track": {
              backgroundColor: mode === "light" ? "rgba(28, 33, 30, 0.30)" : "rgba(236, 239, 234, 0.28)",
              opacity: 1,
            },
          },
        },
      },
      MuiMenu: {
        styleOverrides: {
          paper: {
            borderRadius: 10,
            border: `1px solid ${tokens.border}`,
            backgroundImage: "none",
          },
          list: {
            padding: "4px 0",
          },
        },
        defaultProps: {
          slotProps: {
            paper: {
              elevation: 3,
            },
          },
        },
      },
      MuiPopover: {
        styleOverrides: {
          paper: {
            borderRadius: 10,
            border: `1px solid ${tokens.border}`,
            backgroundImage: "none",
          },
        },
      },
      MuiDialog: {
        styleOverrides: {
          paper: {
            borderRadius: 12,
            border: `1px solid ${tokens.border}`,
            backgroundImage: "none",
          },
        },
      },
      MuiDialogContent: {
        styleOverrides: {
          root: {
            paddingTop: 0,
          },
        },
      },
      MuiMenuItem: {
        styleOverrides: {
          root: {
            borderRadius: 6,
            margin: "1px 4px",
            paddingLeft: "10px",
            paddingRight: "10px",
          },
        },
      },
      MuiTableCell: {
        styleOverrides: {
          root: {
            borderBottomColor: tokens.border,
            fontVariantNumeric: "tabular-nums",
          },
          head: {
            fontWeight: 600,
            color: tokens.textSecondary,
            backgroundColor: tokens.surfaceSubtle,
          },
        },
      },
      MuiOutlinedInput: {
        styleOverrides: {
          root: {
            borderRadius: 8,
            "& .MuiOutlinedInput-notchedOutline": {
              borderColor: tokens.borderStrong,
            },
            "&:hover .MuiOutlinedInput-notchedOutline": {
              borderColor: tokens.textSecondary,
            },
          },
        },
      },
      MuiFilledInput: {
        styleOverrides: {
          root: {
            "&::before, &::after": {
              borderBottom: "none",
            },
            "&:hover:not(.Mui-disabled, .Mui-error):before": {
              borderBottom: "none",
            },
            borderRadius: 8,
          },
        },
      },
      ...themeConfig.components,
      ...extraComponents,
    },
  };
};

export const createPageNestTheme = (
  themeConfig: ThemeOptions = {},
  extraComponents?: ThemeOptions["components"],
): Theme => createTheme(buildPageNestThemeOptions(themeConfig, extraComponents));
