package ui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"netshift/internal/configsvc"
	"netshift/internal/environment"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
	"netshift/internal/sysnet"
	"netshift/internal/tasks"
)

// EnvironmentState is the network environments window's state (E2/3A): the
// named environments loaded from environments.json, the persisted exit
// records, the editor draft, the combined difference preview awaiting
// confirmation and the last execution report. store and exec are test
// seams; nil means the app's data directory and the real system boundaries.
type EnvironmentState struct {
	Loaded  bool
	LoadErr string

	Envs      []*environment.Environment
	Active    []*environment.ExitRecord
	Snapshots []*environment.Snapshot

	Selected string
	Draft    *envDraft

	// Preview is the combined difference preview, shown until the user
	// confirms or cancels it; Confirm is the fingerprint shown.
	Preview     *environment.Plan
	PreviewOpen bool
	Confirm     string

	// Report is the last execution or exit-restoration report.
	Report     *environment.Result
	ReportOpen bool

	// DeleteArmed is the environment a first delete click armed: a second
	// click on the same one deletes it.
	DeleteArmed string

	store *environment.Store
	exec  *environment.Executor
}

// envStore returns the environment file store, created once per app.
func (a *App) envStore() *environment.Store {
	if a.Env.store != nil {
		return a.Env.store
	}
	if a.store == nil {
		return nil
	}
	a.Env.store = environment.NewStore(a.store.Dir)
	return a.Env.store
}

// envExecutor returns the system boundary: the test seam when installed,
// else the real adapters, configsvc write functions, routing commands and
// sysnet proxy reads/writes. A test seam never reaches the real system.
func (a *App) envExecutor() environment.Executor {
	if a.Env.exec != nil {
		return *a.Env.exec
	}
	st := a.envStore()
	proxySvc := sysnet.DefaultProxyService()
	return environment.Executor{
		ReadAdapters: netcfg.List,
		Config: configsvc.Executor{
			Write:           writeRequest,
			WriteAddr:       writeAddress,
			WriteGateways:   writeGateway,
			WriteDNSRequest: writeDNSRequest,
			Read:            readbackList,
		},
		ConfigOpts: configsvc.ExecuteOptions{
			Interval:        staticPollEvery,
			StaticTimeout:   staticPollLimit,
			LeaseInterval:   syncPollEvery,
			LeaseFirstDelay: dhcpSampleDelay,
			LeaseTimeout:    syncPollTimeout,
			LeaseSameAfter:  staticPollLimit,
		},
		Routes: routing.Executor{Run: routing.LiveRunner(), ReadTable: routing.Table},
		// The environment reuses the same proxy service, validation, account
		// guard and both-scope read/write path as the proxy page.
		ReadProxy: func() (environment.ProxyConfig, error) {
			snap := proxySvc.ReadSnapshot()
			cfg := snap.StateConfig()
			if !snap.WinINet.OK && !snap.WinHTTP.OK {
				return environment.ProxyConfig{}, errors.New("读取用户 WinINet 与 WinHTTP 代理均失败：WinINet " + snap.WinINet.Err + "；WinHTTP " + snap.WinHTTP.Err)
			}
			return cfg, nil
		},
		WriteProxy: func(p environment.ProxyConfig) error {
			return proxySvc.WriteTarget(p)
		},
		SaveSnapshot: st.SaveSnapshot,
		SaveExit:     st.SaveExit,
		DropExit:     st.DropExit,
	}
}

// loadEnvironments reads environments.json into the window's state. A
// missing file is an empty list; a damaged one is reported (the store has
// already backed it up) and nothing is overwritten.
func (a *App) loadEnvironments() {
	a.Env.Loaded = true
	st := a.envStore()
	if st == nil {
		a.Env.LoadErr = "没有可用的数据目录，无法读取网络环境"
		return
	}
	state, err := st.Load()
	a.Env.Envs = state.Environments
	a.Env.Active = state.Active
	a.Env.Snapshots = state.Snapshots
	if err != nil {
		a.Env.LoadErr = err.Error()
		return
	}
	a.Env.LoadErr = ""
	a.envFixSelection()
}

// envFixSelection keeps the selection on an existing environment.
func (a *App) envFixSelection() {
	if a.Env.Selected != "" && a.envByID(a.Env.Selected) != nil {
		return
	}
	a.Env.Selected = ""
	if len(a.Env.Envs) > 0 {
		a.Env.Selected = a.Env.Envs[0].ID
	}
}

func (a *App) envByID(id string) *environment.Environment {
	for _, e := range a.Env.Envs {
		if e.ID == id {
			return e
		}
	}
	return nil
}

