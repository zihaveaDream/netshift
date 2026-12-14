package model

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

// bigHistory builds n entries over adapters, newest first, each with its own
// address so a query can pick one entry out.
func bigHistory(n int, adapters []string, base time.Time) DHCPHistory {
	h := DHCPHistory{Unlimited: true}
	for i := n - 1; i >= 0; i-- {
		e := leaseAt(adapters[i%len(adapters)], "10."+strconv.Itoa(i/256)+"."+strconv.Itoa(i%256)+".7", base.Add(time.Duration(i)*time.Second))
		e.AdapterType = "type-" + strconv.Itoa(i%7)
		e.MAC = fmt.Sprintf("02-1A-2B-3C-%02X-%02X", i/256, i%256)
		h.Entries = append(h.Entries, e)
	}
	return h
}

func TestDHCPHistoryFilterMatchesEveryField(t *testing.T) {
	// bigHistory appends the oldest first: Entries[0] is i = 2 (以太网,
	// 10.0.2.7), Entries[1] is i = 1 (WLAN, 10.0.1.7), Entries[2] is i = 0.
	h := bigHistory(3, []string{"以太网", "WLAN"}, time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local))
	rows := h.Filter("", "")
	if len(rows) != 3 || rows[0] != 0 || rows[2] != 2 {
		t.Fatalf("no filter = %v, want every index newest first", rows)
	}
	// Case-insensitive, trimmed, matched against any field.
	for q, want := range map[string][]int{
		"  WLAN ":             {1},
		"10.0.2.7":            {0},
		"type-1":              {1},
		"02-1a-2b-3c-00-01":   {1},
		"2026-12-02 10:00:02": {0},
		"nothing":             nil,
	} {
		got := h.Filter(q, "")
		if len(got) != len(want) {
			t.Errorf("Filter(%q) = %v, want %v", q, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("Filter(%q) = %v, want %v", q, got, want)
				break
			}
		}
	}
	// The adapter filter narrows, the query narrows further.
	if got := h.Filter("", "以太网"); len(got) != 2 || got[0] != 0 || got[1] != 2 {
		t.Errorf("adapter filter = %v", got)
	}
	if got := h.Filter("10.0.2.7", "以太网"); len(got) != 1 || got[0] != 0 {
		t.Errorf("adapter + query = %v", got)
	}
	if got := h.Filter("10.0.2.7", "WLAN"); len(got) != 0 {
		t.Errorf("adapter + query on the other adapter = %v", got)
	}
	// The search text is what the old UI built, lowercased.
	if got, want := strings.ToLower(h.Entries[1].SearchText()), strings.ToLower(strings.Join([]string{"WLAN", "type-1", "10.0.1.7", "255.255.255.0", "192.168.1.1", "223.5.5.5 114.114.114.114", "02-1A-2B-3C-00-01", "自动检测", "2026-12-02 10:00:01"}, " ")); got != want {
		t.Errorf("SearchText = %q, want %q", got, want)
	}
}

