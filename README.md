# flags

You can place named flags around the globe.

![The globe with flags in three sets](docs/screenshot.png)

## Download and run

flags is a single file. There is nothing to install, and it works without an
internet connection.

**Windows**

1. Download `flags-windows-amd64.exe` from the latest release on the Releases
   page (`flags-windows-arm64.exe` for a PC with an ARM processor).
2. Double-click it. The first time, Windows may say it does not know the
   program: choose *More info*, then *Run anyway*.
3. Your browser opens with the globe. Keep the small text window open while you
   use flags, and close it to stop.

**Linux** (Ubuntu, Debian, RHEL, Rocky, Alma and others)

```sh
chmod +x flags-linux-amd64
./flags-linux-amd64
```

**macOS** (`arm64` for Apple silicon, `amd64` for Intel)

```sh
chmod +x flags-darwin-arm64
xattr -d com.apple.quarantine flags-darwin-arm64   # it is not signed
./flags-darwin-arm64
```

`SHA256SUMS` in each release lists the checksums of the files.

## Using it

- **Add flag**, then click the map. Type a name and press Enter.
- Drag a flag to move it, or select it and type exact coordinates. Pasting
  `48.8584, 2.2945` into either box fills in both.
- Flags live in sets, and sets can go in folders. Drag things around in the
  tree, or right-click for everything you can do with them.
- The eye next to a set hides or shows its flags.
- Without a mouse: **Add flag**, then Enter puts a flag in the middle of the map.
- **Export** saves everything to a file, and **Import** reads one back.

| Key | Does |
| --- | --- |
| Arrow keys | Move through the tree, or move the map |
| Shift+F10, Menu | Open the menu of the selected row |
| + and - | Zoom, when the map has the focus |
| F2 | Rename |
| Delete | Delete, with everything inside |
| Ctrl+Z | Undo a delete, a move, a rename or an import |
| Escape | Cancel placing or dragging |

## Settings

None are needed. On start, flags prints the address, the data file, the config
file and the version it is using.

| Flag | Config file | Default |
| --- | --- | --- |
| `--bind` | `bind` | `localhost`, this computer only |
| `--port` | `port` | `8080`, or the next free one if that is busy |
| `--data` | `data` | `flags/flags.json` in your user config folder |
| `--no-open` | `open_browser = false` | the browser opens |
| `--config` | | `flags.conf` in the current folder, if there is one |
| `--version` | | prints the version and stops |

The config file is optional. [`flags.conf.example`](flags.conf.example) is a
sample to copy:

```ini
bind = localhost
port = 8080
# data = C:\Users\me\Documents\flags.json
open_browser = true
```

Command-line flags override the config file. There is no login, so only bind to
another address on a network you trust.

## Build from source

You need Go 1.22 or later, and nothing else. For macOS binaries use Go 1.24 or
later; recent macOS versions refuse to start programs built with older ones.

```sh
go build .            # this computer
scripts/build.sh      # every supported system, into dist/
```

Tests, the second line needing Node 20 or later:

```sh
go vet ./... && go test ./...
node --test
```

`go test` also starts the built program and, if Chrome or Chromium is already
installed, clicks through the real page. To run the same tests on a finished
binary, giving the version it was built with:

```sh
FLAGS_TEST_BINARY=$PWD/dist/flags-linux-amd64 FLAGS_TEST_VERSION=v0.1.0 go test -count=1 ./e2e
```

CI does this with every release file on a machine of its own kind. The Linux ARM
machine has no browser, so there only the page itself goes untested.

`node --test` can use the page in Firefox, WebKit (the engine of Safari) and
Chromium as well, with a mouse, a keyboard and touch. That needs Playwright, and on
Linux without a screen also `xvfb-run` in front of the last line:

```sh
npm install --no-save --no-package-lock playwright-core@1.49.1
npx playwright-core install chromium firefox webkit
node --test webtest/browsers.test.js
```

Where things are:

- `main.go` puts the two halves together.
- `internal/app` is the general part: settings, startup, web server, browser.
- `internal/flags` is the data model, the JSON file and the REST API (listed in
  `api.go`).
- `web` is the page. `web/js/basemap.js` is the place to add real map tiles.
- `scripts/vendor.sh` refreshes the bundled CesiumJS and coastline data.

To publish a release, push a tag such as `v0.1.0`.

## Licence

MIT, see [LICENSE](LICENSE). The globe is drawn by CesiumJS and the coastlines
come from Natural Earth; see [THIRD_PARTY.md](THIRD_PARTY.md).
