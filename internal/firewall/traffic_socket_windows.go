//go:build windows

package firewall

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	trafficAFInet       = 2
	trafficAFInet6      = 23
	trafficTCPListeners = 3 // TCP_TABLE_OWNER_PID_LISTENER
	trafficTCPAll       = 5 // TCP_TABLE_OWNER_PID_ALL
	trafficUDPAll       = 1 // UDP_TABLE_OWNER_PID
	trafficListen       = 2 // MIB_TCP_STATE_LISTEN
	trafficSynSent      = 3 // MIB_TCP_STATE_SYN_SENT
	errBufOverflow      = 122
)

var (
	trafficIPHelperDLL    = windows.NewLazySystemDLL("iphlpapi.dll")
	procExtTCPTable       = trafficIPHelperDLL.NewProc("GetExtendedTcpTable")
	procExtUDPTable       = trafficIPHelperDLL.NewProc("GetExtendedUdpTable")
	procTCPStats4         = trafficIPHelperDLL.NewProc("GetPerTcpConnectionEStats")
	procTCPStats6         = trafficIPHelperDLL.NewProc("GetPerTcp6ConnectionEStats")
	trafficKernel32       = windows.NewLazySystemDLL("kernel32.dll")
	procQueryDosDevice    = trafficKernel32.NewProc("QueryDosDeviceW")
	procPackageFamilyName = trafficKernel32.NewProc("GetPackageFamilyName")

	trafficVersionDLL   = windows.NewLazySystemDLL("version.dll")
	procFileVerInfoSize = trafficVersionDLL.NewProc("GetFileVersionInfoSizeW")
	procFileVerInfo     = trafficVersionDLL.NewProc("GetFileVersionInfoW")
	procVerQueryValue   = trafficVersionDLL.NewProc("VerQueryValueW")

	trafficAdvapi32     = windows.NewLazySystemDLL("advapi32.dll")
	procOpenSCManager   = trafficAdvapi32.NewProc("OpenSCManagerW")
	procEnumServicesEx  = trafficAdvapi32.NewProc("EnumServicesStatusExW")
	procCloseServiceHdl = trafficAdvapi32.NewProc("CloseServiceHandle")
)

// 结构布局严格对应 iphlpapi/tcpmib/udpmib 中 *_OWNER_PID 表（字段均为 4 字节对齐）。
type trafficTCPRowOwnerPID struct {
	State, LocalAddr, LocalPort, RemoteAddr, RemotePort, OwningPID uint32
}

type trafficTCP6RowOwnerPID struct {
	LocalAddr     [16]byte
	LocalScopeID  uint32
	LocalPort     uint32
	RemoteAddr    [16]byte
	RemoteScopeID uint32
	RemotePort    uint32
	State         uint32
	OwningPID     uint32
}

type trafficUDPROwOwnerPID struct {
	LocalAddr, LocalPort, OwningPID uint32
}

type trafficUDP6RowOwnerPID struct {
	LocalAddr    [16]byte
	LocalScopeID uint32
	LocalPort    uint32
	OwningPID    uint32
}

type trafficEnumServiceStatusProcess struct {
	ServiceName             *uint16
	DisplayName             *uint16
	ServiceType             uint32
	CurrentState            uint32
	ControlsAccepted        uint32
	Win32ExitCode           uint32
	ServiceSpecificExitCode uint32
	CheckPoint              uint32
	WaitHint                uint32
	ProcessID               uint32
	ServiceFlags            uint32
}

func trafficPortFromDWORD(v uint32) uint16 {
	return (uint16(v)&0xff)<<8 | (uint16(v>>8) & 0xff)
}

func trafficIPv4FromDWORD(v uint32) netip.Addr {
	return netip.AddrFrom4([4]byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)})
}

func trafficErrText(code uint32) string {
	switch code {
	case 5:
		return "权限不足（拒绝访问）"
	case 50, 87:
		return fmt.Sprintf("地址族或协议表不受支持/未启用（代码 %d）", code)
	case 122:
		return "缓冲区不足"
	case 1008: // ERROR_NO_TOKEN / 空表相关
		return "表当前不可用（代码 1008）"
	}
	return fmt.Sprintf("系统返回码 %d（%s）", code, syscall.Errno(code).Error())
}

