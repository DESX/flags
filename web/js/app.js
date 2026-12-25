// Ties the tree, the map and the API together. The server is the source of
// truth: every change is sent to it, then the whole state is read back.

import { api, OfflineError } from "./api.js";
import * as model from "./model.js";
import { Tree } from "./tree.js";

const $ = (id) => document.getElementById(id);
const AUTO_SET_NAME = "My flags";

let doc = model.emptyDoc();
let selectedId = "";
let lastSetId = "";
let placing = false;
let map = null; // stays null if the browser cannot show it
const undoStack = []; // { label, run }

// ---- state ----

async function refresh() {
  const state = await api.state();
  doc = { folders: state.folders, sets: state.sets, flags: state.flags };
  if (selectedId && !model.find(doc, selectedId)) selectedId = "";
  render();
  return state;
}

function render() {
  tree.render(doc, selectedId);
  map?.setFlags(model.flagsToDraw(doc));
  map?.select(selectedId);
  const empty = !doc.folders.length && !doc.sets.length && !doc.flags.length;
  const hadFocus = $(empty ? "tree" : "empty").contains(document.activeElement);
  $("empty").hidden = !empty;
  $("tree").hidden = empty;
  if (hadFocus) focusTree();
  renderDetails();
  if (placing) renderPlacing();
}

/** The place to go when what had the focus disappears. */
function focusTree() {
  $($("tree").hidden ? "empty-add" : "tree").focus({ preventScroll: true });
}

function announce(text) {
  $("announcer").textContent = text;
}

/** Runs a change, refreshes, and shows any failure instead of throwing. */
async function change(action) {
  try {
    const result = await action();
    await refresh();
    return result ?? true;
  } catch (error) {
    toast(error.message, { sticky: error instanceof OfflineError });
    if (!(error instanceof OfflineError)) await refresh().catch(() => {});
    return null;
  }
}

function select(id, { fly = false } = {}) {
  selectedId = id;
  const found = model.find(doc, id);
  if (found?.kind === "set") lastSetId = id;
  if (found?.kind === "flag") lastSetId = found.item.setId;
  tree.expand(model.ancestors(doc, id));
  render();
  if (fly && found?.kind === "flag") map?.flyTo(found.item);
}

// ---- actions ----

async function createContainer(kind) {
  const parent = model.targetFolder(doc, selectedId);
  const names = (kind === "set" ? doc.sets : doc.folders).map((x) => x.name);
  const name = model.uniqueName(names, kind === "set" ? "New set" : "New folder");
  const key = kind === "set" ? "folderId" : "parentId";
  const created = await change(() => api.create(kind, { name, [key]: parent }));
  if (created) {
    select(created.id);
    tree.startRename(created.id, { isNew: true });
  }
}

async function rename(id, name, { isNew = false } = {}) {
  const found = model.find(doc, id);
  if (!found) return;
  const { kind, item } = found;
  // Naming something just added replaces a made-up name nobody wants back.
  if ((await change(() => api.update(kind, id, { name }))) && !isNew) {
    pushUndo(`Renamed “${item.name}”`, () => api.update(kind, id, { name: item.name }));
  }
}

async function move(id, targetId) {
  const found = model.find(doc, id);
  if (!found) return;
  const key = { folder: "parentId", set: "folderId", flag: "setId" }[found.kind];
  if (await change(() => api.update(found.kind, id, { [key]: targetId }))) {
    select(id);
    pushUndo(`Moved “${found.item.name}”`, () => api.update(found.kind, id, { [key]: found.parentId }));
  }
}

async function moveFlag(id, where) {
  const flag = model.find(doc, id)?.item;
  if (!flag) return;
  if (await change(() => api.update("flag", id, where))) {
    pushUndo(`Moved “${flag.name}”`, () => api.update("flag", id, { lat: flag.lat, lon: flag.lon }));
  }
}

async function remove(id) {
  const found = model.find(doc, id);
  if (!found) return;
  const next = model.selectionAfterDelete(tree.tree, id);
  const removed = await change(() => api.remove(id));
  if (!removed) return;
  select(next);
  const inside = removed.folders.length + removed.sets.length + removed.flags.length > 1;
  pushUndo(inside ? `Deleted ${model.describeItems(removed)}` : `Deleted “${found.item.name}”`, async () => {
    await api.restore(removed);
    selectedId = id;
  });
}

async function toggleVisible(id) {
  const set = model.find(doc, id)?.item;
  if (set) await change(() => api.update("set", id, { visible: !set.visible }));
}

function pushUndo(label, run) {
  const entry = { label, run };
  undoStack.push(entry);
  toast(label, { undo: entry });
}

