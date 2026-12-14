package environment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"netshift/internal/configsvc"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
	"netshift/internal/sysnet"
)

// ItemState is what the combined difference preview says about one item.
type ItemState string

const (
	ItemChange  ItemState = "change"  // 会改变
	ItemMatch   ItemState = "match"   // 已符合
	ItemKeep    ItemState = "keep"    // 保持，不改动
	ItemBlocked ItemState = "blocked" // 不能执行，原因在 Detail
)

// Item is one line of the combined difference preview: one adapter field,
// the split routes, or the system proxy.
type Item struct {
	Label  string    `json:"label"`  // 目标：网卡名（角色）或 分流路由 / 系统代理
	Field  string    `json:"field"`  // 地址 / DNS / 跃点 / 分流路由 / 用户代理
	Action string    `json:"action"` // 应用 / 保持 / 恢复原值
	State  ItemState `json:"state"`
	Have   string    `json:"have,omitempty"`
	Want   string    `json:"want,omitempty"`
	Detail string    `json:"detail,omitempty"`
}

// Field name constants of the preview.
const (
	FieldAddress = "地址"
	FieldDNS     = "DNS"
	FieldMetric  = "跃点"
	FieldRoutes  = "分流路由"
	FieldProxy   = "用户代理"
)

// AdapterOp is one adapter's frozen operation: the fields in scope and the
// values they are set to.
type AdapterOp struct {
	GUID        string
	Name        string
	Role        string
	Identity    configsvc.Identity
	Live        netcfg.Adapter
	Scope       model.Scope       // the fields this operation writes
	Applied     model.ConfigState // what the fields in Scope are set to
	Before      model.ConfigState // the live values before the apply
	FieldAction map[string]Action // 地址 / DNS / 跃点 → the entry's action
	NothingToDo bool
}

// RouteOpKind is which routing operation the environment asks for.
type RouteOpKind string

const (
	RouteApply RouteOpKind = "apply" // 应用分流路由
	RouteUndo  RouteOpKind = "undo"  // 恢复原值：撤销本环境此前添加的分流路由
)

// RouteOp is the frozen routing operation.
type RouteOp struct {
	Kind        RouteOpKind
	Spec        RouteSpec
	AdapterGUID string
	Plan        routing.Plan
	Assessment  routing.Assessment
	Stamp       string
	Undo        *routing.UndoRecord // RouteUndo only
}

// ProxyOp is the frozen system proxy operation.
type ProxyOp struct {
	Kind   Action // ActionApply or ActionRestore
	Target ProxyConfig
	Before ProxyConfig
}

// Plan is the combined difference preview frozen against a live read: what
// the user confirms, and what the execution compares the system against
// before writing anything.
type Plan struct {
	EnvironmentID   string
	EnvironmentName string
	At              time.Time
	Items           []Item
	Adapters        []*AdapterOp
	Routes          *RouteOp
	Proxy           *ProxyOp
	Fingerprint     string
	Blockers        []string
	Changes         int
	NoChange        bool
}

// Live is the system as one read saw it.
type Live struct {
	Adapters []netcfg.Adapter
	Proxy    ProxyConfig
	ProxyOK  bool
	ProxyErr string
	Table    []routing.RouteEntry
	TableOK  bool
	TableErr string
}

// ReadLive reads every boundary the environment touches. Only the adapter
// list is fatal: an unreadable proxy or routing table blocks the items that
// need them, never the whole preview.
func (ex Executor) ReadLive() (Live, error) {
	ads, err := ex.ReadAdapters()
	if err != nil {
		return Live{}, err
	}
	live := Live{Adapters: ads}
	if ex.ReadProxy != nil {
		if p, err := ex.ReadProxy(); err != nil {
			live.ProxyErr = err.Error()
		} else {
			live.Proxy, live.ProxyOK = p, true
		}
	}
	readTable := ex.ReadTable
	if readTable == nil {
		readTable = ex.Routes.ReadTable
	}
	if readTable != nil {
		text, err := readTable()
		if err != nil {
			live.TableErr = err.Error()
		} else {
			live.Table, live.TableOK = routing.ParseTable(text), true
		}
	} else {
		live.TableOK = true
	}
	return live, nil
}

// Preview reads the live system and builds the combined difference preview.
func (ex Executor) Preview(env *Environment, active *ExitRecord) (*Plan, error) {
	live, err := ex.ReadLive()
	if err != nil {
		return nil, err
	}
	return Build(env, live, active, ex.now()), nil
}

func (ex Executor) now() time.Time {
	if ex.Now != nil {
		return ex.Now()
	}
	return time.Now()
}

