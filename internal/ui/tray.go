package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"netshift/internal/assets"
	"netshift/internal/model"
	"netshift/internal/recommend"
)

// trayEnvEntry is one environment entry of the tray's 切换网络环境 submenu.
type trayEnvEntry struct {
	ID    string
	Name  string
	Label string
}

// SetupTray creates the Windows notification-area tray icon with quick preset
// switching, DHCP restore and window show/quit actions. While the first load
// runs the menu says so and offers nothing that writes.
func (a *App) SetupTray() {
	a.Launch.TrayUsable = false
	a.localeEnsureLoaded()
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "com.oayy.netshift.tray",
		Icon:    assets.IconPNG,
		ToolTip: a.trayTooltip(),
		Menu:    a.buildTrayMenu(),
	})
	if err != nil {
		return
	}
	tray.OnClick(func() {
		a.showMainWindow()
	})
	a.tray = tray
	a.Launch.TrayUsable = true
	// The menu just built is the current content; it is rebuilt only when
	// that changes.
	a.trayFP = a.trayFingerprint()
}

// RefreshTrayMenu rebuilds the tray context menu when its content — the
// active adapter, the saved profiles and their categories, the matched
// recommendations, the environment list and the loading state — changed
// since it was last built; an unchanged menu is left alone, so a refresh
// that found nothing new costs no rebuild.
func (a *App) RefreshTrayMenu() {
	if a.isClosed() {
		return
	}
	fp := a.trayFingerprint()
	if fp == a.trayFP {
		return
	}
	a.trayFP = fp
	menu := a.buildTrayMenu()
	if a.setTrayMenu != nil {
		a.setTrayMenu(menu)
		return
	}
	if a.tray == nil {
		return
	}
	a.tray.SetMenu(menu)
}

// trayMatchedRecommendations computes the profiles that match the local
// environment for the tray's 匹配方案 section. The result is pure with
// respect to the saved state; a source error is returned for display.
func (a *App) trayMatchedRecommendations(now time.Time) ([]recommendationItem, string) {
	a.ensureProfilePrefs()
	a.ensureRecommendations()
	env, err := a.recommendationIdentity()
	if err != nil {
		return nil, err.Error()
	}
	if env.Normalized().Empty() {
		return nil, ""
	}
	res := recommend.Compute(env, a.profiles, a.Pre.Prefs, a.Pre.Rec, now)
	items := make([]recommendationItem, 0, len(res.Candidates))
	for _, c := range res.Candidates {
		items = append(items, recommendationItem{
			ProfileName: c.ProfileName, Score: c.Score,
			Reasons: append([]string(nil), c.Reasons...), Bound: c.Bound,
		})
	}
	return items, ""
}

// trayEnvironments returns the cached environment list for the tray's
// 切换网络环境 submenu, loading environments.json once when the app has not
// read it yet. A read failure is returned as text rather than hidden.
func (a *App) trayEnvironments() ([]trayEnvEntry, string) {
	if !a.Env.Loaded && !a.isLoading() {
		a.loadEnvironments()
	}
	if a.Env.LoadErr != "" {
		return nil, a.Env.LoadErr
	}
	out := make([]trayEnvEntry, 0, len(a.Env.Envs))
	for _, env := range a.Env.Envs {
		if env == nil {
			continue
		}
		label := env.Name
		if env.Note != "" {
			label += " · " + env.Note
		}
		out = append(out, trayEnvEntry{ID: env.ID, Name: env.Name, Label: label})
	}
	return out, ""
}