func trafficCallDLLTable(proc *windows.LazyProc, af uint32, tableClass uint32) ([]byte, error) {
	if err := proc.Find(); err != nil {
		return nil, fmt.Errorf("接口导出函数不可用：%w", err)
	}
	size := uint32(64 * 1024)
	for attempt := 0; attempt < 5; attempt++ {
		buf := make([]byte, size)
		r1, _, _ := proc.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&size)),
			0,
			uintptr(af),
			uintptr(tableClass),
			0,
		)
		if r1 == 0 {
			if uint64(size) > uint64(len(buf)) {
				size = uint32(len(buf))
			}
			if size < 4 {
				size = 4
			}
			return buf[:size], nil
		}
		if r1 == errBufOverflow {
			if size <= uint32(len(buf)) {
				size = uint32(len(buf)) * 2
			} else {
				size += 16384
			}
			continue
		}
		return nil, errors.New(trafficErrText(uint32(r1)))
	}
	return nil, errors.New("套接字表缓冲区多次扩容仍不足")
}

func trafficNormGUID(g string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(g), "{}"))
}

func trafficTrimZone(addr string) string {
	if a, err := netip.ParseAddr(addr); err == nil {
		return a.WithZone("").String()
	}
	return addr
}

// GetPerTcp6ConnectionEStats 接收的 MIB_TCP6ROW 以状态开头，
// 而 TCP6_OWNER_PID 表把状态放在地址和端口之后。
type trafficTCP6StatsRow struct {
	State                     uint32
	LocalAddr                 [16]byte
	LocalScopeID, LocalPort   uint32
	RemoteAddr                [16]byte
	RemoteScopeID, RemotePort uint32
}

type trafficSynInfo struct {
	ActiveOpen           byte
	_                    [3]byte
	MSSReceived, MSSSent uint32
}

// 只读查询握手时的 ActiveOpen；失败和空结果均不按端口大小推断。
func trafficReadOpener(proc *windows.LazyProc, row unsafe.Pointer) (string, string) {
	if proc.Find() != nil {
		return "", "系统未提供 TCP 握手信息"
	}
	info := trafficSynInfo{ActiveOpen: 0xff}
	rc, _, _ := proc.Call(uintptr(row), 0, 0, 0, 0, uintptr(unsafe.Pointer(&info)), 0, unsafe.Sizeof(info), 0, 0, 0)
	return trafficOpenDirection(uint32(rc), info.ActiveOpen)
}

func trafficOpenDirection(code uint32, active byte) (string, string) {
	if code == 5 {
		return "", "当前账户无权读取 TCP 握手信息"
	}
	if code != 0 || active > 1 {
		return "", "当前连接缺少可核实的握手信息"
	}
	if active == 1 {
		return Outbound, "Windows TCP 握手记录：本机主动连接"
	}
	return Inbound, "Windows TCP 握手记录：本机被动接受连接"
}

// 端口页不读取已建立的 TCP 会话，避免为无关连接打开进程及查询映像信息。
func collectListenerSockets(ctx context.Context, adapters []Adapter, adErr error) ([]TrafficSocketObservation, error) {
	return readTrafficTables(ctx, trafficTCPListeners, false, adapters, adErr)
}

func collectTrafficSockets(ctx context.Context, directions bool) ([]TrafficSocketObservation, error) {
	adapters, adErr := listTrafficAdaptersImpl(ctx)
	return readTrafficTables(ctx, trafficTCPAll, directions, adapters, adErr)
}

func readTrafficTables(ctx context.Context, tcpTable uint32, directions bool, adapters []Adapter, adErr error) ([]TrafficSocketObservation, error) {
	return readTrafficTablesForPID(ctx, tcpTable, directions, adapters, adErr, 0)
}

