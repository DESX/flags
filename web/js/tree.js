// The tree in the left pane: draws rows and turns user input into callbacks.

import { buildTree, canMove, visibleRows } from "./model.js";

const ICONS = {
  chevron: '<path d="M6 4l4 4-4 4"/>',
  folder: '<path d="M1.5 4.5v8h13v-7h-6l-1.5-2h-5.5z"/>',
  flag: '<path d="M4 14.5V2.5"/><path d="M4 3h8.5l-2 3 2 3H4z" fill="currentColor"/>',
  eye: '<path d="M1 8s2.5-4.5 7-4.5S15 8 15 8s-2.5 4.5-7 4.5S1 8 1 8z"/><circle cx="8" cy="8" r="2"/>',
  eyeOff: '<path d="M1 8s2.5-4.5 7-4.5S15 8 15 8s-2.5 4.5-7 4.5S1 8 1 8z"/><path d="M2.5 13.5l11-11"/>',
  add: '<path d="M8 3v10M3 8h10"/>',
  more: '<g fill="currentColor"><circle cx="3.5" cy="8" r=".8"/><circle cx="8" cy="8" r=".8"/><circle cx="12.5" cy="8" r=".8"/></g>',
};

export function icon(name) {
  const span = document.createElement("span");
  span.className = `icon icon-${name}`;
  span.innerHTML = `<svg viewBox="0 0 16 16" aria-hidden="true">${ICONS[name]}</svg>`;
  return span;
}

function button(iconName, title, onClick) {
  const b = document.createElement("button");
  b.type = "button";
  b.className = "row-button";
  b.title = title;
  b.setAttribute("aria-label", title);
  b.tabIndex = -1; // reachable through the row's menu and keys instead
  b.append(icon(iconName));
  b.addEventListener("click", (e) => {
    e.stopPropagation();
    onClick(e);
  });
  return b;
}

export class Tree {
  /**
   * callbacks: onSelect(id), onRename(id, name, options), onMove(id, targetId),
   * onToggleVisible(id), onAddFlag(setId), onMenu(id, x, y)
   */
  constructor(element, callbacks) {
    this.element = element;
    this.callbacks = callbacks;
    this.doc = { folders: [], sets: [], flags: [] };
    this.tree = [];
    this.selectedId = "";
    this.renamingId = "";
    this.collapsed = new Set(loadCollapsed());
    element.addEventListener("keydown", (e) => this.#onKey(e));
    element.addEventListener("click", (e) => e.target === element && callbacks.onSelect(""));
    this.#acceptDrops(element, () => ""); // the empty area is the top level
  }

  get renaming() {
    return this.renamingId !== "";
  }

  render(doc, selectedId) {
    this.doc = doc;
    this.selectedId = selectedId;
    this.tree = buildTree(doc);
    if (!this.renaming) this.#draw();
  }

  expand(ids) {
    for (const id of ids) this.collapsed.delete(id);
    saveCollapsed(this.collapsed);
  }

  /** options are handed on to onRename(id, name, options). */
  startRename(id, options) {
    this.renamingId = id;
    this.#draw();
    const input = this.element.querySelector("input.rename");
    if (!input) {
      this.renamingId = "";
      return;
    }
    let done = false;
    const finish = (save) => {
      if (done) return;
      done = true;
      const name = input.value.trim();
      this.renamingId = "";
      this.#draw();
      this.element.focus({ preventScroll: true });
      if (save && name && name !== input.defaultValue) this.callbacks.onRename(id, name, options);
    };
    input.addEventListener("keydown", (e) => {
      e.stopPropagation();
      if (e.key === "Enter") finish(true);
      if (e.key === "Escape") finish(false);
    });
    input.addEventListener("blur", () => finish(true));
    input.focus();
    input.select();
  }

  #draw() {
    this.rows = visibleRows(this.tree, this.collapsed);
    const hadFocus = this.element.contains(document.activeElement);
    // Rows that stay the same keep their element. A click is lost if its row is
    // replaced while the button is down, and Firefox loses double clicks too.
    const old = new Map([...this.element.children].map((row) => [row.drawnFrom, row]));
    const rows = this.rows.map((row) => {
      const key = this.#rowKey(row);
      const element = old.get(key) ?? this.#drawRow(row);
      old.delete(key);
      element.drawnFrom = key;
      element.classList.toggle("selected", row.node.id === this.selectedId);
      element.setAttribute("aria-selected", row.node.id === this.selectedId);
      return element;
    });
    for (const row of old.values()) row.remove();
    rows.forEach((row, i) => {
      if (this.element.children[i] !== row) this.element.insertBefore(row, this.element.children[i] ?? null);
    });
    if (hadFocus && !this.element.contains(document.activeElement)) this.element.focus({ preventScroll: true });
    const selected = this.element.querySelector(".selected");
    selected?.scrollIntoView({ block: "nearest" });
    if (selected) this.element.setAttribute("aria-activedescendant", selected.id);
    else this.element.removeAttribute("aria-activedescendant");
  }

