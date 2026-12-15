package ui

import (
	"errors"
	"strings"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/recommend"
)

// recommendationEnvironment is the injectable local-environment snapshot the
// recommendation engine matches profiles against. SSID and DNSSuffix have no
// source in the cached adapter list; they stay empty unless an injected
// Environment reader supplies them, so tests never touch real Wi-Fi data.
type recommendationEnvironment struct {
	GUID      string
	SSID      string
	DNSSuffix string
	IPv4      []string
	Masks     []string
	Gateways  []string
}

// recommendationSources are the injection seams for the local environment
// data behind recommendations. A nil Environment derives the snapshot from
// the app's cached adapter list plus any explicitly enabled local read; a
// non-nil one is used as given, including its error, which is shown in the
// recommendation panel and tray instead of being hidden.
//
// The fields after Environment are UI-local state for E2's optional local
// matching and adapter-type filter. They live here because Presets is
// declared in app.go, which this task keeps unchanged; none of them is
// persisted to settings.json or logs.
type recommendationSources struct {
	Environment func() (recommendationEnvironment, error)

	// AdapterTypeFilter is the presets list's adapter-type filter, matched
	// against the local adapter associated with each saved profile.
	AdapterTypeFilter string
	// EnableDNSSuffix and EnableWiFiName are the two optional local-interface
	// reads. Both default to false and only an explicit user action reads them.
	EnableDNSSuffix bool
	EnableWiFiName  bool
	// LocalReader is the injectable reader of the selected connected local
	// interface; nil means netcfg.ReadLocalSupplement. LocalPost and LocalNow
	// are optional delivery/clock seams for tests.
	LocalReader func(guid string, wantDNSSuffix, wantWiFiName bool) netcfg.LocalInterfaceInfo
	LocalPost   func(func())
	LocalNow    func() time.Time
	// local holds the in-memory read cache and generation state.
	local *localSupplementState
}

// recommendationItem is one candidate as the UI and tray hold it.
type recommendationItem struct {
	ProfileName string
	Score       int
	Reasons     []string
	Bound       bool
}

var profileColorLabels = []string{"无", "红", "橙", "黄", "绿", "蓝", "紫"}

var profileTypeFilters = []string{"全部类型", "静态地址", "自动获取", "保持原样", "重复配置"}

var profileAdapterTypeFilters = []string{"全部网卡类型", "有线以太网", "无线 Wi-Fi", "虚拟/VPN", "其他类型", "未知类型"}

var profileSortLabels = []string{"默认排序", "自定义排序", "名称", "最近使用", "使用次数", "地点"}

func profileColorLabel(tag string) string {
	switch model.NormalizeProfileColorTag(tag) {
	case model.ProfileColorRed:
		return "红"
	case model.ProfileColorOrange:
		return "橙"
	case model.ProfileColorYellow:
		return "黄"
	case model.ProfileColorGreen:
		return "绿"
	case model.ProfileColorBlue:
		return "蓝"
	case model.ProfileColorPurple:
		return "紫"
	}
	return "无"
}

func profileColorTagFromLabel(label string) string {
	switch strings.TrimSpace(label) {
	case "红":
		return model.ProfileColorRed
	case "橙":
		return model.ProfileColorOrange
	case "黄":
		return model.ProfileColorYellow
	case "绿":
		return model.ProfileColorGreen
	case "蓝":
		return model.ProfileColorBlue
	case "紫":
		return model.ProfileColorPurple
	}
	return model.ProfileColorNone
}

func profileSortLabel(mode string) string {
	switch mode {
	case model.ProfileSortCustom:
		return "自定义排序"
	case model.ProfileSortName:
		return "名称"
	case model.ProfileSortRecent:
		return "最近使用"
	case model.ProfileSortUsage:
		return "使用次数"
	case model.ProfileSortLocation:
		return "地点"
	}
	return "默认排序"
}