func readTrafficTablesForPID(ctx context.Context, tcpTable uint32, directions bool, adapters []Adapter, adErr error, onlyPID uint32) ([]TrafficSocketObservation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ipOwners := make(map[string][]string)
	for _, ad := range adapters {
		guid := trafficNormGUID(ad.GUID)
		if guid == "" {
			continue
		}
		for _, s := range ad.Addresses {
			if a, err := netip.ParseAddr(s); err == nil && !a.IsLoopback() {
				key := a.WithZone("").String()
				ipOwners[key] = append(ipOwners[key], guid)
			}
		}
	}

	type rawSocket struct {
		family              string
		proto               string
		laddr               string
		lport               uint16
		raddr               string
		rport               uint16
		pid                 uint32
		state               uint32
		scope               uint32
		localOnly           bool
		direction, evidence string
		missing             string // 非空表示该行的协议/族读取来源标签（失败时汇总）
	}
	var raws []rawSocket
	// 大型连接表只在活动会话上查询，避免权限受限时反复调用。
	remaining := 4096
	lookup := func(state uint32, proc *windows.LazyProc, row unsafe.Pointer) (string, string) {
		if !directions || state == trafficListen {
			return "", ""
		}
		if state == trafficSynSent {
			return Outbound, "IP Helper TCP 状态为 SYN-SENT（本机主动发起连接中）"
		}
		if state == 1 || state == 11 || state == 12 {
			return "", "连接已结束，Windows 正在回收端点"
		}
		if ctx.Err() != nil || remaining <= 0 {
			return "", "此轮没有可用的握手记录"
		}
		remaining--
		return trafficReadOpener(proc, row)
	}
	var missing, causes []string
	addMissing := func(label string, err error) {
		missing = append(missing, label)
		causes = append(causes, label+"："+err.Error())
	}
	if adErr != nil {
		addMissing("网卡地址归属映射", adErr)
	}

	// TCP v4
	if raw, err := trafficCallDLLTable(procExtTCPTable, trafficAFInet, tcpTable); err != nil {
		addMissing("TCP IPv4 套接字表", err)
	} else {
		stride := unsafe.Sizeof(trafficTCPRowOwnerPID{})
		n := uint64(*(*uint32)(unsafe.Pointer(&raw[0])))
		for i := uint64(0); i < n; i++ {
			off := uintptr(4) + uintptr(i)*stride
			if off+stride > uintptr(len(raw)) {
				break
			}
			r := (*trafficTCPRowOwnerPID)(unsafe.Pointer(&raw[off]))
			lp := trafficPortFromDWORD(r.LocalPort)
			rp := trafficPortFromDWORD(r.RemotePort)
			if lp == 0 {
				continue
			}
			lOnly := r.State == trafficListen
			if !lOnly && rp == 0 {
				continue
			}
			// MIB_TCPROW 与 IPv4 OWNER_PID 行的前五个 DWORD 布局相同。
			dir, proof := lookup(r.State, procTCPStats4, unsafe.Pointer(r))
			raws = append(raws, rawSocket{
				family: IPv4, proto: TCP,
				direction: dir, evidence: proof,
				laddr: trafficIPv4FromDWORD(r.LocalAddr).String(), lport: lp,
				raddr: trafficIPv4FromDWORD(r.RemoteAddr).String(), rport: rp,
				pid: r.OwningPID, state: r.State, localOnly: lOnly,
			})
		}
	}
	// TCP v6
	if raw, err := trafficCallDLLTable(procExtTCPTable, trafficAFInet6, tcpTable); err != nil {
		addMissing("TCP IPv6 套接字表", err)
	} else {
		stride := unsafe.Sizeof(trafficTCP6RowOwnerPID{})
		n := uint64(*(*uint32)(unsafe.Pointer(&raw[0])))
		for i := uint64(0); i < n; i++ {
			off := uintptr(4) + uintptr(i)*stride
			if off+stride > uintptr(len(raw)) {
				break
			}
			r := (*trafficTCP6RowOwnerPID)(unsafe.Pointer(&raw[off]))
			lp := trafficPortFromDWORD(r.LocalPort)
			rp := trafficPortFromDWORD(r.RemotePort)
			if lp == 0 {
				continue
			}
			la := netip.AddrFrom16(r.LocalAddr)
			if r.LocalScopeID != 0 && la.IsLinkLocalUnicast() {
				la = la.WithZone(strconv.FormatUint(uint64(r.LocalScopeID), 10))
			}
			ra := netip.AddrFrom16(r.RemoteAddr)
			if r.RemoteScopeID != 0 && ra.IsLinkLocalUnicast() {
				ra = ra.WithZone(strconv.FormatUint(uint64(r.RemoteScopeID), 10))
			}
			lOnly := r.State == trafficListen
			if !lOnly && rp == 0 {
				continue
			}
			stats := trafficTCP6StatsRow{r.State, r.LocalAddr, r.LocalScopeID, r.LocalPort, r.RemoteAddr, r.RemoteScopeID, r.RemotePort}
			dir, proof := lookup(r.State, procTCPStats6, unsafe.Pointer(&stats))
			raws = append(raws, rawSocket{
				family: IPv6, proto: TCP,
				direction: dir, evidence: proof,
				laddr: la.String(), lport: lp,
				raddr: ra.String(), rport: rp,
				pid: r.OwningPID, state: r.State, scope: r.LocalScopeID, localOnly: lOnly,
			})
		}
	}
	// UDP v4
	if raw, err := trafficCallDLLTable(procExtUDPTable, trafficAFInet, trafficUDPAll); err != nil {
		addMissing("UDP IPv4 绑定表", err)
	} else {
		stride := unsafe.Sizeof(trafficUDPROwOwnerPID{})
		n := uint64(*(*uint32)(unsafe.Pointer(&raw[0])))
		for i := uint64(0); i < n; i++ {
			off := uintptr(4) + uintptr(i)*stride
			if off+stride > uintptr(len(raw)) {
				break
			}
			r := (*trafficUDPROwOwnerPID)(unsafe.Pointer(&raw[off]))
			lp := trafficPortFromDWORD(r.LocalPort)
			if lp == 0 {
				continue
			}
			raws = append(raws, rawSocket{
				family: IPv4, proto: UDP,
				laddr: trafficIPv4FromDWORD(r.LocalAddr).String(), lport: lp,
				pid: r.OwningPID, localOnly: true,
			})
		}
	}
	// UDP v6
	if raw, err := trafficCallDLLTable(procExtUDPTable, trafficAFInet6, trafficUDPAll); err != nil {
		addMissing("UDP IPv6 绑定表", err)
	} else {
		stride := unsafe.Sizeof(trafficUDP6RowOwnerPID{})
		n := uint64(*(*uint32)(unsafe.Pointer(&raw[0])))
		for i := uint64(0); i < n; i++ {
			off := uintptr(4) + uintptr(i)*stride
			if off+stride > uintptr(len(raw)) {
				break
			}
			r := (*trafficUDP6RowOwnerPID)(unsafe.Pointer(&raw[off]))
			lp := trafficPortFromDWORD(r.LocalPort)
			if lp == 0 {
				continue
			}
			la := netip.AddrFrom16(r.LocalAddr)
			if r.LocalScopeID != 0 && la.IsLinkLocalUnicast() {
				la = la.WithZone(strconv.FormatUint(uint64(r.LocalScopeID), 10))
			}
			raws = append(raws, rawSocket{
				family: IPv6, proto: UDP,
				laddr: la.String(), lport: lp,
				pid: r.OwningPID, scope: r.LocalScopeID, localOnly: true,
			})
		}
	}
	var once sync.Once
	var names map[uint32]string
	toolhelpNames := func() map[uint32]string {
		once.Do(func() {
			names = trafficToolhelpProcessNames()
		})
		return names
	}
	var svcOnce sync.Once
	var svcByPID map[uint32][]string
	serviceNames := func() map[uint32][]string {
		svcOnce.Do(func() {
			svcByPID = trafficServiceNamesByPID()
		})
		return svcByPID
	}
	procCache := make(map[uint32]Process)
	now := time.Now()
	out := make([]TrafficSocketObservation, 0, len(raws))
	for _, r := range raws {
		if onlyPID != 0 && r.pid != onlyPID {
			continue
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		p, ok := procCache[r.pid]
		if !ok {
			p = trafficProcessByPID(r.pid)
			procCache[r.pid] = p
		}
		if p.Name == "" {
			p.Name = toolhelpNames()[r.pid]
		}
		if p.Path == "" && p.Problem == "" {
			p.Problem = "未能读取进程完整路径"
		}
		if p.Started.IsZero() && p.PID != 0 && p.Problem == "" {
			p.Problem = "未能读取进程启动时间"
		}
		svcs := serviceNames()[r.pid]
		if len(svcs) > 0 {
			p.Services = append([]string(nil), svcs...)
		}
		interfaceGUID := ""
		lPlain := trafficTrimZone(r.laddr)
		if a, err := netip.ParseAddr(lPlain); err == nil && !a.IsUnspecified() && !a.IsLoopback() {
			if owners := ipOwners[a.String()]; len(owners) == 1 {
				interfaceGUID = owners[0]
			}
		}
		f := Flow{
			Process:           p,
			Protocol:          r.proto,
			Family:            r.family,
			LocalAddr:         r.laddr,
			LocalPort:         r.lport,
			RemoteAddr:        r.raddr,
			RemotePort:        r.rport,
			InterfaceGUID:     interfaceGUID,
			InterfaceInferred: interfaceGUID != "",
			At:                now,
		}
		stateText := ""
		if r.proto == TCP {
			stateText = TrafficTCPStateText(r.state)
			if r.localOnly {
				// 监听行的远端列是占位值，不是来源设备。
				f.RemoteAddr, f.RemotePort = "", 0
				f.Evidence = "IP Helper TCP 监听套接字"
			} else {
				f.Direction, f.Evidence = r.direction, r.evidence
			}
		} else {
			stateText = "已绑定（无固定对端）"
			f.Evidence = "IP Helper UDP 本地绑定（无固定对端）"
		}
		f.ObjectKey = trafficConnectionObjectKey(f)
		out = append(out, TrafficSocketObservation{
			Flow: f, State: r.state, StateText: stateText,
			LocalOnly: r.localOnly, ScopeID: r.scope,
		})
	}
	if len(missing) > 0 {
		return out, &TrafficPartialError{Missing: missing, Causes: causes}
	}
	return out, nil
}

func trafficConnectionObjectKey(f Flow) string {
	return strings.Join([]string{
		f.Protocol, f.Family,
		f.LocalAddr, strconv.Itoa(int(f.LocalPort)),
		f.RemoteAddr, strconv.Itoa(int(f.RemotePort)), strings.ToLower(f.Process.Path),
		strconv.FormatUint(uint64(f.Process.PID), 10),
		strconv.FormatInt(f.Process.Started.UnixNano(), 10),
	}, "|")
}

// 仅当同一句柄同时确认无包身份、非应用容器时，才能排除应用包 SID 规则。
// 读取受限或平台未提供接口时保留未确认状态。
func trafficUnpackaged(h windows.Handle) bool {
	if procPackageFamilyName.Find() != nil {
		return false
	}
	var n uint32
	rc, _, _ := procPackageFamilyName.Call(uintptr(h), uintptr(unsafe.Pointer(&n)), 0)
	if rc != uintptr(windows.APPMODEL_ERROR_NO_PACKAGE) {
		return false
	}
	var token windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	const tokenIsAppContainer = 29 // TOKEN_INFORMATION_CLASS
	var appContainer uint32
	err := windows.GetTokenInformation(token, tokenIsAppContainer, (*byte)(unsafe.Pointer(&appContainer)), uint32(unsafe.Sizeof(appContainer)), &n)
	return err == nil && n == 4 && appContainer == 0
}

func trafficProcessByPID(pid uint32) Process {
	p := Process{PID: pid}
	if pid == 0 {
		p.Name = "进程已释放"
		p.Problem = "系统未保留端点所属进程（PID 0）"
		return p
	}
	if pid == 4 {
		p.Name = "System"
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			p.Problem = "进程已退出（打开进程失败）"
		} else if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			p.Problem = "权限不足，无法读取进程路径与启动时间"
		} else {
			p.Problem = "打开进程失败：" + err.Error()
		}
		return p
	}
	defer windows.CloseHandle(h)
	var buf [1024]uint16
	size := uint32(len(buf))
	pathErr := windows.QueryFullProcessImageName(h, 0, &buf[0], &size)
	if pathErr == nil && size > 0 {
		p.Path = windows.UTF16ToString(buf[:size])
	}
	var created, exited, kernel, user windows.Filetime
	timeErr := windows.GetProcessTimes(h, &created, &exited, &kernel, &user)
	if timeErr == nil {
		p.Started = time.Unix(0, created.Nanoseconds()).UTC()
	}
	if p.Path != "" {
		p.Name = filepath.Base(p.Path)
		p.App = trafficFileDescription(p.Path)
		p.unpackaged = trafficUnpackaged(h)
	}
	switch {
	case p.Path == "" && timeErr != nil:
		p.Problem = "无法读取进程映像路径和启动时间"
	case p.Path == "":
		p.Problem = "权限不足或无法读取进程映像路径：" + errString(pathErr)
	case timeErr != nil || p.Started.IsZero():
		p.Problem = "无法读取进程启动时间，不能核实运行实例"
	}
	return p
}

