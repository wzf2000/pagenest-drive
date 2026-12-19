import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import ts from "typescript";

function loadModule() {
  const fullPath = path.resolve("assets/src/component/FileManager/Sidebar/commentsLogic.ts");
  const source = fs.readFileSync(fullPath, "utf8");
  const transpiled = ts.transpileModule(source, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2020,
    },
  }).outputText;
  const mod = { exports: {} };
  const fn = new Function("exports", "module", transpiled);
  fn(mod.exports, mod);
  return mod.exports;
}

test("formatTimestampSec formats mm:ss and hh:mm:ss cleanly", () => {
  const { formatTimestampSec } = loadModule();
  assert.equal(formatTimestampSec(null), "");
  assert.equal(formatTimestampSec(-5), "");
  assert.equal(formatTimestampSec(0), "00:00");
  assert.equal(formatTimestampSec(83.9), "01:23");
  assert.equal(formatTimestampSec(3725), "1:02:05");
});

test("parseTimestampInput handles seconds, mm:ss, hh:mm:ss, and rejects invalid inputs", () => {
  const { parseTimestampInput } = loadModule();
  assert.equal(parseTimestampInput(""), null);
  assert.equal(parseTimestampInput("83.5"), 83.5);
  assert.equal(parseTimestampInput("01:23"), 83);
  assert.equal(parseTimestampInput("1:02:05"), 3725);
  assert.equal(parseTimestampInput("01:99"), null);
  assert.equal(parseTimestampInput("abc"), null);
});

test("filterCommentThreads and countUnresolvedThreads filter resolved threads accurately", () => {
  const { filterCommentThreads, countUnresolvedThreads } = loadModule();
  const threads = [
    { id: "1", resolved: false },
    { id: "2", resolved: true },
    { id: "3", resolved: false },
  ];
  assert.equal(countUnresolvedThreads(threads), 2);
  assert.deepEqual(filterCommentThreads(threads, false).map((x) => x.id), ["1", "3"]);
  assert.deepEqual(filterCommentThreads(threads, true).map((x) => x.id), ["1", "2", "3"]);
});

test("isVideoFilename and authorInitials handle edge cases", () => {
  const { isVideoFilename, authorInitials } = loadModule();
  assert.equal(isVideoFilename("cut-final.MP4"), true);
  assert.equal(isVideoFilename("notes.md"), false);
  assert.equal(authorInitials("alice"), "A");
  assert.equal(authorInitials("张三"), "张");
  assert.equal(authorInitials(""), "?");
});