// TestDHCPHistoryFilterIsCachedUntilTheHistoryChanges checks the index: the
// same query hands back the same slice (no second scan), a changed query or
// adapter rescans, and every change to the entries, through the methods or by
// assigning Entries directly, drops the stale result.
func TestDHCPHistoryFilterIsCachedUntilTheHistoryChanges(t *testing.T) {
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	h := bigHistory(300, []string{"以太网", "WLAN", "VPN"}, base)
	first := h.Filter("wlan", "")
	again := h.Filter("wlan", "")
	if len(first) == 0 || &first[0] != &again[0] {
		t.Error("the same query was not answered from the cache")
	}
	if other := h.Filter("以太网", ""); &other[0] == &first[0] && len(other) != len(first) {
		t.Error("another query reused the first one's rows")
	}
	opts := h.Adapters()
	if len(opts) != 3 || opts[0] != "VPN" || opts[1] != "WLAN" || opts[2] != "以太网" {
		t.Errorf("adapters = %v, want the most recent first", opts)
	}
	// Record: the new entry is found, the old rows are not handed back.
	e := leaseAt("NEW", "172.16.0.9", base.Add(time.Hour))
	e.Source = "手动采集"
	if !h.Record(e, true) {
		t.Fatal("record refused")
	}
	if got := h.Filter("172.16.0.9", ""); len(got) != 1 || got[0] != 0 {
		t.Errorf("after Record: %v", got)
	}
	if opts := h.Adapters(); len(opts) != 4 || opts[0] != "NEW" {
		t.Errorf("adapters after Record = %v", opts)
	}
	// DeleteAt of the new top entry: the query finds nothing any more.
	h.DeleteAt(0)
	if got := h.Filter("172.16.0.9", ""); len(got) != 0 {
		t.Errorf("after DeleteAt the stale rows came back: %v", got)
	}
	// Direct assignment with the same length must not reuse the stale index.
	h2 := bigHistory(300, []string{"A", "B"}, base)
	if got := h2.Filter("wlan", ""); len(got) != 0 {
		t.Fatalf("precondition: %v", got)
	}
	h.Entries = h2.Entries
	if got := h.Filter("wlan", ""); len(got) != 0 {
		t.Errorf("after assigning other entries the old rows came back: %v", got)
	}
	if got := h.Filter("b", "B"); len(got) != 150 {
		t.Errorf("the new entries were not indexed: %d rows", len(got))
	}
	if opts := h.Adapters(); len(opts) != 2 || opts[0] != "B" || opts[1] != "A" {
		t.Errorf("adapters after assignment = %v", opts)
	}
	// Clear: nothing matches, no panic.
	h.Clear()
	if got := h.Filter("", ""); len(got) != 0 || len(h.Adapters()) != 0 {
		t.Errorf("after Clear: rows %v, adapters %v", got, h.Adapters())
	}
}

func TestDHCPHistoryLatestForAdapterFollowsChanges(t *testing.T) {
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	h := bigHistory(500, []string{"A", "B", "C"}, base)
	for _, ad := range []string{"A", "B", "C"} {
		latest, ok := h.LatestForAdapter(ad)
		if !ok || latest.Adapter != ad {
			t.Fatalf("latest of %s = %+v, %v", ad, latest, ok)
		}
		// The newest entry of the adapter is the one nearest the top.
		want := -1
		for i, e := range h.Entries {
			if e.Adapter == ad {
				want = i
				break
			}
		}
		if !latest.SameRecord(h.Entries[want]) {
			t.Errorf("latest of %s is entry %d, want %d", ad, indexOfEntry(t, h, latest), want)
		}
	}
	if _, ok := h.LatestForAdapter("D"); ok {
		t.Error("an unknown adapter has a latest entry")
	}
	// A new lease of A is its latest; the others are untouched.
	if !h.Record(leaseAt("A", "172.16.1.1", base.Add(2*time.Hour)), false) {
		t.Fatal("record refused")
	}
	if latest, _ := h.LatestForAdapter("A"); latest.IP != "172.16.1.1" {
		t.Errorf("latest of A after Record = %+v", latest)
	}
	if latest, _ := h.LatestForAdapter("B"); latest.IP != "10.1.243.7" {
		t.Errorf("latest of B moved: %+v", latest)
	}
	// Deleting A's newest entry makes its previous one the latest.
	h.DeleteAt(0)
	if latest, _ := h.LatestForAdapter("A"); latest.IP != "10.1.242.7" {
		t.Errorf("latest of A after DeleteAt = %+v", latest)
	}
	// A limit that cuts the whole tail leaves only the adapters still in the list.
	h.SetLimit(2, false)
	if len(h.Entries) != 2 {
		t.Fatalf("limit 2 left %d entries", len(h.Entries))
	}
	for _, ad := range []string{"A", "B", "C"} {
		latest, ok := h.LatestForAdapter(ad)
		want := false
		for _, e := range h.Entries {
			if e.Adapter == ad {
				want = true
			}
		}
		if ok != want || (ok && !latest.SameRecord(h.Entries[indexOfEntry(t, h, latest)])) {
			t.Errorf("after the cut: latest of %s = %+v, %v, want present %v", ad, latest, ok, want)
		}
	}
	// Direct assignment: the index follows.
	h.Entries = h2Entries(base)
	if latest, ok := h.LatestForAdapter("Z"); !ok || latest.IP != "10.9.9.9" {
		t.Errorf("latest of Z after assignment = %+v, %v", latest, ok)
	}
}

