package model

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func guidLease(guid, adapter, ip string, at time.Time) DHCPHistoryEntry {
	e := leaseAt(adapter, ip, at)
	e.GUID = guid
	return e
}

// TestDHCPHistoryGUIDIdentityRenameAndReplacement covers the GUID identity:
// a renamed adapter (same GUID, new name) stays one identity whose new record
// inherits the configuration's first time and count, the filter follows the
// GUID to the older records, and a replacement adapter reusing the old name
// with another GUID neither dedupes against nor merges with the old one.
func TestDHCPHistoryGUIDIdentityRenameAndReplacement(t *testing.T) {
	h := NewDHCPHistory()
	h.SetLimit(0, true)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	if !h.Record(guidLease("G-OLD", "以太网", "10.0.0.5", base), false) {
		t.Fatal("first lease not recorded")
	}
	// Passive refreshes of the same lease never add and never raise the count.
	for i := 1; i <= 5; i++ {
		if h.Record(guidLease("G-OLD", "以太网", "10.0.0.5", base.Add(time.Duration(i)*time.Minute)), false) {
			t.Fatalf("passive refresh %d added a record", i)
		}
	}
	if len(h.Entries) != 1 || h.Entries[0].EffectiveCount() != 1 {
		t.Fatalf("after refreshes: %+v", h.Entries)
	}
	// Rename: same GUID, new name, same lease. The old record's GUID still
	// associates it with the adapter; the new record is a new audit entry
	// under the new name, inheriting the configuration's first time/count.
	if !h.Record(guidLease("G-OLD", "以太网 2", "10.0.0.5", base.Add(10*time.Minute)), false) {
		t.Fatal("renamed adapter's lease was not recorded")
	}
	top := h.Entries[0]
	if top.Adapter != "以太网 2" || top.GUID != "G-OLD" {
		t.Errorf("renamed record = %+v", top)
	}
	if !top.EffectiveFirstAt().Equal(base) || top.EffectiveCount() != 2 {
		t.Errorf("renamed record summary = first %v count %d, want %v and 2", top.EffectiveFirstAt(), top.EffectiveCount(), base)
	}
	// Adapters lists the newest name once; the filter under that name finds
	// the renamed record and the old record of the same GUID.
	ads := h.Adapters()
	if len(ads) != 1 || ads[0] != "以太网 2" {
		t.Errorf("Adapters after rename = %v, want [以太网 2]", ads)
	}
	if rows := h.Filter("", "以太网 2"); len(rows) != 2 || rows[0] != 0 || rows[1] != 1 {
		t.Errorf("filter under the new name = %v, want [0 1]", rows)
	}
	// Merged view: the two names are one configuration (same GUID and lease).
	rows := h.Filter("", "")
	groups := h.MergeConfigs(rows)
	if len(groups) != 1 {
		t.Fatalf("merged groups = %d: %+v", len(groups), groups)
	}
	g := groups[0]
	if g.Count != 2 || len(g.Indices) != 2 || g.Entry.Adapter != "以太网 2" ||
		!g.FirstAt.Equal(base) || !g.LastAt.Equal(base.Add(10*time.Minute)) {
		t.Errorf("merged group = %+v", g)
	}
	// Same-name replacement: another adapter, same name, another GUID. Its
	// lease is not deduped against the old one and does not merge with it.
	rep := guidLease("G-NEW", "以太网 2", "10.0.0.5", base.Add(20*time.Minute))
	if !h.Record(rep, false) {
		t.Fatal("replacement adapter's lease was not recorded")
	}
	top = h.Entries[0]
	if top.GUID != "G-NEW" || top.EffectiveCount() != 1 || !top.EffectiveFirstAt().Equal(rep.At) {
		t.Errorf("replacement record inherited the old adapter's summary: %+v", top)
	}
	groups = h.MergeConfigs(h.Filter("", ""))
	if len(groups) != 2 {
		t.Fatalf("same-name replacement merged with the old adapter: %d groups", len(groups))
	}
	// The filter by that name resolves to the newest identity (G-NEW) only.
	if rows := h.Filter("", "以太网 2"); len(rows) != 1 || rows[0] != 0 {
		t.Errorf("filter after replacement = %v, want [0]", rows)
	}
}