// trayFingerprint is everything the tray menu shows or would apply: the
// loading state, the active adapter's identity and configuration, the
// adapter list for the adapter switch entry, each listed profile's name,
// address mode and configuration, its pinned flag and recent-use statistics,
// the recommendation bindings/ignores and the environment list. The profile
// Usage count stays out: counting a use must not by itself rebuild the menu
// (the preference statistics it updates with countProfileUse do).
func (a *App) trayFingerprint() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v|%s|", a.Loading, currentUILanguage())
	if ad, ok := a.currentAdapterOK(); ok {
		fmt.Fprintf(&b, "%s|%s|%v|%v|%v|%v|", ad.GUID, ad.Label(), ad.IPv4, ad.Masks, ad.Gateways, ad.DNS)
	} else {
		b.WriteString("|")
	}
	a.ensureProfilePrefs()
	a.ensureRecommendations()
	for _, ad := range a.adapters {
		fmt.Fprintf(&b, "ad=%s|%s;%v;%v;%v;", ad.GUID, ad.Label(), ad.IPv4, ad.Masks, ad.Gateways)
	}
	fmt.Fprintf(&b, "|prefsErr=%s|recErr=%s|", a.Pre.PrefsErr, a.Pre.RecErr)
	for _, p := range a.profiles {
		pref := a.Pre.Prefs.Pref(p.Name)
		fmt.Fprintf(&b, "%s|%s|%s|%v|%v|%v|%v|%v|pin=%v|last=%d|use=%d;",
			p.Name, p.Location, p.Computer, p.DHCP, p.IPv4, p.Masks, p.Gateways, p.DNS,
			pref.Pinned, pref.LastUsedAt.UnixNano(), pref.UseCount)
	}
	for _, bind := range a.Pre.Rec.Bindings {
		fmt.Fprintf(&b, "|b=%s|%x", bind.ProfileName, hashLocalValue(bind.EnvironmentKey))
	}
	for _, ig := range a.Pre.Rec.Ignored {
		fmt.Fprintf(&b, "|i=%s|%x", ig.ProfileName, hashLocalValue(ig.EnvironmentKey))
	}
	b.WriteString("|")
	b.WriteString(a.localSupplementFingerprint())
	if !a.Loading {
		envs, envErr := a.trayEnvironments()
		fmt.Fprintf(&b, "|envErr=%s", envErr)
		for _, e := range envs {
			fmt.Fprintf(&b, "|e=%s:%s:%s", e.ID, e.Name, e.Label)
		}
	}
	return b.String()
}

// applyProfileNamed applies the saved profile named name as it is now, not
// as it was when the menu item was built: a profile edited in between is
// applied with its current addresses, gateways and DNS, and one that is
// gone is refused.
func (a *App) applyProfileNamed(name string) {
	p := a.profileNamed(name)
	if p == nil {
		a.setStatus("✗ 未找到方案「" + name + "」，未执行")
		return
	}
	a.applyProfile(p.Clone())
}

// traySelectAdapter switches the main window's adapter by its current label;
// it changes only the app's selection, never the system.
func (a *App) traySelectAdapter(label string) {
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能切换网卡")
		return
	}
	before := a.adapter
	a.selectAdapterByLabel(label)
	if a.adapter == before {
		// The adapter went away since the menu was built: re-read the latest
		// list rather than silently doing nothing.
		if _, ok := a.currentAdapterOK(); !ok || a.adapterChoice() != label {
			a.setStatus("⚠ 网卡「" + label + "」已不在当前列表中，请刷新网卡数据")
		}
	}
}

// trayPreviewEnvironment re-reads environments.json, resolves the environment
// by its stable ID and starts the existing preview flow. It writes nothing;
// the preview still needs the user's confirmation.
func (a *App) trayPreviewEnvironment(id string) {
	if a.isClosed() {
		return
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能切换环境")
		return
	}
	// Always re-read the file on click: the menu item may be older than an
	// edit, rename or deletion made elsewhere.
	a.loadEnvironments()
	if a.Env.LoadErr != "" {
		a.setStatus("✗ 读取网络环境失败，未预览：" + a.Env.LoadErr)
		return
	}
	if env := a.envByID(id); env == nil {
		a.setStatus("✗ 网络环境已不存在（ID " + id + "），未预览")
		return
	}
	if a.main != nil {
		a.openEnvironments()
	}
	a.envPreviewByID(id)
}

func (a *App) showMainWindow() {
	w := a.launchWindow()
	if w == nil || w.IsDestroyed() {
		return
	}
	if w.IsMinimized() {
		w.Restore()
	}
	w.Show()
	w.Focus()
}

