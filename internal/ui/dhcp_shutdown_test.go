package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// TestShutdownFlushFailureIsRecorded checks Shutdown no longer ignores a
// failed final DHCP history flush: the error state, status and operation log
// all record it, without touching any real network state.
func TestShutdownFlushFailureIsRecorded(t *testing.T) {
	app := newTestApp(t)
	app.dhcpAsyncForTests = true
	eth := dhcpLease("以太网", "192.168.1.33")
	useDHCPAdapters(app, []netcfg.Adapter{eth})
	tmp := filepath.Join(app.Store().Dir, store.DHCPHistoryFile+".tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	app.applyAdapters([]netcfg.Adapter{eth})
	app.Shutdown()

	if app.dhcpHistoryErr == "" || !strings.Contains(app.dhcpHistoryErr, "退出前保存 DHCP 历史失败") {
		t.Errorf("dhcpHistoryErr after failed Shutdown flush = %q", app.dhcpHistoryErr)
	}
	status := app.statusText()
	if !strings.HasPrefix(status, "✗") || !strings.Contains(status, "退出前保存 DHCP 历史失败") {
		t.Errorf("status after failed Shutdown flush = %q", status)
	}
	raw, err := os.ReadFile(app.Store().LogPath())
	if err != nil {
		t.Fatalf("operation log: %v", err)
	}
	if !strings.Contains(string(raw), "退出前保存 DHCP 历史失败") {
		t.Errorf("operation log does not record the failed Shutdown flush: %q", raw)
	}
	// The failed write never reached the file.
	loaded, _ := app.Store().LoadDHCPHistory()
	if len(loaded.Entries) != 0 {
		t.Errorf("blocked Shutdown write reached the file: %+v", loaded.Entries)
	}
}

// TestShutdownWithoutStoreIsSafe checks minimal apps with no store at all
// (some tests/early failures) shut down without panicking.
func TestShutdownWithoutStoreIsSafe(t *testing.T) {
	app := &App{}
	app.Shutdown()
	if app.dhcpHistoryErr != "" {
		t.Errorf("failure recorded without a failed store: %q", app.dhcpHistoryErr)
	}
	app2 := &App{store: nil}
	app2.Shutdown()
	if err := app2.flushDHCPHistory(); err != nil {
		t.Errorf("flush without store = %v, want nil", err)
	}
}
