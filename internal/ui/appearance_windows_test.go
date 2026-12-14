package ui

import (
	"testing"

	"github.com/egoist/mygo"

	"netshift/internal/model"
)

func scaledDisplay(scale float64, primary bool, x int) displayArea {
	// A 1920x1080 physical screen with a 40px taskbar, divided by its own DPI
	// scale to DIPs as mygo's Display.WorkArea reports it.
	w := int(1920 / scale)
	h := int((1080 - 40) / scale)
	return displayArea{X: x, Y: 0, W: w, H: h, Scale: scale, Primary: primary}
}

func within(g WindowGeometry, d displayArea) bool {
	return g.X >= d.X && g.Y >= d.Y && g.X+g.Width <= d.X+d.W && g.Y+g.Height <= d.Y+d.H && g.Width > 0 && g.Height > 0
}

func TestWindowPlacementClampsAtEveryDPIScaleAndSmallScreen(t *testing.T) {
	for _, scale := range []float64{1.0, 1.25, 1.5, 1.75, 2.0} {
		d := scaledDisplay(scale, true, 0)
		for _, tc := range []struct {
			name         string
			wantW, wantH int
			minW, minH   int
		}{
			{"main", 1020, 620, 920, 580},
			{"route", 980, 860, 720, 580},
			{"appearance", 780, 720, 680, 560},
			{"ping", 772, 712, 720, 580},
		} {
			g := fitWindowPlacement(tc.wantW, tc.wantH, tc.minW, tc.minH, nil, []displayArea{d})
			if !within(g, d) {
				t.Errorf("scale %.2f %s: geometry %+v overflows display %+v", scale, tc.name, g, d)
			}
			if g.Width > tc.wantW || g.Height > tc.wantH {
				t.Errorf("scale %.2f %s: grew past desired: %+v", scale, tc.name, g)
			}
			if g.MinWidth > g.Width || g.MinHeight > g.Height {
				t.Errorf("scale %.2f %s: minimum exceeds window: %+v", scale, tc.name, g)
			}
			// Centered within the work area.
			if g.X != d.X+(d.W-g.Width)/2 || g.Y != d.Y+(d.H-g.Height)/2 {
				t.Errorf("scale %.2f %s: not centered: %+v in %+v", scale, tc.name, g, d)
			}
		}
	}
	// A genuinely small screen: minimum sizes shrink to the work area.
	small := displayArea{W: 640, H: 480, Scale: 1.5, Primary: true}
	g := fitWindowPlacement(1020, 620, 920, 580, nil, []displayArea{small})
	if !within(g, small) || g.MinWidth != g.Width || g.MinHeight != g.Height {
		t.Errorf("small screen geometry = %+v in %+v", g, small)
	}
	if g.Width <= 0 || g.Height <= 0 {
		t.Errorf("small screen collapsed: %+v", g)
	}
}

