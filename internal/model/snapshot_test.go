package model

import (
	"strings"
	"testing"
	"time"
)

func TestScopeRoundTrip(t *testing.T) {
	if ScopeAll != 15 || ScopeMode != 1 || ScopeAddresses != 2 || ScopeGateways != 4 || ScopeDNS != 8 {
		t.Fatalf("scope bits = %d %d %d %d %d, want those of configsvc.Scope", ScopeAll, ScopeMode, ScopeAddresses, ScopeGateways, ScopeDNS)
	}
	for _, s := range []Scope{ScopeMode, ScopeDNS, ScopeAddresses | ScopeGateways, ScopeAll} {
		if got := ParseScope(s.Fields()); got != s {
			t.Errorf("ParseScope(%v) = %v, want %v", s.Fields(), got, s)
		}
	}
	if got := ScopeAll.String(); got != "模式、地址、网关、DNS" {
		t.Errorf("String = %q", got)
	}
	if ParseScope([]string{"bogus", " DNS "}) != ScopeDNS {
		t.Error("unknown names are not ignored")
	}
}

func snapshotAt(id AdapterIdentity, ip string, at time.Time, mutate func(s *Snapshot)) *Snapshot {
	s := &Snapshot{
		ID:      NewSnapshotID(id, at),
		Adapter: id,
		At:      at,
		Scope:   ScopeAll,
		Source:  "应用配置",
		Before:  ConfigState{IPv4: []string{ip}, Masks: []string{"255.255.255.0"}},
		After:   &ConfigState{IPv4: []string{"10.0.0.9"}, Masks: []string{"255.255.255.0"}},
		Result:  "已验证",
	}
	if mutate != nil {
		mutate(s)
	}
	return s
}

func TestSnapshotIDAndClone(t *testing.T) {
	id := AdapterIdentity{GUID: "{4D36E972-E325-11CE-BFC1-08002BE10318}", Name: "以太网"}
	if !id.Known() || (AdapterIdentity{Name: "x"}).Known() {
		t.Error("Known is not about the GUID")
	}
	at := time.Date(2026, 12, 14, 8, 0, 0, 123456789, time.Local)
	a := NewSnapshotID(id, at)
	b := NewSnapshotID(id, at.Add(time.Nanosecond))
	if a == b || !strings.HasPrefix(a, "{4D36E972-E325-11CE-BFC1-08002BE10318}@20261214T") {
		t.Errorf("ids %q / %q", a, b)
	}
	anon := NewSnapshotID(AdapterIdentity{Name: "以太网"}, at)
	if !strings.HasPrefix(anon, "以太网@") {
		t.Errorf("anonymous id %q", anon)
	}
	s := snapshotAt(id, "192.168.1.20", at, func(s *Snapshot) {
		s.Before.DNS = []string{"223.5.5.5"}
		s.Restore = &RestorePlan{Mode: RestoreTimed, Due: at.Add(time.Hour), Confirm: &ConfirmWindow{Seconds: 30, Due: at.Add(30 * time.Second)}}
		s.Involved = []string{"10.0.0.0/8 via 192.168.1.1"}
	})
	c := s.Clone()
	c.Before.DNS[0] = "9.9.9.9"
	c.After.IPv4[0] = "1.1.1.1"
	c.Restore.Confirm.Seconds = 99
	c.Restore.Due = at
	c.Involved[0] = "x"
	if s.Before.DNS[0] != "223.5.5.5" || s.After.IPv4[0] != "10.0.0.9" || s.Restore.Confirm.Seconds != 30 || !s.Restore.Due.Equal(at.Add(time.Hour)) || s.Involved[0] != "10.0.0.0/8 via 192.168.1.1" {
		t.Errorf("Clone shares state with the original: %+v", s)
	}
	if s.InProgress() || s.Important() != true {
		t.Error("a finished full-scope record is in progress or not important")
	}
	if (&Snapshot{Scope: ScopeDNS}).Important() {
		t.Error("a DNS-only change counts as important")
	}
}

