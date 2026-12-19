import {
  Box,
  Button,
  Chip,
  IconButton,
  ListItemIcon,
  ListItemText,
  Menu,
  Stack,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import Artplayer from "artplayer";
import dayjs from "dayjs";
import i18next from "i18next";
import React, { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { getFileEntityUrl } from "../../../api/api.ts";
import { FileResponse } from "../../../api/explorer.ts";
import { closeVideoViewer } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { findSubtitleTrackOptions } from "../../../redux/thunks/viewer.ts";
import SessionManager, { UserSettings } from "../../../session";
import { fileExtension, getFileLinkedUri } from "../../../util";
import CrUri from "../../../util/uri.ts";
import { DenseDivider, SquareMenuItem } from "../../FileManager/ContextMenu/ContextMenu.tsx";
import Checkmark from "../../Icons/Checkmark.tsx";
import Subtitles from "../../Icons/Subtitles.tsx";
import TextEditStyle from "../../Icons/TextEditStyle.tsx";
import ViewerDialog, { ViewerLoading } from "../ViewerDialog.tsx";
import { readReadingProgress, writeReadingProgress, type ReadingProgressRecord } from "../readingProgress.ts";
import {
  ensureReadingSyncOnlineListener,
  hydrateReadingProgress,
  scheduleReadingProgressSync,
} from "../readingSync.ts";
import {
  convertSubtitleToVtt,
  pickPreferredSubtitle,
  type SubtitleTrackOption,
} from "./subtitles.ts";
import { formatPlaybackTimestamp, resolveVideoResumeSeconds } from "./videoResume.ts";
import { consumePendingVideoSeek, registerActiveVideoPlayer, VIDEO_SEEK_EVENT } from "./videoPlaybackBridge.ts";
import SubtitleStyleDialog from "./SubtitleStyleDialog.tsx";

const Player = lazy(() => import("./Artplayer.tsx"));

export const CrMaskedPrefix = "https://cloudreve_masked/";

export interface SubtitleStyle {
  fontSize?: number;
  fontColor?: string;
}

const srcRefreshMargin = 5 * 1000;
const VideoViewer = () => {
  const { t } = useTranslation();
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const viewerState = useAppSelector((state) => state.globalState.videoViewer);

  const [art, setArt] = useState<Artplayer | null>(null);
  const [anchorEl, setAnchorEl] = useState<null | HTMLElement>(null);
  const currentExpire = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const [subtitles, setSubtitles] = useState<SubtitleTrackOption[]>([]);
  const [subtitleSelected, setSubtitleSelected] = useState<FileResponse | null>(null);
  const [subtitleStyleOpen, setSubtitleStyleOpen] = useState(false);
  const [resumeBanner, setResumeBanner] = useState<{ seconds: number; timeLabel: string } | null>(null);
  const currentUrl = useRef<string | null>(null);
  const subtitleBlobUrlRef = useRef<string | null>(null);
  const hydratedProgressRef = useRef<ReadingProgressRecord | null>(null);
  const initialResumeAppliedRef = useRef<string | null>(null);
  const lastSyncAtRef = useRef<number>(0);

  useEffect(() => {
    ensureReadingSyncOnlineListener();
  }, []);

  const revokeSubtitleBlob = useCallback(() => {
    if (subtitleBlobUrlRef.current) {
      URL.revokeObjectURL(subtitleBlobUrlRef.current);
      subtitleBlobUrlRef.current = null;
    }
  }, []);

  const subtitleStyle = useMemo(() => {
    return SessionManager.getWithFallback(UserSettings.SubtitleStyle) as SubtitleStyle;
  }, []);

  const switchSubtitle = useCallback(
    async (track?: SubtitleTrackOption) => {
      if (!art) {
        return;
      }

      setAnchorEl(null);

      if (!track) {
        revokeSubtitleBlob();
        setSubtitleSelected(null);
        art.subtitle.show = false;
        return;
      }

      setSubtitleSelected(track.file);
      try {
        const subtitleUrl = await dispatch(
          getFileEntityUrl({
            uris: [getFileLinkedUri(track.file)],
          }),
        );
        const signedUrl = subtitleUrl.urls[0].url;

        try {
          const controller = new AbortController();
          const timer = window.setTimeout(() => controller.abort(), 12000);
          const resp = await fetch(signedUrl, { signal: controller.signal });
          window.clearTimeout(timer);
          if (!resp.ok) {
            throw new Error(`HTTP ${resp.status}`);
          }
          const rawText = await resp.text();
          const vttText = convertSubtitleToVtt(rawText, track.ext);
          revokeSubtitleBlob();
          const blob = new Blob([vttText], { type: "text/vtt;charset=utf-8" });
          const blobUrl = URL.createObjectURL(blob);
          subtitleBlobUrlRef.current = blobUrl;
          await art.subtitle.switch(blobUrl, {
            type: "vtt",
            name: track.label,
          });
          art.subtitle.show = true;
        } catch {
          // Graceful fallback if external object-storage bucket lacks CORS headers for fetch.
          revokeSubtitleBlob();
          await art.subtitle.switch(signedUrl, {
            type: track.ext === "ssa" ? "ass" : track.ext,
            name: track.label,
          });
          art.subtitle.show = true;
        }
      } catch (e) {
        console.error(e);
        return;
      }
    },
    [art, dispatch, revokeSubtitleBlob],
  );

  const loadSubtitles = useCallback(() => {
    if (!viewerState?.file) {
      return;
    }

    const tracks = dispatch(findSubtitleTrackOptions());
    setSubtitles(tracks);
    const preferred = pickPreferredSubtitle(tracks, i18next.language);
    if (preferred) {
      void switchSubtitle(preferred);
    }
  }, [viewerState?.file, dispatch, switchSubtitle]);

  // refresh video src before entity url expires
  const refreshSrc = useCallback(() => {
    if (!viewerState || !viewerState.file || !art) {
      return;
    }

    const firstLoad = !currentExpire.current;
    const isM3u8 = fileExtension(viewerState.file.name) === "m3u8";
    if (isM3u8) {
      // For m3u8, use masked url
      const crFileUrl = new CrUri(getFileLinkedUri(viewerState.file));
      const maskedUrl = `${CrMaskedPrefix}${crFileUrl.path()}`;
      art.switchUrl(maskedUrl);
      loadSubtitles();
      return;
    }

    dispatch(
      getFileEntityUrl({
        uris: [getFileLinkedUri(viewerState.file)],
        entity: viewerState.version,
      }),
    )
      .then((res) => {
        const current = art.currentTime;
        currentUrl.current = res.urls[0].url;

        let timeOut = dayjs(res.expires).diff(dayjs(), "millisecond") - srcRefreshMargin;
        if (timeOut < 0) {
          timeOut = 2000;
        }
        currentExpire.current = setTimeout(refreshSrc, timeOut);

        art.switchUrl(res.urls[0].url).then(() => {
          if (current > 0) {
            art.currentTime = current;
          }
        });

        if (firstLoad) {
          loadSubtitles();
        }
      })
      .catch((e) => {
        console.error(e);
        onClose();
      });
  }, [viewerState?.file, art, loadSubtitles]);

  const chapters = useMemo(() => {
    if (!viewerState || !viewerState.file?.metadata) {
      return undefined;
    }

    const chapterMap: {
      [key: string]: {
        start: number;
        end: number;
        title: string;
      };
    } = {};

    Object.keys(viewerState.file.metadata).map((k) => {
      if (k.startsWith("stream:chapter_")) {
        const id = k.split("_")[1];
        // type = remove prefix
        const type = k.replace(`stream:chapter_${id}_`, "");
        if (!chapterMap[id]) {
          chapterMap[id] = {
            start: 0,
            end: 0,
            title: "",
          };
        }
        switch (type) {
          case "start_time":
            chapterMap[id].start = parseFloat(viewerState.file?.metadata?.[k] ?? "0");
            break;
          case "end_time":
            chapterMap[id].end = parseFloat(viewerState.file?.metadata?.[k] ?? "0");
            break;
          case "name":
            chapterMap[id].title = viewerState.file?.metadata?.[k] ?? "";
            break;
        }
      }
    });

    return Object.values(chapterMap).map((c) => ({
      start: c.start,
      end: c.end,
      title: c.title,
    }));
  }, [viewerState]);

  const currentFileKey = viewerState?.file ? `${viewerState.file.id}:${viewerState.version ?? ""}` : "";

  const persistVideoProgress = useCallback(
    (immediate = false, ended = false) => {
      const file = viewerState?.file;
      if (!file?.id || !art) {
        return;
      }
      const dur = Number.isFinite(art.duration) && art.duration > 0 ? art.duration : 0;
      const pos = ended && dur > 0 ? dur : Math.max(0, Number(art.currentTime) || 0);
      if (!ended && pos < 1 && dur <= 0) {
        return;
      }
      const percent = ended ? 100 : dur > 0 ? Math.min(100, Math.round((pos / dur) * 100)) : 0;
      const rec = writeReadingProgress(SessionManager, file.id, {
        kind: "video",
        percent,
        positionSec: pos,
        durationSec: dur > 0 ? dur : undefined,
      });
      if (rec) {
        scheduleReadingProgressSync(file, rec, immediate ? 150 : 2500);
      }
    },
    [art, viewerState?.file],
  );

  const tryApplyInitialResume = useCallback(() => {
    if (!art || !viewerState?.open || !viewerState?.file || !currentFileKey) {
      return;
    }
    if (initialResumeAppliedRef.current === currentFileKey) {
      return;
    }
    const readyState = art.video?.readyState ?? 0;
    const liveDuration = Number.isFinite(art.duration) && art.duration > 0 ? art.duration : 0;
    if (readyState < 1 && liveDuration <= 0) {
      return;
    }

    const record = hydratedProgressRef.current;
    initialResumeAppliedRef.current = currentFileKey;
    const pendingSeek = consumePendingVideoSeek(viewerState.file.id);
    if (pendingSeek !== null && pendingSeek >= 0) {
      art.currentTime = pendingSeek;
      setResumeBanner(null);
      art.notice.show = formatPlaybackTimestamp(pendingSeek);
      return;
    }
    const resolution = resolveVideoResumeSeconds(record, liveDuration);
    if (resolution.resumeSec >= 2) {
      art.currentTime = resolution.resumeSec;
      const timeLabel = formatPlaybackTimestamp(resolution.resumeSec);
      setResumeBanner({ seconds: resolution.resumeSec, timeLabel });
      art.notice.show = t("application:fileManager.videoResumedAt", {
        time: timeLabel,
        defaultValue: "Resumed from {{time}}",
      });
    } else if (resolution.restartedFromEnd) {
      art.currentTime = 0;
      setResumeBanner(null);
      art.notice.show = t("application:fileManager.videoRestartedFromStart", {
        defaultValue: "Previously finished — starting from the beginning",
      });
    }
  }, [art, currentFileKey, t, viewerState?.file, viewerState?.open]);

  useEffect(() => {
    if (!resumeBanner) {
      return;
    }
    const timer = window.setTimeout(() => {
      setResumeBanner(null);
    }, 9000);
    return () => window.clearTimeout(timer);
  }, [resumeBanner]);

  useEffect(() => {
    if (!viewerState?.open || !viewerState?.file) {
      hydratedProgressRef.current = null;
      return;
    }
    let cancelled = false;
    const local = readReadingProgress(SessionManager, viewerState.file.id);
    hydratedProgressRef.current = local;
    void hydrateReadingProgress(viewerState.file, "video")
      .then((merged) => {
        if (!cancelled) {
          hydratedProgressRef.current = merged ?? local;
          tryApplyInitialResume();
        }
      })
      .catch(() => {
        if (!cancelled) {
          tryApplyInitialResume();
        }
      });
    return () => {
      cancelled = true;
    };
  }, [viewerState?.open, viewerState?.file?.id, viewerState?.version, tryApplyInitialResume]);

  useEffect(() => {
    if (!art) {
      return;
    }
    const onReady = () => {
      art.autoHeight();
      art.autoSize();
      tryApplyInitialResume();
    };
    const onLoadedMeta = () => {
      tryApplyInitialResume();
    };
    const onTimeUpdate = () => {
      const now = Date.now();
      if (now - lastSyncAtRef.current < 4000) {
        return;
      }
      lastSyncAtRef.current = now;
      persistVideoProgress(false, false);
    };
    const onPauseOrSeek = () => {
      lastSyncAtRef.current = Date.now();
      persistVideoProgress(true, false);
    };
    const onEnded = () => {
      lastSyncAtRef.current = Date.now();
      persistVideoProgress(true, true);
    };
    const onLeavePiP = () => {
      art.pause();
    };

    art.on("ready", onReady);
    art.on("video:loadedmetadata", onLoadedMeta);
    art.on("video:canplay", onLoadedMeta);
    art.on("video:timeupdate", onTimeUpdate);
    art.on("pause", onPauseOrSeek);
    art.on("seek", onPauseOrSeek);
    art.on("video:ended", onEnded);

    const fileId = viewerState?.file?.id;
    const unregisterBridge = fileId
      ? registerActiveVideoPlayer(fileId, () => Number(art.currentTime) || 0)
      : undefined;
    const onExternalSeek = (evt: Event) => {
      const detail = (evt as CustomEvent<{ fileId: string; seconds: number }>).detail;
      if (!detail || !fileId || detail.fileId !== fileId) return;
      art.currentTime = Math.max(0, detail.seconds);
      art.notice.show = formatPlaybackTimestamp(detail.seconds);
      consumePendingVideoSeek(fileId);
    };
    window.addEventListener(VIDEO_SEEK_EVENT, onExternalSeek);

    const videoEl = art.query(".art-video") as HTMLVideoElement | null;
    videoEl?.addEventListener("leavepictureinpicture", onLeavePiP, false);
    refreshSrc();

    return () => {
      persistVideoProgress(true, false);
      unregisterBridge?.();
      window.removeEventListener(VIDEO_SEEK_EVENT, onExternalSeek);
      art.off("ready", onReady);
      art.off("video:loadedmetadata", onLoadedMeta);
      art.off("video:canplay", onLoadedMeta);
      art.off("video:timeupdate", onTimeUpdate);
      art.off("pause", onPauseOrSeek);
      art.off("seek", onPauseOrSeek);
      art.off("video:ended", onEnded);
      videoEl?.removeEventListener("leavepictureinpicture", onLeavePiP, false);
    };
  }, [art, persistVideoProgress, refreshSrc, tryApplyInitialResume]);

  useEffect(() => {
    if (!viewerState || !viewerState.open) {
      if (currentExpire.current) {
        clearTimeout(currentExpire.current);
        currentExpire.current = undefined;
      }
      revokeSubtitleBlob();
      initialResumeAppliedRef.current = null;
      setResumeBanner(null);
      return;
    }

    setArt(null);
    setSubtitles([]);
    setSubtitleSelected(null);
    setResumeBanner(null);
    initialResumeAppliedRef.current = null;
    lastSyncAtRef.current = 0;
  }, [viewerState?.open, viewerState?.file?.id, revokeSubtitleBlob]);

  const onClose = useCallback(() => {
    persistVideoProgress(true, false);
    revokeSubtitleBlob();
    dispatch(closeVideoViewer());
  }, [dispatch, persistVideoProgress, revokeSubtitleBlob]);

  const openOption = useCallback(
    (e: React.MouseEvent<any>) => {
      setAnchorEl(e.currentTarget);
    },
    [dispatch],
  );

  const openSubtitleStyle = useCallback(() => {
    setSubtitleStyleOpen(true);
    setAnchorEl(null);
  }, []);

  const applySubtitleStyle = useCallback(
    (style: SubtitleStyle) => {
      SessionManager.set(UserSettings.SubtitleStyle, style);
      setSubtitleStyleOpen(false);
      if (art) {
        art.subtitle.style({
          color: style.fontColor ?? "#fff",
          fontSize: `${style.fontSize ?? 20}px`,
        });
      }
    },
    [art],
  );

  const m3u8UrlTransform = useCallback(
    async (url: string, isPlaylist?: boolean): Promise<string> => {
      let realUrl = "";
      if (isPlaylist) {
        // Loading playlist
        if (!currentUrl.current) {
          return url;
        }

        const currentParsed = new URL(currentUrl.current);
        const requestParsed = new URL(url);
        if (currentParsed.origin != requestParsed.origin) {
          // Playlist is from different origin, return original URL
          return url;
        }

        // Trim pfrefix(currentParsed.pathname) of requestParsed.pathname to get relative path
        const currentPathParts = currentParsed.pathname.split("/");
        const requestPathParts = requestParsed.pathname.split("/");

        // Find where paths diverge
        let i = 0;
        while (
          i < currentPathParts.length &&
          i < requestPathParts.length &&
          currentPathParts[i] === requestPathParts[i]
        ) {
          i++;
        }

        // Get relative path by joining remaining parts
        const relativePath = requestPathParts.slice(i).join("/");

        if (!viewerState?.file) {
          return url;
        }

        const currentFileUrl = new CrUri(getFileLinkedUri(viewerState?.file));
        const base = i == 0 ? new CrUri(currentFileUrl.base()) : currentFileUrl.parent();
        realUrl = base.join(relativePath).path();
        return `${CrMaskedPrefix}${realUrl}`;
      } else {
        // Loading fragment
        if (url.startsWith("http://") || url.startsWith("https://") || !viewerState?.file) {
          // If fragment URL is not a path, return it
          return url;
        }

        // Request real fragment/playlist URL
        const currentFileUrl = new CrUri(getFileLinkedUri(viewerState?.file));
        const base = url.startsWith("/") ? new CrUri(currentFileUrl.base()) : currentFileUrl.parent();
        realUrl = base.join(url).path();
        return `${CrMaskedPrefix}${realUrl}`;
      }
    },
    [viewerState?.file],
  );

  const getUnmaskedEntityUrl = useCallback(
    async (url: string) => {
      if (!viewerState?.file) {
        return url;
      }
      // remove cloudreve_masked prefix of url
      if (!url.startsWith(CrMaskedPrefix)) {
        return url;
      }
      url = url.replace(CrMaskedPrefix, "");
      const currentFileUrl = new CrUri(getFileLinkedUri(viewerState.file));
      const base = new CrUri(currentFileUrl.base());
      const realUrl = base.join(...url.split("/"));
      try {
        const res = await dispatch(getFileEntityUrl({ uris: [realUrl.toString()] }));
        return res.urls[0].url;
      } catch (e) {
        console.error(e);
        return url;
      }
    },
    [dispatch, viewerState?.file],
  );

  // TODO: Add artplayer-plugin-chapter after it's released to npm
  return (
    <ViewerDialog
      file={viewerState?.file}
      actions={
        <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
          <Tooltip title={t("fileManager.subtitles")}>
            <IconButton onClick={openOption}>
              <Subtitles fontSize={"small"} />
            </IconButton>
          </Tooltip>
          {resumeBanner && (
            <Stack direction="row" spacing={0.5} alignItems="center">
              <Chip
                size="small"
                color="primary"
                variant="outlined"
                label={t("application:fileManager.videoResumedAt", {
                  time: resumeBanner.timeLabel,
                  defaultValue: "Resumed from {{time}}",
                })}
                onDelete={() => setResumeBanner(null)}
                sx={{ fontVariantNumeric: "tabular-nums" }}
              />
              <Button
                size="small"
                variant="text"
                onClick={() => {
                  if (art) {
                    art.currentTime = 0;
                  }
                  setResumeBanner(null);
                }}
                sx={{ minWidth: 0, px: 0.75, py: 0.25, fontSize: "0.75rem", textTransform: "none" }}
              >
                {t("application:fileManager.videoRestart", { defaultValue: "Restart" })}
              </Button>
            </Stack>
          )}
        </Stack>
      }
      fullScreenToggle
      toggleFullScreen={() => art && (art.fullscreenWeb = true)}
      dialogProps={{
        open: !!(viewerState && viewerState.open),
        onClose: onClose,
        fullWidth: true,
        maxWidth: "md",
      }}
    >
      <SubtitleStyleDialog
        onSaveSubmit={applySubtitleStyle}
        open={subtitleStyleOpen}
        onClose={() => setSubtitleStyleOpen(false)}
      />
      <Menu
        anchorEl={anchorEl}
        open={Boolean(anchorEl)}
        onClose={() => setAnchorEl(null)}
        slotProps={{
          paper: {
            sx: {
              minWidth: 150,
              maxWidth: 250,
            },
          },
        }}
      >
        <SquareMenuItem dense onClick={() => openSubtitleStyle()}>
          <ListItemIcon>
            <TextEditStyle fontSize={"small"} />{" "}
          </ListItemIcon>
          <ListItemText>{t("application:fileManager.subtitleStyles")}</ListItemText>
        </SquareMenuItem>
        <DenseDivider />
        {subtitles.length == 0 && (
          <Box sx={{ p: 1 }}>
            <Typography variant={"caption"} color={"text.secondary"}>
              {t("application:fileManager.noSubtitle")}
            </Typography>
          </Box>
        )}
        {subtitles.length > 0 && (
          <SquareMenuItem onClick={() => switchSubtitle()} dense>
            <em>
              <ListItemText primary={t("application:fileManager.disableSubtitle")} />
            </em>
          </SquareMenuItem>
        )}
        {subtitles.map((sub) => (
          <Tooltip title={sub.file.name} key={sub.file.id}>
            <SquareMenuItem onClick={() => switchSubtitle(sub)} dense>
              <ListItemText
                primary={sub.label}
                secondary={sub.label !== sub.file.name ? sub.file.name : undefined}
                slotProps={{
                  primary: {
                    sx: {
                      textOverflow: "ellipsis",
                      whiteSpace: "nowrap",
                      overflow: "hidden",
                    },
                  },
                  secondary: {
                    sx: {
                      textOverflow: "ellipsis",
                      whiteSpace: "nowrap",
                      overflow: "hidden",
                      fontSize: "0.7rem",
                    },
                  },
                }}
              />
              {subtitleSelected?.id == sub.file.id && (
                <ListItemIcon sx={{ minWidth: "0!important" }}>
                  <Checkmark />
                </ListItemIcon>
              )}
            </SquareMenuItem>
          </Tooltip>
        ))}
      </Menu>
      <Suspense fallback={<ViewerLoading minHeight={"calc(100vh - 350px)"} />}>
        <Player
          key={viewerState?.file?.path}
          m3u8UrlTransform={m3u8UrlTransform}
          getEntityUrl={getUnmaskedEntityUrl}
          sx={{
            width: "100%",
            height: "100%",
            minHeight: "calc(100vh - 350px)",
          }}
          chapters={chapters}
          getInstance={(instance) => setArt(instance)}
          option={{
            title: viewerState?.file?.name,
            theme: theme.palette.primary.main,
            id: viewerState?.file?.path,
            autoPlayback: false,
            subtitleOffset: true,
            fastForward: true,
            flip: true,
            setting: true,
            playbackRate: true,
            aspectRatio: true,
            hotkey: true,
            pip: !isMobile,
            fullscreen: true,
            fullscreenWeb: true,
            autoHeight: true,
            whitelist: ["*"],
            moreVideoAttr: {
              "webkit-playsinline": true,
              playsInline: true,
            },
            subtitle: {
              style: {
                color: subtitleStyle.fontColor ?? "#fff",
                fontSize: `${subtitleStyle.fontSize ?? 20}px`,
              },
            },
            plugins: [],
            lang: t("artPlayerLocaleCode", { ns: "common" }), // TODO: review
          }}
        />
      </Suspense>
    </ViewerDialog>
  );
};

export default VideoViewer;