func (a *App) buildTrayMenu() *mygo.Menu {
	a.menuBuilds++
	a.localeEnsureLoaded()
	a.ensureProfilePrefs()
	a.ensureRecommendations()
	adLabel := tr("tray.adapter_none")
	if ad, ok := a.currentAdapterOK(); ok {
		adLabel = trf("tray.adapter_prefix", map[string]string{"name": ad.Label()})
	}
	if a.Loading {
		adLabel = tr("tray.adapter_loading")
	}
	items := []*mygo.MenuItem{
		{
			Label: tr("tray.show_main"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.showMainWindow() },
		},
		{
			Label:    adLabel,
			Disabled: true,
		},
		mygo.Separator(),
	}

	// 网卡 entry: switch the selected adapter.
	adapterItem := &mygo.MenuItem{Label: tr("tray.switch_adapter")}
	if a.Loading {
		adapterItem.Disabled = true
		adapterItem.Submenu = []*mygo.MenuItem{{Label: tr("tray.adapters_loading"), Disabled: true}}
	} else if len(a.adapters) == 0 {
		adapterItem.Disabled = true
		adapterItem.Submenu = []*mygo.MenuItem{{Label: tr("tray.adapters_none"), Disabled: true}}
	} else {
		for _, ad := range a.adapters {
			label := ad.Label()
			adapterItem.Submenu = append(adapterItem.Submenu, &mygo.MenuItem{
				Label: label,
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.traySelectAdapter(label) },
			})
		}
	}
	items = append(items, adapterItem)

	// 环境切换 entry: the latest environment list; clicking a name opens the
	// existing preview and confirmation instead of writing anything.
	envItem := &mygo.MenuItem{Label: tr("tray.switch_environment")}
	if a.Loading {
		envItem.Disabled = true
		envItem.Submenu = []*mygo.MenuItem{{Label: tr("tray.env_loading"), Disabled: true}}
	} else {
		envs, envErr := a.trayEnvironments()
		switch {
		case envErr != "":
			envItem.Disabled = true
			envItem.Submenu = []*mygo.MenuItem{{Label: trf("tray.env_load_failed", map[string]string{"error": envErr}), Disabled: true}}
		case len(envs) == 0:
			envItem.Disabled = true
			envItem.Submenu = []*mygo.MenuItem{{Label: tr("tray.env_none"), Disabled: true}}
		default:
			for _, e := range envs {
				id := e.ID
				envItem.Submenu = append(envItem.Submenu, &mygo.MenuItem{
					Label: e.Label,
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.trayPreviewEnvironment(id) },
				})
			}
		}
	}
	items = append(items, envItem)

	if a.Loading {
		items = append(items, &mygo.MenuItem{Label: tr("tray.profiles_loading"), Disabled: true})
	} else if len(a.profiles) == 0 {
		items = append(items, &mygo.MenuItem{
			Label:    tr("tray.profiles_none"),
			Disabled: true,
		})
	} else {
		items = append(items, a.trayProfileSections()...)
	}

	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{
			Label:    tr("tray.restore_dhcp"),
			Disabled: a.Loading,
			Click:    func(_ *mygo.MenuItem, _ *mygo.Window) { a.applyDHCP() },
		},
	)
	if _, ok := a.currentSnapshot(); ok && !a.Loading {
		items = append(items, &mygo.MenuItem{
			Label: tr("tray.rollback"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.rollbackSnapshot() },
		})
	} else {
		items = append(items, &mygo.MenuItem{Label: tr("tray.rollback"), Disabled: true})
	}
	items = append(items,
		&mygo.MenuItem{
			Label: tr("tray.diag"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.showMainWindow()
				a.openDiag()
			},
		},
		&mygo.MenuItem{
			Label: tr("tray.sysnet"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.showMainWindow()
				a.openSysNet()
			},
		},
		&mygo.MenuItem{
			Label:    tr("tray.refresh"),
			Disabled: a.Loading,
			Click:    func(_ *mygo.MenuItem, _ *mygo.Window) { a.refreshData() },
		},
		mygo.Separator(),
		&mygo.MenuItem{
			Label: tr("tray.quit"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				// Temporary configurations pending: the main window asks what to
				// do with them first (RequestQuit); otherwise quitApp at once.
				a.RequestQuit(a.quitApp)
			},
		},
	)
	return mygo.NewMenu(items)
}

