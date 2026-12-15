package ui

import (
	"fmt"
	"hash/fnv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/netcfg"
)

// localSupplementTTL bounds how long an explicit local-interface read stays
// usable. After it the cached values are ignored (and labelled expired) until
// the user reads again; a result arriving later than this is dropped too.
const localSupplementTTL = 2 * time.Minute

// localSupplementState is the in-memory cache of the optional local-interface
// read. It is never persisted, never logged and guarded by mu because a
// window-path read runs off the UI thread. gen/revision isolate stale results
// after an adapter switch, an option change, a new read or expiry.
type localSupplementState struct {
	mu         sync.Mutex
	gen        uint64
	reading    bool
	revision   uint64
	valid      bool
	expired    bool
	lastStale  string
	adapterKey string
	wantDNS    bool
	wantWiFi   bool
	info       netcfg.LocalInterfaceInfo
	startedAt  time.Time
	readAt     time.Time
}

// localSupplementView is a snapshot for rendering the recommendation panel
// and for matching; it is computed from memory only and never starts a read.
type localSupplementView struct {
	EnableDNS   bool
	EnableWiFi  bool
	Reading     bool
	Revision    uint64
	HasResult   bool
	Info        netcfg.LocalInterfaceInfo
	ReadAt      time.Time
	StaleReason string // "", "not_read", "adapter_changed", "options_changed", "expired"
}

func (a *App) localSupplement() *localSupplementState {
	if a.Pre.RecSources.local == nil {
		a.Pre.RecSources.local = &localSupplementState{}
	}
	return a.Pre.RecSources.local
}

func (a *App) localNow() time.Time {
	if fn := a.Pre.RecSources.LocalNow; fn != nil {
		return fn()
	}
	return time.Now()
}

// selectedInterface returns the selected local adapter's GUID, stable key
// and whether any adapter is selected. The key uses the normalized GUID when
// there is one, so a rename keeps the cache and another interface never
// inherits it.
func (a *App) selectedInterface() (guid, key string, ok bool) {
	ad, found := a.currentAdapterOK()
	if !found {
		name := strings.TrimSpace(a.adapter)
		if name == "" {
			return "", "", false
		}
		ad = netcfg.Adapter{Name: name}
	}
	normalized := netcfg.NormalizeLocalGUID(ad.GUID)
	if normalized != "" {
		return ad.GUID, "guid:" + normalized, true
	}
	name := strings.TrimSpace(ad.Name)
	if name == "" {
		return "", "", false
	}
	return "", "name:" + strings.ToUpper(name), true
}

func (a *App) localAdapterKey() string {
	_, key, _ := a.selectedInterface()
	return key
}

// localSupplementView snapshots the optional local read for rendering and
// matching. It never invokes LocalReader; the only mutation it may make is
// invalidating the in-memory cache when the selected adapter changed since
// the last read, so a value from another interface can never be shown or
// matched even if the selection changed without an explicit hook.
func (a *App) localSupplementView() localSupplementView {
	src := &a.Pre.RecSources
	v := localSupplementView{EnableDNS: src.EnableDNSSuffix, EnableWiFi: src.EnableWiFiName}
	_, currentKey, selectedOK := a.selectedInterface()
	st := a.localSupplement()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.adapterKey != "" && (!selectedOK || st.adapterKey != currentKey) {
		st.gen++
		st.reading = false
		st.valid = false
		st.expired = false
		st.info = netcfg.LocalInterfaceInfo{}
		st.adapterKey = currentKey
		st.wantDNS = v.EnableDNS
		st.wantWiFi = v.EnableWiFi
		st.readAt = time.Time{}
		st.startedAt = time.Time{}
		st.lastStale = "adapter_changed"
		st.revision++
	}
	v.Reading = st.reading
	v.Revision = st.revision
	v.Info = st.info
	v.ReadAt = st.readAt
	valid := st.valid
	expired := st.expired
	lastStale := st.lastStale
	adapterKey, wantDNS, wantWiFi, readAt := st.adapterKey, st.wantDNS, st.wantWiFi, st.readAt
	switch {
	case !v.EnableDNS && !v.EnableWiFi:
		v.StaleReason = "not_read"
		return v
	case v.Reading:
		v.StaleReason = "not_read"
		return v
	case valid:
		if !selectedOK || adapterKey != currentKey {
			v.StaleReason = "adapter_changed"
			return v
		}
		if wantDNS != v.EnableDNS || wantWiFi != v.EnableWiFi {
			v.StaleReason = "options_changed"
			return v
		}
		if a.localNow().Sub(readAt) > localSupplementTTL {
			v.StaleReason = "expired"
			return v
		}
		v.HasResult = true
		v.StaleReason = ""
		return v
	case expired:
		v.StaleReason = "expired"
		return v
	case lastStale != "":
		v.StaleReason = lastStale
		return v
	case selectedOK && adapterKey != "" && adapterKey != currentKey:
		v.StaleReason = "adapter_changed"
		return v
	case wantDNS != v.EnableDNS || wantWiFi != v.EnableWiFi:
		v.StaleReason = "options_changed"
		return v
	default:
		v.StaleReason = "not_read"
		return v
	}
}

