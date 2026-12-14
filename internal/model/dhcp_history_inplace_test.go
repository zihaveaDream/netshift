package model

import (
	"strconv"
	"testing"
	"time"
)

// TestDHCPHistoryCachesFollowInPlaceEdits checks the caches against edits
// made to Entries directly, in place, after they were built: a renamed
// adapter, a changed mask, gateway, DNS, address or source, a replaced
// record, and a whole slice swapped for one with the same ends. Every cache
// (filter, adapter options, latest lease) must answer for the entries as
// they are now, without anyone invalidating anything.
func TestDHCPHistoryCachesFollowInPlaceEdits(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	h := bigHistory(300, []string{"A", "B", "C"}, base)
	// Warm every cache on the original content.
	if rows := h.Filter("warm", ""); len(rows) != 0 {
		t.Fatalf("precondition: %v", rows)
	}
	h.Adapters()
	h.LatestForAdapter("A")
	for _, q := range []string{"renamed", "255.255.0.0", "1.1.1.1", "10.99.99.99", "10.7.7.7", "来源x", "zzz"} {
		if rows := h.Filter(q, ""); len(rows) != 0 {
			t.Fatalf("precondition: %q matched %v", q, rows)
		}
	}
	// An adapter renamed in place: found by the search, offered in the
	// options, and its latest lease is the renamed entry.
	old := h.Entries[5].Adapter
	h.Entries[5].Adapter = "RENAMED"
	if rows := h.Filter("renamed", ""); len(rows) != 1 || rows[0] != 5 {
		t.Errorf("after the rename Filter = %v, want [5]", rows)
	}
	found := false
	for _, ad := range h.Adapters() {
		found = found || ad == "RENAMED"
	}
	if !found {
		t.Errorf("options after the rename = %v", h.Adapters())
	}
	if latest, ok := h.LatestForAdapter("RENAMED"); !ok || !latest.SameRecord(h.Entries[5]) {
		t.Errorf("latest of RENAMED = %+v, %v", latest, ok)
	}
	if _, ok := h.LatestForAdapter(old); !ok {
		t.Errorf("%s lost its latest entry although other entries of it remain", old)
	}
	// Record compares against the corrected latest: the renamed entry's
	// lease, offered again, is the latest one and adds nothing.
	e := h.Entries[5]
	e.At = base.Add(time.Hour)
	if h.Record(e, false) {
		t.Error("Record did not see the renamed entry as the adapter's latest lease")
	}
	// Field edits in place: each value is found where it now is, and the
	// old value is gone from the search text.
	h.Entries[7].Mask = "255.255.0.0"
	h.Entries[9].DNS = []string{"1.1.1.1"}
	h.Entries[0].IP = "10.99.99.99"
	h.Entries[11].Gateway = "10.7.7.7"
	h.Entries[12].Source = "来源X"
	for q, want := range map[string]int{"255.255.0.0": 7, "1.1.1.1": 9, "10.99.99.99": 0, "10.7.7.7": 11, "来源x": 12} {
		if rows := h.Filter(q, ""); len(rows) != 1 || rows[0] != want {
			t.Errorf("Filter(%q) = %v, want [%d]", q, rows, want)
		}
	}
	if rows := h.Filter("223.5.5.5 114.114.114.114", ""); len(rows) != 299 {
		t.Errorf("the old DNS of entry 9 is still matched by %d entries", len(rows))
	}
	// A memoized empty result does not survive the edit that fills it.
	h.Entries[20].AdapterType = "zzz"
	if rows := h.Filter("zzz", ""); len(rows) != 1 || rows[0] != 20 {
		t.Errorf("Filter(zzz) after the edit = %v, want [20]", rows)
	}
	// The whole slice swapped for one with the same ends and another middle.
	other := bigHistory(300, []string{"A", "B", "C"}, base)
	other.Entries[100].IP = "10.8.8.8"
	h.Entries = other.Entries
	if rows := h.Filter("10.8.8.8", ""); len(rows) != 1 || rows[0] != 100 {
		t.Errorf("after the swap Filter(10.8.8.8) = %v, want [100]", rows)
	}
	if rows := h.Filter("zzz", ""); len(rows) != 0 {
		t.Errorf("after the swap the old zzz entry is still found: %v", rows)
	}
	checkLatest := func() {
		t.Helper()
		for _, ad := range h.Adapters() {
			want := -1
			for i, e := range h.Entries {
				if e.Adapter == ad {
					want = i
					break
				}
			}
			if latest, ok := h.LatestForAdapter(ad); !ok || !latest.SameRecord(h.Entries[want]) {
				t.Errorf("latest of %s = %+v, %v, want entry %d", ad, latest, ok, want)
			}
		}
	}
	checkLatest()
	// The controlled path still works after the rebuild.
	if !h.Record(leaseAt("A", "172.16.0.1", base.Add(2*time.Hour)), false) {
		t.Fatal("record after the swap refused")
	}
	if rows := h.Filter("172.16.0.1", ""); len(rows) != 1 || rows[0] != 0 {
		t.Errorf("after the record Filter = %v", rows)
	}
	h.DeleteAt(0)
	if rows := h.Filter("172.16.0.1", ""); len(rows) != 0 {
		t.Errorf("after the delete Filter = %v", rows)
	}
	checkLatest()
}