func profileSortModeFromLabel(label string) string {
	switch strings.TrimSpace(label) {
	case "自定义排序":
		return model.ProfileSortCustom
	case "名称":
		return model.ProfileSortName
	case "最近使用":
		return model.ProfileSortRecent
	case "使用次数":
		return model.ProfileSortUsage
	case "地点":
		return model.ProfileSortLocation
	}
	return model.ProfileSortDefault
}

// ensureProfilePrefs loads the profile_preferences namespace once per app
// run. A read failure keeps the defaults and records PrefsErr for the panel;
// it never blocks the presets editor or profile writes.
func (a *App) ensureProfilePrefs() {
	if a.Pre.PrefsLoaded {
		return
	}
	a.Pre.PrefsLoaded = true
	if a.Pre.PrefsLoad != nil {
		prefs, err := a.Pre.PrefsLoad()
		if err != nil {
			a.Pre.PrefsErr = err.Error()
			return
		}
		prefs.Normalize()
		a.Pre.Prefs = prefs
		a.Pre.PrefsErr = ""
		return
	}
	if a.store == nil {
		a.Pre.PrefsErr = "存储未初始化，无法读取预设偏好"
		return
	}
	prefs, err := a.store.LoadProfilePreferences()
	if err != nil {
		a.Pre.PrefsErr = err.Error()
		return
	}
	a.Pre.Prefs = prefs
	a.Pre.PrefsErr = ""
}

// reloadProfilePrefs re-reads settings.json on demand, e.g. after an
// external edit or after another window changed the file.
func (a *App) reloadProfilePrefs() {
	a.Pre.PrefsLoaded = false
	a.Pre.PrefsErr = ""
	a.ensureProfilePrefs()
}

// ensureRecommendations loads the recommendations namespace once.
func (a *App) ensureRecommendations() {
	if a.Pre.RecLoaded {
		return
	}
	a.Pre.RecLoaded = true
	if a.Pre.RecLoad != nil {
		rec, err := a.Pre.RecLoad()
		if err != nil {
			a.Pre.RecErr = err.Error()
			return
		}
		rec.Normalize()
		a.Pre.Rec = rec
		a.Pre.RecErr = ""
		return
	}
	if a.store == nil {
		a.Pre.RecErr = "存储未初始化，无法读取推荐记录"
		return
	}
	rec, err := a.store.LoadRecommendations()
	if err != nil {
		a.Pre.RecErr = err.Error()
		return
	}
	a.Pre.Rec = rec
	a.Pre.RecErr = ""
}

// saveProfilePrefs persists next and adopts it only after the file write
// succeeded. A failure keeps the previous preferences in memory and reports
// the reason, so the panel and tray stay consistent with what is on disk.
func (a *App) saveProfilePrefs(next model.ProfilePreferences, okMsg string) bool {
	return a.saveProfilePrefsAction(next, "", okMsg)
}

func (a *App) saveProfilePrefsAction(next model.ProfilePreferences, title, okMsg string) bool {
	report := a.setStatus
	if title != "" {
		report = func(s string) { a.setActionStatus("main", title, s) }
	}
	if !a.permitWrite(false) {
		return false
	}
	if a.isClosed() {
		report("✗ 程序已退出，未保存偏好")
		return false
	}
	if a.isLoading() {
		report("⚠ 数据尚未加载完成，暂不能保存预设偏好")
		return false
	}
	next = next.Clone()
	next.Normalize()
	if a.Pre.PrefsSave != nil {
		if err := a.Pre.PrefsSave(next); err != nil {
			a.Pre.PrefsErr = err.Error()
			report("✗ 预设偏好保存失败：" + err.Error())
			return false
		}
	} else {
		if a.store == nil {
			report("✗ 存储未初始化，无法保存预设偏好")
			return false
		}
		if err := a.store.SaveProfilePreferences(next); err != nil {
			a.Pre.PrefsErr = err.Error()
			report("✗ 预设偏好保存失败：" + err.Error())
			return false
		}
	}
	a.Pre.Prefs = next
	a.Pre.PrefsLoaded = true
	a.Pre.PrefsErr = ""
	a.RefreshTrayMenu()
	if okMsg != "" {
		report(okMsg)
	}
	return true
}