// localSupplementForMatching returns the cached values only while they are
// still valid for the selected adapter and the currently enabled options.
func (a *App) localSupplementForMatching() (netcfg.LocalInterfaceInfo, bool) {
	v := a.localSupplementView()
	if !v.HasResult {
		return netcfg.LocalInterfaceInfo{}, false
	}
	return v.Info, true
}

// sanitizeLocalInfoForCache cleans an injected or platform reading before it
// enters the cache: values are kept only for an OK status, control characters
// are removed and details are kept to one short line. It never logs them.
func sanitizeLocalInfoForCache(info netcfg.LocalInterfaceInfo) netcfg.LocalInterfaceInfo {
	info.GUID = netcfg.NormalizeLocalGUID(info.GUID)
	clean := func(r netcfg.LocalReadResult) netcfg.LocalReadResult {
		r.Value = strings.TrimSpace(strings.ToValidUTF8(r.Value, ""))
		r.Value = strings.Map(func(ch rune) rune {
			if ch < 0x20 || ch == 0x7f {
				return -1
			}
			return ch
		}, r.Value)
		r.Detail = strings.TrimSpace(strings.ToValidUTF8(r.Detail, ""))
		r.Detail = strings.Map(func(ch rune) rune {
			if ch == '\r' || ch == '\n' || ch == '\t' || ch < 0x20 || ch == 0x7f {
				return ' '
			}
			return ch
		}, r.Detail)
		r.Detail = strings.TrimSpace(r.Detail)
		if runes := []rune(r.Value); len(runes) > 255 {
			r.Value = string(runes[:255])
		}
		if runes := []rune(r.Detail); len(runes) > 200 {
			r.Detail = string(runes[:200])
		}
		if r.Status == netcfg.LocalReadOK && r.Value == "" {
			r.Status = netcfg.LocalReadEmpty
			if r.Detail == "" {
				r.Detail = "未配置"
			}
		}
		if r.Status != netcfg.LocalReadOK {
			r.Value = ""
		}
		return r
	}
	info.DNSSuffix = clean(info.DNSSuffix)
	info.WiFiName = clean(info.WiFiName)
	return info
}

// localSupplementOptionsChanged handles an explicit checkbox change: it never
// reads the system, invalidates any in-flight read, clears the previous
// in-memory values (so a disabled or changed option cannot keep using them)
// and tells the user to read again.
func (a *App) localSupplementOptionsChanged() {
	src := &a.Pre.RecSources
	st := a.localSupplement()
	_, key, _ := a.selectedInterface()
	st.mu.Lock()
	st.gen++
	st.reading = false
	st.valid = false
	st.expired = false
	st.lastStale = ""
	st.info = netcfg.LocalInterfaceInfo{}
	st.adapterKey = key
	st.wantDNS = src.EnableDNSSuffix
	st.wantWiFi = src.EnableWiFiName
	st.readAt = time.Time{}
	st.startedAt = time.Time{}
	st.revision++
	st.mu.Unlock()
	a.RefreshTrayMenu()
	var enabled []string
	if src.EnableDNSSuffix {
		enabled = append(enabled, "本机接口 DNS 后缀")
	}
	if src.EnableWiFiName {
		enabled = append(enabled, "当前 Wi-Fi 名称")
	}
	if len(enabled) == 0 {
		a.setStatus("已关闭本机接口 DNS 后缀与 Wi-Fi 名称匹配，已清除本次运行缓存")
		return
	}
	a.setStatus("已启用" + strings.Join(enabled, "、") + "匹配（尚未读取，点「读取本机信息」）")
}

