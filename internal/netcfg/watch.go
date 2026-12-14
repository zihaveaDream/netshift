package netcfg

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// ChangeKind is what one notification says changed.
type ChangeKind uint8

const (
	ChangeAddress   ChangeKind = 1 << iota // a unicast IP address was added, removed or changed
	ChangeInterface                        // an interface's parameters changed, or an interface arrived or left
	ChangeRoute                            // the routing table changed
)

// Change is what one coalescing window of notifications adds up to: the
// kinds seen, whether an interface arrived (the cached driver entries may be
// stale), and whether it was the fallback poll rather than a notification
// that noticed.
type Change struct {
	Kinds  ChangeKind
	Device bool
	Polled bool
}

// Has reports whether the change touches kind.
func (c Change) Has(kind ChangeKind) bool { return c.Kinds&kind != 0 }

// ChangeSource registers the platform's notifications. event is called for
// every notification, on one of the system's threads, so it must return at
// once and must not touch anything but the watcher; the returned function
// unregisters the notifications and is called on the watcher's goroutine,
// never from event.
type ChangeSource func(event func(kind ChangeKind, device bool)) (stop func() error, err error)

// WatchOptions tunes a Watcher.
type WatchOptions struct {
	// Coalesce is the window notifications are merged into: one Change per
	// window of this length, however many notifications arrive in it. 150 ms
	// when zero.
	Coalesce time.Duration
	// Poll is the fallback interval at which Sample is read; 0 turns polling
	// off.
	Poll time.Duration
	// Sample fingerprints the state the poll watches; the watcher refreshes
	// only when the fingerprint changes. Required with Poll.
	Sample func() (string, error)
	// OnChange receives one Change per window, on the watcher's goroutine.
	OnChange func(Change)
}

// DefaultCoalesce is the notification window a Watcher uses when its options
// name none: within the plan's 100–200 ms, long enough that the burst of
// notifications one DHCP lease produces lands in one window.
const DefaultCoalesce = 150 * time.Millisecond

// Watcher turns a stream of network change notifications into one Change per
// coalescing window and, as a fallback for changes the notifications do not
// carry, polls a fingerprint of the state. A storm of notifications yields
// one Change per window at most; nothing is delivered after Stop, however
// late a notification or a poll result arrives, and the notifications are
// unregistered when the watcher stops.
type Watcher struct {
	source ChangeSource
	opts   WatchOptions

	pending       atomic.Uint32 // ChangeKind bits, set by emit, swapped by the loop
	pendingDevice atomic.Bool   // an interface arrived: set by emit, swapped by the loop
	kick          chan struct{} // one slot: a pending window, however many emits
	done          chan struct{}
	stopped       atomic.Bool
	deliveries    atomic.Int64
	pollFinger    string // the last good sample
	pollPrimed    bool   // a good sample was taken at least once
	pollFailed    bool   // the last sample failed; the next good one is compared with pollFinger

	stopOnce sync.Once
	stopFn   func() error
	stopErr  error
	loopDone chan struct{}
}

// NewWatcher returns a watcher over source; call Start to run it.
func NewWatcher(source ChangeSource, opts WatchOptions) *Watcher {
	if opts.Coalesce <= 0 {
		opts.Coalesce = DefaultCoalesce
	}
	return &Watcher{source: source, opts: opts, kick: make(chan struct{}, 1), done: make(chan struct{}), loopDone: make(chan struct{})}
}

// Start registers the notifications and runs the loop. A registration
// failure is returned — and logged by the caller — but the loop runs all
// the same, polling if Poll is set, so a machine whose notifications are
// unavailable still refreshes.
func (w *Watcher) Start() error {
	if w.source != nil {
		stop, err := w.source(w.emit)
		w.stopFn = stop
		w.stopErr = err
	}
	go w.loop()
	return w.stopErr
}

// Stop ends the loop after the window in progress and unregisters the
// notifications on the loop's goroutine, never on a notification thread.
// It returns when the loop has exited; OnChange is not called after it.
func (w *Watcher) Stop() {
	w.stopped.Store(true)
	w.stopOnce.Do(func() { close(w.done) })
	<-w.loopDone
}

// Deliveries is how many Changes OnChange received; tests read it.
func (w *Watcher) Deliveries() int64 { return w.deliveries.Load() }

// emit records a notification: it sets the kind's bit and nudges the loop.
// It never blocks and does nothing once the watcher stopped, so a
// notification still in flight after Stop is harmless.
func (w *Watcher) emit(kind ChangeKind, device bool) {
	if w.stopped.Load() {
		return
	}
	w.pending.Or(uint32(kind))
	if device {
		w.pendingDevice.Store(true)
	}
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// loop coalesces: a kick opens a window that closes after Coalesce, and the
// Change delivered then carries every bit set meanwhile. The poll runs on
// its own ticker and delivers only when the fingerprint moved.
func (w *Watcher) loop() {
	defer close(w.loopDone)
	defer w.unregister()
	var timer *time.Timer
	var timerC <-chan time.Time
	var pollC <-chan time.Time
	if w.opts.Poll > 0 && w.opts.Sample != nil {
		ticker := time.NewTicker(w.opts.Poll)
		defer ticker.Stop()
		pollC = ticker.C
	}
	windowOpen := false
	for {
		select {
		case <-w.done:
			return
		case <-w.kick:
			if windowOpen {
				continue // the window in progress will carry this one too
			}
			windowOpen = true
			if timer == nil {
				timer = time.NewTimer(w.opts.Coalesce)
			} else {
				timer.Stop()
				timer.Reset(w.opts.Coalesce)
			}
			timerC = timer.C
		case <-timerC:
			timerC = nil
			windowOpen = false
			w.deliver(w.pending.Swap(0), w.pendingDevice.Swap(false), false)
		case <-pollC:
			// A failed sample changes nothing; the next good one is compared
			// with the last good one, so a change that happened while the
			// read was failing still refreshes once it recovers.
			fp, err := w.opts.Sample()
			if err != nil {
				w.pollFailed = true
				continue
			}
			w.pollFailed = false
			if !w.pollPrimed {
				w.pollPrimed, w.pollFinger = true, fp
				continue
			}
			if fp != w.pollFinger {
				w.pollFinger = fp
				w.deliver(uint32(ChangeAddress|ChangeInterface|ChangeRoute), false, true)
			}
		}
	}
}

// deliver hands a window's Change to OnChange and counts it.
func (w *Watcher) deliver(bits uint32, device, polled bool) {
	if bits == 0 {
		return
	}
	w.deliveries.Add(1)
	if w.opts.OnChange != nil {
		w.opts.OnChange(Change{Kinds: ChangeKind(bits), Device: device, Polled: polled})
	}
}

// unregister removes the notifications once the loop is done; a stop that
// was never started, or a source that failed to register, has nothing to do.
func (w *Watcher) unregister() {
	if w.stopFn == nil {
		return
	}
	if err := w.stopFn(); err != nil && w.stopErr == nil {
		w.stopErr = err
	}
}

// Err reports why the notifications could not be registered, or why they
// could not be unregistered, when either went wrong.
func (w *Watcher) Err() error {
	if w.stopErr == nil {
		return nil
	}
	return errors.New("网络变化通知：" + w.stopErr.Error())
}
