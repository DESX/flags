package e2e

import (
	"fmt"
	"path/filepath"
	"testing"
)

// A flick faster than the map is drawn used to turn the globe along with the
// flag. The events are made inside the page, as DevTools is too slow for that.
func TestQuickDragMovesOnlyTheFlag(t *testing.T) {
	browser := needBrowser(t)
	dir := t.TempDir()
	s := start(t, dir, "--no-open", "--port", freePort(t), "--data", filepath.Join(dir, "flags.json"))
	var set, flag item
	s.call(t, "POST", "/api/sets", map[string]any{"name": "Cities"}, &set, 201)
	s.call(t, "POST", "/api/flags", map[string]any{"name": "Rome", "setId": set.ID, "lat": 41.9, "lon": 12.5}, &flag, 201)
	p := openPage(t, browser, s.url)
	p.wait("the flag", `window.flagsMap?.flags.size === 1 && flagsMap.scene.globe.tilesLoaded`)
	from := p.flagAt(flag.ID)

	p.eval(`window.quickDrag = async (x, y, holdMs) => {
		const canvas = flagsMap.widget.canvas, before = flagsMap.camera.positionWC.clone();
		canvas.setPointerCapture = canvas.releasePointerCapture = () => {}; // made-up pointers cannot be captured
		const send = (type, dx, dy, buttons) => canvas.dispatchEvent(new PointerEvent(type, {
			bubbles: true, pointerId: 1, pointerType: "mouse", isPrimary: true,
			clientX: x + dx, clientY: y + dy, button: type === "pointermove" ? -1 : 0, buttons }));
		const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
		send("pointermove", 0, 0, 0);
		send("pointerdown", 0, 0, 1);
		send("pointermove", 40, 30, 1);
		if (holdMs) await sleep(holdMs);
		send("pointermove", 80, 60, 1);
		send("pointerup", 80, 60, 0);
		await sleep(1500);
		return Cesium.Cartesian3.distance(before, flagsMap.camera.positionWC);
	}; 0`, nil)
	quickDrag := func(at point, holdMs int) (metres float64) {
		p.eval(fmt.Sprintf(`quickDrag(%f, %f, %d)`, at.X, at.Y, holdMs), &metres)
		return metres
	}
	for i, holdMs := range []int{0, 100} {
		at := p.flagAt(flag.ID)
		if moved := quickDrag(point{at.X + 9, at.Y - 21}, holdMs); moved > 1 {
			t.Errorf("drag %d (held %d ms) also moved the map by %.0f km", i, holdMs, moved/1000)
		}
		p.flagReaches(flag.ID, point{from.X + 80*float64(i+1), from.Y + 60*float64(i+1)}, 1.5)
	}
	// Dragging the map itself still works afterwards.
	if moved := quickDrag(point{600, 300}, 100); moved < 1000 {
		t.Errorf("dragging the globe moved the camera by only %.0f metres", moved)
	}
}

