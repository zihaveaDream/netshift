package model

import (
	"fmt"
	"strings"
	"time"
)

// SnapshotVersion is the layout version of a snapshot file; a file with
// another version is not read, and never written over.
const SnapshotVersion = 1

// DefaultSnapshotKeep is how many changes per adapter the history keeps
// beyond the locked records and the records with a pending restore.
const DefaultSnapshotKeep = 30

// Scope is the set of fields a change touched, and so the set a snapshot
// vouches for. The bits are those of configsvc.Scope, so the two convert by
// a cast; configsvc cannot be imported here (it imports this package).
type Scope uint8

const (
	ScopeMode      Scope = 1 << iota // the DHCP/static mode
	ScopeAddresses                   // every IP/mask pair
	ScopeGateways                    // the gateway addresses
	ScopeDNS                         // the DNS servers
)

// ScopeAll is everything the adapter list reads back. ScopeMetric is the
// interface metric, which the list does not read; a restore sets it only
// when the record says how it was. configsvc.Scope has the first four bits;
// the metric bit is the integration's to mirror there.
const (
	ScopeAll              = ScopeMode | ScopeAddresses | ScopeGateways | ScopeDNS
	ScopeMetric     Scope = 1 << 4
	ScopeEverything       = ScopeAll | ScopeMetric
)

// Fields names the fields in scope, in a fixed order.
func (s Scope) Fields() []string {
	var out []string
	for _, f := range []struct {
		bit  Scope
		name string
	}{{ScopeMode, "模式"}, {ScopeAddresses, "地址"}, {ScopeGateways, "网关"}, {ScopeDNS, "DNS"}, {ScopeMetric, "跃点"}} {
		if s&f.bit != 0 {
			out = append(out, f.name)
		}
	}
	return out
}

// String joins the field names.
func (s Scope) String() string { return strings.Join(s.Fields(), "、") }

// ParseScope reads the field names Fields writes; unknown names are ignored.
func ParseScope(fields []string) Scope {
	var s Scope
	for _, f := range fields {
		switch strings.TrimSpace(f) {
		case "模式":
			s |= ScopeMode
		case "地址":
			s |= ScopeAddresses
		case "网关":
			s |= ScopeGateways
		case "DNS":
			s |= ScopeDNS
		case "跃点":
			s |= ScopeMetric
		}
	}
	return s
}

// AdapterIdentity is what tells an adapter apart beyond its name, which a
// user can rename: the GUID Windows knows it by, and the name, MAC and index
// as they were when the snapshot was taken. A record without a GUID cannot
// be stored by adapter and must not be restored onto an adapter chosen by
// name alone.
type AdapterIdentity struct {
	GUID        string `json:"guid"`
	Name        string `json:"name"`
	MAC         string `json:"mac,omitempty"`
	Index       int    `json:"index,omitempty"`
	Description string `json:"description,omitempty"`
}

// Known reports whether the identity can vouch for an adapter: it has a GUID.
func (id AdapterIdentity) Known() bool { return strings.TrimSpace(id.GUID) != "" }

// The DNS source as a record keeps it. The adapter list shows the servers
// but not where they come from, and the read of the source can fail; a
// restore must never turn an unknown or failed source into "automatic".
const (
	DNSSourceUnknown = ""       // not read: a restore leaves the DNS alone
	DNSSourceAuto    = "auto"   // obtained with the address
	DNSSourceManual  = "manual" // the recorded servers, set by hand
	DNSSourceError   = "error"  // the read failed; ReadErr says why
)

// The interface metric's mode as a record keeps it.
const (
	MetricModeUnknown = ""
	MetricModeAuto    = "auto"
	MetricModeManual  = "manual"
	MetricModeError   = "error"
)

// MetricRecord is the interface metric as far as it was read.
type MetricRecord struct {
	Mode    string `json:"mode,omitempty"` // "", "auto", "manual", "error"
	Value   int    `json:"value,omitempty"`
	ReadErr string `json:"read_err,omitempty"`
}

// ConfigState is an adapter's IPv4 configuration as the adapter list reads
// it, plus what only a separate read knows: the DNS source and the
// interface metric. A gateway metric of 0 means the list does not expose
// it; an unknown DNS source or metric mode is left as it is by a restore.
type ConfigState struct {
	DHCP      bool         `json:"dhcp"`
	IPv4      []string     `json:"ipv4,omitempty"`
	Masks     []string     `json:"masks,omitempty"`
	Gateways  []Gateway    `json:"gateways,omitempty"`
	DNS       []string     `json:"dns,omitempty"`
	DNSSource string       `json:"dns_source,omitempty"` // DNSSourceUnknown, DNSSourceAuto, DNSSourceManual or DNSSourceError
	ReadErr   string       `json:"read_err,omitempty"`   // why the DNS source could not be read
	Metric    MetricRecord `json:"metric,omitempty"`     // the interface metric, when read
}

