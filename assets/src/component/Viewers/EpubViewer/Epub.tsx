import { useTheme } from "@mui/material";
import { Location, NavItem, Rendition } from "epubjs";
import { useEffect, useMemo, useRef } from "react";
import { IReactReaderProps, IReactReaderStyle, ReactReader, ReactReaderStyle } from "react-reader";

export type EpubThemePreset = "auto" | "paper" | "sepia" | "slate";
export type EpubFontFamily = "serif" | "sans";

export interface EpubProgressInfo {
  percent: number;
  chapterTitle?: string;
}

export interface ExtendedEpubProps extends IReactReaderProps {
  themePreset?: EpubThemePreset;
  fontSizePct?: number;
  fontFamily?: EpubFontFamily;
  onProgressChange?: (info: EpubProgressInfo) => void;
}

interface PaletteSpec {
  background: string;
  sidebarBg: string;
  color: string;
  muted: string;
  link: string;
  border: string;
}

const EPUB_PALETTES: Record<Exclude<EpubThemePreset, "auto">, PaletteSpec> = {
  paper: {
    background: "#FAF8F3",
    sidebarBg: "#F1EFE9",
    color: "#1C211E",
    muted: "#59635D",
    link: "#355848",
    border: "#E5E2D9",
  },
  sepia: {
    background: "#F4EFE4",
    sidebarBg: "#EAE2D2",
    color: "#2E261C",
    muted: "#6B5D4D",
    link: "#6E5438",
    border: "#DDD3C0",
  },
  slate: {
    background: "#141816",
    sidebarBg: "#1C221F",
    color: "#ECEFEA",
    muted: "#9CA8A1",
    link: "#7CB096",
    border: "#2A332E",
  },
};

const resolvePaletteKey = (preset: EpubThemePreset, muiMode: "light" | "dark"): Exclude<EpubThemePreset, "auto"> => {
  if (preset === "auto") {
    return muiMode === "dark" ? "slate" : "paper";
  }
  return preset;
};

const buildReaderStyles = (palette: PaletteSpec): IReactReaderStyle => ({
  ...ReactReaderStyle,
  arrow: {
    ...ReactReaderStyle.arrow,
    color: palette.muted,
  },
  arrowHover: {
    ...ReactReaderStyle.arrowHover,
    color: palette.link,
  },
  readerArea: {
    ...ReactReaderStyle.readerArea,
    backgroundColor: palette.background,
    transition: undefined,
  },
  titleArea: {
    ...ReactReaderStyle.titleArea,
    color: palette.muted,
    fontSize: "0.875rem",
  },
  tocArea: {
    ...ReactReaderStyle.tocArea,
    background: palette.sidebarBg,
    color: palette.color,
    borderRight: `1px solid ${palette.border}`,
  },
  tocAreaButton: {
    ...ReactReaderStyle.tocAreaButton,
    color: palette.color,
    borderBottom: `1px solid ${palette.border}`,
  },
  tocButtonExpanded: {
    ...ReactReaderStyle.tocButtonExpanded,
    background: palette.sidebarBg,
  },
  tocButtonBar: {
    ...ReactReaderStyle.tocButtonBar,
    background: palette.color,
  },
  tocButton: {
    ...ReactReaderStyle.tocButton,
    color: palette.color,
  },
});

const applyTypographyAndTheme = (
  rendition: Rendition,
  palette: PaletteSpec,
  fontSizePct: number,
  fontFamily: EpubFontFamily,
) => {
  const familyValue =
    fontFamily === "serif"
      ? '"Georgia", "Charter", "Noto Serif SC", "Songti SC", serif'
      : '"Inter", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif';

  rendition.themes.override("color", palette.color);
  rendition.themes.override("background", palette.background);
  rendition.themes.override("font-family", familyValue);
  rendition.themes.fontSize(`${fontSizePct}%`);
  rendition.themes.default({
    body: {
      "line-height": "1.78 !important",
      "padding-top": "12px !important",
      "padding-bottom": "16px !important",
    },
    a: {
      color: `${palette.link} !important`,
    },
  });
};

const flattenToc = (items: NavItem[], acc: NavItem[] = []): NavItem[] => {
  for (const item of items) {
    acc.push(item);
    if (item.subitems && item.subitems.length > 0) {
      flattenToc(item.subitems, acc);
    }
  }
  return acc;
};

const resolveChapterTitle = (toc: NavItem[], href?: string): string | undefined => {
  if (!href || toc.length === 0) {
    return undefined;
  }
  const cleanTarget = href.split("#")[0];
  const flat = flattenToc(toc);
  for (const item of flat) {
    const cleanHref = item.href.split("#")[0];
    if (cleanHref === cleanTarget || cleanTarget.endsWith(cleanHref) || cleanHref.endsWith(cleanTarget)) {
      return item.label?.trim() || undefined;
    }
  }
  return undefined;
};

const Epub = ({
  themePreset = "auto",
  fontSizePct = 100,
  fontFamily = "serif",
  onProgressChange,
  getRendition,
  tocChanged,
  ...rest
}: ExtendedEpubProps) => {
  const renditionRef = useRef<Rendition | undefined>(undefined);
  const tocRef = useRef<NavItem[]>([]);
  const progressCbRef = useRef(onProgressChange);
  progressCbRef.current = onProgressChange;

  const muiTheme = useTheme();
  const paletteKey = resolvePaletteKey(themePreset, muiTheme.palette.mode);
  const palette = EPUB_PALETTES[paletteKey];
  const readerStyles = useMemo(() => buildReaderStyles(palette), [palette]);

  useEffect(() => {
    if (renditionRef.current) {
      applyTypographyAndTheme(renditionRef.current, palette, fontSizePct, fontFamily);
    }
  }, [palette, fontSizePct, fontFamily]);

  return (
    <ReactReader
      {...rest}
      readerStyles={readerStyles}
      tocChanged={(toc) => {
        tocRef.current = toc;
        tocChanged?.(toc);
      }}
      getRendition={(_rendition) => {
        renditionRef.current = _rendition;
        applyTypographyAndTheme(_rendition, palette, fontSizePct, fontFamily);

        let unmounted = false;
        const book = _rendition.book;
        book.ready
          .then(() => {
            if (!unmounted && book.locations && book.locations.length() === 0) {
              return book.locations.generate(1600);
            }
          })
          .catch(() => {
            // Location index generation is best-effort.
          });

        _rendition.on("relocated", (location: Location) => {
          let ratio = 0;
          try {
            if (book.locations && book.locations.length() > 0 && location?.start?.cfi) {
              ratio = book.locations.percentageFromCfi(location.start.cfi) ?? 0;
            } else if (typeof location?.start?.percentage === "number") {
              ratio = location.start.percentage;
            } else if (typeof location?.start?.index === "number") {
              const spineLen = ((book.spine as any)?.items?.length as number) || 1;
              ratio = spineLen > 1 ? location.start.index / (spineLen - 1) : 0;
            }
          } catch {
            ratio = 0;
          }
          const percent = Math.max(0, Math.min(100, Math.round((ratio || 0) * 100)));
          const chapterTitle = resolveChapterTitle(tocRef.current, location?.start?.href);
          progressCbRef.current?.({ percent, chapterTitle });
        });

        getRendition?.(_rendition);
      }}
    />
  );
};

export default Epub;