func h2Entries(base time.Time) []DHCPHistoryEntry {
	return []DHCPHistoryEntry{
		leaseAt("Z", "10.9.9.9", base),
		leaseAt("A", "10.9.9.8", base.Add(-time.Second)),
	}
}

func indexOfEntry(t *testing.T, h DHCPHistory, e DHCPHistoryEntry) int {
	t.Helper()
	for i, x := range h.Entries {
		if x.SameRecord(e) {
			return i
		}
	}
	t.Fatalf("entry %+v is not in the history", e)
	return -1
}

// TestDHCPHistoryRecordPrependBuffer checks the entries stay newest-first and
// complete while records pile up and the limit cuts the tail, across several
// reallocations of the front buffer, and after Entries was replaced by hand.
func TestDHCPHistoryRecordPrependBuffer(t *testing.T) {
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	h := NewDHCPHistory()
	var want []string
	for i := 0; i < 1000; i++ {
		ip := "10.1." + strconv.Itoa(i/256) + "." + strconv.Itoa(i%256)
		if !h.Record(leaseAt("以太网", ip, base.Add(time.Duration(i)*time.Second)), true) {
			t.Fatalf("record %d refused", i)
		}
		want = append([]string{ip}, want...)
		if len(want) > 50 {
			want = want[:50]
		}
		if len(h.Entries) != len(want) {
			t.Fatalf("after record %d: %d entries, want %d", i, len(h.Entries), len(want))
		}
		if i%97 == 0 {
			for j, ip := range want {
				if h.Entries[j].IP != ip {
					t.Fatalf("after record %d entry %d = %s, want %s", i, j, h.Entries[j].IP, ip)
				}
			}
		}
	}
	// Entries replaced by hand (as a loaded file is): the next record still
	// lands on top and nothing of the old buffer leaks in.
	h.Entries = h2Entries(base)
	if !h.Record(leaseAt("Q", "1.1.1.1", base.Add(time.Hour)), true) {
		t.Fatal("record after assignment refused")
	}
	if len(h.Entries) != 3 || h.Entries[0].IP != "1.1.1.1" || h.Entries[1].IP != "10.9.9.9" || h.Entries[2].IP != "10.9.9.8" {
		t.Errorf("after assignment and record: %+v", h.Entries)
	}
	// Trim reslices the buffer; the next record still works.
	h.SetLimit(1, false)
	h.Record(leaseAt("Q", "1.1.1.2", base.Add(2*time.Hour)), true)
	if len(h.Entries) != 1 || h.Entries[0].IP != "1.1.1.2" {
		t.Errorf("after trim and record: %+v", h.Entries)
	}
	// A clone shares no buffer with the original: recording into one leaves the other.
	c := h.Clone()
	c.Record(leaseAt("Q", "1.1.1.3", base.Add(3*time.Hour)), true)
	if len(h.Entries) != 1 || h.Entries[0].IP != "1.1.1.2" || c.Entries[0].IP != "1.1.1.3" {
		t.Errorf("clone shares state: %+v vs %+v", h.Entries, c.Entries)
	}
}