async function undo(entry = undoStack.at(-1)) {
  const i = undoStack.indexOf(entry);
  if (i < 0) return;
  undoStack.splice(i, 1);
  hideToast();
  if (await change(entry.run)) toast(`Undone: ${entry.label}`);
}

// ---- placing ----

let focusBeforePlacing = null;

function startPlacing(setId = model.targetSet(doc, selectedId, lastSetId)) {
  if (!map) return toast("Flags cannot be placed because the map is not available in this browser.");
  lastSetId = setId;
  if (!placing) focusBeforePlacing = document.activeElement;
  placing = true;
  map.setPlacing(true);
  renderPlacing();
  $("placing-middle").focus();
  announce("Click the map to place a flag, or press Enter to use the middle of the map. Escape cancels.");
}

function stopPlacing() {
  placing = false;
  map?.setPlacing(false);
  const hadFocus = $("placing").contains(document.activeElement);
  $("placing").hidden = true;
  if (!hadFocus) return;
  if (focusBeforePlacing?.checkVisibility()) focusBeforePlacing.focus();
  else focusTree();
}

function renderPlacing() {
  $("placing").hidden = false;
  $("placing-choice").hidden = doc.sets.length === 0;
  $("placing-set").replaceChildren(...doc.sets
    .map((s) => ({ id: s.id, label: [s.id, ...model.ancestors(doc, s.id)].map((x) => model.find(doc, x).item.name).reverse().join(" / ") }))
    .sort((a, b) => a.label.localeCompare(b.label))
    .map((s) => new Option(s.label, s.id, false, s.id === lastSetId)));
}

async function place(where) {
  let setId = $("placing-set").value;
  stopPlacing();
  const created = await change(async () => {
    if (!model.find(doc, setId)) setId = (await api.create("set", { name: AUTO_SET_NAME, folderId: "" })).id;
    else if (!model.find(doc, setId).item.visible) await api.update("set", setId, { visible: true });
    const names = doc.flags.filter((f) => f.setId === setId).map((f) => f.name);
    return api.create("flag", { name: model.uniqueName(names, "New flag"), setId, ...where });
  });
  if (created) {
    select(created.id);
    tree.startRename(created.id, { isNew: true });
  }
}

// ---- details of the selected flag ----

const inputs = { lat: $("lat"), lon: $("lon") };

function renderDetails(preview) {
  const found = model.find(doc, selectedId);
  $("details").hidden = found?.kind !== "flag";
  if (found?.kind !== "flag") {
    $("details").dataset.id = "";
    return;
  }
  const flag = found.item;
  const where = preview ?? flag;
  $("details-name").textContent = flag.name;
  const sameFlag = $("details").dataset.id === flag.id;
  $("details").dataset.id = flag.id;
  for (const [axis, input] of Object.entries(inputs)) {
    // Leave alone what the user is in the middle of typing.
    if (sameFlag && document.activeElement === input && input.value !== input.dataset.saved) continue;
    input.value = input.dataset.saved = String(where[axis]);
    input.removeAttribute("aria-invalid");
  }
  const hidden = !model.find(doc, flag.setId).item.visible;
  note(hidden ? "Not shown on the map: its set is hidden." : "");
}

function note(text, isError = false) {
  $("details-note").textContent = text;
  $("details-note").classList.toggle("error", isError);
}

async function applyCoordinates() {
  const id = $("details").dataset.id;
  const flag = model.find(doc, id)?.item;
  if (!flag || Object.values(inputs).every((i) => i.value === i.dataset.saved)) return;
  const pair = model.parsePair(inputs.lat.value) ?? model.parsePair(inputs.lon.value);
  const where = pair ?? {
    lat: model.parseCoordinate(inputs.lat.value, "lat"),
    lon: model.parseCoordinate(inputs.lon.value, "lon"),
  };
  for (const axis of ["lat", "lon"]) inputs[axis].setAttribute("aria-invalid", where[axis] === null);
  if (where.lat === null) return note("Latitude is a number from -90 to 90, for example 48.8584.", true);
  if (where.lon === null) return note("Longitude is a number from -180 to 180, for example 2.2945.", true);
  for (const axis of ["lat", "lon"]) inputs[axis].value = inputs[axis].dataset.saved = String(where[axis]);
  note("");
  if (where.lat === flag.lat && where.lon === flag.lon) return;
  await moveFlag(id, where);
  if (selectedId === id) map?.flyTo(where);
}

// ---- toast, menu, dialogs ----

let toastTimer;
let toastUndo = null;

