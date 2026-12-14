// Package environment implements named multi-adapter environments (E2): a
// named combination of several network adapters (by GUID), each with its own
// role and complete preset — address, DNS, interface metric — plus optional
// split routes and the system proxy. Every item is applied, kept, or set back
// to the value captured before the environment first changed it (恢复原值).
//
// The package is split in model (what an environment is and how it is
// validated), store (atomic, checksummed persistence of environments.json),
// plan (the combined difference preview frozen against the live system) and
// execute (guarded execution, compensation and exit restoration). All
// system boundaries are injected, so tests reach nothing real.
package environment

import (
	"fmt"
	"strings"
	"time"

	"netshift/internal/model"
	"netshift/internal/sysnet"
)

// Version is the layout version of environments.json; a file of another
// version is not read and never written over.
const Version = 1

// FileName is the environment file next to the app's other data files.
const FileName = "environments.json"

// DefaultSnapshotKeep is how many combined snapshots environments.json keeps.
const DefaultSnapshotKeep = 20

// Action is what an environment does with one item.
type Action string

const (
	ActionKeep    Action = "keep"    // 保持：不改动，也不在退出时恢复
	ActionApply   Action = "apply"   // 应用：设成环境里的值，退出环境时恢复原值
	ActionRestore Action = "restore" // 恢复原值：设回首次应用前捕获的原值
)

// Effective resolves the zero value to 保持, so a hand-written file that
// omits a field never applies anything by accident.
func (a Action) Effective() Action {
	if a == "" {
		return ActionKeep
	}
	return a
}

// Valid reports whether a is one of the three recorded actions.
func (a Action) Valid() bool {
	switch a.Effective() {
	case ActionKeep, ActionApply, ActionRestore:
		return true
	}
	return false
}

// String names the action the way the window shows it.
func (a Action) String() string {
	switch a.Effective() {
	case ActionApply:
		return "应用"
	case ActionRestore:
		return "恢复原值"
	default:
		return "保持"
	}
}

// The value modes an item applies.
const (
	ModeDHCP   = "dhcp"
	ModeStatic = "static"
	ModeAuto   = "auto"
	ModeManual = "manual"
)

// The roles a network adapter can take in an environment. Any other text is
// kept as the user typed it.
const (
	RoleBusiness = "业务网卡"
	RoleInternet = "互联网出口"
	RoleStandby  = "备用"
)

// Roles lists the preset role names, business adapter first.
func Roles() []string { return []string{RoleBusiness, RoleInternet, RoleStandby} }

// AddressSpec is the addressing (with its gateways) an environment sets.
type AddressSpec struct {
	Action   Action          `json:"action"`
	Mode     string          `json:"mode,omitempty"` // dhcp | static
	IPv4     []string        `json:"ipv4,omitempty"`
	Masks    []string        `json:"masks,omitempty"`
	Gateways []model.Gateway `json:"gateways,omitempty"`
}

// DNSSpec is the DNS configuration: automatic, or the servers by hand.
type DNSSpec struct {
	Action  Action   `json:"action"`
	Mode    string   `json:"mode,omitempty"` // auto | manual
	Servers []string `json:"servers,omitempty"`
}

// MetricSpec is the interface metric: automatic, or a fixed number.
type MetricSpec struct {
	Action Action `json:"action"`
	Mode   string `json:"mode,omitempty"` // auto | manual
	Value  int    `json:"value,omitempty"`
}

// AdapterEntry is one GUID in the environment: its role and its complete
// preset.
type AdapterEntry struct {
	GUID    string      `json:"guid"`
	Name    string      `json:"name,omitempty"` // last known connection name, a hint only
	Role    string      `json:"role,omitempty"`
	Address AddressSpec `json:"address"`
	DNS     DNSSpec     `json:"dns"`
	Metric  MetricSpec  `json:"metric"`
}

// RouteTarget is one destination network of the environment's split routes.
type RouteTarget struct {
	Net    string `json:"net"`
	Mask   string `json:"mask"`
	Direct bool   `json:"direct,omitempty"`
}

