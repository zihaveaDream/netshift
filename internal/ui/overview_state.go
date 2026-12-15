package ui

import (
	"fmt"
	"strings"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
)

// OverviewState is the adapter overview window's state and the shared local
// preferences (favorites and named wizard combinations). The routing table
// and default egress shown here are always the result of an explicit read;
// rendering never touches the machine.
type OverviewState struct {
	SettingsLoaded bool
	Settings       model.Settings
	SettingsErr    string

	TableRead    bool
	TableAt      time.Time
	TableText    string
	TableEntries []routing.RouteEntry
	TableErr     string
	tableErr     error

	CompareOpen bool
	CompareA    string // adapter key (normalized GUID, or "name:<name>" when GUID is absent)
	CompareB    string
	Selected    string // adapter key

	// edit is a test seam for the double-click edit action; nil opens the
	// advanced options window when the app has a main window.
	edit func(netcfg.Adapter)
}

// overviewKey is the stable key of an adapter in the overview: its GUID when
// it has one, so a rename follows the same card, else its name.
func overviewKey(ad netcfg.Adapter) string {
	if g := model.NormalizeGUID(ad.GUID); g != "" {
		return g
	}
	return "name:" + strings.TrimSpace(ad.Name)
}

func (a *App) overviewEnsureSettings() {
	if a.Overview.SettingsLoaded || a.store == nil {
		return
	}
	s, err := a.store.LoadSettings()
	a.Overview.Settings = s
	a.Overview.SettingsLoaded = true
	if err != nil {
		a.Overview.SettingsErr = err.Error()
	} else {
		a.Overview.SettingsErr = ""
	}
}

// overviewReloadSettings re-reads settings.json, e.g. after an external edit.
func (a *App) overviewReloadSettings() {
	a.Overview.SettingsLoaded = false
	a.overviewEnsureSettings()
}

// overviewEgress derives the current default-egress reading from the cached
// table read and the current adapter list; it never reads the machine.
func (a *App) overviewEgress() EgressInfo {
	if a.Overview.tableErr != nil {
		return deriveDefaultEgress(a.allAdapters, nil, false, time.Time{}, a.Overview.tableErr)
	}
	return deriveDefaultEgress(a.allAdapters, a.Overview.TableEntries, a.Overview.TableRead, a.Overview.TableAt, nil)
}

// overviewSetTable installs a routing-table read result.
func (a *App) overviewSetTable(text string, readErr error) {
	if readErr != nil {
		a.Overview.TableRead = false
		a.Overview.TableAt = time.Time{}
		a.Overview.TableText = ""
		a.Overview.TableEntries = nil
		a.Overview.TableErr = readErr.Error()
		a.Overview.tableErr = readErr
		return
	}
	entries := routing.ParseTable(text)
	a.Overview.TableRead = true
	a.Overview.TableAt = time.Now()
	a.Overview.TableText = text
	a.Overview.TableEntries = entries
	a.Overview.TableErr = ""
	a.Overview.tableErr = nil
}

// overviewRefreshTable reads the local IPv4 routing table synchronously.
func (a *App) overviewRefreshTable() {
	a.overviewEnsureSettings()
	read := a.routeReader()
	text, err := read()
	a.overviewSetTable(text, err)
}

// overviewRefreshTableAsync reads the routing table off the UI thread when a
// window exists, posting the parsed result back; without a window it is the
// synchronous read.
func (a *App) overviewRefreshTableAsync() {
	a.overviewRefreshFor("")
}

func (a *App) overviewRefreshFor(window string) {
	title := nsLabel("刷新默认出口", "Refresh default route")
	a.overviewEnsureSettings()
	if a.main == nil {
		text, err := a.routeReader()()
		a.overviewSetTable(text, err)
		if window != "" {
			if err != nil {
				a.setActionStatus(window, title, "✗ "+err.Error())
			} else {
				a.setActionStatus(window, title, "✓ "+overviewEgressHeadline(a.overviewEgress()))
			}
		}
		return
	}
	read := a.routeReader()
	a.asyncAction(window, title, "正在读取 IPv4 路由表…", func() (string, error) {
		text, err := read()
		a.post(func() { a.overviewSetTable(text, err) })
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("已读取 IPv4 路由表（共 %d 条路由）", len(routing.ParseTable(text))), nil
	})
}

