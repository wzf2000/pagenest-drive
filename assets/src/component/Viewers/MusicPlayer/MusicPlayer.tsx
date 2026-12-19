import {
  CloseRounded,
  Forward10Rounded,
  GraphicEqRounded,
  KeyboardArrowDownRounded,
  KeyboardArrowUpRounded,
  LyricsOutlined,
  PauseRounded,
  PlayArrowRounded,
  QueueMusicRounded,
  RepeatOneRounded,
  RepeatRounded,
  Replay10Rounded,
  ShuffleRounded,
  SkipNextRounded,
  SkipPreviousRounded,
  SpeedRounded,
  TimerOutlined,
  VolumeDownRounded,
  VolumeUpRounded,
} from "@mui/icons-material";
import {
  alpha,
  Box,
  Button,
  Chip,
  Collapse,
  IconButton,
  List,
  ListItemButton,
  ListItemText,
  Menu,
  MenuItem,
  Paper,
  Slider,
  Stack,
  Tab,
  Tabs,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { getFileEntityUrl } from "../../../api/api.ts";
import { FileResponse, Metadata } from "../../../api/explorer.ts";
import { closeMusicPlayer } from "../../../redux/globalStateSlice.ts";
import { useAppDispatch, useAppSelector } from "../../../redux/hooks.ts";
import { loadFileThumb } from "../../../redux/thunks/file.ts";
import SessionManager, { UserSettings } from "../../../session";
import { getPageNestTokens } from "../../../theme/pagenestTheme.ts";
import { getFileLinkedUri } from "../../../util";
import { FileManagerIndex } from "../../FileManager/FileManager.tsx";
import { writeReadingProgress } from "../readingProgress.ts";
import { hydrateReadingProgress, scheduleReadingProgressSync } from "../readingSync.ts";
import {
  AUDIO_PLAYBACK_RATES,
  AUDIO_RATE_STORAGE_KEY,
  AUDIO_SKIP_STEP_SEC,
  AudioLoopMode,
  clampSeekTime,
  computeNextQueueIndex,
  findActiveLrcIndex,
  formatAudioTime,
  formatSleepTimerRemaining,
  getFileStemLower,
  type LrcCue,
  normalizePlaybackRate,
  parseLRC,
  resolveAudioResumeSeconds,
  resolveSleepTimerDeadline,
  shouldTriggerSleepTimer,
  type SleepTimerMode,
} from "./audioPlayerLogic.ts";

export const LoopMode = AudioLoopMode;

export interface MusicPlayerProps {
  hasMobileBottomNav?: boolean;
}

const PROGRESS_SAVE_INTERVAL_MS = 5000;

function readSavedPlaybackRate(): number {
  try {
    const raw = window.localStorage.getItem(AUDIO_RATE_STORAGE_KEY);
    return normalizePlaybackRate(raw);
  } catch {
    return 1.0;
  }
}

function savePlaybackRate(rate: number): void {
  try {
    window.localStorage.setItem(AUDIO_RATE_STORAGE_KEY, String(rate));
  } catch {
    // Ignore storage quota / privacy mode errors.
  }
}

function isEditableFocusTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) {
    return false;
  }
  if (target.isContentEditable) {
    return true;
  }
  const tag = target.tagName.toUpperCase();
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
}