// RouteSpec is the optional split routing an environment applies through one
// of its adapters (routing.Plan).
type RouteSpec struct {
	Action        Action        `json:"action"`
	AdapterGUID   string        `json:"adapter_guid,omitempty"`
	Targets       []RouteTarget `json:"targets,omitempty"`
	Gateway       string        `json:"gateway,omitempty"`
	Persist       bool          `json:"persist,omitempty"`
	DeleteDefault bool          `json:"delete_default,omitempty"`
}

// ProxySpec is the optional system proxy an environment applies. Scope
// defaults to the current user WinINet store for old saved files; PAC is
// configuration text only and is validated by the same rules as the proxy
// page (no credentials, no download/execution).
type ProxySpec struct {
	Action   Action            `json:"action"`
	Enabled  bool              `json:"enabled,omitempty"`
	Server   string            `json:"server,omitempty"`
	Override string            `json:"override,omitempty"`
	PAC      string            `json:"pac,omitempty"`
	Scope    sysnet.ProxyScope `json:"scope,omitempty"`
}

// ProxyConfig is the proxy state shared with sysnet: flat fields are the
// user WinINet endpoint (the historical saved format), WinHTTP holds the
// machine-wide endpoint in a full snapshot, Scope says which stores apply or
// restore, and Account ties a snapshot to the operation account.
type ProxyConfig = sysnet.ProxyConfig

// Environment is one named multi-adapter environment.
type Environment struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Note      string         `json:"note,omitempty"`
	Color     string         `json:"color,omitempty"`
	Pinned    bool           `json:"pinned,omitempty"`
	Favorite  bool           `json:"favorite,omitempty"`
	Adapters  []AdapterEntry `json:"adapters,omitempty"`
	Routes    *RouteSpec     `json:"routes,omitempty"`
	Proxy     *ProxySpec     `json:"proxy,omitempty"`
	CreatedAt time.Time      `json:"created_at,omitempty"`
	UpdatedAt time.Time      `json:"updated_at,omitempty"`
	UsedAt    time.Time      `json:"used_at,omitempty"`
	UseCount  int            `json:"use_count,omitempty"`
}

// Clone returns a deep copy: the editor works on the copy and commits it
// only once the file is written.
func (e *Environment) Clone() *Environment {
	if e == nil {
		return nil
	}
	c := *e
	c.Adapters = make([]AdapterEntry, 0, len(e.Adapters))
	for _, a := range e.Adapters {
		n := a
		n.Address.IPv4 = append([]string(nil), a.Address.IPv4...)
		n.Address.Masks = append([]string(nil), a.Address.Masks...)
		n.Address.Gateways = append([]model.Gateway(nil), a.Address.Gateways...)
		n.DNS.Servers = append([]string(nil), a.DNS.Servers...)
		c.Adapters = append(c.Adapters, n)
	}
	if e.Routes != nil {
		r := *e.Routes
		r.Targets = append([]RouteTarget(nil), e.Routes.Targets...)
		c.Routes = &r
	}
	if e.Proxy != nil {
		p := *e.Proxy
		c.Proxy = &p
	}
	return &c
}

// Adapter returns the entry for guid (case-insensitive), or nil.
func (e *Environment) Adapter(guid string) *AdapterEntry {
	key := strings.ToUpper(strings.TrimSpace(guid))
	if key == "" {
		return nil
	}
	for i := range e.Adapters {
		if strings.ToUpper(strings.TrimSpace(e.Adapters[i].GUID)) == key {
			return &e.Adapters[i]
		}
	}
	return nil
}

// HasItem reports whether the environment asks to change anything: any
// applied or restored adapter field, routes, or the proxy.
func (e *Environment) HasItem() bool {
	for _, a := range e.Adapters {
		if a.Address.Action.Effective() != ActionKeep || a.DNS.Action.Effective() != ActionKeep || a.Metric.Action.Effective() != ActionKeep {
			return true
		}
	}
	if e.Routes != nil && e.Routes.Action.Effective() != ActionKeep {
		return true
	}
	if e.Proxy != nil && e.Proxy.Action.Effective() != ActionKeep {
		return true
	}
	return false
}

