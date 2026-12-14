package ui

import (
	"strings"
	"testing"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// TestRestoreLeavesUnknownDNSAlone is the integration rule for the DNS
// source: a record with no servers and an unknown source restores the
// addresses alone, never switching the DNS to automatic; servers recorded
// without a known source are set as they were; a failed read of the source
// leaves the DNS alone; a source known from the earlier change's target is
// inherited by the next record, so its restore sets the servers for sure.
func TestRestoreLeavesUnknownDNSAlone(t *testing.T) {
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app := newTestApp(t)
	now := fakeClock(app, base)
	before := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
	before.DNS = nil
	after := guided(guidEth, staticState("192.168.1.10", "114.114.114.114"))
	useAdapters(app, []netcfg.Adapter{before})
	id, err := app.SaveSnapshotBefore(before, model.ScopeAll, "应用配置", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.FinishSnapshot(id, after, "已验证")
	app.adapters = []netcfg.Adapter{after}
	f := &fakeSystem{}
	installFake(t, app, f, before, before)
	app.RestoreSnapshot(id, false)
	waitIdle(t, app)
	if len(f.writes) != 1 || len(f.writes[0].DNS) != 0 || f.writes[0].IPv4[0] != "192.168.1.20" {
		t.Fatalf("no servers, unknown source: writes = %+v", f.writes)
	}
	if strings.Contains(app.statusText(), "DNS 114") {
		t.Errorf("the verdict vouches for DNS it did not set: %q", app.statusText())
	}
	// Servers recorded without a known source are set as they were.
	*now = base.Add(time.Second)
	before2 := guided(guidEth, staticState("192.168.1.20", "223.5.5.5"))
	useAdapters(app, []netcfg.Adapter{before2})
	id2, err := app.SaveSnapshotBefore(before2, model.ScopeAll, "应用配置", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.FinishSnapshot(id2, after, "已验证")
	app.adapters = []netcfg.Adapter{after}
	app.RestoreSnapshot(id2, true)
	waitIdle(t, app)
	if len(f.writes) != 2 || len(f.writes[1].DNS) != 1 || f.writes[1].DNS[0] != "223.5.5.5" {
		t.Fatalf("servers without a source: writes = %+v", f.writes)
	}
	// A failed read of the source leaves the DNS alone, servers or not.
	*now = base.Add(2 * time.Second)
	useAdapters(app, []netcfg.Adapter{before2})
	id3, err := app.SaveSnapshotBefore(before2, model.ScopeAll, "应用配置", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.FinishSnapshot(id3, after, "已验证")
	_ = app.updateRecord(id3, func(r *model.Snapshot) bool {
		r.Before.DNSSource, r.Before.ReadErr = model.DNSSourceError, "denied"
		return true
	})
	app.adapters = []netcfg.Adapter{after}
	app.RestoreSnapshot(id3, true)
	waitIdle(t, app)
	if len(f.writes) != 3 || len(f.writes[2].DNS) != 0 {
		t.Fatalf("failed read: writes = %+v", f.writes)
	}
	// The target of a change names the source of the state it leaves: the
	// next record's Before inherits it, and the restore sets the servers.
	*now = base.Add(3 * time.Second)
	target := model.ConfigState{IPv4: []string{"192.168.1.30"}, Masks: []string{"255.255.255.0"}, DNS: []string{"223.5.5.5"},
		DNSSource: model.DNSSourceManual, Metric: model.MetricRecord{Mode: model.MetricModeManual, Value: 20}}
	third := guided(guidEth, staticState("192.168.1.30", "223.5.5.5"))
	useAdapters(app, []netcfg.Adapter{third})
	id4, err := app.SaveSnapshotBefore(third, model.ScopeAll, "应用配置", "", &target)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.FinishSnapshot(id4, guided(guidEth, staticState("192.168.1.30", "223.5.5.5")), "已验证")
	*now = base.Add(4 * time.Second)
	useAdapters(app, []netcfg.Adapter{guided(guidEth, staticState("192.168.1.30", "223.5.5.5"))})
	id5, err := app.SaveSnapshotBefore(guided(guidEth, staticState("192.168.1.30", "223.5.5.5")), model.ScopeAll, "应用配置", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, rec := app.recordOf(id5)
	if rec == nil || rec.Before.DNSSource != model.DNSSourceManual || !rec.Before.DNSKnown() || rec.Before.RestoreScope()&model.ScopeDNS == 0 ||
		rec.Before.Metric.Mode != model.MetricModeManual || rec.Before.Metric.Value != 20 || rec.Before.RestoreScope()&model.ScopeMetric == 0 {
		t.Fatalf("the source was not inherited: %+v", rec)
	}
	// The record completed by id4's capture keeps the list's unknown source
	// (no target of its own), while id4's own read-back, matching its target's
	// servers, carries the target's source.
	_, rec3 := app.recordOf(id3)
	if rec3 == nil || rec3.After == nil || rec3.After.DNSSource != model.DNSSourceUnknown {
		t.Errorf("record 3 after = %+v", rec3)
	}
	_, rec4 := app.recordOf(id4)
	if rec4 == nil || rec4.After == nil || rec4.After.DNSSource != model.DNSSourceManual || rec4.After.Metric.Mode != model.MetricModeManual {
		t.Errorf("a read-back matching the target should carry the target's source: %+v", rec4)
	}
}