// TestDHCPHistoryLegacyRecordsAssociateByName checks old records without a
// GUID: they keep working, count as one acquisition each, and associate with
// the adapter of the same name.
func TestDHCPHistoryLegacyRecordsAssociateByName(t *testing.T) {
	h := NewDHCPHistory()
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	old := leaseAt("以太网", "10.0.0.9", base)
	if !h.Record(old, false) {
		t.Fatal("old lease not recorded")
	}
	stored := h.Entries[0]
	if !stored.EffectiveFirstAt().Equal(base) || !stored.EffectiveLastAt().Equal(base) || stored.EffectiveCount() != 1 {
		t.Errorf("legacy summary = %v %v %d", stored.EffectiveFirstAt(), stored.EffectiveLastAt(), stored.EffectiveCount())
	}
	// An unchanged lease from the adapter (now carrying a GUID) is the same
	// lease by name and adds nothing.
	withGUID := guidLease("G-X", "以太网", "10.0.0.9", base.Add(time.Minute))
	if h.Record(withGUID, false) {
		t.Error("legacy lease was recorded again under the same name")
	}
	// A forced re-acquisition inherits the legacy record's first time.
	if !h.Record(guidLease("G-X", "以太网", "10.0.0.9", base.Add(2*time.Minute)), true) {
		t.Fatal("forced re-acquisition not recorded")
	}
	if top := h.Entries[0]; top.EffectiveCount() != 2 || !top.EffectiveFirstAt().Equal(base) {
		t.Errorf("forced after legacy: first %v count %d", top.EffectiveFirstAt(), top.EffectiveCount())
	}
	groups := h.MergeConfigs(h.Filter("", ""))
	if len(groups) != 1 || groups[0].Count != 2 {
		t.Errorf("legacy and new records did not merge: %+v", groups)
	}
}

// TestDHCPHistoryFavoritesSurviveTrimming checks favorites are never cut: the
// limit counts the other records, so a favorite stays when limit shrinks, new
// records arrive and 无限制 is turned off again.
func TestDHCPHistoryFavoritesSurviveTrimming(t *testing.T) {
	h := NewDHCPHistory()
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	for i := 0; i < 8; i++ {
		e := leaseAt("以太网", "10.0.0."+string(rune('0'+i)), base.Add(time.Duration(i)*time.Minute))
		h.Record(e, true)
	}
	// Mark the oldest record (index 7) as a favorite; it would be the first cut.
	fav := h.Entries[7]
	if !h.SetFavorite(fav, true) {
		t.Fatal("favorite not set")
	}
	if err := h.SetLimit(3, false); err != nil {
		t.Fatal(err)
	}
	// 3 newest non-favorites plus the favorite.
	if len(h.Entries) != 4 {
		t.Fatalf("kept %d entries, want 3 + favorite: %+v", len(h.Entries), h.Entries)
	}
	found := false
	for _, e := range h.Entries {
		if e.SameRecord(fav) && e.Favorite {
			found = true
		}
	}
	if !found {
		t.Errorf("the favorite was cut: %+v", h.Entries)
	}
	// New records trim normal entries but never the favorite.
	for i := 0; i < 10; i++ {
		h.Record(leaseAt("WLAN", "10.1.0."+string(rune('0'+i)), base.Add(time.Hour+time.Duration(i)*time.Minute)), true)
	}
	found = false
	normal := 0
	for _, e := range h.Entries {
		if e.Favorite {
			found = true
		} else {
			normal++
		}
	}
	if !found || normal != 3 {
		t.Errorf("after more records: favorite %v, normal %d, entries %+v", found, normal, h.Entries)
	}
	// The caches agree with the trimmed list.
	if rows := h.Filter("10.0.0.7", ""); len(rows) != 0 {
		t.Errorf("a cut entry is still found: %v", rows)
	}
	if rows := h.Filter("10.1.0.9", ""); len(rows) != 1 || rows[0] != 0 {
		t.Errorf("newest entry not found after trim: %v", rows)
	}
	if _, ok := h.LatestForAdapter("WLAN"); !ok {
		t.Error("latest of WLAN missing after trim")
	}
	// Clearing favorites lets the next trim cut normally.
	if !h.SetFavorite(fav, false) {
		t.Fatal("favorite not cleared")
	}
	if err := h.SetLimit(2, false); err != nil {
		t.Fatal(err)
	}
	if len(h.Entries) != 2 {
		t.Errorf("after clearing the favorite: %d entries, want 2", len(h.Entries))
	}
}

