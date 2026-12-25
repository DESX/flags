// Uses the real page in Firefox, WebKit (Safari's engine) and Chromium: with a
// mouse, with the keyboard only, as a screen reader sees it, zoomed in, on a
// phone and with reduced motion. It needs Playwright, which is not part of the
// project; without it these tests are skipped. See README.md.
//
// FLAGS_TEST_ENGINES picks the engines, for example "firefox,webkit".

import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";

const playwright = await import("playwright-core").then((m) => m.default, () => null);
const engines = (process.env.FLAGS_TEST_ENGINES ?? (playwright ? "chromium,firefox,webkit" : "")).split(",").filter(Boolean);
if (engines.length && !playwright) throw new Error("FLAGS_TEST_ENGINES is set, but playwright-core is not installed");

const launchOptions = {
  // CHROME is a browser to use instead of Playwright's own.
  chromium: { executablePath: process.env.CHROME || undefined,
    args: ["--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--ignore-gpu-blocklist"] },
  // Without a graphics card Firefox only has WebGL if there is a display, if need be from xvfb-run.
  firefox: { firefoxUserPrefs: { "webgl.force-enabled": true } },
  webkit: {},
};

const root = fileURLToPath(new URL("..", import.meta.url));
const dir = engines.length ? mkdtempSync(join(tmpdir(), "flags-browsers-")) : "";
const binary = join(dir, process.platform === "win32" ? "flags.exe" : "flags");
if (engines.length) execFileSync("go", ["build", "-o", binary, "."], { cwd: root, stdio: "inherit" });
after(() => dir && rmSync(dir, { recursive: true, force: true }));

const freePort = () => new Promise((resolve) => {
  const server = createServer().listen(0, "localhost", () => {
    const { port } = server.address();
    server.close(() => resolve(port));
  });
});

/** Starts flags with a folder, two sets and three flags, or with nothing. */
async function serve(t, { empty = false } = {}) {
  const port = await freePort();
  const data = mkdtempSync(join(dir, "data-"));
  const child = spawn(binary, ["--no-open", "--port", String(port), "--data", join(data, "flags.json")]);
  t.after(() => child.kill());
  const url = `http://localhost:${port}`;
  for (let i = 0; ; i++) {
    if (await fetch(url).then(() => true, () => false)) break;
    assert.ok(i < 200, "flags did not start");
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  const post = async (path, body) => (await fetch(`${url}/api/${path}`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  })).json();
  if (!empty) {
    const folder = await post("folders", { name: "Trips" });
    const cities = await post("sets", { name: "Cities", folderId: folder.id });
    const peaks = await post("sets", { name: "Peaks" });
    await post("flags", { name: "Oslo", setId: cities.id, lat: 59.9, lon: 10.7 });
    await post("flags", { name: "Rome", setId: cities.id, lat: 41.9, lon: 12.5 });
    await post("flags", { name: "Everest", setId: peaks.id, lat: 28, lon: 86.9 });
  }
  const state = async () => (await fetch(`${url}/api/state`)).json();
  return { url, state, flag: async (name) => (await state()).flags.find((f) => f.name === name) };
}