// DNSKnown reports whether the DNS source was read, so a restore can set
// the servers as they were and vouch for their source.
func (cs ConfigState) DNSKnown() bool {
	return cs.DNSSource == DNSSourceAuto || cs.DNSSource == DNSSourceManual
}

// RestoreSetsDNS reports whether a restore of the state sets the DNS
// servers: only when their source was read. Servers without a known source
// — or after a failed read — are left alone, whatever they are: the list
// shows servers, not where they come from, and setting them by hand what
// DHCP handed out would be a change, not a restore.
func (cs ConfigState) DNSMode() Mode {
	switch cs.DNSSource {
	case DNSSourceAuto:
		return ModeAuto
	case DNSSourceManual:
		return ModeManual
	}
	return ModeKeep
}

// RestoreSetsDNS reports whether a restore of the state sets the DNS
// servers: only when their source was read (DNSMode is not 保持).
func (cs ConfigState) RestoreSetsDNS() bool { return cs.DNSMode() != ModeKeep }

// MetricSetting is the interface metric a restore of the state applies:
// automatic, the recorded value, or 保持 when the mode was not read or
// failed to read.
func (cs ConfigState) MetricSetting() MetricSetting {
	switch cs.Metric.Mode {
	case MetricModeAuto:
		return MetricSetting{Mode: ModeAuto}
	case MetricModeManual:
		return MetricSetting{Mode: ModeManual, Value: cs.Metric.Value}
	}
	return MetricSetting{Mode: ModeKeep}
}

// RestoreScope is the fields a restore of the state can set for sure: the
// mode, the addresses and the gateways, which the list reads; the DNS
// servers when their source was read; the interface metric when its mode
// was. What is not in scope a restore leaves alone, whatever it is.
func (cs ConfigState) RestoreScope() Scope {
	s := ScopeMode | ScopeAddresses | ScopeGateways
	if cs.RestoreSetsDNS() {
		s |= ScopeDNS
	}
	if cs.Metric.Mode == MetricModeAuto || cs.Metric.Mode == MetricModeManual {
		s |= ScopeMetric
	}
	return s
}

// Restorable is the scope of a restore of a change: the fields the change
// touched, narrowed to the fields the recorded state can vouch for. A
// DNS-only change restores DNS alone; an address change with an unread DNS
// source restores the address and leaves the DNS as it is.
func (s *Snapshot) Restorable() Scope { return s.Scope & s.Before.RestoreScope() }

// Summary is the one line the main window's rollback button shows: the
// address, or the mode.
func (cs ConfigState) Summary() string {
	if cs.DHCP {
		return "DHCP 自动获取"
	}
	if len(cs.IPv4) > 0 {
		return cs.IPv4[0]
	}
	return "静态（无 IP）"
}