// saveRecommendations persists the recommendations namespace with the same
// failure protection: memory changes only after the file holds the result.
func (a *App) saveRecommendations(next model.RecommendationState, okMsg string) bool {
	if !a.permitWrite(false) {
		return false
	}
	if a.isClosed() {
		a.setStatus("✗ 程序已退出，未保存推荐记录")
		return false
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能保存推荐记录")
		return false
	}
	next = next.Clone()
	next.Normalize()
	if a.Pre.RecSave != nil {
		if err := a.Pre.RecSave(next); err != nil {
			a.Pre.RecErr = err.Error()
			a.setStatus("✗ 推荐记录保存失败：" + err.Error())
			return false
		}
	} else {
		if a.store == nil {
			a.setStatus("✗ 存储未初始化，无法保存推荐记录")
			return false
		}
		if err := a.store.SaveRecommendations(next); err != nil {
			a.Pre.RecErr = err.Error()
			a.setStatus("✗ 推荐记录保存失败：" + err.Error())
			return false
		}
	}
	a.Pre.Rec = next
	a.Pre.RecLoaded = true
	a.Pre.RecErr = ""
	a.RefreshTrayMenu()
	if okMsg != "" {
		a.setStatus(okMsg)
	}
	return true
}

// recommendationIdentity resolves the local environment for matching. The
// default derives GUID, addresses, masks and gateways from the cached adapter
// list only; SSID and DNS suffix stay empty unless an injected source
// provides them. Any source error is returned as-is for display.
func (a *App) recommendationIdentity() (recommend.EnvironmentIdentity, error) {
	if fn := a.Pre.RecSources.Environment; fn != nil {
		env, err := fn()
		if err != nil {
			return recommend.EnvironmentIdentity{}, err
		}
		return recommend.EnvironmentIdentity{
			GUID: env.GUID, SSID: env.SSID, DNSSuffix: env.DNSSuffix,
			IPv4: append([]string(nil), env.IPv4...), Masks: append([]string(nil), env.Masks...),
			Gateways: append([]string(nil), env.Gateways...),
		}, nil
	}
	ad, ok := a.currentAdapterOK()
	if !ok {
		if strings.TrimSpace(a.adapter) == "" {
			return recommend.EnvironmentIdentity{}, errors.New("当前没有可用网卡，无法计算环境推荐")
		}
		ad = netcfg.Adapter{Name: strings.TrimSpace(a.adapter)}
	}
	env := recommend.EnvironmentIdentity{
		GUID:     ad.GUID,
		IPv4:     append([]string(nil), ad.IPv4...),
		Masks:    append([]string(nil), ad.Masks...),
		Gateways: append([]string(nil), ad.Gateways...),
	}
	// Optional local-interface values come only from the explicit in-memory
	// read cache, never from a system call made here (this runs during UI
	// and tray rendering). Disabled, stale, expired or failed reads simply
	// leave the fields empty.
	if info, ok := a.localSupplementForMatching(); ok {
		if a.Pre.RecSources.EnableDNSSuffix && info.DNSSuffix.Status == netcfg.LocalReadOK {
			env.DNSSuffix = info.DNSSuffix.Value
		}
		if a.Pre.RecSources.EnableWiFiName && info.WiFiName.Status == netcfg.LocalReadOK {
			env.SSID = info.WiFiName.Value
		}
	}
	return env, nil
}

