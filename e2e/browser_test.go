package e2e

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// findBrowser looks for an already installed Chromium-family browser.
// Nothing is ever downloaded. FLAGS_TEST_BROWSER overrides the search.
func findBrowser() string {
	if path := os.Getenv("FLAGS_TEST_BROWSER"); path != "" {
		return path
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	for _, path := range []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		filepath.Join(os.Getenv("ProgramFiles"), `Google\Chrome\Application\chrome.exe`),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), `Google\Chrome\Application\chrome.exe`),
	} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	home, _ := os.UserHomeDir()
	found, _ := filepath.Glob(filepath.Join(home, ".cache/ms-playwright/chromium-*/chrome-linux*/chrome"))
	sort.Strings(found)
	if len(found) > 0 {
		return found[len(found)-1]
	}
	return ""
}

// needBrowser is findBrowser for tests that cannot do without one. They are
// skipped if there is none, unless FLAGS_TEST_NEED_BROWSER is set, as CI does
// where a browser is expected, so that they cannot drop out unnoticed.
func needBrowser(t *testing.T) string {
	t.Helper()
	browser := findBrowser()
	if browser == "" {
		if os.Getenv("FLAGS_TEST_NEED_BROWSER") != "" {
			t.Fatal("no Chromium-family browser is installed, but FLAGS_TEST_NEED_BROWSER is set")
		}
		t.Skip("no Chromium-family browser is installed")
	}
	return browser
}

// page is a tab driven over the DevTools protocol through a pair of pipes,
// which needs nothing beyond the standard library.
type page struct {
	t       *testing.T
	in      *os.File
	session string

	mu       sync.Mutex
	nextID   int
	replies  map[int]chan reply
	requests []string // every URL the page asked for
	problems []string // exceptions, console errors, failed requests
}

type reply struct {
	Result json.RawMessage
	Error  *struct{ Message string }
}

func openPage(t *testing.T, browser, url string) *page {
	t.Helper()
	toBrowserR, toBrowserW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	fromBrowserR, fromBrowserW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	profile, err := os.MkdirTemp("", "flags-browser-")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(browser, "--headless=new", "--remote-debugging-pipe", "--no-sandbox",
		"--no-first-run", "--disable-background-networking", "--disable-dev-shm-usage",
		"--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--ignore-gpu-blocklist",
		"--window-size=1200,800", "--user-data-dir="+profile)
	passPipes(cmd, toBrowserR, fromBrowserW)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	toBrowserR.Close()
	fromBrowserW.Close()
	p := &page{t: t, in: toBrowserW, replies: map[int]chan reply{}}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		toBrowserW.Close()
		os.RemoveAll(profile)
	})
	go p.read(fromBrowserR)

	var target struct{ TargetID string }
	p.send("Target.createTarget", map[string]any{"url": "about:blank"}, &target)
	var attached struct{ SessionID string }
	p.send("Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached)
	p.session = attached.SessionID
	for _, domain := range []string{"Page", "Runtime", "Network", "Log"} {
		p.send(domain+".enable", nil, nil)
	}
	p.send("Emulation.setDeviceMetricsOverride", map[string]any{
		"width": 1200, "height": 800, "deviceScaleFactor": 1, "mobile": false}, nil)
	// Windows and macOS machines in a data centre often have animations off.
	p.send("Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{
		{"name": "prefers-reduced-motion", "value": "no-preference"}}}, nil)
	p.send("Page.navigate", map[string]any{"url": url}, nil)
	return p
}

