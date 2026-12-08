import assert from "node:assert/strict";
import test from "node:test";
import { ossSigningRegionPattern } from "./ossSigningRegion.ts";

test("OSS admin input permits lowercase region IDs with optional surrounding whitespace", () => {
  const pattern = new RegExp(`^(?:${ossSigningRegionPattern})$`, "v");
  for (const value of ["a", "0", "cn-hangzhou", "us-west-1", " cn-hangzhou ", "a".repeat(63)]) {
    assert.match(value, pattern);
  }
  for (const value of [
    "",
    " ",
    "CN-HANGZHOU",
    "cn_hangzhou",
    "-cn",
    "cn-",
    "cn hangzhou",
    "a".repeat(64),
    "https://oss-cn-hangzhou.aliyuncs.com",
  ]) {
    assert.doesNotMatch(value, pattern);
  }
});
