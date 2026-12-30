//go:build windows

package firewall

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 本文件只包含对 ole32 / oleaut32 / WMI 原生 COM 接口的静态调用。
// 不启动任何子进程、不拼接命令行，也不把用户输入拼接进 WQL 或对象路径。

var (
	rulesOle32    = windows.NewLazySystemDLL("ole32.dll")
	rulesOleAut32 = windows.NewLazySystemDLL("oleaut32.dll")

	rulesProcCoInitEx  = rulesOle32.NewProc("CoInitializeEx")
	rulesProcCoInitSec = rulesOle32.NewProc("CoInitializeSecurity")
	rulesProcCoSet     = rulesOle32.NewProc("CoSetProxyBlanket")
	rulesProcCoNew     = rulesOle32.NewProc("CoCreateInstance")

	rulesProcAllocBSTR = rulesOleAut32.NewProc("SysAllocString")
	rulesProcFreeBSTR  = rulesOleAut32.NewProc("SysFreeString")
	rulesProcVarClear  = rulesOleAut32.NewProc("VariantClear")

	rulesProcSACreate      = rulesOleAut32.NewProc("SafeArrayCreate")
	rulesProcSADestroy     = rulesOleAut32.NewProc("SafeArrayDestroy")
	rulesProcSALBound      = rulesOleAut32.NewProc("SafeArrayGetLBound")
	rulesProcSAUBound      = rulesOleAut32.NewProc("SafeArrayGetUBound")
	rulesProcSAAccessData  = rulesOleAut32.NewProc("SafeArrayAccessData")
	rulesProcSAUnaccessDat = rulesOleAut32.NewProc("SafeArrayUnaccessData")
)

const (
	rulesCOInitMultithreaded = 0

	rulesRPCCAuthnDefault   = 0
	rulesRPCCAuthnWinNT     = 10
	rulesRPCCAuthnLevelCall = 6
	rulesRPCCImpImpersonate = 3
	rulesRPCESChangedMode   = 0x80010106

	rulesVTBool      = 11
	rulesVTBSTR      = 8
	rulesVTI2        = 2
	rulesVTI4        = 3
	rulesVTI8        = 20
	rulesVTUI1       = 17
	rulesVTUI2       = 18
	rulesVTUI4       = 19
	rulesVTUI8       = 21
	rulesVTUint      = 23
	rulesVTInt       = 22
	rulesVTNull      = 1
	rulesVTArrayBSTR = 0x2008
	rulesVTArrayVar  = 0x200c

	rulesCIMUint16  = 18
	rulesCIMUint32  = 19
	rulesCIMString  = 8
	rulesCIMBoolean = 11

	rulesWBEMFlagUpdateOnly        = 0x1
	rulesWBEMFlagCreateOnly        = 0x2
	rulesWBEMFlagCreateOrUpd       = 0x0
	rulesWBEMFlagForwardOnly       = 0x20
	rulesWBEMFlagReturnImmediately = 0x10

	rulesWBEMSFalse    = 1
	rulesWBEMSTimedOut = 0x40004
	rulesWBEMENotFound = 0x80041002

	rulesNamespaceSecurity = "ROOT\\standardcimv2"
)

func rulesParseGUID(s string) (windows.GUID, error) {
	return windows.GUIDFromString("{" + strings.Trim(strings.TrimSpace(s), "{}") + "}")
}

func rulesMustGUID(raw string) windows.GUID {
	g, err := rulesParseGUID(raw)
	if err != nil {
		panic(err)
	}
	return g
}

var (
	rulesCLSIDWbemLocator = rulesMustGUID("4590F811-1D3A-11D0-891F-00AA004B2E24")
	rulesIIDWbemLocator   = rulesMustGUID("DC12A687-737F-11CF-884D-00AA004B2E24")
	rulesCLSIDWbemContext = rulesMustGUID("674B6698-EE92-11D0-AD71-00C04FD8FDFF")
	rulesIIDWbemContext   = rulesMustGUID("44ACA674-E8FC-11D0-A07C-00C04FB68820")
	rulesCLSIDFwPolicy2   = rulesMustGUID("E2B3C97F-6AE1-41AC-817A-F6F92166D7DD")
	rulesIIDFwPolicy2     = rulesMustGUID("98325047-C671-4174-8D81-DEFCD3F03186")
)

