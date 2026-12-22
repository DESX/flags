#!/usr/bin/env bash
# Refreshes the third-party files under web/. Only needed when upgrading them;
# the results are committed, so normal builds need neither npm nor a network.
set -euo pipefail

CESIUM_VERSION=1.148.1
NATURAL_EARTH_VERSION=v5.1.2

root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

(cd "$tmp" && npm pack --silent "cesium@$CESIUM_VERSION" >/dev/null && tar xzf cesium-*.tgz)
src="$tmp/package/Build/Cesium"
dst="$root/web/vendor/cesium"
rm -rf "$dst"
mkdir -p "$dst"
cp "$src/Cesium.js" "$dst/"
cp "$tmp/package/LICENSE.md" "$dst/"
echo "$CESIUM_VERSION" >"$dst/VERSION"

# Cesium.js carries its web workers inside itself, and the rest of the package
# (Widgets, Workers, ThirdParty, most Assets) serves features not used here.

# Data read at startup. The orientation file covers the fixed date in globe.js.
mkdir -p "$dst/Assets/IAU2006_XYS"
cp "$src/Assets/approximateTerrainHeights.json" "$dst/Assets/"
cp "$src/Assets/IAU2006_XYS/IAU2006_XYS_18.json" "$dst/Assets/IAU2006_XYS/"
chmod 644 "$dst"/*.*

curl -fsSL -o "$root/web/data/ne_110m_coastline.geojson" \
  "https://raw.githubusercontent.com/nvkelso/natural-earth-vector/$NATURAL_EARTH_VERSION/geojson/ne_110m_coastline.geojson"
du -sh "$dst" "$root/web/data"
