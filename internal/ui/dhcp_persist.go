package ui

import (
	"fmt"
	"time"

	"netshift/internal/model"
	"netshift/internal/store"
)

// dhcpPersistAsync reports whether DHCP history saves should run on the
// per-file background writer. A real window always uses it; headless callers
// (tests) keep the synchronous behavior unless a test opts in.
func (a *App) dhcpPersistAsync() bool {
	return a.main != nil || a.dhcpAsyncForTests
}

// postDHCPResult applies a background save result on the UI thread when there
// is a window; without one it queues the result for flushDHCPHistory so a
// headless test can drain it itself instead of racing its own assertions.
func (a *App) postDHCPResult(fn func()) {
	if a.isClosed() {
		return
	}
	if a.main == nil {
		a.dhcpResultMu.Lock()
		a.dhcpResults = append(a.dhcpResults, fn)
		a.dhcpResultMu.Unlock()
		return
	}
	a.post(fn)
}

// saveDHCPHistorySync saves the current history synchronously at a fresh
// version so any older queued snapshot is superseded.
func (a *App) saveDHCPHistorySync() error {
	if err := a.LaunchWriteBlocked(); err != nil {
		return err
	}
	ver := a.store.BeginDHCPHistorySave()
	a.dhcpVersion = ver
	err := a.store.SaveDHCPHistoryAtVersion(a.dhcpHistory, ver)
	if err == nil {
		a.dhcpPersisted = a.dhcpHistory.NormalizedCopy()
	}
	return err
}

// enqueueDHCPHistorySave queues a snapshot of the current history for the
// background writer at a fresh version. done is called with the write result
// on a goroutine safe for postDHCPResult; the caller must not mutate the
// snapshot afterwards (Clone gives the queue its own copy).
func (a *App) enqueueDHCPHistorySave(done func(store.DHCPHistorySaveResult)) uint64 {
	ver := a.store.BeginDHCPHistorySave()
	a.dhcpVersion = ver
	a.store.EnqueueDHCPHistorySave(a.dhcpHistory.Clone(), ver, done)
	return ver
}

// restoreDHCPAfterFailedSave restores the last committed history after a
// synchronous save failure so memory matches the file: it reads the file back
// and falls back to the supplied before-image only when the file cannot be
// read.
func (a *App) restoreDHCPAfterFailedSave(fallback model.DHCPHistory) {
	if h, err := a.store.LoadDHCPHistory(); err == nil {
		if model.SameHistoryContent(h, fallback) {
			// Keep the exact in-memory values (time instants with monotonic
			// readings, DNS slices) when they are what the file holds.
			a.dhcpHistory = fallback
		} else {
			a.dhcpHistory = h
		}
	} else {
		a.dhcpHistory = fallback
	}
	a.syncDHCPHistLimit()
}

// rollbackDHCPAsyncFailure makes memory match the file again after the
// current version's asynchronous save failed: it reloads the last committed
// history, or falls back to the last persisted snapshot when the file cannot
// be read. Older versions never roll back newer state.
func (a *App) rollbackDHCPAsyncFailure(errText string, fallback model.DHCPHistory) {
	if h, err := a.store.LoadDHCPHistory(); err == nil {
		a.dhcpHistory = h
	} else if len(a.dhcpPersisted.Entries) > 0 || a.dhcpPersisted.Limit > 0 || a.dhcpPersisted.Unlimited {
		a.dhcpHistory = a.dhcpPersisted.Clone()
	} else {
		a.dhcpHistory = fallback.Clone()
	}
	a.syncDHCPHistLimit()
	a.dhcpHistoryErr = "保存 DHCP 历史失败（本次记录已撤销，下次刷新或采集时重试）：" + errText
}

// flushDHCPHistory commits queued DHCP history writes and drains any
// headless result callbacks; Shutdown calls the store flush directly.
func (a *App) flushDHCPHistory() error {
	if a.store == nil {
		return nil
	}
	err := a.store.FlushDHCPHistory()
	for {
		a.dhcpResultMu.Lock()
		n := len(a.dhcpResults)
		if n == 0 {
			a.dhcpResultMu.Unlock()
			return err
		}
		pending := a.dhcpResults
		a.dhcpResults = nil
		a.dhcpResultMu.Unlock()
		for _, fn := range pending {
			fn()
		}
	}
}

// reportDHCPFlushFailure records a Shutdown flush failure in the error state
// and in the operation log. It is safe without a store and after the app is
// marked closed.
func (a *App) reportDHCPFlushFailure(err error) {
	if err == nil {
		return
	}
	msg := "退出前保存 DHCP 历史失败：" + err.Error()
	a.dhcpHistoryErr = msg
	a.mu.Lock()
	a.status = "✗ " + msg
	a.mu.Unlock()
	if a.store != nil {
		_ = a.store.AppendLog(fmt.Sprintf("[%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), msg))
	}
}
