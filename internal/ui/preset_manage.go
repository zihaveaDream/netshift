package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"netshift/internal/model"
)

// profileConfigSignature is the canonical content of a profile's
// configuration: every applied field, ignoring its name, location, notes,
// usage count and update time. Two profiles with the same signature are
// reported as duplicates.
func profileConfigSignature(p model.Profile) string {
	trimList := func(list []string) []string {
		var out []string
		for _, v := range list {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	ips := trimList(p.IPv4)
	masks := trimList(p.Masks)
	var pairs []string
	for i, ip := range ips {
		mask := ""
		if i < len(masks) {
			mask = masks[i]
		}
		pairs = append(pairs, ip+"/"+mask)
	}
	var gws []string
	for _, g := range p.Gateways {
		if addr := strings.TrimSpace(g.Addr); addr != "" {
			gws = append(gws, fmt.Sprintf("%s|%d", addr, g.Metric))
		}
	}
	metric := p.InterfaceMetric.Effective()
	metricValue := 0
	if metric == model.ModeManual {
		metricValue = p.InterfaceMetric.Value
	}
	return strings.Join([]string{
		string(p.EffectiveAddressMode()),
		string(p.EffectiveDNSMode()),
		string(metric) + ":" + fmt.Sprint(metricValue),
		strings.Join(pairs, ","),
		strings.Join(gws, ","),
		strings.Join(trimList(p.DNS), ","),
		strings.TrimSpace(p.Adapter),
		strings.TrimSpace(p.Computer),
		strings.TrimSpace(p.Workgroup),
		strings.ToUpper(strings.TrimSpace(p.MAC)),
	}, "\x01")
}

// duplicateProfiles groups profiles whose configuration is identical. The
// returned map lists the other profiles sharing each duplicate's config;
// unique configurations are absent.
func duplicateProfiles(list []model.Profile) map[string][]string {
	groups := map[string][]string{}
	for _, p := range list {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		sig := profileConfigSignature(p)
		groups[sig] = append(groups[sig], name)
	}
	out := map[string][]string{}
	for _, names := range groups {
		if len(names) < 2 {
			continue
		}
		sorted := append([]string(nil), names...)
		sort.Strings(sorted)
		for _, name := range sorted {
			for _, other := range sorted {
				if other != name {
					out[name] = append(out[name], other)
				}
			}
		}
	}
	return out
}

// profileMatchesSearch checks every address, mask, gateway and DNS server of
// the profile, plus its name, location, adapter, computer, note and colour
// tag, so a secondary address or DNS server is searchable.
func (a *App) profileMatchesSearch(p model.Profile, q string) bool {
	if q == "" {
		return true
	}
	// 逐段短路，不为每个候选项构造临时的字段切片。
	contains := func(s string) bool { return s != "" && strings.Contains(strings.ToLower(s), q) }
	if contains(p.Location) || contains(p.Name) || contains(p.Adapter) || contains(p.Computer) || contains(p.Workgroup) {
		return true
	}
	for _, list := range [][]string{p.IPv4, p.Masks, p.DNS} {
		for _, s := range list {
			if contains(s) {
				return true
			}
		}
	}
	for _, g := range p.Gateways {
		if contains(g.Addr) {
			return true
		}
	}
	pref := a.Pre.Prefs.Pref(p.Name)
	return contains(pref.Note) || contains(profileColorLabel(pref.ColorTag))
}

// profileMatchesType is the address-mode/duplicate type filter; the adapter
// type filter is applied separately against the local adapter association
// (see profileAdapterTypes).
func (a *App) profileMatchesType(p model.Profile, filter string, dups map[string][]string) bool {
	switch strings.TrimSpace(filter) {
	case "静态地址":
		return p.EffectiveAddressMode() == model.ModeManual
	case "自动获取":
		return p.EffectiveAddressMode() == model.ModeAuto
	case "保持原样":
		return p.EffectiveAddressMode() == model.ModeKeep
	case "重复配置":
		return len(dups[p.Name]) > 0
	}
	return true
}

// 同一次验证成功会同时增加两处计数，取较大值，避免重复计算。
func profileUseTotal(p model.Profile, pref model.ProfilePreference) int {
	return max(0, p.Usage, pref.UseCount)
}

// sortProfilesForDisplay orders list in place for the selected sort mode.
// The default mode leaves the caller's order alone.
func sortProfilesForDisplay(list []model.Profile, prefs model.ProfilePreferences) {
	switch prefs.SortMode {
	case model.ProfileSortCustom:
		sort.SliceStable(list, func(i, j int) bool {
			oi, oj := prefs.Pref(list[i].Name).Order, prefs.Pref(list[j].Name).Order
			// Unspecified entries (0) sort after explicitly ordered ones.
			ei, ej := oi, oj
			if ei == 0 {
				ei = int(^uint(0) >> 1)
			}
			if ej == 0 {
				ej = int(^uint(0) >> 1)
			}
			if ei != ej {
				return ei < ej
			}
			return list[i].Name < list[j].Name
		})
	case model.ProfileSortName:
		sort.SliceStable(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	case model.ProfileSortLocation:
		sort.SliceStable(list, func(i, j int) bool {
			li, lj := strings.TrimSpace(list[i].Location), strings.TrimSpace(list[j].Location)
			if li != lj {
				return li < lj
			}
			return list[i].Name < list[j].Name
		})
	case model.ProfileSortRecent:
		sort.SliceStable(list, func(i, j int) bool {
			ti, tj := prefs.Pref(list[i].Name).LastUsedAt, prefs.Pref(list[j].Name).LastUsedAt
			if !ti.Equal(tj) {
				if ti.IsZero() {
					return false
				}
				if tj.IsZero() {
					return true
				}
				return ti.After(tj)
			}
			return list[i].Name < list[j].Name
		})
	case model.ProfileSortUsage:
		sort.SliceStable(list, func(i, j int) bool {
			ui, uj := profileUseTotal(list[i], prefs.Pref(list[i].Name)), profileUseTotal(list[j], prefs.Pref(list[j].Name))
			if ui != uj {
				return ui > uj
			}
			return list[i].Name < list[j].Name
		})
	}
}

// profileGroup is one location group of the presets list.
type profileGroup struct {
	Key      string // collapsed-locations key; "（未分组）" for an empty location
	Label    string // heading text without the count
	Profiles []model.Profile
}

// ungroupedLocationKey is the stored collapse key of profiles without a
// location; it cannot collide with a real location because real locations
// are trimmed and must be non-empty (a literal "（未分组）" is rare and still
// readable as a group heading).
const ungroupedLocationKey = "（未分组）"

// groupProfilesByLocation splits list into location groups in first-seen
// order.
func groupProfilesByLocation(list []model.Profile) []profileGroup {
	var groups []profileGroup
	index := map[string]int{}
	for _, p := range list {
		loc := strings.TrimSpace(p.Location)
		key := loc
		if key == "" {
			key = ungroupedLocationKey
		}
		i, ok := index[key]
		if !ok {
			i = len(groups)
			index[key] = i
			groups = append(groups, profileGroup{Key: key, Label: key})
		}
		groups[i].Profiles = append(groups[i].Profiles, p)
	}
	return groups
}

// groupHeading is the clickable heading of a location group.
func groupHeading(g profileGroup, collapsed bool) string {
	if collapsed {
		return fmt.Sprintf("%s  %d 个方案（已折叠，点击展开）", g.Label, len(g.Profiles))
	}
	return fmt.Sprintf("%s  %d 个方案（点击折叠）", g.Label, len(g.Profiles))
}

// selectedSavedProfile returns the saved profile name the list selection
// refers to, or "" when nothing saved is selected.
func (a *App) selectedSavedProfile() string {
	name := strings.TrimSpace(a.Pre.EditingOld)
	if name == "" {
		return ""
	}
	if a.profileNamed(name) == nil {
		return ""
	}
	return name
}

// requireSelectedProfile returns the selected saved profile name, reporting
// a status message and ok=false when none is selected.
func (a *App) requireSelectedProfile(action, title string) (string, bool) {
	name := a.selectedSavedProfile()
	if name == "" {
		a.setActionStatus("main", title, "✗ 请先选择列表中的已保存方案，再"+action)
		return "", false
	}
	return name, true
}

func (a *App) toggleFavoriteSelected() {
	title := nsLabel("收藏方案", "Favorite profile")
	name, ok := a.requireSelectedProfile("收藏", title)
	if !ok {
		return
	}
	a.ensureProfilePrefs()
	next := a.Pre.Prefs.Clone()
	pref := next.Pref(name)
	pref.Favorite = !pref.Favorite
	next.SetPref(name, pref)
	msg := "✓ 已收藏方案 " + name
	if !pref.Favorite {
		msg = "已取消收藏方案 " + name
	}
	a.saveProfilePrefsAction(next, title, msg)
}

func (a *App) togglePinnedSelected() {
	title := nsLabel("置顶方案", "Pin profile")
	name, ok := a.requireSelectedProfile("置顶", title)
	if !ok {
		return
	}
	a.ensureProfilePrefs()
	next := a.Pre.Prefs.Clone()
	pref := next.Pref(name)
	pref.Pinned = !pref.Pinned
	next.SetPref(name, pref)
	msg := "✓ 已置顶方案 " + name
	if !pref.Pinned {
		msg = "已取消置顶方案 " + name
	}
	a.saveProfilePrefsAction(next, title, msg)
}

// saveNoteTagSelected writes the editor's note and colour label into the
// selected profile's preference entry.
func (a *App) saveNoteTagSelected() {
	title := nsLabel("保存备注", "Save note")
	name, ok := a.requireSelectedProfile("保存备注与颜色标签", title)
	if !ok {
		return
	}
	a.ensureProfilePrefs()
	next := a.Pre.Prefs.Clone()
	pref := next.Pref(name)
	pref.Note = strings.TrimSpace(a.Pre.Note)
	pref.ColorTag = profileColorTagFromLabel(a.Pre.ColorLabel)
	if !next.SetPref(name, pref) {
		a.setActionStatus("main", title, "备注与颜色标签未变化")
		return
	}
	a.saveProfilePrefsAction(next, title, "✓ 已保存方案 "+name+" 的备注与颜色标签")
}

// copySelectedProfile duplicates the selected saved profile under the next
// free "… 副本" name, keeping its configuration; note and colour label are
// copied with it, while usage statistics and pin/favourite flags are not.
func (a *App) copySelectedProfile() {
	title := nsLabel("复制方案", "Copy profile")
	name, ok := a.requireSelectedProfile("复制", title)
	if !ok {
		return
	}
	src := a.profileNamed(name)
	if src == nil {
		a.setActionStatus("main", title, "✗ 方案「"+name+"」已不存在，未复制")
		return
	}
	p := src.Clone()
	p.Name = a.uniqueProfileName(name + " 副本")
	p.Usage = 0
	p.UpdatedAt = time.Now()
	next := make([]model.Profile, 0, len(a.profiles)+1)
	next = append(next, a.profiles...)
	next = append(next, p)
	if err := a.commitProfiles(next); err != nil {
		a.setActionStatus("main", title, "✗ "+err.Error())
		return
	}
	a.ensureProfilePrefs()
	srcPref := a.Pre.Prefs.Pref(name)
	pref := model.ProfilePreference{Note: srcPref.Note, ColorTag: srcPref.ColorTag}
	if pref != (model.ProfilePreference{}) {
		prefsNext := a.Pre.Prefs.Clone()
		prefsNext.SetPref(p.Name, pref)
		if !a.saveProfilePrefs(prefsNext, "") {
			a.setActionStatus("main", title, "⚠ 已复制方案 "+name+" 为 "+p.Name+"；但备注与颜色标签未能保存")
			a.loadIntoEditor(*a.profileNamed(p.Name))
			return
		}
	}
	if saved := a.profileNamed(p.Name); saved != nil {
		a.loadIntoEditor(*saved)
	}
	a.setActionStatus("main", title, "✓ 已复制方案 "+name+" 为 "+p.Name)
}

func (a *App) toggleBatchMode() {
	if a.Pre.BatchMode {
		a.Pre.BatchMode = false
		a.Pre.Checked = nil
		a.Pre.BatchLocation = ""
		a.setStatus("已退出批量改地点")
		return
	}
	a.Pre.BatchMode = true
	if a.Pre.Checked == nil {
		a.Pre.Checked = map[string]bool{}
	}
	a.setStatus("批量改地点：点击方案名称勾选，可多选后填写新地点并应用")
}

func (a *App) batchCheckedCount() int {
	n := 0
	for name, on := range a.Pre.Checked {
		if on && a.profileNamed(name) != nil {
			n++
		}
	}
	return n
}

func (a *App) toggleBatchChecked(name string) {
	if a.Pre.Checked == nil {
		a.Pre.Checked = map[string]bool{}
	}
	if a.Pre.Checked[name] {
		delete(a.Pre.Checked, name)
	} else {
		a.Pre.Checked[name] = true
	}
	a.setStatus(fmt.Sprintf("批量改地点：已选 %d 个方案", a.batchCheckedCount()))
}

func (a *App) applyBatchLocation() {
	title := nsLabel("批量改地点", "Bulk location")
	if a.isLoading() {
		a.setActionStatus("main", title, "⚠ 数据尚未加载完成，暂不能批量修改地点")
		return
	}
	var names []string
	for name, on := range a.Pre.Checked {
		if on && a.profileNamed(name) != nil {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		a.setActionStatus("main", title, "✗ 请先勾选至少一个方案，再批量改地点")
		return
	}
	sort.Strings(names)
	loc := strings.TrimSpace(a.Pre.BatchLocation)
	next := make([]model.Profile, len(a.profiles))
	copy(next, a.profiles)
	for i := range next {
		for _, name := range names {
			if next[i].Name == name {
				next[i].Location = loc
				break
			}
		}
	}
	if err := a.commitProfiles(next); err != nil {
		a.setActionStatus("main", title, "✗ "+err.Error())
		return
	}
	selected := a.Pre.EditingOld
	a.Pre.BatchMode = false
	a.Pre.Checked = nil
	a.Pre.BatchLocation = ""
	if selected != "" {
		for _, name := range names {
			if name == selected {
				if p := a.profileNamed(selected); p != nil {
					a.loadIntoEditor(*p)
				}
				break
			}
		}
	}
	a.setActionStatus("main", title, fmt.Sprintf("✓ 已修改 %d 个方案的地点", len(names)))
}

// moveSelectedProfile moves the selected profile one step up (dir=-1) or
// down (dir=+1) in the current order, switches the list to custom order and
// saves the new positions in profile_preferences.
func (a *App) moveSelectedProfile(dir int) {
	title := nsLabel("调整顺序", "Reorder")
	name, ok := a.requireSelectedProfile("调整顺序", title)
	if !ok {
		return
	}
	a.ensureProfilePrefs()
	list := make([]model.Profile, len(a.profiles))
	copy(list, a.profiles)
	sortProfilesForDisplay(list, a.Pre.Prefs)
	idx := -1
	for i := range list {
		if list[i].Name == name {
			idx = i
			break
		}
	}
	if idx < 0 {
		a.setActionStatus("main", title, "✗ 方案「"+name+"」不在列表中")
		return
	}
	nextIdx := idx + dir
	if nextIdx < 0 || nextIdx >= len(list) {
		if dir < 0 {
			a.setActionStatus("main", title, "方案「"+name+"」已在最前")
		} else {
			a.setActionStatus("main", title, "方案「"+name+"」已在最后")
		}
		return
	}
	list[idx], list[nextIdx] = list[nextIdx], list[idx]
	next := a.Pre.Prefs.Clone()
	next.SortMode = model.ProfileSortCustom
	for i := range list {
		pref := next.Pref(list[i].Name)
		pref.Order = i + 1
		next.SetPref(list[i].Name, pref)
	}
	msg := "✓ 已将方案 " + name + " 上移"
	if dir > 0 {
		msg = "✓ 已将方案 " + name + " 下移"
	}
	if a.saveProfilePrefsAction(next, title, msg) {
		a.Pre.SortLabel = "自定义排序"
	}
}

// applySortLabel persists the sort mode the list selector chose. A failed
// save reverts the visible label to the previous mode.
func (a *App) applySortLabel() {
	a.ensureProfilePrefs()
	mode := profileSortModeFromLabel(a.Pre.SortLabel)
	if mode == a.Pre.Prefs.SortMode {
		return
	}
	next := a.Pre.Prefs.Clone()
	next.SortMode = mode
	oldLabel := profileSortLabel(a.Pre.Prefs.SortMode)
	if !a.saveProfilePrefs(next, "✓ 已切换排序："+a.Pre.SortLabel) {
		a.Pre.SortLabel = oldLabel
	}
}

// toggleLocationCollapsed folds or unfolds one location group, persisting
// the choice in profile_preferences.
func (a *App) toggleLocationCollapsed(key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	a.ensureProfilePrefs()
	next := a.Pre.Prefs.Clone()
	collapsed := !next.IsCollapsed(key)
	next.SetCollapsed(key, collapsed)
	msg := "已折叠地点「" + key + "」"
	if !collapsed {
		msg = "已展开地点「" + key + "」"
	}
	a.saveProfilePrefs(next, msg)
}

// profileOverwrittenByRename updates preferences after an overwrite-rename:
// the old name's preference moves to the new name, while the preference of
// the profile that was replaced under the new name is dropped.
func (a *App) profileOverwrittenByRename(oldName, newName string) {
	oldName, newName = strings.TrimSpace(oldName), strings.TrimSpace(newName)
	if oldName == "" || newName == "" || oldName == newName {
		return
	}
	a.ensureProfilePrefs()
	if a.Pre.Prefs.Profiles != nil {
		next := a.Pre.Prefs.Clone()
		changed := next.DeleteProfile(newName)
		if next.RenameProfile(oldName, newName) {
			changed = true
		}
		if changed {
			a.saveProfilePrefs(next, "")
		}
	}
	a.ensureRecommendations()
	nextRec := a.Pre.Rec.Clone()
	changed := nextRec.DeleteProfileRecommendations(newName)
	for i := range nextRec.Bindings {
		if strings.TrimSpace(nextRec.Bindings[i].ProfileName) == oldName {
			nextRec.Bindings[i].ProfileName = newName
			changed = true
		}
	}
	for i := range nextRec.Ignored {
		if strings.TrimSpace(nextRec.Ignored[i].ProfileName) == oldName {
			nextRec.Ignored[i].ProfileName = newName
			changed = true
		}
	}
	if changed {
		a.saveRecommendations(nextRec, "")
	}
}

// loadEditorPrefs fills the editor's note, colour label and sort label from
// the loaded preferences.
func (a *App) loadEditorPrefs(name string) {
	a.ensureProfilePrefs()
	pref := a.Pre.Prefs.Pref(name)
	a.Pre.Note = pref.Note
	a.Pre.ColorLabel = profileColorLabel(pref.ColorTag)
	if a.Pre.SortLabel == "" {
		a.Pre.SortLabel = profileSortLabel(a.Pre.Prefs.SortMode)
	}
	if a.Pre.TypeFilter == "" {
		a.Pre.TypeFilter = "全部类型"
	}
}
