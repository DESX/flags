// Everything that touches Cesium. The rest of the app sees plain degrees and
// flag ids only.

import { addBaseLayers } from "./basemap.js";
import { densify, globalGrid, gridStep, linesFromGeoJSON, localGrid, roundDegrees, twinShift } from "./geo.js";

const Cesium = window.Cesium;

const COLORS = { space: "#060a12", globe: "#0e1828", grid: "#6f9fd8", coast: "#7fd4ff" };
const FULL_VIEW = 14_500_000; // metres; the whole globe
const FLAT_WORLD_WIDTH = 40_100_000;
const CLOSE_VIEW = 3_000_000; // flying to a flag comes at least this close
const DRAG_START_PIXELS = 4;
const METRES_PER_DEGREE = (Math.PI / 180) * 6_378_137; // on the flat map
const LINE = 179.9999999; // the date line, but clearly on one side of it
const COASTING = 0.9; // how long the map coasts after a quick drag; Cesium's default
const ZOOM_COASTING = 0.8; // the same for the wheel
const lessMotion = matchMedia("(prefers-reduced-motion: reduce)");
const finger = matchMedia("(pointer: coarse)");

export class GlobeMap {
  /**
   * callbacks: onSelect(id or ""), onPlace({lat, lon}), onMove(id, {lat, lon}),
   * onDrag(id, {lat, lon}), onHover({lat, lon} or null), onError(message)
   */
  constructor(container, callbacks) {
    this.callbacks = callbacks;
    this.placing = false;
    this.flags = new Map(); // id -> { flag, lat, lon, billboard, label, twin }
    this.selectedId = "";
    this.drag = null;
    this.holding = false; // the button that gripped a flag is still down

    Cesium.CreditDisplay.cesiumCredit = new Cesium.Credit("CesiumJS");
    this.widget = new Cesium.CesiumWidget(container, {
      // A fixed date: nothing here depends on the time, and Cesium loads a data
      // file of Earth's orientation per period. Only this period is bundled.
      clock: new Cesium.Clock({
        currentTime: Cesium.JulianDate.fromIso8601("2025-08-01T12:00:00Z"),
        shouldAnimate: false,
      }),
      baseLayer: false,
      skyBox: false,
      skyAtmosphere: false,
      requestRenderMode: true,
      maximumRenderTimeChange: Infinity,
      showRenderLoopErrors: false,
      creditContainer: document.createElement("div"), // credited on the About page
      mapProjection: new Cesium.GeographicProjection(),
      mapMode2D: Cesium.MapMode2D.INFINITE_SCROLL, // north stays up
    });
    const scene = (this.scene = this.widget.scene);
    this.camera = scene.camera;
    scene.backgroundColor = Cesium.Color.fromCssColorString(COLORS.space);
    scene.fog.enabled = false;
    scene.globe.baseColor = Cesium.Color.fromCssColorString(COLORS.globe);
    scene.globe.showGroundAtmosphere = false;
    scene.renderError.addEventListener((_, error) => {
      console.error(error);
      callbacks.onError("The map stopped drawing. Reload the page to try again.");
    });
    const controller = scene.screenSpaceCameraController;
    controller.minimumZoomDistance = 300;
    controller.maximumZoomDistance = 40_000_000;

    addBaseLayers(Cesium, scene);

    this.gridLines = scene.primitives.add(new Cesium.PolylineCollection());
    this.fineGridLines = scene.primitives.add(new Cesium.PolylineCollection());
    this.coastLines = scene.primitives.add(new Cesium.PolylineCollection());
    this.billboards = scene.primitives.add(new Cesium.BillboardCollection({ scene }));
    this.labels = scene.primitives.add(new Cesium.LabelCollection({ scene }));
    this.#addLines(this.gridLines, globalGrid(), COLORS.grid, 0.3);

    this.camera.percentageChanged = 0.1;
    this.camera.changed.addEventListener(() => this.#updateFineGrid());
    this.camera.moveEnd.addEventListener(() => this.#updateFineGrid());
    scene.preRender.addEventListener(() => this.#updateTwins());
    this.#listen();
    this.camera.setView({ destination: Cesium.Cartesian3.fromDegrees(10, 25, FULL_VIEW) });
    this.#wake();
  }

  async loadCoastline(url) {
    const response = await fetch(url);
    if (!response.ok) throw new Error("The coastline data could not be loaded.");
    const lines = linesFromGeoJSON(await response.json()).map((line) => densify(line, 1));
    this.#addLines(this.coastLines, lines, COLORS.coast, 0.85, 1.4);
    this.#wake();
  }

  // ---- flags ----

  /** Shows exactly these flags: [{ id, name, lat, lon, color }]. */
  setFlags(flags) {
    const keep = new Set(flags.map((f) => f.id));
    for (const [id, entry] of this.flags) {
      if (keep.has(id)) continue;
      this.#removeMarker(entry);
      if (entry.twin) this.#removeMarker(entry.twin);
      this.flags.delete(id);
    }
    for (const flag of flags) {
      let entry = this.flags.get(flag.id);
      if (!entry) {
        entry = this.#addMarker(flag.id);
        this.flags.set(flag.id, entry);
      }
      entry.flag = flag;
      this.#styleFlag(entry);
      if (this.drag?.id !== flag.id) this.#positionFlag(entry, flag);
    }
    this.#wake();
  }

  #addMarker(id) {
    return {
      billboard: this.billboards.add({
        id,
        horizontalOrigin: Cesium.HorizontalOrigin.LEFT,
        verticalOrigin: Cesium.VerticalOrigin.BOTTOM,
        pixelOffset: new Cesium.Cartesian2(ICON_LEFT, ICON.height - ICON.baseY),
        scale: 1 / ICON.pixelRatio,
      }),
      label: this.labels.add({
        id,
        font: LABEL_FONT,
        scale: 0.5,
        style: Cesium.LabelStyle.FILL_AND_OUTLINE,
        outlineColor: Cesium.Color.fromCssColorString(COLORS.space),
        outlineWidth: 6,
        horizontalOrigin: Cesium.HorizontalOrigin.LEFT,
        verticalOrigin: Cesium.VerticalOrigin.CENTER,
        pixelOffset: new Cesium.Cartesian2(LABEL_LEFT, ICON.labelY - ICON.baseY),
      }),
    };
  }

  #removeMarker({ billboard, label }) {
    this.billboards.remove(billboard);
    this.labels.remove(label);
  }

  select(id) {
    const previous = this.flags.get(this.selectedId);
    this.selectedId = id;
    for (const entry of [previous, this.flags.get(id)]) if (entry) this.#styleFlag(entry);
    this.#wake();
  }

  #styleFlag(entry) {
    this.#styleMarker(entry, entry.flag);
    if (entry.twin) this.#styleMarker(entry.twin, entry.flag);
  }