// overviewToggleFavorite saves or removes ad's GUID in settings.json. The
// in-memory preference changes only after the file save succeeds, so a failed
// save leaves the previous state and the error is shown.
func (a *App) overviewToggleFavorite(ad netcfg.Adapter) {
	key := model.NormalizeGUID(ad.GUID)
	if key == "" {
		a.setStatus("✗ 网卡 [" + ad.Name + "] 缺少 GUID，无法收藏")
		return
	}
	if a.store == nil {
		a.setStatus("✗ 无法保存收藏：存储未初始化")
		return
	}
	var on bool
	if err := a.saveSettingsWith(func(next *model.Settings) {
		on = !next.IsFavorite(key)
		next.SetFavorite(key, on)
	}); err != nil {
		a.setStatus("✗ 收藏保存失败：" + err.Error())
		return
	}
	if on {
		a.setStatus("✓ 已收藏网卡 [" + ad.Name + "]（按 GUID 保存）")
	} else {
		a.setStatus("已取消收藏网卡 [" + ad.Name + "]")
	}
}

// overviewSelect marks ad as the selected card.
func (a *App) overviewSelect(ad netcfg.Adapter) {
	a.Overview.Selected = overviewKey(ad)
	a.setStatus("已选择网卡 [" + ad.Name + "]：" + ad.Status())
}

// overviewEditAdapter is the double-click action: select the adapter in the
// app (by GUID first, so a rename still finds the same card), load it into the
// main form, then open the advanced options for editing.
func (a *App) overviewEditAdapter(ad netcfg.Adapter) {
	target, ok := findVisibleAdapter(a.adapters, ad)
	if !ok {
		a.setStatus("✗ 网卡 [" + ad.Name + "] 已不在可见列表中，无法编辑")
		return
	}
	a.selectAdapterByLabel(target.Label())
	a.RefreshTrayMenu()
	a.Overview.Selected = overviewKey(target)
	if a.Overview.edit != nil {
		a.Overview.edit(target)
		a.setStatus("✓ 已打开网卡 [" + target.Name + "] 的编辑")
		return
	}
	if a.main != nil {
		a.openAdvanced()
	}
	a.setStatus("✓ 已选择网卡 [" + target.Name + "] 并打开编辑")
}

func findVisibleAdapter(list []netcfg.Adapter, ad netcfg.Adapter) (netcfg.Adapter, bool) {
	for _, v := range list {
		if ad.GUID != "" && v.GUID != "" {
			if model.NormalizeGUID(v.GUID) == model.NormalizeGUID(ad.GUID) {
				return v, true
			}
			continue
		}
		if ad.GUID == "" && v.Name == ad.Name {
			return v, true
		}
	}
	return netcfg.Adapter{}, false
}

// overviewAdapterByKey resolves a card key against the visible adapters.
func (a *App) overviewAdapterByKey(key string) (netcfg.Adapter, bool) {
	for _, ad := range a.adapters {
		if overviewKey(ad) == key {
			return ad, true
		}
	}
	return netcfg.Adapter{}, false
}

// openAdapterOverview opens the adapter overview window. It loads the local
// preferences once and reads the routing table (off the UI thread when a
// window exists) so the default egress shown has an actual reading behind it.
func (a *App) openAdapterOverview() {
	a.overviewEnsureSettings()
	a.overviewRefreshTableAsync()
	a.openWindow("overview", "网卡总览 - NetShift", 1020, 780, 720, 520, a.OverviewView)
}

// overviewComparePair resolves the comparison selection, defaulting to the
// first two visible adapters when the stored pair is unset or gone.
func (a *App) overviewComparePair() (netcfg.Adapter, netcfg.Adapter, bool) {
	if len(a.adapters) == 0 {
		return netcfg.Adapter{}, netcfg.Adapter{}, false
	}
	pick := func(key string, skip string) netcfg.Adapter {
		if ad, ok := a.overviewAdapterByKey(key); ok && overviewKey(ad) != skip {
			return ad
		}
		for _, ad := range a.adapters {
			if overviewKey(ad) != skip {
				return ad
			}
		}
		return a.adapters[0]
	}
	first := pick(a.Overview.CompareA, "")
	a.Overview.CompareA = overviewKey(first)
	second := pick(a.Overview.CompareB, overviewKey(first))
	a.Overview.CompareB = overviewKey(second)
	return first, second, true
}
