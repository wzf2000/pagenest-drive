import assert from "node:assert/strict";
import test from "node:test";
import {
  AUDIO_PLAYBACK_RATES,
  AudioLoopMode,
  clampSeekTime,
  computeNextQueueIndex,
  findActiveLrcIndex,
  findMatchingLrcFile,
  formatAudioTime,
  formatSleepTimerRemaining,
  normalizePlaybackRate,
  parseLRC,
  resolveAudioResumeSeconds,
  resolveSleepTimerDeadline,
  shouldTriggerSleepTimer,
} from "./audioPlayerLogic.ts";

test("parseLRC handles multi-timestamps, metadata, milliseconds, and offset", () => {
  const raw = [
    "[ti:Morning Podcast]",
    "[ar:PageNest]",
    "[offset:500]",
    "[00:02.00]Intro music",
    "[00:10.50][00:30.250]Chorus line",
    "[00:20.00]",
    "[00:15.00]Second verse",
  ].join("\n");

  const cues = parseLRC(raw);
  assert.equal(cues.length, 4);
  assert.deepEqual(
    cues.map((c) => c.text),
    ["Intro music", "Chorus line", "Second verse", "Chorus line"],
  );
  assert.equal(cues[0].timeSec, 1.5);
  assert.equal(cues[1].timeSec, 10.0);
  assert.equal(cues[2].timeSec, 14.5);
  assert.equal(cues[3].timeSec, 29.75);

  assert.equal(findActiveLrcIndex(cues, 0.5), -1);
  assert.equal(findActiveLrcIndex(cues, 1.5), 0);
  assert.equal(findActiveLrcIndex(cues, 12.0), 1);
  assert.equal(findActiveLrcIndex(cues, 40.0), 3);
});

test("findMatchingLrcFile matches case-insensitive basename", () => {
  const files = [
    { id: "1", name: "Episode-01.mp3" },
    { id: "2", name: "episode-01.LRC" },
    { id: "3", name: "Episode-02.mp3" },
  ];
  assert.equal(findMatchingLrcFile(files[0], files)?.id, "2");
  assert.equal(findMatchingLrcFile(files[2], files), null);
});

test("resolveAudioResumeSeconds resumes mid-track and restarts past 95%", () => {
  assert.deepEqual(
    resolveAudioResumeSeconds({ kind: "audio", positionSec: 120, durationSec: 600, percent: 20 }),
    { resumeSec: 120, shouldResume: true, restartedFromEnd: false },
  );
  assert.deepEqual(
    resolveAudioResumeSeconds({ kind: "audio", positionSec: 580, durationSec: 600, percent: 97 }),
    { resumeSec: 0, shouldResume: false, restartedFromEnd: true },
  );
  assert.deepEqual(
    resolveAudioResumeSeconds({ kind: "audio", positionSec: 1.2, durationSec: 600, percent: 0 }),
    { resumeSec: 0, shouldResume: false, restartedFromEnd: false },
  );
  assert.deepEqual(
    resolveAudioResumeSeconds({ kind: "video", positionSec: 120, durationSec: 600, percent: 20 }),
    { resumeSec: 0, shouldResume: false, restartedFromEnd: false },
  );
});

test("queue navigation supports list repeat, single repeat, and shuffle", () => {
  assert.equal(computeNextQueueIndex(2, 3, AudioLoopMode.list_repeat, true), 0);
  assert.equal(computeNextQueueIndex(0, 3, AudioLoopMode.list_repeat, false), 2);
  assert.equal(computeNextQueueIndex(1, 3, AudioLoopMode.single_repeat, true), 1);
  // Shuffle avoids repeating current track when queueLength > 1.
  assert.equal(computeNextQueueIndex(1, 3, AudioLoopMode.shuffle, true, [], () => 0.4), 2);
  // Shuffle prev pops history.
  assert.equal(computeNextQueueIndex(2, 3, AudioLoopMode.shuffle, false, [0, 1]), 1);
});

test("playback rate presets, skip clamping, formatting, and sleep timer", () => {
  assert.deepEqual(AUDIO_PLAYBACK_RATES, [0.75, 1.0, 1.25, 1.5, 1.75, 2.0]);
  assert.equal(normalizePlaybackRate(1.5), 1.5);
  assert.equal(normalizePlaybackRate("1.75"), 1.75);
  assert.equal(normalizePlaybackRate(3.0), 1.0);

  assert.equal(clampSeekTime(10, -15, 100), 0);
  assert.equal(clampSeekTime(95, 15, 100), 100);
  assert.equal(clampSeekTime(30, 15, 100), 45);

  assert.equal(formatAudioTime(0), "00:00");
  assert.equal(formatAudioTime(125), "02:05");
  assert.equal(formatAudioTime(3725), "1:02:05");

  const start = 1_000_000;
  const dl15 = resolveSleepTimerDeadline("15", start);
  assert.equal(dl15, start + 15 * 60 * 1000);
  assert.equal(formatSleepTimerRemaining("15", dl15, start + 5_000), "14:55");
  assert.equal(shouldTriggerSleepTimer("15", dl15, "tick", start + 5_000), false);
  assert.equal(shouldTriggerSleepTimer("15", dl15, "tick", dl15), true);
  assert.equal(shouldTriggerSleepTimer("track_end", null, "track_ended", start), true);
  assert.equal(shouldTriggerSleepTimer("track_end", null, "tick", start), false);
  assert.equal(formatSleepTimerRemaining("track_end", null, start), "END");
});