// Build freezes env against the live system given. It never reads anything.
func Build(env *Environment, live Live, active *ExitRecord, now time.Time) *Plan {
	p := &Plan{EnvironmentID: env.ID, EnvironmentName: env.Name, At: now}
	projected := make([]netcfg.Adapter, 0, len(live.Adapters))
	for _, ad := range live.Adapters {
		projected = append(projected, cloneAdapter(ad))
	}
	byGUID := map[string]netcfg.Adapter{}
	for _, ad := range live.Adapters {
		byGUID[guidKey(ad.GUID)] = ad
	}
	for i := range env.Adapters {
		entry := env.Adapters[i]
		label := entry.Label()
		ad, found := byGUID[guidKey(entry.GUID)]
		if !found {
			reason := fmt.Sprintf("网卡 GUID %s 不在当前系统中，未执行任何写入", entry.GUID)
			for _, f := range []string{FieldAddress, FieldDNS, FieldMetric} {
				if entryFieldAction(entry, f) != ActionKeep {
					p.Items = append(p.Items, Item{Label: label, Field: f, Action: entryFieldAction(entry, f).String(), State: ItemBlocked, Detail: reason})
				}
			}
			p.Blockers = append(p.Blockers, label+"："+reason)
			continue
		}
		op, items, blockers := buildAdapterOp(entry, ad, active, label)
		p.Items = append(p.Items, items...)
		p.Blockers = append(p.Blockers, blockers...)
		if op != nil && op.Scope != 0 {
			p.Adapters = append(p.Adapters, op)
			projectAdapter(&projected, op)
		}
	}
	// Routes are assessed against the adapters as the approved changes will
	// leave them: adding a route depends on the addresses that will be set.
	if env.Routes != nil && env.Routes.Action.Effective() != ActionKeep {
		rop, item, blocker := buildRouteOp(env, *env.Routes, live, projected, active)
		if item != nil {
			p.Items = append(p.Items, *item)
		}
		if blocker != "" {
			p.Blockers = append(p.Blockers, blocker)
		}
		if rop != nil {
			p.Routes = rop
		}
	}
	if env.Proxy != nil && env.Proxy.Action.Effective() != ActionKeep {
		pop, item, blocker := buildProxyOp(*env.Proxy, live, active)
		if item != nil {
			p.Items = append(p.Items, *item)
		}
		if blocker != "" {
			p.Blockers = append(p.Blockers, blocker)
		}
		if pop != nil {
			p.Proxy = pop
		}
	}
	for _, it := range p.Items {
		if it.State == ItemChange {
			p.Changes++
		}
	}
	p.NoChange = p.Changes == 0 && len(p.Blockers) == 0
	p.Fingerprint = p.fingerprint(live, projected)
	return p
}

// entryFieldAction returns the entry's action for one field.
func entryFieldAction(entry AdapterEntry, field string) Action {
	switch field {
	case FieldAddress:
		return entry.Address.Action.Effective()
	case FieldDNS:
		return entry.DNS.Action.Effective()
	case FieldMetric:
		return entry.Metric.Action.Effective()
	}
	return ActionKeep
}

