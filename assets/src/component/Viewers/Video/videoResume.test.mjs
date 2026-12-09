import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import ts from "typescript";

function loadTsExports(relPath) {
  const fullPath = path.resolve(relPath);
  const src = fs.readFileSync(fullPath, "utf8");
  const transpiled = ts.transpileModule(src, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2020,
    },
    fileName: fullPath,
  }).outputText;

  const mod = { exports: {} };
  const fn = new Function("exports", "require", "module", transpiled);
  fn(mod.exports, () => ({}), mod);
  return mod.exports;
}

test("resolveVideoResumeSeconds restores mid-video position and restarts when >95% finished", () => {
  const { resolveVideoResumeSeconds, formatPlaybackTimestamp } = loadTsExports(
    "assets/src/component/Viewers/Video/videoResume.ts",
  );

  assert.equal(formatPlaybackTimestamp(0), "00:00");
  assert.equal(formatPlaybackTimestamp(145), "02:25");
  assert.equal(formatPlaybackTimestamp(3665), "1:01:05");

  assert.deepEqual(resolveVideoResumeSeconds(null, 300), {
    resumeSec: 0,
    shouldPrompt: false,
    restartedFromEnd: false,
  });

  // Below 2s threshold -> start from 0 cleanly without noisy banner.
  assert.deepEqual(
    resolveVideoResumeSeconds({ kind: "video", positionSec: 1.5, durationSec: 300, percent: 1 }, 300),
    { resumeSec: 0, shouldPrompt: false, restartedFromEnd: false },
  );

  // Mid-video -> resumes cleanly.
  assert.deepEqual(
    resolveVideoResumeSeconds({ kind: "video", positionSec: 142.4, durationSec: 300, percent: 47 }, 300),
    { resumeSec: 142.4, shouldPrompt: true, restartedFromEnd: false },
  );

  // >95% near the end -> starts from 0 automatically.
  assert.deepEqual(
    resolveVideoResumeSeconds({ kind: "video", positionSec: 289, durationSec: 300, percent: 96 }, 300),
    { resumeSec: 0, shouldPrompt: false, restartedFromEnd: true },
  );
  assert.deepEqual(
    resolveVideoResumeSeconds({ kind: "video", positionSec: 96, durationSec: 100, percent: 95 }, 100),
    { resumeSec: 0, shouldPrompt: false, restartedFromEnd: true },
  );
});
