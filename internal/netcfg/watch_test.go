package netcfg

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeSource is a ChangeSource a test drives by hand: it captures the
// watcher's emit and records whether it was stopped.
type fakeSource struct {
	emit    func(kind ChangeKind, device bool)
	emitMu  sync.Mutex
	stopped atomic.Int32
	starts  atomic.Int32
	err     error // a registration failure to report
}

func (f *fakeSource) source() ChangeSource {
	return func(event func(kind ChangeKind, device bool)) (func() error, error) {
		f.starts.Add(1)
		if f.err != nil {
			return nil, f.err
		}
		f.emitMu.Lock()
		f.emit = event
		f.emitMu.Unlock()
		return func() error {
			f.stopped.Add(1)
			return nil
		}, nil
	}
}

// fire sends a notification as the platform would, from the caller's
// goroutine; it is a no-op before the source started.
func (f *fakeSource) fire(kind ChangeKind, device bool) {
	f.emitMu.Lock()
	emit := f.emit
	f.emitMu.Unlock()
	if emit != nil {
		emit(kind, device)
	}
}

// fingerprint is the state the poll samples, safe for the test to move
// while the watcher reads it.
type fingerprint struct {
	v   atomic.Value
	err atomic.Bool
}

func newFingerprint(s string) *fingerprint {
	f := &fingerprint{}
	f.v.Store(s)
	return f
}

func (f *fingerprint) set(s string) { f.v.Store(s) }

func (f *fingerprint) sample() (string, error) {
	if f.err.Load() {
		return "", errors.New("sample failed")
	}
	return f.v.Load().(string), nil
}

type changeLog struct {
	mu      sync.Mutex
	changes []Change
}

func (l *changeLog) add(c Change) {
	l.mu.Lock()
	l.changes = append(l.changes, c)
	l.mu.Unlock()
}

func (l *changeLog) snapshot() []Change {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Change(nil), l.changes...)
}

// waitFor returns when cond holds, or fails the test after a generous
// deadline so a broken watcher reports instead of hanging.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func newTestWatcher(t *testing.T, fake *fakeSource, opts WatchOptions) (*Watcher, *changeLog) {
	t.Helper()
	log := &changeLog{}
	opts.OnChange = log.add
	w := NewWatcher(fake.source(), opts)
	t.Cleanup(w.Stop)
	if err := w.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	return w, log
}

// TestWatcherCoalescesAStorm: a thousand notifications in a few milliseconds
// are one Change, carrying every kind and the device flag, delivered after
// one window; a notification after the window opens a new one.
func TestWatcherCoalescesAStorm(t *testing.T) {
	fake := &fakeSource{}
	w, log := newTestWatcher(t, fake, WatchOptions{Coalesce: 40 * time.Millisecond})
	for i := 0; i < 1000; i++ {
		switch i % 3 {
		case 0:
			fake.fire(ChangeAddress, false)
		case 1:
			fake.fire(ChangeInterface, i == 1)
		default:
			fake.fire(ChangeRoute, false)
		}
	}
	waitFor(t, "the first change", func() bool { return w.Deliveries() >= 1 })
	time.Sleep(20 * time.Millisecond)
	if got := w.Deliveries(); got != 1 {
		t.Fatalf("a storm of 1000 notifications delivered %d changes, want 1", got)
	}
	first := log.snapshot()[0]
	if first.Kinds != ChangeAddress|ChangeInterface|ChangeRoute || !first.Device || first.Polled {
		t.Errorf("change = %+v", first)
	}
	// The next notification lands in a window of its own.
	fake.fire(ChangeRoute, false)
	waitFor(t, "the second change", func() bool { return w.Deliveries() >= 2 })
	second := log.snapshot()[1]
	if second.Kinds != ChangeRoute || second.Device {
		t.Errorf("second change = %+v", second)
	}
}

// TestWatcherStopUnregistersAndIgnoresLateNotifications: Stop unregisters
// the source once, delivers nothing that arrives after it, and a notification
// still in flight is harmless.
func TestWatcherStopUnregistersAndIgnoresLateNotifications(t *testing.T) {
	fake := &fakeSource{}
	w, log := newTestWatcher(t, fake, WatchOptions{Coalesce: 20 * time.Millisecond})
	fake.fire(ChangeAddress, false)
	waitFor(t, "the change", func() bool { return w.Deliveries() == 1 })
	done := make(chan struct{})
	go func() { w.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not return")
	}
	if fake.stopped.Load() != 1 || fake.starts.Load() != 1 {
		t.Fatalf("starts %d, stops %d", fake.starts.Load(), fake.stopped.Load())
	}
	before := len(log.snapshot())
	for i := 0; i < 50; i++ {
		fake.fire(ChangeAddress, false)
	}
	time.Sleep(60 * time.Millisecond)
	if len(log.snapshot()) != before || w.Deliveries() != 1 {
		t.Fatalf("notifications after Stop delivered: %d changes, %d deliveries", len(log.snapshot())-before, w.Deliveries())
	}
	// Stopping twice is harmless, and the source is unregistered once.
	w.Stop()
	if fake.stopped.Load() != 1 {
		t.Errorf("the source was stopped %d times", fake.stopped.Load())
	}
}

