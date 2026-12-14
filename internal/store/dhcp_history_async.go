package store

import (
	"errors"
	"fmt"
	"sync"

	"netshift/internal/model"
)

// ErrDHCPHistorySuperseded is returned by a synchronous save whose version
// was already superseded by a newer request before it reached the file lock.
// The file is left untouched.
var ErrDHCPHistorySuperseded = errors.New("DHCP 历史保存版本已过期，未写入")

// DHCPHistorySaveResult reports how one versioned DHCP history write ended.
// Superseded means a newer version was requested before this one reached the
// file; the snapshot was dropped instead of overwriting newer state.
type DHCPHistorySaveResult struct {
	Version    uint64
	Written    bool
	Superseded bool
	Err        error
}

// DHCPHistoryWriteStats describes the per-file DHCP history writer, for
// diagnostics and tests.
type DHCPHistoryWriteStats struct {
	Writes          int
	Superseded      int
	Coalesced       int
	MaxPending      int
	Pending         int
	LatestVersion   uint64
	LatestWritten   uint64
	LatestRequested uint64
	LastErr         error
}

type dhcpPendingWrite struct {
	version uint64
	history model.DHCPHistory
	done    func(DHCPHistorySaveResult)
	store   *Store // the store instance that queued this snapshot
}

// dhcpPathQueue is the writer for one dhcp_history.json path. It serializes
// every read and write of that file, assigns monotonically increasing
// versions, and keeps a bounded queue of pending full-history snapshots.
type dhcpPathQueue struct {
	mu       sync.Mutex
	writeMu  sync.Mutex
	cond     *sync.Cond
	next     uint64
	latest   uint64 // highest version requested
	written  uint64 // highest version successfully written
	pending  []*dhcpPendingWrite
	running  bool
	active   bool
	lastErr  error
	writes   int
	dropped  int
	coalesce int
	maxPend  int
}

// dhcpQueueLimit bounds the pending snapshots kept per file. Newer snapshots
// coalesce older pending ones; older leftovers are dropped and reported as
// superseded so a slow writer never grows without bound.
var dhcpQueueLimit = 8

// dhcpWriteHook, when set by a test, runs in the writer goroutine after a
// pending snapshot was taken and before the file lock is acquired, so tests
// can hold a write in flight and queue newer versions behind it.
var dhcpWriteHook func(version uint64)

var dhcpQueues = struct {
	sync.Mutex
	m map[string]*dhcpPathQueue
}{m: map[string]*dhcpPathQueue{}}

func dhcpQueueFor(path string) *dhcpPathQueue {
	dhcpQueues.Lock()
	defer dhcpQueues.Unlock()
	q := dhcpQueues.m[path]
	if q == nil {
		q = &dhcpPathQueue{}
		q.cond = sync.NewCond(&q.mu)
		dhcpQueues.m[path] = q
	}
	return q
}

// BeginDHCPHistorySave reserves the next version for a change to the DHCP
// history. Every mutation goes through this or a store save so older queued
// snapshots can be recognized as stale.
func (s *Store) BeginDHCPHistorySave() uint64 {
	q := dhcpQueueFor(s.DHCPHistoryPath())
	q.mu.Lock()
	defer q.mu.Unlock()
	q.next++
	v := q.next
	if v > q.latest {
		q.latest = v
	}
	return v
}

// SaveDHCPHistory writes the history synchronously under a fresh version,
// using the same per-file serialization as the asynchronous writer.
func (s *Store) SaveDHCPHistory(h model.DHCPHistory) error {
	return s.SaveDHCPHistoryAtVersion(h, s.BeginDHCPHistorySave())
}

// SaveDHCPHistoryAtVersion writes h synchronously as version. It keeps the
// file serialization and supersedes any older queued asynchronous snapshot.
func (s *Store) SaveDHCPHistoryAtVersion(h model.DHCPHistory, version uint64) error {
	q := dhcpQueueFor(s.DHCPHistoryPath())
	q.mu.Lock()
	if version == 0 {
		q.next++
		version = q.next
	}
	if version > q.next {
		q.next = version
	}
	if version > q.latest {
		q.latest = version
	}
	q.mu.Unlock()

	q.writeMu.Lock()
	q.mu.Lock()
	if version < q.latest || version <= q.written {
		latest, written := q.latest, q.written
		q.mu.Unlock()
		q.writeMu.Unlock()
		return fmt.Errorf("%w（版本 %d，最新请求 %d，已写入 %d）", ErrDHCPHistorySuperseded, version, latest, written)
	}
	q.mu.Unlock()
	err := s.saveDHCPHistoryLocked(h)
	// Update the committed state in commit order while still holding the
	// file lock, so a later (or late-reported) version never overwrites it.
	q.mu.Lock()
	if err == nil {
		if version > q.written {
			q.written = version
		}
		q.writes++
		q.lastErr = nil
	} else {
		q.lastErr = err
	}
	q.cond.Broadcast()
	q.mu.Unlock()
	q.writeMu.Unlock()
	return err
}