func errString(err error) string {
	if err == nil {
		return "未知原因"
	}
	return err.Error()
}

func trafficToolhelpProcessNames() map[uint32]string {
	out := make(map[uint32]string)
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer windows.CloseHandle(h)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(h, &pe); err != nil {
		return out
	}
	for {
		name := windows.UTF16ToString(pe.ExeFile[:])
		if _, ok := out[pe.ProcessID]; !ok || out[pe.ProcessID] == "" {
			out[pe.ProcessID] = name
		}
		if err := windows.Process32Next(h, &pe); err != nil {
			break
		}
	}
	return out
}

// trafficServiceNamesByPID 只读枚举当前正在运行的服务及其宿主 PID，不修改服务状态。
func trafficServiceNamesByPID() map[uint32][]string {
	out := make(map[uint32][]string)
	if procOpenSCManager.Find() != nil || procEnumServicesEx.Find() != nil || procCloseServiceHdl.Find() != nil {
		return out
	}
	scm, _, _ := procOpenSCManager.Call(0, 0, 4) // SC_MANAGER_ENUMERATE_SERVICE
	if scm == 0 {
		return out
	}
	defer procCloseServiceHdl.Call(scm)
	var needed, returned, resume uint32
	bufSize := uint32(64 * 1024)
	resume = 0
	stride := unsafe.Sizeof(trafficEnumServiceStatusProcess{})
	for iter := 0; iter < 64; iter++ {
		returned = 0
		buf := make([]byte, bufSize)
		r1, _, _ := procEnumServicesEx.Call(
			scm, 0, 0x30, 3, // SC_ENUM_PROCESS_INFO, SERVICE_WIN32, SERVICE_STATE_ALL
			uintptr(unsafe.Pointer(&buf[0])), uintptr(bufSize),
			uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&returned)),
			uintptr(unsafe.Pointer(&resume)), 0,
		)
		if r1 == 0 && returned == 0 {
			if resume != 0 && iter < 63 {
				continue
			}
			break
		}
		maxEntries := int(uintptr(len(buf)) / stride)
		if int(returned) < maxEntries {
			maxEntries = int(returned)
		}
		for i := 0; i < maxEntries; i++ {
			off := uintptr(i) * stride
			if off+stride > uintptr(len(buf)) {
				break
			}
			s := (*trafficEnumServiceStatusProcess)(unsafe.Pointer(&buf[off]))
			if s.ProcessID != 0 && s.CurrentState == 4 && s.ServiceName != nil { // SERVICE_RUNNING
				// MSFT_NetServiceFilter 使用服务短名，显示名称可能已本地化。
				label := windows.UTF16PtrToString(s.ServiceName)
				out[s.ProcessID] = append(out[s.ProcessID], label)
			}
		}
		if resume == 0 {
			break
		}
		if r1 == 234 && int(needed) > int(bufSize) { // ERROR_MORE_DATA
			bufSize = needed + 8192
		}
	}
	return out
}