func TestDHCPHistorySameRecordFindDelete(t *testing.T) {
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	h := NewDHCPHistory()
	a := leaseAt("以太网", "192.168.1.33", base)
	a.DNS = []string{"223.5.5.5", "114.114.114.114"}
	b := a
	b.At = base.Add(time.Minute)
	b.Source = "手动采集"
	h.Record(a, true)
	h.Record(leaseAt("WLAN", "10.0.0.5", base), true)
	h.Record(b, true)
	// The same lease at another time, or with another source, is another record.
	if a.SameLease(b) != true || a.SameRecord(b) {
		t.Errorf("SameLease/SameRecord disagree on the two 以太网 records")
	}
	// A copy of a with the time read back from JSON (another location, the
	// same instant) is the same record.
	var fromJSON DHCPHistoryEntry
	fromJSON = a
	fromJSON.At, _ = time.Parse(time.RFC3339Nano, a.At.Format(time.RFC3339Nano))
	if !a.SameRecord(fromJSON) {
		t.Error("the same instant in another location is not the same record")
	}
	// Find locates a at the bottom of the list; Delete removes exactly it.
	i, ok := h.Find(a)
	if !ok || i != 2 {
		t.Fatalf("Find = %d, %v, want 2", i, ok)
	}
	if !h.Delete(fromJSON) || len(h.Entries) != 2 || h.Entries[0].Source != "手动采集" || h.Entries[1].Adapter != "WLAN" {
		t.Errorf("after Delete: %+v", h.Entries)
	}
	// What is gone is not found, and Delete says so.
	if _, ok := h.Find(a); ok {
		t.Error("the deleted record is still found")
	}
	if h.Delete(a) || len(h.Entries) != 2 {
		t.Error("Delete removed something for a record that is gone")
	}
	// Any field decides: DNS order, mask, type, MAC.
	for name, change := range map[string]func(*DHCPHistoryEntry){
		"dns":     func(e *DHCPHistoryEntry) { e.DNS = []string{"114.114.114.114", "223.5.5.5"} },
		"mask":    func(e *DHCPHistoryEntry) { e.Mask = "255.255.0.0" },
		"type":    func(e *DHCPHistoryEntry) { e.AdapterType = "Wi-Fi" },
		"mac":     func(e *DHCPHistoryEntry) { e.MAC = "00-11-22-33-44-55" },
		"adapter": func(e *DHCPHistoryEntry) { e.Adapter = "以太网 2" },
		"source":  func(e *DHCPHistoryEntry) { e.Source = "快照回退" },
	} {
		e := h.Entries[0]
		change(&e)
		if h.Entries[0].SameRecord(e) {
			t.Errorf("a changed %s is still the same record", name)
		}
		if _, ok := h.Find(e); ok {
			t.Errorf("a changed %s was found in the history", name)
		}
	}
	// The key is stable text for widget keys: the same record, the same key.
	if a.Key() != fromJSON.Key() || !strings.Contains(a.Key(), "192.168.1.33") {
		t.Errorf("Key = %q vs %q", a.Key(), fromJSON.Key())
	}
}

func BenchmarkDHCPHistoryRecord(b *testing.B) {
	for _, tc := range []struct {
		name string
		n    int
	}{{"Limit50", 50}, {"Unlimited10000", 10000}} {
		b.Run(tc.name, func(b *testing.B) {
			h := DHCPHistory{Unlimited: tc.n > 50}
			base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
			for i := 0; i < tc.n; i++ {
				h.Record(leaseAt("以太网", "10.0."+strconv.Itoa(i/256)+"."+strconv.Itoa(i%256), base.Add(time.Duration(i)*time.Second)), true)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				h.Record(leaseAt("以太网", "192.168.1."+strconv.Itoa(i%250+1), base.Add(time.Duration(tc.n+i)*time.Second)), false)
			}
			if len(h.Entries) > tc.n && tc.n == 50 {
				b.Fatalf("limit 50 grew to %d", len(h.Entries))
			}
		})
	}
}

// BenchmarkDHCPHistorySearch10000 measures the search over 10000 entries:
// Index is the one-time normalization after a change, Query a query typed
// against the warm index, FirstFilter the first query after a change.
func BenchmarkDHCPHistorySearch10000(b *testing.B) {
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	h := bigHistory(10000, []string{"以太网", "WLAN", "VPN", "以太网 2", "Wi-Fi"}, base)
	b.Run("Index", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			h.invalidate()
			h.Filter("wlan", "")
		}
	})
	b.Run("Query", func(b *testing.B) {
		h.Filter("wlan", "")
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if got := h.Filter("10.1.", "以太网"); len(got) == 0 {
				b.Fatal("no rows")
			}
		}
	})
	b.Run("FirstQuery", func(b *testing.B) {
		// Every iteration asks something new, so each scans the index.
		queries := make([]string, 200)
		for i := range queries {
			queries[i] = "10.1." + strconv.Itoa(i) + "."
		}
		h.Filter("warm", "")
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			h.Filter(queries[(i+1)%len(queries)], "")
		}
	})
	b.Run("NoMatch", func(b *testing.B) {
		h.Filter("wlan", "")
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if got := h.Filter("zzz-not-there", ""); len(got) != 0 {
				b.Fatal("rows")
			}
		}
	})
}