// trayProfileSub is the short detail in a 切换方案 label: the primary address,
// or DHCP for an automatic profile.
func trayProfileSub(p model.Profile) string {
	sub := "DHCP"
	if !p.DHCP && p.PrimaryIP() != "" {
		sub = p.PrimaryIP()
	}
	return sub
}

// trayProfileItem builds the top-level 切换方案 menu item for one profile.
func (a *App) trayProfileItem(p model.Profile) *mygo.MenuItem {
	name := p.Name
	return &mygo.MenuItem{
		Label: trf("tray.profile_switch", map[string]string{"name": name, "sub": trayProfileSub(p)}),
		Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
			a.applyProfileNamed(name)
		},
	}
}

func trayHeader(label string) *mygo.MenuItem {
	return &mygo.MenuItem{Label: label, Disabled: true}
}

// trayProfileSections organizes the saved profiles into 置顶, 匹配, 最近,
// 高频 and 地点 sections. The smart sections (置顶, 匹配, 最近, 高频) can
// show the same profile in more than one category — a pinned profile that
// also matches — while the 地点 section keeps every profile reachable under
// its location.
func (a *App) trayProfileSections() []*mygo.MenuItem {
	ordered := make([]model.Profile, len(a.profiles))
	copy(ordered, a.profiles)
	sortProfilesForDisplay(ordered, a.Pre.Prefs)
	var out []*mygo.MenuItem
	appendSection := func(heading string, list []model.Profile) {
		if len(list) == 0 {
			return
		}
		out = append(out, trayHeader(heading))
		for _, p := range list {
			out = append(out, a.trayProfileItem(p))
		}
	}

	var pinned []model.Profile
	for _, p := range ordered {
		if a.Pre.Prefs.Pref(p.Name).Pinned {
			pinned = append(pinned, p)
		}
	}
	appendSection(tr("tray.section_pinned"), pinned)

	matched, matchErr := a.trayMatchedRecommendations(time.Now())
	var matchedList []model.Profile
	for _, item := range matched {
		if p := a.profileNamed(item.ProfileName); p != nil {
			matchedList = append(matchedList, *p)
		}
	}
	if matchErr != "" {
		out = append(out, trayHeader(tr("tray.section_matched")), &mygo.MenuItem{Label: trf("tray.match_load_failed", map[string]string{"error": matchErr}), Disabled: true})
	} else {
		appendSection(tr("tray.section_matched"), matchedList)
	}

	var recent []model.Profile
	for _, p := range ordered {
		if !a.Pre.Prefs.Pref(p.Name).LastUsedAt.IsZero() {
			recent = append(recent, p)
		}
	}
	sort.SliceStable(recent, func(i, j int) bool {
		return a.Pre.Prefs.Pref(recent[i].Name).LastUsedAt.After(a.Pre.Prefs.Pref(recent[j].Name).LastUsedAt)
	})
	if len(recent) > 5 {
		recent = recent[:5]
	}
	appendSection(tr("tray.section_recent"), recent)

	var frequent []model.Profile
	for _, p := range ordered {
		if profileUseTotal(p, a.Pre.Prefs.Pref(p.Name)) > 0 {
			frequent = append(frequent, p)
		}
	}
	sort.SliceStable(frequent, func(i, j int) bool {
		ui := profileUseTotal(frequent[i], a.Pre.Prefs.Pref(frequent[i].Name))
		uj := profileUseTotal(frequent[j], a.Pre.Prefs.Pref(frequent[j].Name))
		if ui != uj {
			return ui > uj
		}
		return frequent[i].Name < frequent[j].Name
	})
	if len(frequent) > 5 {
		frequent = frequent[:5]
	}
	appendSection(tr("tray.section_frequent"), frequent)

	for _, g := range groupProfilesByLocation(ordered) {
		appendSection(trf("tray.section_location", map[string]string{"location": g.Label}), g.Profiles)
	}
	return out
}