// TestWatcherPollFallbackRefreshesOnChangeOnly: with no notifications at all
// (a source that fails to register), the poll delivers when the fingerprint
// moves and only then. The first sample sets the fingerprint without a
// refresh; a failed sample delivers nothing and is simply taken again.
func TestWatcherPollFallbackRefreshesOnChangeOnly(t *testing.T) {
	fake := &fakeSource{err: errors.New("iphlpapi 不可用")}
	finger := newFingerprint("A")
	log := &changeLog{}
	w := NewWatcher(fake.source(), WatchOptions{Coalesce: 10 * time.Millisecond, Poll: 15 * time.Millisecond,
		Sample: finger.sample, OnChange: log.add})
	t.Cleanup(w.Stop)
	if err := w.Start(); err == nil {
		t.Fatal("a registration failure should be reported")
	}
	if w.Err() == nil || w.Err().Error() == "" {
		t.Fatal("the registration failure should be kept for the caller")
	}
	// Several ticks with the same fingerprint: nothing.
	time.Sleep(70 * time.Millisecond)
	if n := len(log.snapshot()); n != 0 {
		t.Fatalf("%d changes without the state moving", n)
	}
	finger.set("B")
	waitFor(t, "the polled change", func() bool { return len(log.snapshot()) >= 1 })
	c := log.snapshot()[0]
	if !c.Polled || c.Device || c.Kinds != ChangeAddress|ChangeInterface|ChangeRoute {
		t.Errorf("polled change = %+v", c)
	}
	time.Sleep(40 * time.Millisecond)
	if len(log.snapshot()) != 1 {
		t.Fatalf("the poll delivered again without a change: %d", len(log.snapshot()))
	}
	// A failed sample delivers nothing, and the next good one, unchanged,
	// delivers nothing either; one that moved delivers.
	finger.err.Store(true)
	time.Sleep(40 * time.Millisecond)
	finger.err.Store(false)
	time.Sleep(40 * time.Millisecond)
	if len(log.snapshot()) != 1 {
		t.Fatalf("a failed or unchanged sample delivered: %v", log.snapshot())
	}
	finger.set("C")
	waitFor(t, "the second polled change", func() bool { return len(log.snapshot()) >= 2 })
}

// TestWatcherNotificationDuringPollWindow: a notification and a poll change
// close together are two Changes — one notified, one polled — and neither
// is lost.
func TestWatcherNotificationDuringPollWindow(t *testing.T) {
	fake := &fakeSource{}
	finger := newFingerprint("A")
	log := &changeLog{}
	w := NewWatcher(fake.source(), WatchOptions{Coalesce: 20 * time.Millisecond, Poll: 30 * time.Millisecond,
		Sample: finger.sample, OnChange: log.add})
	t.Cleanup(w.Stop)
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(45 * time.Millisecond) // the first sample is taken
	finger.set("B")
	fake.fire(ChangeRoute, false)
	waitFor(t, "both changes", func() bool { return len(log.snapshot()) >= 2 })
	var notified, polled int
	for _, c := range log.snapshot() {
		if c.Polled {
			polled++
		} else {
			notified++
		}
	}
	if notified != 1 || polled != 1 {
		t.Fatalf("notified %d, polled %d: %v", notified, polled, log.snapshot())
	}
}

// TestWatcherWithoutPollAndSource: a watcher with no source and no poll
// runs, delivers nothing, and stops cleanly.
func TestWatcherWithoutPollAndSource(t *testing.T) {
	log := &changeLog{}
	w := NewWatcher(nil, WatchOptions{Coalesce: 5 * time.Millisecond, OnChange: log.add})
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	w.Stop()
	if len(log.snapshot()) != 0 || w.Err() != nil {
		t.Fatalf("changes %v, err %v", log.snapshot(), w.Err())
	}
}

// TestIPHelperSourceRegistersAndCancels registers the real IP Helper
// notifications and cancels them right away: what the app does on every
// start and quit. It reads nothing of the machine's configuration and
// changes nothing; it only proves the three calls exist on this Windows and
// that a cancellation lets a second registration succeed.
func TestIPHelperSourceRegistersAndCancels(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	var got atomic.Int32
	stop, err := IPHelperChanges()(func(kind ChangeKind, device bool) { got.Add(1) })
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := stop(); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	stop2, err := IPHelperChanges()(func(kind ChangeKind, device bool) {})
	if err != nil {
		t.Fatalf("second register after cancel: %v", err)
	}
	if err := stop2(); err != nil {
		t.Fatalf("second cancel: %v", err)
	}
}

// BenchmarkWatcherCoalesce measures the per-notification cost of the
// watcher's callback path (bit set plus non-blocking nudge) with the loop
// draining it, for comparison with the cost of a List.
func BenchmarkWatcherCoalesce(b *testing.B) {
	fake := &fakeSource{}
	w := NewWatcher(fake.source(), WatchOptions{Coalesce: time.Hour, OnChange: func(Change) {}})
	if err := w.Start(); err != nil {
		b.Fatal(err)
	}
	defer w.Stop()
	b.ReportAllocs()
	for b.Loop() {
		fake.fire(ChangeAddress, false)
	}
}
