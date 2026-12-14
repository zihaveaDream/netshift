//go:build windows

package launch

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"

	"netshift/internal/netcfg"
)

// windowsBackend is the production boundary. Tests never call it: they inject
// a fake Backend so no real mutex, event, registry entry, UAC prompt or child
// process is touched.
type windowsBackend struct{}

// NewBackend returns the production Windows launch backend.
func NewBackend() Backend { return windowsBackend{} }

func launchObjectName(prefix, key string) string {
	if kind, path, ok := strings.Cut(key, "|"); ok {
		path = filepath.Clean(path)
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			path = resolved
		}
		key = kind + "|" + strings.ToLower(path)
	}
	sum := sha256.Sum256([]byte(key))
	return `Local\NetShift-` + prefix + "-" + hex.EncodeToString(sum[:16])
}

type mutexLock struct {
	once sync.Once
	h    windows.Handle
	err  error
}

func (l *mutexLock) Release() error {
	l.once.Do(func() {
		if l.h != 0 {
			l.err = windows.CloseHandle(l.h)
			l.h = 0
		}
	})
	return l.err
}

func (windowsBackend) AcquireLock(key string) (Lock, bool, error) {
	name := launchObjectName("lock", key)
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, false, err
	}
	h, err := windows.CreateMutex(nil, false, ptr)
	if err == windows.ERROR_ALREADY_EXISTS {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return nil, true, nil
	}
	if err != nil {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return nil, false, err
	}
	return &mutexLock{h: h}, false, nil
}

func (windowsBackend) SignalWake(key string) error {
	name := launchObjectName("wake", key)
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	// 唤起方只打开已有事件。CreateEvent 遇到已有名称会同时返回有效
	// 句柄和 ERROR_ALREADY_EXISTS，不能按常规的非 nil 错误路径处理。
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, ptr)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.SetEvent(h)
}

func (windowsBackend) ListenWake(key string, onWake func()) (stop func(), err error) {
	name := launchObjectName("wake", key)
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateEvent(nil, 0, 0, ptr)
	if err != nil {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return nil, err
	}
	stopCh := make(chan struct{})
	var stopOnce sync.Once
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer windows.CloseHandle(h)
		for {
			ev, werr := windows.WaitForSingleObject(h, 100)
			if werr != nil {
				return
			}
			if ev == 0 { // WAIT_OBJECT_0
				if onWake != nil {
					onWake()
				}
			}
			select {
			case <-stopCh:
				return
			default:
			}
		}
	}()
	return func() {
		stopOnce.Do(func() {
			close(stopCh)
			wg.Wait()
		})
	}, nil
}

func (windowsBackend) IsElevated() bool        { return netcfg.IsElevated() }
func (windowsBackend) ElevationDisabled() bool { return os.Getenv("NETSHIFT_NO_ELEVATE") != "" }

// RelaunchAsAdmin asks Windows for standard UAC elevation without forwarding
// any command-line arguments: no operation commands or sensitive parameters
// are transferred to the elevated process.
func (windowsBackend) RelaunchAsAdmin() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("读取程序路径失败：%w", err)
	}
	return netcfg.RelaunchAsAdmin(exe, nil)
}

func (windowsBackend) OpenAtLogin() bool { return mygo.App.OpenAtLogin() }

func (windowsBackend) SetOpenAtLogin(open bool) error {
	return mygo.App.SetOpenAtLogin(open)
}