// TestDHCPHistoryRestoreUndoesRecord checks Restore: the entries handed
// out before a Record put back after it give the old list again, the caches
// follow, and the history keeps working.
func TestDHCPHistoryRestoreUndoesRecord(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	h := NewDHCPHistory()
	for i := 0; i < 50; i++ {
		h.Record(leaseAt("以太网", "10.0.0."+strconv.Itoa(i), base.Add(time.Duration(i)*time.Second)), true)
	}
	h.Filter("10.0.0.49", "")
	h.LatestForAdapter("以太网")
	before := h.Entries
	if !h.Record(leaseAt("以太网", "10.0.0.200", base.Add(time.Hour)), true) {
		t.Fatal("record refused")
	}
	if len(h.Entries) != 50 || h.Entries[0].IP != "10.0.0.200" || h.Entries[49].IP != "10.0.0.1" {
		t.Fatalf("after the record: %d entries, top %s, bottom %s", len(h.Entries), h.Entries[0].IP, h.Entries[49].IP)
	}
	h.Restore(before)
	if len(h.Entries) != 50 || h.Entries[0].IP != "10.0.0.49" || h.Entries[49].IP != "10.0.0.0" {
		t.Fatalf("after Restore: %d entries, top %s, bottom %s", len(h.Entries), h.Entries[0].IP, h.Entries[49].IP)
	}
	if rows := h.Filter("10.0.0.200", ""); len(rows) != 0 {
		t.Errorf("the undone record is still found: %v", rows)
	}
	if latest, _ := h.LatestForAdapter("以太网"); latest.IP != "10.0.0.49" {
		t.Errorf("latest after Restore = %+v", latest)
	}
	// Recording again works, on top of the restored list, and so does a
	// later Record after a rebuffer.
	if !h.Record(leaseAt("以太网", "10.0.0.201", base.Add(2*time.Hour)), true) || h.Entries[0].IP != "10.0.0.201" || h.Entries[1].IP != "10.0.0.49" {
		t.Errorf("record after Restore: %+v", h.Entries[:2])
	}
	// Restore with a slice that is not the one handed out is still just a
	// replacement: the caches follow the content.
	h.Restore([]DHCPHistoryEntry{leaseAt("X", "1.1.1.1", base)})
	if len(h.Entries) != 1 || len(h.Filter("1.1.1.1", "")) != 1 {
		t.Errorf("Restore of another slice: %+v, rows %v", h.Entries, h.Filter("1.1.1.1", ""))
	}
}

func TestSameHistoryContent(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	a := bigHistory(5, []string{"A", "B"}, base)
	b := bigHistory(5, []string{"A", "B"}, base)
	if !SameHistoryContent(a, b) {
		t.Error("two equal histories are not the same content")
	}
	c := a.Clone()
	c.Entries[2].DNS[0] = "9.9.9.9"
	if SameHistoryContent(a, c) {
		t.Error("a DNS edit in place made no difference")
	}
	c = a.Clone()
	c.Entries[2].Mask = "255.0.0.0"
	if SameHistoryContent(a, c) {
		t.Error("a mask edit in place made no difference")
	}
	c = a.Clone()
	c.Limit = 99
	if SameHistoryContent(a, c) {
		t.Error("a limit change made no difference")
	}
	c = a.Clone()
	c.Unlimited = !a.Unlimited
	if SameHistoryContent(a, c) {
		t.Error("unlimited made no difference")
	}
	c = a.Clone()
	c.Entries = c.Entries[:4]
	if SameHistoryContent(a, c) {
		t.Error("a dropped entry made no difference")
	}
	var zero, zero2 DHCPHistory
	if !SameHistoryContent(zero, zero2) {
		t.Error("two empty histories differ")
	}
}