function toast(text, { undo: entry = null, sticky = false } = {}) {
  clearTimeout(toastTimer);
  toastUndo = entry;
  $("toast-text").textContent = text;
  $("toast-undo").hidden = !entry;
  $("toast").hidden = false;
  announce(text);
  const expire = () => {
    // Not while someone is on their way to its buttons.
    if ($("toast").contains(document.activeElement)) toastTimer = setTimeout(expire, 5_000);
    else hideToast();
  };
  if (!sticky) toastTimer = setTimeout(expire, entry ? 10_000 : 5_000);
}

function hideToast() {
  const hadFocus = $("toast").contains(document.activeElement);
  $("toast").hidden = true;
  if (hadFocus) focusTree();
}

function openMenu(id, x, y) {
  select(id);
  const { kind, item } = model.find(doc, id);
  const entries = [];
  if (kind === "folder") {
    entries.push(["New set here", "", () => createContainer("set")]);
    entries.push(["New folder here", "", () => createContainer("folder")]);
  }
  if (kind === "set") {
    entries.push(["Add flag", "", () => startPlacing(id)]);
    entries.push([item.visible ? "Hide on map" : "Show on map", "", () => toggleVisible(id)]);
  }
  if (kind === "flag") entries.push(["Go to", "", () => select(id, { fly: true })]);
  entries.push(["Rename", "F2", () => tree.startRename(id)]);
  if (model.moveTargets(doc, id).length) entries.push(["Move to…", "", () => openMoveDialog(id)]);
  entries.push(["Delete", "Del", () => remove(id)]);

  const menu = $("menu");
  menu.setAttribute("aria-label", item.name);
  menu.replaceChildren(...entries.map(([label, key, run]) => {
    const b = document.createElement("button");
    b.type = "button";
    b.setAttribute("role", "menuitem");
    b.append(label);
    if (key) b.append(Object.assign(document.createElement("kbd"), { textContent: key }));
    b.addEventListener("click", () => {
      closeMenu();
      run();
    });
    return b;
  }));
  menu.hidden = false;
  menu.style.left = `${Math.max(4, Math.min(x, innerWidth - menu.offsetWidth - 4))}px`;
  menu.style.top = `${Math.max(4, Math.min(y, innerHeight - menu.offsetHeight - 4))}px`;
  menu.firstChild.focus();
}

function closeMenu() {
  if ($("menu").hidden) return false;
  $("menu").hidden = true;
  focusTree();
  return true;
}

/** Opens a <dialog> and resolves to the value of the button used. */
function ask(dialog) {
  dialog.returnValue = "cancel";
  dialog.showModal();
  return new Promise((resolve) =>
    dialog.addEventListener("close", () => resolve(dialog.returnValue), { once: true }));
}

async function openMoveDialog(id) {
  $("move-title").textContent = `Move “${model.find(doc, id).item.name}” to`;
  $("move-target").replaceChildren(...model.moveTargets(doc, id).map((t) => new Option(t.label, t.id)));
  $("move-target").selectedIndex = 0;
  if ((await ask($("move-dialog"))) === "ok") await move(id, $("move-target").value);
}

async function importFile(file) {
  const text = await file.text();
  let summary;
  try {
    const content = JSON.parse(text.replace(/^\uFEFF/, ""));
    summary = model.describeItems({
      folders: content.folders ?? [], sets: content.sets ?? [], flags: content.flags ?? [],
    });
  } catch {
    return toast(`“${file.name}” is not a flags file.`);
  }
  let mode = "merge";
  if (doc.folders.length || doc.sets.length) {
    $("import-summary").textContent = `“${file.name}” has ${summary || "nothing in it"}. ` +
      "Add this to what you have, or replace everything with it?";
    mode = await ask($("import-dialog"));
    if (mode === "cancel") return;
  }
  const previous = await change(() => api.import(text.replace(/^\uFEFF/, ""), mode));
  if (previous) pushUndo(`Imported ${summary || "an empty file"}`, () => api.import(previous, "replace"));
}

// ---- wiring ----

const tree = new Tree($("tree"), {
  onSelect: (id) => select(id, { fly: true }),
  onRename: rename,
  onMove: move,
  onToggleVisible: toggleVisible,
  onAddFlag: (id) => {
    select(id);
    startPlacing(id);
  },
  onMenu: openMenu,
});

