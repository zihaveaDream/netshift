package model

import (
	"strings"
	"testing"
	"time"
)

func leaseAt(adapter, ip string, at time.Time) DHCPHistoryEntry {
	return DHCPHistoryEntry{
		At:      at,
		Adapter: adapter,
		IP:      ip,
		Mask:    "255.255.255.0",
		Gateway: "192.168.1.1",
		DNS:     []string{"223.5.5.5", "114.114.114.114"},
		Source:  "自动检测",
	}
}

func TestDHCPHistoryDefaultLimit(t *testing.T) {
	h := NewDHCPHistory()
	if h.Limit != DefaultDHCPHistoryLimit || DefaultDHCPHistoryLimit != 50 {
		t.Fatalf("default limit = %d, want 50", h.Limit)
	}
	if h.Unlimited || len(h.Entries) != 0 {
		t.Errorf("a new history is not empty and limited: %+v", h)
	}
	if got := h.EffectiveLimit(); got != 50 {
		t.Errorf("EffectiveLimit() = %d, want 50", got)
	}
	// The zero value normalizes to the same defaults.
	var zero DHCPHistory
	zero.Normalize()
	if zero.Limit != 50 || zero.EffectiveLimit() != 50 {
		t.Errorf("zero value after Normalize = %+v, effective %d", zero, zero.EffectiveLimit())
	}
}

func TestDHCPHistoryTrimsToLimitNewestFirst(t *testing.T) {
	h := NewDHCPHistory()
	base := time.Date(2026, 12, 1, 8, 0, 0, 0, time.Local)
	for i := 0; i < 60; i++ {
		e := leaseAt("以太网", "192.168.1.33", base.Add(time.Duration(i)*time.Minute))
		e.IP = "192.168.1." + string(rune('0'+i/10)) + string(rune('0'+i%10))
		if !h.Record(e, true) {
			t.Fatalf("record %d was not added", i)
		}
	}
	if len(h.Entries) != 50 {
		t.Fatalf("kept %d entries, want 50", len(h.Entries))
	}
	// The newest (i = 59) is first and the oldest 10 are gone.
	if h.Entries[0].IP != "192.168.1.59" || h.Entries[49].IP != "192.168.1.10" {
		t.Errorf("order/trim wrong: first %s last %s", h.Entries[0].IP, h.Entries[49].IP)
	}
}

func TestDHCPHistorySetLimit(t *testing.T) {
	h := NewDHCPHistory()
	// A larger limit has no cap.
	for _, big := range []int{200, 1000, 10000, 1 << 20} {
		if err := h.SetLimit(big, false); err != nil {
			t.Fatalf("SetLimit(%d) rejected: %v", big, err)
		}
		if h.Limit != big || h.EffectiveLimit() != big || h.Unlimited {
			t.Errorf("SetLimit(%d) left %+v", big, h)
		}
	}
	// A smaller limit cuts at once.
	for i := 0; i < 30; i++ {
		e := leaseAt("以太网", "192.168.1.33", time.Now())
		e.IP = "10.0.0." + string(rune('0'+i/10)) + string(rune('0'+i%10))
		h.Record(e, true)
	}
	if err := h.SetLimit(10, false); err != nil {
		t.Fatal(err)
	}
	if len(h.Entries) != 10 {
		t.Errorf("after lowering the limit %d entries remain, want 10", len(h.Entries))
	}
	// Unlimited never cuts, and the limit is kept for later.
	if err := h.SetLimit(0, true); err != nil {
		t.Fatal(err)
	}
	if !h.Unlimited || h.Limit != 10 || h.EffectiveLimit() != 0 {
		t.Errorf("unlimited state = %+v, effective %d", h, h.EffectiveLimit())
	}
	for i := 0; i < 80; i++ {
		e := leaseAt("以太网", "192.168.1.33", time.Now())
		e.IP = "172.16." + string(rune('0'+i/10)) + string(rune('0'+i%10)) + ".5"
		h.Record(e, true)
	}
	if len(h.Entries) != 90 {
		t.Errorf("unlimited history holds %d entries, want 90 (never cut)", len(h.Entries))
	}
	// Back to limited: cut to the limit again.
	if err := h.SetLimit(10, false); err != nil {
		t.Fatal(err)
	}
	if len(h.Entries) != 10 || h.Unlimited {
		t.Errorf("back to limited: %d entries, unlimited=%v", len(h.Entries), h.Unlimited)
	}
	// Invalid limits are refused and change nothing.
	for _, bad := range []int{0, -1, -100} {
		if err := h.SetLimit(bad, false); err == nil || !strings.Contains(err.Error(), "大于 0") {
			t.Errorf("SetLimit(%d) = %v, want the 大于 0 error", bad, err)
		}
	}
	if h.Limit != 10 || h.Unlimited {
		t.Errorf("a refused limit changed the history: %+v", h)
	}
	// Unlimited on a history without a limit gives it the default, so
	// cancelling 无限制 has a number to return to.
	var zero DHCPHistory
	if err := zero.SetLimit(0, true); err != nil {
		t.Fatal(err)
	}
	if !zero.Unlimited || zero.Limit != 50 || zero.EffectiveLimit() != 0 {
		t.Errorf("unlimited zero value = %+v, effective %d", zero, zero.EffectiveLimit())
	}
}