var (
	trafficDescMu    sync.Mutex
	trafficDescCache = make(map[string]string)
)

func trafficFileDescription(path string) string {
	if path == "" || procFileVerInfoSize.Find() != nil || procFileVerInfo.Find() != nil || procVerQueryValue.Find() != nil {
		return ""
	}
	trafficDescMu.Lock()
	if v, ok := trafficDescCache[path]; ok {
		trafficDescMu.Unlock()
		return v
	}
	trafficDescMu.Unlock()

	p, err := windows.UTF16FromString(path)
	if err != nil {
		return ""
	}
	var handle uint32
	size, _, _ := procFileVerInfoSize.Call(uintptr(unsafe.Pointer(&p[0])), uintptr(unsafe.Pointer(&handle)))
	if size == 0 {
		return ""
	}
	buf := make([]byte, size)
	r1, _, _ := procFileVerInfo.Call(uintptr(unsafe.Pointer(&p[0])), 0, uintptr(size), uintptr(unsafe.Pointer(&buf[0])))
	if r1 == 0 {
		return ""
	}
	queryString := func(sub string) string {
		s16, err := windows.UTF16FromString(sub)
		if err != nil {
			return ""
		}
		var valPtr unsafe.Pointer
		var valLen uint32
		ok, _, _ := procVerQueryValue.Call(
			uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&s16[0])),
			uintptr(unsafe.Pointer(&valPtr)), uintptr(unsafe.Pointer(&valLen)),
		)
		if ok == 0 || valPtr == nil || valLen == 0 {
			return ""
		}
		return strings.TrimSpace(windows.UTF16PtrToString((*uint16)(valPtr)))
	}
	lang, cs := uint16(0x0409), uint16(0x04b0)
	trans := `\VarFileInfo\Translation`
	t16, _ := windows.UTF16FromString(trans)
	var tPtr unsafe.Pointer
	var tLen uint32
	ok, _, _ := procVerQueryValue.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&t16[0])), uintptr(unsafe.Pointer(&tPtr)), uintptr(unsafe.Pointer(&tLen)))
	if ok != 0 && tPtr != nil && tLen >= 4 {
		lang = *(*uint16)(tPtr)
		cs = *(*uint16)(unsafe.Add(tPtr, 2))
	}
	out := ""
	for _, kv := range []string{"FileDescription", "ProductName"} {
		v := queryString(fmt.Sprintf(`\StringFileInfo\%04x%04x\%s`, lang, cs, kv))
		if v != "" {
			out = v
			break
		}
	}
	if out != "" {
		trafficDescMu.Lock()
		if len(trafficDescCache) > 4096 {
			trafficDescCache = make(map[string]string)
		}
		trafficDescCache[path] = out
		trafficDescMu.Unlock()
	}
	return out
}