func (p *page) read(from *os.File) {
	r := bufio.NewReader(from)
	for {
		raw, err := r.ReadBytes(0)
		if err != nil {
			return
		}
		var m struct {
			ID     int
			Method string
			Params json.RawMessage
			reply
		}
		if json.Unmarshal(raw[:len(raw)-1], &m) != nil {
			continue
		}
		p.mu.Lock()
		switch m.Method {
		case "":
			if ch := p.replies[m.ID]; ch != nil {
				ch <- m.reply
				delete(p.replies, m.ID)
			}
		case "Network.requestWillBeSent":
			var e struct{ Request struct{ URL string } }
			json.Unmarshal(m.Params, &e)
			p.requests = append(p.requests, e.Request.URL)
		case "Network.loadingFailed", "Runtime.exceptionThrown":
			p.problems = append(p.problems, m.Method+": "+string(m.Params))
		case "Network.responseReceived":
			var e struct {
				Response struct {
					URL    string
					Status int
				}
			}
			json.Unmarshal(m.Params, &e)
			if e.Response.Status >= 400 {
				p.problems = append(p.problems, fmt.Sprintf("%d for %s", e.Response.Status, e.Response.URL))
			}
		case "Runtime.consoleAPICalled", "Log.entryAdded":
			var e struct {
				Type  string
				Entry struct{ Level string }
			}
			json.Unmarshal(m.Params, &e)
			if e.Type == "error" || e.Entry.Level == "error" {
				p.problems = append(p.problems, m.Method+": "+string(m.Params))
			}
		}
		p.mu.Unlock()
	}
}

func (p *page) send(method string, params, out any) {
	p.t.Helper()
	ch := make(chan reply, 1)
	p.mu.Lock()
	p.nextID++
	id := p.nextID
	p.replies[id] = ch
	p.mu.Unlock()
	msg := map[string]any{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if p.session != "" {
		msg["sessionId"] = p.session
	}
	raw, _ := json.Marshal(msg)
	if _, err := p.in.Write(append(raw, 0)); err != nil {
		p.t.Fatal(err)
	}
	select {
	case r := <-ch:
		if r.Error != nil {
			p.t.Fatalf("%s: %s", method, r.Error.Message)
		}
		if out != nil {
			if err := json.Unmarshal(r.Result, out); err != nil {
				p.t.Fatal(err)
			}
		}
	case <-time.After(60 * time.Second):
		p.t.Fatalf("%s: no reply from the browser", method)
	}
}

// eval runs a JavaScript expression and decodes its JSON value into out.
func (p *page) eval(js string, out any) {
	p.t.Helper()
	var r struct {
		Result           struct{ Value json.RawMessage }
		ExceptionDetails *struct {
			Exception struct{ Description string }
		}
	}
	p.send("Runtime.evaluate", map[string]any{"expression": js, "returnByValue": true, "awaitPromise": true}, &r)
	if r.ExceptionDetails != nil {
		p.t.Fatalf("%s: %s", js, r.ExceptionDetails.Exception.Description)
	}
	if out != nil {
		if err := json.Unmarshal(r.Result.Value, out); err != nil {
			p.t.Fatalf("%s: %v", js, err)
		}
	}
}

// wait polls until a JavaScript expression is true.
func (p *page) wait(what, js string) {
	p.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		var ok bool
		p.eval("!!("+js+")", &ok)
		if ok {
			return
		}
	}
	p.screenshot("failure")
	p.mu.Lock()
	defer p.mu.Unlock()
	p.t.Fatalf("timed out waiting for %s; problems: %q", what, p.problems)
}

type point struct{ X, Y float64 }

func (p *page) mouse(kind string, at point, buttons, clicks int) {
	p.t.Helper()
	button := "none"
	if buttons != 0 || kind == "mouseReleased" {
		button = "left"
	}
	p.send("Input.dispatchMouseEvent", map[string]any{
		"type": kind, "x": at.X, "y": at.Y, "button": button, "buttons": buttons, "clickCount": clicks}, nil)
}

func (p *page) click(at point) {
	p.t.Helper()
	p.mouse("mouseMoved", at, 0, 0)
	p.mouse("mousePressed", at, 1, 1)
	p.mouse("mouseReleased", at, 0, 1)
}

func (p *page) drag(from, to point) {
	p.t.Helper()
	p.mouse("mouseMoved", from, 0, 0)
	p.mouse("mousePressed", from, 1, 1)
	const steps = 8
	for i := 1.0; i <= steps; i++ {
		p.mouse("mouseMoved", point{from.X + (to.X-from.X)*i/steps, from.Y + (to.Y-from.Y)*i/steps}, 1, 0)
	}
	p.mouse("mouseReleased", to, 0, 1)
}

