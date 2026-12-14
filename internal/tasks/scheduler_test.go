package tasks

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSchedulerOneJobPerKey(t *testing.T) {
	var s Scheduler
	a, err := s.Begin("nic-a", 0)
	if err != nil || a.ID != 1 || a.Key != "nic-a" || s.Count() != 1 {
		t.Fatalf("begin = %+v, %v count=%d", a, err, s.Count())
	}
	if _, err := s.Begin("nic-a", 0); err == nil {
		t.Fatal("a second job for the same key was allowed")
	} else {
		var busy BusyError
		if !errors.As(err, &busy) || busy.Key != "nic-a" || busy.ID != 1 {
			t.Errorf("busy error = %v", err)
		}
	}
	// Another key is free.
	b, err := s.Begin("nic-b", 0)
	if err != nil || b.ID != 2 || s.Count() != 2 {
		t.Fatalf("begin other key = %+v, %v count=%d", b, err, s.Count())
	}
	// Ending frees the key; the next job gets a new ID.
	s.End(a)
	if s.Count() != 1 || s.IsCurrent(a) {
		t.Errorf("after End: count=%d current=%v", s.Count(), s.IsCurrent(a))
	}
	a2, err := s.Begin("nic-a", 0)
	if err != nil || a2.ID != 3 || !s.IsCurrent(a2) || s.IsCurrent(a) {
		t.Errorf("re-begin = %+v, %v current(new)=%v current(old)=%v", a2, err, s.IsCurrent(a2), s.IsCurrent(a))
	}
	// Ending twice, or a task that was replaced, changes nothing.
	s.End(a)
	if s.Count() != 2 || !s.IsCurrent(a2) {
		t.Errorf("stale End: count=%d current=%v", s.Count(), s.IsCurrent(a2))
	}
	s.End(a2)
	s.End(b)
	s.End(nil)
	if s.Count() != 0 {
		t.Errorf("count after all ends = %d", s.Count())
	}
}

func TestSchedulerCancelAndTimeout(t *testing.T) {
	var s Scheduler
	a, _ := s.Begin("nic", time.Hour)
	if s.Cancel("other") {
		t.Error("Cancel reported a job that does not exist")
	}
	if !s.Cancel("nic") {
		t.Fatal("Cancel did not find the job")
	}
	select {
	case <-a.Done():
	case <-time.After(time.Second):
		t.Fatal("the cancelled job's context did not end")
	}
	if !errors.Is(a.Err(), context.Canceled) {
		t.Errorf("Err = %v, want Canceled", a.Err())
	}
	// Cancelled, not ended: the key is still taken until End.
	if _, err := s.Begin("nic", 0); err == nil {
		t.Error("a cancelled job lost its key before End")
	}
	if cur, ok := s.Active("nic"); !ok || cur != a {
		t.Errorf("Active = %v, %v", cur, ok)
	}
	s.End(a)
	b, _ := s.Begin("nic", 0)
	if s.CancelAll() != 1 {
		t.Error("CancelAll did not count the job")
	}
	if b.Err() == nil {
		t.Error("CancelAll left the job's context alone")
	}
	s.End(b)

	// The timeout ends the job's context on its own.
	c, _ := s.Begin("nic", 20*time.Millisecond)
	select {
	case <-c.Done():
	case <-time.After(time.Second):
		t.Fatal("the timed job's context did not end")
	}
	if !errors.Is(c.Err(), context.DeadlineExceeded) {
		t.Errorf("Err = %v, want DeadlineExceeded", c.Err())
	}
	if !s.IsCurrent(c) {
		t.Error("a timed-out job is still the current one until it ends")
	}
	s.End(c)
	if c.Err() == nil {
		t.Error("End must leave the context done")
	}
}

// TestSchedulerIsolatesStaleResults is the point of IsCurrent: a job that
// was cancelled and replaced while it ran must not have its late result
// taken for the current one's.
func TestSchedulerIsolatesStaleResults(t *testing.T) {
	var s Scheduler
	first, _ := s.Begin("nic", 0)
	s.Cancel("nic")
	s.End(first)
	second, _ := s.Begin("nic", 0)
	if s.IsCurrent(first) || !s.IsCurrent(second) {
		t.Fatal("the replaced job still counts as current")
	}
	// A result callback written the safe way: it runs only for the current job.
	ran := 0
	report := func(t *Task) {
		if !s.IsCurrent(t) {
			return
		}
		ran++
	}
	report(first)
	report(second)
	if ran != 1 {
		t.Errorf("report ran %d times, want 1 (only the current job)", ran)
	}
}
