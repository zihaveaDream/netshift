// Package launch owns the startup single-instance handoff, second-instance
// wake-up, user-requested elevation and login-startup boundary. Production
// wires the Windows backend from main; tests inject a fake Backend so no real
// mutex, event, registry, UAC prompt or process launch is touched.
package launch

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	// ErrElevationDisabled is returned when NETSHIFT_NO_ELEVATE forbids a
	// UAC request.
	ErrElevationDisabled = errors.New("提权请求已被 NETSHIFT_NO_ELEVATE 禁用，未发起 UAC")
	// ErrAlreadyElevated is returned when the current process is already
	// running with an administrator token.
	ErrAlreadyElevated = errors.New("当前已是管理员身份，无需重启提权")
	// ErrElevationInProgress is returned when an elevation handoff is running.
	ErrElevationInProgress = errors.New("管理员模式请求正在进行")
	// ErrLockUnavailable reports that the per-data-directory instance lock
	// is not held (for example during an elevation handoff or after a failed
	// reacquire), so writes must be refused until a new instance takes over.
	ErrLockUnavailable = errors.New("单实例锁未持有，当前实例不能写入同一数据目录")
	// ErrStartupBusy reports that the short bootstrap startup lock stayed
	// occupied longer than the bounded retry window.
	ErrStartupBusy = errors.New("另一个 NetShift 正在完成启动，稍后重试")
)

// Lock is a held per-key single-instance lock.
type Lock interface {
	Release() error
}

// Backend is the operating-system boundary for launch behavior. The Windows
// backend uses a per-data-directory named mutex, a wake event and mygo's
// current-user login item; tests substitute a fake.
type Backend interface {
	AcquireLock(key string) (Lock, bool, error)
	SignalWake(key string) error
	ListenWake(key string, onWake func()) (stop func(), err error)
	IsElevated() bool
	ElevationDisabled() bool
	RelaunchAsAdmin() error
	OpenAtLogin() bool
	SetOpenAtLogin(open bool) error
}

// Retry knobs for the short startup bootstrap lock (variables for tests).
var (
	bootstrapRetryInterval = 10 * time.Millisecond
	bootstrapRetryAttempts = 100
)

// Coordinator manages the two-phase startup lock (a short per-executable
// bootstrap lock around I1 location resolution/migration, then a per-data-
// directory instance lock), the wake listener, and an elevation handoff that
// releases the data lock before UAC and reacquires it if UAC is cancelled.
type Coordinator struct {
	backend Backend

	mu        sync.Mutex
	closed    bool
	elevating bool
	lockLost  bool

	dataKey  string
	bootKey  string
	dataLock Lock
	wakeStop func()
	onWake   func()
}

// NewCoordinator returns a coordinator over backend.
func NewCoordinator(backend Backend) *Coordinator {
	return &Coordinator{backend: backend}
}