func localUnavailableInfo(wantDNS, wantWiFi bool, detail string) netcfg.LocalInterfaceInfo {
	info := netcfg.LocalInterfaceInfo{}
	if wantDNS {
		info.DNSSuffix = netcfg.LocalReadResult{Status: netcfg.LocalReadUnavailable, Detail: detail}
	}
	if wantWiFi {
		info.WiFiName = netcfg.LocalReadResult{Status: netcfg.LocalReadUnavailable, Detail: detail}
	}
	return info
}

// requestLocalSupplementRead starts one explicit read of the selected local
// interface. It is only called from the user's 读取本机信息 action: nothing
// in rendering, recommendation computation or the tray calls it. A new
// request supersedes any in-flight one through gen, and the selected adapter
// identity, the enabled options and the request start time are captured so a
// late result for another adapter, option set or expired time is dropped.
func (a *App) requestLocalSupplementRead() bool {
	if a.isClosed() {
		return false
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能读取本机接口信息")
		return false
	}
	src := &a.Pre.RecSources
	wantDNS, wantWiFi := src.EnableDNSSuffix, src.EnableWiFiName
	if !wantDNS && !wantWiFi {
		a.setStatus("✗ 请先勾选要读取的可选项（本机接口 DNS 后缀或当前 Wi-Fi 名称）")
		return false
	}
	guid, key, ok := a.selectedInterface()
	st := a.localSupplement()
	now := a.localNow()
	st.mu.Lock()
	st.gen++
	token := st.gen
	st.reading = true
	st.valid = false
	st.expired = false
	st.lastStale = ""
	st.info = netcfg.LocalInterfaceInfo{}
	st.adapterKey = key
	st.wantDNS, st.wantWiFi = wantDNS, wantWiFi
	st.startedAt = now
	st.readAt = time.Time{}
	st.revision++
	st.mu.Unlock()

	deliver := func(info netcfg.LocalInterfaceInfo) {
		a.applyLocalSupplement(token, key, wantDNS, wantWiFi, info)
	}
	if !ok {
		info := localUnavailableInfo(wantDNS, wantWiFi, "当前没有可用网卡")
		if post := src.LocalPost; post != nil {
			post(func() { deliver(info) })
		} else {
			deliver(info)
		}
		return true
	}
	if netcfg.NormalizeLocalGUID(guid) == "" {
		info := localUnavailableInfo(wantDNS, wantWiFi, "所选网卡缺少 GUID")
		if post := src.LocalPost; post != nil {
			post(func() { deliver(info) })
		} else {
			deliver(info)
		}
		return true
	}
	reader := src.LocalReader
	if reader == nil {
		reader = netcfg.ReadLocalSupplement
	}
	work := func() netcfg.LocalInterfaceInfo { return reader(guid, wantDNS, wantWiFi) }
	if post := src.LocalPost; post != nil {
		info := work()
		post(func() { deliver(info) })
		return true
	}
	if a.main == nil {
		deliver(work())
		return true
	}
	a.async("正在读取本机接口信息…", func() (string, error) {
		info := work()
		a.post(func() { deliver(info) })
		return "", nil
	})
	return true
}