// 64 位 Windows VARIANT 布局（union 偏移 8，总大小 24 字节）。
type rulesVariant struct {
	vt    uint16
	r1    uint16
	r2    uint16
	r3    uint16
	data  uintptr
	data2 uintptr
}

type rulesSafeArrayBound struct {
	cElements uint32
	lLbound   int32
}

//go:uintptrescapes
func rulesComCall(obj unsafe.Pointer, idx int, args ...uintptr) uintptr {
	if obj == nil {
		return 0x80004003 // E_POINTER
	}
	vt := *(*unsafe.Pointer)(obj)
	fn := (*[80]uintptr)(vt)[idx]
	all := make([]uintptr, 0, len(args)+1)
	all = append(all, uintptr(obj))
	all = append(all, args...)
	r, _, _ := syscall.SyscallN(fn, all...)
	return r
}

func rulesComRelease(obj unsafe.Pointer) {
	if obj != nil {
		rulesComCall(obj, 2) // IUnknown::Release
	}
}

func rulesCoCreate(clsid, iid *windows.GUID) (unsafe.Pointer, error) {
	var out unsafe.Pointer
	hr, _, _ := syscall.SyscallN(rulesProcCoNew.Addr(), uintptr(unsafe.Pointer(clsid)), 0, 1 /*CLSCTX_INPROC_SERVER*/, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 || out == nil {
		return nil, rulesHResultErr("CoCreateInstance", hr)
	}
	return out, nil
}

func rulesSetProxyBlanket(obj unsafe.Pointer) {
	if obj == nil {
		return
	}
	syscall.SyscallN(rulesProcCoSet.Addr(),
		uintptr(obj), rulesRPCCAuthnWinNT, 0, 0, rulesRPCCAuthnLevelCall, rulesRPCCImpImpersonate, 0, 0)
}

func rulesHResultErr(op string, hr uintptr) error {
	code := uint32(hr)
	msg := map[uint32]string{
		0x80070005: "权限不足（拒绝访问），需要管理员权限或对应策略写权限",
		0x80041003: "WMI 拒绝访问（权限不足）",
		0x80041002: "WMI 对象不存在（可能已被外部删除）",
		0x80041019: "原生对象已存在",
		0x80041008: "参数无效",
		0x8004100C: "不支持的提供器功能",
		0x80041001: "WMI 提供器执行失败",
		0x8004100D: "类型不匹配",
		0x8001011E: "RPC 服务不可用",
	}[code]
	if msg == "" {
		msg = "原生接口调用失败"
	}
	return fmt.Errorf("%s：%s（HRESULT 0x%08X）", op, msg, code)
}

func rulesSysAllocBSTR(s string) (uintptr, error) {
	if strings.ContainsRune(s, 0) {
		return 0, errors.New("字符串包含 NUL 字符")
	}
	ws, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return 0, err
	}
	b, _, _ := syscall.SyscallN(rulesProcAllocBSTR.Addr(), uintptr(unsafe.Pointer(ws)))
	if b == 0 && s != "" {
		return 0, errors.New("分配 BSTR 失败")
	}
	return b, nil
}

func rulesSysFreeBSTR(b uintptr) {
	if b != 0 {
		syscall.SyscallN(rulesProcFreeBSTR.Addr(), b)
	}
}

// VT_BSTR 使用 VARIANT 联合体中的 BSTR 指针。只在原生值存活期间
// 读取该指针，并在 VariantClear 前复制字符串。
func (v *rulesVariant) bstrString() string {
	if v == nil || v.vt != rulesVTBSTR || v.data == 0 {
		return ""
	}
	b := *(**uint16)(unsafe.Pointer(&v.data))
	return windows.UTF16PtrToString(b)
}

func rulesVarClear(v *rulesVariant) {
	syscall.SyscallN(rulesProcVarClear.Addr(), uintptr(unsafe.Pointer(v)))
}