// buildAdapterOp computes one adapter's frozen operation and the preview
// items of its fields.
func buildAdapterOp(entry AdapterEntry, ad netcfg.Adapter, active *ExitRecord, label string) (*AdapterOp, []Item, []string) {
	op := &AdapterOp{GUID: entry.GUID, Name: ad.Name, Role: entry.Role, Identity: configsvc.IdentityOf(ad),
		Live: cloneAdapter(ad), Before: StateOf(ad), FieldAction: map[string]Action{}}
	var items []Item
	var blockers []string
	orig := active.Adapter(entry.GUID)

	// Address.
	addrAction := entry.Address.Action.Effective()
	op.FieldAction[FieldAddress] = addrAction
	switch addrAction {
	case ActionKeep:
		items = append(items, Item{Label: label, Field: FieldAddress, Action: addrAction.String(), State: ItemKeep, Have: addressText(op.Before)})
	case ActionApply, ActionRestore:
		want := model.ConfigState{}
		scope := model.ScopeMode
		origin := "环境值"
		var bad string
		if addrAction == ActionApply {
			if entry.Address.Mode == ModeDHCP {
				want.DHCP = true
			} else {
				want.DHCP = false
				want.IPv4 = append([]string(nil), entry.Address.IPv4...)
				want.Masks = append([]string(nil), entry.Address.Masks...)
				want.Gateways = append([]model.Gateway(nil), entry.Address.Gateways...)
				scope |= model.ScopeAddresses | model.ScopeGateways
			}
		} else {
			if orig == nil || orig.Scope&model.ScopeMode == 0 {
				items = append(items, Item{Label: label, Field: FieldAddress, Action: addrAction.String(), State: ItemKeep, Have: addressText(op.Before), Detail: "尚未记录原值，保持当前值"})
				op.FieldAction[FieldAddress] = ActionKeep
				break
			}
			origin = "原值"
			want.DHCP = orig.Before.DHCP
			if !want.DHCP {
				if len(orig.Before.IPv4) == 0 || len(orig.Before.IPv4) != len(orig.Before.Masks) {
					bad = "原来的静态地址缺失或不完整，无法恢复"
				}
				want.IPv4 = append([]string(nil), orig.Before.IPv4...)
				want.Masks = append([]string(nil), orig.Before.Masks...)
				want.Gateways = append([]model.Gateway(nil), orig.Before.Gateways...)
				scope |= model.ScopeAddresses | model.ScopeGateways
			}
		}
		if bad != "" {
			items = append(items, Item{Label: label, Field: FieldAddress, Action: addrAction.String(), State: ItemBlocked, Detail: bad})
			blockers = append(blockers, label+" 的地址："+bad)
			break
		}
		op.Scope |= scope
		applyFields(&op.Applied, want, scope)
		// Compare this field alone to report its line.
		target := targetOf(ad.Name, want, scope)
		diff := configsvc.Compare(target, ad).Differences()
		switch {
		case diff == "":
			items = append(items, Item{Label: label, Field: FieldAddress, Action: addrAction.String(), State: ItemMatch, Have: addressText(op.Before), Want: addressText(want), Detail: origin})
		default:
			items = append(items, Item{Label: label, Field: FieldAddress, Action: addrAction.String(), State: ItemChange, Have: addressText(op.Before), Want: addressText(want), Detail: origin + "；" + diff})
		}
	}

	// DNS.
	dnsAction := entry.DNS.Action.Effective()
	op.FieldAction[FieldDNS] = dnsAction
	switch dnsAction {
	case ActionKeep:
		items = append(items, Item{Label: label, Field: FieldDNS, Action: dnsAction.String(), State: ItemKeep, Have: dnsText(op.Before)})
	case ActionApply, ActionRestore:
		want := model.ConfigState{}
		origin := "环境值"
		var bad string
		if dnsAction == ActionApply {
			if entry.DNS.Mode == ModeAuto {
				want.DNSSource = model.DNSSourceAuto
			} else {
				want.DNSSource = model.DNSSourceManual
				want.DNS = append([]string(nil), entry.DNS.Servers...)
			}
		} else {
			if orig == nil || orig.Scope&model.ScopeDNS == 0 || (orig.Before.DNSSource != model.DNSSourceAuto && orig.Before.DNSSource != model.DNSSourceManual) {
				items = append(items, Item{Label: label, Field: FieldDNS, Action: dnsAction.String(), State: ItemKeep, Have: dnsText(op.Before), Detail: "尚未记录原值，保持当前值"})
				op.FieldAction[FieldDNS] = ActionKeep
				break
			}
			origin = "原值"
			want.DNSSource = orig.Before.DNSSource
			want.DNS = append([]string(nil), orig.Before.DNS...)
		}
		if bad != "" {
			items = append(items, Item{Label: label, Field: FieldDNS, Action: dnsAction.String(), State: ItemBlocked, Detail: bad})
			blockers = append(blockers, label+" 的 DNS："+bad)
			break
		}
		op.Scope |= model.ScopeDNS
		applyFields(&op.Applied, want, model.ScopeDNS)
		target := targetOf(ad.Name, want, model.ScopeDNS)
		diff := configsvc.Compare(target, ad).Differences()
		have := dnsText(op.Before)
		if !ad.DNSMode.Known() {
			have += "（来源未读取）"
			if dnsAction == ActionApply {
				items = append(items, Item{Label: label, Field: FieldDNS, Action: dnsAction.String(), State: ItemChange, Have: have, Want: dnsText(want), Detail: origin + "；当前 DNS 来源未读取，结果将标为未验证"})
				break
			}
		}
		if diff == "" {
			items = append(items, Item{Label: label, Field: FieldDNS, Action: dnsAction.String(), State: ItemMatch, Have: have, Want: dnsText(want), Detail: origin})
		} else {
			items = append(items, Item{Label: label, Field: FieldDNS, Action: dnsAction.String(), State: ItemChange, Have: have, Want: dnsText(want), Detail: origin + "；" + diff})
		}
	}

	// Metric.
	metricAction := entry.Metric.Action.Effective()
	op.FieldAction[FieldMetric] = metricAction
	switch metricAction {
	case ActionKeep:
		items = append(items, Item{Label: label, Field: FieldMetric, Action: metricAction.String(), State: ItemKeep, Have: metricText(op.Before)})
	case ActionApply, ActionRestore:
		want := model.ConfigState{}
		origin := "环境值"
		var bad string
		if metricAction == ActionApply {
			if entry.Metric.Mode == ModeAuto {
				want.Metric = model.MetricRecord{Mode: model.MetricModeAuto}
			} else {
				want.Metric = model.MetricRecord{Mode: model.MetricModeManual, Value: entry.Metric.Value}
			}
		} else {
			if orig == nil || orig.Scope&model.ScopeMetric == 0 || (orig.Before.Metric.Mode != model.MetricModeAuto && orig.Before.Metric.Mode != model.MetricModeManual) {
				items = append(items, Item{Label: label, Field: FieldMetric, Action: metricAction.String(), State: ItemKeep, Have: metricText(op.Before), Detail: "尚未记录原值，保持当前值"})
				op.FieldAction[FieldMetric] = ActionKeep
				break
			}
			origin = "原值"
			want.Metric = orig.Before.Metric
		}
		if bad != "" {
			items = append(items, Item{Label: label, Field: FieldMetric, Action: metricAction.String(), State: ItemBlocked, Detail: bad})
			blockers = append(blockers, label+" 的跃点："+bad)
			break
		}
		op.Scope |= model.ScopeMetric
		applyFields(&op.Applied, want, model.ScopeMetric)
		target := targetOf(ad.Name, want, model.ScopeMetric)
		diff := configsvc.Compare(target, ad).Differences()
		have := metricText(op.Before)
		if !ad.InterfaceMetric.Read || ad.InterfaceMetric.Automatic == netcfg.Unknown {
			have += "（当前跃点来源未读取）"
			if metricAction == ActionApply {
				items = append(items, Item{Label: label, Field: FieldMetric, Action: metricAction.String(), State: ItemChange, Have: have, Want: metricText(want), Detail: origin + "；当前跃点来源未读取，结果将标为未验证"})
				break
			}
		}
		if diff == "" {
			items = append(items, Item{Label: label, Field: FieldMetric, Action: metricAction.String(), State: ItemMatch, Have: have, Want: metricText(want), Detail: origin})
		} else {
			items = append(items, Item{Label: label, Field: FieldMetric, Action: metricAction.String(), State: ItemChange, Have: have, Want: metricText(want), Detail: origin + "；" + diff})
		}
	}

	if op.Scope == 0 {
		return nil, items, blockers
	}
	target := targetOf(ad.Name, op.Applied, op.Scope)
	req := requestOf(target)
	if err := validateConfigPlan(ad.Name, target, req); err != nil {
		blockers = append(blockers, label+"："+err.Error())
		items = append(items, Item{Label: label, Field: "配置", Action: "应用", State: ItemBlocked, Detail: err.Error()})
		return nil, items, blockers
	}
	diff := configsvc.Compare(target, ad)
	op.NothingToDo = !diff.HasChanges()
	return op, items, blockers
}