func TestWindowPlacementRestoresClampsAndRecoversFromRemovedDisplay(t *testing.T) {
	primary := displayArea{X: 0, Y: 0, W: 1920, H: 1040, Scale: 1, Primary: true}
	secondary := displayArea{X: 1920, Y: 0, W: 1470, H: 900, Scale: 1.5, Label: "DELL"}
	displays := []displayArea{primary, secondary}

	// A visible saved placement is restored exactly.
	saved := model.WindowPlacement{X: 2200, Y: 60, Width: 900, Height: 700}
	g := fitWindowPlacement(1000, 700, 700, 500, &saved, displays)
	if g.Corrected || g.X != 2200 || g.Y != 60 || g.Width != 900 || g.Height != 700 {
		t.Errorf("visible saved placement changed: %+v", g)
	}
	// Partially off-screen is clamped onto the same display.
	partial := model.WindowPlacement{X: 3200, Y: 700, Width: 900, Height: 700}
	g = fitWindowPlacement(1000, 700, 700, 500, &partial, displays)
	if !g.Corrected || g.X+g.Width > secondary.X+secondary.W || g.Y+g.Height > secondary.Y+secondary.H || !within(g, secondary) {
		t.Errorf("partial placement not clamped onto secondary: %+v", g)
	}
	// A placement larger than the secondary work area shrinks into it.
	big := model.WindowPlacement{X: 1920, Y: 0, Width: 2000, Height: 1200}
	g = fitWindowPlacement(2000, 1200, 800, 600, &big, displays)
	if !within(g, secondary) || !g.Corrected || g.Width != secondary.W || g.Height != secondary.H {
		t.Errorf("oversized placement not clamped: %+v in %+v", g, secondary)
	}
	// The secondary display is removed: recenter on primary, keep/clamp size.
	savedOnRemoved := model.WindowPlacement{X: 2200, Y: 120, Width: 900, Height: 700}
	g = fitWindowPlacement(1000, 700, 700, 500, &savedOnRemoved, []displayArea{primary})
	if !g.Corrected || !within(g, primary) {
		t.Errorf("removed display placement not corrected: %+v", g)
	}
	if g.Width != 900 || g.Height != 700 || g.X != primary.X+(primary.W-900)/2 || g.Y != primary.Y+(primary.H-700)/2 {
		t.Errorf("removed display recenter = %+v", g)
	}
	// A saved maximized window keeps its normal rectangle and maximized flag.
	maxed := model.WindowPlacement{X: 100, Y: 80, Width: 1000, Height: 700, Maximized: true}
	g = fitWindowPlacement(1000, 700, 700, 500, &maxed, []displayArea{primary})
	if !g.Maximized || g.X != 100 || g.Y != 80 || g.Width != 1000 || g.Height != 700 {
		t.Errorf("maximized placement = %+v", g)
	}
	// With no display information the desired size is kept.
	g = fitWindowPlacement(800, 600, 700, 500, nil, nil)
	if g.Width != 800 || g.Height != 600 || g.MinWidth != 700 || g.MinHeight != 500 {
		t.Errorf("no-display geometry = %+v", g)
	}
}

func TestWindowPlacementCrossScreenMixedDPIAndMultiWindowSwitching(t *testing.T) {
	resetAppearanceForTest(t)
	primary := displayArea{X: 0, Y: 0, W: 1920, H: 1040, Scale: 1.0, Primary: true}
	secondary := displayArea{X: 1920, Y: 0, W: 1706, H: 920, Scale: 1.5, Label: "4K"}
	app := newAppearanceTestApp(t, t.TempDir())
	app.Appearance.displays = func() []displayArea { return []displayArea{primary, secondary} }
	app.Appearance.probeSystem = func() (bool, bool) { return false, false }
	if err := app.LoadAppearance(); err != nil {
		t.Fatal(err)
	}
	// Place windows on two displays and persist them.
	mainGeom := app.MainWindowGeometry(1020, 620, 920, 580)
	if !within(mainGeom, primary) {
		t.Errorf("main geometry = %+v", mainGeom)
	}
	routeSaved := model.WindowPlacement{X: 2200, Y: 100, Width: 900, Height: 700, Maximized: true}
	appearanceSaved := model.WindowPlacement{X: 2600, Y: 200, Width: 760, Height: 640}
	if err := app.saveWindowPlacements(map[string]model.WindowPlacement{
		"route":      routeSaved,
		"appearance": appearanceSaved,
	}); err != nil {
		t.Fatal(err)
	}
	// Saved route placement on the secondary display is restored without correction.
	routeGeom := app.fitWindowFor("route", 800, 700, 700, 560)
	if routeGeom.Corrected || routeGeom.X != routeSaved.X || routeGeom.Y != routeSaved.Y ||
		routeGeom.Width != routeSaved.Width || routeGeom.Height != routeSaved.Height || !routeGeom.Maximized {
		t.Errorf("route restore = %+v", routeGeom)
	}
	// The secondary display disappears: both child placements correct to primary.
	app.Appearance.displays = func() []displayArea { return []displayArea{primary} }
	routeGeom = app.fitWindowFor("route", 800, 700, 700, 560)
	if !routeGeom.Corrected || !within(routeGeom, primary) {
		t.Errorf("route after display removal = %+v", routeGeom)
	}
	appearanceGeom := app.fitWindowFor("appearance", 780, 720, 680, 560)
	if !appearanceGeom.Corrected || !within(appearanceGeom, primary) {
		t.Errorf("appearance after display removal = %+v", appearanceGeom)
	}
	// Saving one child's new placement keeps the other child and main intact.
	if err := app.saveWindowPlacements(map[string]model.WindowPlacement{
		"appearance": {X: 50, Y: 60, Width: 780, Height: 680},
	}); err != nil {
		t.Fatal(err)
	}
	loaded, err := app.store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	ws := loaded.WindowValue()
	if ws.Main != nil || ws.Children["route"] != routeSaved || ws.Children["appearance"].X != 50 {
		t.Errorf("multi-window settings = %+v", ws)
	}
	// The main window's initial placement is flushed on exit.
	app.Shutdown()
	loaded, err = app.store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if m := loaded.WindowValue().Main; m == nil || m.Width != mainGeom.Width || m.Height != mainGeom.Height {
		t.Errorf("main placement not flushed: %+v", m)
	}
}