for (const engine of ["chromium", "firefox", "webkit"]) {
  describe(engine, { skip: !engines.includes(engine) }, () => {
    let browser;
    before(async () => (browser = await playwright[engine].launch(launchOptions[engine])));
    after(() => browser?.close());

    async function open(t, options = {}, content = {}) {
      const server = await serve(t, content);
      const context = await browser.newContext({ viewport: { width: 1200, height: 800 }, ...options });
      t.after(() => context.close());
      const page = await context.newPage();
      page.setDefaultTimeout(20_000);
      const problems = [];
      page.on("pageerror", (e) => problems.push(e.message));
      page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
      t.after(() => assert.deepEqual(problems, []));
      await page.goto(server.url);
      await page.waitForFunction(() => window.flagsMap !== undefined);
      assert.ok(await page.evaluate(() => flagsMap !== null), "the map did not start");
      await page.waitForFunction((n) => flagsMap.coastLines.length > 100 && flagsMap.flags.size === n
        && flagsMap.scene.globe.tilesLoaded, content.empty ? 0 : 3);
      return { page, server };
    }

    const row = (page, name) => page.getByRole("treeitem", { name: new RegExp(`^${name},`) });
    const focused = (page, selector) =>
      page.waitForFunction((s) => document.activeElement.matches(s), selector);
    const selected = (page, name) =>
      page.waitForFunction((n) => document.querySelector(".row.selected .name")?.textContent === n, name);
    const height = (page) => page.evaluate(() => flagsMap.camera.positionCartographic.height);

    /** The middle of a flag's cloth in the window, once the camera is at rest. */
    async function cloth(page, name) {
      return page.evaluate(async (name) => {
        const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
        let last = "";
        for (let i = 0; i < 100; i++) {
          const { id } = [...flagsMap.flags.values()].find((e) => e.flag.name === name).flag;
          const foot = flagsMap.screenPosition(id), box = document.querySelector("#map").getBoundingClientRect();
          const now = foot && { x: foot.x + box.x + 9, y: foot.y + box.y - 21 };
          if (now && JSON.stringify(now) === last) return now;
          last = JSON.stringify(now);
          await sleep(200);
        }
        throw new Error("the camera does not come to rest");
      }, name);
    }

    test("a mouse can do everything", async (t) => {
      const { page, server } = await open(t);
      const at = await cloth(page, "Rome");
      await page.mouse.click(at.x, at.y);
      await selected(page, "Rome");
      const before = await server.flag("Rome");
      await page.mouse.move(at.x, at.y);
      await page.mouse.down();
      await page.mouse.move(at.x + 60, at.y + 30, { steps: 6 });
      await page.mouse.up();
      await page.getByText("Moved “Rome”").first().waitFor();
      const moved = await server.flag("Rome");
      assert.ok(moved.lat < before.lat && moved.lon > before.lon, JSON.stringify({ before, moved }));

      // A row was replaced between the two clicks, which lost Firefox the double click.
      await row(page, "Oslo").dblclick();
      await focused(page, "input.rename");
      await page.keyboard.type("Bergen");
      // Nor may the click that ends renaming get lost.
      await row(page, "Everest").click();
      await selected(page, "Everest");
      await row(page, "Bergen").waitFor();

      await row(page, "Everest").dragTo(row(page, "Cities"));
      await page.getByText("Moved “Everest”").first().waitFor();
      const state = await server.state();
      assert.equal(new Set(state.flags.map((f) => f.setId)).size, 1);

      // The keyboard goes on from a row whose button was clicked.
      await row(page, "Cities").hover();
      await row(page, "Cities").getByRole("button", { name: "Hide" }).click();
      await page.waitForFunction(() => flagsMap.flags.size === 0);
      await focused(page, "#tree");

      await page.click("#view-2d");
      await page.waitForFunction(() => flagsMap.mode === "2d");
      const download = page.waitForEvent("download");
      await page.click("#export");
      assert.equal((await download).suggestedFilename(), "flags-export.json");
    });

    test("the keyboard alone can do everything", async (t) => {
      const { page, server } = await open(t, {}, { empty: true });
      const press = async (...keys) => { for (const key of keys) await page.keyboard.press(key); };
      const tabTo = async (selector, key = "Tab") => {
        for (let i = 0; i < 25; i++) {
          if (await page.evaluate((s) => document.activeElement.matches(s), selector)) return;
          await press(key);
        }
        assert.fail(`Tab does not reach ${selector}`);
      };

      // Escape goes back to where placing was started.
      await tabTo("#empty-add");
      await press("Enter");
      await focused(page, "#placing-middle");
      await press("Escape");
      await focused(page, "#empty-add");

      // Place a flag, in the middle of the map.
      await press("Enter");
      await focused(page, "#placing-middle");
      assert.ok(await page.locator("#middle").isVisible());
      await press("Enter");
      await focused(page, "input.rename");
      await page.keyboard.type("First");
      await press("Enter");
      await row(page, "First").waitFor();
      await focused(page, "#tree");
      const first = await server.flag("First");
      assert.ok(Math.abs(first.lat - 25) < 0.5 && Math.abs(first.lon - 10) < 0.5, JSON.stringify(first));

      // Move the map with the arrow keys and place another there.
      await tabTo("#add-flag", "Shift+Tab");
      await press("Enter");
      await focused(page, "#placing-middle");
      await tabTo("#map", "Shift+Tab");
      await press("ArrowRight", "ArrowUp");
      await page.waitForFunction(() => !flagsMap.goal);
      await press("Enter");
      await focused(page, "input.rename");
      await page.keyboard.type("Second");
      await press("Enter");
      await row(page, "Second").waitFor();
      const second = await server.flag("Second");
      assert.ok(second.lat > first.lat + 5 && second.lon > first.lon + 5, JSON.stringify(second));

      // The menu, which is the only way to hide a set.
      await selected(page, "Second");
      await press("ArrowLeft");
      await selected(page, "My flags");
      for (const [key, count] of [["Shift+F10", 0], ["ContextMenu", 2]]) {
        await page.keyboard.press(key);
        await focused(page, "#menu [role=menuitem]");
        await press("ArrowDown", "Enter");
        await page.waitForFunction((n) => flagsMap.flags.size === n, count);
        await focused(page, "#tree");
      }
      await page.keyboard.press("Shift+F10");
      await focused(page, "#menu [role=menuitem]");
      await press("Tab");
      assert.ok(await page.locator("#menu").isHidden());

      // The focus is never lost: not on deleting everything, nor on Undo.
      await page.focus("#tree");
      await press("Delete");
      await focused(page, "#empty-add");
      await tabTo("#toast-undo");
      await press("Enter");
      await row(page, "Second").waitFor();
      await focused(page, "#tree");
    });

    test("a screen reader gets names, states and messages", async (t) => {
      const { page } = await open(t);
      const tree = page.getByRole("tree", { name: "Folders, sets and flags" });
      const labels = () => tree.getByRole("treeitem").evaluateAll((rows) => rows.map((r) => r.getAttribute("aria-label")));
      assert.deepEqual(await labels(),
        ["Trips, folder", "Cities, set", "Oslo, flag", "Rome, flag", "Peaks, set", "Everest, flag"]);
      await row(page, "Cities").click();
      await selected(page, "Cities");
      await page.getByRole("treeitem", { name: "Cities, set", exact: true, selected: true, expanded: true, level: 2 }).waitFor();
      await row(page, "Cities").getByRole("button", { name: "Hide this set on the map" }).click();
      await page.getByRole("treeitem", { name: "Oslo, flag, hidden on the map", exact: true }).waitFor();

      // Messages appear in an element that was there from the start.
      const announcer = page.getByRole("status").and(page.locator("#announcer"));
      assert.equal(await announcer.count(), 1);
      await row(page, "Everest").click();
      await page.keyboard.press("Delete");
      await page.waitForFunction(() => document.querySelector("#announcer").textContent === "Deleted “Everest”");
      await page.getByRole("button", { name: "Add flag", exact: true }).click();
      await page.waitForFunction(() => document.querySelector("#announcer").textContent.includes("press Enter"));
      await page.getByRole("combobox", { name: "Set for the new flag" }).waitFor();
      await page.getByRole("application", { name: "Map" }).waitFor();
      // The position under the mouse changes far too often to be read out.
      assert.equal(await page.locator("#position").getAttribute("aria-live"), "off");

      const nameless = await page.evaluate(() => [...document.querySelectorAll("button, a, input, select")]
        .filter((e) => e.checkVisibility() && !(e.ariaLabel || e.labels?.length || e.textContent.trim()))
        .map((e) => e.outerHTML));
      assert.deepEqual(nameless, []);
    });

    // A selected flag shows its coordinates, which leaves the tree least room.
    const layouts = {
      "a 1200 x 800 window at 200 % zoom": { viewport: { width: 600, height: 400 }, deviceScaleFactor: 2 },
      "a phone": { viewport: { width: 390, height: 664 }, deviceScaleFactor: 2, hasTouch: true },
      "a small phone": { viewport: { width: 320, height: 568 }, deviceScaleFactor: 2, hasTouch: true },
      "a phone on its side": { viewport: { width: 750, height: 342 }, deviceScaleFactor: 2, hasTouch: true },
    };
    for (const [name, options] of Object.entries(layouts)) {
      test(`${name} has room for everything`, async (t) => {
        // Firefox has no phone mode, but it does have touch.
        const { page, server } = await open(t, { ...options, isMobile: options.hasTouch && engine !== "firefox" });
        const use = (locator) => (options.hasTouch ? locator.tap() : locator.click());
        await use(row(page, "Rome"));
        await selected(page, "Rome");
        await use(page.locator("#add-flag"));
        const layout = await page.evaluate(() => {
          const box = (s) => document.querySelector(s).getBoundingClientRect();
          const outside = ["#add-flag", "#new-folder", "#zoom", "#placing", "#placing-cancel"]
            .filter((s) => box(s).left < 0 || box(s).top < 0 || box(s).right > innerWidth || box(s).bottom > innerHeight);
          return {
            outside, scrolled: document.scrollingElement.scrollTop + document.body.scrollTop,
            tree: box("#tree").height, row: box(".row").height,
            free: box("#map").bottom - box("#placing").bottom,
            narrowest: Math.min(...[...document.querySelectorAll(".row .row-button, #zoom button")]
              .map((b) => Math.min(b.getBoundingClientRect().width, b.getBoundingClientRect().height))),
            hidden: [...document.querySelectorAll(".row-button")].filter((b) => getComputedStyle(b).opacity === "0").length,
          };
        });
        assert.deepEqual(layout.outside, []);
        assert.equal(layout.scrolled, 0);
        assert.ok(layout.tree >= 2 * layout.row, `the tree is ${layout.tree} pixels tall`);
        assert.ok(layout.free >= 40, `only ${layout.free} pixels are left to place a flag`);
        if (options.hasTouch) {
          assert.ok(layout.narrowest >= 24, `a button is only ${layout.narrowest} pixels`);
          assert.equal(layout.hidden, 0, "some buttons cannot be seen without a mouse");
        }
        await cloth(page, "Rome"); // the flight there is over
        const map = await page.locator("#map").boundingBox();
        const x = map.x + 40, y = map.y + map.height - 20;
        await (options.hasTouch ? page.touchscreen.tap(x, y) : page.mouse.click(x, y));
        await focused(page, "input.rename");
        await page.keyboard.type("Here");
        await page.keyboard.press("Enter");
        await row(page, "Here").waitFor();
        assert.ok(await server.flag("Here"));
      });
    }

    test("a finger selects a flag without hitting it exactly", async (t) => {
      const { page } = await open(t, { ...layouts["a phone"], isMobile: engine !== "firefox" });
      const at = await cloth(page, "Rome");
      await page.touchscreen.tap(at.x - 18, at.y);
      await selected(page, "Rome");
    });

    test("reduced motion stops the camera from flying", async (t) => {
      const { page } = await open(t, { reducedMotion: "reduce" });
      // Counts the camera's positions from now until it has long been still.
      const positions = (action) => page.evaluate(async (action) => {
        const seen = new Set();
        const stop = flagsMap.scene.postRender.addEventListener(() => seen.add(String(flagsMap.camera.positionWC)));
        document.querySelector(action).click();
        await new Promise((resolve) => setTimeout(resolve, 1500));
        stop();
        return seen.size;
      }, action);
      const before = await height(page);
      assert.equal(await positions("#zoom-in"), 1);
      assert.ok(Math.abs((await height(page)) / before - 0.5) < 0.01);
      assert.equal(await positions(".row.flag"), 1);
      const coasting = () => page.evaluate(() => {
        const c = flagsMap.scene.screenSpaceCameraController;
        return [c.inertiaSpin, c.inertiaTranslate, c.inertiaZoom].some((x) => x < 1);
      });
      assert.equal(await coasting(), false);
      await page.mouse.click(600, 600);
      assert.equal(await coasting(), false);
      await page.emulateMedia({ reducedMotion: "no-preference" });
      await page.waitForFunction(() => flagsMap.scene.screenSpaceCameraController.inertiaZoom < 1);
      assert.ok((await positions("#zoom-out")) > 1);
    });
  });
}