// TestDHCPHistoryNewFieldsRoundTripAndCompat checks the optional fields
// survive JSON, old JSON without them still loads, and the search covers them
// while an old record's search text stays what it was.
func TestDHCPHistoryNewFieldsRoundTripAndCompat(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	h := NewDHCPHistory()
	e := guidLease("G-1", "以太网", "10.2.3.4", base)
	e.Server = "192.168.1.254"
	e.ExpiresAt = base.Add(24 * time.Hour)
	e.Note = "会议室临时地址"
	e.DNS = []string{"223.5.5.5", "114.114.114.114", "1.1.1.1"}
	h.Record(e, true)
	if !h.SetFavorite(h.Entries[0], true) {
		t.Fatal("favorite not set")
	}
	raw, err := json.Marshal(h.NormalizedCopy())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"schema":2`, `"guid":"G-1"`, `"first_at"`, `"last_at"`, `"count":1`,
		`"server":"192.168.1.254"`, `"expires_at"`, `"note":"会议室临时地址"`, `"favorite":true`, `"1.1.1.1"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("saved JSON is missing %q:\n%s", want, raw)
		}
	}
	var back DHCPHistory
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	back.Normalize()
	if len(back.Entries) != 1 || !SameHistoryContent(back, h) {
		t.Errorf("round trip changed the history:\n%+v\n%+v", back, h)
	}
	// Old JSON: no schema, no optional fields.
	old := `{"limit":50,"entries":[{"at":"2026-12-14T08:00:00+08:00","adapter":"以太网","ip":"10.0.0.1","mask":"255.255.255.0","gateway":"10.0.0.254","dns":["8.8.8.8","8.8.4.4"],"source":"自动检测"}]}`
	var legacy DHCPHistory
	if err := json.Unmarshal([]byte(old), &legacy); err != nil {
		t.Fatal(err)
	}
	legacy.Normalize()
	le := legacy.Entries[0]
	if le.GUID != "" || le.Server != "" || !le.ExpiresAt.IsZero() || le.Note != "" || le.Favorite || le.Count != 0 {
		t.Errorf("old record gained fields: %+v", le)
	}
	if !le.EffectiveFirstAt().Equal(le.At) || !le.EffectiveLastAt().Equal(le.At) || le.EffectiveCount() != 1 {
		t.Errorf("old record summary = %+v", le)
	}
	if strings.Join(le.DNS, ",") != "8.8.8.8,8.8.4.4" {
		t.Errorf("old DNS order changed: %v", le.DNS)
	}
	// Search covers GUID, server, note, expiry and keeps old text unchanged.
	if got := le.SearchText(); got != "以太网  10.0.0.1 255.255.255.0 10.0.0.254 8.8.8.8 8.8.4.4  自动检测 2026-12-14 08:00:00" {
		t.Errorf("old search text changed: %q", got)
	}
	for _, q := range []string{"g-1", "192.168.1.254", "会议室", "2026-12-15 08:00:00", "favorite-not-searched"} {
		rows := h.Filter(q, "")
		want := 1
		if q == "favorite-not-searched" {
			want = 0
		}
		if len(rows) != want {
			t.Errorf("Filter(%q) = %v, want %d rows", q, rows, want)
		}
	}
	if len(h.Filter("1.1.1.1 1.1.1.1", "")) != 0 || len(h.Filter("223.5.5.5 114.114.114.114 1.1.1.1", "")) != 1 {
		t.Error("DNS order is not part of the search text")
	}
}