// applyLocalSupplement accepts a read result only when it is still the latest
// request, for the same selected adapter identity and enabled options, and
// within the expiry window. A stale result settles the pending indicator but
// stores nothing and leaves the cache empty.
func (a *App) applyLocalSupplement(token uint64, adapterKey string, wantDNS, wantWiFi bool, info netcfg.LocalInterfaceInfo) bool {
	if a.isClosed() {
		return false
	}
	info = sanitizeLocalInfoForCache(info)
	src := &a.Pre.RecSources
	guid, currentKey, ok := a.selectedInterface()
	now := a.localNow()
	st := a.localSupplement()
	st.mu.Lock()
	if token != st.gen {
		st.mu.Unlock()
		return false
	}
	st.reading = false
	stale := !ok || adapterKey != currentKey ||
		wantDNS != src.EnableDNSSuffix || wantWiFi != src.EnableWiFiName
	staleKind := ""
	if !ok || adapterKey != currentKey {
		staleKind = "adapter_changed"
	} else if wantDNS != src.EnableDNSSuffix || wantWiFi != src.EnableWiFiName {
		staleKind = "options_changed"
	}
	if expired := now.Before(st.startedAt) || now.Sub(st.startedAt) > localSupplementTTL; expired {
		stale = true
		st.expired = true
		staleKind = "expired"
	}
	if !stale && info.GUID != "" {
		if mg := netcfg.NormalizeLocalGUID(guid); mg != "" && netcfg.NormalizeLocalGUID(info.GUID) != mg {
			stale = true
			staleKind = "adapter_changed"
		}
	}
	if stale {
		st.valid = false
		st.info = netcfg.LocalInterfaceInfo{}
		st.readAt = time.Time{}
		if staleKind != "" {
			st.lastStale = staleKind
		}
		st.revision++
		st.mu.Unlock()
		return false
	}
	st.info = info
	st.adapterKey = adapterKey
	st.wantDNS, st.wantWiFi = wantDNS, wantWiFi
	st.readAt = now
	st.valid = true
	st.expired = false
	st.lastStale = ""
	st.revision++
	st.mu.Unlock()
	a.RefreshTrayMenu()
	a.setStatus(localSupplementStatusMessage(info, wantDNS, wantWiFi))
	return true
}

// localSupplementStatusMessage reports the read outcome without including
// the read values or other sensitive text.
func localSupplementStatusMessage(info netcfg.LocalInterfaceInfo, wantDNS, wantWiFi bool) string {
	troubled := false
	check := func(r netcfg.LocalReadResult) {
		switch r.Status {
		case netcfg.LocalReadDenied, netcfg.LocalReadUnavailable, netcfg.LocalReadNotConnected,
			netcfg.LocalReadUnsupported, netcfg.LocalReadFailed:
			troubled = true
		}
	}
	if wantDNS {
		check(info.DNSSuffix)
	}
	if wantWiFi {
		check(info.WiFiName)
	}
	if troubled {
		return "⚠ 已读取本机接口信息，部分项被拒绝或不可用，详见推荐面板（仅保存在本次运行内存）"
	}
	return "✓ 已读取本机接口信息，详见推荐面板（仅保存在本次运行内存）"
}

func localReadStatusText(noun string, r netcfg.LocalReadResult) string {
	detail := strings.TrimSpace(r.Detail)
	withDetail := func(head string) string {
		if detail == "" {
			return noun + "：" + head
		}
		return noun + "：" + head + "（" + detail + "）"
	}
	switch r.Status {
	case netcfg.LocalReadOK:
		return noun + "：" + r.Value
	case netcfg.LocalReadEmpty:
		if detail == "" {
			detail = "未配置"
		}
		return noun + "：" + detail
	case netcfg.LocalReadDenied:
		return withDetail("已拒绝访问")
	case netcfg.LocalReadUnavailable:
		return withDetail("不可用")
	case netcfg.LocalReadNotConnected:
		return withDetail("未连接")
	case netcfg.LocalReadUnsupported:
		return withDetail("系统不支持")
	case netcfg.LocalReadFailed:
		return withDetail("读取失败")
	}
	return noun + "：未读取"
}

func localReadStatusColor(r netcfg.LocalReadResult) ui.Color {
	switch r.Status {
	case netcfg.LocalReadDenied, netcfg.LocalReadFailed:
		return colDanger
	case netcfg.LocalReadUnavailable, netcfg.LocalReadNotConnected, netcfg.LocalReadUnsupported:
		return colWarn
	}
	return colTextMuted
}

func hashLocalValue(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return h.Sum64()
}