func (p *page) clickOn(selector string) {
	p.t.Helper()
	p.wait(selector, fmt.Sprintf("document.querySelector(%q)?.checkVisibility()", selector))
	var at point
	p.eval(fmt.Sprintf(`(() => { const b = document.querySelector(%q).getBoundingClientRect();
		return { X: b.x + b.width / 2, Y: b.y + b.height / 2 } })()`, selector), &at)
	p.click(at)
}

func (p *page) key(key string, code int, modifiers int) {
	p.t.Helper()
	for _, kind := range []string{"rawKeyDown", "keyUp"} {
		p.send("Input.dispatchKeyEvent", map[string]any{
			"type": kind, "key": key, "windowsVirtualKeyCode": code, "modifiers": modifiers}, nil)
	}
}

func (p *page) enter() {
	p.t.Helper()
	p.send("Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": "Enter", "text": "\r", "windowsVirtualKeyCode": 13}, nil)
	p.send("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": "Enter", "windowsVirtualKeyCode": 13}, nil)
}

func (p *page) typeText(text string) {
	p.t.Helper()
	p.send("Input.insertText", map[string]any{"text": text}, nil)
}

// screenshot saves an image if FLAGS_TEST_SCREENSHOTS names a folder.
func (p *page) screenshot(name string) {
	dir := os.Getenv("FLAGS_TEST_SCREENSHOTS")
	if dir == "" {
		return
	}
	time.Sleep(1200 * time.Millisecond) // let the last frames finish
	var shot struct{ Data string }
	p.send("Page.captureScreenshot", nil, &shot)
	raw, _ := base64.StdEncoding.DecodeString(shot.Data)
	if err := os.WriteFile(filepath.Join(dir, name+".png"), raw, 0o644); err != nil {
		p.t.Error(err)
	}
}

// flagAt gives the window position of a flag's foot once the camera is still.
// Stillness is counted in drawn frames, not time: a slow computer may take
// longer to draw one frame than a fast one takes for a whole camera flight.
func (p *page) flagAt(id string) point {
	p.t.Helper()
	js := fmt.Sprintf(`new Promise((resolve) => {
		const giveUp = performance.now() + 25000;
		let last = "", still = 0;
		const stop = flagsMap.scene.postRender.addEventListener(() => {
			const s = flagsMap.screenPosition(%q), b = document.querySelector("#map").getBoundingClientRect();
			const now = s ? { X: s.x + b.x, Y: s.y + b.y } : { X: -1, Y: -1 };
			const { x, y, z } = flagsMap.camera.positionWC, key = JSON.stringify([now, x, y, z]);
			still = s && key === last ? still + 1 : 0;
			last = key;
			if (still >= 5 || performance.now() > giveUp) { stop(); resolve(now); }
			else setTimeout(() => flagsMap.scene.requestRender(), 30);
		});
		flagsMap.scene.requestRender();
	})`, id)
	var at point
	p.eval(js, &at)
	return at
}

// flagReaches waits for a flag to come to rest at a window position.
func (p *page) flagReaches(id string, want point, tolerance float64) {
	p.t.Helper()
	var at point
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if at = p.flagAt(id); near(at.X, want.X, tolerance) && near(at.Y, want.Y, tolerance) {
			return
		}
	}
	p.t.Errorf("the flag should be at %v, is at %v", want, at)
}

// eventually polls until a condition outside the page holds.
func eventually(ok func() bool) bool {
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return false
}

func near(a, b, tolerance float64) bool { return math.Abs(a-b) <= tolerance }

