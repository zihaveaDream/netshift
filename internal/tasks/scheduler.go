// Package tasks serializes jobs per resource and keeps the results of
// superseded jobs away from whoever asked for them: one job per key at a
// time, a context per job that Cancel ends, and IsCurrent to tell a job that
// still owns its key from one that was cancelled or ended while it ran.
//
// The zero-value Scheduler is ready to use.
package tasks

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Key names the resource a job holds, e.g. an adapter's GUID.
type Key string

// BusyError reports that another job already holds the key.
type BusyError struct {
	Key Key
	ID  uint64
}

func (e BusyError) Error() string {
	return fmt.Sprintf("%s 正在执行任务 #%d", e.Key, e.ID)
}

// Task is a running job: what Begin handed out and what End takes back.
type Task struct {
	ID     uint64
	Key    Key
	ctx    context.Context
	cancel context.CancelFunc
}

// Context ends when the job is cancelled, times out or the scheduler is
// cancelled wholesale; a job checks it between its steps.
func (t *Task) Context() context.Context { return t.ctx }

// Done is Context().Done().
func (t *Task) Done() <-chan struct{} { return t.ctx.Done() }

// Err is Context().Err().
func (t *Task) Err() error { return t.ctx.Err() }

// Scheduler holds the active jobs, one per key.
type Scheduler struct {
	mu     sync.Mutex
	active map[Key]*Task
	next   uint64
}

// Begin starts the job for key, with a context that ends after timeout (when
// positive). A job already holding the key makes it fail with BusyError:
// the caller reports that and does not write.
func (s *Scheduler) Begin(key Key, timeout time.Duration) (*Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		s.active = map[Key]*Task{}
	}
	if cur, ok := s.active[key]; ok {
		return nil, BusyError{Key: key, ID: cur.ID}
	}
	s.next++
	var (
		taskCtx context.Context
		cancel  context.CancelFunc
	)
	if timeout > 0 {
		taskCtx, cancel = context.WithTimeout(context.Background(), timeout)
	} else {
		taskCtx, cancel = context.WithCancel(context.Background())
	}
	t := &Task{ID: s.next, Key: key, ctx: taskCtx, cancel: cancel}
	s.active[key] = t
	return t, nil
}

// Cancel ends the active job of key, if any, and reports whether there was
// one. The job's Context is done; the key stays taken until the job's End.
func (s *Scheduler) Cancel(key Key) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.active[key]; ok {
		t.cancel()
		return true
	}
	return false
}

// CancelAll ends every active job and reports how many there were.
func (s *Scheduler) CancelAll() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, t := range s.active {
		t.cancel()
		n++
	}
	return n
}

// End finishes t and frees its key. Ending a task twice, or one that is no
// longer the active job of its key, changes nothing.
func (s *Scheduler) End(t *Task) {
	if t == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t.cancel()
	if cur, ok := s.active[t.Key]; ok && cur == t {
		delete(s.active, t.Key)
	}
}

// IsCurrent reports whether t is still the active job of its key: a result
// callback may run only then, as one from a cancelled, ended or replaced job
// would paint over what came after it.
func (s *Scheduler) IsCurrent(t *Task) bool {
	if t == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.active[t.Key]
	return ok && cur == t
}

// Active returns the active job of key.
func (s *Scheduler) Active(key Key) (*Task, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.active[key]
	return t, ok
}

// Count is the number of active jobs.
func (s *Scheduler) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.active)
}