// validateConfigPlan runs the same validation the execution will: the plan
// must be accepted by configsvc before anything can run.
func validateConfigPlan(name string, target configsvc.Target, req netcfg.Request) error {
	plan := configsvc.NewPlan(configsvc.Intent{Source: "环境", Adapter: adapterOfTarget(name, target), Target: target, Request: req, Write: configsvc.WriteFull}, netcfg.Adapter{Name: name})
	return plan.Validate()
}

// adapterOfTarget is the identity placeholder a validation plan needs: the
// live adapter is not consulted by Validate beyond the name.
func adapterOfTarget(name string, target configsvc.Target) netcfg.Adapter {
	return netcfg.Adapter{Name: name}
}

// buildRouteOp freezes the routing operation and its preview item.
func buildRouteOp(env *Environment, spec RouteSpec, live Live, projected []netcfg.Adapter, active *ExitRecord) (*RouteOp, *Item, string) {
	action := spec.Action.Effective()
	label := "分流路由"
	if action == ActionRestore {
		if active == nil || active.Routes.Unset() {
			return nil, &Item{Label: label, Field: FieldRoutes, Action: action.String(), State: ItemKeep, Detail: "尚未记录原值，保持当前值"}, ""
		}
		rec := active.Routes.UndoRecord(time.Time{})
		var names []string
		for _, e := range rec.Added {
			names = append(names, strings.TrimSpace(e.Dest)+"/"+strings.TrimSpace(e.Mask))
		}
		txt := "撤销本环境添加的路由"
		if len(names) > 0 {
			txt += "：" + strings.Join(names, "、")
		}
		if rec.RemovedDefault != nil {
			txt += "；恢复经 " + rec.RemovedDefault.Gateway + " 的默认路由"
		}
		return &RouteOp{Kind: RouteUndo, Spec: spec, AdapterGUID: active.Routes.AdapterGUID, Undo: rec},
			&Item{Label: label, Field: FieldRoutes, Action: action.String(), State: ItemChange, Have: "已添加的分流路由", Want: txt, Detail: "原值"}, ""
	}
	if !live.TableOK {
		reason := "读取路由表失败：" + live.TableErr
		return nil, &Item{Label: label, Field: FieldRoutes, Action: action.String(), State: ItemBlocked, Detail: reason}, label + "：" + reason
	}
	guid := guidKey(spec.AdapterGUID)
	ad, found := findByGUID(projected, guid)
	if !found {
		reason := fmt.Sprintf("分流路由指定的网卡 GUID %s 不在当前系统中", spec.AdapterGUID)
		return nil, &Item{Label: label, Field: FieldRoutes, Action: action.String(), State: ItemBlocked, Detail: reason}, label + "：" + reason
	}
	targets := make([]routing.Target, 0, len(spec.Targets))
	for _, t := range spec.Targets {
		targets = append(targets, routing.Target{Net: strings.TrimSpace(t.Net), Mask: strings.TrimSpace(t.Mask), Direct: t.Direct})
	}
	gw := strings.TrimSpace(spec.Gateway)
	rp := routing.Plan{Adapter: ad.Name, IfIndex: ad.Index, InterfaceIP: routing.InterfaceIP(gw, ad.IPv4, ad.Masks),
		Identity: routeIdentityOf(ad), Targets: targets, Gateway: gw, KeepDefault: !spec.DeleteDefault, Persist: spec.Persist}
	if err := rp.Validate(); err != nil {
		return nil, &Item{Label: label, Field: FieldRoutes, Action: action.String(), State: ItemBlocked, Detail: err.Error()}, label + "：" + err.Error()
	}
	as := routing.Assess(rp, live.Table, localOf(projected))
	if blk := as.Blocking(); blk != nil {
		return nil, &Item{Label: label, Field: FieldRoutes, Action: action.String(), State: ItemBlocked, Detail: blk.Error()}, label + "：" + blk.Error()
	}
	op := &RouteOp{Kind: RouteApply, Spec: spec, AdapterGUID: ad.GUID, Plan: rp, Assessment: as, Stamp: as.Fingerprint()}
	if as.ChangeCount() == 0 {
		return op, &Item{Label: label, Field: FieldRoutes, Action: action.String(), State: ItemMatch, Have: routeTableSummary(live.Table), Want: routesText(spec), Detail: "已符合计划"}, ""
	}
	return op, &Item{Label: label, Field: FieldRoutes, Action: action.String(), State: ItemChange, Have: routeTableSummary(live.Table), Want: routesText(spec),
		Detail: fmt.Sprintf("将执行 %d 条命令：%s", len(as.Commands()), strings.Join(as.Commands(), "；"))}, ""
}