func (a *App) envSelected() *environment.Environment {
	return a.envByID(a.Env.Selected)
}

// envActiveOf returns the persisted exit record of the environment, if any.
func (a *App) envActiveOf(id string) *environment.ExitRecord {
	for _, r := range a.Env.Active {
		if r.EnvironmentID == id {
			return r.Clone()
		}
	}
	return nil
}

// envOtherActive returns another environment still owing original values.
func (a *App) envOtherActive(id string) *environment.ExitRecord {
	for _, r := range a.Env.Active {
		if r.EnvironmentID != id {
			return r.Clone()
		}
	}
	return nil
}

// envReload reads the file again after an execution touched it, and reports
// a read failure without discarding what is shown.
func (a *App) envReload() {
	st := a.envStore()
	if st == nil {
		return
	}
	state, err := st.Load()
	if err != nil {
		a.Env.LoadErr = err.Error()
		return
	}
	a.Env.LoadErr = ""
	a.Env.Envs, a.Env.Active, a.Env.Snapshots = state.Environments, state.Active, state.Snapshots
	a.envFixSelection()
}

// envMutate loads the file, applies fn to a fresh copy and saves it; a load
// or save failure leaves the file and the shown list as they were.
func (a *App) envMutate(fn func(st *environment.State) error) error {
	if err := a.LaunchWriteBlocked(); err != nil {
		return err
	}
	st := a.envStore()
	if st == nil {
		return errors.New("没有可用的数据目录")
	}
	cur, err := st.Load()
	if err != nil {
		return fmt.Errorf("环境文件读取失败，未保存任何改动：%w", err)
	}
	if err := fn(cur); err != nil {
		return err
	}
	if err := st.Save(cur); err != nil {
		return err
	}
	a.Env.LoadErr = ""
	a.Env.Envs, a.Env.Active, a.Env.Snapshots = cur.Environments, cur.Active, cur.Snapshots
	a.envFixSelection()
	return nil
}

// envNewID builds a unique environment id from the current time.
func (a *App) envNewID(st *environment.State) string {
	base := "env-" + time.Now().UTC().Format("20060102T150405.000000000")
	id := base
	for n := 2; ; n++ {
		taken := false
		for _, e := range st.Environments {
			if e.ID == id {
				taken = true
				break
			}
		}
		if !taken {
			return id
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
}

// envUniqueName returns name, or name with " 2", " 3"… until it is free.
func envUniqueName(st *environment.State, name, except string) string {
	if !st.NameTaken(name, except) {
		return name
	}
	for n := 2; ; n++ {
		cand := fmt.Sprintf("%s %d", name, n)
		if !st.NameTaken(cand, except) {
			return cand
		}
	}
}

// --- The editor draft: string-bound fields the view edits directly. ---

var (
	envActionKeys       = []string{string(environment.ActionKeep), string(environment.ActionApply), string(environment.ActionRestore)}
	envActionLabels     = []string{"保持", "应用", "恢复原值"}
	envAddrModes        = []string{environment.ModeDHCP, environment.ModeStatic}
	envAddrLabels       = []string{"自动获取（DHCP）", "静态"}
	envDNSModes         = []string{environment.ModeAuto, environment.ModeManual}
	envDNSLabels        = []string{"自动获取", "手动"}
	envMetricModes      = []string{environment.ModeAuto, environment.ModeManual}
	envMetricLabels     = []string{"自动", "手动"}
	envProxyScopeKeys   = []string{string(sysnet.ProxyScopeUser), string(sysnet.ProxyScopeWinHTTP), string(sysnet.ProxyScopeBoth)}
	envProxyScopeLabels = []string{"当前用户 WinINet", "本机 WinHTTP（需管理员）", "两者"}
)

// envDraft is one environment being edited: a new one or a copy of an
// existing one. Nothing is written until 保存.
type envDraft struct {
	ID     string
	IsNew  bool
	Name   string
	Note   string
	Color  string
	Pinned bool
	Err    string

	Adapters []envDraftAdapter

	RoutesAction  string
	RoutesAdapter string // GUID
	RoutesTargets string // 每行一个 net/prefix 或 net mask
	RoutesGateway string
	RoutesPersist bool
	RoutesDelete  bool

	ProxyAction   string
	ProxyEnabled  bool
	ProxyServer   string
	ProxyOverride string
	ProxyPAC      string
	ProxyScope    string
}

type envDraftAdapter struct {
	GUID string
	Name string // hint from the last live list
	Role string

	AddressAction string
	AddressMode   string
	AddressIP     string
	AddressMask   string
	AddressGW     string

	DNSAction  string
	DNSMode    string
	DNSServers string

	MetricAction string
	MetricMode   string
	MetricValue  string
	Absent       bool // GUID is not in the live adapter list
}

func envActionLabelOf(action environment.Action) string {
	switch action.Effective() {
	case environment.ActionApply:
		return "应用"
	case environment.ActionRestore:
		return "恢复原值"
	default:
		return "保持"
	}
}

// envActionOfLabel maps the editor's action label back to the model value.
func envActionOfLabel(label string) environment.Action {
	return environment.Action(envOptionKey(envActionLabels, envActionKeys, label))
}

func envOptionLabel(labels, keys []string, key string) string {
	for i, k := range keys {
		if k == key {
			return labels[i]
		}
	}
	return labels[0]
}

func envOptionKey(labels, keys []string, label string) string {
	for i, l := range labels {
		if l == label {
			return keys[i]
		}
	}
	return keys[0]
}

// splitEnvList splits a field's text into items on commas, Chinese commas,
// semicolons and whitespace.
func splitEnvList(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case ',', '，', ';', '；', ' ', '\t', '\r', '\n':
			return true
		}
		return false
	})
	var out []string
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// formatGateways renders gateways as "addr" or "addr:metric".
func formatGateways(gs []model.Gateway) string {
	var parts []string
	for _, g := range gs {
		a := strings.TrimSpace(g.Addr)
		if a == "" {
			continue
		}
		if g.Metric > 0 {
			a += fmt.Sprintf(":%d", g.Metric)
		}
		parts = append(parts, a)
	}
	return strings.Join(parts, ", ")
}