  #setOf(node) {
    return node.kind === "set" ? node.item
      : node.kind === "flag" ? this.doc.sets.find((s) => s.id === node.item.setId) : null;
  }

  /** Everything #drawRow makes use of, except the selection. */
  #rowKey({ node, depth, open }) {
    const set = this.#setOf(node);
    return JSON.stringify([node.id, node.kind, node.name, depth, open, node.children.length > 0,
      set?.id, set?.color, set?.visible, node.id === this.renamingId]);
  }

  #drawRow({ node, depth, open }) {
    const row = document.createElement("div");
    row.id = `row-${node.id}`;
    row.className = `row ${node.kind}`;
    row.dataset.id = node.id;
    row.setAttribute("role", "treeitem");
    row.setAttribute("aria-level", depth + 1);
    row.style.setProperty("--depth", depth);
    const set = this.#setOf(node);
    if (set && !set.visible) row.classList.add("hidden-set");
    // Otherwise the names of the buttons would be read as part of the name.
    row.setAttribute("aria-label", `${node.name}, ${node.kind}${set && !set.visible ? ", hidden on the map" : ""}`);

    const chevron = icon("chevron");
    if (node.children.length) {
      row.setAttribute("aria-expanded", open);
      chevron.classList.toggle("open", open);
      chevron.addEventListener("click", (e) => {
        e.stopPropagation();
        this.#setOpen(node.id, !open);
      });
    } else {
      chevron.classList.add("empty");
    }
    row.append(chevron);

    if (node.kind === "set") {
      const swatch = document.createElement("span");
      swatch.className = "swatch";
      swatch.style.background = set.color;
      row.append(swatch);
    } else {
      const i = icon(node.kind);
      if (set) i.style.color = set.color;
      row.append(i);
    }

    if (node.id === this.renamingId) {
      const input = document.createElement("input");
      input.className = "rename";
      input.defaultValue = node.name;
      input.maxLength = 200;
      input.setAttribute("aria-label", "Name");
      input.addEventListener("click", (e) => e.stopPropagation());
      input.addEventListener("dblclick", (e) => e.stopPropagation());
      row.append(input);
      return row;
    }

    const name = document.createElement("span");
    name.className = "name";
    name.textContent = name.title = node.name;
    row.append(name);

    if (node.kind === "set") {
      row.append(button("add", "Add a flag to this set", () => this.callbacks.onAddFlag(node.id)));
      const eye = button(set.visible ? "eye" : "eyeOff",
        set.visible ? "Hide this set on the map" : "Show this set on the map",
        () => this.callbacks.onToggleVisible(node.id));
      eye.classList.add("eye");
      row.append(eye);
    }
    row.append(button("more", "More", (e) => {
      const box = e.currentTarget.getBoundingClientRect();
      this.callbacks.onMenu(node.id, box.left, box.bottom);
    }));

    row.addEventListener("click", () => {
      this.element.focus({ preventScroll: true });
      this.callbacks.onSelect(node.id);
    });
    row.addEventListener("dblclick", () => this.startRename(node.id));
    row.addEventListener("contextmenu", (e) => {
      e.preventDefault();
      this.callbacks.onMenu(node.id, e.clientX, e.clientY);
    });

    row.draggable = true;
    row.addEventListener("dragstart", (e) => {
      e.dataTransfer.setData("text/plain", node.name);
      e.dataTransfer.effectAllowed = "move";
      this.draggedId = node.id;
    });
    row.addEventListener("dragend", () => (this.draggedId = ""));
    // Dropping onto a flag means its set.
    this.#acceptDrops(row, () => (node.kind === "flag" ? node.item.setId : node.id));
    return row;
  }

  #acceptDrops(element, targetId) {
    const allowed = () => this.draggedId && canMove(this.doc, this.draggedId, targetId());
    element.addEventListener("dragover", (e) => {
      if (!this.draggedId) return;
      e.stopPropagation(); // a row that refuses must not fall through to the top level
      if (!allowed()) return;
      e.preventDefault();
      element.classList.add("drop");
    });
    element.addEventListener("dragleave", () => element.classList.remove("drop"));
    element.addEventListener("drop", (e) => {
      element.classList.remove("drop");
      if (!this.draggedId) return;
      e.stopPropagation();
      e.preventDefault();
      if (allowed()) this.callbacks.onMove(this.draggedId, targetId());
    });
  }

  #setOpen(id, open) {
    if (open) this.collapsed.delete(id);
    else this.collapsed.add(id);
    saveCollapsed(this.collapsed);
    this.#draw();
  }

  #onKey(e) {
    if (e.ctrlKey || e.metaKey || e.altKey || this.renaming || !this.rows.length) return;
    const i = this.rows.findIndex((r) => r.node.id === this.selectedId);
    const row = this.rows[i];
    const go = (index) => {
      const target = this.rows[Math.max(0, Math.min(this.rows.length - 1, index))];
      if (target && target !== row) this.callbacks.onSelect(target.node.id);
    };
    switch (e.key) {
      case "ArrowDown": go(i + 1); break;
      case "ArrowUp": go(i < 0 ? this.rows.length - 1 : i - 1); break;
      case "Home": go(0); break;
      case "End": go(this.rows.length - 1); break;
      case "ArrowRight":
        if (!row?.node.children.length) break;
        if (row.open) go(i + 1);
        else this.#setOpen(row.node.id, true);
        break;
      case "ArrowLeft":
        if (!row) break;
        if (row.open && row.node.children.length) this.#setOpen(row.node.id, false);
        else go(this.rows.findLastIndex((r, k) => k < i && r.depth < row.depth));
        break;
      case "Enter":
        if (row) this.callbacks.onSelect(row.node.id);
        break;
      case "F10":
      case "ContextMenu": {
        if (!row || (e.key === "F10" && !e.shiftKey)) return;
        const box = document.getElementById(`row-${row.node.id}`).getBoundingClientRect();
        this.callbacks.onMenu(row.node.id, box.left + 24, box.bottom);
        break;
      }
      default: return;
    }
    e.preventDefault();
  }
}

const STORAGE_KEY = "flags.collapsed";

function loadCollapsed() {
  try {
    const ids = JSON.parse(localStorage.getItem(STORAGE_KEY));
    return Array.isArray(ids) ? ids : [];
  } catch {
    return [];
  }
}

function saveCollapsed(ids) {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify([...ids]));
  } catch { /* only a convenience */ }
}
