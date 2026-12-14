package environment

import (
	"fmt"
	"strings"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
	"netshift/internal/sysnet"
)

// State is everything environments.json holds: the named environments, the
// active exit-restoration records (environments whose original values are
// still owed back) and the recent combined snapshots.
type State struct {
	Environments []*Environment `json:"environments"`
	Active       []*ExitRecord  `json:"active,omitempty"`
	Snapshots    []*Snapshot    `json:"snapshots,omitempty"`
}

// NewState returns an empty state.
func NewState() *State { return &State{Environments: []*Environment{}} }

// Clone returns a deep copy: a transaction works on the copy and replaces
// the state only once the file is written.
func (s *State) Clone() *State {
	if s == nil {
		return NewState()
	}
	c := &State{Environments: make([]*Environment, 0, len(s.Environments)),
		Active: make([]*ExitRecord, 0, len(s.Active)), Snapshots: make([]*Snapshot, 0, len(s.Snapshots))}
	for _, e := range s.Environments {
		c.Environments = append(c.Environments, e.Clone())
	}
	for _, r := range s.Active {
		c.Active = append(c.Active, r.Clone())
	}
	for _, sn := range s.Snapshots {
		c.Snapshots = append(c.Snapshots, sn.Clone())
	}
	return c
}

// Find returns the environment with the id.
func (s *State) Find(id string) *Environment {
	for _, e := range s.Environments {
		if e.ID == id {
			return e
		}
	}
	return nil
}

// NameTaken reports whether another environment (id != except) already uses
// the name, ignoring case and surrounding spaces.
func (s *State) NameTaken(name, except string) bool {
	key := strings.ToLower(strings.TrimSpace(name))
	for _, e := range s.Environments {
		if e.ID != except && strings.ToLower(strings.TrimSpace(e.Name)) == key {
			return true
		}
	}
	return false
}

// ActiveRecord returns the active exit record of the environment, or nil.
func (s *State) ActiveRecord(envID string) *ExitRecord {
	for _, r := range s.Active {
		if r.EnvironmentID == envID {
			return r
		}
	}
	return nil
}

// PutActive adds or replaces the active record of its environment.
func (s *State) PutActive(r *ExitRecord) {
	for i, old := range s.Active {
		if old.EnvironmentID == r.EnvironmentID {
			s.Active[i] = r
			return
		}
	}
	s.Active = append(s.Active, r)
}

// DropActive removes the active record of the environment; it reports
// whether one was there.
func (s *State) DropActive(envID string) bool {
	for i, r := range s.Active {
		if r.EnvironmentID == envID {
			s.Active = append(s.Active[:i], s.Active[i+1:]...)
			return true
		}
	}
	return false
}

// PutSnapshot adds or replaces a combined snapshot by ID, newest first,
// keeping DefaultSnapshotKeep of them.
func (s *State) PutSnapshot(sn *Snapshot) {
	for i, old := range s.Snapshots {
		if old.ID == sn.ID {
			s.Snapshots[i] = sn
			return
		}
	}
	s.Snapshots = append([]*Snapshot{sn}, s.Snapshots...)
	if len(s.Snapshots) > DefaultSnapshotKeep {
		s.Snapshots = s.Snapshots[:DefaultSnapshotKeep]
	}
}

// AdapterOriginal is what one adapter held before the environment first
// changed it (原值, Before) and what the environment set (Applied). Scope
// names the fields the environment touched; only those are restored at exit.
type AdapterOriginal struct {
	GUID    string            `json:"guid"`
	Name    string            `json:"name,omitempty"`
	Before  model.ConfigState `json:"before"`
	Applied model.ConfigState `json:"applied"`
	Scope   model.Scope       `json:"scope"`
}

// Clone copies the record and its lists.
func (a *AdapterOriginal) Clone() *AdapterOriginal {
	if a == nil {
		return nil
	}
	c := *a
	c.Before = a.Before.Clone()
	c.Applied = a.Applied.Clone()
	return &c
}

// RouteChange is one route the environment added or removed.
type RouteChange struct {
	Dest      string `json:"dest"`
	Mask      string `json:"mask"`
	Gateway   string `json:"gateway,omitempty"`
	Interface string `json:"interface,omitempty"`
}

