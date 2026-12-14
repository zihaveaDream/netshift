//go:build windows

package netcfg

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// IPHelperChanges is the ChangeSource of the Windows IP Helper API:
// NotifyIpInterfaceChange for interface state and device arrival,
// NotifyUnicastIpAddressChange for addresses and NotifyRouteChange2 for the
// routing table, all cancelled through CancelMibChangeNotify2 by the stop
// function. Windows calls the callbacks on its own threads, so they do
// nothing but hand the kind to the watcher; the stop function is run by the
// watcher's goroutine, as the API requires (cancelling from inside a
// callback deadlocks).
func IPHelperChanges() ChangeSource {
	return func(event func(kind ChangeKind, device bool)) (func() error, error) {
		s := &ipHelperSource{event: event}
		return s.register()
	}
}

// ipHelperSource holds the three notification handles of one registration.
type ipHelperSource struct {
	event     func(kind ChangeKind, device bool)
	mu        sync.Mutex
	handles   []windows.Handle
	callbacks [3]uintptr
}

// register asks Windows for the three notifications. Interface changes are
// requested for both address families (an interface's link state shows in
// each), addresses and routes for IPv4 alone, which is all the app shows. An
// initial notification is not requested: the first list is the caller's.
func (s *ipHelperSource) register() (func() error, error) {
	s.callbacks = [3]uintptr{
		syscall.NewCallback(s.onInterface),
		syscall.NewCallback(s.onAddress),
		syscall.NewCallback(s.onRoute),
	}
	type registration struct {
		kind   ChangeKind
		family uint16
		cb     uintptr
		what   string
	}
	ctx := unsafe.Pointer(s)
	registrations := []registration{
		{ChangeInterface, windows.AF_UNSPEC, s.callbacks[0], "NotifyIpInterfaceChange"},
		{ChangeAddress, windows.AF_INET, s.callbacks[1], "NotifyUnicastIpAddressChange"},
		{ChangeRoute, windows.AF_INET, s.callbacks[2], "NotifyRouteChange2"},
	}
	var regErr error
	for _, r := range registrations {
		var h windows.Handle
		var err error
		switch r.kind {
		case ChangeInterface:
			err = windows.NotifyIpInterfaceChange(r.family, r.cb, ctx, false, &h)
		case ChangeAddress:
			err = windows.NotifyUnicastIpAddressChange(r.family, r.cb, ctx, false, &h)
		case ChangeRoute:
			err = windows.NotifyRouteChange2(r.family, r.cb, ctx, false, &h)
		}
		if err != nil {
			regErr = fmt.Errorf("%s：%w", r.what, err)
			break
		}
		s.handles = append(s.handles, h)
	}
	if regErr != nil {
		// What registered is cancelled before the failure is reported, so
		// no callback outlives the source.
		s.cancel()
		return nil, regErr
	}
	return s.cancel, nil
}

// cancel unregisters every handle; it is only ever called off the
// notification threads.
func (s *ipHelperSource) cancel() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var first error
	for _, h := range s.handles {
		if err := windows.CancelMibChangeNotify2(h); err != nil && first == nil {
			first = err
		}
	}
	s.handles = nil
	// The callbacks may still be running for a notification that was in
	// flight; the source must outlive them.
	runtime.KeepAlive(s)
	return first
}

// onInterface is the NotifyIpInterfaceChange callback: an interface arrived
// (add), left (delete) or changed its parameters. An arrival also means the
// cached driver entries may be incomplete, so it is flagged as a device
// change. The notification types are MibAddInstance, MibDeleteInstance and
// the initial one; a parameter change is delivered as one of the first two,
// and all of them mean the same to the watcher: look again.
func (s *ipHelperSource) onInterface(callerContext uintptr, row *windows.MibIpInterfaceRow, notificationType uint32) uintptr {
	if callerContext != 0 && notificationType != windows.MibInitialNotification {
		s.emit(ChangeInterface, notificationType == windows.MibAddInstance)
	}
	return 0
}

func (s *ipHelperSource) onAddress(callerContext uintptr, row *windows.MibUnicastIpAddressRow, notificationType uint32) uintptr {
	if callerContext != 0 && notificationType != windows.MibInitialNotification {
		s.emit(ChangeAddress, false)
	}
	return 0
}

func (s *ipHelperSource) onRoute(callerContext uintptr, row *windows.MibIpForwardRow2, notificationType uint32) uintptr {
	if callerContext != 0 && notificationType != windows.MibInitialNotification {
		s.emit(ChangeRoute, false)
	}
	return 0
}

// emit hands a notification to the watcher; the context pointer is the
// source itself.
func (s *ipHelperSource) emit(kind ChangeKind, device bool) {
	if s.event != nil {
		s.event(kind, device)
	}
}