// localSupplementFingerprint is the tray-fingerprint part of the optional
// local read: options, revision, staleness and value/status hashes. Raw
// values never appear in the fingerprint string.
func (a *App) localSupplementFingerprint() string {
	v := a.localSupplementView()
	var b strings.Builder
	fmt.Fprintf(&b, "opt=%v/%v;rev=%d;stale=%s;", v.EnableDNS, v.EnableWiFi, v.Revision, v.StaleReason)
	if v.HasResult {
		fmt.Fprintf(&b, "dns=%s:%x;wifi=%s:%x;",
			v.Info.DNSSuffix.Status, hashLocalValue(v.Info.DNSSuffix.Value),
			v.Info.WiFiName.Status, hashLocalValue(v.Info.WiFiName.Value))
	}
	return b.String()
}

// presetRecommendLocalPanel draws the opt-in controls and the clearly
// labelled read outcome inside the recommendation panel. Rendering reads
// only the in-memory cache; only the explicit checkbox actions and
// 读取本机信息 button change state or start a read.
func (a *App) presetRecommendLocalPanel(c *ui.Context) {
	src := &a.Pre.RecSources
	ui.Column(c).Gap(6).Padding(8).Background(colSurface).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
		ui.Row(c).MinHeight(26).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, nsLabel("可选本机匹配：", "Optional local matching:")).FontSize(bodySize).TextColor(colLabel).SingleLine()
			nsHelp(c, nsLabel("本机匹配", "Local matching"), nsLabel(
				"仅在点击「读取本机信息」后读取当前网卡，结果有效期 2 分钟，只保存在本次运行内存；绑定或忽略时，Wi-Fi 名称和 DNS 后缀只保存匹配摘要。",
				"Reads the current adapter only after clicking Read local info; the result is valid for 2 minutes and kept in memory for this run only. Binding or ignoring stores only a match digest of the Wi-Fi name and DNS suffix."))
			if ui.Checkbox(c, &src.EnableDNSSuffix, nsLabel("匹配本机接口 DNS 后缀", "Match local DNS suffix")).FontSize(hintSize).Changed() {
				a.localSupplementOptionsChanged()
			}
			if ui.Checkbox(c, &src.EnableWiFiName, nsLabel("匹配当前 Wi-Fi 名称", "Match current Wi-Fi name")).FontSize(hintSize).Changed() {
				a.localSupplementOptionsChanged()
			}
			presetAction(c, "refresh", nsLabel("读取本机信息", "Read local info"), a.busyNow(), func() { a.requestLocalSupplementRead() }).Shrink(0)
		})
		view := a.localSupplementView()
		if !view.EnableDNS && !view.EnableWiFi {
			hint(c, nsLabel("本机接口 DNS 后缀与 Wi-Fi 名称匹配未启用。", "Local DNS suffix and Wi-Fi name matching are disabled."))
			return
		}
		switch {
		case view.Reading:
			hint(c, nsLabel("正在读取本机接口信息…", "Reading local interface info…"))
		case view.HasResult:
			if view.EnableDNS {
				ui.Text(c, localReadStatusText(nsLabel("本机接口 DNS 后缀", "Local DNS suffix"), view.Info.DNSSuffix)).
					FontSize(hintSize).TextColor(localReadStatusColor(view.Info.DNSSuffix))
			}
			if view.EnableWiFi {
				ui.Text(c, localReadStatusText(nsLabel("当前 Wi-Fi 名称", "Current Wi-Fi name"), view.Info.WiFiName)).
					FontSize(hintSize).TextColor(localReadStatusColor(view.Info.WiFiName))
			}
		case view.StaleReason == "expired":
			hint(c, nsLabel("本机接口信息已过期，已停止用于匹配，请点「读取本机信息」重新读取。", "Local interface info expired and is no longer used for matching; click Read local info to read again."))
		case view.StaleReason == "adapter_changed":
			hint(c, nsLabel("已切换网卡，之前读取的本机接口信息已失效，请重新读取。", "The adapter changed and the previous local interface info is no longer valid; read again."))
		case view.StaleReason == "options_changed":
			hint(c, nsLabel("可选匹配项已变化，之前读取的本机接口信息已清除，请重新读取。", "Local matching options changed and the previous local interface info was cleared; read again."))
		default:
			hint(c, nsLabel("尚未读取本机接口信息，点「读取本机信息」获取。", "Local interface info has not been read; click Read local info."))
		}
	})
}