// RouteExit is what the environment's split routes changed, for exit
// restoration through routing.Executor.Undo.
type RouteExit struct {
	AdapterGUID       string        `json:"adapter_guid,omitempty"`
	Adapter           string        `json:"adapter,omitempty"`
	InterfaceIP       string        `json:"interface_ip,omitempty"`
	IfIndex           int           `json:"if_index,omitempty"`
	IPs               []string      `json:"ips,omitempty"`
	Masks             []string      `json:"masks,omitempty"`
	Persistent        bool          `json:"persistent,omitempty"`
	Added             []RouteChange `json:"added,omitempty"`
	RemovedDefault    *RouteChange  `json:"removed_default,omitempty"`
	DefaultPersistent bool          `json:"default_persistent,omitempty"`
}

// Unset reports whether nothing is left to undo.
func (r *RouteExit) Unset() bool {
	return r == nil || (len(r.Added) == 0 && r.RemovedDefault == nil)
}

// Clone copies the route exit record.
func (r *RouteExit) Clone() *RouteExit {
	if r == nil {
		return nil
	}
	c := *r
	c.IPs = append([]string(nil), r.IPs...)
	c.Masks = append([]string(nil), r.Masks...)
	c.Added = append([]RouteChange(nil), r.Added...)
	if r.RemovedDefault != nil {
		d := *r.RemovedDefault
		c.RemovedDefault = &d
	}
	return &c
}

// ProxyExit is the system proxy before and after the environment applied it.
type ProxyExit struct {
	Before  ProxyConfig `json:"before"`
	Applied ProxyConfig `json:"applied"`
}

// ExitRecord is the persisted original-value record of one applied
// environment: what is owed back when the environment is exited, surviving
// a restart of the app.
type ExitRecord struct {
	EnvironmentID   string             `json:"environment_id"`
	EnvironmentName string             `json:"environment_name"`
	At              time.Time          `json:"at"`
	Adapters        []*AdapterOriginal `json:"adapters,omitempty"`
	Routes          *RouteExit         `json:"routes,omitempty"`
	Proxy           *ProxyExit         `json:"proxy,omitempty"`
	// Pending names the items an exit attempt could not restore yet; they
	// stay in the record so a later exit retries them.
	Pending []string `json:"pending,omitempty"`
}

// Clone copies the record and its lists.
func (r *ExitRecord) Clone() *ExitRecord {
	if r == nil {
		return nil
	}
	c := *r
	c.Adapters = make([]*AdapterOriginal, 0, len(r.Adapters))
	for _, a := range r.Adapters {
		c.Adapters = append(c.Adapters, a.Clone())
	}
	if r.Routes != nil {
		c.Routes = r.Routes.Clone()
	}
	if r.Proxy != nil {
		p := *r.Proxy
		p.Before = sysnet.NormalizeConfig(p.Before)
		p.Applied = sysnet.NormalizeConfig(p.Applied)
		c.Proxy = &p
	}
	c.Pending = append([]string(nil), r.Pending...)
	return &c
}

// Adapter returns the record of the adapter guid.
func (r *ExitRecord) Adapter(guid string) *AdapterOriginal {
	if r == nil {
		return nil
	}
	key := strings.ToUpper(strings.TrimSpace(guid))
	for _, a := range r.Adapters {
		if strings.ToUpper(strings.TrimSpace(a.GUID)) == key {
			return a
		}
	}
	return nil
}

// Empty reports whether nothing is left owed.
func (r *ExitRecord) Empty() bool {
	if r == nil {
		return true
	}
	for _, a := range r.Adapters {
		if a.Scope != 0 {
			return false
		}
	}
	return r.Routes == nil && r.Proxy == nil
}

// SnapshotAdapter is one adapter's part of a combined snapshot.
type SnapshotAdapter struct {
	GUID   string             `json:"guid"`
	Name   string             `json:"name,omitempty"`
	Role   string             `json:"role,omitempty"`
	Before model.ConfigState  `json:"before"`
	Target model.ConfigState  `json:"target"`
	Scope  model.Scope        `json:"scope"`
	After  *model.ConfigState `json:"after,omitempty"`
	Result string             `json:"result,omitempty"`
}

