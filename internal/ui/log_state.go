package ui

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"netshift/internal/store"
)

// LogState is the operation log window's state: the last tail read, its
// generation for stale-result isolation, the date/adapter/operation filters,
// the filter cache, and the export/rotation dialog states.
type LogState struct {
	FilterDate      string
	FilterAdapter   string
	FilterOperation string

	Loading   bool
	tail      store.LogTail
	tailKnown bool
	gen       uint64

	filterCached bool
	filterKey    string
	filterText   string
	filterMatch  int
	filterTotal  int

	exporting     bool
	exportDoc     *logExportDoc
	exportGen     uint64
	PendingExport string
	ConfirmExport bool

	ConfirmRotation bool

	asyncForTests bool
	wg            sync.WaitGroup
	pendingMu     sync.Mutex
	pending       []func()
}

func (a *App) logReadAsync() bool { return a.main != nil || a.Log.asyncForTests }

// postLogResult applies a background log read result on the UI thread when
// there is a window; without one it queues it for flushLogReads so tests can
// drain it without racing their assertions.
func (a *App) postLogResult(fn func()) {
	if a.isClosed() {
		return
	}
	if a.main == nil {
		a.Log.pendingMu.Lock()
		a.Log.pending = append(a.Log.pending, fn)
		a.Log.pendingMu.Unlock()
		return
	}
	a.post(fn)
}

// flushLogReads waits for background log tasks (tail reads and exports) to
// finish and drains their queued headless callbacks, including tasks started
// by an earlier callback.
func (a *App) flushLogReads() {
	for {
		a.Log.wg.Wait()
		a.Log.pendingMu.Lock()
		if len(a.Log.pending) == 0 {
			a.Log.pendingMu.Unlock()
			return
		}
		pending := a.Log.pending
		a.Log.pending = nil
		a.Log.pendingMu.Unlock()
		for _, fn := range pending {
			fn()
		}
	}
}

// startLogRead reads maxLines from the end of the log, asynchronously when a
// window is present or a test opts in. Results from an older generation never
// overwrite a newer read. done runs after the result was applied.
func (a *App) startLogRead(maxLines int, done func(tail store.LogTail, err error)) {
	a.Log.gen++
	gen := a.Log.gen
	a.Log.Loading = true
	a.invalidateLogWindow()
	apply := func(tail store.LogTail, err error) {
		if gen != a.Log.gen || a.isClosed() {
			return
		}
		a.applyLogTail(tail, err)
		if done != nil {
			done(tail, err)
		}
	}
	if !a.logReadAsync() {
		tail, err := a.store.ReadLogTail(maxLines)
		apply(tail, err)
		return
	}
	a.Log.wg.Add(1)
	go func() {
		defer a.Log.wg.Done()
		tail, err := a.store.ReadLogTail(maxLines)
		if a.isClosed() {
			return
		}
		a.postLogResult(func() { apply(tail, err) })
	}()
}

func (a *App) applyLogTail(tail store.LogTail, err error) {
	a.Log.Loading = false
	a.Log.tail = tail
	a.Log.tailKnown = true
	a.Log.invalidateFilter()
	if err != nil {
		a.LogText = ""
	} else {
		a.LogText = tail.Text
	}
	a.invalidateLogWindow()
}

func (l *LogState) invalidateFilter() {
	l.filterCached = false
	l.filterKey = ""
}

// logTail returns the tail of the last read for the view. Before the first
// read it falls back to the store's remembered tail, so a view built after a
// direct store read still knows the range.
func (a *App) logTail() (store.LogTail, bool) {
	if a.Log.tailKnown {
		return a.Log.tail, true
	}
	if a.logReadAsync() {
		// A background read may be writing the store's remembered tail; the
		// production view relies only on the applied App state.
		return store.LogTail{}, false
	}
	return a.store.LastLogTail()
}

func (a *App) currentLogFilter() store.LogFilter {
	return store.LogFilter{Date: a.Log.FilterDate, Adapter: a.Log.FilterAdapter, Operation: a.Log.FilterOperation}
}

// displayedLogText returns the text the log window shows after filtering
// (cached per generation and filter values so a frame does not re-split the
// log), the number of matching records out of the total, and whether a
// filter is active.
func (a *App) displayedLogText() (text string, matched, total int, filtered bool) {
	f := a.currentLogFilter()
	if !f.Active() {
		lines := 0
		if a.LogText != "" {
			lines = strings.Count(a.LogText, "\n") + 1
		}
		return a.LogText, lines, lines, false
	}
	key := fmt.Sprintf("%d|%s|%s|%s", a.Log.gen, f.Date, f.Adapter, f.Operation)
	if a.Log.filterCached && a.Log.filterKey == key {
		return a.Log.filterText, a.Log.filterMatch, a.Log.filterTotal, true
	}
	out, m, n := store.FilterLogText(a.LogText, f)
	a.Log.filterKey = key
	a.Log.filterText = out
	a.Log.filterMatch = m
	a.Log.filterTotal = n
	a.Log.filterCached = true
	return out, m, n, true
}

// refreshLog reloads the tail and reports the outcome in the status bar,
// updating only after the asynchronous read applied.
func (a *App) refreshLog() {
	a.startLogRead(logTailLines, func(tail store.LogTail, err error) {
		if err != nil {
			a.setStatus("✗ 读取日志失败：" + err.Error())
			return
		}
		a.setStatus(fmt.Sprintf("✓ 日志已刷新：%s", logRangeText(tail)))
	})
}

func (a *App) invalidateLogWindow() {
	if a.main == nil {
		return
	}
	if a.wins != nil {
		if w, ok := a.wins["log"]; ok && w != nil && !w.IsDestroyed() {
			w.Invalidate()
		}
	}
}

// logRotationActive reports the current session rotation config and notice.
func (a *App) logRotationActive() (store.LogRotationConfig, string, int) {
	return a.store.LogRotation()
}

// enableLogRotation turns on the session-level rotation the user confirmed.
func (a *App) enableLogRotation() {
	if err := a.store.SetLogRotation(true, store.DefaultLogRotationBytes, store.DefaultLogRotationKeep); err != nil {
		a.setStatus("✗ 启用日志轮换失败：" + err.Error())
		return
	}
	a.setStatus(fmt.Sprintf("✓ 已开启日志轮换（本次运行）：%s × %d 份备份，不自动删除已有文件", byteSizeText(store.DefaultLogRotationBytes), store.DefaultLogRotationKeep))
	a.invalidateLogWindow()
}

// disableLogRotation turns off rotation for this session.
func (a *App) disableLogRotation() {
	if err := a.store.SetLogRotation(false, 0, 0); err != nil {
		a.setStatus("✗ 关闭日志轮换失败：" + err.Error())
		return
	}
	a.setStatus("已关闭日志轮换（本次运行）")
	a.invalidateLogWindow()
}

var logExportNow = time.Now
