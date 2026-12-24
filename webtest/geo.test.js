import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import * as g from "../web/js/geo.js";

const inRange = (lines) =>
  lines.flat().every(([x, y]) => x >= -180 && x <= 180 && y >= -90 && y <= 90);

test("densify keeps the ends and limits the step", () => {
  assert.deepEqual(g.densify([[0, 0], [2, 0]], 1), [[0, 0], [1, 0], [2, 0]]);
  assert.deepEqual(g.densify([[0, 0], [0.5, 0.5]], 1), [[0, 0], [0.5, 0.5]]);
});

test("the bundled coastline parses and is in range", () => {
  const file = new URL("../web/data/ne_110m_coastline.geojson", import.meta.url);
  const lines = g.linesFromGeoJSON(JSON.parse(readFileSync(file)));
  assert.ok(lines.length > 100);
  assert.ok(lines.every((l) => l.length >= 2));
  assert.ok(inRange(lines));
});

test("gridStep gets finer closer in", () => {
  assert.equal(g.gridStep(180), 15);
  assert.equal(g.gridStep(60), 5);
  assert.equal(g.gridStep(10), 1);
  assert.equal(g.gridStep(0.001), 0.01);
});

test("globalGrid is in range", () => assert.ok(inRange(g.globalGrid())));

test("localGrid covers the view and skips global lines", () => {
  const lines = g.localGrid({ west: 13.5, east: 17.5, south: 43.5, north: 46.5 }, 1);
  const meridians = lines.filter((l) => l[0][0] === l[1][0]).map((l) => l[0][0]);
  assert.deepEqual(meridians, [12, 13, 14, 16, 17, 18, 19]);
  assert.ok(!lines.some((l) => l[0][1] === 45 && l[1][1] === 45));
});

test("localGrid handles the date line and the poles", () => {
  const lines = g.localGrid({ west: 178, east: -178, south: 86, north: 90 }, 1);
  assert.ok(lines.length > 0);
  assert.ok(inRange(lines));
  assert.ok(lines.every((l) => l.every((p, i) => !i || Math.abs(p[0] - l[i - 1][0]) <= 1.001)));
});

test("localGrid is empty when not needed or absurdly dense", () => {
  assert.deepEqual(g.localGrid({ west: -180, east: 180, south: -90, north: 90 }, 15), []);
  assert.deepEqual(g.localGrid({ west: -180, east: 180, south: -90, north: 90 }, 0.01), []);
});

test("twinShift finds flags reaching over the date line", () => {
  assert.equal(g.twinShift(0, "Rome", 5), 0);
  assert.equal(g.twinShift(170, "Suva", 5), -50);
  assert.equal(g.twinShift(170, "Suva", 50), 0); // zoomed in, it is far away
  assert.equal(g.twinShift(170, "A much longer name", 25), -250);
  assert.equal(g.twinShift(-179, "Suva", 5), 5); // the dot at the foot of the pole
  assert.equal(g.twinShift(-170, "Suva", 5), 0);
  assert.ok(g.twinShift(180, "Suva", 5) < 0 && g.twinShift(-180, "Suva", 5) > 0);
});
