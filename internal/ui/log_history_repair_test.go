package ui

import (
	"bufio"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// entriesOf copies the history's entries, DNS lists included, for comparing.
func entriesOf(a *App) []model.DHCPHistoryEntry {
	return a.dhcpHistory.Clone().Entries
}

// TestRecordDHCPFromAdaptersRollsBackOnSaveFailure checks the recorder when
// the file cannot be written: the lease it recorded is taken back out of the
// history, the failure is reported in dhcpHistoryErr, nothing is counted as
// added, and the next refresh records and saves it as if nothing had
// happened. An unchanged lease never writes.
func TestRecordDHCPFromAdaptersRollsBackOnSaveFailure(t *testing.T) {
	app := newTestApp(t)
	eth := dhcpLease("以太网", "192.168.1.33")
	useDHCPAdapters(app, []netcfg.Adapter{eth})
	app.applyAdapters([]netcfg.Adapter{eth})
	if len(app.dhcpHistory.Entries) != 1 || app.dhcpHistoryErr != "" {
		t.Fatalf("precondition: %+v, err %q", app.dhcpHistory.Entries, app.dhcpHistoryErr)
	}
	before := entriesOf(app)
	tmp := filepath.Join(app.Store().Dir, store.DHCPHistoryFile+".tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	// A changed lease: recorded, the save fails, the record is undone.
	changed := dhcpLease("以太网", "192.168.1.34")
	if n := app.recordDHCPFromAdapters([]netcfg.Adapter{changed}, "自动检测", ""); n != 0 {
		t.Errorf("a failed save counted %d added entries, want 0", n)
	}
	if after := entriesOf(app); !reflect.DeepEqual(after, before) {
		t.Errorf("the failed save left its record in the history: %+v", after)
	}
	if app.dhcpHistoryErr == "" || !strings.Contains(app.dhcpHistoryErr, "保存 DHCP 历史失败") {
		t.Errorf("the failure is not reported: %q", app.dhcpHistoryErr)
	}
	// The failed save left nothing at the temporary file's name (the
	// blocker included), and the file itself is as it was.
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Errorf("something is left at the temporary file's name: %v", err)
	}
	// The next refresh, with the file writable, records and saves it.
	if n := app.recordDHCPFromAdapters([]netcfg.Adapter{changed}, "自动检测", ""); n != 1 || len(app.dhcpHistory.Entries) != 2 {
		t.Errorf("retry: added %d, entries %+v", n, app.dhcpHistory.Entries)
	}
	if app.dhcpHistoryErr != "" {
		t.Errorf("the failure was not cleared after the retry: %q", app.dhcpHistoryErr)
	}
	loaded, _ := app.Store().LoadDHCPHistory()
	if len(loaded.Entries) != 2 || loaded.Entries[0].IP != "192.168.1.34" {
		t.Errorf("file after the retry = %+v", loaded.Entries)
	}
	// An unchanged lease does not write: the file's time stays.
	st, _ := os.Stat(app.Store().DHCPHistoryPath())
	if n := app.recordDHCPFromAdapters([]netcfg.Adapter{changed}, "自动检测", ""); n != 0 {
		t.Errorf("an unchanged lease was recorded: %d", n)
	}
	if st2, _ := os.Stat(app.Store().DHCPHistoryPath()); !st2.ModTime().Equal(st.ModTime()) {
		t.Error("an unchanged lease rewrote the file")
	}
}

// TestCollectDHCPNowReportsSaveFailure checks 立即采集当前 when the file
// cannot be written: the status says the lease was taken but not saved and
// that it can be retried, the history is not left with the record, and once
// the file can be written the collection goes through with one commit.
func TestCollectDHCPNowReportsSaveFailure(t *testing.T) {
	app := newTestApp(t)
	eth := dhcpLease("以太网", "192.168.1.33")
	useDHCPAdapters(app, []netcfg.Adapter{eth})
	app.applyAdapters([]netcfg.Adapter{eth})
	tmp := filepath.Join(app.Store().Dir, store.DHCPHistoryFile+".tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	app.collectDHCPNow()
	status := app.statusText()
	if !strings.HasPrefix(status, "✗") || !strings.Contains(status, "192.168.1.33") || !strings.Contains(status, "保存") || !strings.Contains(status, "重试") {
		t.Errorf("status = %q, want the failure with the lease and the way to retry", status)
	}
	if len(app.dhcpHistory.Entries) != 1 {
		t.Errorf("the history holds the unsaved record: %+v", app.dhcpHistory.Entries)
	}
	if app.dhcpHistoryErr == "" {
		t.Error("the window does not learn of the failure")
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Errorf("something is left at the temporary file's name: %v", err)
	}
	// Writable again: the collection goes through, once.
	app.collectDHCPNow()
	if len(app.dhcpHistory.Entries) != 2 || app.dhcpHistory.Entries[0].Source != "手动采集" || !strings.HasPrefix(app.statusText(), "✓ 已采集") {
		t.Fatalf("collect after the fix: %+v, status %q", app.dhcpHistory.Entries, app.statusText())
	}
	st, _ := os.Stat(app.Store().DHCPHistoryPath())
	// The refresh that follows the collection (the passive recorder) finds
	// the lease unchanged and does not commit again.
	app.applyRefreshedData([]netcfg.Adapter{eth}, app.host, false)
	if st2, _ := os.Stat(app.Store().DHCPHistoryPath()); !st2.ModTime().Equal(st.ModTime()) {
		t.Error("the passive recorder after the collection committed again")
	}
	if len(app.dhcpHistory.Entries) != 2 {
		t.Errorf("the passive recorder added a twin: %+v", app.dhcpHistory.Entries)
	}
	// The window shows the failure while it lasts: the note is the error.
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	changed := dhcpLease("以太网", "192.168.1.34")
	app.recordDHCPFromAdapters([]netcfg.Adapter{changed}, "自动检测", "")
	tt := ui.NewTester(app.DHCPHistoryView, 900, 620)
	if !tt.HasText("保存 DHCP 历史失败") {
		t.Errorf("the window does not show the save failure: %v", tt.Texts()[:3])
	}
}

// TestDHCPCollectStatusNamesTheOutcome checks the status of 立即采集当前
// for the three outcomes after the refresh: saved by the manual record,
// saved by the refresh's own record after the manual save failed, and not
// saved at all.
func TestDHCPCollectStatusNamesTheOutcome(t *testing.T) {
	app := newTestApp(t)
	eth := dhcpLease("以太网", "192.168.1.33")
	useDHCPAdapters(app, []netcfg.Adapter{eth})
	list := []netcfg.Adapter{eth}
	if got := app.dhcpCollectStatus(list, ""); !strings.HasPrefix(got, "✓ 已采集 [以太网] 当前 DHCP 租约：192.168.1.33") {
		t.Errorf("saved by the manual record: %q", got)
	}
	app.dhcpHistoryErr = ""
	if got := app.dhcpCollectStatus(list, "disk full"); !strings.HasPrefix(got, "⚠") || !strings.Contains(got, "192.168.1.33") || !strings.Contains(got, "disk full") || !strings.Contains(got, "自动检测") {
		t.Errorf("saved by the refresh: %q", got)
	}
	app.dhcpHistoryErr = "保存 DHCP 历史失败（本次记录已撤销，下次刷新或采集时重试）：disk full"
	if got := app.dhcpCollectStatus(list, "disk full"); !strings.HasPrefix(got, "✗") || !strings.Contains(got, "192.168.1.33") || !strings.Contains(got, "重试") {
		t.Errorf("not saved: %q", got)
	}
}

// TestLoadMoreLogBudgetExhaustedDoesNotClaimWhole checks 加载更早 against a
// log whose last line alone is larger than any read budget: every load says
// the budget was spent, none says the whole log is shown, and once the
// budget cannot grow any more the window stops offering the button and
// points at the file instead.
func TestLoadMoreLogBudgetExhaustedDoesNotClaimWhole(t *testing.T) {
	app := newTestApp(t)
	f, err := os.Create(filepath.Join(app.Store().Dir, store.LogFile))
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriterSize(f, 1<<20)
	w.WriteString("start\n")
	chunk := strings.Repeat("l", 1<<20)
	for written := 0; written < 34<<20; written += len(chunk) {
		if _, err := w.WriteString(chunk); err != nil {
			t.Fatal(err)
		}
	}
	w.WriteString("\n")
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	app.reloadLog()
	tail, _ := app.Store().LastLogTail()
	if !tail.BudgetHit || tail.Lines != 1 || !strings.Contains(app.LogText, "已截断") {
		t.Fatalf("first read = %+v, text %q", tail, app.LogText[len(app.LogText)-40:])
	}
	for i := 0; i < 5; i++ {
		app.loadMoreLog()
		status := app.statusText()
		if strings.Contains(status, "全部") || strings.HasPrefix(status, "已显示全部") {
			t.Fatalf("load %d claimed the whole log: %q", i, status)
		}
		if !strings.Contains(status, "预算") {
			t.Errorf("load %d status = %q, want it to name the budget", i, status)
		}
		if tail, _ = app.Store().LastLogTail(); tail.BudgetMaxed {
			break
		}
	}
	if !tail.BudgetMaxed || !tail.BudgetHit {
		t.Fatalf("the reads never reached the top budget, or claimed the file whole: BudgetMaxed %v, BudgetHit %v, Truncated %v", tail.BudgetMaxed, tail.BudgetHit, tail.Truncated)
	}
	tt := ui.NewTester(app.LogView, 740, 540)
	if tt.HasText("加载更早 300 行") || !tt.HasText("直接打开") {
		t.Errorf("the window still offers 加载更早 at the top budget, or does not point at the file: %v", tt.Texts()[:4])
	}
}