const MusicPlayer: React.FC<MusicPlayerProps> = ({ hasMobileBottomNav = false }) => {
  const { t } = useTranslation("application");
  const dispatch = useAppDispatch();
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down("sm"));
  const isCompact = useMediaQuery(theme.breakpoints.down("md"));
  const tokens = useMemo(() => getPageNestTokens(theme.palette.mode), [theme.palette.mode]);

  const playerState = useAppSelector((state) => state.globalState.musicPlayer);
  const drawerOpen = useAppSelector((state) => state.globalState.drawerOpen);
  const drawerWidth = useAppSelector((state) => state.globalState.drawerWidth);
  const mainFiles = useAppSelector((state) => state.fileManager[FileManagerIndex.main]?.list?.files);

  const audioRef = useRef<HTMLAudioElement>(null);
  const playHistoryRef = useRef<number[]>([]);
  const lastSavedAtRef = useRef<number>(0);
  const seekingRef = useRef(false);
  const activeLyricRef = useRef<HTMLDivElement | null>(null);
  const pendingResumeSecRef = useRef<number>(0);

  const [playing, setPlaying] = useState(false);
  const [volume, setVolume] = useState(0.7);
  const [index, setIndex] = useState<number>(0);
  const [duration, setDuration] = useState(0);
  const [current, setCurrent] = useState(0);
  const [scrubValue, setScrubValue] = useState(0);
  const [loopMode, setLoopMode] = useState<number>(AudioLoopMode.list_repeat);
  const [playbackRate, setPlaybackRate] = useState<number>(() => readSavedPlaybackRate());
  const [sleepMode, setSleepMode] = useState<SleepTimerMode>("off");
  const [sleepDeadlineMs, setSleepDeadlineMs] = useState<number | null>(null);
  const [sleepLabel, setSleepLabel] = useState<string | null>(null);

  const [drawerExpanded, setDrawerExpanded] = useState(false);
  const [drawerTab, setDrawerTab] = useState<"lyrics" | "queue">("lyrics");
  const [lrcCues, setLrcCues] = useState<LrcCue[]>([]);
  const [lrcLoading, setLrcLoading] = useState(false);
  const [lrcFileName, setLrcFileName] = useState<string | null>(null);
  const [thumbSrc, setThumbSrc] = useState<string | null>(null);
  const [resumeHintSec, setResumeHintSec] = useState<number | null>(null);

  const [rateAnchorEl, setRateAnchorEl] = useState<HTMLElement | null>(null);
  const [sleepAnchorEl, setSleepAnchorEl] = useState<HTMLElement | null>(null);

  const files = playerState?.files ?? [];
  const activeFile: FileResponse | undefined = files[index];
  const displayTitle = activeFile?.metadata?.[Metadata.music_title] || activeFile?.name || "";
  const activeLrcIndex = useMemo(() => findActiveLrcIndex(lrcCues, current), [lrcCues, current]);

  const persistAudioProgress = useCallback(
    (targetFile: FileResponse | undefined, posSec: number, durSec: number, immediate: boolean) => {
      if (!targetFile?.id || !Number.isFinite(posSec) || posSec < 0) {
        return;
      }
      const now = Date.now();
      if (!immediate && now - lastSavedAtRef.current < PROGRESS_SAVE_INTERVAL_MS) {
        return;
      }
      lastSavedAtRef.current = now;
      const safeDur = Number.isFinite(durSec) && durSec > 0 ? durSec : undefined;
      const percent = safeDur ? Math.min(100, Math.round((posSec / safeDur) * 100)) : 0;
      const saved = writeReadingProgress(SessionManager, targetFile.id, {
        kind: "audio",
        percent,
        positionSec: posSec,
        durationSec: safeDur,
        updatedAt: now,
      });
      if (saved) {
        scheduleReadingProgressSync(targetFile, saved, immediate ? 250 : 2500);
      }
    },
    [],
  );

  const resolveLrcCandidate = useCallback(
    (track: FileResponse | undefined): FileResponse | null => {
      if (!track?.name) return null;
      const stem = getFileStemLower(track.name);
      if (playerState?.lrcFiles?.[stem]) {
        return playerState.lrcFiles[stem];
      }
      if (mainFiles && mainFiles.length > 0) {
        for (const f of mainFiles) {
          if (f.name.toLowerCase().endsWith(".lrc") && getFileStemLower(f.name) === stem) {
            return f;
          }
        }
      }
      return null;
    },
    [playerState?.lrcFiles, mainFiles],
  );

  const loadLyricsForTrack = useCallback(
    async (track: FileResponse | undefined, cancelled: () => boolean) => {
      const candidate = resolveLrcCandidate(track);
      if (!candidate) {
        if (!cancelled()) {
          setLrcCues([]);
          setLrcFileName(null);
          setLrcLoading(false);
        }
        return;
      }
      if (!cancelled()) {
        setLrcLoading(true);
        setLrcFileName(candidate.name);
      }
      try {
        const res = await dispatch(
          getFileEntityUrl({
            uris: [getFileLinkedUri(candidate)],
          }),
        );
        const url = res?.urls?.[0]?.url;
        if (!url) {
          throw new Error("missing lrc url");
        }
        const resp = await fetch(url);
        if (!resp.ok) {
          throw new Error(`lrc fetch status ${resp.status}`);
        }
        const text = await resp.text();
        if (!cancelled()) {
          setLrcCues(parseLRC(text));
        }
      } catch {
        if (!cancelled()) {
          setLrcCues([]);
        }
      } finally {
        if (!cancelled()) {
          setLrcLoading(false);
        }
      }
    },
    [dispatch, resolveLrcCandidate],
  );

  const playIndex = useCallback(
    async (targetIdx: number, latestVolume?: number) => {
      if (!playerState || !audioRef.current) return;
      const safeIdx = Math.max(0, Math.min(playerState.files.length - 1, targetIdx));
      const track = playerState.files[safeIdx];
      if (!track) return;

      // Flush progress of the outgoing track before switching.
      if (activeFile && activeFile.id !== track.id && audioRef.current.currentTime > 0) {
        persistAudioProgress(activeFile, audioRef.current.currentTime, audioRef.current.duration || duration, true);
      }

      audioRef.current.pause();
      setIndex(safeIdx);
      setCurrent(0);
      setScrubValue(0);
      setDuration(0);
      setResumeHintSec(null);
      pendingResumeSecRef.current = 0;

      // Hydrate cross-device audio resume position.
      let resumeSec = 0;
      try {
        const synced = await hydrateReadingProgress(track, "audio");
        const resolved = resolveAudioResumeSeconds(synced);
        if (resolved.shouldResume) {
          resumeSec = resolved.resumeSec;
          pendingResumeSecRef.current = resumeSec;
          setResumeHintSec(resumeSec);
        }
      } catch {
        // Non-fatal: start from beginning.
      }

      try {
        const res = await dispatch(
          getFileEntityUrl({
            uris: [getFileLinkedUri(track)],
            entity: playerState.version,
          }),
        );
        const srcUrl = res?.urls?.[0]?.url;
        if (!srcUrl || !audioRef.current) return;
        audioRef.current.src = srcUrl;
        audioRef.current.volume = latestVolume ?? volume;
        audioRef.current.playbackRate = playbackRate;
        audioRef.current.load();
        if (resumeSec > 0) {
          audioRef.current.currentTime = resumeSec;
          setCurrent(resumeSec);
          setScrubValue(resumeSec);
        }
        await audioRef.current.play().catch(() => {
          setPlaying(false);
        });
      } catch (e) {
        console.error(e);
        setPlaying(false);
      }
    },
    [activeFile, dispatch, duration, persistAudioProgress, playbackRate, playerState, volume],
  );

  // Trigger playback when a new musicPlayer state arrives (new queue or start index).
  useEffect(() => {
    if (!playerState || playerState.files.length === 0) return;
    playHistoryRef.current = [];
    const savedVol = Number(SessionManager.getWithFallback(UserSettings.MusicVolume));
    const initialVol = Number.isFinite(savedVol) ? Math.max(0, Math.min(1, savedVol)) : 0.7;
    setVolume(initialVol);
    void playIndex(playerState.startIndex, initialVol);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [playerState]);

  // Apply playbackRate immediately to the <audio> element.
  useEffect(() => {
    if (audioRef.current) {
      audioRef.current.playbackRate = playbackRate;
    }
  }, [playbackRate]);

  // Load lyrics, thumbnail, and MediaSession metadata whenever the active track changes.
  useEffect(() => {
    let isCancelled = false;
    void loadLyricsForTrack(activeFile, () => isCancelled);

    if (activeFile && (!activeFile.metadata || activeFile.metadata[Metadata.thumbDisabled] === undefined)) {
      dispatch(loadFileThumb(FileManagerIndex.main, activeFile))
        .then((src) => {
          if (!isCancelled) setThumbSrc(src);
        })
        .catch(() => {
          if (!isCancelled) setThumbSrc(null);
        });
    } else {
      setThumbSrc(null);
    }

    if (activeFile && "mediaSession" in navigator) {
      try {
        navigator.mediaSession.metadata = new MediaMetadata({
          title: activeFile.metadata?.[Metadata.music_title] ?? activeFile.name,
        });
      } catch {
        // Ignore MediaSession errors on restricted browsers.
      }
    }
    return () => {
      isCancelled = true;
    };
  }, [activeFile, dispatch, loadLyricsForTrack]);

  // Auto-scroll active lyric line into view when lyrics tab is visible.
  useEffect(() => {
    if (drawerExpanded && drawerTab === "lyrics" && activeLyricRef.current) {
      activeLyricRef.current.scrollIntoView({ behavior: "smooth", block: "center" });
    }
  }, [activeLrcIndex, drawerExpanded, drawerTab]);

  // Sleep timer countdown tick.
  useEffect(() => {
    if (sleepMode === "off") {
      setSleepLabel(null);
      return;
    }
    const update = () => {
      const now = Date.now();
      if (shouldTriggerSleepTimer(sleepMode, sleepDeadlineMs, "tick", now)) {
        if (audioRef.current && !audioRef.current.paused) {
          audioRef.current.pause();
          persistAudioProgress(activeFile, audioRef.current.currentTime, audioRef.current.duration || duration, true);
        }
        setPlaying(false);
        setSleepMode("off");
        setSleepDeadlineMs(null);
        setSleepLabel(null);
        return;
      }
      setSleepLabel(formatSleepTimerRemaining(sleepMode, sleepDeadlineMs, now));
    };
    update();
    const timer = window.setInterval(update, 1000);
    return () => window.clearInterval(timer);
  }, [activeFile, duration, persistAudioProgress, sleepDeadlineMs, sleepMode]);

  const loopProceed = useCallback(
    (isNext: boolean) => {
      if (!files.length) return;
      if (isNext) {
        playHistoryRef.current.push(index);
      }
      const nextIdx = computeNextQueueIndex(index, files.length, loopMode, isNext, playHistoryRef.current);
      if (!isNext && loopMode === AudioLoopMode.shuffle && playHistoryRef.current.length > 0) {
        playHistoryRef.current.pop();
      }
      void playIndex(nextIdx);
    },
    [files.length, index, loopMode, playIndex],
  );

  const handleEnded = useCallback(() => {
    if (activeFile) {
      persistAudioProgress(activeFile, duration || audioRef.current?.duration || 0, duration || audioRef.current?.duration || 0, true);
    }
    if (shouldTriggerSleepTimer(sleepMode, sleepDeadlineMs, "track_ended")) {
      setPlaying(false);
      setSleepMode("off");
      setSleepDeadlineMs(null);
      setSleepLabel(null);
      return;
    }
    loopProceed(true);
  }, [activeFile, duration, loopProceed, persistAudioProgress, sleepDeadlineMs, sleepMode]);

  const togglePause = useCallback(() => {
    const el = audioRef.current;
    if (!el) return;
    if (el.paused) {
      void el.play().catch(() => setPlaying(false));
    } else {
      el.pause();
      persistAudioProgress(activeFile, el.currentTime, el.duration || duration, true);
    }
  }, [activeFile, duration, persistAudioProgress]);

  const seekTo = useCallback(
    (targetSec: number) => {
      const el = audioRef.current;
      if (!el) return;
      const clamped = clampSeekTime(targetSec, 0, el.duration || duration);
      el.currentTime = clamped;
      setCurrent(clamped);
      setScrubValue(clamped);
      persistAudioProgress(activeFile, clamped, el.duration || duration, true);
    },
    [activeFile, duration, persistAudioProgress],
  );

  const skipBy = useCallback(
    (deltaSec: number) => {
      const el = audioRef.current;
      if (!el) return;
      seekTo(clampSeekTime(el.currentTime || current, deltaSec, el.duration || duration));
    },
    [current, duration, seekTo],
  );

  // Keyboard shortcuts: Alt+ArrowLeft (-15s) / Alt+ArrowRight (+15s) outside inputs.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!e.altKey || e.metaKey || e.ctrlKey || e.shiftKey) return;
      if (isEditableFocusTarget(e.target)) return;
      if (e.key === "ArrowLeft") {
        e.preventDefault();
        skipBy(-AUDIO_SKIP_STEP_SEC);
      } else if (e.key === "ArrowRight") {
        e.preventDefault();
        skipBy(AUDIO_SKIP_STEP_SEC);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [skipBy]);

  const handleClosePlayer = useCallback(() => {
    if (audioRef.current && activeFile) {
      persistAudioProgress(activeFile, audioRef.current.currentTime, audioRef.current.duration || duration, true);
      audioRef.current.pause();
    }
    dispatch(closeMusicPlayer());
  }, [activeFile, dispatch, duration, persistAudioProgress]);

  const handleSelectRate = useCallback((rate: number) => {
    const normalized = normalizePlaybackRate(rate);
    setPlaybackRate(normalized);
    savePlaybackRate(normalized);
    setRateAnchorEl(null);
  }, []);

  const handleSelectSleep = useCallback((mode: SleepTimerMode) => {
    setSleepMode(mode);
    setSleepDeadlineMs(resolveSleepTimerDeadline(mode));
    setSleepAnchorEl(null);
  }, []);

  const handleVolumeChange = useCallback((val: number) => {
    const clamped = Math.max(0, Math.min(1, val));
    setVolume(clamped);
    if (audioRef.current) {
      audioRef.current.volume = clamped;
    }
    SessionManager.set(UserSettings.MusicVolume, clamped);
  }, []);

  const toggleLoopMode = useCallback(() => {
    setLoopMode((prev) => (prev + 1) % 3);
  }, []);

  if (!playerState || !activeFile) {
    return null;
  }

  const bottomOffset = isMobile && hasMobileBottomNav ? "calc(58px + env(safe-area-inset-bottom))" : "0px";
  const desktopLeftOffset = !isMobile && drawerOpen ? `${drawerWidth}px` : "0px";

  return (
    <>
      <audio
        ref={audioRef}
        preload="metadata"
        onPlay={() => setPlaying(true)}
        onPause={() => setPlaying(false)}
        onLoadedMetadata={() => {
          const el = audioRef.current;
          if (!el) return;
          if (Number.isFinite(el.duration) && el.duration > 0) {
            setDuration(el.duration);
          }
          if (pendingResumeSecRef.current > 0) {
            const safe = clampSeekTime(pendingResumeSecRef.current, 0, el.duration || 0);
            el.currentTime = safe;
            setCurrent(safe);
            setScrubValue(safe);
            pendingResumeSecRef.current = 0;
          }
          el.playbackRate = playbackRate;
        }}
        onTimeUpdate={() => {
          const el = audioRef.current;
          if (!el) return;
          const pos = el.currentTime || 0;
          const dur = Number.isFinite(el.duration) && el.duration > 0 ? el.duration : duration;
          setCurrent(pos);
          if (!seekingRef.current) {
            setScrubValue(pos);
          }
          if (dur > 0 && dur !== duration) {
            setDuration(dur);
          }
          persistAudioProgress(activeFile, pos, dur, false);
        }}
        onEnded={handleEnded}
      />

      <Box
        data-testid="persistent-audio-player"
        sx={{
          position: "fixed",
          left: desktopLeftOffset,
          right: 0,
          bottom: bottomOffset,
          zIndex: (th) => th.zIndex.appBar + 2,
          transition: theme.transitions.create(["left", "bottom"], {
            duration: theme.transitions.duration.shorter,
          }),
          pointerEvents: "none",
        }}
      >
        {/* Expandable Lyrics & Queue Drawer */}
        <Collapse in={drawerExpanded} unmountOnExit>
          <Box sx={{ display: "flex", justifyContent: { xs: "stretch", sm: "flex-end" }, px: { xs: 1, sm: 2 }, pb: 0.75 }}>
            <Paper
              elevation={0}
              sx={{
                pointerEvents: "auto",
                width: { xs: "100%", sm: 420 },
                maxHeight: { xs: "45vh", sm: 340 },
                display: "flex",
                flexDirection: "column",
                borderRadius: 2.5,
                overflow: "hidden",
                bgcolor: alpha(tokens.surface, theme.palette.mode === "dark" ? 0.96 : 0.97),
                backdropFilter: "blur(18px)",
                border: `1px solid ${tokens.border}`,
                boxShadow:
                  theme.palette.mode === "dark"
                    ? "0 16px 40px rgba(0,0,0,0.45)"
                    : "0 14px 34px rgba(24,24,27,0.12)",
              }}
            >
              <Stack
                direction="row"
                alignItems="center"
                justifyContent="space-between"
                sx={{ px: 1.5, borderBottom: `1px solid ${tokens.border}`, bgcolor: alpha(tokens.surfaceSubtle, 0.72) }}
              >
                <Tabs
                  value={drawerTab}
                  onChange={(_e, val) => setDrawerTab(val)}
                  sx={{ minHeight: 40 }}
                >
                  <Tab
                    value="lyrics"
                    icon={<LyricsOutlined sx={{ fontSize: 16 }} />}
                    iconPosition="start"
                    label={t("audioPlayer.tabLyrics", { defaultValue: "Lyrics" })}
                    sx={{ minHeight: 40, py: 0.5, fontSize: "0.8rem", textTransform: "none" }}
                  />
                  <Tab
                    value="queue"
                    icon={<QueueMusicRounded sx={{ fontSize: 16 }} />}
                    iconPosition="start"
                    label={`${t("audioPlayer.tabQueue", { defaultValue: "Queue" })} (${files.length})`}
                    sx={{ minHeight: 40, py: 0.5, fontSize: "0.8rem", textTransform: "none" }}
                  />
                </Tabs>
                <IconButton size="small" onClick={() => setDrawerExpanded(false)} aria-label="collapse drawer">
                  <KeyboardArrowDownRounded fontSize="small" />
                </IconButton>
              </Stack>

              <Box sx={{ overflowY: "auto", flex: 1, px: 1.5, py: 1 }}>
                {drawerTab === "lyrics" ? (
                  lrcLoading ? (
                    <Typography variant="body2" color="text.secondary" sx={{ py: 4, textAlign: "center" }}>
                      {t("audioPlayer.loadingLyrics", { defaultValue: "Loading lyrics…" })}
                    </Typography>
                  ) : lrcCues.length === 0 ? (
                    <Stack alignItems="center" justifyContent="center" spacing={0.5} sx={{ py: 4, textAlign: "center" }}>
                      <LyricsOutlined sx={{ color: "text.disabled", fontSize: 28 }} />
                      <Typography variant="body2" color="text.secondary">
                        {t("audioPlayer.noLyrics", { defaultValue: "No matching .lrc lyrics file in this folder" })}
                      </Typography>
                      <Typography variant="caption" color="text.disabled">
                        {t("audioPlayer.noLyricsHint", {
                          defaultValue: "Place a same-named .lrc file next to the audio track for synced lyrics.",
                        })}
                      </Typography>
                    </Stack>
                  ) : (
                    <Stack spacing={0.5} sx={{ py: 0.5 }}>
                      {lrcFileName && (
                        <Typography variant="caption" color="text.disabled" sx={{ px: 1, pb: 0.5 }}>
                          {lrcFileName}
                        </Typography>
                      )}
                      {lrcCues.map((cue, idx) => {
                        const active = idx === activeLrcIndex;
                        return (
                          <Box
                            key={`${cue.timeSec}-${idx}`}
                            ref={active ? activeLyricRef : undefined}
                            onClick={() => seekTo(cue.timeSec)}
                            role="button"
                            tabIndex={0}
                            onKeyDown={(ev) => {
                              if (ev.key === "Enter" || ev.key === " ") {
                                ev.preventDefault();
                                seekTo(cue.timeSec);
                              }
                            }}
                            sx={{
                              display: "flex",
                              alignItems: "baseline",
                              gap: 1.25,
                              px: 1,
                              py: 0.65,
                              borderRadius: 1.5,
                              cursor: "pointer",
                              bgcolor: active ? alpha(tokens.primary, 0.12) : "transparent",
                              color: active ? tokens.primary : theme.palette.text.secondary,
                              fontWeight: active ? 600 : 400,
                              transition: "background-color 140ms ease, color 140ms ease",
                              "&:hover": {
                                bgcolor: active ? alpha(tokens.primary, 0.16) : alpha(theme.palette.text.primary, 0.05),
                              },
                            }}
                          >
                            <Typography
                              variant="caption"
                              sx={{
                                fontVariantNumeric: "tabular-nums",
                                color: active ? tokens.primary : "text.disabled",
                                width: 44,
                                minWidth: 44,
                                whiteSpace: "nowrap",
                                flexShrink: 0,
                              }}
                            >
                              {formatAudioTime(cue.timeSec)}
                            </Typography>
                            <Typography
                              variant="body2"
                              sx={{
                                fontWeight: "inherit",
                                color: "inherit",
                                lineHeight: 1.45,
                                minWidth: 0,
                                flex: 1,
                              }}
                            >
                              {cue.text}
                            </Typography>
                          </Box>
                        );
                      })}
                    </Stack>
                  )
                ) : (
                  <List dense disablePadding>
                    {files.map((item, idx) => {
                      const active = idx === index;
                      return (
                        <ListItemButton
                          key={`${item.id}-${idx}`}
                          selected={active}
                          onClick={() => void playIndex(idx)}
                          sx={{
                            borderRadius: 1.5,
                            mb: 0.25,
                            "&.Mui-selected": {
                              bgcolor: alpha(tokens.primary, 0.12),
                              color: tokens.primary,
                            },
                          }}
                        >
                          <Typography
                            variant="caption"
                            sx={{ width: 22, color: active ? tokens.primary : "text.disabled", fontVariantNumeric: "tabular-nums" }}
                          >
                            {idx + 1}
                          </Typography>
                          <ListItemText
                            primary={item.metadata?.[Metadata.music_title] || item.name}
                            primaryTypographyProps={{
                              variant: "body2",
                              noWrap: true,
                              fontWeight: active ? 600 : 400,
                            }}
                          />
                        </ListItemButton>
                      );
                    })}
                  </List>
                )}
              </Box>
            </Paper>
          </Box>
        </Collapse>

        {/* Persistent Mini Bottom Bar */}
        <Paper
          elevation={0}
          sx={{
            pointerEvents: "auto",
            borderRadius: 0,
            bgcolor: alpha(tokens.surface, 0.98),
            backdropFilter: "blur(18px)",
            borderTop: `1px solid ${tokens.border}`,
            boxShadow:
              theme.palette.mode === "dark"
                ? "0 -8px 28px rgba(0,0,0,0.35)"
                : "0 -6px 24px rgba(24,24,27,0.06)",
            position: "relative",
          }}
        >
          {/* Edge-to-edge sleek scrub bar */}
          <Slider
            size="small"
            value={Math.min(scrubValue, Math.max(duration, 1))}
            min={0}
            max={Math.max(duration, 1)}
            step={0.5}
            aria-label={t("audioPlayer.seek", { defaultValue: "Playback progress" })}
            onChange={(_e, val) => {
              seekingRef.current = true;
              setScrubValue(val as number);
            }}
            onChangeCommitted={(_e, val) => {
              seekingRef.current = false;
              seekTo(val as number);
            }}
            sx={{
              position: "absolute",
              top: -13,
              left: 0,
              right: 0,
              p: "12px 0",
              height: 3,
              color: tokens.primary,
              "& .MuiSlider-rail": {
                opacity: 0.25,
              },
              "& .MuiSlider-thumb": {
                width: 10,
                height: 10,
                transition: "width 120ms ease, height 120ms ease",
                "&:hover, &.Mui-focusVisible": {
                  width: 13,
                  height: 13,
                },
              },
            }}
          />

          <Stack
            direction={isMobile ? "column" : "row"}
            alignItems={isMobile ? "stretch" : "center"}
            justifyContent="space-between"
            spacing={isMobile ? 0.5 : 1.5}
            sx={{ px: { xs: 1.25, sm: 2 }, py: { xs: 0.75, sm: 1 }, minHeight: 64 }}
          >
            {/* Track Info */}
            <Stack direction="row" alignItems="center" spacing={1.25} sx={{ minWidth: 0, flex: { sm: "1 1 240px" } }}>
              <Box
                sx={{
                  width: 40,
                  height: 40,
                  borderRadius: 1.75,
                  overflow: "hidden",
                  flexShrink: 0,
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "center",
                  bgcolor: alpha(tokens.primary, 0.12),
                  color: tokens.primary,
                }}
              >
                {thumbSrc ? (
                  <Box component="img" src={thumbSrc} alt="" sx={{ width: "100%", height: "100%", objectFit: "cover" }} />
                ) : (
                  <GraphicEqRounded fontSize="small" />
                )}
              </Box>
              <Box sx={{ minWidth: 0, flex: 1 }}>
                <Typography variant="body2" fontWeight={600} noWrap sx={{ lineHeight: 1.25 }}>
                  {displayTitle}
                </Typography>
                <Stack direction="row" alignItems="center" spacing={1} sx={{ flexWrap: "wrap" }}>
                  <Typography variant="caption" color="text.secondary" sx={{ fontVariantNumeric: "tabular-nums" }}>
                    {formatAudioTime(current)} / {formatAudioTime(duration)}
                  </Typography>
                  {resumeHintSec !== null && resumeHintSec > 0 && (
                    <Chip
                      size="small"
                      variant="outlined"
                      onClick={() => {
                        setResumeHintSec(null);
                        seekTo(0);
                      }}
                      label={t("audioPlayer.resumedRestart", {
                        defaultValue: "Resumed {{time}} · Restart",
                        time: formatAudioTime(resumeHintSec),
                      })}
                      sx={{
                        height: 18,
                        fontSize: "0.66rem",
                        borderColor: alpha(tokens.primary, 0.35),
                        color: tokens.primary,
                        cursor: "pointer",
                      }}
                    />
                  )}
                </Stack>
              </Box>
            </Stack>

            {/* Playback Controls + Right Tools */}
            <Stack
              direction="row"
              alignItems="center"
              justifyContent={isMobile ? "space-between" : "flex-end"}
              spacing={0.25}
              sx={{ flexWrap: "wrap", gap: 0.25 }}
            >
              {/* Core Transport */}
              <Stack direction="row" alignItems="center" spacing={0.25}>
                <Tooltip title={t("audioPlayer.rewind15", { defaultValue: "Back 15s (Alt+←)" })}>
                  <IconButton size="small" onClick={() => skipBy(-AUDIO_SKIP_STEP_SEC)} aria-label="rewind 15 seconds">
                    <Replay10Rounded fontSize="small" />
                  </IconButton>
                </Tooltip>
                <Tooltip title={t("audioPlayer.previous", { defaultValue: "Previous track" })}>
                  <IconButton size="small" onClick={() => loopProceed(false)} aria-label="previous track">
                    <SkipPreviousRounded fontSize="small" />
                  </IconButton>
                </Tooltip>
                <IconButton
                  onClick={togglePause}
                  aria-label={playing ? "pause" : "play"}
                  sx={{
                    width: 36,
                    height: 36,
                    mx: 0.25,
                    bgcolor: tokens.primary,
                    color: "#fff",
                    "&:hover": {
                      bgcolor: tokens.primaryDark,
                    },
                  }}
                >
                  {playing ? <PauseRounded fontSize="small" /> : <PlayArrowRounded fontSize="small" />}
                </IconButton>
                <Tooltip title={t("audioPlayer.next", { defaultValue: "Next track" })}>
                  <IconButton size="small" onClick={() => loopProceed(true)} aria-label="next track">
                    <SkipNextRounded fontSize="small" />
                  </IconButton>
                </Tooltip>
                <Tooltip title={t("audioPlayer.forward15", { defaultValue: "Forward 15s (Alt+→)" })}>
                  <IconButton size="small" onClick={() => skipBy(AUDIO_SKIP_STEP_SEC)} aria-label="forward 15 seconds">
                    <Forward10Rounded fontSize="small" />
                  </IconButton>
                </Tooltip>
              </Stack>

              {!isMobile && (
                <Box
                  aria-hidden
                  sx={{
                    width: "1px",
                    height: "18px",
                    bgcolor: tokens.border,
                    mx: 0.75,
                    flexShrink: 0,
                  }}
                />
              )}

              {/* Secondary Tools */}
              <Stack direction="row" alignItems="center" spacing={0.25} sx={{ flexWrap: "wrap" }}>
                <Tooltip title={t("audioPlayer.playbackRate", { defaultValue: "Playback speed" })}>
                  <Button
                    size="small"
                    onClick={(e) => setRateAnchorEl(e.currentTarget)}
                    startIcon={!isMobile ? <SpeedRounded sx={{ fontSize: 15 }} /> : undefined}
                    sx={{
                      minWidth: 0,
                      px: 0.75,
                      py: 0.25,
                      fontSize: "0.75rem",
                      fontVariantNumeric: "tabular-nums",
                      color: playbackRate !== 1.0 ? tokens.primary : theme.palette.text.secondary,
                    }}
                  >
                    {playbackRate}×
                  </Button>
                </Tooltip>

                <Tooltip title={t("audioPlayer.sleepTimer", { defaultValue: "Sleep timer" })}>
                  <Button
                    size="small"
                    onClick={(e) => setSleepAnchorEl(e.currentTarget)}
                    sx={{
                      minWidth: 0,
                      px: 0.65,
                      py: 0.25,
                      fontSize: "0.72rem",
                      fontVariantNumeric: "tabular-nums",
                      color: sleepMode !== "off" ? tokens.primary : theme.palette.text.secondary,
                    }}
                  >
                    <TimerOutlined sx={{ fontSize: 16, mr: sleepLabel ? 0.35 : 0 }} />
                    {sleepLabel ?? ""}
                  </Button>
                </Tooltip>

                <Tooltip
                  title={
                    loopMode === AudioLoopMode.single_repeat
                      ? t("audioPlayer.loopSingle", { defaultValue: "Repeat one" })
                      : loopMode === AudioLoopMode.shuffle
                        ? t("audioPlayer.loopShuffle", { defaultValue: "Shuffle" })
                        : t("audioPlayer.loopList", { defaultValue: "Repeat list" })
                  }
                >
                  <IconButton size="small" onClick={toggleLoopMode} aria-label="loop mode">
                    {loopMode === AudioLoopMode.single_repeat ? (
                      <RepeatOneRounded fontSize="small" sx={{ color: tokens.primary }} />
                    ) : loopMode === AudioLoopMode.shuffle ? (
                      <ShuffleRounded fontSize="small" sx={{ color: tokens.primary }} />
                    ) : (
                      <RepeatRounded fontSize="small" />
                    )}
                  </IconButton>
                </Tooltip>

                <Tooltip title={t("audioPlayer.toggleDrawer", { defaultValue: "Lyrics & Queue" })}>
                  <IconButton
                    size="small"
                    onClick={() => setDrawerExpanded((prev) => !prev)}
                    aria-label="toggle lyrics and queue"
                    sx={{ color: drawerExpanded ? tokens.primary : undefined }}
                  >
                    {drawerExpanded ? <KeyboardArrowDownRounded fontSize="small" /> : <KeyboardArrowUpRounded fontSize="small" />}
                  </IconButton>
                </Tooltip>

                {!isCompact && (
                  <Stack direction="row" alignItems="center" spacing={0.5} sx={{ width: 92, mx: 0.5 }}>
                    {volume <= 0.01 ? (
                      <VolumeDownRounded sx={{ fontSize: 16, color: "text.secondary" }} />
                    ) : (
                      <VolumeUpRounded sx={{ fontSize: 16, color: "text.secondary" }} />
                    )}
                    <Slider
                      size="small"
                      value={volume}
                      min={0}
                      max={1}
                      step={0.05}
                      aria-label={t("audioPlayer.volume", { defaultValue: "Volume" })}
                      onChange={(_e, val) => handleVolumeChange(val as number)}
                      sx={{ color: tokens.primary }}
                    />
                  </Stack>
                )}

                <Tooltip title={t("audioPlayer.close", { defaultValue: "Close player" })}>
                  <IconButton size="small" onClick={handleClosePlayer} aria-label="close audio player">
                    <CloseRounded fontSize="small" />
                  </IconButton>
                </Tooltip>
              </Stack>
            </Stack>
          </Stack>
        </Paper>
      </Box>

      {/* Playback Speed Menu */}
      <Menu
        anchorEl={rateAnchorEl}
        open={Boolean(rateAnchorEl)}
        onClose={() => setRateAnchorEl(null)}
        anchorOrigin={{ vertical: "top", horizontal: "center" }}
        transformOrigin={{ vertical: "bottom", horizontal: "center" }}
      >
        {AUDIO_PLAYBACK_RATES.map((r) => (
          <MenuItem key={r} selected={playbackRate === r} onClick={() => handleSelectRate(r)} dense>
            {r}×
          </MenuItem>
        ))}
      </Menu>

      {/* Sleep Timer Menu */}
      <Menu
        anchorEl={sleepAnchorEl}
        open={Boolean(sleepAnchorEl)}
        onClose={() => setSleepAnchorEl(null)}
        anchorOrigin={{ vertical: "top", horizontal: "center" }}
        transformOrigin={{ vertical: "bottom", horizontal: "center" }}
      >
        <MenuItem selected={sleepMode === "off"} onClick={() => handleSelectSleep("off")} dense>
          {t("audioPlayer.sleepOff", { defaultValue: "Off" })}
        </MenuItem>
        <MenuItem selected={sleepMode === "15"} onClick={() => handleSelectSleep("15")} dense>
          {t("audioPlayer.sleep15", { defaultValue: "15 minutes" })}
        </MenuItem>
        <MenuItem selected={sleepMode === "30"} onClick={() => handleSelectSleep("30")} dense>
          {t("audioPlayer.sleep30", { defaultValue: "30 minutes" })}
        </MenuItem>
        <MenuItem selected={sleepMode === "60"} onClick={() => handleSelectSleep("60")} dense>
          {t("audioPlayer.sleep60", { defaultValue: "60 minutes" })}
        </MenuItem>
        <MenuItem selected={sleepMode === "track_end"} onClick={() => handleSelectSleep("track_end")} dense>
          {t("audioPlayer.sleepTrackEnd", { defaultValue: "End of current track" })}
        </MenuItem>
      </Menu>
    </>
  );
};

export default MusicPlayer;
