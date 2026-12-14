package launch

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeLock struct {
	b        *fakeBackend
	key      string
	released bool
}

func (l *fakeLock) Release() error {
	l.b.mu.Lock()
	defer l.b.mu.Unlock()
	if l.released {
		return nil
	}
	l.released = true
	if l.b.locks[l.key] == l {
		delete(l.b.locks, l.key)
	}
	l.b.events = append(l.b.events, "release:"+l.key)
	return nil
}

type fakeBackend struct {
	mu sync.Mutex

	locks   map[string]*fakeLock
	events  []string
	wakeSig map[string]int
	stopFun map[string]func()

	elevated     bool
	disabled     bool
	relaunchErr  error
	relaunchHook func()
	acquireHook  func(key string) (Lock, bool, error)

	login       bool
	setLoginErr error
}

func newFakeBackend() *fakeBackend {
	return &fakeBackend{locks: map[string]*fakeLock{}, wakeSig: map[string]int{}, stopFun: map[string]func(){}}
}

func (b *fakeBackend) AcquireLock(key string) (Lock, bool, error) {
	b.mu.Lock()
	if hook := b.acquireHook; hook != nil {
		b.mu.Unlock()
		return hook(key)
	}
	defer b.mu.Unlock()
	if _, ok := b.locks[key]; ok {
		return nil, true, nil
	}
	l := &fakeLock{b: b, key: key}
	b.locks[key] = l
	b.events = append(b.events, "acquire:"+key)
	return l, false, nil
}

func (b *fakeBackend) SignalWake(key string) error {
	b.mu.Lock()
	b.wakeSig[key]++
	stop := b.stopFun[key]
	b.events = append(b.events, "wake:"+key)
	b.mu.Unlock()
	if stop != nil {
		// The fake trigger is driven explicitly by the test below; store a
		// wake callback in stopFun's companion map by wrapping in ListenWake.
	}
	return nil
}

func (b *fakeBackend) ListenWake(key string, onWake func()) (func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	stopped := false
	stop := func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if !stopped {
			stopped = true
			delete(b.stopFun, key)
			b.events = append(b.events, "stop-listen:"+key)
		}
	}
	b.stopFun[key] = func() {
		if onWake != nil {
			onWake()
		}
	}
	return stop, nil
}

func (b *fakeBackend) triggerWake(key string) bool {
	b.mu.Lock()
	fn := b.stopFun[key]
	b.mu.Unlock()
	if fn == nil {
		return false
	}
	fn()
	return true
}

func (b *fakeBackend) IsElevated() bool { return b.elevated }
func (b *fakeBackend) ElevationDisabled() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.disabled
}
func (b *fakeBackend) RelaunchAsAdmin() error {
	b.mu.Lock()
	hook := b.relaunchHook
	err := b.relaunchErr
	b.events = append(b.events, "relaunch")
	b.mu.Unlock()
	if hook != nil {
		hook()
	}
	return err
}
func (b *fakeBackend) OpenAtLogin() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.login
}
func (b *fakeBackend) SetOpenAtLogin(open bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.setLoginErr != nil {
		return b.setLoginErr
	}
	b.login = open
	return nil
}

func (b *fakeBackend) hasLock(substr string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k := range b.locks {
		if strings.Contains(k, substr) {
			return true
		}
	}
	return false
}

func (b *fakeBackend) eventIndex(prefix string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, e := range b.events {
		if strings.HasPrefix(e, prefix) {
			return i
		}
	}
	return -1
}