func rulesVarFromBSTR(s string) (rulesVariant, error) {
	b, err := rulesSysAllocBSTR(s)
	if err != nil {
		return rulesVariant{}, err
	}
	return rulesVariant{vt: rulesVTBSTR, data: b}, nil
}

func rulesVarUint16(v uint16) rulesVariant { return rulesVariant{vt: rulesVTUI2, data: uintptr(v)} }
func rulesVarUint32(v uint32) rulesVariant { return rulesVariant{vt: rulesVTUI4, data: uintptr(v)} }
func rulesVarBool(v bool) rulesVariant {
	if v {
		return rulesVariant{vt: rulesVTBool, data: 0xffff}
	}
	return rulesVariant{vt: rulesVTBool}
}

func rulesVarStrArray(items []string) (rulesVariant, error) {
	if len(items) == 0 {
		return rulesVariant{vt: rulesVTNull}, nil
	}
	b := rulesSafeArrayBound{cElements: uint32(len(items)), lLbound: 0}
	psa, _, _ := syscall.SyscallN(rulesProcSACreate.Addr(), rulesVTBSTR, 1, uintptr(unsafe.Pointer(&b)))
	if psa == 0 {
		return rulesVariant{}, errors.New("创建 SAFEARRAY 失败")
	}
	var data unsafe.Pointer
	hr, _, _ := syscall.SyscallN(rulesProcSAAccessData.Addr(), psa, uintptr(unsafe.Pointer(&data)))
	if int32(hr) < 0 || data == nil {
		syscall.SyscallN(rulesProcSADestroy.Addr(), psa)
		return rulesVariant{}, errors.New("锁定 SAFEARRAY 数据失败")
	}
	ptrs := unsafe.Slice((*uintptr)(unsafe.Pointer(data)), len(items))
	ok := true
	for i, s := range items {
		bstr, err := rulesSysAllocBSTR(s)
		if err != nil {
			ok = false
			break
		}
		ptrs[i] = bstr
	}
	syscall.SyscallN(rulesProcSAUnaccessDat.Addr(), psa)
	if !ok {
		syscall.SyscallN(rulesProcSADestroy.Addr(), psa)
		return rulesVariant{}, errors.New("写入 SAFEARRAY 元素失败")
	}
	return rulesVariant{vt: rulesVTArrayBSTR, data: psa}, nil
}

func rulesSafeArrayStrings(vt uint16, psa uintptr) ([]string, error) {
	if psa == 0 {
		return nil, nil
	}
	var lo, hi int32
	hr, _, _ := syscall.SyscallN(rulesProcSALBound.Addr(), psa, 1, uintptr(unsafe.Pointer(&lo)))
	if int32(hr) < 0 {
		return nil, rulesHResultErr("SafeArrayGetLBound", hr)
	}
	hr, _, _ = syscall.SyscallN(rulesProcSAUBound.Addr(), psa, 1, uintptr(unsafe.Pointer(&hi)))
	if int32(hr) < 0 {
		return nil, rulesHResultErr("SafeArrayGetUBound", hr)
	}
	if hi < lo {
		return nil, nil
	}
	count := int(hi - lo + 1)
	if count < 0 || count > 65536 {
		return nil, fmt.Errorf("数组元素数异常：%d", count)
	}
	var data unsafe.Pointer
	hr, _, _ = syscall.SyscallN(rulesProcSAAccessData.Addr(), psa, uintptr(unsafe.Pointer(&data)))
	if int32(hr) < 0 {
		return nil, rulesHResultErr("SafeArrayAccessData", hr)
	}
	defer syscall.SyscallN(rulesProcSAUnaccessDat.Addr(), psa)
	out := make([]string, 0, count)
	if vt == rulesVTArrayBSTR {
		for _, b := range unsafe.Slice((**uint16)(data), count) {
			if b != nil {
				out = append(out, windows.UTF16PtrToString(b))
			}
		}
	} else {
		vars := unsafe.Slice((*rulesVariant)(unsafe.Pointer(data)), count)
		for i := 0; i < count; i++ {
			if vars[i].vt == rulesVTBSTR && vars[i].data != 0 {
				out = append(out, vars[i].bstrString())
			}
		}
	}
	return out, nil
}