// EnqueueDHCPHistorySave queues a snapshot of h at version for the per-file
// writer. h must be a copy the caller no longer mutates (Clone/NormalizedCopy):
// the queue owns it. Older pending snapshots are merged into the newer one, the
// queue stays bounded by dhcpQueueLimit, and work runs on a background
// goroutine. done, when non-nil, is called once with the write result.
func (s *Store) EnqueueDHCPHistorySave(h model.DHCPHistory, version uint64, done func(DHCPHistorySaveResult)) uint64 {
	q := dhcpQueueFor(s.DHCPHistoryPath())
	var notify []func()
	q.mu.Lock()
	if version == 0 {
		q.next++
		version = q.next
	}
	if version > q.next {
		q.next = version
	}
	if version < q.latest || version <= q.written {
		q.dropped++
		q.mu.Unlock()
		if done != nil {
			done(DHCPHistorySaveResult{Version: version, Superseded: true})
		}
		return version
	}
	q.latest = version

	keep := q.pending[:0]
	for _, p := range q.pending {
		if p.version <= version {
			q.coalesce++
			if p.done != nil {
				old := p
				notify = append(notify, func() {
					old.done(DHCPHistorySaveResult{Version: old.version, Superseded: true})
				})
			}
			continue
		}
		keep = append(keep, p)
	}
	q.pending = keep
	limit := dhcpQueueLimit
	if limit < 1 {
		limit = 1
	}
	for len(q.pending) >= limit {
		old := q.pending[0]
		q.pending = q.pending[1:]
		q.dropped++
		if old.done != nil {
			notify = append(notify, func() {
				old.done(DHCPHistorySaveResult{Version: old.version, Superseded: true})
			})
		}
	}
	q.pending = append(q.pending, &dhcpPendingWrite{version: version, history: h, done: done, store: s})
	if len(q.pending) > q.maxPend {
		q.maxPend = len(q.pending)
	}
	if !q.running {
		q.running = true
		go q.drain(s)
	}
	q.mu.Unlock()
	for _, fn := range notify {
		fn()
	}
	return version
}

// drain writes pending snapshots one at a time until the queue is empty.
// Each snapshot is written through the Store instance that queued it, even
// when several stores share the same file path.
func (q *dhcpPathQueue) drain(s *Store) {
	for {
		q.mu.Lock()
		if len(q.pending) == 0 {
			q.running = false
			q.cond.Broadcast()
			q.mu.Unlock()
			return
		}
		p := q.pending[0]
		q.pending = q.pending[1:]
		if p.version < q.latest || p.version <= q.written {
			q.dropped++
			q.mu.Unlock()
			q.callDone(p, DHCPHistorySaveResult{Version: p.version, Superseded: true})
			continue
		}
		q.active = true
		q.mu.Unlock()

		if hook := dhcpWriteHook; hook != nil {
			hook(p.version)
		}
		owner := p.store
		if owner == nil {
			owner = s
		}
		q.writeMu.Lock()
		q.mu.Lock()
		stale := p.version < q.latest || p.version <= q.written
		q.mu.Unlock()
		var err error
		if !stale {
			err = owner.saveDHCPHistoryLocked(p.history)
			// Record commit order under the file lock before any later
			// snapshot can commit or a late callback can run.
			q.mu.Lock()
			if err == nil {
				if p.version > q.written {
					q.written = p.version
				}
				q.writes++
				q.lastErr = nil
			} else {
				q.lastErr = err
			}
			q.cond.Broadcast()
			q.mu.Unlock()
		} else {
			// A stale snapshot is no commit: it must leave written and
			// lastErr of the newer committed state untouched.
			q.mu.Lock()
			q.dropped++
			q.mu.Unlock()
		}
		q.writeMu.Unlock()

		res := DHCPHistorySaveResult{Version: p.version, Written: !stale && err == nil, Superseded: stale, Err: err}
		// Deliver the result before marking the queue idle, so a caller that
		// flushes sees the UI result applied.
		q.callDone(p, res)

		q.mu.Lock()
		q.active = false
		q.cond.Broadcast()
		q.mu.Unlock()
	}
}

func (q *dhcpPathQueue) callDone(p *dhcpPendingWrite, res DHCPHistorySaveResult) {
	if p.done != nil {
		p.done(res)
	}
}

// FlushDHCPHistory waits until every queued write of this file finished and
// returns the last write error, if any. It is called before exit so pending
// high-frequency saves are committed first.
func (s *Store) FlushDHCPHistory() error {
	q := dhcpQueueFor(s.DHCPHistoryPath())
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.pending) > 0 || q.running || q.active {
		q.cond.Wait()
	}
	return q.lastErr
}

// DHCPHistoryWriteStats returns a snapshot of this file's writer state.
func (s *Store) DHCPHistoryWriteStats() DHCPHistoryWriteStats {
	q := dhcpQueueFor(s.DHCPHistoryPath())
	q.mu.Lock()
	defer q.mu.Unlock()
	return DHCPHistoryWriteStats{
		Writes:          q.writes,
		Superseded:      q.dropped,
		Coalesced:       q.coalesce,
		MaxPending:      q.maxPend,
		Pending:         len(q.pending),
		LatestVersion:   q.next,
		LatestWritten:   q.written,
		LatestRequested: q.latest,
		LastErr:         q.lastErr,
	}
}
