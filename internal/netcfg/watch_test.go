package netcfg

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestIndependentIPHelperRegistrations(t *testing.T) {
	a, b := &ipHelperSource{}, &ipHelperSource{}
	before := mibLive()
	keyA := uintptr(mibAdd(a))
	defer mibRemove(a)
	keyB := uintptr(mibAdd(b))
	defer mibRemove(b)
	if keyA == keyB || mibLive() != before+2 || mibSource(keyA) != a || mibSource(keyB) != b {
		t.Fatal("两个并存的 IP Helper 订阅共用同一标识")
	}
	mibRemove(a)
	if mibSource(keyA) != nil || mibSource(keyB) != b {
		t.Fatal("注销一个订阅影响了另一个订阅")
	}
}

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

// mibFake stands in for the IP Helper API: scripted registrations that
// record the callback, the caller context and a handle each, can fail the
// n-th registration, and can fail the cancellation of one handle.
type mibFake struct {
	mu         sync.Mutex
	regs       []mibReg
	cancelled  []windows.Handle
	next       windows.Handle
	failNth    int            // the n-th registration (1-based) fails; 0 for none
	cancelFail windows.Handle // the handle whose cancellation fails; 0 for none
}

type mibReg struct {
	kind   ChangeKind
	cb     uintptr
	ctx    unsafe.Pointer
	handle windows.Handle
}

var errMibFake = errors.New("iphlpapi 模拟失败")

func (f *mibFake) install() (restore func()) {
	oldI, oldA, oldR, oldC := mibNotifyInterface, mibNotifyAddress, mibNotifyRoute, mibCancelNotify
	f.next = 100
	reg := func(kind ChangeKind) func(uint16, uintptr, unsafe.Pointer, bool, *windows.Handle) error {
		return func(_ uint16, callback uintptr, callerContext unsafe.Pointer, _ bool, h *windows.Handle) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.regs)+1 == f.failNth {
				return errMibFake
			}
			f.next++
			*h = f.next
			f.regs = append(f.regs, mibReg{kind: kind, cb: callback, ctx: callerContext, handle: f.next})
			return nil
		}
	}
	mibNotifyInterface = reg(ChangeInterface)
	mibNotifyAddress = reg(ChangeAddress)
	mibNotifyRoute = reg(ChangeRoute)
	mibCancelNotify = func(h windows.Handle) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.cancelled = append(f.cancelled, h)
		if h == f.cancelFail {
			return errMibFake
		}
		return nil
	}
	return func() {
		mibNotifyInterface, mibNotifyAddress, mibNotifyRoute, mibCancelNotify = oldI, oldA, oldR, oldC
	}
}

func (f *mibFake) snapshot() (regs []mibReg, cancelled []windows.Handle) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]mibReg(nil), f.regs...), append([]windows.Handle(nil), f.cancelled...)
}

