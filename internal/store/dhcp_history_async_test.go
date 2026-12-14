package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"netshift/internal/model"
)

func asyncLease(ip string, seq int) model.DHCPHistory {
	h := model.DHCPHistory{Unlimited: true}
	h.Record(model.DHCPHistoryEntry{Adapter: "以太网", IP: ip, Mask: "255.255.255.0",
		Gateway: "192.168.1.1", DNS: []string{"223.5.5.5"}, Source: "自动检测",
		At: time.Date(2026, 12, 15, 8, 0, seq, 0, time.Local), Favorite: seq == 0}, true)
	return h
}

// TestDHCPAsyncQueuedWritesCoalesceAndBounded holds one write in flight and
// enqueues a burst of newer versions: older pending snapshots are merged into
// the newest, the queue never grows past its bound, and the final file is
// the newest version's content (an old task never overwrites it).
func TestDHCPAsyncQueuedWritesCoalesceAndBounded(t *testing.T) {
	s := New(t.TempDir())
	limit := dhcpQueueLimit
	dhcpQueueLimit = 3
	defer func() { dhcpQueueLimit = limit }()
	entered := make(chan uint64, 8)
	release := make(chan struct{})
	var firstOnce sync.Once
	dhcpWriteHook = func(v uint64) {
		firstOnce.Do(func() {
			entered <- v
			<-release
		})
	}
	defer func() { dhcpWriteHook = nil }()

	results := make(chan DHCPHistorySaveResult, 16)
	first := s.BeginDHCPHistorySave()
	s.EnqueueDHCPHistorySave(asyncLease("10.0.0.1", 1), first, func(r DHCPHistorySaveResult) { results <- r })
	if v := <-entered; v != first {
		t.Fatalf("writer entered with version %d, want %d", v, first)
	}
	var last uint64
	for i := 2; i <= 8; i++ {
		v := s.BeginDHCPHistorySave()
		last = v
		s.EnqueueDHCPHistorySave(asyncLease(fmt.Sprintf("10.0.0.%d", i), i), v, func(r DHCPHistorySaveResult) { results <- r })
	}
	st := s.DHCPHistoryWriteStats()
	if st.Pending > 3 || st.MaxPending > 3 {
		t.Fatalf("queue exceeded bound 3: pending %d max %d", st.Pending, st.MaxPending)
	}
	if st.Coalesced == 0 {
		t.Fatalf("pending snapshots were not coalesced: %+v", st)
	}
	close(release)
	if err := s.FlushDHCPHistory(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	loaded, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].IP != "10.0.0.8" {
		t.Fatalf("file holds %+v, want the newest version's snapshot", loaded.Entries)
	}
	// The first version was in flight before newer versions arrived; it is
	// either written before the newest or skipped, but never wins.
	for _, res := range drainResults(results) {
		if res.Version == first && res.Written {
			// It may write before the newest; still the newest must follow.
			continue
		}
	}
	st = s.DHCPHistoryWriteStats()
	if st.LatestWritten != last {
		t.Errorf("latest written = %d, want newest version %d", st.LatestWritten, last)
	}
	if st.Superseded == 0 {
		t.Errorf("superseded count = 0, want dropped stale snapshots recorded")
	}
}

func drainResults(ch chan DHCPHistorySaveResult) []DHCPHistorySaveResult {
	var out []DHCPHistorySaveResult
	for {
		select {
		case r := <-ch:
			out = append(out, r)
		default:
			return out
		}
	}
}

// TestDHCPAsyncOldVersionCannotOverwriteNewer checks version isolation: while
// an old snapshot waits before its file lock, a newer synchronous version is
// written; the old task then sees it is superseded and leaves the file alone.
func TestDHCPAsyncOldVersionCannotOverwriteNewer(t *testing.T) {
	s := New(t.TempDir())
	entered := make(chan struct{})
	release := make(chan struct{})
	dhcpWriteHook = func(v uint64) {
		close(entered)
		<-release
	}
	defer func() { dhcpWriteHook = nil }()

	done := make(chan DHCPHistorySaveResult, 1)
	old := s.BeginDHCPHistorySave()
	s.EnqueueDHCPHistorySave(asyncLease("10.0.0.1", 1), old, func(r DHCPHistorySaveResult) { done <- r })
	<-entered
	newer := s.BeginDHCPHistorySave()
	if err := s.SaveDHCPHistoryAtVersion(asyncLease("10.0.0.2", 2), newer); err != nil {
		t.Fatal(err)
	}
	close(release)
	res := <-done
	if !res.Superseded || res.Written {
		t.Fatalf("old version result = %+v, want superseded and not written", res)
	}
	loaded, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].IP != "10.0.0.2" {
		t.Fatalf("old task overwrote newer snapshot: %+v", loaded.Entries)
	}
}