// The map must also stay put, and the flag let go, when a drag does not simply
// start on a map at rest and end with the button.
func TestInterruptedDrags(t *testing.T) {
	browser := needBrowser(t)
	dir := t.TempDir()
	s := start(t, dir, "--no-open", "--port", freePort(t), "--data", filepath.Join(dir, "flags.json"))
	var set, flag item
	s.call(t, "POST", "/api/sets", map[string]any{"name": "Cities"}, &set, 201)
	s.call(t, "POST", "/api/flags", map[string]any{"name": "Rome", "setId": set.ID, "lat": 41.9, "lon": 12.5}, &flag, 201)
	p := openPage(t, browser, s.url)
	p.wait("the flag", `window.flagsMap?.flags.size === 1 && flagsMap.scene.globe.tilesLoaded`)
	from := p.flagAt(flag.ID)

	p.eval(`{
		const canvas = flagsMap.widget.canvas, { scene, camera } = flagsMap;
		canvas.setPointerCapture = canvas.releasePointerCapture = () => {}; // made-up pointers cannot be captured
		window.send = (type, x, y, more) => canvas.dispatchEvent(new PointerEvent(type, {
			bubbles: true, pointerId: 1, pointerType: "mouse", isPrimary: true, clientX: x, clientY: y,
			button: type === "pointermove" ? -1 : 0, buttons: type === "pointerup" ? 0 : 1, ...more }));
		window.frames = async (n) => {
			for (; n > 0; n--) await new Promise((resolve) => {
				const stop = scene.postRender.addEventListener(() => { stop(); setTimeout(resolve, 20); });
				scene.requestRender();
			});
		};
		window.mark = () => (window.marked = camera.positionWC.clone());
		window.moved = () => Cesium.Cartesian3.distance(marked, camera.positionWC);
	}; 0`, nil)
	run := func(js string, args ...any) (metres float64) {
		t.Helper()
		p.eval(fmt.Sprintf("(async () => {"+js+"; return moved(); })()", args...), &metres)
		return metres
	}
	still := func(what string, metres float64) {
		t.Helper()
		if metres > 1 {
			t.Errorf("%s moved the map by %.0f km", what, metres/1000)
		}
		p.wait("the map to accept the mouse again", `!flagsMap.drag && flagsMap.scene.screenSpaceCameraController.enableInputs`)
	}

	// Released while a modifier key is down: the flag is dropped all the same.
	still("a release with Ctrl", run(`const x = %f, y = %f; mark();
		send("pointerdown", x, y); send("pointermove", x + 40, y + 30); await frames(2);
		send("pointermove", x + 80, y + 60, { ctrlKey: true }); send("pointerup", x + 80, y + 60, { ctrlKey: true });
		await frames(3); send("pointermove", x + 200, y, { buttons: 0 }); await frames(10)`, from.X+9, from.Y-21))
	at := point{from.X + 80, from.Y + 60}
	p.flagReaches(flag.ID, at, 1.5)

	// Escape puts the flag back, and the button still being down moves nothing.
	still("dragging on after Escape", run(`const x = %f, y = %f; mark();
		send("pointerdown", x, y); send("pointermove", x + 40, y + 30); await frames(2);
		document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); await frames(2);
		send("pointermove", x + 100, y + 60); await frames(3); send("pointermove", x + 160, y + 90); await frames(3);
		send("pointerup", x + 160, y + 90); await frames(10)`, at.X+9, at.Y-21))
	p.flagReaches(flag.ID, at, 1.5)

	// Gripped while the camera is flying: the flight stops there and then. It is
	// a long one, so that it cannot be over before the drag on a slow computer.
	still("a drag during a flight", run(`const canvas = flagsMap.widget.canvas.getBoundingClientRect();
		flagsMap.camera.flyTo({ destination: Cesium.Cartesian3.fromDegrees(60, 10, 14e6), duration: 60 }); await frames(5);
		const foot = flagsMap.screenPosition(%q), x = foot.x + canvas.x + 9, y = foot.y + canvas.y - 21;
		send("pointerdown", x, y); mark();
		if (!flagsMap.drag) throw new Error("the flag was not gripped");
		send("pointermove", x + 40, y + 30); await frames(3);
		flagsMap.zoom(0.5); await frames(3); // nor does a zoom key move it
		send("pointermove", x + 80, y + 60); await frames(3);
		send("pointerup", x + 80, y + 60); await frames(10)`, flag.ID))

	// The map coasts again once it is dragged itself, whichever way that is.
	var inertia float64
	p.eval(`send("pointerdown", 600, 300, { button: 1, buttons: 4 });
		send("pointerup", 600, 300, { button: 1 }); flagsMap.scene.screenSpaceCameraController.inertiaSpin`, &inertia)
	if inertia >= 1 {
		t.Error("the map does not coast after a flag was moved")
	}
}
