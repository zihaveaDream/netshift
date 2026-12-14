package store

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
)

// TestSyncSaveStaleVersionReturnsErrorAndLeavesNewerFile reproduces the
// reported regression: v2 is committed first, then a stale v1 sync save must
// fail with an explicit superseded error instead of writing its old snapshot.
func TestSyncSaveStaleVersionReturnsErrorAndLeavesNewerFile(t *testing.T) {
	s := New(t.TempDir())
	v1 := s.BeginDHCPHistorySave()
	v2 := s.BeginDHCPHistorySave()
	if err := s.SaveDHCPHistoryAtVersion(asyncLease("10.0.0.2", 2), v2); err != nil {
		t.Fatalf("v2 save: %v", err)
	}
	err := s.SaveDHCPHistoryAtVersion(asyncLease("10.0.0.1", 1), v1)
	if err == nil || !errors.Is(err, ErrDHCPHistorySuperseded) {
		t.Fatalf("stale v1 save error = %v, want ErrDHCPHistorySuperseded", err)
	}
	if !strings.Contains(err.Error(), "1") || !strings.Contains(err.Error(), "2") {
		t.Errorf("stale error does not name versions: %v", err)
	}
	loaded, loadErr := s.LoadDHCPHistory()
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].IP != "10.0.0.2" {
		t.Fatalf("file after stale save = %+v, want the newer 10.0.0.2", loaded.Entries)
	}
	st := s.DHCPHistoryWriteStats()
	if st.LatestWritten != v2 || st.Writes != 1 || st.LastErr != nil {
		t.Fatalf("stats after stale save = %+v, want written %d, one write, nil lastErr", st, v2)
	}
}

// TestSaveVersionStateFollowsCommitOrderAndLateResult holds an old async write
// back with a hook, commits a newer version, makes an even newer sync save
// fail, then releases the old task: written/lastErr must keep the commit order
// and the late superseded callback must not overwrite the newer failure state.
func TestSaveVersionStateFollowsCommitOrderAndLateResult(t *testing.T) {
	s := New(t.TempDir())
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	dhcpWriteHook = func(uint64) {
		once.Do(func() {
			close(entered)
			<-release
		})
	}
	defer func() { dhcpWriteHook = nil }()

	done := make(chan DHCPHistorySaveResult, 1)
	v1 := s.BeginDHCPHistorySave()
	s.EnqueueDHCPHistorySave(asyncLease("10.0.0.1", 1), v1, func(r DHCPHistorySaveResult) { done <- r })
	<-entered

	v2 := s.BeginDHCPHistorySave()
	if err := s.SaveDHCPHistoryAtVersion(asyncLease("10.0.0.2", 2), v2); err != nil {
		t.Fatalf("v2 save: %v", err)
	}
	tmp := s.DHCPHistoryPath() + ".tmp"
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	v3 := s.BeginDHCPHistorySave()
	err3 := s.SaveDHCPHistoryAtVersion(asyncLease("10.0.0.3", 3), v3)
	if err3 == nil || errors.Is(err3, ErrDHCPHistorySuperseded) {
		t.Fatalf("v3 blocked save error = %v, want a write failure", err3)
	}
	st := s.DHCPHistoryWriteStats()
	if st.LatestWritten != v2 || !errors.Is(st.LastErr, err3) || st.LatestRequested != v3 {
		t.Fatalf("stats before releasing old write = %+v, want written %d, lastErr %v, latest %d", st, v2, err3, v3)
	}

	close(release)
	res := <-done
	if !res.Superseded || res.Written || res.Err != nil {
		t.Fatalf("late old write result = %+v, want superseded without error", res)
	}
	if err := s.FlushDHCPHistory(); !errors.Is(err, err3) {
		t.Fatalf("flush error = %v, want the newer commit failure %v", err, err3)
	}
	st = s.DHCPHistoryWriteStats()
	if st.LatestWritten != v2 || !errors.Is(st.LastErr, err3) || st.LatestRequested != v3 {
		t.Fatalf("late callback overwrote newer state: %+v, want written %d, lastErr %v, latest %d", st, v2, err3, v3)
	}
	loaded, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].IP != "10.0.0.2" {
		t.Fatalf("file after late old write = %+v, want 10.0.0.2", loaded.Entries)
	}

	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	v4 := s.BeginDHCPHistorySave()
	if err := s.SaveDHCPHistoryAtVersion(asyncLease("10.0.0.4", 4), v4); err != nil {
		t.Fatalf("v4 save after fix: %v", err)
	}
	st = s.DHCPHistoryWriteStats()
	if st.LatestWritten != v4 || st.LastErr != nil {
		t.Fatalf("stats after newer success = %+v, want written %d and nil lastErr", st, v4)
	}
}

// TestQueuedWritesUseOwningStoreInstance starts the drain goroutine on store
// A, then queues store B's snapshot while A's completion callback is held:
// the same drain goroutine must write B's snapshot through store B, so each
// store's own write state follows its own commits.
func TestQueuedWritesUseOwningStoreInstance(t *testing.T) {
	dir := t.TempDir()
	sA := New(dir)
	sB := New(dir)

	doneA := make(chan struct{})
	releaseA := make(chan struct{})
	v1 := sA.BeginDHCPHistorySave()
	sA.EnqueueDHCPHistorySave(asyncLease("10.0.0.1", 1), v1, func(res DHCPHistorySaveResult) {
		if !res.Written || res.Err != nil {
			t.Errorf("A result = %+v", res)
		}
		close(doneA)
		<-releaseA
	})
	<-doneA

	doneB := make(chan DHCPHistorySaveResult, 1)
	v2 := sB.BeginDHCPHistorySave()
	sB.EnqueueDHCPHistorySave(asyncLease("10.0.0.2", 2), v2, func(res DHCPHistorySaveResult) { doneB <- res })
	close(releaseA)
	resB := <-doneB
	if !resB.Written || resB.Superseded || resB.Err != nil {
		t.Fatalf("B result = %+v, want written", resB)
	}
	if err := sA.FlushDHCPHistory(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if sA.writes != 1 || sB.writes != 1 {
		t.Fatalf("per-store writes: A=%d B=%d, want 1 and 1 (queued snapshot must use its own store)", sA.writes, sB.writes)
	}
	if sA.saved == nil || sB.saved == nil || sB.saved.entries[0].IP != "10.0.0.2" {
		t.Fatalf("per-store saved state A=%+v B=%+v", sA.saved, sB.saved)
	}
	loaded, err := sA.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].IP != "10.0.0.2" {
		t.Fatalf("final file = %+v, want B's 10.0.0.2", loaded.Entries)
	}
}

// TestFlushErrorSurvivesNoPendingWork checks the last commit error stays
// available to Shutdown even after the queue is idle, then clears on a later
// successful commit.
func TestFlushErrorSurvivesNoPendingWork(t *testing.T) {
	s := New(t.TempDir())
	tmp := s.DHCPHistoryPath() + ".tmp"
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	err := s.SaveDHCPHistory(asyncLease("10.0.0.1", 1))
	if err == nil {
		t.Fatal("blocked save succeeded")
	}
	if flushErr := s.FlushDHCPHistory(); !errors.Is(flushErr, err) {
		t.Fatalf("flush error = %v, want %v", flushErr, err)
	}
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDHCPHistory(asyncLease("10.0.0.2", 2)); err != nil {
		t.Fatal(err)
	}
	if flushErr := s.FlushDHCPHistory(); flushErr != nil {
		t.Fatalf("flush after later success = %v, want nil", flushErr)
	}
}