// parseGateways reads "addr" or "addr:metric" items.
func parseGateways(s string) ([]model.Gateway, error) {
	var out []model.Gateway
	for _, item := range splitEnvList(s) {
		addr, metric := item, 0
		if i := strings.LastIndex(item, ":"); i > 0 {
			addr = item[:i]
			n := 0
			if _, err := fmt.Sscanf(item[i+1:], "%d", &n); err != nil {
				return nil, fmt.Errorf("网关跃点数无法解析：%q", item)
			}
			metric = n
		}
		out = append(out, model.Gateway{Addr: addr, Metric: metric})
	}
	return out, nil
}

// draftOf builds a draft from an environment; live is the current adapter
// list, used only to show names and whether a GUID is present.
func envDraftOf(env *environment.Environment, live []netcfg.Adapter, isNew bool) *envDraft {
	d := &envDraft{ID: env.ID, IsNew: isNew, Name: env.Name, Note: env.Note, Color: env.Color, Pinned: env.Pinned,
		RoutesAction: envActionLabels[0], ProxyAction: envActionLabels[0]}
	if env.Routes != nil {
		d.RoutesAction = envActionLabelOf(env.Routes.Action)
		d.RoutesAdapter = env.Routes.AdapterGUID
		var lines []string
		for _, t := range env.Routes.Targets {
			s := strings.TrimSpace(t.Net) + "/" + strings.TrimSpace(t.Mask)
			if t.Direct {
				s += " 直连"
			}
			lines = append(lines, s)
		}
		d.RoutesTargets = strings.Join(lines, "\n")
		d.RoutesGateway = env.Routes.Gateway
		d.RoutesPersist = env.Routes.Persist
		d.RoutesDelete = env.Routes.DeleteDefault
	}
	if env.Proxy != nil {
		d.ProxyAction = envActionLabelOf(env.Proxy.Action)
		d.ProxyEnabled = env.Proxy.Enabled
		d.ProxyServer = env.Proxy.Server
		d.ProxyOverride = env.Proxy.Override
		d.ProxyPAC = env.Proxy.PAC
		d.ProxyScope = envOptionLabel(envProxyScopeLabels, envProxyScopeKeys, string(sysnet.NormalizeProxyScope(env.Proxy.Scope)))
	}
	for _, entry := range env.Adapters {
		da := envDraftAdapter{GUID: entry.GUID, Name: entry.Name, Role: entry.Role,
			AddressAction: envActionLabelOf(entry.Address.Action), AddressMode: envOptionLabel(envAddrLabels, envAddrModes, entry.Address.Mode),
			AddressIP: strings.Join(entry.Address.IPv4, ", "), AddressMask: strings.Join(entry.Address.Masks, ", "),
			AddressGW: formatGateways(entry.Address.Gateways),
			DNSAction: envActionLabelOf(entry.DNS.Action), DNSMode: envOptionLabel(envDNSLabels, envDNSModes, entry.DNS.Mode), DNSServers: strings.Join(entry.DNS.Servers, ", "),
			MetricAction: envActionLabelOf(entry.Metric.Action), MetricMode: envOptionLabel(envMetricLabels, envMetricModes, entry.Metric.Mode), MetricValue: ""}
		if entry.Metric.Value > 0 {
			da.MetricValue = fmt.Sprintf("%d", entry.Metric.Value)
		}
		if da.AddressMode == "" {
			da.AddressMode = envAddrLabels[0]
		}
		if da.DNSMode == "" {
			da.DNSMode = envDNSLabels[0]
		}
		if da.MetricMode == "" {
			da.MetricMode = envMetricLabels[0]
		}
		da.Absent = !envHasGUID(live, entry.GUID)
		for _, ad := range live {
			if strings.EqualFold(strings.TrimSpace(ad.GUID), strings.TrimSpace(entry.GUID)) {
				da.Name = ad.Name
				break
			}
		}
		if da.Name == "" {
			da.Name = entry.GUID
		}
		d.Adapters = append(d.Adapters, da)
	}
	return d
}