func TestDHCPHistoryNormalizeDropsEmptyEntries(t *testing.T) {
	h := DHCPHistory{Limit: 3, Entries: []DHCPHistoryEntry{
		{Adapter: "以太网", IP: "192.168.1.33"},
		{Adapter: "以太网", IP: "   "},
		{Adapter: "WLAN", IP: "192.168.10.25"},
		{Adapter: "WLAN"},
	}}
	h.Normalize()
	if h.Limit != 3 || len(h.Entries) != 2 {
		t.Fatalf("Normalize left %+v", h)
	}
	if h.Entries[0].IP != "192.168.1.33" || h.Entries[1].Adapter != "WLAN" {
		t.Errorf("entries = %+v", h.Entries)
	}
	// An unlimited history with limit 0 stays unlimited.
	u := DHCPHistory{Unlimited: true, Entries: []DHCPHistoryEntry{{Adapter: "以太网", IP: "x"}}}
	u.Normalize()
	if !u.Unlimited || u.EffectiveLimit() != 0 {
		t.Errorf("unlimited history changed by Normalize: %+v", u)
	}
}

func TestDHCPHistoryRecordDedupPerAdapter(t *testing.T) {
	h := NewDHCPHistory()
	now := time.Now()
	eth := leaseAt("以太网", "192.168.1.33", now)
	if !h.Record(eth, false) {
		t.Fatal("the first lease was not recorded")
	}
	// The same lease again, as a refresh or restart would see it: nothing.
	for i := 0; i < 5; i++ {
		again := eth
		again.At = now.Add(time.Duration(i+1) * time.Minute)
		again.Source = "自动检测"
		if h.Record(again, false) {
			t.Fatalf("identical lease %d recorded again", i)
		}
	}
	// Another adapter's lease is compared against its own newest entry only.
	wlan := leaseAt("WLAN", "192.168.10.25", now)
	wlan.MAC = "021A2B3C4D5F"
	if !h.Record(wlan, false) {
		t.Fatal("the other adapter's lease was not recorded")
	}
	if h.Record(eth, false) {
		t.Fatal("ethernet's unchanged lease was recorded once WLAN appeared")
	}
	if len(h.Entries) != 2 || h.Entries[0].Adapter != "WLAN" {
		t.Fatalf("entries = %+v, want WLAN on top of 以太网", h.Entries)
	}
	// Any change of the lease is a new entry.
	for name, change := range map[string]func(*DHCPHistoryEntry){
		"ip":      func(e *DHCPHistoryEntry) { e.IP = "192.168.1.34" },
		"gateway": func(e *DHCPHistoryEntry) { e.Gateway = "192.168.1.254" },
		"dns":     func(e *DHCPHistoryEntry) { e.DNS = []string{"223.5.5.5"} },
		"mask":    func(e *DHCPHistoryEntry) { e.Mask = "255.255.0.0" },
	} {
		before := len(h.Entries)
		e := leaseAt("以太网", "192.168.1.33", now)
		change(&e)
		if !h.Record(e, false) {
			t.Errorf("a changed %s was not recorded", name)
		}
		if len(h.Entries) != before+1 {
			t.Fatalf("changed %s: %d entries, want %d", name, len(h.Entries), before+1)
		}
		// And now it is the latest: repeating it adds nothing.
		if h.Record(e, false) {
			t.Errorf("the changed %s lease was recorded twice", name)
		}
	}
	// force records the lease even when it is the latest one.
	latest, _ := h.LatestForAdapter("以太网")
	before := len(h.Entries)
	if !h.Record(latest, true) {
		t.Fatal("force did not record the same lease")
	}
	if len(h.Entries) != before+1 {
		t.Errorf("force: %d entries, want %d", len(h.Entries), before+1)
	}
}

func TestDHCPHistoryRecordIgnoresWhitespaceAndMACCase(t *testing.T) {
	h := NewDHCPHistory()
	base := DHCPHistoryEntry{Adapter: " 以太网 ", IP: " 192.168.1.33 ", Mask: " 255.255.255.0 ",
		Gateway: " 192.168.1.1 ", DNS: []string{" 223.5.5.5 ", "", "114.114.114.114 "}, MAC: "aa-bb-cc-dd-ee-ff"}
	if !h.Record(base, false) {
		t.Fatal("first lease not recorded")
	}
	got := h.Entries[0]
	if got.Adapter != "以太网" || got.IP != "192.168.1.33" || got.Mask != "255.255.255.0" || got.Gateway != "192.168.1.1" {
		t.Errorf("fields were not trimmed: %+v", got)
	}
	if strings.Join(got.DNS, "|") != "223.5.5.5|114.114.114.114" {
		t.Errorf("DNS = %v, want trimmed and without the empty server", got.DNS)
	}
	// The same lease in another spelling is the same lease.
	same := base
	same.MAC = "AA-BB-CC-DD-EE-FF"
	if h.Record(same, false) {
		t.Error("the same lease with another MAC case was recorded again")
	}
	// A different MAC (when both have one) is a different lease.
	other := base
	other.MAC = "00-11-22-33-44-55"
	if !h.Record(other, false) {
		t.Error("a different MAC should be a new lease")
	}
	// Without a MAC on either side the MAC does not decide.
	noMAC := base
	noMAC.MAC = ""
	if h.Record(noMAC, false) {
		t.Error("an entry without a MAC should match the latest one that has one")
	}
}