// Snapshot is the complete combination of one environment apply: every
// adapter's state before the apply, what was asked for, the route plan and
// the proxy before and after. It is persisted before the first write and
// completed with the verdict afterwards.
type Snapshot struct {
	ID              string            `json:"id"`
	EnvironmentID   string            `json:"environment_id"`
	EnvironmentName string            `json:"environment_name"`
	At              time.Time         `json:"at"`
	Adapters        []SnapshotAdapter `json:"adapters,omitempty"`
	RoutesBefore    []RouteChange     `json:"routes_before,omitempty"`
	RoutesTargets   []RouteTarget     `json:"routes_targets,omitempty"`
	RoutesGateway   string            `json:"routes_gateway,omitempty"`
	ProxyBefore     *ProxyConfig      `json:"proxy_before,omitempty"`
	ProxyTarget     *ProxyConfig      `json:"proxy_target,omitempty"`
	ProxyAfter      *ProxyConfig      `json:"proxy_after,omitempty"`
	Result          string            `json:"result,omitempty"` // "" while in progress
	DoneAt          time.Time         `json:"done_at,omitempty"`
}

// Clone copies the snapshot and its lists.
func (s *Snapshot) Clone() *Snapshot {
	if s == nil {
		return nil
	}
	c := *s
	c.Adapters = make([]SnapshotAdapter, 0, len(s.Adapters))
	for _, a := range s.Adapters {
		n := a
		n.Before = a.Before.Clone()
		n.Target = a.Target.Clone()
		if a.After != nil {
			after := a.After.Clone()
			n.After = &after
		}
		c.Adapters = append(c.Adapters, n)
	}
	c.RoutesBefore = append([]RouteChange(nil), s.RoutesBefore...)
	c.RoutesTargets = append([]RouteTarget(nil), s.RoutesTargets...)
	if s.ProxyBefore != nil {
		p := sysnet.NormalizeConfig(*s.ProxyBefore)
		c.ProxyBefore = &p
	}
	if s.ProxyTarget != nil {
		p := sysnet.NormalizeConfig(*s.ProxyTarget)
		c.ProxyTarget = &p
	}
	if s.ProxyAfter != nil {
		p := sysnet.NormalizeConfig(*s.ProxyAfter)
		c.ProxyAfter = &p
	}
	return &c
}

// StateOf freezes an adapter's configuration as a record keeps it. The DNS
// source and the metric are kept only as far as they were read: an unknown
// source or metric stays unknown and is never restored from a guess.
func StateOf(ad netcfg.Adapter) model.ConfigState {
	cs := model.ConfigState{
		DHCP:     ad.DHCP,
		IPv4:     append([]string(nil), ad.IPv4...),
		Masks:    append([]string(nil), ad.Masks...),
		DNS:      append([]string(nil), ad.DNS...),
		Gateways: make([]model.Gateway, 0, len(ad.Gateways)),
	}
	for _, g := range ad.Gateways {
		cs.Gateways = append(cs.Gateways, model.Gateway{Addr: g})
	}
	switch {
	case ad.DNSMode.Mode == model.ModeAuto && ad.DNSMode.Known():
		cs.DNSSource = model.DNSSourceAuto
	case ad.DNSMode.Mode == model.ModeManual:
		cs.DNSSource = model.DNSSourceManual
		cs.DNS = append([]string(nil), ad.DNSMode.Servers...)
	}
	if ad.InterfaceMetric.Read {
		switch ad.InterfaceMetric.Automatic {
		case netcfg.Yes:
			cs.Metric = model.MetricRecord{Mode: model.MetricModeAuto, Value: ad.InterfaceMetric.Value}
		case netcfg.No:
			cs.Metric = model.MetricRecord{Mode: model.MetricModeManual, Value: ad.InterfaceMetric.Value}
		}
	}
	return cs
}

// CaptureScope is the fields a record of ad can vouch for: the address
// fields always, the DNS source and metric only when they were read.
func CaptureScope(ad netcfg.Adapter) model.Scope {
	s := model.ScopeMode | model.ScopeAddresses | model.ScopeGateways
	if ad.DNSMode.Known() {
		s |= model.ScopeDNS
	}
	if ad.InterfaceMetric.Read && ad.InterfaceMetric.Automatic != netcfg.Unknown {
		s |= model.ScopeMetric
	}
	return s
}