// Summary is the one line the list shows under the name.
func (e *Environment) Summary() string {
	parts := []string{fmt.Sprintf("%d 张网卡", len(e.Adapters))}
	if e.Routes != nil && e.Routes.Action.Effective() != ActionKeep {
		parts = append(parts, fmt.Sprintf("分流 %d 条", len(e.Routes.Targets)))
	}
	if e.Proxy != nil && e.Proxy.Action.Effective() != ActionKeep {
		parts = append(parts, "系统代理")
	}
	return strings.Join(parts, " · ")
}

// Validate checks the whole environment before it is saved or executed; it
// reports the first problem, naming the adapter.
func (e *Environment) Validate() error {
	if e == nil {
		return fmt.Errorf("环境为空")
	}
	e.Name = strings.TrimSpace(e.Name)
	if e.Name == "" {
		return fmt.Errorf("环境名称不能为空")
	}
	if strings.ContainsAny(e.Name, "\r\n\t") {
		return fmt.Errorf("环境名称不能包含换行或制表符")
	}
	if len(e.Adapters) == 0 && (e.Routes == nil || e.Routes.Action.Effective() == ActionKeep) && (e.Proxy == nil || e.Proxy.Action.Effective() == ActionKeep) {
		return fmt.Errorf("环境「%s」没有任何网卡或可选项", e.Name)
	}
	seen := map[string]bool{}
	for i := range e.Adapters {
		a := &e.Adapters[i]
		a.GUID = strings.TrimSpace(a.GUID)
		a.Role = strings.TrimSpace(a.Role)
		if a.GUID == "" {
			return fmt.Errorf("第 %d 项网卡缺少 GUID：环境只能按网卡 GUID 组合，不能按连接名称应用", i+1)
		}
		key := strings.ToUpper(a.GUID)
		if seen[key] {
			return fmt.Errorf("网卡 %s 在环境中重复出现", a.GUID)
		}
		seen[key] = true
		label := a.Label()
		if err := a.Address.Validate(); err != nil {
			return fmt.Errorf("%s 的地址：%w", label, err)
		}
		if err := a.DNS.Validate(); err != nil {
			return fmt.Errorf("%s 的 DNS：%w", label, err)
		}
		if err := a.Metric.Validate(); err != nil {
			return fmt.Errorf("%s 的跃点：%w", label, err)
		}
	}
	if e.Routes != nil {
		if !e.Routes.Action.Valid() {
			return fmt.Errorf("分流路由的动作无效：%q", e.Routes.Action)
		}
		if e.Routes.Action.Effective() != ActionKeep {
			if err := e.Routes.Validate(); err != nil {
				return err
			}
			if strings.TrimSpace(e.Routes.AdapterGUID) == "" {
				return fmt.Errorf("分流路由需要指定经过的网卡 GUID")
			}
			if e.Adapter(e.Routes.AdapterGUID) == nil {
				return fmt.Errorf("分流路由的网卡 %s 不在本环境中", e.Routes.AdapterGUID)
			}
		}
	}
	if e.Proxy != nil {
		if !e.Proxy.Action.Valid() {
			return fmt.Errorf("系统代理的动作无效：%q", e.Proxy.Action)
		}
		scope := sysnet.NormalizeProxyScope(e.Proxy.Scope)
		if !scope.Valid() {
			return fmt.Errorf("系统代理的作用范围无效：%q", string(e.Proxy.Scope))
		}
		if e.Proxy.Action.Effective() == ActionApply {
			if err := sysnet.ValidateProxyConfig(ProxyConfig{
				Enabled: e.Proxy.Enabled, Server: e.Proxy.Server, Override: e.Proxy.Override,
				PAC: e.Proxy.PAC, Scope: scope,
			}); err != nil {
				return fmt.Errorf("系统代理：%w", err)
			}
		}
	}
	return nil
}

// Label names the entry in reports: role and name when known, else the GUID.
func (a *AdapterEntry) Label() string {
	name := strings.TrimSpace(a.Name)
	role := strings.TrimSpace(a.Role)
	switch {
	case name != "" && role != "":
		return name + "（" + role + "）"
	case name != "":
		return name
	case role != "":
		return role + " " + a.GUID
	default:
		return a.GUID
	}
}