$("add-flag").addEventListener("click", () => startPlacing());
$("empty-add").addEventListener("click", () => startPlacing());
$("new-set").addEventListener("click", () => createContainer("set"));
$("new-folder").addEventListener("click", () => createContainer("folder"));
$("placing-cancel").addEventListener("click", stopPlacing);
$("placing-middle").addEventListener("click", () => place(map.middle()));
$("placing-set").addEventListener("change", (e) => (lastSetId = e.target.value));
$("toast-undo").addEventListener("click", () => undo(toastUndo));
$("toast-close").addEventListener("click", hideToast);
$("import").addEventListener("click", () => $("import-file").click());
$("import-file").addEventListener("change", async (e) => {
  const [file] = e.target.files;
  if (file) await importFile(file);
  e.target.value = ""; // so the same file can be chosen again
});
$("details").addEventListener("submit", (e) => {
  e.preventDefault();
  applyCoordinates();
});
$("details").addEventListener("change", applyCoordinates);
$("zoom-in").addEventListener("click", () => map?.zoom(0.5));
$("zoom-out").addEventListener("click", () => map?.zoom(2));
$("zoom-all").addEventListener("click", () => map?.showAll());
for (const mode of ["3d", "2d"]) {
  $(`view-${mode}`).addEventListener("click", () => {
    map?.setMode(mode);
    for (const m of ["3d", "2d"]) $(`view-${m}`).setAttribute("aria-pressed", m === mode);
  });
}

document.addEventListener("pointerdown", (e) => {
  if (!$("menu").contains(e.target)) closeMenu();
});
// The key that opened the menu may ask for the browser's own menu as well.
$("menu").addEventListener("contextmenu", (e) => e.preventDefault());
$("menu").addEventListener("keydown", (e) => {
  if (e.key === "Tab") closeMenu();
  const step = { ArrowDown: "nextElementSibling", ArrowUp: "previousElementSibling" }[e.key];
  if (!step) return;
  e.preventDefault();
  document.activeElement[step]?.focus();
});

const panKeys = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, 1], ArrowDown: [0, -1] };
$("map").addEventListener("keydown", (e) => {
  if (!map || e.ctrlKey || e.metaKey || e.altKey) return;
  if (panKeys[e.key]) {
    const where = model.formatPosition(map.pan(...panKeys[e.key]), 1);
    $("position").textContent = where;
    announce(where);
  } else if (e.key === "+" || e.key === "=") map.zoom(0.5);
  else if (e.key === "-") map.zoom(2);
  else if (e.key === "Enter" && placing) place(map.middle());
  else return;
  e.preventDefault();
});

document.addEventListener("keydown", (e) => {
  if (document.querySelector("dialog[open]")) return;
  if (e.key === "Escape") {
    if (closeMenu() || map?.cancelDrag()) {
      renderDetails();
    } else if (placing) {
      stopPlacing();
    } else if (Object.values(inputs).includes(e.target)) {
      e.target.value = e.target.dataset.saved;
      renderDetails();
      focusTree();
    }
    return;
  }
  if (e.target.closest("input, select, textarea, #menu")) return;
  if ((e.ctrlKey || e.metaKey) && !e.shiftKey && e.key.toLowerCase() === "z") {
    e.preventDefault();
    undo();
  } else if (e.ctrlKey || e.metaKey || e.altKey || !selectedId) {
    return;
  } else if (e.key === "Delete" || e.key === "Backspace") {
    e.preventDefault();
    remove(selectedId);
  } else if (e.key === "F2") {
    e.preventDefault();
    tree.startRename(selectedId);
  }
});

// Another tab may have changed things while this one was in the background.
window.addEventListener("focus", () => {
  if (!tree.renaming && !placing && !map?.drag) refresh().catch(() => {});
});

async function start() {
  try {
    const { GlobeMap } = await import("./globe.js");
    map = new GlobeMap($("map"), {
      onSelect: (id) => select(id),
      onPlace: place,
      onMove: moveFlag,
      onDrag: (id, where) => id === selectedId && renderDetails(where),
      onHover: (where) => ($("position").textContent = where ? model.formatPosition(where) : ""),
      onError: (message) => toast(message, { sticky: true }),
    });
    $("map").tabIndex = 0;
    $("map").setAttribute("role", "application");
    $("map").setAttribute("aria-label", "Map. Arrow keys move it, plus and minus zoom.");
    map.loadCoastline("data/ne_110m_coastline.geojson").catch((error) => toast(error.message));
  } catch (error) {
    console.error(error);
    map = null;
    $("map").innerHTML = '<div class="map-failed"><p>The map needs WebGL, which this browser has switched off ' +
      "or does not support.<br>Try a current version of Edge, Chrome, Firefox or Safari.</p></div>";
  }
  window.flagsMap = map; // for the UI test and for poking around in the console
  try {
    const { notice } = await refresh();
    if (notice) toast(notice[0].toUpperCase() + notice.slice(1) + ".", { sticky: true });
  } catch (error) {
    toast(error.message, { sticky: true });
  }
}

start();