// AppliedState is what the environment's entry sets for the fields in scope.
func AppliedState(entry AdapterEntry, scope model.Scope) model.ConfigState {
	cs := model.ConfigState{}
	if scope&model.ScopeMode != 0 {
		cs.DHCP = entry.Address.Mode == ModeDHCP
		cs.IPv4 = append([]string(nil), entry.Address.IPv4...)
		cs.Masks = append([]string(nil), entry.Address.Masks...)
		cs.Gateways = append([]model.Gateway(nil), entry.Address.Gateways...)
	}
	if scope&model.ScopeDNS != 0 {
		if entry.DNS.Mode == ModeAuto {
			cs.DNSSource = model.DNSSourceAuto
		} else {
			cs.DNSSource = model.DNSSourceManual
			cs.DNS = append([]string(nil), entry.DNS.Servers...)
		}
	}
	if scope&model.ScopeMetric != 0 {
		if entry.Metric.Mode == ModeAuto {
			cs.Metric = model.MetricRecord{Mode: model.MetricModeAuto}
		} else {
			cs.Metric = model.MetricRecord{Mode: model.MetricModeManual, Value: entry.Metric.Value}
		}
	}
	return cs
}

// ExitSummary is the one line the window shows for an active record.
func (r *ExitRecord) Summary() string {
	if r == nil {
		return ""
	}
	n := 0
	for _, a := range r.Adapters {
		n += len(a.Scope.Fields())
	}
	parts := []string{fmt.Sprintf("网卡 %d 张 / %d 项", len(r.Adapters), n)}
	if r.Routes != nil {
		parts = append(parts, "分流路由")
	}
	if r.Proxy != nil {
		parts = append(parts, "系统代理")
	}
	return strings.Join(parts, "，")
}

// Identity is what the adapter the routes were made through must still be
// for the undo to run: the same GUID, index and address.
func (r *RouteExit) Identity() routing.AdapterIdentity {
	return routing.AdapterIdentity{Name: r.Adapter, GUID: r.AdapterGUID, IfIndex: r.IfIndex,
		IPs: append([]string(nil), r.IPs...), Masks: append([]string(nil), r.Masks...)}
}

// UndoRecord converts the route exit record into the routing package's undo
// record, so exit restoration reuses routing.Executor.Undo.
func (r *RouteExit) UndoRecord(at time.Time) *routing.UndoRecord {
	rec := &routing.UndoRecord{Adapter: r.Adapter, Identity: r.Identity(), InterfaceIP: r.InterfaceIP,
		IfIndex: r.IfIndex, Persistent: r.Persistent, At: at, DefaultPersistent: r.DefaultPersistent}
	for _, a := range r.Added {
		rec.Added = append(rec.Added, routeEntry(a))
	}
	if r.RemovedDefault != nil {
		e := routeEntry(*r.RemovedDefault)
		rec.RemovedDefault = &e
	}
	return rec
}

// RouteExitOf freezes a routing.UndoRecord as the exit record keeps it.
func RouteExitOf(rec *routing.UndoRecord, adapterGUID string) *RouteExit {
	if rec.Empty() {
		return nil
	}
	out := &RouteExit{AdapterGUID: adapterGUID, Adapter: rec.Adapter, InterfaceIP: rec.InterfaceIP,
		IfIndex: rec.IfIndex, IPs: append([]string(nil), rec.Identity.IPs...), Masks: append([]string(nil), rec.Identity.Masks...),
		Persistent: rec.Persistent, DefaultPersistent: rec.DefaultPersistent}
	for _, e := range rec.Added {
		out.Added = append(out.Added, routeChange(e))
	}
	if rec.RemovedDefault != nil {
		c := routeChange(*rec.RemovedDefault)
		out.RemovedDefault = &c
	}
	return out
}

func routeEntry(c RouteChange) routing.RouteEntry {
	return routing.RouteEntry{Dest: c.Dest, Mask: c.Mask, Gateway: c.Gateway, Interface: c.Interface}
}

func routeChange(e routing.RouteEntry) RouteChange {
	return RouteChange{Dest: e.Dest, Mask: e.Mask, Gateway: e.Gateway, Interface: e.Interface}
}