// TestDHCPHistoryMergeKeepsOrderAndDNS checks the merged view keeps the
// newest-first order, groups only identical configurations (DNS order
// decides), and exposes the cumulative count and favorites.
func TestDHCPHistoryMergeKeepsOrderAndDNS(t *testing.T) {
	h := NewDHCPHistory()
	h.SetLimit(0, true)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	a := guidLease("G-A", "以太网", "10.0.0.1", base)
	a.DNS = []string{"1.1.1.1", "8.8.8.8"}
	b := guidLease("G-B", "WLAN", "10.1.0.1", base.Add(time.Minute))
	b.DNS = []string{"1.1.1.1"}
	h.Record(a, true)
	h.Record(b, true)
	a2 := a
	a2.At = base.Add(2 * time.Minute)
	a2.DNS = []string{"8.8.8.8", "1.1.1.1"}
	h.Record(a2, true)
	a3 := a
	a3.At = base.Add(3 * time.Minute)
	h.Record(a3, true)
	if !h.SetFavorite(h.Entries[0], true) {
		t.Fatal("favorite not set")
	}
	groups := h.MergeConfigs(h.Filter("", ""))
	if len(groups) != 3 {
		t.Fatalf("groups = %d, want 3 (DNS order is a different configuration): %+v", len(groups), groups)
	}
	// Newest first: a3 (now at 10.0.0.1/DNS a), a2 (DNS reversed), b.
	if groups[0].Entry.IP != "10.0.0.1" || strings.Join(groups[0].Entry.DNS, ",") != "1.1.1.1,8.8.8.8" || groups[0].Count != 2 {
		t.Errorf("group 0 = %+v", groups[0])
	}
	if groups[0].AllFavorite || groups[0].Favorites != 1 {
		t.Errorf("group 0 favorites = %+v", groups[0])
	}
	// Favoriting every record of the group makes the whole group a favorite.
	if !h.SetFavorite(h.Entries[3], true) {
		t.Fatal("second favorite not set")
	}
	groups = h.MergeConfigs(h.Filter("", ""))
	if !groups[0].AllFavorite || groups[0].Favorites != 2 {
		t.Errorf("all-favorite group = %+v", groups[0])
	}
	// Restore the single favorite for the remaining assumptions.
	h.SetFavorite(h.Entries[3], false)
	groups = h.MergeConfigs(h.Filter("", ""))
	if groups[1].Entry.IP != "10.0.0.1" || strings.Join(groups[1].Entry.DNS, ",") != "8.8.8.8,1.1.1.1" || groups[1].Count != 1 {
		t.Errorf("group 1 = %+v", groups[1])
	}
	if groups[2].Entry.IP != "10.1.0.1" || len(groups[2].Indices) != 1 {
		t.Errorf("group 2 = %+v", groups[2])
	}
	// The raw list keeps its original order and every record.
	if len(h.Entries) != 4 || h.Entries[0].At != base.Add(3*time.Minute) || h.Entries[3].At != base {
		t.Errorf("raw order changed: %+v", h.Entries)
	}
	// Filtering a subset merges only that subset.
	groups = h.MergeConfigs(h.Filter("10.1.0.1", ""))
	if len(groups) != 1 || groups[0].Entry.Adapter != "WLAN" {
		t.Errorf("filtered merge = %+v", groups)
	}
}

