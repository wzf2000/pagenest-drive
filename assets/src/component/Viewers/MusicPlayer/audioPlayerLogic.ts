export const AUDIO_PLAYBACK_RATES = [0.75, 1.0, 1.25, 1.5, 1.75, 2.0] as const;
export type AudioPlaybackRate = (typeof AUDIO_PLAYBACK_RATES)[number];

export const AUDIO_RATE_STORAGE_KEY = "pagenest_audio_playback_rate_v1";
export const AUDIO_RESUME_MIN_SEC = 2;
export const AUDIO_FINISHED_THRESHOLD = 0.95;
export const AUDIO_SKIP_STEP_SEC = 15;

export const AudioLoopMode = {
  list_repeat: 0,
  single_repeat: 1,
  shuffle: 2,
} as const;
export type AudioLoopModeValue = (typeof AudioLoopMode)[keyof typeof AudioLoopMode];

export type SleepTimerMode = "off" | "15" | "30" | "60" | "track_end";

export interface LrcCue {
  timeSec: number;
  text: string;
}

export interface MinimalNamedFile {
  id?: string;
  name: string;
}

export interface AudioResumeInput {
  kind?: string;
  percent?: number;
  positionSec?: number;
  durationSec?: number;
}

export interface AudioResumeResolution {
  resumeSec: number;
  shouldResume: boolean;
  restartedFromEnd: boolean;
}

const LRC_TAG_RE = /\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]/g;
const LRC_OFFSET_RE = /^\[offset:\s*([+-]?\d+)\s*\]$/i;
const LRC_META_RE = /^\[(ti|ar|al|by|re|ve|length):.*\]$/i;

/**
 * Parses standard LRC lyric content into chronologically sorted timestamped cues.
 * Supports multiple timestamps per line, centiseconds/milliseconds, and [offset:+/-ms].
 */
export function parseLRC(raw: string): LrcCue[] {
  if (!raw || typeof raw !== "string") {
    return [];
  }
  const normalized = raw.replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n");
  const lines = normalized.split("\n");

  let offsetSec = 0;
  const cues: LrcCue[] = [];

  for (const line of lines) {
    const trimmed = line.trim();
    if (!trimmed) continue;

    const offsetMatch = trimmed.match(LRC_OFFSET_RE);
    if (offsetMatch) {
      const ms = Number(offsetMatch[1]);
      if (Number.isFinite(ms)) {
        offsetSec = ms / 1000;
      }
      continue;
    }
    if (LRC_META_RE.test(trimmed)) {
      continue;
    }

    const timestamps: number[] = [];
    LRC_TAG_RE.lastIndex = 0;
    let match: RegExpExecArray | null;
    let lastEnd = 0;
    while ((match = LRC_TAG_RE.exec(trimmed)) !== null) {
      const mins = Number(match[1]);
      const secs = Number(match[2]);
      if (!Number.isFinite(mins) || !Number.isFinite(secs) || secs >= 60) {
        continue;
      }
      let frac = 0;
      if (match[3] !== undefined) {
        const digits = match[3];
        frac = Number(digits) / Math.pow(10, digits.length);
      }
      timestamps.push(mins * 60 + secs + frac);
      lastEnd = match.index + match[0].length;
    }
    if (timestamps.length === 0) {
      continue;
    }
    const text = trimmed.slice(lastEnd).trim();
    if (!text) {
      continue;
    }
    for (const ts of timestamps) {
      cues.push({
        timeSec: Math.max(0, Number((ts - offsetSec).toFixed(3))),
        text,
      });
    }
  }

  cues.sort((a, b) => a.timeSec - b.timeSec);
  return cues;
}

/**
 * Returns the index of the active lyric cue for the given playback time, or -1 if before the first cue.
 */
export function findActiveLrcIndex(cues: LrcCue[], currentSec: number): number {
  if (!Array.isArray(cues) || cues.length === 0 || !Number.isFinite(currentSec) || currentSec < 0) {
    return -1;
  }
  let lo = 0;
  let hi = cues.length - 1;
  let best = -1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    if (cues[mid].timeSec <= currentSec + 0.05) {
      best = mid;
      lo = mid + 1;
    } else {
      hi = mid - 1;
    }
  }
  return best;
}

/**
 * Extracts lowercased filename stem without its final extension.
 */
export function getFileStemLower(fileName: string): string {
  const base = (fileName ?? "").trim();
  const idx = base.lastIndexOf(".");
  if (idx <= 0) {
    return base.toLowerCase();
  }
  return base.slice(0, idx).toLowerCase();
}

/**
 * Matches a same-directory `.lrc` file sharing the audio track's basename (case-insensitive).
 */
export function findMatchingLrcFile<T extends MinimalNamedFile>(
  audioFile: MinimalNamedFile | null | undefined,
  dirFiles: T[] | null | undefined,
): T | null {
  if (!audioFile?.name || !Array.isArray(dirFiles) || dirFiles.length === 0) {
    return null;
  }
  const stem = getFileStemLower(audioFile.name);
  if (!stem) {
    return null;
  }
  for (const f of dirFiles) {
    const name = (f?.name ?? "").trim();
    if (!name.toLowerCase().endsWith(".lrc")) {
      continue;
    }
    if (getFileStemLower(name) === stem) {
      return f;
    }
  }
  return null;
}

/**
 * Normalizes playback rate to one of the supported presets (defaults to 1.0).
 */
export function normalizePlaybackRate(raw: unknown): AudioPlaybackRate {
  const num = Number(raw);
  if (!Number.isFinite(num)) {
    return 1.0;
  }
  for (const preset of AUDIO_PLAYBACK_RATES) {
    if (Math.abs(preset - num) < 0.01) {
      return preset;
    }
  }
  return 1.0;
}