func TestConfigStateHelpers(t *testing.T) {
	cs := ConfigState{Gateways: []Gateway{{Addr: "192.168.1.1", Metric: 5}, {Addr: " "}}}
	if got := cs.GatewayAddresses(); len(got) != 1 || got[0] != "192.168.1.1" {
		t.Errorf("GatewayAddresses = %v", got)
	}
	if (ConfigState{DHCP: true}).Summary() != "DHCP 自动获取" || (ConfigState{}).Summary() != "静态（无 IP）" || (ConfigState{IPv4: []string{"10.0.0.1"}}).Summary() != "10.0.0.1" {
		t.Error("Summary")
	}
	c := cs.Clone()
	c.Gateways[0].Addr = "x"
	if cs.Gateways[0].Addr != "192.168.1.1" {
		t.Error("Clone shares the gateway list")
	}
	// The restore scope: DNS only when its source was read — servers without
	// a known source are left alone, never set by hand; the metric only with
	// a known mode.
	base := ScopeMode | ScopeAddresses | ScopeGateways
	for _, tc := range []struct {
		state ConfigState
		want  Scope
	}{
		{ConfigState{}, base},
		{ConfigState{DNS: []string{"223.5.5.5"}}, base},
		{ConfigState{DNSSource: DNSSourceError, ReadErr: "denied", DNS: []string{"223.5.5.5"}}, base},
		{ConfigState{DNSSource: DNSSourceAuto}, base | ScopeDNS},
		{ConfigState{DNSSource: DNSSourceManual, Metric: MetricRecord{Mode: MetricModeAuto}}, base | ScopeDNS | ScopeMetric},
		{ConfigState{Metric: MetricRecord{Mode: MetricModeError, ReadErr: "x"}}, base},
	} {
		if got := tc.state.RestoreScope(); got != tc.want {
			t.Errorf("RestoreScope(%+v) = %v, want %v", tc.state, got, tc.want)
		}
		if got := tc.state.RestoreSetsDNS(); got != (tc.want&ScopeDNS != 0) {
			t.Errorf("RestoreSetsDNS(%+v) = %v", tc.state, got)
		}
	}
	// The modes a restore applies map one to one: read → its mode, unread or
	// failed → 保持, the metric value only with 手动.
	manual := ConfigState{DNSSource: DNSSourceManual, Metric: MetricRecord{Mode: MetricModeManual, Value: 20}}
	auto := ConfigState{DNSSource: DNSSourceAuto, Metric: MetricRecord{Mode: MetricModeAuto, Value: 25}}
	unknown := ConfigState{DNS: []string{"223.5.5.5"}, Metric: MetricRecord{Mode: MetricModeError, ReadErr: "x"}}
	if manual.DNSMode() != ModeManual || auto.DNSMode() != ModeAuto || unknown.DNSMode() != ModeKeep {
		t.Error("DNSMode")
	}
	if manual.MetricSetting() != (MetricSetting{Mode: ModeManual, Value: 20}) || auto.MetricSetting() != (MetricSetting{Mode: ModeAuto}) || unknown.MetricSetting() != (MetricSetting{Mode: ModeKeep}) {
		t.Errorf("MetricSetting: %v %v %v", manual.MetricSetting(), auto.MetricSetting(), unknown.MetricSetting())
	}
	// A restore touches the change's fields narrowed to what is known.
	dnsOnly := &Snapshot{Scope: ScopeDNS, Before: unknown}
	if dnsOnly.Restorable() != 0 {
		t.Errorf("a DNS-only change with an unread DNS source restores %v, want nothing", dnsOnly.Restorable())
	}
	full := &Snapshot{Scope: ScopeEverything, Before: manual}
	if full.Restorable() != ScopeEverything {
		t.Errorf("Restorable = %v", full.Restorable())
	}
	gw := &Snapshot{Scope: ScopeGateways | ScopeDNS, Before: auto}
	if gw.Restorable() != ScopeGateways|ScopeDNS {
		t.Errorf("Restorable = %v", gw.Restorable())
	}
	if ScopeMetric != 16 || ScopeEverything != 31 || ScopeEverything.String() != "模式、地址、网关、DNS、跃点" || ParseScope([]string{"跃点"}) != ScopeMetric {
		t.Error("metric scope")
	}
}

func TestAdapterHistoryAddClosesThePreviousRecordWithoutAClaim(t *testing.T) {
	id := AdapterIdentity{GUID: "{G}", Name: "以太网"}
	h := NewAdapterHistory(id)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	first := snapshotAt(id, "192.168.1.20", base, func(s *Snapshot) { s.After = nil; s.Result = ""; s.Before.DNSSource = DNSSourceUnknown })
	h.Add(first)
	second := snapshotAt(id, "192.168.1.30", base.Add(time.Minute), func(s *Snapshot) {
		// The earlier target asked for manual DNS; the live read of the new
		// Before did not read the source.
		first.Target = &ConfigState{DNSSource: DNSSourceManual}
		s.Before.DNSSource = DNSSourceUnknown
	})
	h.Add(second)
	if len(h.Entries) != 2 || h.Entries[0] != second || h.Entries[1] != first {
		t.Fatalf("order = %+v", h.Entries)
	}
	// The first record claims nothing: no state, no verdict beyond the fact.
	if first.After != nil || first.Result != "未记录回读" || !first.DoneAt.Equal(second.At) || first.InProgress() {
		t.Errorf("the unread record = %+v", first)
	}
	// The new Before's DNS source is what was read for it, not the target's.
	if second.Before.DNSKnown() || second.Before.DNSSource != DNSSourceUnknown {
		t.Errorf("the DNS source was inferred from the earlier target: %+v", second.Before)
	}
	// Re-adding the same id replaces it and closes nothing.
	second.Result = "部分验证"
	h.Add(second)
	if len(h.Entries) != 2 || h.Entries[0].Result != "部分验证" {
		t.Errorf("re-add: %+v", h.Entries)
	}
	if s, i := h.Find(first.ID); s != first || i != 1 {
		t.Errorf("Find = %v, %d", s, i)
	}
	if _, i := h.Find("nope"); i != -1 {
		t.Error("Find of a missing id")
	}
	if h.Latest() != second {
		t.Error("Latest")
	}
	// A deep clone shares nothing: changing it leaves the history as it was.
	c := h.CloneDeep()
	c.Entries[0].Before.IPv4[0] = "1.1.1.1"
	c.Entries[1].Result = "x"
	c.Add(snapshotAt(id, "10.0.0.1", base.Add(time.Hour), nil))
	if second.Before.IPv4[0] != "192.168.1.30" || first.Result != "未记录回读" || len(h.Entries) != 2 || len(c.Entries) != 3 {
		t.Errorf("CloneDeep shares state: %+v vs %+v", h.Entries, c.Entries)
	}
}

