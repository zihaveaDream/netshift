package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// The first appearance pass set the mygo theme source only when the app was
// already ready, so the native source saved before Run was never applied and
// follow-system after a forced session could read the old forced source.
func TestAppearanceStartupSourceBeforeReadyAndFirstFrameSystemDark(t *testing.T) {
	resetAppearanceForTest(t)
	dir := t.TempDir()
	st := store.New(dir)
	if err := st.SaveSettings(model.Settings{Appearance: &model.AppearanceSettings{Theme: model.AppearanceThemeSystem}}); err != nil {
		t.Fatal(err)
	}
	app := newAppearanceTestApp(t, dir)
	var source string
	var sources []string
	app.Appearance.setNativeSource = func(s string) {
		source = s
		sources = append(sources, s)
	}
	ready := false
	app.Appearance.probeSystem = func() (bool, bool) {
		if !ready {
			return false, false // mygo cannot read the desktop before Run
		}
		if source == "system" {
			return true, false // the desktop is actually in dark mode
		}
		return false, false
	}
	if err := app.LoadAppearance(); err != nil {
		t.Fatal(err)
	}
	// Before WhenReady mygo.Theme.SetSource must already have been called.
	if source != "system" || len(sources) == 0 {
		t.Fatalf("native source before ready = %q calls=%v", source, sources)
	}
	// WhenReady re-resolves the system preference before the first window.
	ready = true
	app.RefreshAppearanceAfterReady()
	if !app.Appearance.SystemDark || !activePalette.Dark || colBackground != ui.Hex("#101620") {
		t.Fatalf("first frame system dark not applied: systemDark=%v activeDark=%v bg=%v", app.Appearance.SystemDark, activePalette.Dark, colBackground)
	}
	if source != "system" {
		t.Errorf("native source after refresh = %q", source)
	}

	// A saved explicit dark preference sets its source before ready too.
	dir2 := t.TempDir()
	st2 := store.New(dir2)
	if err := st2.SaveSettings(model.Settings{Appearance: &model.AppearanceSettings{Theme: model.AppearanceThemeDark}}); err != nil {
		t.Fatal(err)
	}
	app2 := newAppearanceTestApp(t, dir2)
	var source2 string
	app2.Appearance.setNativeSource = func(s string) { source2 = s }
	app2.Appearance.probeSystem = func() (bool, bool) { return false, false }
	if err := app2.LoadAppearance(); err != nil {
		t.Fatal(err)
	}
	if source2 != "dark" || !activePalette.Dark {
		t.Errorf("saved dark before ready: source=%q activeDark=%v", source2, activePalette.Dark)
	}
}

func TestAppearanceSwitchToSystemReadsRealSystemNotForcedDark(t *testing.T) {
	resetAppearanceForTest(t)
	dir := t.TempDir()
	st := store.New(dir)
	if err := st.SaveSettings(model.Settings{Appearance: &model.AppearanceSettings{Theme: model.AppearanceThemeDark}}); err != nil {
		t.Fatal(err)
	}
	app := newAppearanceTestApp(t, dir)
	nativeSource := ""
	app.Appearance.setNativeSource = func(s string) { nativeSource = s }
	actualSystemDark := false
	app.Appearance.probeSystem = func() (bool, bool) {
		// Mimic mygo.Theme.IsDark: a forced app source overrides the system.
		switch nativeSource {
		case "dark":
			return true, false
		case "light":
			return false, false
		default:
			return actualSystemDark, false
		}
	}
	if err := app.LoadAppearance(); err != nil {
		t.Fatal(err)
	}
	if nativeSource != "dark" || !activePalette.Dark {
		t.Fatalf("initial forced dark = source %q activeDark %v", nativeSource, activePalette.Dark)
	}
	// Choosing follow-system must switch the native source before probing.
	app.Appearance.Draft = model.AppearanceSettings{Theme: model.AppearanceThemeSystem}
	if err := app.appearanceApplyDraft(); err != nil {
		t.Fatal(err)
	}
	if nativeSource != "system" {
		t.Errorf("native source = %q, want system", nativeSource)
	}
	if app.Appearance.SystemDark || activePalette.Dark {
		t.Errorf("follow-system read the old forced dark: systemDark=%v activeDark=%v", app.Appearance.SystemDark, activePalette.Dark)
	}
	// And with the actual desktop dark, follow-system becomes dark.
	actualSystemDark = true
	app.onSystemAppearanceChanged()
	if !app.Appearance.SystemDark || !activePalette.Dark {
		t.Errorf("system dark change not followed: systemDark=%v activeDark=%v", app.Appearance.SystemDark, activePalette.Dark)
	}
}