// buildProxyOp freezes the system proxy operation and its preview item. It
// reuses sysnet's validation, scope, credential/PAC rules and account guard
// so the environment and the proxy page share one path.
func buildProxyOp(spec ProxySpec, live Live, active *ExitRecord) (*ProxyOp, *Item, string) {
	action := spec.Action.Effective()
	label := "系统代理"
	blocked := func(reason string) (*ProxyOp, *Item, string) {
		return nil, &Item{Label: label, Field: FieldProxy, Action: action.String(), State: ItemBlocked, Detail: reason}, label + "：" + reason
	}
	if !live.ProxyOK {
		return blocked("读取系统代理失败：" + live.ProxyErr)
	}
	have := live.Proxy.Text()
	scope := sysnet.NormalizeProxyScope(spec.Scope)
	if action == ActionRestore {
		if active == nil || active.Proxy == nil {
			return nil, &Item{Label: label, Field: FieldProxy, Action: action.String(), State: ItemKeep, Have: have, Detail: "尚未记录原值，保持当前值"}, ""
		}
		want := sysnet.NormalizeConfig(active.Proxy.Before)
		want.Scope = sysnet.NormalizeProxyScope(want.Scope)
		want.Account = nil
		if !want.Scope.Valid() {
			return blocked("原值快照的作用范围无效：" + string(want.Scope))
		}
		if err := sysnet.ValidateProxyConfig(want); err != nil {
			return blocked("原值快照无效：" + err.Error())
		}
		if live.Proxy.Account != nil {
			if err := live.Proxy.Account.CheckWrite(want.Scope); err != nil {
				return blocked("操作账户检查未通过：" + err.Error())
			}
			if active.Proxy.Before.Account != nil && !live.Proxy.Account.SameAccount(*active.Proxy.Before.Account) {
				return blocked("原值快照属于账户「" + active.Proxy.Before.Account.Display() + "」，当前操作账户「" + live.Proxy.Account.Display() + "」不一致，拒绝跨账户恢复")
			}
		}
		before := sysnet.NormalizeConfig(live.Proxy)
		before.Scope = want.Scope
		op := &ProxyOp{Kind: ActionRestore, Target: want, Before: before}
		detail := "原值"
		if live.Proxy.Account != nil {
			detail += "；操作账户 " + live.Proxy.Account.Display()
		}
		if sysnet.MatchesTarget(live.Proxy, want) {
			return op, &Item{Label: label, Field: FieldProxy, Action: action.String(), State: ItemMatch, Have: have, Want: want.Text(), Detail: detail}, ""
		}
		return op, &Item{Label: label, Field: FieldProxy, Action: action.String(), State: ItemChange, Have: have, Want: want.Text(), Detail: detail}, ""
	}
	if !scope.Valid() {
		return blocked("代理作用范围无效：" + string(spec.Scope))
	}
	if live.Proxy.Account != nil {
		if err := live.Proxy.Account.CheckWrite(scope); err != nil {
			return blocked("操作账户检查未通过：" + err.Error())
		}
	}
	if scope.IncludesUser() && live.Proxy.WinINetReadErr != "" {
		return blocked("读取用户 WinINet 代理失败：" + live.Proxy.WinINetReadErr)
	}
	if scope.IncludesWinHTTP() && live.Proxy.WinHTTPReadErr != "" {
		return blocked("读取 WinHTTP 代理失败：" + live.Proxy.WinHTTPReadErr)
	}
	endpoint := sysnet.ProxyEndpoint{Enabled: spec.Enabled, Server: strings.TrimSpace(spec.Server),
		Override: sysnet.NormalizeOverride(spec.Override), PAC: strings.TrimSpace(spec.PAC)}
	want := sysnet.BuildTarget(live.Proxy, scope, endpoint)
	want.Scope = scope
	want.Account = nil
	if err := sysnet.ValidateProxyConfig(want); err != nil {
		return blocked(err.Error())
	}
	before := sysnet.NormalizeConfig(live.Proxy)
	before.Scope = scope
	op := &ProxyOp{Kind: ActionApply, Target: want, Before: before}
	detail := "环境值"
	if live.Proxy.Account != nil {
		detail += "；操作账户 " + live.Proxy.Account.Display()
	}
	if sysnet.MatchesTarget(live.Proxy, want) {
		return op, &Item{Label: label, Field: FieldProxy, Action: action.String(), State: ItemMatch, Have: have, Want: want.Text(), Detail: detail}, ""
	}
	return op, &Item{Label: label, Field: FieldProxy, Action: action.String(), State: ItemChange, Have: have, Want: want.Text(), Detail: detail}, ""
}