func TestAdapterHistoryTrimKeepsLockedAndPending(t *testing.T) {
	id := AdapterIdentity{GUID: "{G}", Name: "以太网"}
	h := NewAdapterHistory(id)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	for i := 0; i < 45; i++ {
		h.Add(snapshotAt(id, "10.0.0."+string(rune('0'+i%10)), base.Add(time.Duration(i)*time.Minute), func(s *Snapshot) {
			switch i {
			case 44: // the newest, on top
				s.Locked = true
			case 40:
				s.Restore = &RestorePlan{Mode: RestoreSession}
			case 3: // near the oldest end
				s.Restore = &RestorePlan{Mode: RestoreTimed, Due: s.At.Add(time.Hour)}
			}
			s.Location = []string{"北京", "上海"}[i%2]
		}))
	}
	h.Trim()
	// 30 unlocked, plus the locked newest and the two pending; the pending
	// i=3 survives at the old end where its unlocked neighbours are cut.
	if len(h.Entries) != 33 {
		t.Fatalf("kept %d records, want 30 unlocked + 1 locked + 2 pending", len(h.Entries))
	}
	if !h.Entries[0].Locked || h.Entries[len(h.Entries)-1].Restore == nil {
		t.Errorf("the locked newest or the pending oldest record was cut: first %+v last %+v", h.Entries[0], h.Entries[len(h.Entries)-1])
	}
	pending := h.Pending()
	if len(pending) != 2 {
		t.Errorf("pending = %d", len(pending))
	}
	locs := h.Locations()
	if len(locs) != 2 || locs[0] != "北京" || locs[1] != "上海" {
		t.Errorf("locations = %v", locs)
	}
	h.Keep = 5
	h.Trim()
	if len(h.Entries) != 8 {
		t.Errorf("keep 5: %d records", len(h.Entries))
	}
}

func TestRestorePlanTextsAndExpiry(t *testing.T) {
	now := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	s := snapshotAt(AdapterIdentity{GUID: "{G}"}, "10.0.0.1", now, nil)
	if s.Pending() || s.Expired(now) {
		t.Error("a record without a plan is pending or expired")
	}
	s.Restore = &RestorePlan{Mode: RestoreTimed, Minutes: 30, Due: now.Add(30 * time.Minute), Confirm: &ConfirmWindow{Seconds: 60, Due: now.Add(60 * time.Second)}}
	if !s.Pending() || s.Expired(now) {
		t.Error("a timed plan in its confirm window is not pending")
	}
	if got := s.Restore.DueText(now.Add(10 * time.Second)); got != "50 秒内未确认将恢复" {
		t.Errorf("confirm text = %q", got)
	}
	if got := s.Restore.DueText(now.Add(2 * time.Minute)); got != "28:00 后恢复" {
		t.Errorf("timed text = %q", got)
	}
	if got := (&RestorePlan{Mode: RestoreTimed, Due: now}).DueText(now); got != "已到期，即将恢复" {
		t.Errorf("expired text = %q", got)
	}
	if got := (&RestorePlan{Mode: RestoreSession}).DueText(now); got != "退出时恢复" {
		t.Errorf("session text = %q", got)
	}
	if got := (&RestorePlan{Mode: RestoreTimed, Due: now.Add(90 * time.Minute)}).DueText(now); got != "1:30:00 后恢复" {
		t.Errorf("hours text = %q", got)
	}
	if !s.Expired(now.Add(31*time.Minute)) || s.Expired(now.Add(29*time.Minute)) {
		t.Error("Expired")
	}
	if (&RestorePlan{Mode: RestoreSession}).Pending(now) != true {
		t.Error("a session plan is always pending while the app runs")
	}
	if RestoreTimed.String() != "限时" || RestoreSession.String() != "本次会话" || RestoreMode(0).String() != "永久" {
		t.Error("mode names")
	}
}
