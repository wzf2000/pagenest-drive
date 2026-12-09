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

test("convertSrtToVtt normalizes BOM, commas, and multi-line cues", () => {
  const { convertSubtitleToVtt } = loadTsExports("assets/src/component/Viewers/Video/subtitles.ts");

  const srt = [
    "\uFEFF1",
    "00:00:01,200 --> 00:00:04,500",
    "Hello <i>PageNest</i>!",
    "Second line",
    "",
    "2",
    "01:05,50 --> 01:08,100",
    "<script>alert(1)</script>Safe cue",
  ].join("\r\n");

  const vtt = convertSubtitleToVtt(srt, "srt");
  assert.ok(vtt.startsWith("WEBVTT\n\n"));
  assert.ok(vtt.includes("00:00:01.200 --> 00:00:04.500\nHello <i>PageNest</i>!\nSecond line"));
  assert.ok(vtt.includes("00:01:05.500 --> 00:01:08.100\nalert(1)Safe cue"));
  assert.ok(!vtt.includes("<script>"));
});

test("convertAssToVtt parses dynamic Format columns, strips override tags, and sorts cues", () => {
  const { convertSubtitleToVtt } = loadTsExports("assets/src/component/Viewers/Video/subtitles.ts");

  const ass = [
    "[Script Info]",
    "Title: Test",
    "",
    "[Events]",
    "Format: Start, End, Style, Text",
    "Dialogue: 0:00:10.50,0:00:12.75,Default,{\\an8\\pos(320,50)}Second, with comma\\NNext line",
    "Dialogue: 0:00:02.05,0:00:05.00,Default,{\\i1}First{\\i0} line{\\c&HFFFFFF&}",
    "Dialogue: 0:00:15.00,0:00:16.00,Default,{\\p1}m 0 0 l 10 10{\\p0}",
  ].join("\n");

  const vtt = convertSubtitleToVtt(ass, "ass");
  assert.ok(vtt.startsWith("WEBVTT\n\n"));
  const firstIdx = vtt.indexOf("00:00:02.050 --> 00:00:05.000\n<i>First</i> line");
  const secondIdx = vtt.indexOf("00:00:10.500 --> 00:00:12.750\nSecond, with comma\nNext line");
  assert.ok(firstIdx > 0);
  assert.ok(secondIdx > firstIdx, "cues must be sorted chronologically");
  assert.ok(!vtt.includes("m 0 0 l 10 10"), "vector drawing lines must be skipped");
});

test("matchSiblingSubtitles matches exact/prefix tracks in same directory and respects UI language", () => {
  const { matchSiblingSubtitles, pickPreferredSubtitle } = loadTsExports(
    "assets/src/component/Viewers/Video/subtitles.ts",
  );

  const video = { name: "lecture_01.mp4", path: "cloudreve://my/Videos/lecture_01.mp4" };
  const folderFiles = [
    { id: "v1", name: "lecture_01.mp4", path: "cloudreve://my/Videos/lecture_01.mp4" },
    { id: "s_other_dir", name: "lecture_01.srt", path: "cloudreve://my/Archive/lecture_01.srt" },
    { id: "s_unrelated", name: "other_video.vtt", path: "cloudreve://my/Videos/other_video.vtt" },
    { id: "s_en", name: "lecture_01.en.srt", path: "cloudreve://my/Videos/lecture_01.en.srt" },
    { id: "s_zh", name: "lecture_01.zh-CN.ass", path: "cloudreve://my/Videos/lecture_01.zh-CN.ass" },
    { id: "s_exact", name: "lecture_01.srt", path: "cloudreve://my/Videos/lecture_01.srt" },
  ];

  const tracks = matchSiblingSubtitles(video, folderFiles);
  assert.equal(tracks.length, 4);
  assert.equal(tracks[0].file.id, "s_exact");
  assert.equal(tracks[0].matchKind, "exact");
  assert.equal(tracks[1].matchKind, "prefix");
  assert.equal(tracks[2].matchKind, "prefix");
  assert.equal(tracks[3].file.id, "s_unrelated");
  assert.equal(tracks[3].matchKind, "folder");

  const preferredZh = pickPreferredSubtitle(tracks, "zh-CN");
  assert.equal(preferredZh.file.id, "s_zh");

  const preferredEn = pickPreferredSubtitle(tracks, "en-US");
  assert.equal(preferredEn.file.id, "s_en");

  // Unrelated subtitles in folder are never auto-mounted without exact/prefix match.
  const onlyUnrelated = matchSiblingSubtitles(video, [folderFiles[2]]);
  assert.equal(pickPreferredSubtitle(onlyUnrelated, "en-US"), null);
});