func listTrafficAdaptersImpl(ctx context.Context) ([]Adapter, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	size := uint32(32 * 1024)
	var raw []byte
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		raw = make([]byte, size)
		err = windows.GetAdaptersAddresses(windows.AF_UNSPEC, 0x02|0x04, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&raw[0])), &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		break
	}
	if err != nil {
		return nil, fmt.Errorf("GetAdaptersAddresses：%w", err)
	}
	out := make([]Adapter, 0)
	for p := (*windows.IpAdapterAddresses)(unsafe.Pointer(&raw[0])); p != nil; p = p.Next {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		guid := ""
		if p.AdapterName != nil {
			guid = strings.Trim(windows.BytePtrToString(p.AdapterName), "{}")
		}
		name := windows.UTF16PtrToString(p.FriendlyName)
		if name == "" {
			name = windows.UTF16PtrToString(p.Description)
		}
		a := Adapter{
			GUID: guid, Name: name, Kind: trafficIfTypeLabel(p.IfType),
			Index: int(p.IfIndex), IPv6Index: int(p.Ipv6IfIndex),
			Up: p.OperStatus == windows.IfOperStatusUp,
		}
		for u := p.FirstUnicastAddress; u != nil; u = u.Next {
			ip := u.Address.IP()
			if ip == nil {
				continue
			}
			if na, err := netip.ParseAddr(ip.String()); err == nil {
				a.Addresses = append(a.Addresses, na.WithZone("").String())
			}
		}
		out = append(out, a)
	}
	return out, nil
}