// withRulesCOM 在固定 OS 线程上执行 COM 调用，避免 goroutine 迁移导致 COM 代理跨线程误用。
func withRulesCOM(ctx context.Context, fn func() error) error {
	return rulesCOMTask(ctx, fn, true)
}

// 系统写入开始后即便上层取消，也要先等本次原生调用交还控制权。
// 避免旧调用与下一步回读、补偿或另一份计划并发改动系统。
func rulesCOMTask(ctx context.Context, fn func() error, writing bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// COM 初始化早于任务的异常处理，先检查入口，避免缺少导出时 Addr 触发 panic。
	for _, proc := range []*windows.LazyProc{rulesProcCoInitEx, rulesProcCoInitSec} {
		if err := proc.Find(); err != nil {
			return err
		}
	}
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hr, _, _ := syscall.SyscallN(rulesProcCoInitEx.Addr(), 0, rulesCOInitMultithreaded)
		uninit := hr == 0 || hr == 1 // S_OK 或 S_FALSE 均需配对 CoUninitialize
		if int32(hr) < 0 && uint32(hr) != rulesRPCESChangedMode {
			done <- rulesHResultErr("CoInitializeEx", hr)
			return
		}
		if uninit {
			defer windows.CoUninitialize()
		}
		// 本地 WMI 需要 Impersonate 级别；进程内已初始化安全上下文时忽略 RPC_E_TOO_LATE。
		syscall.SyscallN(rulesProcCoInitSec.Addr(), 0, uintptr(0xffffffff), 0, 0, rulesRPCCAuthnDefault, rulesRPCCImpImpersonate, 0, 0, 0)

		defer func() {
			if r := recover(); r != nil {
				done <- fmt.Errorf("原生策略 COM 调用异常：%v", r)
			}
		}()
		if err := ctx.Err(); err != nil {
			done <- err
			return
		}
		done <- fn()
	}()
	if writing {
		return <-done
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

type rulesWmiSession struct {
	svc unsafe.Pointer
}

func rulesOpenWmiSession() (*rulesWmiSession, error) {
	loc, err := rulesCoCreate(&rulesCLSIDWbemLocator, &rulesIIDWbemLocator)
	if err != nil {
		return nil, err
	}
	defer rulesComRelease(loc)
	bns, err := rulesSysAllocBSTR(rulesNamespaceSecurity)
	if err != nil {
		return nil, err
	}
	defer rulesSysFreeBSTR(bns)
	var svc unsafe.Pointer
	// IWbemLocator::ConnectServer (vtable 3)
	hr := rulesComCall(loc, 3, bns, 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&svc)))
	if int32(hr) < 0 || svc == nil {
		return nil, rulesHResultErr("连接 WMI root\\standardcimv2", hr)
	}
	rulesSetProxyBlanket(svc)
	return &rulesWmiSession{svc: svc}, nil
}

func (s *rulesWmiSession) close() {
	if s != nil && s.svc != nil {
		rulesComRelease(s.svc)
		s.svc = nil
	}
}

func rulesNewWmiContext(store string) (unsafe.Pointer, error) {
	ctx, err := rulesCoCreate(&rulesCLSIDWbemContext, &rulesIIDWbemContext)
	if err != nil {
		return nil, err
	}
	rulesSetProxyBlanket(ctx)
	if store != "" {
		if err := rulesCtxPutStr(ctx, "PolicyStore", store); err != nil {
			rulesComRelease(ctx)
			return nil, err
		}
	}
	return ctx, nil
}

func rulesCtxPutStr(ctx unsafe.Pointer, key, val string) error {
	v, err := rulesVarFromBSTR(val)
	if err != nil {
		return err
	}
	defer rulesVarClear(&v)
	ws, err := windows.UTF16PtrFromString(key)
	if err != nil {
		return err
	}
	hr := rulesComCall(ctx, 8 /*SetValue*/, uintptr(unsafe.Pointer(ws)), 0, uintptr(unsafe.Pointer(&v)))
	if int32(hr) < 0 {
		return rulesHResultErr("设置上下文选项 "+key, hr)
	}
	return nil
}