// Validate checks an address spec that is applied.
func (s *AddressSpec) Validate() error {
	if !s.Action.Valid() {
		return fmt.Errorf("动作无效：%q", s.Action)
	}
	if s.Action.Effective() != ActionApply {
		return nil
	}
	switch s.Mode {
	case ModeDHCP:
		if len(s.IPv4) > 0 || len(s.Masks) > 0 || len(s.Gateways) > 0 {
			return fmt.Errorf("自动获取不应携带地址或网关")
		}
	case ModeStatic:
		if len(s.IPv4) == 0 {
			return fmt.Errorf("静态地址至少需要一个 IP")
		}
		if len(s.IPv4) != len(s.Masks) {
			return fmt.Errorf("地址与掩码数量不一致：%d 个地址，%d 个掩码", len(s.IPv4), len(s.Masks))
		}
		for i, ip := range s.IPv4 {
			if err := model.ValidateIPv4(strings.TrimSpace(ip)); err != nil {
				return err
			}
			if err := model.ValidateMask(strings.TrimSpace(s.Masks[i])); err != nil {
				return err
			}
		}
		for i, g := range s.Gateways {
			if err := model.ValidateIPv4(strings.TrimSpace(g.Addr)); err != nil {
				return fmt.Errorf("第 %d 个网关：%w", i+1, err)
			}
			if g.Metric < 0 || g.Metric > 9999 {
				return fmt.Errorf("第 %d 个网关跃点数应在 0..9999 之间", i+1)
			}
		}
	default:
		return fmt.Errorf("地址模式应为 dhcp 或 static：%q", s.Mode)
	}
	return nil
}

// Validate checks a DNS spec that is applied.
func (s *DNSSpec) Validate() error {
	if !s.Action.Valid() {
		return fmt.Errorf("动作无效：%q", s.Action)
	}
	if s.Action.Effective() != ActionApply {
		return nil
	}
	switch s.Mode {
	case ModeAuto:
		if len(s.Servers) > 0 {
			return fmt.Errorf("自动获取 DNS 不应携带服务器列表")
		}
	case ModeManual:
		for i, sv := range s.Servers {
			if err := model.ValidateIPv4(strings.TrimSpace(sv)); err != nil {
				return fmt.Errorf("第 %d 个 DNS 服务器：%w", i+1, err)
			}
		}
	default:
		return fmt.Errorf("DNS 模式应为 auto 或 manual：%q", s.Mode)
	}
	return nil
}

// Validate checks a metric spec that is applied.
func (s *MetricSpec) Validate() error {
	if !s.Action.Valid() {
		return fmt.Errorf("动作无效：%q", s.Action)
	}
	if s.Action.Effective() != ActionApply {
		return nil
	}
	switch s.Mode {
	case ModeAuto:
		if s.Value != 0 {
			return fmt.Errorf("自动跃点不应携带数值")
		}
	case ModeManual:
		if s.Value < 1 || s.Value > 9999 {
			return fmt.Errorf("接口跃点数应在 1..9999 之间：%d", s.Value)
		}
	default:
		return fmt.Errorf("跃点模式应为 auto 或 manual：%q", s.Mode)
	}
	return nil
}

// Validate checks a split-routing spec that is applied.
func (s *RouteSpec) Validate() error {
	if len(s.Targets) == 0 {
		return fmt.Errorf("分流路由至少需要一个目标网段")
	}
	needGateway := false
	for _, t := range s.Targets {
		if err := model.ValidateIPv4(strings.TrimSpace(t.Net)); err != nil {
			return fmt.Errorf("分流目标网段 %q：%w", t.Net, err)
		}
		if err := model.ValidateMask(strings.TrimSpace(t.Mask)); err != nil {
			return fmt.Errorf("分流目标 %q：%w", t.Net, err)
		}
		if !t.Direct {
			needGateway = true
		}
	}
	gw := strings.TrimSpace(s.Gateway)
	if gw != "" {
		if err := model.ValidateIPv4(gw); err != nil {
			return fmt.Errorf("分流下一跳网关：%w", err)
		}
	}
	if needGateway && gw == "" {
		return fmt.Errorf("分流路由需要下一跳网关")
	}
	if s.DeleteDefault && gw == "" {
		return fmt.Errorf("删除默认路由需要指定下一跳网关")
	}
	return nil
}
