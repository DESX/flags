package e2e

import (
	"fmt"
	"path/filepath"
	"testing"
)

// A flick faster than the map is drawn used to turn the globe along with the
// flag. The events are made inside the page, as DevTools is too slow for that.
func TestQuickDragMovesOnlyTheFlag(t *testing.T) {
	browser := findBrowser()
	if browser == "" {
		t.Skip("no Chromium-family browser is installed")
	}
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