// TestDHCPAsyncFailureLeavesFileAndKeepsFavoriteLimit checks a blocked file:
// the queued save reports its error, the old file stays whole, and favorites
// and the configured limit are preserved in the queued snapshot.
func TestDHCPAsyncFailureLeavesFileAndKeepsFavoriteLimit(t *testing.T) {
	s := New(t.TempDir())
	base := asyncLease("10.0.0.9", 1)
	base.Limit = 120
	if err := s.SaveDHCPHistory(base); err != nil {
		t.Fatal(err)
	}
	h := model.DHCPHistory{Limit: 120}
	h.Entries = append(h.Entries, model.DHCPHistoryEntry{Adapter: "以太网", IP: "10.0.0.10", Mask: "255.255.255.0", At: time.Now(), Favorite: true})
	h.Entries = append(h.Entries, model.DHCPHistoryEntry{Adapter: "以太网", IP: "10.0.0.11", Mask: "255.255.255.0", At: time.Now()})
	if err := os.Mkdir(s.DHCPHistoryPath()+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	done := make(chan DHCPHistorySaveResult, 1)
	v := s.BeginDHCPHistorySave()
	s.EnqueueDHCPHistorySave(h.Clone(), v, func(r DHCPHistorySaveResult) { done <- r })
	res := <-done
	if res.Err == nil || res.Written || res.Superseded {
		t.Fatalf("blocked save result = %+v", res)
	}
	if err := s.FlushDHCPHistory(); err == nil {
		t.Error("flush did not return the last write error")
	}
	loaded, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].IP != "10.0.0.9" || loaded.Limit != 120 {
		t.Fatalf("failed save changed the file: %+v", loaded)
	}
	if err := os.Remove(s.DHCPHistoryPath() + ".tmp"); err != nil {
		t.Fatal(err)
	}
	// After clearing the fault, the same snapshot now saves with the favorite
	// and the limit intact.
	if err := s.SaveDHCPHistoryAtVersion(h, s.BeginDHCPHistorySave()); err != nil {
		t.Fatal(err)
	}
	loaded, err = s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Limit != 120 || len(loaded.Entries) != 2 || !loaded.Entries[0].Favorite {
		t.Fatalf("saved history lost limit or favorite: %+v", loaded)
	}
}

func TestDHCPAsyncFlushCommitsBeforeExit(t *testing.T) {
	s := New(t.TempDir())
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	dhcpWriteHook = func(uint64) {
		once.Do(func() { close(entered) })
		<-release
	}
	defer func() { dhcpWriteHook = nil }()
	for i := 1; i <= 5; i++ {
		v := s.BeginDHCPHistorySave()
		s.EnqueueDHCPHistorySave(asyncLease(fmt.Sprintf("10.0.0.%d", i), i), v, nil)
	}
	<-entered
	flushed := make(chan error, 1)
	go func() { flushed <- s.FlushDHCPHistory() }()
	select {
	case err := <-flushed:
		t.Fatalf("flush returned before pending write finished: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err := <-flushed; err != nil {
		t.Fatalf("flush: %v", err)
	}
	loaded, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].IP != "10.0.0.5" {
		t.Fatalf("pending write not committed before exit: %+v", loaded.Entries)
	}
}

// TestDHCPAsyncManyConcurrentEnqueuesKeepLatest uses a WaitGroup of
// concurrent reservations and enqueues, then verifies the newest version's
// snapshot is the one on disk and the queue stayed bounded.
func TestDHCPAsyncManyConcurrentEnqueuesKeepLatest(t *testing.T) {
	s := New(t.TempDir())
	limit := dhcpQueueLimit
	dhcpQueueLimit = 2
	defer func() { dhcpQueueLimit = limit }()
	const n = 40
	var wg sync.WaitGroup
	versions := make(chan uint64, n)
	for i := 1; i <= n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			v := s.BeginDHCPHistorySave()
			versions <- v
			s.EnqueueDHCPHistorySave(asyncLease(fmt.Sprintf("10.0.1.%d", i), i), v, nil)
		}(i)
	}
	wg.Wait()
	close(versions)
	var newest uint64
	for v := range versions {
		if v > newest {
			newest = v
		}
	}
	if err := s.FlushDHCPHistory(); err != nil {
		t.Fatal(err)
	}
	st := s.DHCPHistoryWriteStats()
	if st.MaxPending > 2 {
		t.Fatalf("max pending %d exceeded bound 2", st.MaxPending)
	}
	if st.LatestWritten != newest {
		t.Fatalf("latest written %d, want newest reserved version %d", st.LatestWritten, newest)
	}
	loaded, err := s.LoadDHCPHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Entries) == 0 || !strings.HasPrefix(loaded.Entries[0].IP, "10.0.1.") {
		t.Fatalf("file content = %+v", loaded.Entries)
	}
	if st.Writes > n {
		t.Errorf("writes %d exceeded enqueues %d", st.Writes, n)
	}
}

func TestDHCPAsyncQueueFileSerialization(t *testing.T) {
	dir := t.TempDir()
	a, b := New(dir), New(dir)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(2)
		s := a
		if i%2 == 1 {
			s = b
		}
		go func(i int) {
			defer wg.Done()
			v := a.BeginDHCPHistorySave()
			s.EnqueueDHCPHistorySave(asyncLease(fmt.Sprintf("10.2.0.%d", i), i), v, nil)
		}(i)
		go func(i int) {
			defer wg.Done()
			err := a.SaveDHCPHistoryAtVersion(asyncLease(fmt.Sprintf("10.3.0.%d", i), i), a.BeginDHCPHistorySave())
			if err != nil && !errors.Is(err, ErrDHCPHistorySuperseded) {
				t.Errorf("sync save: %v", err)
			}
		}(i)
	}
	wg.Wait()
	_ = a.FlushDHCPHistory()
	if _, err := os.Stat(filepath.Join(dir, DHCPHistoryFile)); err != nil {
		t.Fatal(err)
	}
	if got, err := b.LoadDHCPHistory(); err != nil || len(got.Entries) == 0 {
		t.Fatalf("file after concurrent stores: %+v, %v", got.Entries, err)
	}
}
