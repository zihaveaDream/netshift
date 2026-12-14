package ui

import (
	"github.com/egoist/mygo"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// displayArea is one monitor's work area in DIPs, as mygo reports displays
// and as the placement tests simulate them. Scale is kept for diagnostics and
// tests at 100%..200%.
type displayArea struct {
	X, Y, W, H int
	Scale      float64
	Primary    bool
	Label      string
}

// WindowGeometry is the clamped placement and minimum size for a window.
type WindowGeometry struct {
	X, Y, Width, Height int
	MinWidth, MinHeight int
	Maximized           bool
	Corrected           bool
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func primaryDisplayArea(displays []displayArea) displayArea {
	for _, d := range displays {
		if d.Primary {
			return d
		}
	}
	return displays[0]
}

func bestDisplayForPlacement(p model.WindowPlacement, displays []displayArea) (displayArea, bool) {
	best := displayArea{}
	var bestArea int64
	found := false
	for _, d := range displays {
		if d.W <= 0 || d.H <= 0 {
			continue
		}
		ow := minInt(p.X+p.Width, d.X+d.W) - maxInt(p.X, d.X)
		oh := minInt(p.Y+p.Height, d.Y+d.H) - maxInt(p.Y, d.Y)
		if ow < 0 {
			ow = 0
		}
		if oh < 0 {
			oh = 0
		}
		area := int64(ow) * int64(oh)
		if area > bestArea {
			best, bestArea, found = d, area, true
		}
	}
	if !found {
		return displayArea{}, false
	}
	ow := minInt(p.X+p.Width, best.X+best.W) - maxInt(p.X, best.X)
	oh := minInt(p.Y+p.Height, best.Y+best.H) - maxInt(p.Y, best.Y)
	needW := minInt(100, p.Width)
	needH := minInt(50, p.Height)
	return best, ow >= needW && oh >= needH
}

func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// fitWindowPlacement computes a window rectangle clamped to the target
// display's work area. A saved placement that is still visible on a display
// is restored and only clamped when it no longer fits; a saved placement on
// a removed/off-screen display is recentered on the primary display; with no
// saved placement the desired size is fitted and centered on the primary
// display. All numbers are in DIPs, matching mygo's Display.WorkArea and
// WindowOptions coordinates, so mixed DPI displays are handled per display.
func fitWindowPlacement(wantW, wantH, minW, minH int, saved *model.WindowPlacement, displays []displayArea) WindowGeometry {
	if wantW < 1 {
		wantW = 800
	}
	if wantH < 1 {
		wantH = 600
	}
	if minW < 0 {
		minW = 0
	}
	if minH < 0 {
		minH = 0
	}
	res := WindowGeometry{}
	if len(displays) == 0 {
		if saved != nil && saved.Valid() {
			res.X, res.Y, res.Width, res.Height, res.Maximized = saved.X, saved.Y, saved.Width, saved.Height, saved.Maximized
		} else {
			res.Width, res.Height = wantW, wantH
		}
		res.MinWidth = minInt(res.Width, minW)
		res.MinHeight = minInt(res.Height, minH)
		return res
	}

	var target displayArea
	removed := false
	useSaved := saved != nil && saved.Valid()
	if useSaved {
		// Start from the saved size if the monitor it lived on is gone.
		wantW, wantH = saved.Width, saved.Height
		d, visible := bestDisplayForPlacement(*saved, displays)
		if visible {
			target = d
		} else {
			target = primaryDisplayArea(displays)
			removed = true
			res.Corrected = true
		}
	} else {
		target = primaryDisplayArea(displays)
	}
	if target.W <= 0 || target.H <= 0 {
		res.Width, res.Height = wantW, wantH
		res.MinWidth = minInt(res.Width, minW)
		res.MinHeight = minInt(res.Height, minH)
		return res
	}

	w, h := wantW, wantH
	x, y := 0, 0
	if useSaved && !removed {
		if w > target.W {
			w = target.W
			res.Corrected = true
		}
		if h > target.H {
			h = target.H
			res.Corrected = true
		}
		x = clampInt(saved.X, target.X, target.X+target.W-w)
		y = clampInt(saved.Y, target.Y, target.Y+target.H-h)
		if x != saved.X || y != saved.Y {
			res.Corrected = true
		}
		res.Maximized = saved.Maximized
	} else {
		margin := 48
		maxW := target.W - margin
		if maxW < 320 || maxW > target.W {
			maxW = target.W
		}
		maxH := target.H - margin
		if maxH < 240 || maxH > target.H {
			maxH = target.H
		}
		if w > maxW {
			w = maxW
			if useSaved {
				res.Corrected = true
			}
		}
		if h > maxH {
			h = maxH
			if useSaved {
				res.Corrected = true
			}
		}
		if w < 1 {
			w = maxW
		}
		if h < 1 {
			h = maxH
		}
		x = target.X + (target.W-w)/2
		y = target.Y + (target.H-h)/2
		if useSaved && saved.Maximized {
			res.Maximized = true
		}
	}
	res.X, res.Y, res.Width, res.Height = x, y, w, h
	res.MinWidth = minInt(w, minW)
	res.MinHeight = minInt(h, minH)
	return res
}

// displayAreasFromMygo converts mygo's DIP display list.
func displayAreasFromMygo(list []mygo.Display) []displayArea {
	out := make([]displayArea, 0, len(list))
	for _, d := range list {
		if d.WorkArea.Width <= 0 || d.WorkArea.Height <= 0 {
			continue
		}
		scale := d.ScaleFactor
		if scale <= 0 {
			scale = 1
		}
		out = append(out, displayArea{
			X: d.WorkArea.X, Y: d.WorkArea.Y, W: d.WorkArea.Width, H: d.WorkArea.Height,
			Scale: scale, Primary: d.Primary, Label: d.Label,
		})
	}
	return out
}

// windowDisplayAreas returns the real monitors when mygo is ready, the
// injected list in tests, or the system work area as a single fallback.
func (a *App) windowDisplayAreas() []displayArea {
	if a.Appearance.displays != nil {
		return a.Appearance.displays()
	}
	if mygo.App.IsReady() {
		if ds := displayAreasFromMygo(mygo.Screen.Displays()); len(ds) > 0 {
			return ds
		}
	}
	w, h, scale := netcfg.WorkAreaDIPs()
	if w > 0 && h > 0 {
		return []displayArea{{X: 0, Y: 0, W: w, H: h, Scale: scale, Primary: true}}
	}
	return nil
}

// savedWindowPlacement returns the stored placement for a window key.
func (a *App) savedWindowPlacement(key string) (model.WindowPlacement, bool) {
	if a.Overview.SettingsLoaded || a.store != nil {
		a.overviewEnsureSettings()
	}
	ws := a.Overview.Settings.WindowValue()
	if key == "main" {
		if ws.Main != nil && ws.Main.Valid() {
			return *ws.Main, true
		}
		return model.WindowPlacement{}, false
	}
	p, ok := ws.Children[key]
	if ok && p.Valid() {
		return p, true
	}
	return model.WindowPlacement{}, false
}

// fitWindowFor opens geometry for key from its saved placement and the
// current displays.
func (a *App) fitWindowFor(key string, wantW, wantH, minW, minH int) WindowGeometry {
	saved, ok := a.savedWindowPlacement(key)
	var sp *model.WindowPlacement
	if ok {
		sp = &saved
	}
	return fitWindowPlacement(wantW, wantH, minW, minH, sp, a.windowDisplayAreas())
}

// MainWindowGeometry computes the main window's initial placement/size.
func (a *App) MainWindowGeometry(wantW, wantH, minW, minH int) WindowGeometry {
	a.appearanceEnsureLoaded()
	saved, hadSaved := a.savedWindowPlacement("main")
	var sp *model.WindowPlacement
	if hadSaved {
		sp = &saved
	}
	geom := fitWindowPlacement(wantW, wantH, minW, minH, sp, a.windowDisplayAreas())
	p := model.WindowPlacement{X: geom.X, Y: geom.Y, Width: geom.Width, Height: geom.Height, Maximized: geom.Maximized}
	a.rememberWindowPlacement("main", p)
	mainWindowFitStates[a] = &mainWindowFitState{opened: p, hadSaved: hadSaved}
	return geom
}

// FitMainWindowSize clamps a desired main window size to the display the main
// window is on (or the primary display), without forcing a minimum larger
// than the available work area.
func (a *App) FitMainWindowSize(wantW, wantH int) (int, int) {
	displays := a.windowDisplayAreas()
	if len(displays) == 0 {
		return wantW, wantH
	}
	target := primaryDisplayArea(displays)
	if a.main != nil && !a.main.IsDestroyed() {
		b := a.main.Bounds()
		if b.Width > 0 && b.Height > 0 {
			if d, ok := bestDisplayForPlacement(model.WindowPlacement{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height}, displays); ok {
				target = d
			}
		}
	}
	maxW, maxH := target.W-48, target.H-48
	if maxW < 320 || maxW > target.W {
		maxW = target.W
	}
	if maxH < 240 || maxH > target.H {
		maxH = target.H
	}
	w, h := wantW, wantH
	if maxW > 0 && w > maxW {
		w = maxW
	}
	if maxH > 0 && h > maxH {
		h = maxH
	}
	if w < 1 {
		w = target.W
	}
	if h < 1 {
		h = target.H
	}
	return w, h
}

// placedWindow is the part of *mygo.Window the placement tracker uses, so
// display-change re-clamping and main-window auto expansion can be tested
// with a fake window.
type placedWindow interface {
	Bounds() mygo.Rectangle
	SetBounds(mygo.Rectangle)
	IsMaximized() bool
	IsMinimized() bool
}

// mainWindowFitState remembers how the main window was opened, so the
// post-load auto widen can tell a first default-size window from a memorized,
// moved/resized or maximized one. It lives beside the window placement code
// and is keyed by App so tests and production never share state.
type mainWindowFitState struct {
	opened         model.WindowPlacement
	hadSaved       bool
	movedOrResized bool
}

var mainWindowFitStates = map[*App]*mainWindowFitState{}

func boundsNear(p mygo.Rectangle, want model.WindowPlacement) bool {
	near := func(a, b int) bool {
		d := a - b
		if d < 0 {
			d = -d
		}
		return d <= 2
	}
	return near(p.X, want.X) && near(p.Y, want.Y) && near(p.Width, want.Width) && near(p.Height, want.Height)
}

func (a *App) noteMainWindowBounds(key string, w placedWindow) {
	if key != "main" || w == nil || w.IsMaximized() || w.IsMinimized() {
		return
	}
	st := mainWindowFitStates[a]
	if st == nil {
		return
	}
	if !boundsNear(w.Bounds(), st.opened) {
		st.movedOrResized = true
	}
}

// FitMainWindowToAdapters grows a default first-open main window once the
// adapters are known, clamped and re-centered on the display it currently
// sits on. A window restored from settings, moved/resized by the user, or
// maximized is left untouched.
func (a *App) FitMainWindowToAdapters(win *mygo.Window, openedW, openedH int) {
	if win == nil || win.IsDestroyed() {
		return
	}
	a.fitMainWindowPlaced(win, openedW, openedH)
}

func (a *App) fitMainWindowPlaced(win placedWindow, openedW, openedH int) bool {
	if win == nil || win.IsMinimized() || win.IsMaximized() {
		return false
	}
	st := mainWindowFitStates[a]
	if st == nil || st.hadSaved || st.opened.Maximized || st.movedOrResized {
		return false
	}
	cur := win.Bounds()
	if cur.Width <= 0 || cur.Height <= 0 {
		return false
	}
	// Also detect a move/resize whose event has not been delivered yet.
	if !boundsNear(cur, st.opened) {
		st.movedOrResized = true
		return false
	}
	wantW, _ := a.IdealMainSize()
	displays := a.windowDisplayAreas()
	if len(displays) == 0 {
		return false
	}
	target, ok := bestDisplayForPlacement(model.WindowPlacement{X: cur.X, Y: cur.Y, Width: cur.Width, Height: cur.Height}, displays)
	if !ok {
		target = primaryDisplayArea(displays)
	}
	if target.W <= 0 || target.H <= 0 {
		return false
	}
	maxW := target.W - 48
	if maxW < 320 || maxW > target.W {
		maxW = target.W
	}
	newW := wantW
	if newW > maxW {
		newW = maxW
	}
	if newW <= cur.Width {
		return false
	}
	newH := cur.Height
	newX := target.X + (target.W-newW)/2
	if target.W < newW {
		newX = target.X
	}
	newY := cur.Y
	if maxY := target.Y + target.H - newH; maxY >= target.Y {
		newY = clampInt(newY, target.Y, maxY)
	} else {
		newY = target.Y
	}
	if newX == cur.X && newY == cur.Y && newW == cur.Width {
		return false
	}
	win.SetBounds(mygo.Rectangle{X: newX, Y: newY, Width: newW, Height: newH})
	a.rememberWindowPlacement("main", model.WindowPlacement{X: newX, Y: newY, Width: newW, Height: newH})
	return true
}

func (a *App) rememberWindowPlacement(key string, p model.WindowPlacement) {
	if !p.Valid() {
		return
	}
	if a.Appearance.placements == nil {
		a.Appearance.placements = map[string]model.WindowPlacement{}
	}
	a.Appearance.placements[key] = p
}

// captureWindowPlacement records a window's current bounds. A maximized
// window keeps its remembered normal rectangle and only sets Maximized.
func (a *App) captureWindowPlacement(key string, w placedWindow, persist bool) error {
	if w == nil || w.IsMinimized() {
		return nil
	}
	p, ok := a.Appearance.placements[key]
	if !ok {
		p, _ = a.savedWindowPlacement(key)
	}
	if w.IsMaximized() {
		if !p.Valid() {
			b := w.Bounds()
			p = model.WindowPlacement{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height}
		}
		p.Maximized = true
	} else {
		b := w.Bounds()
		if b.Width <= 0 || b.Height <= 0 {
			return nil
		}
		p = model.WindowPlacement{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height}
	}
	a.rememberWindowPlacement(key, p)
	if persist {
		return a.saveWindowPlacements(map[string]model.WindowPlacement{key: p})
	}
	return nil
}

// saveWindowPlacements merges placements into settings.json atomically,
// preserving appearance, favorites, wizard combinations and unknown fields.
func (a *App) saveWindowPlacements(updates map[string]model.WindowPlacement) error {
	if len(updates) == 0 {
		return nil
	}
	err := a.saveSettingsWith(func(s *model.Settings) {
		wsec := s.WindowValue()
		for key, p := range updates {
			if !p.Valid() {
				continue
			}
			if key == "main" {
				copied := p
				wsec.Main = &copied
				continue
			}
			if wsec.Children == nil {
				wsec.Children = map[string]model.WindowPlacement{}
			}
			wsec.Children[key] = p
		}
		s.Windows = &wsec
	})
	if err != nil {
		a.Overview.SettingsErr = err.Error()
	}
	return err
}

// flushWindowPlacements writes all tracked window positions on exit.
func (a *App) flushWindowPlacements() error {
	if len(a.Appearance.placements) == 0 || a.store == nil {
		return nil
	}
	updates := make(map[string]model.WindowPlacement, len(a.Appearance.placements))
	for k, p := range a.Appearance.placements {
		if p.Valid() {
			updates[k] = p
		}
	}
	if len(updates) == 0 {
		return nil
	}
	return a.saveWindowPlacements(updates)
}

// hookWindow tracks move/resize and saves on close.
func (a *App) hookWindow(key string, w *mygo.Window) {
	if w == nil {
		return
	}
	changed := func() {
		a.noteMainWindowBounds(key, w)
		_ = a.captureWindowPlacement(key, w, false)
	}
	w.OnMove(changed)
	w.OnResize(changed)
	w.OnClose(func(_ *mygo.CloseEvent) {
		_ = a.captureWindowPlacement(key, w, true)
		if key == "main" {
			delete(mainWindowFitStates, a)
		}
	})
}

// HookMainWindow starts tracking the main window's placement.
func (a *App) HookMainWindow(w *mygo.Window) { a.hookWindow("main", w) }

// onDisplaysChanged re-clamps every open window to the remaining displays
// and saves any corrected placement.
func (a *App) onDisplaysChanged() {
	displays := a.windowDisplayAreas()
	if len(displays) == 0 {
		return
	}
	updates := map[string]model.WindowPlacement{}
	if a.main != nil && !a.main.IsDestroyed() {
		a.reclampOpenWindow("main", a.main, displays, updates)
	}
	for key, w := range a.wins {
		if w != nil && !w.IsDestroyed() {
			a.reclampOpenWindow(key, w, displays, updates)
		}
	}
	if len(updates) > 0 {
		_ = a.saveWindowPlacements(updates)
	}
}

func (a *App) reclampOpenWindow(key string, w *mygo.Window, displays []displayArea, updates map[string]model.WindowPlacement) {
	a.reclampPlacedWindow(key, w, displays, updates)
}

// reclampPlacedWindow is the testable part of display-change correction.
func (a *App) reclampPlacedWindow(key string, w placedWindow, displays []displayArea, updates map[string]model.WindowPlacement) {
	if w == nil || w.IsMinimized() {
		return
	}
	var saved model.WindowPlacement
	if w.IsMaximized() {
		if p, ok := a.Appearance.placements[key]; ok {
			saved = p
		} else {
			b := w.Bounds()
			saved = model.WindowPlacement{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height, Maximized: true}
		}
	} else {
		b := w.Bounds()
		if b.Width <= 0 || b.Height <= 0 {
			return
		}
		saved = model.WindowPlacement{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height}
	}
	if !saved.Valid() {
		return
	}
	geom := fitWindowPlacement(saved.Width, saved.Height, 1, 1, &saved, displays)
	if !geom.Corrected {
		return
	}
	p := model.WindowPlacement{X: geom.X, Y: geom.Y, Width: geom.Width, Height: geom.Height, Maximized: geom.Maximized}
	a.rememberWindowPlacement(key, p)
	updates[key] = p
	if !w.IsMaximized() {
		w.SetBounds(mygo.Rectangle{X: p.X, Y: p.Y, Width: p.Width, Height: p.Height})
	}
}