func TestStartupLockBootstrapDataAndSecondInstanceWake(t *testing.T) {
	backend := newFakeBackend()
	first := NewCoordinator(backend)
	var wakeCalls int
	resolveCalls := 0
	already, dataKey, err := first.Startup("exe-key", func() (string, error) {
		resolveCalls++
		if !backend.hasLock("bootstrap|exe-key") {
			t.Error("resolve ran without the bootstrap lock")
		}
		return "D:/data/a", nil
	}, func() { wakeCalls++ })
	if err != nil || already || dataKey != "D:/data/a" {
		t.Fatalf("first startup = already %v key %q err %v", already, dataKey, err)
	}
	if resolveCalls != 1 || !backend.hasLock("data|D:/data/a") {
		t.Errorf("data lock not held or resolve calls %d", resolveCalls)
	}
	if backend.hasLock("bootstrap|exe-key") {
		t.Error("bootstrap lock not released after data lock established")
	}
	if !backend.triggerWake("data|D:/data/a") || wakeCalls != 1 {
		t.Errorf("first wake listener = %d, %v", wakeCalls, backend.triggerWake("data|D:/data/a"))
	}

	// A second instance resolves the same data key, finds the data lock held,
	// signals the first instance's wake event and must exit.
	second := NewCoordinator(backend)
	already, key2, err := second.Startup("exe-key", func() (string, error) { return "D:/data/a", nil }, func() {})
	if err != nil || !already || key2 != "D:/data/a" {
		t.Fatalf("second startup = already %v key %q err %v", already, key2, err)
	}
	if backend.wakeSig["data|D:/data/a"] != 1 {
		t.Errorf("wake signals = %d, want 1", backend.wakeSig["data|D:/data/a"])
	}
	if !backend.hasLock("data|D:/data/a") {
		t.Error("second startup released the first instance's data lock")
	}
	if err := second.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if !backend.hasLock("data|D:/data/a") {
		t.Error("closing second instance released the first instance's lock")
	}

	// Another account with a different resolved data directory is not blocked
	// and gets its own data lock: I1 location separation is preserved.
	other := NewCoordinator(backend)
	already, keyOther, err := other.Startup("exe-key", func() (string, error) { return "D:/data/b", nil }, func() {})
	if err != nil || already || keyOther != "D:/data/b" {
		t.Fatalf("other data startup = already %v key %q err %v", already, keyOther, err)
	}
	if !backend.hasLock("data|D:/data/b") || !backend.hasLock("data|D:/data/a") {
		t.Error("data locks not isolated per resolved directory")
	}
	if err := first.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if backend.hasLock("data|D:/data/a") {
		t.Error("first Close did not release its data lock")
	}
	if err := other.Close(); err != nil {
		t.Fatalf("other close: %v", err)
	}
}

func TestStartupBootstrapBusyIsBounded(t *testing.T) {
	backend := newFakeBackend()
	lock, held, err := backend.AcquireLock("bootstrap|exe")
	if err != nil || held {
		t.Fatal(err, held)
	}
	oldInterval, oldAttempts := bootstrapRetryInterval, bootstrapRetryAttempts
	bootstrapRetryInterval, bootstrapRetryAttempts = time.Millisecond, 2
	defer func() { bootstrapRetryInterval, bootstrapRetryAttempts = oldInterval, oldAttempts }()
	c := NewCoordinator(backend)
	already, _, err := c.Startup("exe", func() (string, error) { return "D:/data", nil }, nil)
	if !errors.Is(err, ErrStartupBusy) || already {
		t.Fatalf("startup while bootstrap held = already %v err %v, want ErrStartupBusy", already, err)
	}
	_ = lock.Release()
}

func TestElevateReleasesLockBeforeUACAndReacquiresOnCancel(t *testing.T) {
	backend := newFakeBackend()
	c := NewCoordinator(backend)
	if _, _, err := c.Startup("exe", func() (string, error) { return "D:/data/a", nil }, func() {}); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteBlocked(); err != nil {
		t.Fatalf("healthy instance blocked writes: %v", err)
	}
	backend.relaunchErr = errors.New("用户取消 UAC")
	backend.relaunchHook = func() {
		if backend.hasLock("data|D:/data/a") {
			t.Error("data lock still held when UAC relaunch was requested")
		}
		if backend.eventIndex("stop-listen:data|D:/data/a") < 0 {
			t.Error("wake listener was not stopped before UAC relaunch")
		}
		if backend.eventIndex("release:data|D:/data/a") > backend.eventIndex("relaunch") {
			t.Error("data lock release happened after relaunch")
		}
	}
	err := c.Elevate()
	if err == nil || !strings.Contains(err.Error(), "取消") {
		t.Fatalf("Elevate cancel error = %v", err)
	}
	if !backend.hasLock("data|D:/data/a") {
		t.Error("data lock was not reacquired after UAC cancel")
	}
	if err := c.WriteBlocked(); err != nil {
		t.Errorf("instance still blocked after UAC cancel: %v", err)
	}
	// The wake listener is restored after a failure.
	if !backend.triggerWake("data|D:/data/a") {
		t.Error("wake listener not restored after UAC cancel")
	}
	// A retry succeeds: the handoff keeps the lock released for the elevated process.
	backend.relaunchErr = nil
	if err := c.Elevate(); err != nil {
		t.Fatalf("Elevate retry: %v", err)
	}
	if backend.hasLock("data|D:/data/a") {
		t.Error("data lock held after successful elevation handoff")
	}
	if err := c.WriteBlocked(); err == nil {
		t.Error("writes not blocked after successful elevation handoff")
	}
	if err := c.Close(); err != nil {
		t.Fatalf("close after handoff: %v", err)
	}
}

