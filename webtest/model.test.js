import test from "node:test";
import assert from "node:assert/strict";
import * as m from "../web/js/model.js";

// Trips/            (f1)
//   Europe/         (f2)
//     Capitals      (s1): Paris (p), Rome (r)
//   Beaches         (s2, hidden): Flag 10 (b10), flag 9 (b9)
// Archive/          (f3)
// Loose             (s3)
const doc = () => ({
  folders: [
    { id: "f1", name: "Trips", parentId: "" },
    { id: "f2", name: "Europe", parentId: "f1" },
    { id: "f3", name: "archive", parentId: "" },
  ],
  sets: [
    { id: "s1", name: "Capitals", folderId: "f2", visible: true, color: "#111111" },
    { id: "s2", name: "Beaches", folderId: "f1", visible: false, color: "#222222" },
    { id: "s3", name: "Loose", folderId: "", visible: true, color: "#333333" },
  ],
  flags: [
    { id: "r", name: "Rome", setId: "s1", lat: 41.9, lon: 12.5 },
    { id: "p", name: "Paris", setId: "s1", lat: 48.9, lon: 2.35 },
    { id: "b10", name: "Flag 10", setId: "s2", lat: 1, lon: 1 },
    { id: "b9", name: "flag 9", setId: "s2", lat: 2, lon: 2 },
  ],
});
const ids = (rows) => rows.map((r) => "  ".repeat(r.depth) + r.node.id);

test("tree is nested, folders first, natural name order", () => {
  assert.deepEqual(ids(m.visibleRows(m.buildTree(doc()), new Set())), [
    "f3", "f1", "  f2", "    s1", "      p", "      r", "  s2", "    b9", "    b10", "s3",
  ]);
});

test("collapsed nodes hide their contents only", () => {
  const rows = m.visibleRows(m.buildTree(doc()), new Set(["f2", "s2"]));
  assert.deepEqual(ids(rows), ["f3", "f1", "  f2", "  s2", "s3"]);
  assert.equal(rows[2].open, false);
});

test("find and ancestors", () => {
  assert.equal(m.find(doc(), "p").kind, "flag");
  assert.equal(m.find(doc(), "s1").parentId, "f2");
  assert.equal(m.find(doc(), "nope"), null);
  assert.deepEqual(m.ancestors(doc(), "p"), ["s1", "f2", "f1"]);
  assert.deepEqual(m.ancestors(doc(), "s3"), []);
});

test("canMove allows only sensible places", () => {
  const d = doc();
  const cases = [
    ["p", "s2", true], ["p", "s1", false], ["p", "f1", false], ["p", "", false],
    ["s1", "f3", true], ["s1", "", true], ["s1", "f2", false], ["s1", "s2", false],
    ["f2", "", true], ["f2", "f3", true], ["f1", "f2", false], ["f1", "f1", false],
    ["f1", "", false], ["f1", "s3", false], ["nope", "", false], ["p", "nope", false],
  ];
  for (const [id, target, want] of cases) {
    assert.equal(m.canMove(d, id, target), want, `${id} -> "${target}"`);
  }
});

test("moveTargets lists full paths", () => {
  assert.deepEqual(m.moveTargets(doc(), "p").map((t) => t.label), ["Loose", "Trips / Beaches"]);
  assert.deepEqual(m.moveTargets(doc(), "f2").map((t) => t.label), ["Top level", "archive"]);
});

test("targets for new items follow the selection", () => {
  const d = doc();
  assert.equal(m.targetSet(d, "s2", "s1"), "s2");
  assert.equal(m.targetSet(d, "p", ""), "s1");
  assert.equal(m.targetSet(d, "f1", "s3"), "s3");
  assert.equal(m.targetSet(d, "", "deleted"), "s2"); // first by name
  assert.equal(m.targetSet(m.emptyDoc(), "", ""), "");
  assert.equal(m.targetFolder(d, "f3"), "f3");
  assert.equal(m.targetFolder(d, "p"), "f2");
  assert.equal(m.targetFolder(d, "s3"), "");
  assert.equal(m.targetFolder(d, ""), "");
});

test("uniqueName", () => {
  assert.equal(m.uniqueName([], "Flag"), "Flag");
  assert.equal(m.uniqueName(["Flag", "Flag 2"], "Flag"), "Flag 3");
});

test("selectionAfterDelete prefers siblings, then the parent", () => {
  const tree = m.buildTree(doc());
  assert.equal(m.selectionAfterDelete(tree, "p"), "r");
  assert.equal(m.selectionAfterDelete(tree, "r"), "p");
  assert.equal(m.selectionAfterDelete(tree, "s1"), "f2");
  assert.equal(m.selectionAfterDelete(tree, "nope"), "");
});

test("only flags of visible sets are drawn, in the set colour", () => {
  assert.deepEqual(m.flagsToDraw(doc()).map((f) => [f.id, f.color]), [["r", "#111111"], ["p", "#111111"]]);
});

test("describeItems", () => {
  const n = (k) => Array(k).fill({});
  assert.equal(m.describeItems({ folders: n(1), sets: n(2), flags: n(3) }), "1 folder, 2 sets and 3 flags");
  assert.equal(m.describeItems({ folders: [], sets: n(1), flags: [] }), "1 set");
});

test("parseCoordinate", () => {
  const cases = [
    ["48.8584", "lat", 48.8584], [" -33.9 ", "lat", -33.9], ["33.9 S", "lat", -33.9],
    ["2.29° e", "lon", 2.29], ["\u221212", "lon", -12], ["90", "lat", 90], ["90.01", "lat", null],
    ["180", "lon", 180], ["-180.5", "lon", null], ["12 E", "lat", null], ["-12 S", "lat", null],
    ["", "lat", null], ["abc", "lat", null], ["1e1", "lat", null], ["1,5", "lat", null], [".5", "lat", 0.5],
  ];
  for (const [text, axis, want] of cases) assert.equal(m.parseCoordinate(text, axis), want, text);
  assert.ok(Object.is(m.parseCoordinate("-0", "lat"), 0));
});

test("parsePair and formatPosition", () => {
  assert.deepEqual(m.parsePair("48.8584, 2.2945"), { lat: 48.8584, lon: 2.2945 });
  assert.deepEqual(m.parsePair("33.9 S; 18.4 E"), { lat: -33.9, lon: 18.4 });
  assert.equal(m.parsePair("48.8"), null);
  assert.equal(m.parsePair("95, 10"), null);
  assert.equal(m.parsePair("1, 2, 3"), null); // a third number is a mistake, not ignored
  assert.equal(m.parsePair("1; 2; 3"), null);
  assert.equal(m.formatPosition({ lat: -33.9, lon: 18.42 }, 2), "33.90° S, 18.42° E");
});