// computeRecommendations runs the pure recommender against the current
// profiles, preferences and records, without mutating any state.
func (a *App) computeRecommendations(now time.Time) (recommend.Result, error) {
	env, err := a.recommendationIdentity()
	if err != nil {
		a.Pre.RecErrLive = err.Error()
		a.Pre.RecItems = nil
		a.Pre.RecKey = ""
		a.Pre.RecEnv = recommendationEnvironment{}
		return recommend.Result{}, err
	}
	a.ensureProfilePrefs()
	a.ensureRecommendations()
	res := recommend.Compute(env, a.profiles, a.Pre.Prefs, a.Pre.Rec, now)
	items := make([]recommendationItem, 0, len(res.Candidates))
	for _, c := range res.Candidates {
		items = append(items, recommendationItem{
			ProfileName: c.ProfileName, Score: c.Score,
			Reasons: append([]string(nil), c.Reasons...), Bound: c.Bound,
		})
	}
	a.Pre.RecItems = items
	a.Pre.RecKey = res.Key
	a.Pre.RecErrLive = ""
	a.Pre.RecEnv = recommendationEnvironment{
		GUID: res.Environment.GUID, SSID: res.Environment.SSID, DNSSuffix: res.Environment.DNSSuffix,
		IPv4:     append([]string(nil), res.Environment.IPv4...),
		Masks:    append([]string(nil), res.Environment.Masks...),
		Gateways: append([]string(nil), res.Environment.Gateways...),
	}
	return res, nil
}

// recordProfileUsePref appends one verified use to the profile's recent-use
// preference (UseCount and LastUsedAt) through the independent store
// namespace. A failure leaves the in-memory preferences as they were and is
// returned for the status line beside the already-saved use count.
func (a *App) recordProfileUsePref(name string) error {
	if err := a.LaunchWriteBlocked(); err != nil {
		return err
	}
	a.ensureProfilePrefs()
	next := a.Pre.Prefs.Clone()
	pref := next.Pref(name)
	pref.UseCount++
	pref.LastUsedAt = time.Now()
	next.SetPref(name, pref)
	next.Normalize()
	if a.Pre.PrefsSave != nil {
		if err := a.Pre.PrefsSave(next); err != nil {
			a.Pre.PrefsErr = err.Error()
			return err
		}
	} else {
		if a.store == nil {
			return errors.New("存储未初始化")
		}
		if err := a.store.SaveProfilePreferences(next); err != nil {
			a.Pre.PrefsErr = err.Error()
			return err
		}
	}
	a.Pre.Prefs = next
	a.Pre.PrefsLoaded = true
	a.Pre.PrefsErr = ""
	return nil
}

// profileIdentityChanged keeps the per-profile preferences and recommendation
// records attached to the profile when it is renamed or overwritten in
// place. It runs after the profile file already holds the change; a
// preference write failure is reported in PrefsErr/RecErr and never undoes
// the saved profile.
func (a *App) profileIdentityChanged(oldName, newName string) {
	oldName, newName = strings.TrimSpace(oldName), strings.TrimSpace(newName)
	if oldName == "" || newName == "" || oldName == newName {
		return
	}
	a.ensureProfilePrefs()
	if _, had := a.Pre.Prefs.Profiles[oldName]; had {
		next := a.Pre.Prefs.Clone()
		if next.RenameProfile(oldName, newName) {
			a.saveProfilePrefs(next, "")
		}
	}
	a.ensureRecommendations()
	nextRec := a.Pre.Rec.Clone()
	changed := false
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

// profileRemoved drops the preferences and recommendation records of a
// deleted profile after the profile file already holds the deletion.
func (a *App) profileRemoved(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	a.ensureProfilePrefs()
	if _, had := a.Pre.Prefs.Profiles[name]; had {
		next := a.Pre.Prefs.Clone()
		if next.DeleteProfile(name) {
			a.saveProfilePrefs(next, "")
		}
	}
	a.ensureRecommendations()
	nextRec := a.Pre.Rec.Clone()
	if nextRec.DeleteProfileRecommendations(name) {
		a.saveRecommendations(nextRec, "")
	}
}

// profilePref returns the preference of a named profile after loading the
// preferences if needed.
func (a *App) profilePref(name string) model.ProfilePreference {
	a.ensureProfilePrefs()
	return a.Pre.Prefs.Pref(name)
}

// formatRecommendationReasons joins the match reasons with a separator.
func formatRecommendationReasons(reasons []string) string {
	if len(reasons) == 0 {
		return "无匹配项"
	}
	return strings.Join(reasons, "；")
}