func TestElevateRejectsDisabledAlreadyAndInProgress(t *testing.T) {
	backend := newFakeBackend()
	c := NewCoordinator(backend)
	if _, _, err := c.Startup("exe", func() (string, error) { return "D:/data/a", nil }, func() {}); err != nil {
		t.Fatal(err)
	}
	backend.disabled = true
	if err := c.Elevate(); !errors.Is(err, ErrElevationDisabled) {
		t.Errorf("disabled Elevate = %v, want ErrElevationDisabled", err)
	}
	backend.disabled = false
	backend.elevated = true
	if err := c.Elevate(); !errors.Is(err, ErrAlreadyElevated) {
		t.Errorf("already elevated Elevate = %v, want ErrAlreadyElevated", err)
	}
	backend.elevated = false
	entered := make(chan struct{})
	release := make(chan struct{})
	backend.relaunchHook = func() {
		close(entered)
		<-release
	}
	backend.relaunchErr = errors.New("取消")
	done := make(chan error, 1)
	go func() { done <- c.Elevate() }()
	<-entered
	if err := c.Elevate(); !errors.Is(err, ErrElevationInProgress) {
		t.Errorf("repeated Elevate while in progress = %v", err)
	}
	close(release)
	if err := <-done; err == nil {
		t.Error("blocked Elevate unexpectedly succeeded")
	}
	backend.relaunchHook = nil
	if err := c.WriteBlocked(); err != nil {
		t.Fatalf("single instance not usable after cancel: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestElevateReacquireFailureReportsLockLost(t *testing.T) {
	backend := newFakeBackend()
	c := NewCoordinator(backend)
	if _, _, err := c.Startup("exe", func() (string, error) { return "D:/data/a", nil }, func() {}); err != nil {
		t.Fatal(err)
	}
	backend.relaunchErr = errors.New("取消")
	// Simulate another instance taking the data lock while the UAC prompt was
	// open: reacquire reports already-held.
	backend.acquireHook = func(key string) (Lock, bool, error) {
		if strings.HasPrefix(key, "data|") {
			return nil, true, nil
		}
		return newFakeBackend().AcquireLock(key)
	}
	err := c.Elevate()
	if err == nil || !strings.Contains(err.Error(), "重新取得单实例锁失败") {
		t.Fatalf("Elevate with reacquire race = %v", err)
	}
	if werr := c.WriteBlocked(); !errors.Is(werr, ErrLockUnavailable) {
		t.Errorf("WriteBlocked after lock lost = %v, want ErrLockUnavailable", werr)
	}
	backend.acquireHook = nil
	// Another Elevate cannot safely run while the lock is lost.
	if err := c.Elevate(); !errors.Is(err, ErrLockUnavailable) {
		t.Errorf("Elevate with lost lock = %v, want ErrLockUnavailable", err)
	}
}

func TestCoordinatorLoginDelegation(t *testing.T) {
	backend := newFakeBackend()
	c := NewCoordinator(backend)
	if c.OpenAtLogin() {
		t.Error("default login startup should be off")
	}
	if err := c.SetOpenAtLogin(true); err != nil || !c.OpenAtLogin() {
		t.Errorf("enable login = %v, query %v", err, c.OpenAtLogin())
	}
	if err := c.SetOpenAtLogin(false); err != nil || c.OpenAtLogin() {
		t.Errorf("disable login = %v, query %v", err, c.OpenAtLogin())
	}
}