// Startup serializes location resolution/migration under a short bootstrap
// lock, then acquires the lock for the resolved data directory. If another
// instance already owns that data directory, Startup signals its wake event
// and returns already=true with the second instance expected to exit. On
// success the wake listener is registered; Close releases everything.
func (c *Coordinator) Startup(exeKey string, resolve func() (string, error), onWake func()) (already bool, dataKey string, err error) {
	if exeKey == "" || resolve == nil {
		return false, "", errors.New("启动参数无效")
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return false, "", errors.New("启动协调器已关闭")
	}
	if c.dataLock != nil {
		c.mu.Unlock()
		return false, "", errors.New("启动协调器已在使用")
	}
	c.mu.Unlock()

	bootName := "bootstrap|" + exeKey
	var boot Lock
	for attempt := 0; ; attempt++ {
		lock, held, aerr := c.backend.AcquireLock(bootName)
		if aerr != nil {
			return false, "", aerr
		}
		if !held {
			boot = lock
			break
		}
		if lock != nil {
			_ = lock.Release()
		}
		if attempt+1 >= bootstrapRetryAttempts {
			return false, "", ErrStartupBusy
		}
		time.Sleep(bootstrapRetryInterval)
	}
	releasedBoot := false
	releaseBoot := func() {
		if !releasedBoot && boot != nil {
			_ = boot.Release()
			releasedBoot = true
		}
	}
	defer releaseBoot()

	// 目录解析可能执行已安排的便携数据迁移。原目录仍被使用时只唤起
	// 旧窗口，不复制正在变化的文件，也不提前启动迁移后的第二个实例。
	var source Lock
	if filepath.IsAbs(exeKey) {
		key := "data|" + exeKey
		lock, held, err := c.backend.AcquireLock(key)
		if err != nil {
			return false, "", err
		}
		if held {
			if lock != nil {
				_ = lock.Release()
			}
			if err := c.backend.SignalWake(key); err != nil {
				return true, exeKey, fmt.Errorf("唤起现有实例失败：%w", err)
			}
			return true, exeKey, nil
		}
		if lock == nil {
			return false, "", ErrLockUnavailable
		}
		source = lock
		defer func() {
			if source != nil {
				_ = source.Release()
			}
		}()
	}
	dir, err := resolve()
	if err != nil {
		return false, "", err
	}
	if dir == "" {
		return false, "", errors.New("数据目录为空，无法取得实例锁")
	}
	dataName := "data|" + dir
	var dataLock Lock
	var held bool
	if source != nil && strings.EqualFold(filepath.Clean(dir), filepath.Clean(exeKey)) {
		dataLock, source = source, nil
	} else {
		dataLock, held, err = c.backend.AcquireLock(dataName)
	}
	if err != nil {
		return false, dir, err
	}
	if held {
		if dataLock != nil {
			_ = dataLock.Release()
		}
		// Keep the bootstrap lock until after signalling so the second
		// instance hands over only after the first has resolved its data
		// directory and is reachable.
		if serr := c.backend.SignalWake(dataName); serr != nil {
			return true, dir, fmt.Errorf("唤起现有实例失败：%w", serr)
		}
		return true, dir, nil
	}
	if dataLock == nil {
		return false, dir, errors.New("单实例锁不可用")
	}
	stop, err := c.backend.ListenWake(dataName, func() {
		if onWake != nil {
			onWake()
		}
	})
	if err != nil {
		_ = dataLock.Release()
		return false, dir, err
	}
	releaseBoot()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		if stop != nil {
			stop()
		}
		_ = dataLock.Release()
		return false, dir, errors.New("启动协调器已关闭")
	}
	c.dataKey = dataName
	c.bootKey = bootName
	c.dataLock = dataLock
	c.wakeStop = stop
	c.onWake = onWake
	c.lockLost = false
	c.mu.Unlock()
	return false, dir, nil
}

// Close stops the wake listener and releases the data-directory lock. It is
// safe to call after a successful Elevate (the handoff already released the
// lock).
func (c *Coordinator) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	stop := c.wakeStop
	c.wakeStop = nil
	lock := c.dataLock
	c.dataLock = nil
	c.mu.Unlock()
	if stop != nil {
		stop()
	}
	if lock != nil {
		return lock.Release()
	}
	return nil
}