// fingerprint hashes the preview's in-scope readings: at execution the same
// build runs against a fresh read, and a different fingerprint means the
// system changed since the user confirmed — nothing is written then.
func (p *Plan) fingerprint(live Live, projected []netcfg.Adapter) string {
	type fpAdapter struct {
		GUID   string
		Name   string
		Index  int
		Scope  model.Scope
		Live   string
		Target string
	}
	in := struct {
		EnvironmentID string
		Adapters      []fpAdapter
		Routes        string
		Proxy         string
	}{EnvironmentID: p.EnvironmentID}
	for _, op := range p.Adapters {
		in.Adapters = append(in.Adapters, fpAdapter{GUID: op.GUID, Name: op.Live.Name, Index: op.Live.Index, Scope: op.Scope,
			Live: liveScopeText(op.Live, op.Scope), Target: stateKey(op.Applied, op.Scope)})
	}
	if p.Routes != nil {
		switch p.Routes.Kind {
		case RouteApply:
			in.Routes = string(p.Routes.Kind) + "|" + p.Routes.Stamp + "|" + p.Routes.AdapterGUID
		case RouteUndo:
			in.Routes = string(p.Routes.Kind) + "|" + undoKey(p.Routes.Undo)
		}
	}
	if p.Proxy != nil {
		in.Proxy = string(p.Proxy.Kind) + "|" + proxyKey(p.Proxy.Before)
	}
	raw, _ := json.Marshal(in)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func guidKey(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }

func findByGUID(list []netcfg.Adapter, key string) (netcfg.Adapter, bool) {
	for _, ad := range list {
		if guidKey(ad.GUID) == key && key != "" {
			return ad, true
		}
	}
	return netcfg.Adapter{}, false
}

func cloneAdapter(ad netcfg.Adapter) netcfg.Adapter {
	c := ad
	c.IPv4 = append([]string(nil), ad.IPv4...)
	c.Masks = append([]string(nil), ad.Masks...)
	c.Gateways = append([]string(nil), ad.Gateways...)
	c.DNS = append([]string(nil), ad.DNS...)
	c.DNSMode.Servers = append([]string(nil), ad.DNSMode.Servers...)
	if ad.GatewayMetrics != nil {
		c.GatewayMetrics = make(map[string]int, len(ad.GatewayMetrics))
		for k, v := range ad.GatewayMetrics {
			c.GatewayMetrics[k] = v
		}
	}
	return c
}

// projectAdapter applies op's target values to the projected adapter list,
// so routes and the preview see the addresses the apply will leave.
func projectAdapter(list *[]netcfg.Adapter, op *AdapterOp) {
	for i := range *list {
		ad := &(*list)[i]
		if guidKey(ad.GUID) != guidKey(op.GUID) {
			continue
		}
		if op.Scope&(model.ScopeMode|model.ScopeAddresses|model.ScopeGateways) != 0 {
			ad.DHCP = op.Applied.DHCP
			ad.IPv4 = append([]string(nil), op.Applied.IPv4...)
			ad.Masks = append([]string(nil), op.Applied.Masks...)
			ad.Gateways = ad.Gateways[:0]
			for _, g := range op.Applied.Gateways {
				ad.Gateways = append(ad.Gateways, strings.TrimSpace(g.Addr))
			}
		}
		if op.Scope&model.ScopeDNS != 0 {
			switch op.Applied.DNSSource {
			case model.DNSSourceAuto:
				ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeAuto, Servers: nil}
			case model.DNSSourceManual:
				ad.DNS = append([]string(nil), op.Applied.DNS...)
				ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: append([]string(nil), op.Applied.DNS...)}
			}
		}
		if op.Scope&model.ScopeMetric != 0 {
			switch op.Applied.Metric.Mode {
			case model.MetricModeAuto:
				ad.InterfaceMetric = netcfg.InterfaceMetric{Value: op.Applied.Metric.Value, Automatic: netcfg.Yes, Read: true}
			case model.MetricModeManual:
				ad.InterfaceMetric = netcfg.InterfaceMetric{Value: op.Applied.Metric.Value, Automatic: netcfg.No, Read: true}
			}
		}
	}
}