func TestBrowser(t *testing.T) {
	browser := needBrowser(t)
	t.Logf("using %s", browser)
	dir := t.TempDir()
	s := start(t, dir, "--no-open", "--port", freePort(t), "--data", filepath.Join(dir, "flags.json"))
	read := func() (st state) {
		s.call(t, "GET", "/api/state", nil, &st, 200)
		return st
	}
	p := openPage(t, browser, s.url)
	const row = `document.querySelector(".row.flag")`
	const selected = `document.querySelector(".row.selected .name")?.textContent`

	// Empty start: a hint, the globe and the coastline.
	p.wait("the empty state", `document.querySelector("#empty")?.checkVisibility()`)
	p.wait("the coastline", `window.flagsMap?.coastLines.length > 100`)
	p.wait("the globe surface", `flagsMap.scene.globe.tilesLoaded`)
	p.screenshot("1-empty")

	// Escape cancels placing.
	p.clickOn("#empty-add")
	p.wait("the placing hint", `document.querySelector("#placing").checkVisibility()`)
	p.key("Escape", 27, 0)
	p.wait("placing to stop", `!document.querySelector("#placing").checkVisibility()`)

	// Place a flag off centre and name it right away.
	spot := point{700, 350}
	p.clickOn("#empty-add")
	p.click(spot)
	p.wait("the name box", `document.activeElement.matches("input.rename")`)
	p.typeText("Base camp")
	p.enter()
	p.wait("the new name", row+`?.textContent === "Base camp"`)
	p.wait("no offer to undo a first name", `document.querySelector("#toast").hidden`)
	st := read()
	if len(st.Sets) != 1 || len(st.Flags) != 1 || st.Flags[0].Name != "Base camp" {
		t.Fatalf("after placing: %+v", st)
	}
	flag := st.Flags[0]
	p.flagReaches(flag.ID, spot, 1.5)
	p.screenshot("2-placed")

	// Clicking elsewhere deselects; clicking the flag selects it in the tree.
	p.click(point{800, 600})
	p.wait("nothing selected", `!document.querySelector(".row.selected")`)
	p.click(point{spot.X + 9, spot.Y - 21}) // on the cloth, not the foot
	p.wait("the flag to be selected", selected+` === "Base camp"`)

	// Drag it.
	p.drag(point{spot.X + 9, spot.Y - 21}, point{spot.X + 109, spot.Y + 39})
	p.wait("the move to be saved", `document.querySelector("#toast-text").textContent.startsWith("Moved")`)
	p.flagReaches(flag.ID, point{spot.X + 100, spot.Y + 60}, 1.5)
	if moved := read().Flags[0]; moved.Lat >= flag.Lat || moved.Lon <= flag.Lon {
		t.Errorf("dragged down and right, but %+v became %+v", flag, moved)
	}

	// Type exact coordinates; the map flies there.
	p.clickOn("#lat")
	p.eval(`document.querySelector("#lat").select()`, nil)
	p.typeText("48.8584, 2.2945")
	p.enter()
	p.wait("the coordinates to be saved", `document.querySelector("#lon").value === "2.2945"`)
	if !eventually(func() bool { f := read().Flags[0]; return f.Lat == 48.8584 && f.Lon == 2.2945 }) {
		t.Errorf("typed coordinates gave %+v", read().Flags[0])
	}
	p.flagReaches(flag.ID, point{750, 400}, 3)
	p.screenshot("3-flown")

	// Quick presses of the zoom button add up, and the flag stays centred.
	var height, closer float64
	const heightJS = `flagsMap.camera.positionCartographic.height`
	p.eval(heightJS, &height)
	for i := 0; i < 3; i++ {
		p.clickOn("#zoom-in")
	}
	p.wait("the zoom to finish", fmt.Sprintf("%s < %f", heightJS, height/7.9))
	p.flagAt(flag.ID)
	if p.eval(heightJS, &closer); !near(closer, height/8, height/800) {
		t.Errorf("three zoom steps went from %.0f to %.0f metres", height, closer)
	}

	// F2 renames, Delete removes, Ctrl+Z takes either back.
	p.clickOn(".row.flag .name")
	rename := func() {
		p.key("F2", 113, 0)
		p.wait("the name box", `document.activeElement.matches("input.rename")`)
		p.typeText("Tower")
		p.enter()
		p.wait("the new name", selected+` === "Tower"`)
		p.wait("the rename to be undoable", `document.querySelector("#toast-text").textContent === "Renamed “Base camp”"`)
	}
	rename()
	p.key("z", 90, 2)
	p.wait("the old name", selected+` === "Base camp"`)
	rename()
	p.key("Delete", 46, 0)
	p.wait("the flag to go", "!"+row)
	if n := len(read().Flags); n != 0 {
		t.Errorf("%d flags after Delete", n)
	}
	p.key("z", 90, 2)
	p.wait("the flag to return", row+`?.textContent === "Tower"`)

	// The flat map keeps north up and still picks and drags.
	p.clickOn("#view-2d")
	p.wait("the flat map", `flagsMap.mode === "2d"`)
	at := p.flagAt(flag.ID)
	p.screenshot("4-flat")
	before := read().Flags[0]
	p.drag(point{at.X + 9, at.Y - 21}, point{at.X + 89, at.Y - 21})
	p.wait("the 2D move to be saved", fmt.Sprintf(`document.querySelector("#lon").value !== "%v"`, before.Lon))
	if !eventually(func() bool {
		after := read().Flags[0]
		return after.Lon > before.Lon && near(after.Lat, before.Lat, 0.01)
	}) {
		t.Errorf("dragged right on the flat map, but %+v became %+v", before, read().Flags[0])
	}

	// Hiding the set removes its flags from the map only.
	p.clickOn(".row.set .eye")
	p.wait("the flag to be hidden", `flagsMap.flags.size === 0`)
	p.clickOn(".row.set .eye")
	p.wait("the flag to be shown", `flagsMap.flags.size === 1`)
	p.clickOn("#zoom-all")
	p.screenshot("5-flat-all")
	p.clickOn("#view-3d")
	p.wait("the globe", `flagsMap.mode === "3d"`)

	// A change that fails is reported, and the view then shows what is really
	// saved: here the flag was deleted elsewhere while this page still showed it.
	p.clickOn(".row.flag .name")
	s.call(t, "DELETE", "/api/items/"+flag.ID, nil, nil, 200)
	p.key("F2", 113, 0)
	p.wait("the name box", `document.activeElement.matches("input.rename")`)
	p.typeText("Lost")
	p.enter()
	p.wait("the failure to be shown", `document.querySelector("#toast-text").textContent === "that item no longer exists"`)
	p.wait("the deleted flag to leave the view", "!"+row+` && flagsMap.flags.size === 0`)
	p.mu.Lock()
	failed := s.url + "/api/flags/" + flag.ID // expected: reported as a 404 and in the console
	p.problems = slices.DeleteFunc(p.problems, func(problem string) bool {
		return problem == "404 for "+failed || strings.Contains(problem, `"url":"`+failed+`"`) && strings.Contains(problem, "404")
	})
	p.mu.Unlock()

	// Undoing an import brings back exactly what was there before.
	beforeImport := read()
	p.eval(`(() => {
		const file = new File([JSON.stringify({version: 1, sets: [{id: "i", name: "Imported"}],
			flags: [{id: "g", name: "Gift", setId: "i", lat: 1, lon: 2}]})], "gift.json");
		const files = new DataTransfer();
		files.items.add(file);
		const input = document.querySelector("#import-file");
		input.files = files.files;
		input.dispatchEvent(new Event("change"));
		return true;
	})()`, nil)
	p.wait("the import question", `document.querySelector("#import-dialog").open`)
	p.clickOn(`#import-dialog button[value="merge"]`)
	p.wait("the imported flag", row+`?.textContent === "Gift"`)
	if st := read(); len(st.Sets) != len(beforeImport.Sets)+1 || len(st.Flags) != len(beforeImport.Flags)+1 {
		t.Errorf("after importing one set and flag: %+v", st)
	}
	p.clickOn("#toast-undo")
	p.wait("the import to be undone", `document.querySelector("#toast-text").textContent.startsWith("Undone")`)
	if after := read(); fmt.Sprint(after) != fmt.Sprint(beforeImport) {
		t.Errorf("undoing the import gave\n%+v\nwant\n%+v", after, beforeImport)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.problems) > 0 {
		t.Errorf("problems in the browser:\n%s", strings.Join(p.problems, "\n"))
	}
	for _, url := range p.requests {
		if !strings.HasPrefix(url, s.url+"/") && !strings.HasPrefix(url, "blob:"+s.url) && !strings.HasPrefix(url, "data:") {
			t.Errorf("request to another host: %s", url)
		}
	}
	if len(p.requests) < 10 {
		t.Errorf("only %d requests seen, so the check above proves little", len(p.requests))
	}
}
