package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// TestAsyncRecordFailureRollsBackToDiskAndRetries checks the asynchronous
// recorder when the file cannot be written: the in-memory history is rolled
// back to what the file holds, the error is reported, and the next refresh
// with a writable file records and commits the lease again.
func TestAsyncRecordFailureRollsBackToDiskAndRetries(t *testing.T) {
	app := newTestApp(t)
	app.dhcpAsyncForTests = true
	eth := dhcpLease("以太网", "192.168.1.33")
	useDHCPAdapters(app, []netcfg.Adapter{eth})
	tmp := filepath.Join(app.Store().Dir, store.DHCPHistoryFile+".tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	app.applyAdapters([]netcfg.Adapter{eth})
	if len(app.dhcpHistory.Entries) != 1 {
		t.Fatalf("optimistic memory after queueing = %+v", app.dhcpHistory.Entries)
	}
	if err := app.flushDHCPHistory(); err == nil {
		t.Error("flush did not report the blocked write error")
	}
	if len(app.dhcpHistory.Entries) != 0 {
		t.Errorf("failed async save left the unsaved record in memory: %+v", app.dhcpHistory.Entries)
	}
	if app.dhcpHistoryErr == "" || !strings.Contains(app.dhcpHistoryErr, "保存 DHCP 历史失败") {
		t.Errorf("failure not reported: %q", app.dhcpHistoryErr)
	}
	loaded, _ := app.Store().LoadDHCPHistory()
	if len(loaded.Entries) != 0 {
		t.Errorf("file changed by failed save: %+v", loaded.Entries)
	}
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	app.applyAdapters([]netcfg.Adapter{eth})
	if err := app.flushDHCPHistory(); err != nil {
		t.Fatal(err)
	}
	if len(app.dhcpHistory.Entries) != 1 || app.dhcpHistoryErr != "" {
		t.Errorf("retry in memory = %+v, err %q", app.dhcpHistory.Entries, app.dhcpHistoryErr)
	}
	loaded, err := app.Store().LoadDHCPHistory()
	if err != nil || len(loaded.Entries) != 1 || loaded.Entries[0].IP != "192.168.1.33" {
		t.Fatalf("retry file = %+v, %v", loaded.Entries, err)
	}
}

// TestAsyncManualCollectFailureIsRetryable checks 立即采集当前 through the
// asynchronous writer: a blocked save reports the lease and the retry path,
// memory matches the file again, and collecting after the fault is fixed
// commits the record.
func TestAsyncManualCollectFailureIsRetryable(t *testing.T) {
	app := newTestApp(t)
	app.dhcpAsyncForTests = true
	eth := dhcpLease("以太网", "192.168.1.33")
	useDHCPAdapters(app, []netcfg.Adapter{eth})
	app.applyAdapters([]netcfg.Adapter{eth})
	if err := app.flushDHCPHistory(); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(app.Store().Dir, store.DHCPHistoryFile+".tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	changed := dhcpLease("以太网", "192.168.1.34")
	useDHCPAdapters(app, []netcfg.Adapter{changed})
	app.collectDHCPNow()
	if err := app.flushDHCPHistory(); err == nil {
		t.Error("flush did not report the blocked manual save")
	}
	status := app.statusText()
	if !strings.HasPrefix(status, "✗") || !strings.Contains(status, "192.168.1.34") || !strings.Contains(status, "保存") || !strings.Contains(status, "重试") {
		t.Errorf("manual failure status = %q", status)
	}
	if len(app.dhcpHistory.Entries) != 1 || app.dhcpHistory.Entries[0].IP != "192.168.1.33" {
		t.Errorf("failed manual save left memory inconsistent with disk: %+v", app.dhcpHistory.Entries)
	}
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	app.collectDHCPNow()
	if err := app.flushDHCPHistory(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已采集") {
		t.Errorf("manual retry status = %q", app.statusText())
	}
	if len(app.dhcpHistory.Entries) != 2 || app.dhcpHistory.Entries[0].Source != "手动采集" || app.dhcpHistory.Entries[0].IP != "192.168.1.34" {
		t.Errorf("manual retry memory = %+v", app.dhcpHistory.Entries)
	}
	loaded, err := app.Store().LoadDHCPHistory()
	if err != nil || len(loaded.Entries) != 2 || loaded.Entries[0].Source != "手动采集" {
		t.Fatalf("manual retry file = %+v, %v", loaded.Entries, err)
	}
}

// TestAsyncRecordCoalesceAndShutdownFlush checks a burst of refreshes ends
// with the newest lease on disk, and Shutdown commits any pending save before
// returning.
func TestAsyncRecordCoalesceAndShutdownFlush(t *testing.T) {
	app := newTestApp(t)
	app.dhcpAsyncForTests = true
	base := dhcpLease("以太网", "192.168.1.33")
	useDHCPAdapters(app, []netcfg.Adapter{base})
	app.applyAdapters([]netcfg.Adapter{base})
	changed := dhcpLease("以太网", "192.168.1.34")
	useDHCPAdapters(app, []netcfg.Adapter{changed})
	app.applyAdapters([]netcfg.Adapter{changed})
	app.applyAdapters([]netcfg.Adapter{changed}) // unchanged: no extra save
	app.Shutdown()
	loaded, err := app.Store().LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) != 2 || loaded.Entries[0].IP != "192.168.1.34" {
		t.Fatalf("file after Shutdown = %+v, want both leases newest first", loaded.Entries)
	}
	st := app.Store().DHCPHistoryWriteStats()
	if st.LatestWritten == 0 || st.LatestWritten > st.LatestVersion {
		t.Errorf("writer stats = %+v", st)
	}
}