func rulesCtxPutStrArray(ctx unsafe.Pointer, key string, items []string) error {
	v, err := rulesVarStrArray(items)
	if err != nil {
		return err
	}
	defer rulesVarClear(&v)
	ws, err := windows.UTF16PtrFromString(key)
	if err != nil {
		return err
	}
	hr := rulesComCall(ctx, 8 /*SetValue*/, uintptr(unsafe.Pointer(ws)), 0, uintptr(unsafe.Pointer(&v)))
	if int32(hr) < 0 {
		return rulesHResultErr("设置上下文选项 "+key, hr)
	}
	return nil
}

func (s *rulesWmiSession) enumEach(ctx context.Context, className string, wctx unsafe.Pointer, fn func(obj unsafe.Pointer) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	bcls, err := rulesSysAllocBSTR(className)
	if err != nil {
		return err
	}
	var enum unsafe.Pointer
	// IWbemServices::CreateInstanceEnum (vtable 18)
	hr := rulesComCall(s.svc, 18, bcls, rulesWBEMFlagForwardOnly|rulesWBEMFlagReturnImmediately, uintptr(wctx), uintptr(unsafe.Pointer(&enum)))
	rulesSysFreeBSTR(bcls)
	if int32(hr) < 0 || enum == nil {
		return rulesHResultErr("枚举类 "+className, hr)
	}
	return rulesEachObject(ctx, className, enum, fn)
}

// 接管枚举器，统一处理取消、批量释放及提供器错误。
func rulesEachObject(ctx context.Context, className string, enum unsafe.Pointer, fn func(obj unsafe.Pointer) error) error {
	defer rulesComRelease(enum)
	rulesSetProxyBlanket(enum)

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var batch [64]unsafe.Pointer
		var got uint32
		hr := rulesComCall(enum, 4 /*Next*/, 1500, uintptr(len(batch)), uintptr(unsafe.Pointer(&batch[0])), uintptr(unsafe.Pointer(&got)))
		if uint32(hr) == rulesWBEMSTimedOut && got == 0 {
			continue
		}
		if int32(hr) < 0 {
			for i := uint32(0); i < got && i < uint32(len(batch)); i++ {
				rulesComRelease(batch[i])
			}
			return rulesHResultErr("读取 "+className+" 实例", hr)
		}
		n := int(got)
		if n > len(batch) {
			n = len(batch)
		}
		for i := 0; i < n; i++ {
			obj := batch[i]
			err := fn(obj)
			rulesComRelease(obj)
			if err != nil {
				for j := i + 1; j < n; j++ {
					rulesComRelease(batch[j])
				}
				return err
			}
		}
		if uint32(hr) == rulesWBEMSFalse || n == 0 {
			return nil
		}
	}
}

func (s *rulesWmiSession) getObject(path string, wctx unsafe.Pointer) (unsafe.Pointer, error) {
	bp, err := rulesSysAllocBSTR(path)
	if err != nil {
		return nil, err
	}
	defer rulesSysFreeBSTR(bp)
	var obj unsafe.Pointer
	// IWbemServices::GetObject (vtable 6)
	hr := rulesComCall(s.svc, 6, bp, 0, uintptr(wctx), uintptr(unsafe.Pointer(&obj)), 0)
	if int32(hr) < 0 || obj == nil {
		return nil, rulesHResultErr("GetObject", hr)
	}
	rulesSetProxyBlanket(obj)
	return obj, nil
}

func (s *rulesWmiSession) spawnInstance(className string) (unsafe.Pointer, error) {
	cls, err := s.getObject(className, nil)
	if err != nil {
		return nil, err
	}
	defer rulesComRelease(cls)
	var inst unsafe.Pointer
	// IWbemClassObject::SpawnInstance (vtable 15)
	hr := rulesComCall(cls, 15, 0, uintptr(unsafe.Pointer(&inst)))
	if int32(hr) < 0 || inst == nil {
		return nil, rulesHResultErr("SpawnInstance "+className, hr)
	}
	rulesSetProxyBlanket(inst)
	return inst, nil
}

