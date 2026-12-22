// Pure logic for the folder/set/flag tree. No DOM, no network, no map, so it
// can be tested with "node --test". A "doc" is what GET /api/state returns:
// { folders: [{id, name, parentId}], sets: [{id, name, folderId, visible,
// color}], flags: [{id, name, setId, lat, lon}] }. "" means the top level.

export const emptyDoc = () => ({ folders: [], sets: [], flags: [] });

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });
const byName = (a, b) => collator.compare(a.name, b.name) || (a.id < b.id ? -1 : 1);

/** Finds any item. Returns { kind: "folder"|"set"|"flag", item, parentId } or null. */
export function find(doc, id) {
  let item;
  if ((item = doc.flags.find((f) => f.id === id))) return { kind: "flag", item, parentId: item.setId };
  if ((item = doc.sets.find((s) => s.id === id))) return { kind: "set", item, parentId: item.folderId };
  if ((item = doc.folders.find((f) => f.id === id))) return { kind: "folder", item, parentId: item.parentId };
  return null;
}

/** Nested nodes { kind, id, name, item, children }: folders first, then sets, each by name. */
export function buildTree(doc) {
  const group = (items, key) => {
    const groups = new Map();
    for (const item of [...items].sort(byName)) {
      if (!groups.has(item[key])) groups.set(item[key], []);
      groups.get(item[key]).push(item);
    }
    return (parent) => groups.get(parent) ?? [];
  };
  const foldersIn = group(doc.folders, "parentId");
  const setsIn = group(doc.sets, "folderId");
  const flagsIn = group(doc.flags, "setId");
  const node = (kind, item, children) => ({ kind, id: item.id, name: item.name, item, children });
  const level = (parentId) => [
    ...foldersIn(parentId).map((f) => node("folder", f, level(f.id))),
    ...setsIn(parentId).map((s) =>
      node("set", s, flagsIn(s.id).map((f) => node("flag", f, [])))),
  ];
  return level("");
}

/** The rows to show, top to bottom, skipping what is inside collapsed nodes. */
export function visibleRows(tree, collapsed) {
  const rows = [];
  const walk = (nodes, depth) => {
    for (const node of nodes) {
      const open = !collapsed.has(node.id);
      rows.push({ node, depth, open });
      if (open) walk(node.children, depth + 1);
    }
  };
  walk(tree, 0);
  return rows;
}

/** Ids of everything that contains the item, innermost first. */
export function ancestors(doc, id) {
  const result = [];
  for (let at = find(doc, id); at && at.parentId; at = find(doc, at.parentId)) {
    result.push(at.parentId);
  }
  return result;
}

/** Whether an item may be moved into targetId ("" for the top level). */
export function canMove(doc, id, targetId) {
  const source = find(doc, id);
  if (!source || targetId === source.parentId) return false;
  if (targetId === "") return source.kind !== "flag";
  const target = find(doc, targetId);
  if (!target) return false;
  if (source.kind === "flag") return target.kind === "set";
  if (target.kind !== "folder") return false;
  return source.kind === "set" || (targetId !== id && !ancestors(doc, targetId).includes(id));
}

/** Every place an item can be moved to, as { id, label } with full paths. */
export function moveTargets(doc, id) {
  const path = (target) =>
    [target, ...ancestors(doc, target)].map((x) => find(doc, x).item.name).reverse().join(" / ");
  const targets = [...doc.folders, ...doc.sets]
    .filter((t) => canMove(doc, id, t.id))
    .map((t) => ({ id: t.id, label: path(t.id) }))
    .sort((a, b) => collator.compare(a.label, b.label));
  return canMove(doc, id, "") ? [{ id: "", label: "Top level" }, ...targets] : targets;
}

/** The set new flags should go to, given the selection; "" if none is implied. */
export function targetSet(doc, selectedId, lastSetId) {
  const selected = find(doc, selectedId);
  if (selected?.kind === "set") return selected.item.id;
  if (selected?.kind === "flag") return selected.item.setId;
  if (doc.sets.some((s) => s.id === lastSetId)) return lastSetId;
  return [...doc.sets].sort(byName)[0]?.id ?? "";
}

/** The folder new folders and sets should go to, given the selection. */
export function targetFolder(doc, selectedId) {
  if (find(doc, selectedId)?.kind === "folder") return selectedId;
  return ancestors(doc, selectedId).find((id) => find(doc, id).kind === "folder") ?? "";
}

/** base, or "base 2", "base 3"... if taken. */
export function uniqueName(names, base) {
  const taken = new Set(names);
  if (!taken.has(base)) return base;
  let n = 2;
  while (taken.has(`${base} ${n}`)) n++;
  return `${base} ${n}`;
}

/** What to select once id is deleted: the next sibling, else the previous, else the parent. */
export function selectionAfterDelete(tree, id) {
  const search = (nodes, parentId) => {
    const i = nodes.findIndex((n) => n.id === id);
    if (i >= 0) return (nodes[i + 1] ?? nodes[i - 1])?.id ?? parentId;
    for (const node of nodes) {
      const found = search(node.children, node.id);
      if (found !== undefined) return found;
    }
    return undefined;
  };
  return search(tree, "") ?? "";
}

/** Flags in visible sets, with the colour of their set. */
export function flagsToDraw(doc) {
  const sets = new Map(doc.sets.filter((s) => s.visible).map((s) => [s.id, s]));
  return doc.flags
    .filter((f) => sets.has(f.setId))
    .map((f) => ({ id: f.id, name: f.name, lat: f.lat, lon: f.lon, color: sets.get(f.setId).color }));
}

/** Short summary such as "3 sets and 12 flags" of what a DELETE removed. */
export function describeItems(items) {
  const count = (n, word) => (n ? [`${n} ${word}${n === 1 ? "" : "s"}`] : []);
  return [
    ...count(items.folders.length, "folder"),
    ...count(items.sets.length, "set"),
    ...count(items.flags.length, "flag"),
  ].join(", ").replace(/, ([^,]*)$/, " and $1");
}

const limits = { lat: 90, lon: 180 };
const hemispheres = { lat: { N: 1, S: -1 }, lon: { E: 1, W: -1 } };

/**
 * Reads one coordinate in degrees: "48.85", "-33.9", "33.9 S", "2.29° E".
 * axis is "lat" or "lon". Returns a number, or null if it is not valid.
 */
export function parseCoordinate(text, axis) {
  const m = /^([+-]?\d+(?:\.\d*)?|[+-]?\.\d+)\s*°?\s*([NSEW])?$/i.exec(
    text.trim().replace("\u2212", "-"));
  if (!m) return null;
  let value = Number(m[1]);
  if (m[2]) {
    const sign = hemispheres[axis][m[2].toUpperCase()];
    if (!sign || /^[+-]/.test(m[1])) return null;
    value *= sign;
  }
  return Math.abs(value) <= limits[axis] ? value + 0 : null;
}

/** Reads "lat, lon" pasted as one text. Returns { lat, lon } or null. */
export function parsePair(text) {
  const parts = text.trim().split(/\s*[,;]\s*/);
  if (parts.length !== 2) return null;
  const lat = parseCoordinate(parts[0], "lat");
  const lon = parseCoordinate(parts[1], "lon");
  return lat === null || lon === null ? null : { lat, lon };
}

/** "48.8584° N, 2.2945° E" */
export function formatPosition({ lat, lon }, digits = 4) {
  const part = (v, plus, minus) => `${Math.abs(v).toFixed(digits)}° ${v < 0 ? minus : plus}`;
  return `${part(lat, "N", "S")}, ${part(lon, "E", "W")}`;
}