// GatewayAddresses returns the gateway addresses, without metrics.
func (cs ConfigState) GatewayAddresses() []string {
	out := make([]string, 0, len(cs.Gateways))
	for _, g := range cs.Gateways {
		if a := strings.TrimSpace(g.Addr); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// Clone copies the lists.
func (cs ConfigState) Clone() ConfigState {
	c := cs
	c.IPv4 = append([]string(nil), cs.IPv4...)
	c.Masks = append([]string(nil), cs.Masks...)
	c.Gateways = append([]Gateway(nil), cs.Gateways...)
	c.DNS = append([]string(nil), cs.DNS...)
	return c
}

// RestoreMode is when a temporary configuration goes back.
type RestoreMode uint8

const (
	// RestoreTimed puts the configuration back at RestorePlan.Due, which only
	// passes while the app runs: a due time missed because the app was closed
	// is found expired at the next start.
	RestoreTimed RestoreMode = iota + 1
	// RestoreSession puts it back when the app exits; the next start finds
	// it unfinished.
	RestoreSession
)

// String names the mode.
func (m RestoreMode) String() string {
	switch m {
	case RestoreTimed:
		return "限时"
	case RestoreSession:
		return "本次会话"
	default:
		return "永久"
	}
}

// ConfirmWindow is the time right after a change during which the user keeps
// it with one click; past Due without that, the configuration goes back at
// once, whatever the plan's own due time.
type ConfirmWindow struct {
	Seconds int       `json:"seconds"`
	Due     time.Time `json:"due"`
}

// RestorePlan is a temporary configuration: the Before state goes back at
// Due (RestoreTimed) or when the app exits (RestoreSession) unless the user
// keeps the change. Extended counts the extensions, for the record.
type RestorePlan struct {
	Mode     RestoreMode    `json:"mode"`
	Minutes  int            `json:"minutes,omitempty"`
	Due      time.Time      `json:"due,omitempty"`
	Extended int            `json:"extended,omitempty"`
	Confirm  *ConfirmWindow `json:"confirm,omitempty"`
	Held     string         `json:"held,omitempty"` // why an automatic restore waits for the user instead of running
}

// Pending reports whether the plan waits for the user at now: a confirm
// window still open, a due time not reached, or a session plan, which waits
// for the app to exit.
func (p *RestorePlan) Pending(now time.Time) bool {
	if p == nil {
		return false
	}
	if p.Confirm != nil && now.Before(p.Confirm.Due) {
		return true
	}
	return p.Mode == RestoreSession || (p.Mode == RestoreTimed && now.Before(p.Due))
}

// DueText is the countdown line of the plan at now.
func (p *RestorePlan) DueText(now time.Time) string {
	if p == nil {
		return ""
	}
	if p.Confirm != nil && now.Before(p.Confirm.Due) {
		return fmt.Sprintf("%d 秒内未确认将恢复", int(p.Confirm.Due.Sub(now).Seconds()+0.999))
	}
	switch p.Mode {
	case RestoreTimed:
		if d := p.Due.Sub(now); d > 0 {
			return fmt.Sprintf("%s 后恢复", countdown(d))
		}
		return "已到期，即将恢复"
	case RestoreSession:
		return "退出时恢复"
	default:
		return ""
	}
}

// countdown renders a duration as mm:ss or h:mm:ss.
func countdown(d time.Duration) string {
	d = time.Duration(d.Seconds()+0.999) * time.Second
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

// Snapshot is one record of an adapter's configuration history: the state
// before a change, what the change was and how it went, and the state read
// back after it.
type Snapshot struct {
	ID       string          `json:"id"` // "<guid or name>@<utc stamp>", unique per record
	Adapter  AdapterIdentity `json:"adapter"`
	At       time.Time       `json:"at"`     // when Before was captured
	Scope    Scope           `json:"scope"`  // the fields the change touched
	Source   string          `json:"source"` // what made the change: 应用配置, 应用方案「…」, 快照回退…
	Location string          `json:"location,omitempty"`
	Target   *ConfigState    `json:"target,omitempty"` // what the change asked for, when known
	Before   ConfigState     `json:"before"`
	After    *ConfigState    `json:"after,omitempty"`  // the state read back once the change was done
	Result   string          `json:"result,omitempty"` // 已验证, 部分验证, 未生效, 失败：… ; "" while in progress
	DoneAt   time.Time       `json:"done_at,omitempty"`
	Note     string          `json:"note,omitempty"`
	Locked   bool            `json:"locked,omitempty"`   // 标记重要: kept however old
	Involved []string        `json:"involved,omitempty"` // the routes or proxy entries the change touched
	Restore  *RestorePlan    `json:"restore,omitempty"`  // a temporary configuration
}

// NewSnapshotID builds a record id from the adapter's GUID (or name) and the time.
func NewSnapshotID(id AdapterIdentity, at time.Time) string {
	key := strings.TrimSpace(id.GUID)
	if key == "" {
		key = strings.TrimSpace(id.Name)
	}
	return key + "@" + at.UTC().Format("20060102T150405.000000000")
}

// InProgress reports whether the change's outcome has not been recorded.
func (s *Snapshot) InProgress() bool { return s.After == nil && s.Result == "" }

// Pending reports whether a restore plan is attached and not carried out.
func (s *Snapshot) Pending() bool { return s.Restore != nil }

// Important reports whether the change touched the mode or the gateways:
// the changes whose countdown the window shows in red.
func (s *Snapshot) Important() bool { return s.Scope&(ScopeMode|ScopeGateways) != 0 }

// Expired reports whether a timed plan's due time has passed at now without
// the restore having happened: what the next start finds after an abnormal
// exit.
func (s *Snapshot) Expired(now time.Time) bool {
	return s.Restore != nil && s.Restore.Mode == RestoreTimed && !s.Restore.Due.IsZero() && !now.Before(s.Restore.Due)
}

// Clone copies the record and its lists.
func (s *Snapshot) Clone() *Snapshot {
	c := *s
	c.Involved = append([]string(nil), s.Involved...)
	c.Before = s.Before.Clone()
	if s.Target != nil {
		t := s.Target.Clone()
		c.Target = &t
	}
	if s.After != nil {
		a := s.After.Clone()
		c.After = &a
	}
	if s.Restore != nil {
		r := *s.Restore
		if s.Restore.Confirm != nil {
			w := *s.Restore.Confirm
			r.Confirm = &w
		}
		c.Restore = &r
	}
	return &c
}

// AdapterHistory is the timeline of one adapter, newest first, kept in one
// file by the store.
type AdapterHistory struct {
	Version int             `json:"version"`
	Adapter AdapterIdentity `json:"adapter"`
	Keep    int             `json:"keep"` // unlocked, finished records kept; DefaultSnapshotKeep when 0
	Entries []*Snapshot     `json:"entries"`
}

// NewAdapterHistory returns an empty timeline for the adapter.
func NewAdapterHistory(id AdapterIdentity) *AdapterHistory {
	return &AdapterHistory{Version: SnapshotVersion, Adapter: id, Keep: DefaultSnapshotKeep, Entries: []*Snapshot{}}
}

// Find returns the record with the id and its index, or nil.
func (h *AdapterHistory) Find(id string) (*Snapshot, int) {
	for i, s := range h.Entries {
		if s.ID == id {
			return s, i
		}
	}
	return nil, -1
}

// Latest is the newest record, or nil.
func (h *AdapterHistory) Latest() *Snapshot {
	if len(h.Entries) == 0 {
		return nil
	}
	return h.Entries[0]
}

// Add puts s on top of the timeline. A record still waiting for its
// read-back when the next change comes is closed as 未记录回读: the state
// it left was never read, so nothing is claimed for it — neither a state
// nor a verdict — and the DNS source and metric of the new record's Before
// are whatever was read for it, never inferred from an earlier target.
func (h *AdapterHistory) Add(s *Snapshot) {
	for _, old := range h.Entries {
		if old.ID != s.ID && old.InProgress() {
			old.After = nil
			old.Result = "未记录回读"
			old.DoneAt = s.At
		}
	}
	if _, i := h.Find(s.ID); i >= 0 {
		h.Entries[i] = s
		return
	}
	h.Entries = append([]*Snapshot{s}, h.Entries...)
}

// CloneDeep returns a copy that shares no record and no list with h, for a
// change that is committed only once its file is written.
func (h *AdapterHistory) CloneDeep() *AdapterHistory {
	c := &AdapterHistory{Version: h.Version, Adapter: h.Adapter, Keep: h.Keep, Entries: make([]*Snapshot, 0, len(h.Entries))}
	for _, s := range h.Entries {
		c.Entries = append(c.Entries, s.Clone())
	}
	return c
}

// UniqueID returns id, or id with "-2", "-3"… appended while a record of
// that id exists, so two changes of one adapter within one instant never
// share a record.
func (h *AdapterHistory) UniqueID(id string) string {
	if _, i := h.Find(id); i < 0 {
		return id
	}
	for n := 2; ; n++ {
		cand := fmt.Sprintf("%s-%d", id, n)
		if _, i := h.Find(cand); i < 0 {
			return cand
		}
	}
}

// Pending returns the records with a restore plan, newest first.
func (h *AdapterHistory) Pending() []*Snapshot {
	var out []*Snapshot
	for _, s := range h.Entries {
		if s.Pending() {
			out = append(out, s)
		}
	}
	return out
}

// Trim keeps the Keep newest records that are neither locked nor pending,
// and every locked or pending one, however old.
func (h *AdapterHistory) Trim() {
	keep := h.Keep
	if keep <= 0 {
		keep = DefaultSnapshotKeep
	}
	kept := make([]*Snapshot, 0, len(h.Entries))
	unlocked := 0
	for _, s := range h.Entries {
		if s.Locked || s.Pending() {
			kept = append(kept, s)
			continue
		}
		if unlocked < keep {
			kept = append(kept, s)
			unlocked++
		}
	}
	h.Entries = kept
}

// Locations lists the sites the records were taken at, each once, the most
// recent first.
func (h *AdapterHistory) Locations() []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range h.Entries {
		if loc := strings.TrimSpace(s.Location); loc != "" && !seen[loc] {
			seen[loc] = true
			out = append(out, loc)
		}
	}
	return out
}