func (s *rulesWmiSession) putInstance(obj unsafe.Pointer, flags int, wctx unsafe.Pointer) error {
	rulesSetProxyBlanket(obj)
	// IWbemServices::PutInstance (vtable 14)
	hr := rulesComCall(s.svc, 14, uintptr(obj), uintptr(uint32(flags)), uintptr(wctx), 0)
	if int32(hr) < 0 {
		if uint32(hr) == 0x80070005 || uint32(hr) == 0x80041003 {
			return fmt.Errorf("%w：%w", errWriteAccessDenied, rulesHResultErr("PutInstance", hr))
		}
		return rulesHResultErr("PutInstance", hr)
	}
	return nil
}

func (s *rulesWmiSession) deleteInstance(path string, wctx unsafe.Pointer) error {
	bp, err := rulesSysAllocBSTR(path)
	if err != nil {
		return err
	}
	defer rulesSysFreeBSTR(bp)
	// IWbemServices::DeleteInstance (vtable 16)
	hr := rulesComCall(s.svc, 16, bp, 0, uintptr(wctx), 0)
	if int32(hr) < 0 {
		return rulesHResultErr("DeleteInstance", hr)
	}
	return nil
}

func (s *rulesWmiSession) execMethod(path, method string, wctx unsafe.Pointer) error {
	bp, err := rulesSysAllocBSTR(path)
	if err != nil {
		return err
	}
	defer rulesSysFreeBSTR(bp)
	bm, err := rulesSysAllocBSTR(method)
	if err != nil {
		return err
	}
	defer rulesSysFreeBSTR(bm)
	var out unsafe.Pointer
	// IWbemServices::ExecMethod (vtable 24)
	hr := rulesComCall(s.svc, 24, bp, bm, 0, uintptr(wctx), 0, uintptr(unsafe.Pointer(&out)), 0)
	if int32(hr) < 0 {
		return rulesHResultErr("ExecMethod "+method, hr)
	}
	if out != nil {
		defer rulesComRelease(out)
		if rv, ok, err := rulesObjUint(out, "ReturnValue"); err == nil && ok && rv != 0 {
			return fmt.Errorf("原生方法 %s 返回非零状态 %d", method, rv)
		}
	}
	return nil
}

func rulesObjRaw(obj unsafe.Pointer, name string) (rulesVariant, bool, error) {
	ws, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return rulesVariant{}, false, err
	}
	var v rulesVariant
	// IWbemClassObject::Get (vtable 4)
	hr := rulesComCall(obj, 4, uintptr(unsafe.Pointer(ws)), 0, uintptr(unsafe.Pointer(&v)), 0, 0)
	if uint32(hr) == rulesWBEMENotFound || uint32(hr) == rulesWBEMSFalse {
		return rulesVariant{}, false, nil
	}
	if int32(hr) < 0 {
		return rulesVariant{}, false, rulesHResultErr("读取属性 "+name, hr)
	}
	return v, true, nil
}

func rulesObjPut(obj unsafe.Pointer, name string, v *rulesVariant, cimType uint32) error {
	ws, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	// IWbemClassObject::Put (vtable 5)
	hr := rulesComCall(obj, 5, uintptr(unsafe.Pointer(ws)), 0, uintptr(unsafe.Pointer(v)), uintptr(cimType))
	if int32(hr) < 0 {
		return rulesHResultErr("设置属性 "+name, hr)
	}
	return nil
}

func rulesVariantToString(v *rulesVariant) (string, bool) {
	if v == nil {
		return "", false
	}
	switch v.vt {
	case rulesVTBSTR:
		return v.bstrString(), true
	case rulesVTUI2, rulesVTUI4, rulesVTUint, rulesVTI2, rulesVTI4:
		n, ok := rulesVariantToUint(v)
		return strconv.FormatUint(n, 10), ok
	}
	return "", false
}