/**
 * Resolves resume playback position for audio/podcasts:
 * restarts from 0 when >95% finished or below minimum threshold.
 */
export function resolveAudioResumeSeconds(
  record: AudioResumeInput | null | undefined,
  liveDurationSec?: number,
): AudioResumeResolution {
  if (!record || record.kind !== "audio") {
    return { resumeSec: 0, shouldResume: false, restartedFromEnd: false };
  }
  const pos = Number(record.positionSec ?? 0);
  if (!Number.isFinite(pos) || pos <= 0) {
    return { resumeSec: 0, shouldResume: false, restartedFromEnd: false };
  }
  const effectiveDuration =
    liveDurationSec && Number.isFinite(liveDurationSec) && liveDurationSec > 0
      ? liveDurationSec
      : Number(record.durationSec ?? 0);

  const ratio = effectiveDuration > 0 ? pos / effectiveDuration : Number(record.percent ?? 0) / 100;
  if (ratio > AUDIO_FINISHED_THRESHOLD || Number(record.percent ?? 0) > 95) {
    return { resumeSec: 0, shouldResume: false, restartedFromEnd: true };
  }
  if (pos < AUDIO_RESUME_MIN_SEC) {
    return { resumeSec: 0, shouldResume: false, restartedFromEnd: false };
  }
  const clamped = effectiveDuration > 0 ? Math.min(pos, Math.max(0, effectiveDuration - 1)) : pos;
  return {
    resumeSec: Number(clamped.toFixed(1)),
    shouldResume: clamped >= AUDIO_RESUME_MIN_SEC,
    restartedFromEnd: false,
  };
}

/**
 * Computes the next or previous queue index across list_repeat, single_repeat, and shuffle modes.
 */
export function computeNextQueueIndex(
  currentIndex: number,
  queueLength: number,
  loopMode: number,
  isNext: boolean,
  history: number[] = [],
  randomFn: () => number = Math.random,
): number {
  if (queueLength <= 0) {
    return 0;
  }
  const safeCurrent = Math.max(0, Math.min(queueLength - 1, currentIndex));
  if (queueLength === 1 || loopMode === AudioLoopMode.single_repeat) {
    return safeCurrent;
  }
  if (loopMode === AudioLoopMode.shuffle) {
    if (isNext) {
      let next = Math.floor(randomFn() * queueLength) % queueLength;
      if (next === safeCurrent) {
        next = (safeCurrent + 1) % queueLength;
      }
      return next;
    }
    if (history.length > 0) {
      const prev = history[history.length - 1];
      if (prev >= 0 && prev < queueLength) {
        return prev;
      }
    }
    return (safeCurrent - 1 + queueLength) % queueLength;
  }
  return isNext
    ? (safeCurrent + 1) % queueLength
    : (safeCurrent - 1 + queueLength) % queueLength;
}

/**
 * Clamps relative seek (e.g. -15s / +15s) inside [0, duration].
 */
export function clampSeekTime(currentSec: number, deltaSec: number, durationSec: number): number {
  const base = Number.isFinite(currentSec) ? currentSec : 0;
  const target = base + (Number.isFinite(deltaSec) ? deltaSec : 0);
  if (!Number.isFinite(durationSec) || durationSec <= 0) {
    return Math.max(0, target);
  }
  return Math.max(0, Math.min(durationSec, target));
}

/**
 * Returns the Unix ms deadline for a minute-based sleep timer, or null for off / track_end.
 */
export function resolveSleepTimerDeadline(mode: SleepTimerMode, nowMs: number = Date.now()): number | null {
  switch (mode) {
    case "15":
      return nowMs + 15 * 60 * 1000;
    case "30":
      return nowMs + 30 * 60 * 1000;
    case "60":
      return nowMs + 60 * 60 * 1000;
    default:
      return null;
  }
}

/**
 * Returns remaining milliseconds on a countdown sleep timer (0 when expired or null).
 */
export function getSleepTimerRemainingMs(deadlineMs: number | null, nowMs: number = Date.now()): number {
  if (deadlineMs === null || !Number.isFinite(deadlineMs)) {
    return 0;
  }
  return Math.max(0, deadlineMs - nowMs);
}

/**
 * Formats playback duration/position as MM:SS or H:MM:SS.
 */
export function formatAudioTime(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) {
    return "00:00";
  }
  const whole = Math.floor(seconds);
  const h = Math.floor(whole / 3600);
  const m = Math.floor((whole % 3600) / 60);
  const s = whole % 60;
  if (h > 0) {
    return `${h}:${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
  }
  return `${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
}

/**
 * Formats sleep timer countdown label concisely for the mini bar pill.
 */
export function formatSleepTimerRemaining(mode: SleepTimerMode, deadlineMs: number | null, nowMs: number = Date.now()): string | null {
  if (mode === "off") return null;
  if (mode === "track_end") return "END";
  const ms = getSleepTimerRemainingMs(deadlineMs, nowMs);
  if (ms <= 0) return null;
  return formatAudioTime(Math.ceil(ms / 1000));
}

/**
 * Checks whether a sleep timer should stop playback on tick or track end.
 */
export function shouldTriggerSleepTimer(
  mode: SleepTimerMode,
  deadlineMs: number | null,
  event: "tick" | "track_ended",
  nowMs: number = Date.now(),
): boolean {
  if (mode === "off") return false;
  if (event === "track_ended") {
    return mode === "track_end";
  }
  if (deadlineMs === null) return false;
  return nowMs >= deadlineMs;
}