  #styleMarker({ billboard, label }, flag) {
    const selected = flag.id === this.selectedId;
    const key = `flag-${flag.color}-${selected}`;
    if (billboard.image !== key) billboard.setImage(key, drawIcon(flag.color, selected));
    if (label.text !== flag.name) label.text = flag.name;
    label.fillColor = Cesium.Color.fromCssColorString(selected ? "#ffffff" : "#c9d6e6");
  }

  #positionFlag(entry, { lat, lon }) {
    entry.lat = lat;
    entry.lon = lon;
    entry.billboard.position = entry.label.position = Cesium.Cartesian3.fromDegrees(lon, lat);
  }

  /**
   * On the flat map Cesium draws the two sides of the date line separately, each
   * cut off at the line. So a flag that reaches over it gets a twin, which hangs
   * from the line on the other side and shows the rest.
   */
  #updateTwins() {
    const flat = this.mode === "2d";
    const { left, right } = this.camera.frustum;
    const pixelsPerDegree = flat ? (this.widget.canvas.clientWidth / (right - left)) * METRES_PER_DEGREE : 0;
    for (const [id, entry] of this.flags) {
      const shift = flat ? twinShift(entry.lon, LABEL_LEFT + textWidth(entry.flag.name), pixelsPerDegree) : 0;
      // Hidden rather than removed when not needed, which is much quicker.
      if (entry.twin) entry.twin.billboard.show = entry.twin.label.show = shift !== 0;
      if (!shift) continue;
      if (!entry.twin) {
        entry.twin = this.#addMarker(id);
        this.#styleMarker(entry.twin, entry.flag);
      }
      const { billboard, label } = entry.twin;
      billboard.position = label.position = Cesium.Cartesian3.fromDegrees(shift < 0 ? -LINE : LINE, entry.lat);
      billboard.pixelOffset = new Cesium.Cartesian2(ICON_LEFT + shift, billboard.pixelOffset.y);
      label.pixelOffset = new Cesium.Cartesian2(LABEL_LEFT + shift, label.pixelOffset.y);
    }
  }

  // ---- camera ----

  get mode() {
    return this.scene.mode === Cesium.SceneMode.SCENE2D ? "2d" : "3d";
  }

  /** Roughly how many metres of ground the view is tall. */
  #viewSize() {
    if (this.mode === "3d") return this.camera.positionCartographic.height;
    const { top, bottom } = this.camera.frustum;
    return top - bottom;
  }

  flyTo({ lat, lon }) {
    this.#fly(lon, lat, Math.min(this.#viewSize(), CLOSE_VIEW), 1);
  }

  showAll() {
    if (this.mode === "2d") this.#fly(0, 0, this.#flatWorldSize(), 1);
    else this.#fly(this.middle().lon, 25, FULL_VIEW, 1);
  }

  /** factor below 1 zooms in, above 1 zooms out. */
  zoom(factor) {
    const from = this.#heading();
    const largest = this.mode === "2d" ? this.#flatWorldSize() : FULL_VIEW * 2;
    this.#step({ ...from, size: Cesium.Math.clamp(from.size * factor, 500, largest) });
  }

  /** Moves the view by a quarter of its size per step, and returns its new middle. */
  pan(right, up) {
    const from = this.#heading();
    const degrees = Math.min(from.size / 4 / METRES_PER_DEGREE, 30);
    const lat = Cesium.Math.clamp(from.lat + up * degrees, -89, 89);
    const across = Math.min(degrees / Math.cos(Cesium.Math.toRadians(from.lat)), 30);
    const lon = ((from.lon + right * across + 540) % 360) - 180;
    this.#step({ ...from, lat, lon });
    return { lat, lon };
  }

  /** Quick repeated presses build on where the last one is still heading. */
  #heading() {
    return this.goal ?? { ...this.middle(), size: this.#viewSize() };
  }

  #step(goal) {
    this.#fly(goal.lon, goal.lat, goal.size, 0.35, goal);
  }

  /**
   * While the pointer stays put, Cesium keeps zooming towards the spot it was
   * over at the first wheel turn. Once the camera has been moved by other
   * means that spot is stale, so make it look again.
   */
  #forgetZoomAnchor() {
    const start = this.scene.screenSpaceCameraController._zoomMouseStart; // no public way
    if (start) start.x = -1;
  }

  /** Returns whether it set off: the map stays put while a flag is held. */
  #fly(lon, lat, size, duration, goal = null) {
    if (lessMotion.matches) duration = 0;
    if (this.holding) return false;
    this.#forgetZoomAnchor();
    this.camera.cancelFlight();
    this.goal = goal;
    const done = () => (this.goal = null);
    this.camera.flyTo({ destination: this.#destination(lon, lat, size), duration, complete: done, cancel: done });
    this.#wake(duration * 1000 + 500);
    return true;
  }

  #destination(lon, lat, size) {
    // In 2D Cesium uses the height as the width of the view.
    const { clientWidth: w, clientHeight: h } = this.widget.canvas;
    const height = this.mode === "2d" ? size * Math.max(1, w / h) : size;
    // Centred exactly on the date line, the flat map misplaces what is near it.
    return Cesium.Cartesian3.fromDegrees(Cesium.Math.clamp(lon, -LINE, LINE), lat, height);
  }

  /** The view size at which the whole flat map fits. */
  #flatWorldSize() {
    const { clientWidth: w, clientHeight: h } = this.widget.canvas;
    return Math.max(FLAT_WORLD_WIDTH / 2, (FLAT_WORLD_WIDTH * h) / w);
  }

  /** What the middle of the view looks at, or the point below the camera. */
  middle() {
    const { clientWidth: w, clientHeight: h } = this.widget.canvas;
    const middle = this.#toDegrees(new Cesium.Cartesian2(w / 2, h / 2));
    if (middle) return middle;
    const { latitude, longitude } = this.camera.positionCartographic;
    return { lat: Cesium.Math.toDegrees(latitude), lon: Cesium.Math.toDegrees(longitude) };
  }

  setMode(mode) {
    if (mode === this.mode) return;
    this.cancelDrag();
    const { lat, lon } = this.middle();
    const size = Math.min(this.#viewSize(), FULL_VIEW);
    this.camera.cancelFlight();
    if (mode === "2d") this.scene.morphTo2D(0);
    else this.scene.morphTo3D(0);
    this.camera.setView({ destination: this.#destination(lon, lat, size) });
    this.#forgetZoomAnchor();
    this.#wake();
  }

  // ---- pointer ----

  setPlacing(on) {
    this.placing = on;
    this.#setCursor(on ? "crosshair" : "");
  }

  /**
   * Puts a flag being dragged back. Returns whether there was one. The map stays
   * put until the button is released too, or it would follow the mouse instead.
   */
  cancelDrag() {
    const drag = this.drag;
    if (!drag) return false;
    this.drag = null;
    const entry = this.flags.get(drag.id);
    if (entry) this.#positionFlag(entry, entry.flag);
    this.#setCursor("");
    this.#wake();
    return drag.moved;
  }

  /**
   * Lets the mouse move the map again after a flag drag. Cesium handles mouse
   * movement once per frame, so wait for one; otherwise the last bit of the
   * drag would turn the map too.
   */
  #releaseMap() {
    const stop = this.scene.postRender.addEventListener(() => {
      stop();
      if (!this.holding) this.scene.screenSpaceCameraController.enableInputs = true;
    });
    this.#wake();
  }

  #listen() {
    const events = new Cesium.ScreenSpaceEventHandler(this.widget.canvas);
    const on = (type, handler, modifier) =>
      events.setInputAction(handler, Cesium.ScreenSpaceEventType[type], modifier);
    // Cesium reports events with Ctrl, Shift or Alt down to separate handlers.
    const { CTRL, SHIFT, ALT } = Cesium.KeyboardEventModifier;
    const onWithAnyKey = (type, handler) => {
      for (const modifier of [undefined, CTRL, SHIFT, ALT]) on(type, handler, modifier);
    };
    // Cesium lets the map coast after a quick drag, even one that moved a flag
    // while its inputs were off. At 1 it does not coast at all.
    const controller = this.scene.screenSpaceCameraController;
    const coast = (amount) => (controller.inertiaSpin = controller.inertiaTranslate = lessMotion.matches ? 1 : amount);
    const setMotion = () => {
      coast(COASTING);
      controller.inertiaZoom = lessMotion.matches ? 1 : ZOOM_COASTING;
    };
    setMotion();
    lessMotion.addEventListener("change", setMotion);

    on("LEFT_CLICK", ({ position }) => {
      if (!this.placing) return this.callbacks.onSelect(this.#flagAt(position));
      const where = this.#toDegrees(position);
      if (where) this.callbacks.onPlace(where);
    });

    on("LEFT_DOWN", ({ position }) => {
      const id = this.placing ? "" : this.#flagAt(position);
      coast(id ? 1 : COASTING);
      if (!id) return;
      this.camera.cancelFlight(); // a flight turns the inputs back on when it ends
      // Remember where the flag was gripped, so it does not jump on moving.
      const base = this.screenPosition(id);
      this.drag = {
        id,
        start: Cesium.Cartesian2.clone(position),
        grip: base ? { x: base.x - position.x, y: base.y - position.y } : { x: 0, y: 0 },
        moved: false,
        where: null,
      };
      this.holding = true;
      controller.enableInputs = false;
    });
    // Other ways of dragging the map, which never grip a flag.
    for (const modifier of [CTRL, SHIFT, ALT]) on("LEFT_DOWN", () => coast(COASTING), modifier);
    onWithAnyKey("MIDDLE_DOWN", () => coast(COASTING));

    onWithAnyKey("MOUSE_MOVE", ({ endPosition }) => {
      const drag = this.drag;
      if (!drag) return this.#hover(endPosition);
      if (!drag.moved && Cesium.Cartesian2.distance(drag.start, endPosition) < DRAG_START_PIXELS) return;
      drag.moved = true;
      this.#setCursor("grabbing");
      const where = this.#toDegrees(
        new Cesium.Cartesian2(endPosition.x + drag.grip.x, endPosition.y + drag.grip.y));
      const entry = this.flags.get(drag.id);
      if (!where || !entry) return;
      drag.where = where;
      this.#positionFlag(entry, where);
      this.callbacks.onDrag(drag.id, where);
      this.callbacks.onHover(where);
      this.#wake();
    });

    onWithAnyKey("LEFT_UP", () => {
      if (!this.holding) return;
      this.holding = false;
      this.#releaseMap();
      const drag = this.drag;
      if (!drag) return; // cancelled with Escape
      this.drag = null;
      this.#setCursor("");
      if (drag.where) this.callbacks.onMove(drag.id, drag.where);
    });

    this.widget.canvas.addEventListener("pointerleave", () => this.callbacks.onHover(null));
  }

  #hover(position) {
    this.hoverPosition = Cesium.Cartesian2.clone(position, this.hoverPosition);
    if (this.hoverPending) return;
    this.hoverPending = true;
    requestAnimationFrame(() => {
      this.hoverPending = false;
      this.callbacks.onHover(this.#toDegrees(this.hoverPosition));
      if (!this.placing && !this.drag) this.#setCursor(this.#flagAt(this.hoverPosition) ? "pointer" : "");
    });
  }

  #setCursor(cursor) {
    this.widget.canvas.style.cursor = cursor;
  }

  #flagAt(position) {
    const reach = finger.matches ? 25 : 7;
    // Picking finds what is nearest, which must not be a line beside the flag.
    const lines = [this.gridLines, this.fineGridLines, this.coastLines];
    for (const collection of lines) collection.show = false;
    const picked = this.scene.pick(position, reach, reach);
    for (const collection of lines) collection.show = true;
    return this.flags.has(picked?.id) ? picked.id : "";
  }

  #toDegrees(position) {
    const point = this.camera.pickEllipsoid(position, this.scene.globe.ellipsoid);
    if (!point) return null;
    const { latitude, longitude } = Cesium.Cartographic.fromCartesian(point);
    return {
      lat: roundDegrees(Cesium.Math.toDegrees(latitude)),
      lon: roundDegrees(Cesium.Math.toDegrees(longitude)),
    };
  }

  /** Where the foot of a flag is within the map area, or null. */
  screenPosition(id) {
    const entry = this.flags.get(id);
    if (!entry) return null;
    const p = Cesium.SceneTransforms.worldToWindowCoordinates(this.scene, entry.billboard.position);
    return p ? { x: p.x, y: p.y } : null;
  }

  // ---- drawing ----

  #addLines(collection, lines, color, alpha, width = 1) {
    const material = Cesium.Material.fromType("Color", {
      color: Cesium.Color.fromCssColorString(color).withAlpha(alpha),
    });
    for (const line of lines) {
      collection.add({ positions: Cesium.Cartesian3.fromDegreesArray(line.flat()), width, material });
    }
  }

  /** The visible area in degrees, or null. West may exceed east. */
  #viewRectangle() {
    const { toDegrees } = Cesium.Math;
    if (this.mode === "2d") {
      // Cesium gives up near the edges of the flat map, but there it is simple.
      const { latitude, longitude } = this.camera.positionCartographic;
      const { left, right, top, bottom } = this.camera.frustum;
      const perMetre = 1 / Cesium.Ellipsoid.WGS84.maximumRadius;
      if (right - left > FLAT_WORLD_WIDTH) return null;
      const wrap = (lon) => (lon < -180 ? lon + 360 : lon > 180 ? lon - 360 : lon);
      return {
        west: wrap(toDegrees(longitude + left * perMetre)),
        east: wrap(toDegrees(longitude + right * perMetre)),
        south: Math.max(-90, toDegrees(latitude + bottom * perMetre)),
        north: Math.min(90, toDegrees(latitude + top * perMetre)),
      };
    }
    const view = this.camera.computeViewRectangle(this.scene.globe.ellipsoid);
    return view ? {
      west: toDegrees(view.west), east: toDegrees(view.east),
      south: toDegrees(view.south), north: toDegrees(view.north),
    } : null;
  }

  #updateFineGrid() {
    const view = this.#viewRectangle();
    const step = view ? gridStep(this.#viewSize() / 111_000) : Infinity;
    const lines = view ? localGrid(view, step) : [];
    // The first point of each line and the step identify the grid well enough.
    const key = `${step}:${lines.length}:${lines[0]}:${lines.at(-1)}`;
    if (key === this.fineGridKey) return;
    this.fineGridKey = key;
    this.fineGridLines.removeAll();
    this.#addLines(this.fineGridLines, lines, COLORS.grid, 0.16);
    this.#wake();
  }

  /**
   * Cesium only draws on request, to leave the computer idle otherwise. Icons
   * and globe tiles finish loading a little later, so keep drawing for a bit.
   */
  #wake(ms = 1000) {
    this.scene.requestRenderMode = false;
    this.awakeUntil = Math.max(this.awakeUntil ?? 0, performance.now() + ms);
    clearTimeout(this.sleepTimer);
    this.sleepTimer = setTimeout(() => {
      this.scene.requestRenderMode = true;
      this.scene.requestRender();
    }, this.awakeUntil - performance.now());
  }
}