func TestDHCPHistoryRecordFillsTimeAndCopiesDNS(t *testing.T) {
	h := NewDHCPHistory()
	dns := []string{"223.5.5.5"}
	e := DHCPHistoryEntry{Adapter: "以太网", IP: "192.168.1.33", DNS: dns}
	if !h.Record(e, false) {
		t.Fatal("not recorded")
	}
	if h.Entries[0].At.IsZero() {
		t.Error("Record left the time zero")
	}
	dns[0] = "8.8.8.8"
	if h.Entries[0].DNS[0] != "223.5.5.5" {
		t.Errorf("the entry shares the caller's DNS slice: %v", h.Entries[0].DNS)
	}
	// The caller's entry is not modified either: Record trims and copies.
	if e.DNS[0] != "8.8.8.8" {
		t.Error("Record changed the caller's entry")
	}
}

func TestDHCPHistoryRecordRejectsIncomplete(t *testing.T) {
	h := NewDHCPHistory()
	for i, e := range []DHCPHistoryEntry{
		{Adapter: "以太网"},
		{IP: "192.168.1.33"},
		{Adapter: "  ", IP: "192.168.1.33"},
		{Adapter: "以太网", IP: "  "},
	} {
		if h.Record(e, true) {
			t.Errorf("entry %d without adapter or address was recorded", i)
		}
	}
	if len(h.Entries) != 0 {
		t.Errorf("entries = %+v", h.Entries)
	}
}

func TestDHCPHistoryLatestDeleteAndClear(t *testing.T) {
	h := NewDHCPHistory()
	now := time.Now()
	h.Record(leaseAt("以太网", "192.168.1.33", now), true)
	h.Record(leaseAt("WLAN", "192.168.10.25", now), true)
	h.Record(leaseAt("以太网", "192.168.1.34", now), true)
	latest, ok := h.LatestForAdapter("以太网")
	if !ok || latest.IP != "192.168.1.34" {
		t.Errorf("latest of 以太网 = %+v, %v", latest, ok)
	}
	if _, ok := h.LatestForAdapter("未记录"); ok {
		t.Error("an unknown adapter has a latest entry")
	}
	if h.DeleteAt(3) || h.DeleteAt(-1) {
		t.Error("DeleteAt accepted an index out of range")
	}
	// Index 0 is the newest 以太网 lease; WLAN becomes the top entry.
	if !h.DeleteAt(0) || len(h.Entries) != 2 || h.Entries[0].Adapter != "WLAN" {
		t.Errorf("DeleteAt(0) left %+v", h.Entries)
	}
	latest, ok = h.LatestForAdapter("以太网")
	if !ok || latest.IP != "192.168.1.33" {
		t.Errorf("after deleting the newest, latest of 以太网 = %+v", latest)
	}
	h.SetLimit(7, false)
	h.Clear()
	if len(h.Entries) != 0 || h.Limit != 7 || h.Unlimited {
		t.Errorf("Clear changed the limit settings: %+v", h)
	}
}

func TestDHCPHistoryClone(t *testing.T) {
	h := NewDHCPHistory()
	h.Record(leaseAt("以太网", "192.168.1.33", time.Now()), true)
	c := h.Clone()
	c.Entries[0].DNS[0] = "8.8.8.8"
	c.Entries[0].IP = "10.0.0.1"
	if h.Entries[0].DNS[0] != "223.5.5.5" || h.Entries[0].IP != "192.168.1.33" {
		t.Errorf("Clone shares slices with the original: %+v vs %+v", h.Entries[0], c.Entries[0])
	}
	empty := DHCPHistory{}.Clone()
	if empty.Entries != nil {
		t.Errorf("an empty clone has entries %v", empty.Entries)
	}
}

func TestDHCPHistoryLimitText(t *testing.T) {
	if got := (DHCPHistory{Unlimited: true, Limit: 200}).LimitText(); got != "200" {
		t.Errorf("LimitText with a stored limit = %q, want 200", got)
	}
	if got := (DHCPHistory{Unlimited: true}).LimitText(); got != "50" {
		t.Errorf("LimitText without a stored limit = %q, want 50", got)
	}
}
