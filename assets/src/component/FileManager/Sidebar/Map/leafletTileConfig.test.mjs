import assert from "node:assert/strict";
import test from "node:test";
import { resolveLeafletTileSpec } from "./leafletTileConfig.ts";

test("resolveLeafletTileSpec returns OpenStreetMap tile config", () => {
  const spec = resolveLeafletTileSpec("openstreetmap");
  assert.ok(spec);
  assert.equal(spec.url, "https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png");
  assert.match(spec.attribution, /OpenStreetMap/);
});

test("resolveLeafletTileSpec returns Google tile variants over HTTPS", () => {
  const terrain = resolveLeafletTileSpec("google", "terrain");
  const satellite = resolveLeafletTileSpec("google", "satellite");
  const regular = resolveLeafletTileSpec("google", "regular");
  assert.equal(terrain?.url, "https://{s}.google.com/vt/lyrs=p&x={x}&y={y}&z={z}");
  assert.equal(satellite?.url, "https://{s}.google.com/vt/lyrs=s,h&x={x}&y={y}&z={z}");
  assert.equal(regular?.url, "https://{s}.google.com/vt/lyrs=m&x={x}&y={y}&z={z}");
  assert.deepEqual(regular?.subdomains, ["mt0", "mt1", "mt2", "mt3"]);
  assert.equal(resolveLeafletTileSpec("unknown"), null);
});
