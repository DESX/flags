package e2e

import (
	"fmt"
	"path/filepath"
	"testing"
)

// On the flat map, flags that reach over the date line used to be cut off there.
func TestFlagsAcrossTheDateLine(t *testing.T) {
	browser := needBrowser(t)
	dir := t.TempDir()
	s := start(t, dir, "--no-open", "--port", freePort(t), "--data", filepath.Join(dir, "flags.json"))
	var set, onLine, close, far item
	s.call(t, "POST", "/api/sets", map[string]any{"name": "Pacific"}, &set, 201)
	add := func(name string, lat, lon float64, out *item) {
		s.call(t, "POST", "/api/flags", map[string]any{"name": name, "setId": set.ID, "lat": lat, "lon": lon}, out, 201)
	}
	add("On the line", 10, 180, &onLine)
	add("Close to the line", 5, 178, &close)
	add("Away from it", -10, -170, &far)
	p := openPage(t, browser, s.url)
	// A small window, as drawing both sides of the line in software is slow.
	p.send("Emulation.setDeviceMetricsOverride", map[string]any{
		"width": 700, "height": 400, "deviceScaleFactor": 1, "mobile": false}, nil)
	p.wait("the flags", `window.flagsMap?.flags.size === 3 && flagsMap.scene.globe.tilesLoaded`)
	twins := `[...flagsMap.flags.values()].filter((f) => f.twin?.billboard.show).length`
	p.wait("no twins on the globe", twins+" === 0")

	p.clickOn("#view-2d")
	p.wait("the flat map", `flagsMap.mode === "2d"`)
	p.eval(`flagsMap.flyTo({ lat: 10, lon: 180 })`, nil)
	p.wait("the flight to end", `flagsMap.camera.positionCartographic.height < 5e6`)
	p.flagReaches(onLine.ID, point{500, 200}, 3)
	p.wait("two flags to be drawn on both sides", twins+" === 2")
	p.screenshot("dateline")

	// A twin hangs from the line, moved back by as much as its flag is before it.
	var twin struct{ Flag, Name, Want float64 }
	p.eval(fmt.Sprintf(`(() => {
		const { billboard, label, twin } = flagsMap.flags.get(%q);
		return {
			Flag: twin.billboard.pixelOffset.x - billboard.pixelOffset.x,
			Name: twin.label.pixelOffset.x - label.pixelOffset.x,
			Want: flagsMap.screenPosition(%[1]q).x - flagsMap.screenPosition(%q).x };
	})()`, close.ID, onLine.ID), &twin)
	if twin.Want > -20 || !near(twin.Flag, twin.Want, 1) || !near(twin.Name, twin.Want, 1) {
		t.Errorf("the twin is misplaced: %+v", twin)
	}

	// What can be clicked is what is drawn: the cloth and the name beyond the line.
	for _, c := range []struct {
		flag item
		dx   float64
		name string
	}{{onLine, 10, "On the line"}, {close, 90, "Close to the line"}} {
		p.click(point{400, 350})
		p.wait("nothing selected", `!document.querySelector(".row.selected")`)
		at := p.flagAt(c.flag.ID)
		p.click(point{at.X + c.dx, at.Y - 20})
		p.wait("a click beyond the line to select the flag",
			fmt.Sprintf(`document.querySelector(".row.selected .name")?.textContent === %q`, c.name))
	}

	p.clickOn("#view-3d")
	p.wait("the globe", `flagsMap.mode === "3d"`)
	p.wait("the twins to go", twins+" === 0")
}