func envHasGUID(list []netcfg.Adapter, guid string) bool {
	for _, ad := range list {
		if strings.EqualFold(strings.TrimSpace(ad.GUID), strings.TrimSpace(guid)) {
			return true
		}
	}
	return false
}

// parseRoutes reads one target per line: "net/prefix", "net mask", with an
// optional 直连 suffix.
func parseEnvRouteTargets(text string) ([]environment.RouteTarget, error) {
	var out []environment.RouteTarget
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		direct := false
		if strings.HasSuffix(line, "直连") {
			direct = true
			line = strings.TrimSpace(strings.TrimSuffix(line, "直连"))
		}
		var netStr, mask string
		if strings.Contains(line, "/") {
			parts := strings.SplitN(line, "/", 2)
			netStr, mask = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			if n, err := parsePrefix(mask); err == nil {
				mask = prefixToMask(n)
			}
		} else {
			f := strings.Fields(line)
			if len(f) >= 2 {
				netStr, mask = f[0], f[1]
			} else if len(f) == 1 {
				netStr = f[0]
			}
		}
		if netStr == "" || mask == "" {
			return nil, fmt.Errorf("分流目标无法解析：%q（应为 172.16.0.0/12 或 172.16.0.0 255.240.0.0）", line)
		}
		out = append(out, environment.RouteTarget{Net: netStr, Mask: mask, Direct: direct})
	}
	return out, nil
}

func parsePrefix(s string) (int, error) {
	n := 0
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n); err != nil {
		return 0, err
	}
	if n < 0 || n > 32 {
		return 0, fmt.Errorf("前缀长度应在 0..32 之间：%d", n)
	}
	return n, nil
}