func trafficIfTypeLabel(t uint32) string {
	switch t {
	case 6:
		return "以太网"
	case 71:
		return "Wi-Fi"
	case 23:
		return "PPP"
	case 131, 14:
		return "隧道"
	case 243, 244:
		return "无线广域网"
	case windows.IF_TYPE_SOFTWARE_LOOPBACK:
		return "回环"
	default:
		return fmt.Sprintf("类型 %d", t)
	}
}

func trafficReadDosDevices() map[string]string {
	out := make(map[string]string)
	if procQueryDosDevice.Find() != nil {
		return out
	}
	for c := 'A'; c <= 'Z'; c++ {
		drive := string(rune(c)) + ":"
		dp, _ := windows.UTF16FromString(drive)
		buf := make([]uint16, 1024)
		n, _, _ := procQueryDosDevice.Call(uintptr(unsafe.Pointer(&dp[0])), uintptr(unsafe.Pointer(&buf[0])), 1024)
		if n == 0 {
			continue
		}
		dev := strings.ToLower(strings.TrimSpace(windows.UTF16ToString(buf[:n])))
		if dev != "" {
			out[dev] = drive
		}
	}
	return out
}

func trafficConvertNTPath(path string, drives map[string]string) string {
	p := strings.TrimSpace(path)
	lower := strings.ToLower(p)
	if strings.HasPrefix(lower, `\systemroot\`) {
		root := osSystemRoot()
		return root + `\` + p[len(`\systemroot\`):]
	}
	for dev, drive := range drives {
		if strings.HasPrefix(lower, dev+`\`) {
			return drive + `\` + p[len(dev)+1:]
		}
	}
	return p
}

func osSystemRoot() string {
	if s := strings.TrimSpace(os.Getenv("SystemRoot")); s != "" {
		return s
	}
	return `C:\Windows`
}

func trafficSameProcessInstance(want, got Process) (bool, string) {
	if want.PID != got.PID {
		return false, "PID 已变化"
	}
	if !want.Identified() || !got.Identified() {
		return false, "进程实例身份不完整"
	}
	if !want.Started.Equal(got.Started) {
		return false, "进程启动时间不同（PID 已复用）"
	}
	if want.Path != "" && got.Path != "" {
		if !strings.EqualFold(filepath.Clean(want.Path), filepath.Clean(got.Path)) {
			return false, "进程映像路径已变化"
		}
	}
	return true, ""
}

func recheckFlowImpl(ctx context.Context, f Flow) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p := f.Process
	if p.PID == 0 || p.Path == "" || p.Started.IsZero() {
		return errors.New("进程身份不完整（缺少 PID、完整路径或启动时间），不能生成面向程序的规则")
	}
	if p.Problem != "" {
		return errors.New("进程归属受限：" + p.Problem + "，已阻止程序级配置")
	}
	cur := trafficProcessByPID(p.PID)
	if cur.Problem != "" {
		return errors.New("当前进程实例无法核实：" + cur.Problem + "（进程可能已退出或 PID 被复用）")
	}
	if ok, why := trafficSameProcessInstance(p, cur); !ok {
		return errors.New("原进程实例已失效：" + why + "，请刷新后重选")
	}

	var targetFamily string
	fam := f.Family
	if fam == "" {
		fam = trafficFamilyOfIP(f.LocalAddr)
	}
	targetFamily = fam
	table := uint32(trafficTCPAll)
	if f.Protocol == TCP && f.RemotePort == 0 {
		table = trafficTCPListeners
	}
	// 已持有明确的进程身份，只复核该进程的套接字；接口另按 GUID 核对。
	obs, snapErr := readTrafficTablesForPID(ctx, table, false, nil, nil, p.PID)
	if pe := (*TrafficPartialError)(nil); errors.As(snapErr, &pe) {
		// 若本次目标协议+地址族所在表读取失败，不能确认端点仍然存在。
		for _, label := range pe.Missing {
			if strings.Contains(label, f.Protocol) && (targetFamily == "" || strings.Contains(label, targetFamily)) {
				return errors.New("目标套接字表当前读取失败，无法复核端点：" + pe.Error())
			}
		}
	} else if snapErr != nil {
		return errors.New("读取套接字表复核失败：" + snapErr.Error())
	}
	wantLocal := trafficTrimZone(f.LocalAddr)
	wantRemote := trafficTrimZone(f.RemoteAddr)
	udpObserved := f.Protocol == UDP && (wantRemote != "" || f.RemotePort != 0)
	if udpObserved && (f.At.IsZero() || time.Since(f.At) > 30*time.Second || f.At.After(time.Now())) {
		return errors.New("UDP 通信证据已过期，请按新的观测记录重新选择")
	}
	found := false
	for _, o := range obs {
		of := o.Flow
		if of.Protocol != f.Protocol || of.LocalPort != f.LocalPort {
			continue
		}
		if targetFamily != "" && of.Family != targetFamily {
			continue
		}
		if same, _ := trafficSameProcessInstance(p, of.Process); !same {
			continue
		}
		if wantLocal != "" && of.LocalAddr != f.LocalAddr {
			// UDP 系统表不含对端；只用同族、同实例的通配绑定核对本地端。
			addr, err := netip.ParseAddr(of.LocalAddr)
			if !udpObserved || err != nil || !addr.IsUnspecified() {
				continue
			}
		}
		if !udpObserved && (f.RemotePort != of.RemotePort || (wantRemote != "" && f.RemoteAddr != of.RemoteAddr)) {
			continue
		}
		if f.Protocol == TCP && (f.RemotePort == 0) != o.LocalOnly {
			continue
		}
		found = true
		break
	}
	if !found {
		return errors.New("对应套接字已结束或绑定已释放，请刷新后重选")
	}

	if f.InterfaceGUID != "" {
		ads, err := listTrafficAdaptersImpl(ctx)
		if err != nil {
			return errors.New("读取网卡列表复核接口失败：" + err.Error())
		}
		guid := trafficNormGUID(f.InterfaceGUID)
		var matched *Adapter
		for i := range ads {
			if trafficNormGUID(ads[i].GUID) == guid {
				matched = &ads[i]
				break
			}
		}
		if matched == nil || !matched.Up {
			return errors.New("绑定网卡 GUID 已不存在或网卡已断开，请重新选择网卡")
		}
		if a, err := netip.ParseAddr(wantLocal); err == nil && !a.IsUnspecified() && !a.IsLoopback() {
			owns := false
			for _, s := range matched.Addresses {
				if trafficTrimZone(s) == a.WithZone("").String() {
					owns = true
					break
				}
			}
			if !owns {
				return errors.New("绑定地址已不属于原网卡 GUID，接口或地址归属已变化")
			}
		}
	}
	return nil
}
