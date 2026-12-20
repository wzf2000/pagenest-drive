import assert from "node:assert/strict";
import test from "node:test";
import {
  filterDiffModules,
  formatDiffValue,
  formatSnapshotBytes,
  MAX_SNAPSHOT_FILE_BYTES,
  validateSnapshotJsonInput,
} from "./backupLogic.ts";

test("validateSnapshotJsonInput enforces format, schema_version, and 5 MiB size limit", () => {
  assert.deepEqual(validateSnapshotJsonInput(""), { ok: false, error: "empty" });
  assert.deepEqual(validateSnapshotJsonInput("{}", MAX_SNAPSHOT_FILE_BYTES + 1), { ok: false, error: "too_large" });
  assert.deepEqual(validateSnapshotJsonInput("{not json"), { ok: false, error: "invalid_json" });
  assert.deepEqual(validateSnapshotJsonInput('{"snapshot_format":2}'), { ok: false, error: "invalid_format" });
  assert.deepEqual(validateSnapshotJsonInput('{"snapshot_format":1}'), { ok: false, error: "missing_schema" });

  const ok = validateSnapshotJsonInput(
    JSON.stringify({
      snapshot_format: 1,
      schema_version: "milestone-11a",
      exported_at: "2026-12-20T00:00:00Z",
    }),
  );
  assert.equal(ok.ok, true);
  assert.equal(ok.schemaVersion, "milestone-11a");
});

test("filterDiffModules and formatters work cleanly", () => {
  const mods = [
    {
      module: "site_settings",
      added: 1,
      modified: 1,
      removed: 0,
      unchanged: 3,
      items: [
        { key: "k1", label: "k1", change: "added", fields: [{ field: "value", after: "v1" }] },
        { key: "k2", label: "k2", change: "modified", fields: [{ field: "value", before: "a", after: "b" }] },
      ],
    },
    {
      module: "storage_policies",
      added: 0,
      modified: 0,
      removed: 1,
      unchanged: 0,
      items: [{ key: "2", label: "Archive", change: "removed" }],
    },
  ];

  const allAdded = filterDiffModules(mods, "all", "added");
  assert.equal(allAdded.length, 1);
  assert.equal(allAdded[0].items[0].key, "k1");

  const onlyPolicies = filterDiffModules(mods, "storage_policies", "removed");
  assert.equal(onlyPolicies.length, 1);
  assert.equal(onlyPolicies[0].items[0].label, "Archive");

  assert.equal(formatDiffValue(null), "—");
  assert.equal(formatDiffValue(true), "true");
  assert.equal(formatDiffValue({ redacted: true }), '{"redacted":true}');
  assert.equal(formatSnapshotBytes(1024 * 1024 * 3.2), "3.2 MB");
});
