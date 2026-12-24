// Pure geometry for the wireframe: lines are arrays of [lon, lat] in degrees.

/** Adds points so that no step is longer than maxStep degrees. */
export function densify(line, maxStep) {
  const out = [line[0]];
  for (let i = 1; i < line.length; i++) {
    const [x0, y0] = line[i - 1];
    const [x1, y1] = line[i];
    const n = Math.max(1, Math.ceil(Math.max(Math.abs(x1 - x0), Math.abs(y1 - y0)) / maxStep - 1e-9));
    for (let k = 1; k <= n; k++) out.push([x0 + ((x1 - x0) * k) / n, y0 + ((y1 - y0) * k) / n]);
  }
  return out;
}

/** All lines in a GeoJSON FeatureCollection. */
export function linesFromGeoJSON(geojson) {
  return geojson.features.flatMap(({ geometry: g }) => {
    if (g.type === "LineString") return [g.coordinates];
    if (g.type === "MultiLineString" || g.type === "Polygon") return g.coordinates;
    if (g.type === "MultiPolygon") return g.coordinates.flat();
    return [];
  });
}

export const GLOBAL_STEP = 15;

/** The whole-globe grid. Only every third meridian runs up to the poles. */
export function globalGrid() {
  const lines = [];
  for (let lon = -180; lon < 180; lon += GLOBAL_STEP) {
    const top = lon % 45 === 0 ? 90 : 75;
    lines.push(densify([[lon, -top], [lon, top]], 1));
  }
  for (let lat = -75; lat <= 75; lat += GLOBAL_STEP) {
    lines.push(densify([[-180, lat], [0, lat], [180, lat]], 1));
  }
  return lines;
}

const STEPS = [5, 1, 0.2, 0.05, 0.01];

/** Grid spacing for a view about this many degrees tall. */
export function gridStep(viewDegrees) {
  let best = GLOBAL_STEP;
  for (const step of STEPS) if (viewDegrees / step <= 16) best = step;
  return best;
}

/**
 * Finer grid lines covering a view rectangle { west, south, east, north } in
 * degrees; west > east means it crosses the date line. Lines that belong to
 * the global grid are left out.
 */
export function localGrid(view, step) {
  if (step >= GLOBAL_STEP) return [];
  const east = view.east < view.west ? view.east + 360 : view.east;
  // Work in whole steps so that rounding never shifts a line.
  const perDegree = Math.round(1 / step) || 1 / step;
  const x0 = Math.floor(view.west * perDegree) - 1;
  const x1 = Math.min(Math.ceil(east * perDegree) + 1, x0 + 360 * perDegree);
  const y0 = Math.max(Math.floor(view.south * perDegree) - 1, -90 * perDegree);
  const y1 = Math.min(Math.ceil(view.north * perDegree) + 1, 90 * perDegree);
  if (x1 - x0 > 400 || y1 - y0 > 400) return [];
  const isGlobal = (n) => Math.abs(n / perDegree / GLOBAL_STEP - Math.round(n / perDegree / GLOBAL_STEP)) < 1e-9;
  const wrap = (lon) => (lon > 180 ? lon - 360 : lon < -180 ? lon + 360 : lon);
  const spacing = Math.min(1, Math.max(step, (y1 - y0) / perDegree / 32));
  const lines = [];
  for (let x = x0; x <= x1; x++) {
    const lon = wrap(x / perDegree);
    if (!isGlobal(x)) lines.push(densify([[lon, y0 / perDegree], [lon, y1 / perDegree]], spacing));
  }
  // Split parallels at the date line so each part stays within -180..180.
  const parts = [];
  const from = x0 / perDegree;
  const to = x1 / perDegree;
  const cuts = [from, ...[-180, 180].filter((c) => c > from && c < to), to];
  for (let i = 1; i < cuts.length; i++) {
    const shift = cuts[i] > 180 ? -360 : cuts[i - 1] < -180 ? 360 : 0;
    parts.push([cuts[i - 1] + shift, cuts[i] + shift]);
  }
  for (let y = y0; y <= y1; y++) {
    const lat = y / perDegree;
    if (isGlobal(y) || Math.abs(lat) >= 90) continue;
    for (const [a, b] of parts) lines.push(densify([[a, lat], [b, lat]], spacing));
  }
  return lines;
}

/** Rounds to about 10 cm, which is finer than a click can be. */
export const roundDegrees = (v) => Math.round(v * 1e6) / 1e6 + 0;

const FLAG_REACH = 30; // pixels from the foot to the start of the name, or a bit more
const LETTER = 15; // pixels, for the widest letters
const FLAG_OVERHANG = 6; // pixels to the left of the foot

/**
 * How many pixels beyond the date line a flag's foot is, seen from the other
 * side, if the flag may reach over the line on a flat map: negative east of the
 * line, positive west of it. Otherwise 0.
 */
export function twinShift(lon, name, pixelsPerDegree) {
  const before = (180 - lon) * pixelsPerDegree;
  if (before < FLAG_REACH + LETTER * name.length) return -before || -1e-9;
  const after = (lon + 180) * pixelsPerDegree;
  if (after < FLAG_OVERHANG) return after || 1e-9;
  return 0;
}
