package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/store"
)

func newBenchApp(b *testing.B) *App {
	app := &App{store: store.New(b.TempDir())}
	app.dhcpHistory = model.NewDHCPHistory()
	app.Loading = false
	return app
}

func benchmarkDHCPHistoryEntries(app *App, n int) {
	app.dhcpHistory.SetLimit(0, true)
	base := time.Date(2026, 12, 15, 8, 0, 0, 0, time.Local)
	for i := 0; i < n; i++ {
		app.dhcpHistory.Record(model.DHCPHistoryEntry{
			Adapter: "网卡" + fmt.Sprint(i%4), IP: fmt.Sprintf("10.%d.%d.7", i/256%256, i%256),
			Mask: "255.255.255.0", Gateway: "192.168.1.1", DNS: []string{"223.5.5.5", "114.114.114.114"},
			Source: "自动检测", At: base.Add(time.Duration(i) * time.Second),
			GUID: fmt.Sprintf("G-%d", i%4), Server: "192.168.1.254", Favorite: i%97 == 0,
		}, true)
	}
}

// BenchmarkDHCPHistoryViewFrame10000 measures one frame of the history window
// with 10000 entries, the first page only (page 1 of 200), including the
// filter index validation and row construction.
func BenchmarkDHCPHistoryViewFrame10000(b *testing.B) {
	app := newBenchApp(b)
	benchmarkDHCPHistoryEntries(app, 10000)
	tt := ui.NewTester(app.DHCPHistoryView, 920, 620)
	tt.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tt.Frame()
	}
}

// BenchmarkDHCPHistoryViewFilteredFrame10000 measures a frame with a query
// matching 2500 entries, still building only the visible page rows.
func BenchmarkDHCPHistoryViewFilteredFrame10000(b *testing.B) {
	app := newBenchApp(b)
	benchmarkDHCPHistoryEntries(app, 10000)
	app.DHCPHist.Query = "网卡3"
	tt := ui.NewTester(app.DHCPHistoryView, 920, 620)
	tt.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tt.Frame()
	}
}

// BenchmarkDHCPHistoryViewMergedFrame10000 measures the merged view over
// 10000 distinct configurations.
func BenchmarkDHCPHistoryViewMergedFrame10000(b *testing.B) {
	app := newBenchApp(b)
	benchmarkDHCPHistoryEntries(app, 10000)
	app.DHCPHist.MergeSameConfig = true
	tt := ui.NewTester(app.DHCPHistoryView, 920, 620)
	tt.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tt.Frame()
	}
}

// BenchmarkLogViewFrameLargeLoaded measures redrawing the log window with the
// default 300 loaded lines and an active filter, the frame path that re-split
// the text on every draw before the filter cache.
func BenchmarkLogViewFrameLargeLoaded(b *testing.B) {
	app := newBenchApp(b)
	var sb strings.Builder
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&sb, "line-%05d 时间：2026-12-15 10:00:00 网卡：以太网\n", i)
	}
	app.LogText = sb.String()
	app.Log.FilterAdapter = "以太网"
	tt := ui.NewTester(app.LogView, 740, 540)
	tt.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tt.Frame()
	}
}

// BenchmarkDHCPHistoryEnqueueSave10000 measures queueing a 10000-entry
// snapshot for the background writer (the UI-side cost, without waiting for
// the disk write).
func BenchmarkDHCPHistoryEnqueueSave10000(b *testing.B) {
	app := newBenchApp(b)
	benchmarkDHCPHistoryEntries(app, 10000)
	app.dhcpAsyncForTests = true
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		app.enqueueDHCPHistorySave(nil)
	}
	b.StopTimer()
	_ = app.flushDHCPHistory()
}