func longAdapterApp(t *testing.T, displays []displayArea, name string) (*App, *fakePlacedWindow, WindowGeometry) {
	t.Helper()
	app := newAppearanceTestApp(t, t.TempDir())
	app.Appearance.displays = func() []displayArea { return displays }
	app.Appearance.probeSystem = func() (bool, bool) { return false, false }
	app.adapters = []netcfg.Adapter{{Name: name, Up: true, DHCP: true, IfType: 6, Category: netcfg.CategoryEthernet}}
	if err := app.LoadAppearance(); err != nil {
		t.Fatal(err)
	}
	geom := app.MainWindowGeometry(1020, 620, 920, 580)
	fake := &fakePlacedWindow{bounds: mygo.Rectangle{X: geom.X, Y: geom.Y, Width: geom.Width, Height: geom.Height}}
	return app, fake, geom
}

func TestMainWindowAutoWidenClampsToCurrentWorkArea(t *testing.T) {
	resetAppearanceForTest(t)
	// A 1920x1040 primary display plus an offset work area case below.
	primary := displayArea{X: 0, Y: 0, W: 1920, H: 1040, Scale: 1, Primary: true}
	longName := strings.Repeat("超长网卡名称", 20)
	app, fake, geom := longAdapterApp(t, []displayArea{primary}, longName)
	wantW, _ := app.IdealMainSize()
	if wantW <= geom.Width {
		t.Fatalf("test setup: long name does not need more room: want %d opened %d", wantW, geom.Width)
	}
	if !app.fitMainWindowPlaced(fake, geom.Width, geom.Height) {
		t.Fatal("default first-open window was not widened for the long adapter name")
	}
	maxW := primary.W - 48
	if maxW < 320 || maxW > primary.W {
		maxW = primary.W
	}
	wantNewW := wantW
	if wantNewW > maxW {
		wantNewW = maxW
	}
	if fake.bounds.Width != wantNewW || fake.bounds.Height != geom.Height {
		t.Errorf("widened bounds = %+v, want width %d height %d", fake.bounds, wantNewW, geom.Height)
	}
	if fake.bounds.X != primary.X+(primary.W-wantNewW)/2 {
		t.Errorf("widened window x = %d, want centered %d", fake.bounds.X, primary.X+(primary.W-wantNewW)/2)
	}
	if fake.bounds.X+fake.bounds.Width > primary.X+primary.W {
		t.Errorf("widened window crosses right edge: %+v", fake.bounds)
	}
	if p, ok := app.Appearance.placements["main"]; !ok || p.Width != wantNewW || p.X != fake.bounds.X {
		t.Errorf("placement cache not updated after widen: %+v", p)
	}
	// A second call is a no-op.
	if app.fitMainWindowPlaced(fake, geom.Width, geom.Height) {
		t.Error("second fit changed an already widened window")
	}

	// Offset work area: the grown window is centered/clamped inside it, not
	// across its right edge.
	offset := displayArea{X: 100, Y: 50, W: 1200, H: 800, Scale: 1.25, Primary: true}
	app2, fake2, geom2 := longAdapterApp(t, []displayArea{offset}, longName)
	if !app2.fitMainWindowPlaced(fake2, geom2.Width, geom2.Height) {
		t.Fatal("offset work area did not widen")
	}
	if fake2.bounds.X < offset.X || fake2.bounds.Y < offset.Y ||
		fake2.bounds.X+fake2.bounds.Width > offset.X+offset.W ||
		fake2.bounds.Y+fake2.bounds.Height > offset.Y+offset.H {
		t.Errorf("offset work area bounds overflow: %+v in %+v", fake2.bounds, offset)
	}
}

