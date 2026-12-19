import assert from "node:assert/strict";
import test from "node:test";
import {
  buildLifecyclePayload,
  DEFAULT_LIFECYCLE_DRAFT,
  formatLifecycleBytes,
  formatRuleFilterSummary,
  parseExtensionsInput,
  validateCronInput,
  validateLifecycleDraft,
} from "./lifecycleLogic.ts";

test("parseExtensionsInput normalizes dots, case, and duplicates", () => {
  assert.deepEqual(parseExtensionsInput(".MP4, raw, mp4  .Zip"), ["mp4", "raw", "zip"]);
});

test("validateCronInput accepts empty or 5-field cron", () => {
  assert.equal(validateCronInput(""), true);
  assert.equal(validateCronInput("0 3 * * *"), true);
  assert.equal(validateCronInput("*/15 0-6 1,15 * *"), true);
  assert.equal(validateCronInput("0 3 * *"), false);
  assert.equal(validateCronInput("daily"), false);
});

test("validateLifecycleDraft guards /vault and required target policy", () => {
  assert.equal(validateLifecycleDraft(DEFAULT_LIFECYCLE_DRAFT), "name_required");
  assert.equal(
    validateLifecycleDraft({
      ...DEFAULT_LIFECYCLE_DRAFT,
      name: "Bad vault",
      filter: { ...DEFAULT_LIFECYCLE_DRAFT.filter, path_prefix: "/vault/docs" },
    }),
    "protected_prefix",
  );
  assert.equal(
    validateLifecycleDraft({
      ...DEFAULT_LIFECYCLE_DRAFT,
      name: "Migrate cold",
      rule_type: "storage_tier_migrate",
    }),
    "target_policy_required",
  );
  assert.equal(
    validateLifecycleDraft({
      ...DEFAULT_LIFECYCLE_DRAFT,
      name: "Migrate cold",
      rule_type: "storage_tier_migrate",
      filter: { ...DEFAULT_LIFECYCLE_DRAFT.filter, target_policy_id: "2" },
    }),
    null,
  );
});

test("buildLifecyclePayload constructs clean API body and formats bytes/summary", () => {
  const payload = buildLifecyclePayload({
    name: "Archive raw media",
    enabled: true,
    rule_type: "storage_tier_migrate",
    schedule_cron: "0 2 * * 0",
    filter: {
      older_than_days: "90",
      path_prefix: "Media",
      extensions_text: ".raw, dng",
      min_size_mb: "10",
      target_policy_id: "3",
      include_exhausted_shares: false,
      batch_limit: "50",
    },
  });
  assert.equal(payload.filter.path_prefix, "/Media");
  assert.equal(payload.filter.min_size_bytes, 10 * 1024 * 1024);
  assert.deepEqual(payload.filter.extensions, ["raw", "dng"]);
  assert.equal(payload.filter.target_policy_id, 3);
  assert.equal(formatLifecycleBytes(1536), "1.5 KB");
  assert.equal(
    formatRuleFilterSummary(
      "storage_tier_migrate",
      payload.filter,
      { 3: "Cold Disk" },
    ),
    "> 90d · /Media · .raw, .dng · >= 10.0 MB · → Cold Disk",
  );
});