// profileAdapterType* labels are the options of the adapter-type filter. A
// profile is associated with a local adapter by its saved Adapter name or,
// when that does not match, by a recommendation binding's adapter GUID; a
// profile with no such local association is listed under 未知类型.
const (
	profileAdapterTypeAll      = "全部网卡类型"
	profileAdapterTypeEthernet = "有线以太网"
	profileAdapterTypeWiFi     = "无线 Wi-Fi"
	profileAdapterTypeVirtual  = "虚拟/VPN"
	profileAdapterTypeOther    = "其他类型"
	profileAdapterTypeUnknown  = "未知类型"
)

func adapterTypeLabelForLocal(ad netcfg.Adapter) string {
	switch ad.Category {
	case netcfg.CategoryWiFi:
		return profileAdapterTypeWiFi
	case netcfg.CategoryVPN, netcfg.CategoryVirtual:
		return profileAdapterTypeVirtual
	}
	switch ad.IfType {
	case 71:
		return profileAdapterTypeWiFi
	case 6, 0:
		return profileAdapterTypeEthernet
	}
	return profileAdapterTypeOther
}

// localAdaptersForType returns the local adapter list used for association:
// visible adapters first, then every classified adapter (hidden virtual/VPN
// adapters included), without duplicates.
func (a *App) localAdaptersForType() []netcfg.Adapter {
	out := make([]netcfg.Adapter, 0, len(a.adapters)+len(a.allAdapters))
	seen := map[string]bool{}
	add := func(list []netcfg.Adapter) {
		for _, ad := range list {
			key := strings.ToUpper(strings.TrimSpace(ad.Name))
			if g := netcfg.NormalizeLocalGUID(ad.GUID); g != "" {
				key = "guid:" + g
			}
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, ad)
		}
	}
	add(a.adapters)
	add(a.allAdapters)
	return out
}

// profileAdapterTypes associates every saved profile with the type of its
// local adapter: by the saved Adapter name first, then by a recommendation
// binding's GUID. Profiles with no matching local adapter map to 未知类型.
func (a *App) profileAdapterTypes() map[string]string {
	adapters := a.localAdaptersForType()
	byName := map[string]string{}
	byGUID := map[string]string{}
	knownGUIDs := map[string]bool{}
	for _, ad := range adapters {
		label := adapterTypeLabelForLocal(ad)
		if name := strings.ToUpper(strings.TrimSpace(ad.Name)); name != "" {
			if _, ok := byName[name]; !ok {
				byName[name] = label
			}
		}
		if g := netcfg.NormalizeLocalGUID(ad.GUID); g != "" {
			byGUID[g] = label
			knownGUIDs[g] = true
		}
	}
	a.ensureRecommendations()
	bindings := map[string][]string{}
	for _, b := range a.Pre.Rec.Bindings {
		if g := netcfg.NormalizeLocalGUID(b.GUID); g != "" {
			bindings[strings.TrimSpace(b.ProfileName)] = append(bindings[strings.TrimSpace(b.ProfileName)], g)
		}
	}
	out := make(map[string]string, len(a.profiles))
	for _, p := range a.profiles {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		label := profileAdapterTypeUnknown
		if key := strings.ToUpper(strings.TrimSpace(p.Adapter)); key != "" {
			if t, ok := byName[key]; ok {
				label = t
			}
		}
		if label == profileAdapterTypeUnknown {
			for _, g := range bindings[name] {
				if t, ok := byGUID[g]; ok && knownGUIDs[g] {
					label = t
					break
				}
			}
		}
		out[name] = label
	}
	return out
}

func profileMatchesAdapterType(profileType, filter string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" || filter == profileAdapterTypeAll {
		return true
	}
	if profileType == "" {
		profileType = profileAdapterTypeUnknown
	}
	return profileType == filter
}
