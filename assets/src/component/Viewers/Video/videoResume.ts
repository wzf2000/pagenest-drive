import type { ReadingProgressRecord } from "../readingProgress.ts";

export const VIDEO_RESUME_MIN_SEC = 2;
export const VIDEO_FINISHED_THRESHOLD = 0.95;

export interface VideoResumeResolution {
  resumeSec: number;
  shouldPrompt: boolean;
  restartedFromEnd: boolean;
}

/**
 * Formats seconds as MM:SS or H:MM:SS for player resume notices.
 */
export function formatPlaybackTimestamp(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) {
    return "00:00";
  }
  const whole = Math.floor(seconds);
  const hrs = Math.floor(whole / 3600);
  const mins = Math.floor((whole % 3600) / 60);
  const secs = whole % 60;
  if (hrs > 0) {
    return `${hrs}:${String(mins).padStart(2, "0")}:${String(secs).padStart(2, "0")}`;
  }
  return `${String(mins).padStart(2, "0")}:${String(secs).padStart(2, "0")}`;
}

/**
 * Resolves whether a video should resume at a saved second or restart from 0
 * when playback exceeded 95% (near the end).
 */
export function resolveVideoResumeSeconds(
  record: Pick<ReadingProgressRecord, "kind" | "positionSec" | "durationSec" | "percent"> | null | undefined,
  liveDurationSec?: number,
): VideoResumeResolution {
  if (!record || record.kind !== "video") {
    return { resumeSec: 0, shouldPrompt: false, restartedFromEnd: false };
  }
  const pos = Number(record.positionSec ?? 0);
  if (!Number.isFinite(pos) || pos <= 0) {
    return { resumeSec: 0, shouldPrompt: false, restartedFromEnd: false };
  }

  const effectiveDuration =
    liveDurationSec && Number.isFinite(liveDurationSec) && liveDurationSec > 0
      ? liveDurationSec
      : Number(record.durationSec ?? 0);

  const ratio = effectiveDuration > 0 ? pos / effectiveDuration : Number(record.percent ?? 0) / 100;
  if (ratio > VIDEO_FINISHED_THRESHOLD || Number(record.percent ?? 0) > 95) {
    return { resumeSec: 0, shouldPrompt: false, restartedFromEnd: true };
  }

  if (pos < VIDEO_RESUME_MIN_SEC) {
    return { resumeSec: 0, shouldPrompt: false, restartedFromEnd: false };
  }

  const clampedPos =
    effectiveDuration > 0 ? Math.min(pos, Math.max(0, effectiveDuration - 1)) : pos;
  return {
    resumeSec: Number(clampedPos.toFixed(1)),
    shouldPrompt: clampedPos >= VIDEO_RESUME_MIN_SEC,
    restartedFromEnd: false,
  };
}