func TestMainWindowAutoWidenPreservesSavedMovedResizedAndMaximized(t *testing.T) {
	resetAppearanceForTest(t)
	primary := displayArea{X: 0, Y: 0, W: 1920, H: 1040, Scale: 1, Primary: true}
	longName := strings.Repeat("超长网卡名称", 20)

	// Memorized placement: even when the saved width is narrower than the long
	// adapter label wants, the saved rectangle is kept.
	dir := t.TempDir()
	st := store.New(dir)
	saved := model.WindowPlacement{X: 100, Y: 80, Width: 1000, Height: 600}
	if err := st.SaveSettings(model.Settings{Windows: &model.WindowSettings{Main: &saved}}); err != nil {
		t.Fatal(err)
	}
	app := newAppearanceTestApp(t, dir)
	app.Appearance.displays = func() []displayArea { return []displayArea{primary} }
	app.Appearance.probeSystem = func() (bool, bool) { return false, false }
	app.adapters = []netcfg.Adapter{{Name: longName, Up: true, DHCP: true, IfType: 6, Category: netcfg.CategoryEthernet}}
	if err := app.LoadAppearance(); err != nil {
		t.Fatal(err)
	}
	geom := app.MainWindowGeometry(1020, 620, 920, 580)
	if geom.Width != 1000 || geom.X != 100 || geom.Y != 80 {
		t.Fatalf("saved geometry not restored: %+v", geom)
	}
	fake := &fakePlacedWindow{bounds: mygo.Rectangle{X: geom.X, Y: geom.Y, Width: geom.Width, Height: geom.Height}}
	if app.fitMainWindowPlaced(fake, geom.Width, geom.Height) {
		t.Error("memorized window was auto-widened")
	}
	if fake.bounds.Width != 1000 || fake.bounds.X != 100 {
		t.Errorf("memorized window changed: %+v", fake.bounds)
	}

	// User shrank height only (width still equals the opened width).
	app2, fake2, geom2 := longAdapterApp(t, []displayArea{primary}, longName)
	fake2.bounds.Height = geom2.Height - 80
	before := fake2.bounds
	if app2.fitMainWindowPlaced(fake2, geom2.Width, geom2.Height) {
		t.Error("user-resized window was auto-widened")
	}
	if fake2.bounds != before {
		t.Errorf("user-resized window changed: %+v -> %+v", before, fake2.bounds)
	}

	// User moved the window without resizing it.
	app3, fake3, geom3 := longAdapterApp(t, []displayArea{primary}, longName)
	fake3.bounds.X -= 40
	before = fake3.bounds
	if app3.fitMainWindowPlaced(fake3, geom3.Width, geom3.Height) {
		t.Error("user-moved window was auto-widened")
	}
	if fake3.bounds != before {
		t.Errorf("user-moved window changed: %+v -> %+v", before, fake3.bounds)
	}
	// Once moved, moving it back still counts as moved.
	fake3.bounds = mygo.Rectangle{X: geom3.X, Y: geom3.Y, Width: geom3.Width, Height: geom3.Height}
	if app3.fitMainWindowPlaced(fake3, geom3.Width, geom3.Height) {
		t.Error("moved-then-restored window was auto-widened")
	}

	// Maximized window is preserved.
	app4, fake4, geom4 := longAdapterApp(t, []displayArea{primary}, longName)
	fake4.maximized = true
	fake4.bounds = mygo.Rectangle{X: 0, Y: 0, Width: primary.W, Height: primary.H}
	before = fake4.bounds
	if app4.fitMainWindowPlaced(fake4, geom4.Width, geom4.Height) {
		t.Error("maximized window was auto-widened")
	}
	if fake4.bounds != before {
		t.Errorf("maximized window changed: %+v -> %+v", before, fake4.bounds)
	}
}
