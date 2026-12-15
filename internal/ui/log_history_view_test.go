package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/store"
)

// TestLogViewShowsRangeAndLoadsMore drives the log window against a log of
// 1000 lines: the first read shows the last 300 and says so, 加载更早 brings
// in 300 more, and the two copy buttons copy what their labels say.
func TestLogViewShowsRangeAndLoadsMore(t *testing.T) {
	app := newTestApp(t)
	var b strings.Builder
	for i := 1; i <= 1000; i++ {
		fmt.Fprintf(&b, "line-%04d 网卡：以太网\r\n", i)
	}
	if err := os.WriteFile(filepath.Join(app.Store().Dir, store.LogFile), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	app.reloadLog()
	if n := strings.Count(app.LogText, "\n") + 1; n != 300 || !strings.HasPrefix(app.LogText, "line-0701") {
		t.Fatalf("reloadLog = %d lines starting %q", n, app.LogText[:9])
	}
	tt := ui.NewTester(app.LogView, 740, 540)
	for _, want := range []string{"显示第 701-1000 行", "加载更早 300 行", "复制当前显示", "复制完整日志", "line-1000", "29.3 KB"} {
		if !tt.HasText(want) {
			t.Errorf("log window is missing %q", want)
		}
	}
	if tt.HasText("line-0700") || tt.HasText("line-0699") {
		t.Errorf("a line older than the last 300 is shown")
	}
	// 加载更早 300 行: the last 600.
	if err := tt.Click("加载更早 300 行"); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(app.LogText, "\n") + 1; n != 600 || !strings.HasPrefix(app.LogText, "line-0401") {
		t.Fatalf("after 加载更早 = %d lines starting %q", n, app.LogText[:9])
	}
	tt.Frame()
	for _, want := range []string{"显示第 401-1000 行", "line-0700"} {
		if !tt.HasText(want) {
			t.Errorf("after 加载更早 the window is missing %q", want)
		}
	}
	if !strings.Contains(app.statusText(), "600") {
		t.Errorf("status = %q", app.statusText())
	}
	// 复制当前显示 copies the 600 shown lines, nothing older.
	if err := tt.Click("复制当前显示"); err != nil {
		t.Fatal(err)
	}
	clip := tt.Clipboard()
	if n := strings.Count(clip, "\n") + 1; n != 600 || !strings.HasPrefix(clip, "line-0401") || strings.Contains(clip, "line-0400") {
		t.Errorf("copy shown = %d lines starting %q", n, clip[:9])
	}
	if !strings.Contains(app.statusText(), "已复制当前显示的 600 行") {
		t.Errorf("status = %q", app.statusText())
	}
	// 复制完整日志 copies the whole file, whatever is shown.
	if err := tt.Click("复制完整日志"); err != nil {
		t.Fatal(err)
	}
	clip = tt.Clipboard()
	if n := strings.Count(clip, "\n") + 1; n != 1000 || !strings.HasPrefix(clip, "line-0001") || strings.Contains(clip, "\r") {
		t.Errorf("copy whole = %d lines starting %q", n, clip[:9])
	}
	if !strings.Contains(app.statusText(), "完整日志") || !strings.Contains(app.statusText(), "1000") {
		t.Errorf("status = %q", app.statusText())
	}
	// 刷新 goes back to the last 300.
	if err := tt.Click("刷新日志"); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(app.LogText, "\n") + 1; n != 300 {
		t.Errorf("after 刷新 = %d lines", n)
	}
	// The whole log is reached in the end: no more 加载更早.
	for i := 0; i < 3; i++ {
		tt.Click("加载更早 300 行")
	}
	tt.Frame()
	if n := strings.Count(app.LogText, "\n") + 1; n != 1000 {
		t.Errorf("after loading everything = %d lines", n)
	}
	if tt.HasText("加载更早 300 行") || !tt.HasText("已显示全部 1000 行") {
		t.Error("the window still offers more, or does not say the log is whole")
	}

	// A log longer than one read reaches over: the total is unknown, the
	// range says 最近, and 加载更早 keeps offering more.
	app3 := newTestApp(t)
	b.Reset()
	for i := 1; i <= 10000; i++ {
		fmt.Fprintf(&b, "line-%05d 网卡：以太网\n", i)
	}
	if err := os.WriteFile(filepath.Join(app3.Store().Dir, store.LogFile), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	app3.reloadLog()
	tt3 := ui.NewTester(app3.LogView, 740, 540)
	if !tt3.HasText("最近 300 行") || !tt3.HasText("更早的未加载") || tt3.HasText("共 ") {
		t.Error("a large log's range does not say 最近 and that more is above")
	}
	if err := tt3.Click("加载更早 300 行"); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(app3.LogText, "\n") + 1; n != 600 {
		t.Errorf("after 加载更早 = %d lines", n)
	}
	tt3.Frame()
	if !tt3.HasText("最近 600 行") || !tt3.HasText("加载更早 300 行") {
		t.Error("the large log after 加载更早 does not show the new range or the way back further")
	}
}

// TestLogViewErrorAndEmpty check the two states without text: a log that
// cannot be read shows the error as a note, and a missing log shows the
// empty hint; neither offers 加载更早.
func TestLogViewErrorAndEmpty(t *testing.T) {
	app := newTestApp(t)
	if err := os.Mkdir(filepath.Join(app.Store().Dir, store.LogFile), 0o755); err != nil {
		t.Fatal(err)
	}
	app.reloadLog()
	if app.LogText != "" {
		t.Errorf("an unreadable log put text in the view: %q", app.LogText)
	}
	tail, ok := app.Store().LastLogTail()
	if !ok || tail.Err == "" {
		t.Fatalf("the read error was not kept: %+v, %v", tail, ok)
	}
	tt := ui.NewTester(app.LogView, 740, 540)
	if !tt.HasText("读取日志失败") || !tt.HasText("目录") {
		t.Errorf("the read error is not shown: %v", tt.Texts())
	}
	if tt.HasText("加载更早 300 行") {
		t.Error("an unreadable log offers to load more")
	}
	// Missing log: the empty hint, nothing to copy or load.
	app2 := newTestApp(t)
	app2.reloadLog()
	tt2 := ui.NewTester(app2.LogView, 740, 540)
	if _, empty := tt2.Find("暂无操作日志"); !empty || !tt2.HasText("刷新日志查看记录") || tt2.HasText("加载更早 300 行") || tt2.HasText("读取日志失败") {
		t.Errorf("missing log: %v", tt2.Texts())
	}
}

func recordAt(adapter, ip string, at time.Time) model.DHCPHistoryEntry {
	return model.DHCPHistoryEntry{Adapter: adapter, IP: ip, Mask: "255.255.255.0", Gateway: "192.168.1.1", Source: "自动检测", At: at}
}

// TestDHCPHistoryPaging checks the list shows one page of 50 at a time: the
// newest first, the pager's buttons move by a page or to the end, a changed
// filter goes back to the first page, and 50 entries or fewer have no pager.
func TestDHCPHistoryPaging(t *testing.T) {
	app := newTestApp(t)
	app.dhcpHistory.SetLimit(0, true)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	for i := 0; i < 120; i++ {
		app.dhcpHistory.Record(recordAt("以太网", "10.0.0."+strconv.Itoa(i), base.Add(time.Duration(i)*time.Minute)), true)
	}
	if len(app.dhcpHistory.Entries) != 120 || app.dhcpHistory.Entries[0].IP != "10.0.0.119" {
		t.Fatalf("precondition: %d entries, top %s", len(app.dhcpHistory.Entries), app.dhcpHistory.Entries[0].IP)
	}
	tt := ui.NewTester(app.DHCPHistoryView, 900, 620)
	// Page 1: the newest 50 (119 down to 70).
	for _, want := range []string{"10.0.0.119", "10.0.0.70", "第 1 / 3 页", "上一页", "下一页", "末页"} {
		if !tt.HasText(want) {
			t.Errorf("page 1 is missing %q", want)
		}
	}
	if tt.HasText("10.0.0.69") || tt.HasText("10.0.0.0 ") {
		t.Error("page 1 shows a line of another page")
	}
	// 下一页: 69 down to 20.
	if err := tt.Click("下一页 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"10.0.0.69", "10.0.0.20", "第 2 / 3 页"} {
		if !tt.HasText(want) {
			t.Errorf("page 2 is missing %q", want)
		}
	}
	if tt.HasText("10.0.0.119") || tt.HasText("10.0.0.19") {
		t.Error("page 2 shows a line of another page")
	}
	// 上一页 is back on page 1; 末页 is the oldest 20.
	if err := tt.Click("‹ 上一页"); err != nil {
		t.Fatal(err)
	}
	if app.DHCPHist.Page != 0 {
		t.Errorf("after 上一页 page = %d", app.DHCPHist.Page)
	}
	if err := tt.Click("末页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"10.0.0.19", "10.0.0.0", "第 3 / 3 页"} {
		if !tt.HasText(want) {
			t.Errorf("page 3 is missing %q", want)
		}
	}
	if tt.HasText("10.0.0.20") || tt.HasText("10.0.0.119") {
		t.Error("page 3 shows a line of another page")
	}
	// A changed filter starts over at page 1.
	app.DHCPHist.Query = "自动检测"
	tt.Frame()
	if app.DHCPHist.Page != 0 || !tt.HasText("第 1 / 3 页") || !tt.HasText("10.0.0.119") {
		t.Errorf("after the query: page %d", app.DHCPHist.Page)
	}
	// Deleting entries so the last page empties clamps the page.
	app.DHCPHist.Query = ""
	tt.Frame()
	app.DHCPHist.Page = 2
	for i := 0; i < 25; i++ {
		app.dhcpHistory.DeleteAt(len(app.dhcpHistory.Entries) - 1)
	}
	tt.Frame()
	if app.DHCPHist.Page != 1 || !tt.HasText("第 2 / 2 页") {
		t.Errorf("after shrinking: page %d", app.DHCPHist.Page)
	}
	// A history that fits one page has no pager.
	app.dhcpHistory.SetLimit(50, false)
	tt.Frame()
	if tt.HasText("下一页 ›") || tt.HasText("第 1 / 1 页") {
		t.Errorf("a one-page history shows a pager: %v", tt.Texts())
	}
}

// TestDHCPHistoryDeleteByRecordIdentity checks the row buttons act on the
// record they were drawn from, not on whatever sits at its old index once a
// refresh has put a new entry on top.
func TestDHCPHistoryDeleteByRecordIdentity(t *testing.T) {
	app := newTestApp(t)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	a := recordAt("以太网", "10.0.0.1", base)
	b := recordAt("WLAN", "10.1.0.1", base.Add(time.Minute))
	c := recordAt("以太网", "10.0.0.2", base.Add(2*time.Minute))
	// Recorded in time order: c is the newest and sits on top.
	app.dhcpHistory.Record(a, true)
	app.dhcpHistory.Record(b, true)
	app.dhcpHistory.Record(c, true)
	if len(app.dhcpHistory.Entries) != 3 || !app.dhcpHistory.Entries[0].SameRecord(c) {
		t.Fatalf("precondition: %+v", app.dhcpHistory.Entries)
	}
	// The row for b was drawn with b at index 1; then a refresh records d on top.
	d := recordAt("以太网", "10.0.0.3", base.Add(3*time.Minute))
	app.dhcpHistory.Record(d, true)
	rows := app.filteredDHCPHistory()
	var rowB dhcpHistoryRow
	for _, r := range rows {
		if r.entry.SameRecord(b) {
			rowB = r
		}
	}
	if rowB.index != 2 {
		t.Fatalf("b is at index %d after the refresh", rowB.index)
	}
	// Deleting through the record removes b, not the entry now at its old index.
	app.deleteDHCPEntry(rowB.entry)
	if len(app.dhcpHistory.Entries) != 3 || !app.dhcpHistory.Entries[0].SameRecord(d) || !app.dhcpHistory.Entries[1].SameRecord(c) {
		t.Fatalf("after deleting b: %+v", app.dhcpHistory.Entries)
	}
	if !strings.HasPrefix(app.statusText(), "✓ 已删除 1 条") {
		t.Errorf("status = %q", app.statusText())
	}
	loaded, _ := app.Store().LoadDHCPHistory()
	if len(loaded.Entries) != 3 || loaded.Entries[2].IP != "10.0.0.1" {
		t.Errorf("file = %+v", loaded.Entries)
	}
	// A record that is gone is not deleted again, and nothing is saved.
	app.deleteDHCPEntry(b)
	if len(app.dhcpHistory.Entries) != 3 || !strings.Contains(app.statusText(), "已不存在") {
		t.Errorf("deleting a gone record: %d entries, status %q", len(app.dhcpHistory.Entries), app.statusText())
	}
	// The screen's 删除 of the first row removes that row's record.
	tt := ui.NewTester(app.DHCPHistoryView, 900, 620)
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	if len(app.dhcpHistory.Entries) != 2 || !app.dhcpHistory.Entries[0].SameRecord(c) {
		t.Errorf("after the screen's 删除: %+v", app.dhcpHistory.Entries)
	}
}

// TestDHCPHistoryWriteFailureKeepsState checks the protection when the file
// cannot be written: a delete, a limit change and a clear all put the
// history back as it was, the fields show the saved settings, and the error
// says the state was kept. Once the file can be written, each goes through.
func TestDHCPHistoryWriteFailureKeepsState(t *testing.T) {
	app := newTestApp(t)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	// 60 entries under a limit of 200: nothing is cut, the file holds all.
	app.dhcpHistory.SetLimit(200, false)
	for i := 0; i < 60; i++ {
		app.dhcpHistory.Record(recordAt("以太网", "10.0.0."+strconv.Itoa(i), base.Add(time.Duration(i)*time.Minute)), true)
	}
	app.syncDHCPHistLimit()
	if len(app.dhcpHistory.Entries) != 60 {
		t.Fatalf("precondition: %d entries", len(app.dhcpHistory.Entries))
	}
	if err := app.Store().SaveDHCPHistory(app.dhcpHistory); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(app.Store().Dir, store.DHCPHistoryFile+".tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	// Delete: the entry is back.
	top := app.dhcpHistory.Entries[0]
	app.deleteDHCPEntry(top)
	if len(app.dhcpHistory.Entries) != 60 || !app.dhcpHistory.Entries[0].SameRecord(top) {
		t.Errorf("after the failed delete: %d entries, top %+v", len(app.dhcpHistory.Entries), app.dhcpHistory.Entries[0])
	}
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "已恢复") {
		t.Errorf("delete status = %q", app.statusText())
	}
	// Limit: the entries and the limit are back, the field shows 200.
	app.DHCPHist.LimitText = "10"
	app.saveDHCPHistoryLimit()
	if len(app.dhcpHistory.Entries) != 60 || app.dhcpHistory.Limit != 200 || app.DHCPHist.LimitText != "200" {
		t.Errorf("after the failed limit: %d entries, limit %d, text %q", len(app.dhcpHistory.Entries), app.dhcpHistory.Limit, app.DHCPHist.LimitText)
	}
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "已恢复") {
		t.Errorf("limit status = %q", app.statusText())
	}
	// Clear: the entries are back.
	app.clearDHCPHistory()
	if len(app.dhcpHistory.Entries) != 60 || app.dhcpHistory.Limit != 200 {
		t.Errorf("after the failed clear: %d entries, limit %d", len(app.dhcpHistory.Entries), app.dhcpHistory.Limit)
	}
	if !strings.HasPrefix(app.statusText(), "✗") || !strings.Contains(app.statusText(), "已恢复") {
		t.Errorf("clear status = %q", app.statusText())
	}
	loaded, _ := app.Store().LoadDHCPHistory()
	if len(loaded.Entries) != 60 || loaded.Limit != 200 {
		t.Errorf("file = %d entries, limit %d", len(loaded.Entries), loaded.Limit)
	}
	// With the file writable again, each goes through.
	if err := os.Remove(tmp); err != nil {
		t.Fatalf("原目录未保留或被写入：%v", err)
	}
	app.deleteDHCPEntry(app.dhcpHistory.Entries[0])
	if len(app.dhcpHistory.Entries) != 59 || !strings.HasPrefix(app.statusText(), "✓ 已删除 1 条") {
		t.Errorf("delete retry: %d entries, status %q", len(app.dhcpHistory.Entries), app.statusText())
	}
	app.DHCPHist.LimitText = "10"
	app.saveDHCPHistoryLimit()
	if len(app.dhcpHistory.Entries) != 10 || app.dhcpHistory.Limit != 10 || !strings.HasPrefix(app.statusText(), "✓") {
		t.Errorf("limit retry: %d entries, limit %d, status %q", len(app.dhcpHistory.Entries), app.dhcpHistory.Limit, app.statusText())
	}
	app.clearDHCPHistory()
	if len(app.dhcpHistory.Entries) != 0 || !strings.HasPrefix(app.statusText(), "✓ 已清空") {
		t.Errorf("clear retry: %d entries, status %q", len(app.dhcpHistory.Entries), app.statusText())
	}
}

// TestDHCPHistoryCopyFiltered checks the copy scope: with a filter on, 复制筛选
// copies the rows shown and says how many, 复制全部 copies every record.
func TestDHCPHistoryCopyFiltered(t *testing.T) {
	app := newTestApp(t)
	at := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	app.dhcpHistory.Entries = []model.DHCPHistoryEntry{
		recordAt("以太网", "192.168.1.33", at),
		recordAt("WLAN", "10.20.30.40", at.Add(time.Minute)),
		recordAt("以太网", "192.168.1.34", at.Add(2*time.Minute)),
	}
	app.DHCPHist.Query = "以太网"
	tt := ui.NewTester(app.DHCPHistoryView, 900, 620)
	if !tt.HasText("筛选出 2 条") || !tt.HasText("复制筛选") {
		t.Fatalf("filtered header = %v", tt.Texts())
	}
	if err := tt.Click("复制筛选"); err != nil {
		t.Fatal(err)
	}
	clip := tt.Clipboard()
	if !strings.Contains(clip, "192.168.1.34") || !strings.Contains(clip, "192.168.1.33") || strings.Contains(clip, "10.20.30.40") {
		t.Errorf("copy filtered = %q", clip)
	}
	if !strings.Contains(app.statusText(), "筛选出的 2 条") {
		t.Errorf("status = %q", app.statusText())
	}
	if err := tt.Click("复制全部"); err != nil {
		t.Fatal(err)
	}
	clip = tt.Clipboard()
	if !strings.Contains(clip, "10.20.30.40") || !strings.Contains(clip, "共 3 条") {
		t.Errorf("copy all = %q", clip)
	}
	if !strings.Contains(app.statusText(), "全部 3 条") {
		t.Errorf("status = %q", app.statusText())
	}
}

// TestDHCPHistorySearchOn10000Entries renders the window with 10000 entries:
// the first frame builds the index, a query narrows to one page, and the
// frame shows no line of another page.
func TestDHCPHistorySearchOn10000Entries(t *testing.T) {
	app := newTestApp(t)
	app.dhcpHistory.SetLimit(0, true)
	base := time.Date(2026, 12, 14, 8, 0, 0, 0, time.Local)
	for i := 0; i < 10000; i++ {
		app.dhcpHistory.Record(recordAt("网卡"+strconv.Itoa(i%4), "10."+strconv.Itoa(i/256%256)+"."+strconv.Itoa(i%256)+".7", base.Add(time.Duration(i)*time.Second)), true)
	}
	start := time.Now()
	tt := ui.NewTester(app.DHCPHistoryView, 900, 620)
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("the first frame with 10000 entries took %v", d)
	}
	if !tt.HasText("第 1 / 200 页") || !tt.HasText("已记录 10000 条（无限制）") {
		t.Errorf("first page = %v", tt.Texts())
	}
	if len(tt.Texts()) > 2000 {
		t.Errorf("the frame draws %d texts: more than one page", len(tt.Texts()))
	}
	app.DHCPHist.Query = "网卡3"
	tt.Frame()
	if !tt.HasText("第 1 / 50 页") || !tt.HasText("筛选出 2500 条") {
		t.Errorf("filtered = %v", tt.Texts())
	}
	// The index is reused: the second frame with the same query is fast.
	start = time.Now()
	tt.Frame()
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("a repeated frame took %v", d)
	}
}
