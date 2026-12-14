//go:build windows

package netcfg

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The IP Helper entry points, as variables so a test can stand in for the
// API with scripted registrations and cancellations and never touch the
// machine's network.
var (
	mibNotifyInterface = windows.NotifyIpInterfaceChange
	mibNotifyAddress   = windows.NotifyUnicastIpAddressChange
	mibNotifyRoute     = windows.NotifyRouteChange2
	mibCancelNotify    = windows.CancelMibChangeNotify2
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

// ipHelperSource is one registration: the watcher's callback and the three
// notification handles. It lives in mibRegistrations while registered; the
// callbacks find it there by their token, and cancel takes it out, so a
// callback Windows still runs after that finds nothing and does nothing.
type ipHelperSource struct {
	event   func(kind ChangeKind, device bool)
	token   *mibToken
	handles []windows.Handle
}

// mibToken is what the callbacks get back as their caller context: a small
// object whose address tells the registration apart. The registry is keyed
// by that address, so a callback never turns the number back into a pointer.
// Go 允许零尺寸对象共用地址。每个存活的订阅都要有独立的上下文地址。
type mibToken struct{ _ uint64 }

// mibCallbacks are the three trampolines, made once per process: a
// trampoline is never freed, so one per registration would keep every
// registration — and through its token and source the watcher and the app —
// alive for good. mibTrampolines counts how many were made, for the tests.
var mibCallbacks struct {
	once                  sync.Once
	iface, address, route uintptr
}

var mibTrampolines atomic.Int32

// mibRegistrations maps the live tokens' addresses to their sources.
var mibRegistrations = struct {
	sync.Mutex
	byAddr map[uintptr]*ipHelperSource
}{byAddr: map[uintptr]*ipHelperSource{}}

// mibCallbackTrampolines makes the three callbacks once.
func mibCallbackTrampolines() (iface, address, route uintptr) {
	mibCallbacks.once.Do(func() {
		mibCallbacks.iface = syscall.NewCallback(mibOnInterface)
		mibCallbacks.address = syscall.NewCallback(mibOnAddress)
		mibCallbacks.route = syscall.NewCallback(mibOnRoute)
		mibTrampolines.Store(3)
	})
	return mibCallbacks.iface, mibCallbacks.address, mibCallbacks.route
}

// mibAdd registers s and returns the caller context Windows hands back to
// its callbacks: the address of its token.
func mibAdd(s *ipHelperSource) unsafe.Pointer {
	t := &mibToken{}
	s.token = t
	mibRegistrations.Lock()
	defer mibRegistrations.Unlock()
	mibRegistrations.byAddr[uintptr(unsafe.Pointer(t))] = s
	return unsafe.Pointer(t)
}

// mibSource is the registration a callback's caller context names, or nil
// for a callback that outlived its registration.
func mibSource(callerContext uintptr) *ipHelperSource {
	if callerContext == 0 {
		return nil
	}
	mibRegistrations.Lock()
	defer mibRegistrations.Unlock()
	return mibRegistrations.byAddr[callerContext]
}

// mibRemove takes s's registration out; its token goes with it.
func mibRemove(s *ipHelperSource) {
	mibRegistrations.Lock()
	defer mibRegistrations.Unlock()
	if s.token != nil {
		delete(mibRegistrations.byAddr, uintptr(unsafe.Pointer(s.token)))
	}
}

// mibLive is how many registrations are live, for the tests.
func mibLive() int {
	mibRegistrations.Lock()
	defer mibRegistrations.Unlock()
	return len(mibRegistrations.byAddr)
}

// register asks Windows for the three notifications. Interface changes are
// requested for both address families (an interface's link state shows in
// each), addresses and routes for IPv4 alone, which is all the app shows. An
// initial notification is not requested: the first list is the caller's. A
// registration that fails part-way cancels what registered and takes the
// source out, so no callback outlives it.
func (s *ipHelperSource) register() (func() error, error) {
	ifaceCb, addressCb, routeCb := mibCallbackTrampolines()
	ctx := mibAdd(s)
	type registration struct {
		kind   ChangeKind
		family uint16
		cb     uintptr
		what   string
	}
	registrations := []registration{
		{ChangeInterface, windows.AF_UNSPEC, ifaceCb, "NotifyIpInterfaceChange"},
		{ChangeAddress, windows.AF_INET, addressCb, "NotifyUnicastIpAddressChange"},
		{ChangeRoute, windows.AF_INET, routeCb, "NotifyRouteChange2"},
	}
	var regErr error
	for _, r := range registrations {
		var h windows.Handle
		var err error
		switch r.kind {
		case ChangeInterface:
			err = mibNotifyInterface(r.family, r.cb, ctx, false, &h)
		case ChangeAddress:
			err = mibNotifyAddress(r.family, r.cb, ctx, false, &h)
		case ChangeRoute:
			err = mibNotifyRoute(r.family, r.cb, ctx, false, &h)
		}
		if err != nil {
			regErr = fmt.Errorf("%s：%w", r.what, err)
			break
		}
		s.handles = append(s.handles, h)
	}
	if regErr != nil {
		cancelErr := s.cancel()
		if cancelErr != nil {
			regErr = fmt.Errorf("%v；注销已注册通知也失败：%v", regErr, cancelErr)
		}
		return nil, regErr
	}
	return s.cancel, nil
}

// cancel unregisters every handle and takes the registration out, so the
// token and the source can be freed; it is only ever called off the
// notification threads. The first cancellation error is returned, never
// swallowed.
func (s *ipHelperSource) cancel() error {
	mibRemove(s)
	var first error
	for _, h := range s.handles {
		if err := mibCancelNotify(h); err != nil && first == nil {
			first = err
		}
	}
	s.handles = nil
	// A callback may still be running for a notification that was in
	// flight; the token must outlive it.
	runtime.KeepAlive(s.token)
	return first
}

// mibOnInterface is the NotifyIpInterfaceChange callback: an interface
// arrived (add), left (delete) or changed its parameters. An arrival also
// means the cached driver entries may be incomplete, so it is flagged as a
// device change. The notification types are MibAddInstance, MibDeleteInstance
// and the initial one; a parameter change is delivered as one of the first
// two, and all of them mean the same to the watcher: look again.
func mibOnInterface(callerContext uintptr, row *windows.MibIpInterfaceRow, notificationType uint32) uintptr {
	if s := mibSource(callerContext); s != nil && notificationType != windows.MibInitialNotification {
		s.emit(ChangeInterface, notificationType == windows.MibAddInstance)
	}
	return 0
}

func mibOnAddress(callerContext uintptr, row *windows.MibUnicastIpAddressRow, notificationType uint32) uintptr {
	if s := mibSource(callerContext); s != nil && notificationType != windows.MibInitialNotification {
		s.emit(ChangeAddress, false)
	}
	return 0
}

func mibOnRoute(callerContext uintptr, row *windows.MibIpForwardRow2, notificationType uint32) uintptr {
	if s := mibSource(callerContext); s != nil && notificationType != windows.MibInitialNotification {
		s.emit(ChangeRoute, false)
	}
	return 0
}

// emit hands a notification to the watcher.
func (s *ipHelperSource) emit(kind ChangeKind, device bool) {
	if s.event != nil {
		s.event(kind, device)
	}
}