func localOf(list []netcfg.Adapter) []routing.LocalAddress {
	var out []routing.LocalAddress
	for _, ad := range list {
		out = append(out, routing.LocalAddressesOf(ad.IPv4, ad.Masks, ad.Index, ad.Name)...)
	}
	return out
}

func routeIdentityOf(ad netcfg.Adapter) routing.AdapterIdentity {
	return routing.AdapterIdentity{Name: ad.Name, GUID: ad.GUID, IfIndex: ad.Index,
		IPs: append([]string(nil), ad.IPv4...), Masks: append([]string(nil), ad.Masks...)}
}

// applyFields copies the fields in scope from src into dst.
func applyFields(dst *model.ConfigState, src model.ConfigState, scope model.Scope) {
	if scope&model.ScopeMode != 0 {
		dst.DHCP = src.DHCP
	}
	if scope&model.ScopeAddresses != 0 {
		dst.IPv4 = append([]string(nil), src.IPv4...)
		dst.Masks = append([]string(nil), src.Masks...)
	}
	if scope&model.ScopeGateways != 0 {
		dst.Gateways = append([]model.Gateway(nil), src.Gateways...)
	}
	if scope&model.ScopeDNS != 0 {
		dst.DNSSource = src.DNSSource
		dst.DNS = append([]string(nil), src.DNS...)
	}
	if scope&model.ScopeMetric != 0 {
		dst.Metric = src.Metric
	}
}

// targetOf turns a desired state and the fields in scope into the read-back
// target configsvc compares against.
func targetOf(name string, cs model.ConfigState, scope model.Scope) configsvc.Target {
	t := configsvc.Target{Adapter: name, AddressMode: model.ModeKeep, DNSMode: model.ModeKeep}
	if scope&model.ScopeMode != 0 {
		if cs.DHCP {
			t.AddressMode, t.DHCP = model.ModeAuto, true
			t.Scope |= configsvc.ScopeMode
		} else {
			t.AddressMode = model.ModeManual
			t.Scope |= configsvc.ScopeMode | configsvc.ScopeAddresses | configsvc.ScopeGateways
			t.IPv4 = append([]string(nil), cs.IPv4...)
			t.Masks = append([]string(nil), cs.Masks...)
			t.Gateways = append([]model.Gateway(nil), cs.Gateways...)
		}
	}
	if scope&model.ScopeDNS != 0 {
		t.Scope |= configsvc.ScopeDNS
		switch cs.DNSSource {
		case model.DNSSourceAuto:
			t.DNSMode, t.DNSAuto = model.ModeAuto, true
		case model.DNSSourceManual:
			t.DNSMode = model.ModeManual
			t.DNS = append([]string(nil), cs.DNS...)
		default:
			t.DNSMode = model.ModeKeep
			t.Scope &^= configsvc.ScopeDNS
		}
	}
	if scope&model.ScopeMetric != 0 {
		switch cs.Metric.Mode {
		case model.MetricModeAuto:
			t.Metric = model.MetricSetting{Mode: model.ModeAuto}
			t.Scope |= configsvc.ScopeMetric
		case model.MetricModeManual:
			t.Metric = model.MetricSetting{Mode: model.ModeManual, Value: cs.Metric.Value}
			t.Scope |= configsvc.ScopeMetric
		default:
			t.Metric = model.MetricSetting{Mode: model.ModeKeep}
		}
	}
	return t
}

// requestOf is the write request of a target: only the fields in scope.
func requestOf(t configsvc.Target) netcfg.Request {
	return netcfg.Request{Adapter: t.Adapter, DHCP: t.DHCP, IPv4: append([]string(nil), t.IPv4...), Masks: append([]string(nil), t.Masks...),
		Gateways: append([]model.Gateway(nil), t.Gateways...), DNS: append([]string(nil), t.DNS...),
		AddressMode: t.AddressMode, DNSMode: t.DNSMode, InterfaceMetric: t.Metric}
}

// RestrictScope returns the scope's fields of cs.
func RestrictState(cs model.ConfigState, scope model.Scope) model.ConfigState {
	out := model.ConfigState{}
	applyFields(&out, cs, scope)
	if scope&model.ScopeDNS != 0 {
		out.DNSSource = cs.DNSSource
	}
	if scope&model.ScopeMetric != 0 {
		out.Metric = cs.Metric
	}
	return out
}