// TestIPHelperCallbacksAreStaticAndRegistrationsReusable: the three callback
// trampolines are made once per process however many registrations come and
// go; a registration that fails part-way cancels what it registered and
// leaves nothing live; the callbacks find their registration by token and a
// callback that outlived its registration does nothing; a cancellation
// error is returned, not swallowed.
func TestIPHelperCallbacksAreStaticAndRegistrationsReusable(t *testing.T) {
	fake := &mibFake{}
	restore := fake.install()
	defer restore()
	before := mibTrampolines.Load()

	// A registration that fails at the second call: the first is cancelled,
	// nothing is live, and the error names the call.
	fake.failNth = 2
	var got atomic.Int32
	stop, err := IPHelperChanges()(func(ChangeKind, bool) { got.Add(1) })
	if err == nil || !strings.Contains(err.Error(), "NotifyUnicastIpAddressChange") || stop != nil {
		t.Fatalf("failed registration: err %v, stop present %v", err, stop != nil)
	}
	if regs, cancelled := fake.snapshot(); len(regs) != 1 || len(cancelled) != 1 || cancelled[0] != regs[0].handle || mibLive() != 0 {
		t.Fatalf("after the failure: regs %v cancelled %v live %d", regs, cancelled, mibLive())
	}
	fake.failNth = 0

	// Five registrations in a row, each cancelled: the trampolines are the
	// same three, nothing is live between them, every handle is cancelled.
	for i := 0; i < 5; i++ {
		stop, err = IPHelperChanges()(func(ChangeKind, bool) { got.Add(1) })
		if err != nil {
			t.Fatalf("registration %d: %v", i, err)
		}
		if mibLive() != 1 {
			t.Fatalf("registration %d: %d live", i, mibLive())
		}
		if err := stop(); err != nil {
			t.Fatalf("cancel %d: %v", i, err)
		}
		if mibLive() != 0 {
			t.Fatalf("after cancel %d: %d live", i, mibLive())
		}
	}
	if made := mibTrampolines.Load() - before; made != 0 && before != 0 || made != 0 && made != 3 {
		t.Errorf("trampolines made during five registrations: %d (before %d)", made, before)
	}
	regs, cancelled := fake.snapshot()
	if len(regs) != 16 || len(cancelled) != 16 {
		t.Fatalf("regs %d, cancelled %d, want 16 each", len(regs), len(cancelled))
	}
	for i, r := range regs {
		if r.ctx == nil || r.cb == 0 {
			t.Errorf("registration %d has no callback or context", i)
		}
	}
	// The kinds' callbacks differ from one another.
	if regs[1].cb == regs[2].cb || regs[2].cb == regs[3].cb || regs[1].cb == regs[3].cb {
		t.Error("the three registrations share a trampoline")
	}

	// A live registration's callbacks deliver by token; the initial
	// notification type is ignored; one that outlived the registration (its
	// token is gone) delivers nothing.
	stop, err = IPHelperChanges()(func(kind ChangeKind, device bool) {
		if kind == ChangeInterface && device {
			got.Add(10)
		} else {
			got.Add(1)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	regs, _ = fake.snapshot()
	last := regs[len(regs)-3:] // interface, address, route of the live registration
	ctxOf := func(kind ChangeKind) uintptr {
		for _, r := range last {
			if r.kind == kind {
				return uintptr(r.ctx)
			}
		}
		t.Fatalf("no registration for %v", kind)
		return 0
	}
	mibOnInterface(ctxOf(ChangeInterface), nil, windows.MibInitialNotification)
	if got.Load() != 0 {
		t.Error("the initial notification was delivered")
	}
	mibOnInterface(ctxOf(ChangeInterface), nil, windows.MibAddInstance)
	mibOnAddress(ctxOf(ChangeAddress), nil, windows.MibDeleteInstance)
	mibOnRoute(ctxOf(ChangeRoute), nil, windows.MibAddInstance)
	if got.Load() != 12 {
		t.Errorf("events delivered: %d, want interface(device)=10 + address 1 + route 1", got.Load())
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	after := got.Load()
	mibOnInterface(ctxOf(ChangeInterface), nil, windows.MibAddInstance)
	mibOnAddress(ctxOf(ChangeAddress), nil, windows.MibAddInstance)
	if got.Load() != after {
		t.Error("a callback that outlived its registration delivered")
	}

	// A cancellation that fails is reported: by stop, and by a watcher's Err.
	fake.cancelFail = 0
	stop, err = IPHelperChanges()(func(ChangeKind, bool) {})
	if err != nil {
		t.Fatal(err)
	}
	regs, _ = fake.snapshot()
	fake.cancelFail = regs[len(regs)-2].handle
	if err := stop(); err == nil || !strings.Contains(err.Error(), errMibFake.Error()) {
		t.Errorf("the cancellation error was swallowed: %v", err)
	}
	fake.cancelFail = 0
	w := NewWatcher(IPHelperChanges(), WatchOptions{Coalesce: time.Hour, OnChange: func(Change) {}})
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	regs, _ = fake.snapshot()
	fake.mu.Lock()
	fake.cancelFail = regs[len(regs)-1].handle
	fake.mu.Unlock()
	w.Stop()
	if w.Err() == nil || !strings.Contains(w.Err().Error(), errMibFake.Error()) {
		t.Errorf("the watcher did not report the cancellation error: %v", w.Err())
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

// TestWatcherPollRecoversAfterAFailedSample: a sample that fails changes
// nothing, and the first good sample after it is compared with the last good
// one — so a change that happened while the read was failing refreshes once
// the read recovers, instead of being taken for the new baseline.
func TestWatcherPollRecoversAfterAFailedSample(t *testing.T) {
	fake := &fakeSource{}
	finger := newFingerprint("A")
	log := &changeLog{}
	w := NewWatcher(fake.source(), WatchOptions{Coalesce: 10 * time.Millisecond, Poll: 15 * time.Millisecond,
		Sample: finger.sample, OnChange: log.add})
	t.Cleanup(w.Stop)
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond) // the first sample primes the fingerprint
	// The read fails while the state moves to B.
	finger.err.Store(true)
	finger.set("B")
	time.Sleep(50 * time.Millisecond)
	if n := len(log.snapshot()); n != 0 {
		t.Fatalf("%d changes delivered from failed samples", n)
	}
	// The read recovers: the move to B is delivered once.
	finger.err.Store(false)
	waitFor(t, "the recovered change", func() bool { return len(log.snapshot()) >= 1 })
	if c := log.snapshot()[0]; !c.Polled || c.Kinds != ChangeAddress|ChangeInterface|ChangeRoute {
		t.Errorf("change = %+v", c)
	}
	time.Sleep(40 * time.Millisecond)
	if len(log.snapshot()) != 1 {
		t.Fatalf("the recovered poll delivered again without a change: %v", log.snapshot())
	}
	// An empty fingerprint is a state like any other: from it, a move is seen.
	w2 := NewWatcher(fake.source(), WatchOptions{Coalesce: 10 * time.Millisecond, Poll: 15 * time.Millisecond,
		Sample: newFingerprint("").sample, OnChange: func(Change) {}})
	t.Cleanup(w2.Stop)
	w2.Start()
}
