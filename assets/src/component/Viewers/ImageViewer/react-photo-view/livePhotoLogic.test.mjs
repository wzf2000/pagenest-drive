import assert from "node:assert/strict";
import test from "node:test";
import { createLivePhotoState, toggleLivePhotoPlayback } from "./livePhotoLogic.ts";

test("createLivePhotoState marks playback unavailable when video URL is empty", () => {
  const empty = createLivePhotoState("");
  assert.equal(empty.available, false);
  assert.equal(empty.playing, false);
  assert.equal(empty.videoUrl, null);
  assert.equal(toggleLivePhotoPlayback(empty, true).playing, false);
});

test("toggleLivePhotoPlayback toggles cleanly when video URL is present", () => {
  const ready = createLivePhotoState("https://example.test/live.mov");
  assert.equal(ready.available, true);
  assert.equal(ready.playing, false);
  const playing = toggleLivePhotoPlayback(ready);
  assert.equal(playing.playing, true);
  const paused = toggleLivePhotoPlayback(playing);
  assert.equal(paused.playing, false);
  assert.equal(toggleLivePhotoPlayback(paused, true).playing, true);
});
