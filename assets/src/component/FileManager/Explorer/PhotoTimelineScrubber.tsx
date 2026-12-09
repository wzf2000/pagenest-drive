import { alpha, Box, Paper, Typography, useTheme } from "@mui/material";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { getFileInfo } from "../../../api/api.ts";
import { MediaTimelineMonthDTO, sendGetMediaTimeline } from "../../../api/extMedia.ts";
import { Layouts, setKeyboardSelected } from "../../../redux/fileManagerSlice.ts";
import { setImageViewer } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import SessionManager from "../../../session";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import CrUri, { Filesystem } from "../../../util/uri.ts";
import { FileManagerIndex } from "../FileManager.tsx";
import { buildPhotoTimelineBuckets, PhotoTimelineBucket, resolveScrubberIndexFromRatio } from "./photoTimeline.ts";

export interface PhotoTimelineScrubberProps {
  fmIndex: number;
  scrollContainerRef: React.RefObject<HTMLElement | null>;
}

const PhotoTimelineScrubber = ({ fmIndex, scrollContainerRef }: PhotoTimelineScrubberProps) => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);

  const layout = useAppSelector((state) => state.fileManager[fmIndex]?.layout);
  const files = useAppSelector((state) => state.fileManager[fmIndex]?.list?.files);
  const purePath = useAppSelector((state) => state.fileManager[fmIndex]?.pure_path);
  const searchParams = useAppSelector((state) => state.fileManager[fmIndex]?.search_params);

  const [serverMonths, setServerMonths] = useState<MediaTimelineMonthDTO[]>([]);
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);
  const [dragging, setDragging] = useState(false);
  const railRef = useRef<HTMLDivElement | null>(null);

  const isEligibleLayout = layout === Layouts.gallery || layout === Layouts.grid;
  const isLoggedIn = Boolean(SessionManager.currentLoginOrNull());

  const isMyFilesystem = useMemo(() => {
    if (!purePath) return false;
    try {
      return new CrUri(purePath).fs() === Filesystem.my;
    } catch {
      return false;
    }
  }, [purePath]);

  useEffect(() => {
    let cancelled = false;
    if (!isEligibleLayout || !isLoggedIn || !isMyFilesystem || searchParams || !purePath) {
      setServerMonths([]);
      return;
    }
    dispatch(sendGetMediaTimeline({ path: purePath, recursive: false }))
      .then((res) => {
        if (!cancelled) {
          setServerMonths(res?.months ?? []);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setServerMonths([]);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [dispatch, isEligibleLayout, isLoggedIn, isMyFilesystem, purePath, searchParams, files?.length]);

  const buckets = useMemo(() => {
    if (!isEligibleLayout) {
      return [];
    }
    return buildPhotoTimelineBuckets(files, serverMonths);
  }, [files, isEligibleLayout, serverMonths]);

  const totalImageCount = useMemo(
    () => buckets.reduce((acc, b) => acc + b.count, 0),
    [buckets],
  );

  const jumpToBucket = useCallback(
    (bucket: PhotoTimelineBucket) => {
      const root = scrollContainerRef.current;
      if (root && bucket.anchorPath) {
        const items = root.querySelectorAll<HTMLElement>("[data-file-path]");
        for (let i = 0; i < items.length; i++) {
          if (items[i].getAttribute("data-file-path") === bucket.anchorPath) {
            items[i].scrollIntoView({ behavior: "smooth", block: "start" });
            const matchedFile = files?.find((f) => f.path === bucket.anchorPath);
            if (matchedFile) {
              dispatch(setKeyboardSelected({ index: fmIndex, value: matchedFile }));
            }
            return;
          }
        }
      }

      if (!bucket.inLoadedView && bucket.anchorFileId) {
        void dispatch(getFileInfo({ id: bucket.anchorFileId })).then((file) => {
          dispatch(
            setImageViewer({
              open: true,
              index: -1,
              file,
              exts: [],
            }),
          );
        });
      }
    },
    [dispatch, files, fmIndex, scrollContainerRef],
  );

  const updateFromClientY = useCallback(
    (clientY: number, commitScroll: boolean) => {
      const el = railRef.current;
      if (!el || buckets.length === 0) {
        return;
      }
      const rect = el.getBoundingClientRect();
      if (rect.height <= 0) {
        return;
      }
      const ratio = (clientY - rect.top) / rect.height;
      const idx = resolveScrubberIndexFromRatio(ratio, buckets.length);
      setHoverIdx(idx);
      if (commitScroll) {
        jumpToBucket(buckets[idx]);
      }
    },
    [buckets, jumpToBucket],
  );

  useEffect(() => {
    if (!dragging) {
      return;
    }
    const onMove = (e: PointerEvent) => {
      updateFromClientY(e.clientY, true);
    };
    const onUp = () => {
      setDragging(false);
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onUp);
    return () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
    };
  }, [dragging, updateFromClientY]);

  if (!isEligibleLayout || fmIndex !== FileManagerIndex.main || buckets.length === 0 || totalImageCount < 2) {
    return null;
  }

  const activeBucket = hoverIdx !== null ? buckets[hoverIdx] : null;
  const activeTopPercent =
    hoverIdx !== null && buckets.length > 1 ? (hoverIdx / (buckets.length - 1)) * 100 : 0;

  let prevYear: number | null = null;

  return (
    <Box
      aria-label={t("mediaTimeline.ariaLabel", { defaultValue: "Photo timeline scrubber" })}
      sx={{
        position: "absolute",
        top: 16,
        bottom: 16,
        right: 10,
        zIndex: 12,
        display: "flex",
        alignItems: "center",
        pointerEvents: "none",
      }}
    >
      <Box
        ref={railRef}
        onPointerDown={(e) => {
          e.preventDefault();
          setDragging(true);
          updateFromClientY(e.clientY, true);
        }}
        onPointerMove={(e) => {
          if (!dragging) {
            updateFromClientY(e.clientY, false);
          }
        }}
        onPointerLeave={() => {
          if (!dragging) {
            setHoverIdx(null);
          }
        }}
        sx={{
          position: "relative",
          pointerEvents: "auto",
          display: "flex",
          flexDirection: "column",
          justifyContent: buckets.length <= 1 ? "center" : "space-between",
          alignItems: "flex-end",
          gap: buckets.length <= 8 ? 0.75 : 0.25,
          minHeight: Math.min(340, Math.max(84, buckets.length * 22)),
          maxHeight: "100%",
          py: 1,
          px: 0.75,
          borderRadius: 99,
          bgcolor: alpha(tokens.surface, 0.86),
          backdropFilter: "blur(8px)",
          border: `1px solid ${tokens.border}`,
          cursor: dragging ? "grabbing" : "pointer",
          userSelect: "none",
          touchAction: "none",
          transition: "background-color 150ms ease",
          "&:hover": {
            bgcolor: alpha(tokens.surface, 0.96),
          },
        }}
      >
        {activeBucket && (
          <Paper
            elevation={0}
            sx={{
              position: "absolute",
              right: "calc(100% + 10px)",
              top: `${Math.max(4, Math.min(92, activeTopPercent))}%`,
              transform: "translateY(-50%)",
              px: 1.25,
              py: 0.5,
              borderRadius: 99,
              border: `1px solid ${tokens.primary}`,
              bgcolor: tokens.surface,
              color: tokens.textPrimary,
              whiteSpace: "nowrap",
              pointerEvents: "none",
              display: "flex",
              alignItems: "center",
              gap: 0.75,
              fontVariantNumeric: "tabular-nums",
            }}
          >
            <Typography variant="caption" fontWeight={700} sx={{ color: tokens.primary }}>
              {activeBucket.ym}
            </Typography>
            <Typography variant="caption" color="text.secondary">
              {t("mediaTimeline.photosCount", {
                count: activeBucket.count,
                defaultValue: "{{count}} photos",
              })}
            </Typography>
          </Paper>
        )}

        {buckets.map((bucket, idx) => {
          const showYear = bucket.year !== prevYear;
          prevYear = bucket.year;
          const isActive = idx === hoverIdx;

          return (
            <Box
              key={bucket.ym}
              onClick={(e) => {
                e.stopPropagation();
                setHoverIdx(idx);
                jumpToBucket(bucket);
              }}
              sx={{
                display: "flex",
                alignItems: "center",
                gap: 0.5,
                px: 0.25,
                py: 0.125,
                borderRadius: 99,
              }}
            >
              {showYear && buckets.length <= 24 && (
                <Typography
                  variant="caption"
                  sx={{
                    fontSize: "0.625rem",
                    lineHeight: 1,
                    fontWeight: isActive ? 700 : 600,
                    fontVariantNumeric: "tabular-nums",
                    color: isActive ? tokens.primary : tokens.textSecondary,
                  }}
                >
                  {bucket.year}
                </Typography>
              )}
              <Box
                sx={{
                  width: isActive ? 14 : showYear ? 10 : 6,
                  height: isActive ? 6 : 4,
                  borderRadius: 99,
                  bgcolor: isActive
                    ? tokens.primary
                    : showYear
                      ? alpha(tokens.primary, 0.55)
                      : alpha(tokens.textSecondary, 0.35),
                  transition: "all 120ms ease",
                }}
              />
            </Box>
          );
        })}
      </Box>
    </Box>
  );
};

export default PhotoTimelineScrubber;