// Elevate performs the user-confirmed elevation handoff:
//  1. reject when disabled/already elevated/in progress;
//  2. stop the wake listener and release the data-directory lock BEFORE
//     launching the elevated process, so the new instance can take the same
//     per-data lock and the old instance never writes concurrently;
//  3. relaunch through the standard UAC boundary with no command arguments;
//  4. on cancel/failure, reacquire the data lock and wake listener so the
//     current window remains usable, or report ErrLockUnavailable if another
//     instance took over during the UAC prompt.
func (c *Coordinator) Elevate() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("程序已关闭，不能请求管理员模式")
	}
	if c.elevating {
		c.mu.Unlock()
		return ErrElevationInProgress
	}
	if c.backend.IsElevated() {
		c.mu.Unlock()
		return ErrAlreadyElevated
	}
	if c.backend.ElevationDisabled() {
		c.mu.Unlock()
		return ErrElevationDisabled
	}
	if c.dataLock == nil || c.dataKey == "" {
		c.mu.Unlock()
		return ErrLockUnavailable
	}
	// 交接窗口内串行化同一路径的常规启动，UAC 取消后优先恢复本实例。
	boot, held, bootErr := c.backend.AcquireLock(c.bootKey)
	if bootErr != nil || held || boot == nil {
		c.mu.Unlock()
		if boot != nil {
			_ = boot.Release()
		}
		if bootErr != nil {
			return bootErr
		}
		return ErrStartupBusy
	}
	defer boot.Release()
	c.elevating = true
	stop := c.wakeStop
	c.wakeStop = nil
	lock := c.dataLock
	c.dataLock = nil
	dataKey := c.dataKey
	onWake := c.onWake
	c.mu.Unlock()

	if stop != nil {
		stop()
	}
	if err := lock.Release(); err != nil {
		c.mu.Lock()
		c.elevating = false
		c.lockLost = true
		c.mu.Unlock()
		return fmt.Errorf("释放单实例锁失败，未发起提权：%w", err)
	}

	launchErr := c.backend.RelaunchAsAdmin()
	if launchErr == nil {
		// Handoff complete: the elevated instance owns the data directory and
		// the caller must shut down/exit this instance.
		return nil
	}

	// UAC cancelled or relaunch failed: reacquire the lock and listener.
	newLock, held, aerr := c.backend.AcquireLock(dataKey)
	var stopErr error
	var newStop func()
	if aerr == nil && !held {
		newStop, stopErr = c.backend.ListenWake(dataKey, func() {
			if onWake != nil {
				onWake()
			}
		})
		if stopErr != nil {
			if newLock != nil {
				_ = newLock.Release()
			}
			newLock = nil
		}
	} else if aerr == nil && held {
		if newLock != nil {
			_ = newLock.Release()
		}
		newLock = nil
		aerr = ErrLockUnavailable
	}
	c.mu.Lock()
	c.elevating = false
	if c.closed {
		c.mu.Unlock()
		if newStop != nil {
			newStop()
		}
		if newLock != nil {
			_ = newLock.Release()
		}
		return fmt.Errorf("交接期间程序已关闭：%w", launchErr)
	}
	if aerr == nil && stopErr == nil && newLock != nil {
		c.dataLock = newLock
		c.wakeStop = newStop
		c.lockLost = false
		c.mu.Unlock()
		return fmt.Errorf("提权启动失败或已取消，当前实例继续运行：%w", launchErr)
	}
	c.dataLock = nil
	c.wakeStop = nil
	c.lockLost = true
	c.mu.Unlock()
	if aerr != nil {
		return fmt.Errorf("提权启动失败或已取消（%v），且重新取得单实例锁失败：%w", launchErr, aerr)
	}
	return fmt.Errorf("提权启动失败或已取消（%v），且恢复唤起监听失败：%w", launchErr, stopErr)
}

// WriteBlocked reports why this instance must not write the shared data
// directory, or nil when writes are allowed. Other write entry points can
// call this before starting a write.
func (c *Coordinator) WriteBlocked() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("程序已关闭，不再写入")
	}
	if c.elevating || c.lockLost || c.dataLock == nil {
		return ErrLockUnavailable
	}
	return nil
}

func (c *Coordinator) IsElevated() bool        { return c.backend.IsElevated() }
func (c *Coordinator) ElevationDisabled() bool { return c.backend.ElevationDisabled() }
func (c *Coordinator) OpenAtLogin() bool       { return c.backend.OpenAtLogin() }
func (c *Coordinator) SetOpenAtLogin(open bool) error {
	return c.backend.SetOpenAtLogin(open)
}