// addressText renders the addressing part of a state.
func addressText(cs model.ConfigState) string {
	if cs.DHCP {
		return "自动获取（DHCP）"
	}
	var pairs []string
	for i, ip := range cs.IPv4 {
		mask := ""
		if i < len(cs.Masks) {
			mask = cs.Masks[i]
		}
		pairs = append(pairs, strings.TrimSpace(ip)+"/"+strings.TrimSpace(mask))
	}
	if len(pairs) == 0 {
		pairs = append(pairs, "静态（无地址）")
	}
	s := strings.Join(pairs, ", ")
	var gws []string
	for _, g := range cs.Gateways {
		a := strings.TrimSpace(g.Addr)
		if a == "" {
			continue
		}
		if g.Metric > 0 {
			a += fmt.Sprintf(" 跃点 %d", g.Metric)
		}
		gws = append(gws, a)
	}
	if len(gws) > 0 {
		s += "，网关 " + strings.Join(gws, ", ")
	}
	return s
}

// dnsText renders the DNS part of a state.
func dnsText(cs model.ConfigState) string {
	switch cs.DNSSource {
	case model.DNSSourceAuto:
		return "自动获取"
	case model.DNSSourceManual:
		if len(cs.DNS) == 0 {
			return "手动（无服务器）"
		}
		return "手动 " + strings.Join(cs.DNS, ", ")
	}
	if len(cs.DNS) > 0 {
		return "来源未知 " + strings.Join(cs.DNS, ", ")
	}
	return "来源未知"
}

// metricText renders the interface metric of a state.
func metricText(cs model.ConfigState) string {
	switch cs.Metric.Mode {
	case model.MetricModeAuto:
		return fmt.Sprintf("自动（当前 %d）", cs.Metric.Value)
	case model.MetricModeManual:
		return fmt.Sprintf("手动 %d", cs.Metric.Value)
	}
	return "未读取"
}

// liveScopeText renders the live readings the plan compares, including
// whether the DNS source and metric were readable at all.
func liveScopeText(ad netcfg.Adapter, scope model.Scope) string {
	cs := StateOf(ad)
	var b strings.Builder
	if scope&model.ScopeMode != 0 {
		fmt.Fprintf(&b, "mode=%v;", cs.DHCP)
	}
	if scope&model.ScopeAddresses != 0 {
		fmt.Fprintf(&b, "ip=%s;mask=%s;", strings.Join(cs.IPv4, ","), strings.Join(cs.Masks, ","))
	}
	if scope&model.ScopeGateways != 0 {
		var gws []string
		for _, g := range ad.Gateways {
			if g = strings.TrimSpace(g); g != "" {
				gws = append(gws, g)
			}
		}
		fmt.Fprintf(&b, "gw=%s;", strings.Join(gws, ","))
		if scope&model.ScopeGateways != 0 && len(ad.GatewayMetrics) > 0 {
			keys := make([]string, 0, len(ad.GatewayMetrics))
			for k := range ad.GatewayMetrics {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Fprintf(&b, "gwmetric[%s]=%d;", k, ad.GatewayMetrics[k])
			}
		}
	}
	if scope&model.ScopeDNS != 0 {
		fmt.Fprintf(&b, "dns=%s;servers=%s;known=%v;", cs.DNSSource, strings.Join(cs.DNS, ","), ad.DNSMode.Known())
	}
	if scope&model.ScopeMetric != 0 {
		fmt.Fprintf(&b, "metric=%s:%d;read=%v;auto=%v;", cs.Metric.Mode, cs.Metric.Value, ad.InterfaceMetric.Read, ad.InterfaceMetric.Automatic)
	}
	return b.String()
}

func stateKey(cs model.ConfigState, scope model.Scope) string {
	cs = RestrictState(cs, scope)
	raw, _ := json.Marshal(cs)
	return string(raw)
}

func proxyKey(p ProxyConfig) string {
	p = sysnet.NormalizeConfig(p)
	p.WinINetReadErr, p.WinHTTPReadErr = "", ""
	raw, _ := json.Marshal(p)
	return string(raw)
}

func undoKey(rec *routing.UndoRecord) string {
	if rec == nil {
		return ""
	}
	raw, _ := json.Marshal(rec)
	return string(raw)
}

func routesText(spec RouteSpec) string {
	var parts []string
	for _, t := range spec.Targets {
		s := strings.TrimSpace(t.Net) + "/" + strings.TrimSpace(t.Mask)
		if t.Direct {
			s += " 直连"
		}
		parts = append(parts, s)
	}
	s := strings.Join(parts, ", ")
	if gw := strings.TrimSpace(spec.Gateway); gw != "" {
		s += " 经 " + gw
	}
	if spec.Persist {
		s += "（永久）"
	}
	if spec.DeleteDefault {
		s += "；删除经 " + strings.TrimSpace(spec.Gateway) + " 的默认路由"
	}
	return s
}

func routeTableSummary(entries []routing.RouteEntry) string {
	n := 0
	for _, e := range entries {
		if !e.Persistent {
			n++
		}
	}
	return fmt.Sprintf("当前活动路由 %d 条", n)
}