func rulesObjStr(obj unsafe.Pointer, name string) (string, bool, error) {
	v, ok, err := rulesObjRaw(obj, name)
	if err != nil || !ok {
		return "", ok, err
	}
	defer rulesVarClear(&v)
	s, valid := rulesVariantToString(&v)
	return s, valid, nil
}

func rulesObjStrings(obj unsafe.Pointer, name string) ([]string, bool, error) {
	v, ok, err := rulesObjRaw(obj, name)
	if err != nil || !ok {
		return nil, ok, err
	}
	defer rulesVarClear(&v)
	switch v.vt {
	case rulesVTBSTR:
		if v.data == 0 {
			return nil, true, nil
		}
		return []string{v.bstrString()}, true, nil
	case rulesVTArrayBSTR, rulesVTArrayVar:
		list, err := rulesSafeArrayStrings(v.vt, v.data)
		return list, true, err
	}
	return nil, false, nil
}

func rulesVariantToUint(v *rulesVariant) (uint64, bool) {
	if v == nil {
		return 0, false
	}
	switch v.vt {
	case rulesVTUI1:
		return uint64(*(*byte)(unsafe.Pointer(&v.data))), true
	case rulesVTUI2:
		return uint64(uint16(v.data)), true
	case rulesVTUI4, rulesVTUint:
		return uint64(uint32(v.data)), true
	case rulesVTI2:
		return uint64(uint16(v.data)), true
	case rulesVTI4, rulesVTInt:
		return uint64(uint32(v.data)), true
	case rulesVTUI8:
		return uint64(v.data), true
	case rulesVTI8:
		return uint64(v.data), true
	case rulesVTBool:
		if uint16(v.data) != 0 {
			return 1, true
		}
		return 0, true
	case rulesVTBSTR:
		n, err := strconv.ParseUint(v.bstrString(), 10, 64)
		if err != nil {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

func rulesObjUint(obj unsafe.Pointer, name string) (uint64, bool, error) {
	v, ok, err := rulesObjRaw(obj, name)
	if err != nil || !ok {
		return 0, ok, err
	}
	defer rulesVarClear(&v)
	n, valid := rulesVariantToUint(&v)
	return n, valid, nil
}

func rulesObjBool(obj unsafe.Pointer, name string) (bool, bool, error) {
	n, ok, err := rulesObjUint(obj, name)
	return n != 0, ok, err
}

func rulesObjPutStr(obj unsafe.Pointer, name, val string) error {
	v, err := rulesVarFromBSTR(val)
	if err != nil {
		return err
	}
	defer rulesVarClear(&v)
	return rulesObjPut(obj, name, &v, rulesCIMString)
}

func rulesObjPutUint16(obj unsafe.Pointer, name string, val uint16) error {
	// WMI 的 CIM_UINT16 与 CIM_UINT32 属性均以 VT_I4 在 VARIANT 中传输。
	v := rulesVariant{vt: rulesVTI4, data: uintptr(val)}
	return rulesObjPut(obj, name, &v, rulesCIMUint16)
}

func rulesObjPutUint32(obj unsafe.Pointer, name string, val uint32) error {
	v := rulesVariant{vt: rulesVTI4, data: uintptr(val)}
	return rulesObjPut(obj, name, &v, rulesCIMUint32)
}

func rulesObjPutBool(obj unsafe.Pointer, name string, val bool) error {
	v := rulesVarBool(val)
	return rulesObjPut(obj, name, &v, rulesCIMBoolean)
}

func rulesObjPutStrings(obj unsafe.Pointer, name string, items []string) error {
	v, err := rulesVarStrArray(items)
	if err != nil {
		return err
	}
	defer rulesVarClear(&v)
	// CIMTYPE 为字符串数组（CIM_STRING|CIM_FLAG_ARRAY=8|0x2000）。
	return rulesObjPut(obj, name, &v, 8|0x2000)
}

func rulesObjPath(obj unsafe.Pointer) (relPath, fullPath string, err error) {
	relPath, _, err = rulesObjStr(obj, "__RELPATH")
	if err != nil {
		return "", "", err
	}
	fullPath, _, _ = rulesObjStr(obj, "__PATH")
	return relPath, fullPath, nil
}