// TestDHCPHistoryCountSurvivesLimitTrim checks the acquisition summary and
// count stay cumulative when the limit cuts old records through the cached
// fast path: the representative shifts with the cut, is not mistaken for a
// dropped one, and the next forced record keeps counting from the stored
// total.
func TestDHCPHistoryCountSurvivesLimitTrim(t *testing.T) {
	h := NewDHCPHistory()
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	e := guidLease("G-1", "以太网", "10.0.0.5", base)
	for i := 0; i < 10; i++ {
		e.At = base.Add(time.Duration(i) * time.Minute)
		if !h.Record(e, true) {
			t.Fatalf("record %d refused", i)
		}
	}
	if err := h.SetLimit(5, false); err != nil {
		t.Fatal(err)
	}
	if len(h.Entries) != 5 || h.Entries[0].EffectiveCount() != 10 || !h.Entries[0].EffectiveFirstAt().Equal(base) {
		t.Fatalf("after trim: %d entries, top count %d first %v", len(h.Entries), h.Entries[0].EffectiveCount(), h.Entries[0].EffectiveFirstAt())
	}
	// Another forced acquisition: the count continues from 10, not 6 or 1.
	e.At = base.Add(30 * time.Minute)
	if !h.Record(e, true) {
		t.Fatal("record after trim refused")
	}
	if len(h.Entries) != 5 || h.Entries[0].EffectiveCount() != 11 || !h.Entries[0].EffectiveFirstAt().Equal(base) {
		t.Errorf("after the next record: %d entries, top count %d first %v", len(h.Entries), h.Entries[0].EffectiveCount(), h.Entries[0].EffectiveFirstAt())
	}
	// A different configuration trimmed away loses its summary, and coming
	// back starts its own count from 1.
	other := guidLease("G-2", "WLAN", "10.1.0.1", base)
	h.Record(other, true)
	third := guidLease("G-3", "以太网 2", "10.2.0.1", base.Add(time.Minute))
	h.Record(third, true)
	if err := h.SetLimit(1, false); err != nil {
		t.Fatal(err)
	}
	if len(h.Entries) != 1 || h.Entries[0].GUID != "G-3" {
		t.Fatalf("limit 1 kept %+v, want only G-3", h.Entries)
	}
	other.At = base.Add(time.Hour)
	h.Record(other, true)
	if top := h.Entries[0]; top.EffectiveCount() != 1 || !top.EffectiveFirstAt().Equal(base.Add(time.Hour)) {
		t.Errorf("trimmed configuration resumed with count %d first %v, want 1 and its own time", top.EffectiveCount(), top.EffectiveFirstAt())
	}
}

// TestDHCPHistoryForcedReacquisitionRaisesCount checks a forced record adds
// its own audit record while raising the configuration's cumulative count
// and keeping its first time, and a passive refresh does neither.
func TestDHCPHistoryForcedReacquisitionRaisesCount(t *testing.T) {
	h := NewDHCPHistory()
	h.SetLimit(0, true)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	e := guidLease("G-1", "以太网", "10.0.0.5", base)
	if !h.Record(e, false) {
		t.Fatal("first not recorded")
	}
	for i := 1; i <= 20; i++ {
		e2 := e
		e2.At = base.Add(time.Duration(i) * time.Second)
		if h.Record(e2, false) {
			t.Fatalf("passive refresh %d recorded", i)
		}
	}
	if h.Entries[0].EffectiveCount() != 1 || len(h.Entries) != 1 {
		t.Fatalf("passive refreshes raised the count: %+v", h.Entries[0])
	}
	for i := 1; i <= 3; i++ {
		e2 := e
		e2.At = base.Add(time.Duration(i) * time.Minute)
		e2.Source = "手动采集"
		if !h.Record(e2, true) {
			t.Fatalf("forced %d not recorded", i)
		}
	}
	if len(h.Entries) != 4 {
		t.Fatalf("forced records collapsed the audit: %d entries", len(h.Entries))
	}
	top := h.Entries[0]
	if top.EffectiveCount() != 4 || !top.EffectiveFirstAt().Equal(base) || !top.EffectiveLastAt().Equal(base.Add(3*time.Minute)) {
		t.Errorf("forced summary = first %v last %v count %d", top.EffectiveFirstAt(), top.EffectiveLastAt(), top.EffectiveCount())
	}
	if groups := h.MergeConfigs(h.Filter("", "")); len(groups) != 1 || groups[0].Count != 4 {
		t.Errorf("merged count = %+v", groups)
	}
}