func prefixToMask(n int) string {
	if n <= 0 {
		return "0.0.0.0"
	}
	v := uint32(0xFFFFFFFF) << uint(32-n)
	return fmt.Sprintf("%d.%d.%d.%d", byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

// toEnvironment parses the draft into an environment, reporting the first
// bad value so the editor can keep it in place.
func (d *envDraft) toEnvironment() (*environment.Environment, error) {
	env := &environment.Environment{ID: d.ID, Name: strings.TrimSpace(d.Name), Note: strings.TrimSpace(d.Note),
		Color: strings.TrimSpace(d.Color), Pinned: d.Pinned}
	for i := range d.Adapters {
		da := &d.Adapters[i]
		entry := environment.AdapterEntry{GUID: strings.TrimSpace(da.GUID), Name: strings.TrimSpace(da.Name), Role: strings.TrimSpace(da.Role)}
		entry.Address.Action = envActionOfLabel(da.AddressAction)
		entry.Address.Mode = envOptionKey(envAddrLabels, envAddrModes, da.AddressMode)
		if entry.Address.Action.Effective() == environment.ActionApply && entry.Address.Mode == environment.ModeStatic {
			entry.Address.IPv4 = splitEnvList(da.AddressIP)
			entry.Address.Masks = splitEnvList(da.AddressMask)
			// 允许 "10.0.0.5/24" 写法：没有单独掩码时从斜杠拆出。
			if len(entry.Address.Masks) == 0 {
				var ips, masks []string
				for _, item := range entry.Address.IPv4 {
					if j := strings.Index(item, "/"); j > 0 {
						ips = append(ips, item[:j])
						m := item[j+1:]
						if n, err := parsePrefix(m); err == nil {
							m = prefixToMask(n)
						}
						masks = append(masks, m)
						continue
					}
					ips = append(ips, item)
				}
				entry.Address.IPv4, entry.Address.Masks = ips, masks
			}
			gws, err := parseGateways(da.AddressGW)
			if err != nil {
				return nil, fmt.Errorf("%s 的地址：%w", da.Name, err)
			}
			entry.Address.Gateways = gws
		}
		entry.DNS.Action = envActionOfLabel(da.DNSAction)
		entry.DNS.Mode = envOptionKey(envDNSLabels, envDNSModes, da.DNSMode)
		if entry.DNS.Action.Effective() == environment.ActionApply && entry.DNS.Mode == environment.ModeManual {
			entry.DNS.Servers = splitEnvList(da.DNSServers)
		}
		entry.Metric.Action = envActionOfLabel(da.MetricAction)
		entry.Metric.Mode = envOptionKey(envMetricLabels, envMetricModes, da.MetricMode)
		if entry.Metric.Action.Effective() == environment.ActionApply && entry.Metric.Mode == environment.ModeManual {
			n, err := strconv.Atoi(strings.TrimSpace(da.MetricValue))
			if err != nil || n < 1 || n > 9999 {
				return nil, fmt.Errorf("%s 的跃点：手动跃点应为 1..9999 的数字，当前 %q", da.Name, da.MetricValue)
			}
			entry.Metric.Value = n
		}
		env.Adapters = append(env.Adapters, entry)
	}
	if ra := envActionOfLabel(d.RoutesAction).Effective(); ra != environment.ActionKeep {
		targets, err := parseEnvRouteTargets(d.RoutesTargets)
		if err != nil {
			return nil, err
		}
		env.Routes = &environment.RouteSpec{Action: ra, AdapterGUID: strings.TrimSpace(d.RoutesAdapter), Targets: targets,
			Gateway: strings.TrimSpace(d.RoutesGateway), Persist: d.RoutesPersist, DeleteDefault: d.RoutesDelete}
	}
	if pa := envActionOfLabel(d.ProxyAction).Effective(); pa != environment.ActionKeep {
		scope := sysnet.ProxyScope(envOptionKey(envProxyScopeLabels, envProxyScopeKeys, d.ProxyScope))
		env.Proxy = &environment.ProxySpec{Action: pa, Enabled: d.ProxyEnabled, Server: strings.TrimSpace(d.ProxyServer),
			Override: sysnet.NormalizeOverride(d.ProxyOverride), PAC: strings.TrimSpace(d.ProxyPAC), Scope: scope}
	}
	if err := env.Validate(); err != nil {
		return nil, err
	}
	return env, nil
}

// --- Editor operations ---

// envStartNew opens a fresh draft: every adapter currently listed starts as
// 保持, so nothing is touched until the user marks what the environment sets.
func (a *App) envStartNew() {
	if !a.Env.Loaded {
		a.loadEnvironments()
	}
	d := &envDraft{IsNew: true, Name: "", RoutesAction: envActionLabels[0], ProxyAction: envActionLabels[0], ProxyScope: envProxyScopeLabels[0]}
	for _, ad := range a.allAdapters {
		d.Adapters = append(d.Adapters, envDraftAdapter{GUID: ad.GUID, Name: ad.Name,
			AddressAction: envActionLabels[0], AddressMode: envAddrLabels[0],
			DNSAction: envActionLabels[0], DNSMode: envDNSLabels[0],
			MetricAction: envActionLabels[0], MetricMode: envMetricLabels[0]})
	}
	d.RoutesAdapter = firstGUIDOf(a.allAdapters)
	a.Env.Draft = d
	a.Env.DeleteArmed = ""
	a.setStatus("新建网络环境：为每张网卡选择角色与要应用的字段")
}

func firstGUIDOf(list []netcfg.Adapter) string {
	if len(list) == 0 {
		return ""
	}
	return list[0].GUID
}

// envEditSelected opens the selected environment in the editor.
func (a *App) envEditSelected() {
	env := a.envSelected()
	if env == nil {
		a.setStatus("✗ 请先选择一个网络环境")
		return
	}
	a.Env.Draft = envDraftOf(env.Clone(), a.allAdapters, false)
	a.Env.DeleteArmed = ""
	a.setStatus("正在编辑环境「" + env.Name + "」")
}

// envCancelEdit discards the draft.
func (a *App) envCancelEdit() {
	a.Env.Draft = nil
	a.setStatus("已放弃编辑，未保存任何改动")
}

// envSaveDraft validates and persists the draft. A name already used by
// another environment is refused; nothing is overwritten.
func (a *App) envSaveDraft() {
	d := a.Env.Draft
	if d == nil {
		return
	}
	env, err := d.toEnvironment()
	if err != nil {
		d.Err = err.Error()
		a.setStatus("✗ " + err.Error())
		return
	}
	name := strings.TrimSpace(d.Name)
	var saved *environment.Environment
	err = a.envMutate(func(st *environment.State) error {
		if st.NameTaken(name, d.ID) {
			return fmt.Errorf("已有同名环境「%s」，请换一个名称", name)
		}
		now := time.Now()
		if d.IsNew {
			env.ID = a.envNewID(st)
			env.CreatedAt, env.UpdatedAt = now, now
			st.Environments = append(st.Environments, env)
		} else {
			old := st.Find(d.ID)
			if old == nil {
				return fmt.Errorf("环境已不存在，未保存")
			}
			env.CreatedAt = old.CreatedAt
			env.UpdatedAt = now
			env.UsedAt, env.UseCount = old.UsedAt, old.UseCount
			for i, e := range st.Environments {
				if e.ID == d.ID {
					st.Environments[i] = env
				}
			}
		}
		saved = env
		return nil
	})
	if err != nil {
		d.Err = err.Error()
		a.setStatus("✗ " + err.Error())
		return
	}
	a.Env.Draft = nil
	a.Env.DeleteArmed = ""
	if saved != nil {
		a.Env.Selected = saved.ID
	}
	a.setStatus("✓ 已保存网络环境「" + env.Name + "」")
}

// envCopySelected duplicates the selected environment under a free name.
func (a *App) envCopySelected() {
	env := a.envSelected()
	if env == nil {
		a.setStatus("✗ 请先选择一个网络环境")
		return
	}
	var copyEnv *environment.Environment
	err := a.envMutate(func(st *environment.State) error {
		c := env.Clone()
		c.ID = a.envNewID(st)
		c.Name = envUniqueName(st, c.Name+" 副本", "")
		now := time.Now()
		c.CreatedAt, c.UpdatedAt, c.UsedAt, c.UseCount = now, now, time.Time{}, 0
		st.Environments = append(st.Environments, c)
		copyEnv = c
		return nil
	})
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	a.Env.Selected = copyEnv.ID
	a.Env.DeleteArmed = ""
	a.setStatus("✓ 已复制为「" + copyEnv.Name + "」")
}

// envDeleteSelected deletes the selected environment: the first click arms,
// the second on the same one deletes. An active environment must be exited
// first so its original values are not lost.
func (a *App) envDeleteSelected() {
	env := a.envSelected()
	if env == nil {
		a.setStatus("✗ 请先选择一个网络环境")
		return
	}
	if a.Env.DeleteArmed != env.ID {
		a.Env.DeleteArmed = env.ID
		a.setStatus("⚠ 再次点击「删除」确认删除环境「" + env.Name + "」（不写入任何系统设置）")
		return
	}
	if a.envActiveOf(env.ID) != nil {
		a.setStatus("✗ 环境「" + env.Name + "」仍处于活动状态，请先退出并恢复原值再删除")
		return
	}
	name := env.Name
	err := a.envMutate(func(st *environment.State) error {
		kept := make([]*environment.Environment, 0, len(st.Environments))
		for _, e := range st.Environments {
			if e.ID != env.ID {
				kept = append(kept, e)
			}
		}
		st.Environments = kept
		return nil
	})
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	a.Env.DeleteArmed = ""
	a.Env.Draft = nil
	a.envFixSelection()
	a.setStatus("✓ 已删除网络环境「" + name + "」")
}

// --- Reading the live system, preview, apply and exit ---

// envRunWork runs work off the UI thread with a busy status; without a
// window (tests) it runs inline so the state is ready on return.
func (a *App) envRunWork(label string, work func() (string, error), done func()) bool {
	if a.isClosed() {
		return false
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能执行：" + strings.TrimPrefix(label, "正在"))
		return false
	}
	if a.main == nil {
		msg, err := work()
		if err != nil {
			a.setStatus("✗ " + err.Error())
		} else if msg != "" {
			a.setStatus("✓ " + msg)
		}
		if done != nil {
			done()
		}
		return true
	}
	return a.async(label, func() (string, error) {
		msg, err := work()
		if done != nil {
			a.post(done)
		}
		return msg, err
	})
}

// envPreviewSelected reads the live system and builds the combined
// difference preview for the selected environment, ready for confirmation.
func (a *App) envPreviewSelected() {
	env := a.envSelected()
	if env == nil {
		a.setStatus("✗ 请先选择一个网络环境")
		return
	}
	a.envPreviewByID(env.ID)
}

func (a *App) envPreviewByID(id string) {
	env := a.envByID(id)
	if env == nil {
		a.setStatus("✗ 环境不存在")
		return
	}
	if a.Env.Loaded {
		a.envReload()
	}
	if other := a.envOtherActive(id); other != nil {
		a.setStatus(fmt.Sprintf("✗ 环境「%s」仍处于活动状态，请先退出并恢复原值，再切换到「%s」", other.EnvironmentName, env.Name))
		return
	}
	if a.ApplyBusy() {
		a.setStatus("✗ 正在应用其他配置，请稍候再试")
		return
	}
	ex := a.envExecutor()
	active := a.envActiveOf(id)
	frozen := env.Clone()
	a.Env.Preview = nil
	a.Env.PreviewOpen = false
	a.Env.Confirm = ""
	var built *environment.Plan
	work := func() (string, error) {
		plan, err := ex.Preview(frozen, active)
		if err != nil {
			return "", fmt.Errorf("读取系统当前配置失败，未生成预览：%w", err)
		}
		built = plan
		return "", nil
	}
	a.envRunWork("正在读取系统当前配置并生成组合差异…", work, func() {
		if built == nil {
			return
		}
		a.Env.Preview = built
		a.Env.PreviewOpen = true
		a.Env.Confirm = built.Fingerprint
		a.Env.ReportOpen = false
		switch {
		case len(built.Blockers) > 0:
			a.setStatus("⚠ 预览有阻止项，无法执行：" + strings.Join(built.Blockers, "；"))
		case built.NoChange:
			a.setStatus("✓ 系统已符合环境「" + frozen.Name + "」，无需写入")
		default:
			a.setStatus(fmt.Sprintf("预览环境「%s」：%d 处将变更，确认后才会写入", frozen.Name, built.Changes))
		}
	})
}

// envCancelPreview drops the preview without writing anything.
func (a *App) envCancelPreview() {
	a.Env.Preview = nil
	a.Env.PreviewOpen = false
	a.Env.Confirm = ""
	a.setStatus("已取消，未写入任何配置")
}

// envConfirmApply executes the preview the user confirmed: the fingerprint
// must still be the one shown, the per-adapter apply locks of the unified
// apply path are taken for the environment's adapters, and the system
// boundaries run off the UI thread.
func (a *App) envConfirmApply() {
	plan := a.Env.Preview
	if plan == nil || !a.Env.PreviewOpen {
		a.setStatus("✗ 没有待确认的网络环境预览")
		return
	}
	env := a.envByID(plan.EnvironmentID)
	if env == nil {
		a.setStatus("✗ 环境已不存在，请重新预览")
		return
	}
	if a.Env.Confirm != plan.Fingerprint {
		a.setStatus("✗ 确认的预览与当前状态不一致，请重新预览")
		return
	}
	if a.ApplyBusy() {
		a.setStatus("✗ 正在应用其他配置，请稍候再试")
		return
	}
	active := a.envActiveOf(env.ID)
	keys := envTaskKeys(env)
	held, err := a.envAcquireTasks(keys)
	if err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	ctx := context.Background()
	if len(held) > 0 {
		ctx = held[0].Context()
	}
	var executed environment.Result
	var hasExec bool
	ex := a.envExecutor()
	frozen := env.Clone()
	confirmed := plan.Fingerprint
	a.Env.Preview = nil
	a.Env.PreviewOpen = false
	a.Env.Confirm = ""
	work := func() (string, error) {
		defer a.envReleaseTasks(held)
		executed = ex.Execute(ctx, frozen, active, confirmed)
		hasExec = true
		return "", nil
	}
	if !a.envRunWork("正在应用网络环境「"+frozen.Name+"」…", work, func() {
		// done runs on the UI thread: the state is only touched there.
		a.envReload()
		if hasExec {
			if executed.Status == environment.StatusVerified {
				if err := a.envMutate(func(st *environment.State) error {
					if e := st.Find(frozen.ID); e != nil {
						e.UsedAt = time.Now()
						e.UseCount++
					}
					return nil
				}); err != nil {
					executed.Warnings = append(executed.Warnings, "使用记录未保存："+err.Error())
				}
			}
			res := executed
			a.Env.Report = &res
			a.Env.ReportOpen = true
			a.setStatus(a.Env.Report.Summary())
		}
		a.envRefreshAfterApply()
	}) {
		a.envReleaseTasks(held)
	}
}

// envExitActive exits an environment: every original value the record still
// owes is put back, guarded against external changes, and the persisted
// record is dropped once nothing is owed.
func (a *App) envExitActive(envID string) {
	a.exitEnvironment(envID, nil)
}

// 仅在用户选择恢复并退出后执行。每次回读磁盘并核对该环境退出记录已移除。
func (a *App) restoreEnvironmentBeforeQuit() {
	id := a.Env.Active[0].EnvironmentID
	a.exitEnvironment(id, func(err error) {
		if err != nil {
			a.exitDone(err.Error())
			return
		}
		a.exitStep()
	})
}

func (a *App) exitEnvironment(envID string, done func(error)) {
	fail := func(err error) {
		if done != nil {
			done(err)
		} else {
			a.setStatus("✗ " + err.Error())
		}
	}
	rec := a.envActiveOf(envID)
	if rec == nil {
		fail(errors.New("该环境没有待恢复的原值记录"))
		return
	}
	if a.ApplyBusy() {
		fail(errors.New("正在应用其他配置，请稍候再试"))
		return
	}
	keys := envExitTaskKeys(rec)
	held, err := a.envAcquireTasks(keys)
	if err != nil {
		fail(err)
		return
	}
	ctx := context.Background()
	if len(held) > 0 {
		ctx = held[0].Context()
	}
	var executed environment.Result
	var hasExec bool
	ex := a.envExecutor()
	name := rec.EnvironmentName
	work := func() (string, error) {
		defer a.envReleaseTasks(held)
		executed = ex.RestoreExit(ctx, rec)
		hasExec = true
		return "", nil
	}
	if !a.envRunWork("正在退出环境「"+name+"」并恢复原值…", work, func() {
		a.envReload()
		if hasExec {
			res := executed
			a.Env.Report = &res
			a.Env.ReportOpen = true
			a.setStatus(a.Env.Report.Summary())
		}
		if done != nil {
			switch {
			case a.Env.LoadErr != "":
				done(fmt.Errorf("重新读取退出记录失败：%s", a.Env.LoadErr))
			case !hasExec || (executed.Status != environment.StatusExitVerified && executed.Status != environment.StatusExitNothing) || a.envActiveOf(envID) != nil:
				done(fmt.Errorf("环境「%s」尚未完成恢复：%s", name, executed.Summary()))
			default:
				done(nil)
			}
			return
		}
		a.envRefreshAfterApply()
	}) {
		a.envReleaseTasks(held)
		fail(errors.New("环境恢复尚未开始"))
	}
}

// envRefreshAfterApply refreshes the adapter list after an execution that
// changed the system; a test seam never reaches the real machine.
func (a *App) envRefreshAfterApply() {
	if a.Env.exec != nil {
		return
	}
	if a.main == nil {
		return
	}
	a.refreshDataFor("")
}

// envTaskKeys lists the scheduler keys of the environment's adapters, the
// same key the single-adapter apply path uses (the GUID, lower case).
func envTaskKeys(env *environment.Environment) []string {
	var keys []string
	for _, e := range env.Adapters {
		if g := strings.ToLower(strings.TrimSpace(e.GUID)); g != "" {
			keys = append(keys, g)
		}
	}
	return keys
}

func envExitTaskKeys(rec *environment.ExitRecord) []string {
	var keys []string
	for _, a := range rec.Adapters {
		if g := strings.ToLower(strings.TrimSpace(a.GUID)); g != "" {
			keys = append(keys, g)
		}
	}
	if rec.Routes != nil {
		if g := strings.ToLower(strings.TrimSpace(rec.Routes.AdapterGUID)); g != "" {
			keys = append(keys, g)
		}
	}
	return keys
}

// envAcquireTasks takes the unified apply path's per-adapter tasks for the
// environment's adapters, so a single-adapter apply and an environment
// apply never write the same adapter at once. On a busy key every task
// already taken is released.
func (a *App) envAcquireTasks(keys []string) ([]*tasks.Task, error) {
	if err := a.writeAccess(len(keys) > 0); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var held []*tasks.Task
	for _, k := range keys {
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		t, err := a.Apply.tasks.Begin(tasks.Key(k), applyTaskTimeout)
		if err != nil {
			for _, h := range held {
				a.Apply.tasks.End(h)
			}
			return nil, fmt.Errorf("网卡正在应用其他配置，请稍候再试")
		}
		held = append(held, t)
	}
	return held, nil
}

func (a *App) envReleaseTasks(held []*tasks.Task) {
	for _, t := range held {
		a.Apply.tasks.End(t)
	}
}

// envRefresh reloads environments.json and reports the result.
func (a *App) envRefresh() {
	if a.busyNow() || a.ApplyBusy() {
		return
	}
	a.loadEnvironments()
	if a.Env.LoadErr != "" {
		a.setStatus("⚠ 读取失败：" + a.Env.LoadErr)
		return
	}
	a.setStatus(fmt.Sprintf("✓ 已刷新网络环境：%d 个环境，%d 个待恢复", len(a.Env.Envs), len(a.Env.Active)))
}

// envActiveCount reports how many environments still owe original values.
func (a *App) envActiveCount() int { return len(a.Env.Active) }