type fakePlacedWindow struct {
	bounds      mygo.Rectangle
	maximized   bool
	minimized   bool
	setBoundsTo mygo.Rectangle
	sets        int
}

func (f *fakePlacedWindow) Bounds() mygo.Rectangle { return f.bounds }
func (f *fakePlacedWindow) SetBounds(r mygo.Rectangle) {
	f.bounds = r
	f.setBoundsTo = r
	f.sets++
}
func (f *fakePlacedWindow) IsMaximized() bool { return f.maximized }
func (f *fakePlacedWindow) IsMinimized() bool { return f.minimized }

func TestWindowPlacementReclampOpenWindowsAndShutdownFlush(t *testing.T) {
	resetAppearanceForTest(t)
	app := newAppearanceTestApp(t, t.TempDir())
	app.Appearance.probeSystem = func() (bool, bool) { return false, false }
	if err := app.LoadAppearance(); err != nil {
		t.Fatal(err)
	}
	primary := displayArea{X: 0, Y: 0, W: 1920, H: 1040, Scale: 1, Primary: true}
	secondary := displayArea{X: 1920, Y: 0, W: 1470, H: 900, Scale: 1.5}
	// An open child window was on the removed secondary display.
	w := &fakePlacedWindow{bounds: mygo.Rectangle{X: 2200, Y: 100, Width: 900, Height: 700}}
	updates := map[string]model.WindowPlacement{}
	app.reclampPlacedWindow("route", w, []displayArea{primary}, updates)
	if w.sets != 1 || w.Bounds().X != primary.X+(primary.W-900)/2 || w.Bounds().Y != primary.Y+(primary.H-700)/2 {
		t.Errorf("reclamp window = %+v sets=%d updates=%+v", w.Bounds(), w.sets, updates)
	}
	if updates["route"].X != w.Bounds().X || updates["route"].Width != 900 {
		t.Errorf("reclamp update = %+v", updates)
	}
	// A visible window is not moved or saved.
	visible := &fakePlacedWindow{bounds: mygo.Rectangle{X: 100, Y: 80, Width: 900, Height: 700}}
	updates = map[string]model.WindowPlacement{}
	app.reclampPlacedWindow("ping", visible, []displayArea{primary, secondary}, updates)
	if visible.sets != 0 || len(updates) != 0 {
		t.Errorf("visible window moved: sets=%d updates=%+v", visible.sets, updates)
	}
	// A maximized window keeps its remembered normal rectangle and flag.
	normal := model.WindowPlacement{X: 120, Y: 90, Width: 1000, Height: 700}
	app.rememberWindowPlacement("advanced", normal)
	maxed := &fakePlacedWindow{bounds: mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1040}, maximized: true}
	if err := app.captureWindowPlacement("advanced", maxed, false); err != nil {
		t.Fatal(err)
	}
	if got := app.Appearance.placements["advanced"]; got.Maximized != true || got.X != 120 || got.Width != 1000 {
		t.Errorf("maximized capture lost normal bounds: %+v", got)
	}
	// Shutdown flushes tracked placements to settings.json.
	app.rememberWindowPlacement("ping", model.WindowPlacement{X: 30, Y: 40, Width: 800, Height: 600})
	app.Shutdown()
	loaded, err := app.store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	ws := loaded.WindowValue()
	if ws.Children["ping"].Width != 800 || ws.Children["advanced"].Maximized != true || ws.Children["advanced"].Width != 1000 {
		t.Errorf("shutdown flush windows = %+v", ws)
	}
}