// ---- flag icon ----

// In CSS pixels: the pole's foot is at (poleX, baseY).
const ICON = { width: 25, height: 34, poleX: 5, baseY: 30, labelY: 10, pixelRatio: 3 };
const ICON_LEFT = -ICON.poleX;
const LABEL_LEFT = ICON.width - ICON.poleX + 3;
const LABEL_FONT = "600 26px system-ui, 'Segoe UI', sans-serif"; // drawn at half size
const textWidths = new Map();
const textMeasure = document.createElement("canvas").getContext("2d");

/** How wide a flag's name is on the map in pixels, with its outline. */
function textWidth(text) {
  let width = textWidths.get(text);
  if (width === undefined) {
    textMeasure.font = LABEL_FONT;
    width = textMeasure.measureText(text).width / 2 + 6;
    textWidths.set(text, width);
  }
  return width;
}

const icons = new Map();

function drawIcon(color, selected) {
  const key = `${color}-${selected}`;
  if (icons.has(key)) return icons.get(key);
  const canvas = document.createElement("canvas");
  canvas.width = ICON.width * ICON.pixelRatio;
  canvas.height = ICON.height * ICON.pixelRatio;
  const c = canvas.getContext("2d");
  c.scale(ICON.pixelRatio, ICON.pixelRatio);
  c.lineJoin = c.lineCap = "round";
  const { poleX: x, baseY } = ICON;
  const edge = selected ? "#ffffff" : COLORS.space;

  c.beginPath(); // the exact spot
  c.arc(x, baseY, selected ? 3 : 2.2, 0, Math.PI * 2);
  c.fillStyle = selected ? "#ffffff" : color;
  c.fill();

  const pole = () => { c.beginPath(); c.moveTo(x, baseY); c.lineTo(x, 3); };
  const cloth = () => {
    c.beginPath();
    c.moveTo(x, 3);
    c.bezierCurveTo(x + 6, 0.5, x + 11, 6, x + 18, 3.5);
    c.lineTo(x + 18, 14);
    c.bezierCurveTo(x + 11, 16.5, x + 6, 11, x, 14);
    c.closePath();
  };
  c.strokeStyle = edge;
  c.lineWidth = 4;
  pole(); c.stroke();
  c.lineWidth = selected ? 3.4 : 2;
  cloth(); c.stroke();
  c.strokeStyle = selected ? COLORS.space : "#dfe8f3";
  c.lineWidth = 1.7;
  pole(); c.stroke();
  c.fillStyle = color;
  cloth(); c.fill();
  icons.set(key, canvas);
  return canvas;
}
