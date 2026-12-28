//go:build windows

package firewall

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	trafficAdvapi32Audit = windows.NewLazySystemDLL("advapi32.dll")
	procAuditQuery       = trafficAdvapi32Audit.NewProc("AuditQuerySystemPolicy")
	procAuditFree        = trafficAdvapi32Audit.NewProc("AuditFree")

	trafficWevtDLL   = windows.NewLazySystemDLL("wevtapi.dll")
	procEvtSubscribe = trafficWevtDLL.NewProc("EvtSubscribe")
	procEvtClose     = trafficWevtDLL.NewProc("EvtClose")
	procEvtRender    = trafficWevtDLL.NewProc("EvtRender")
	procEvtQuery     = trafficWevtDLL.NewProc("EvtQuery")

	trafficFwpDLL       = windows.NewLazySystemDLL("fwpuclnt.dll")
	procFwpmEngineOpen  = trafficFwpDLL.NewProc("FwpmEngineOpen0")
	procFwpmEngineClose = trafficFwpDLL.NewProc("FwpmEngineClose0")
	procFwpmFilterByID  = trafficFwpDLL.NewProc("FwpmFilterGetById0")
	procFwpmFreeMemory  = trafficFwpDLL.NewProc("FwpmFreeMemory0")
)

// TrafficAccessMonitor 是后台事件订阅/日志尾部读取器。事件只保存在进程内存中，
// 关闭时立即释放订阅句柄并取消后台循环；不写入磁盘，不触碰系统审计设置。
type TrafficAccessMonitor struct {
	mu         sync.Mutex
	cancel     context.CancelFunc
	doneCh     chan struct{}
	sub        uintptr
	engine     uintptr
	subID      uintptr
	ch         chan string
	errCh      chan uint32
	path       string
	fields     []string
	offset     int64
	events     []TrafficAccessEvent
	nextSeq    uint64
	cursorBase uint64
	received   uint64
	dropped    uint64
	overrun    uint64
	parseFail  uint64
	gaps       uint64
	lastEvent  time.Time
	lastOK     time.Time
	lastErr    string
	gapNotes   []string
	closed     bool
}

func (m *TrafficAccessMonitor) pushEvent(ev TrafficAccessEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	ev.Seq = m.nextSeq
	m.nextSeq++
	m.events = append(m.events, ev)
	const ringLimit = 8192
	if len(m.events) > ringLimit {
		drop := len(m.events) - ringLimit
		copy(m.events, m.events[drop:])
		m.events = m.events[:ringLimit]
	}
	m.received++
	if ev.Flow.At.After(m.lastEvent) {
		m.lastEvent = ev.Flow.At
	}
	m.lastOK = time.Now()
}

func (m *TrafficAccessMonitor) addGap(note string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gaps++
	m.gapNotes = append(m.gapNotes, note)
	if len(m.gapNotes) > 24 {
		m.gapNotes = append([]string(nil), m.gapNotes[len(m.gapNotes)-24:]...)
	}
}

func (m *TrafficAccessMonitor) setError(msg string) {
	m.mu.Lock()
	m.lastErr = msg
	m.mu.Unlock()
}

func (m *TrafficAccessMonitor) clearError() {
	m.mu.Lock()
	m.lastErr = ""
	m.lastOK = time.Now()
	m.mu.Unlock()
}

// ReadSince 返回序号大于 since（且不早于上次已交付位置）的事件副本和当前统计。
func (m *TrafficAccessMonitor) ReadSince(since uint64) ([]TrafficAccessEvent, TrafficAccessStats) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if since < m.cursorBase {
		since = m.cursorBase
	}
	if len(m.events) > 0 && m.events[0].Seq > since+1 {
		m.overrun += m.events[0].Seq - (since + 1)
	}
	var out []TrafficAccessEvent
	for _, ev := range m.events {
		if ev.Seq > since {
			out = append(out, ev)
		}
	}
	newCursor := since
	if len(out) > 0 {
		newCursor = out[len(out)-1].Seq
	} else if m.nextSeq > 0 {
		newCursor = m.nextSeq - 1
	}
	if newCursor > m.cursorBase {
		m.cursorBase = newCursor
	}
	// 事件仅待投递，不在监视器里另存第二份历史。
	clear(m.events)
	m.events = m.events[:0]
	notes := make([]string, len(m.gapNotes))
	copy(notes, m.gapNotes)
	st := TrafficAccessStats{
		Cursor: m.cursorBase, Received: m.received, Dropped: m.dropped,
		Overrun: m.overrun, ParseFailed: m.parseFail, Gaps: m.gaps,
		LastEventAt: m.lastEvent, LastReadOK: m.lastOK, LastError: m.lastErr,
		GapNotes: notes,
	}
	return out, st
}

// Close 幂等关闭：立即取消上下文并释放订阅句柄，再等待后台循环退出（有超时保护）。
func (m *TrafficAccessMonitor) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	sub := m.sub
	m.sub = 0
	if m.subID != 0 {
		trafficSubscriptions.Delete(m.subID)
		m.subID = 0
	}
	m.events = nil
	cancel := m.cancel
	done := m.doneCh
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if sub != 0 && procEvtClose.Find() == nil {
		procEvtClose.Call(sub) // EvtClose 会等待正在执行的非阻塞回调结束
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
	return nil
}

// ProbeTrafficAccessSources 只读检测现有安全审计与防火墙文本日志可用性。
// 绝不调用 AuditSet*、修改注册表写入项、改日志 ACL 或调整系统审核策略。
func ProbeTrafficAccessSources(ctx context.Context) []TrafficAccessSourceStatus {
	if err := ctx.Err(); err != nil {
		return nil
	}
	security := probeTrafficSecuritySource(ctx)
	text := probeTrafficTextSource(ctx)
	if ctx.Err() != nil {
		return nil
	}
	tcp := TrafficAccessSourceStatus{Kind: TrafficSourceSessions, Name: "TCP 连接观测", LastChecked: time.Now(),
		AuditDetail: "仅记录开启后新观测到的已建立连接。无法显示被阻止的尝试，可能遗漏短连接。"}
	if _, err := trafficCallDLLTable(procExtTCPTable, trafficAFInet, trafficTCPAll); err == nil {
		tcp.Readable = true
	} else {
		tcp.Problem = "当前账户无法读取本地 TCP 表：" + err.Error()
	}
	return []TrafficAccessSourceStatus{security, text, tcp}
}

func probeTrafficSecuritySource(ctx context.Context) TrafficAccessSourceStatus {
	now := time.Now()
	_ = ctx // 审计与通道探测本身无阻塞取消参数，在步骤间由调用方检查 ctx
	st := TrafficAccessSourceStatus{
		Kind: TrafficSourceSecurity, Name: "Windows 安全日志（5156 / 5157）", LastChecked: now,
		AllowReason: "允许事件（5156）不可用：未启用成功审核",
		DenyReason:  "阻止事件（5157）不可用：未启用失败审核",
	}
	// Audit_ObjectAccess_FirewallConnection = {0CCE9226-69AE-11D9-BED3-505054503030}
	subGUID := windows.GUID{
		Data1: 0x0cce9226, Data2: 0x69ae, Data3: 0x11d9,
		Data4: [8]byte{0xbe, 0xd3, 0x50, 0x50, 0x54, 0x50, 0x30, 0x30},
	}
	auditKnown := false
	if err := procAuditQuery.Find(); err == nil && procAuditFree.Find() == nil {
		var outPtr unsafe.Pointer
		r1, _, e1 := procAuditQuery.Call(uintptr(unsafe.Pointer(&subGUID)), 1, uintptr(unsafe.Pointer(&outPtr)))
		if r1 != 0 && outPtr != nil {
			auditKnown = true
			flags := *(*uint32)(unsafe.Add(outPtr, 16))
			procAuditFree.Call(uintptr(outPtr))
			st.AllowAvailable = flags&0x1 != 0
			st.DenyAvailable = flags&0x2 != 0
			if st.AllowAvailable {
				st.AllowReason = ""
			}
			if st.DenyAvailable {
				st.DenyReason = ""
			}
			st.AuditDetail = fmt.Sprintf("现有筛选平台连接审核：成功=%v，失败=%v（只读查询）", st.AllowAvailable, st.DenyAvailable)
		} else {
			errText := "权限不足或查询失败"
			if e1 != nil && e1 != syscall.Errno(0) {
				errText = e1.Error()
			}
			st.AuditDetail = "无法读取系统审核策略：" + errText + "（未做任何修改）"
		}
	} else {
		st.AuditDetail = "系统缺少 AuditQuerySystemPolicy 接口"
	}

	// 检查 Security 通道可读性（权限/通道存在性在 EvtQuery 打开时判定）。
	chanPtr, _ := windows.UTF16FromString("Security")
	qPtr, _ := windows.UTF16FromString("*[System[(EventID=5156 or EventID=5157)]]")
	st.Readable = false
	if procEvtQuery.Find() == nil && procEvtClose.Find() == nil {
		h, _, e1 := procEvtQuery.Call(0, uintptr(unsafe.Pointer(&chanPtr[0])), uintptr(unsafe.Pointer(&qPtr[0])), 0x1001)
		if h != 0 {
			procEvtClose.Call(h)
			st.Readable = true
		} else if e1 != nil {
			pe, ok := e1.(syscall.Errno)
			switch {
			case ok && pe == windows.ERROR_ACCESS_DENIED:
				st.Problem = "权限不足：当前账户不能读取 Security 日志（需管理员或 Event Log Readers 成员资格）"
			case ok && pe == windows.ERROR_EVT_CHANNEL_NOT_FOUND:
				st.Problem = "日志不可读：Security 事件日志通道不存在或未启用（代码 15007）"
			default:
				st.Problem = "Security 日志不可读：" + e1.Error()
			}
		} else {
			st.Problem = "Security 日志打开失败"
		}
	} else {
		st.Problem = "wevtapi.dll 事件接口不可用"
	}

	if st.Readable && !auditKnown {
		st.Problem = st.AuditDetail
		st.AllowReason, st.DenyReason = "审计配置未能读取", "审计配置未能读取"
	} else if st.Readable && !st.AllowAvailable && !st.DenyAvailable {
		st.Problem = "未配置筛选平台连接审核，请在高级审核策略中查看成功和失败类别。"
	}
	if !st.Readable {
		st.AllowAvailable = false
		st.DenyAvailable = false
		st.AllowReason, st.DenyReason = "安全日志不可读", "安全日志不可读"
	}
	return st
}

func trafficExpandEnv(s string) string {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "%") {
		return s
	}
	if s16, err := windows.UTF16FromString(s); err == nil {
		buf := make([]uint16, 2048)
		if n, err := windows.ExpandEnvironmentStrings(&s16[0], &buf[0], uint32(len(buf))); err == nil && n > 0 && int(n) <= len(buf) {
			return windows.UTF16ToString(buf[:n])
		}
	}
	root := osSystemRoot()
	upper := strings.ToUpper(s)
	upper = strings.ReplaceAll(upper, `%SYSTEMROOT%`, strings.ToUpper(root))
	upper = strings.ReplaceAll(upper, `%WINDIR%`, strings.ToUpper(root))
	return upper
}

type trafficLogCfgAgg struct {
	path   string
	allow  bool
	deny   bool
	usedBy []string
}

func probeTrafficTextSource(ctx context.Context) TrafficAccessSourceStatus {
	now := time.Now()
	st := TrafficAccessSourceStatus{
		Kind: TrafficSourceTextLog, Name: "Windows 防火墙文本日志", LastChecked: now,
		AllowReason: "未启用允许连接记录，且 NetShift 不会修改记录设置",
		DenyReason:  "未启用丢弃数据包记录，且 NetShift 不会修改记录设置",
	}
	// 优先读取活动配置文件，域策略可能覆盖本地注册表中的默认值。
	byPath, profileErr := trafficEffectiveLogConfig(ctx)
	if profileErr != nil || len(byPath) == 0 {
		byPath = trafficLocalLogConfig(ctx)
	}
	var cfgs []*trafficLogCfgAgg
	for _, agg := range byPath {
		cfgs = append(cfgs, agg)
	}
	sort.Slice(cfgs, func(i, j int) bool {
		ai, aj := cfgs[i].allow || cfgs[i].deny, cfgs[j].allow || cfgs[j].deny
		if ai != aj {
			return ai
		}
		return cfgs[i].path < cfgs[j].path
	})
	if len(cfgs) == 0 {
		st.Problem = "未能读取防火墙日志配置，请检查系统服务和读取权限。"
		return st
	}
	if !cfgs[0].allow && !cfgs[0].deny {
		st.Problem = "未启用防火墙文件记录。可在高级安全 Windows 防火墙的配置文件属性中查看日志设置。"
		st.AuditDetail = "允许和丢弃记录均关闭"
		return st
	}
	for _, chosen := range cfgs {
		if !chosen.allow && !chosen.deny {
			continue
		}
		if ctx.Err() != nil {
			st.Problem = "检测已取消"
			break
		}
		st.Path = chosen.path
		if !trafficLocalLogPath(chosen.path) {
			st.Problem = "配置的日志路径不是本地文件"
			continue
		}
		f, err := os.Open(chosen.path)
		if err != nil {
			switch {
			case os.IsPermission(err):
				st.Problem = "权限不足，当前账户无法读取防火墙日志。"
			case os.IsNotExist(err):
				st.Problem = "系统记录已启用，日志文件尚未生成。产生新事件后可重新检测。"
			default:
				st.Problem = "防火墙日志打开失败，请检查文件路径和读取权限。"
			}
			continue
		}
		_ = f.Close()
		st.Readable, st.Problem = true, ""
		st.AllowAvailable, st.DenyAvailable = chosen.allow, chosen.deny
		if chosen.allow {
			st.AllowReason = ""
		}
		if chosen.deny {
			st.DenyReason = ""
		}
		st.AuditDetail = "适用配置文件：" + strings.Join(chosen.usedBy, "、")
		if len(byPath) > 1 {
			st.AuditDetail += "。多个日志路径中已选取一个可读来源。"
		}
		return st
	}
	return st
}

func trafficLocalLogPath(path string) bool {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 {
		return false
	}
	root, err := windows.UTF16PtrFromString(filepath.VolumeName(path) + "\\")
	if err != nil {
		return false
	}
	switch windows.GetDriveType(root) {
	case windows.DRIVE_FIXED, windows.DRIVE_RAMDISK, windows.DRIVE_REMOVABLE:
		return true
	}
	return false
}

func trafficMergeLogConfig(byPath map[string]*trafficLogCfgAgg, name, path string, allow, deny bool) {
	if strings.TrimSpace(path) == "" {
		path = filepath.Join(osSystemRoot(), "System32", "LogFiles", "Firewall", "pfirewall.log")
	}
	path = filepath.Clean(trafficExpandEnv(path))
	key := strings.ToLower(path)
	cfg := byPath[key]
	if cfg == nil {
		cfg = &trafficLogCfgAgg{path: path}
		byPath[key] = cfg
	}
	cfg.allow = cfg.allow || allow
	cfg.deny = cfg.deny || deny
	if allow || deny {
		cfg.usedBy = append(cfg.usedBy, name)
	}
}

func trafficEffectiveLogConfig(ctx context.Context) (map[string]*trafficLogCfgAgg, error) {
	byPath := map[string]*trafficLogCfgAgg{}
	err := rulesCOMTask(ctx, func() error {
		s, err := rulesOpenWmiSession()
		if err != nil {
			return err
		}
		defer s.close()
		wctx, err := rulesNewWmiContext(rulesStoreActive)
		if err != nil {
			return err
		}
		defer rulesComRelease(wctx)
		return s.enumEach(ctx, "MSFT_NetFirewallProfile", wctx, func(obj unsafe.Pointer) error {
			name, _, err := rulesObjStr(obj, "Name")
			if err != nil {
				return err
			}
			path, _, err := rulesObjStr(obj, "LogFileName")
			if err != nil {
				return err
			}
			allow, okA, err := rulesObjUint(obj, "LogAllowed")
			if err != nil {
				return err
			}
			deny, okD, err := rulesObjUint(obj, "LogBlocked")
			if err != nil {
				return err
			}
			if okA || okD {
				trafficMergeLogConfig(byPath, name, path, allow == 1, deny == 1)
			}
			return nil
		})
	}, false)
	if err != nil {
		return nil, err
	}
	return byPath, nil
}

func trafficLocalLogConfig(ctx context.Context) map[string]*trafficLogCfgAgg {
	const base = `SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy\`
	byPath := map[string]*trafficLogCfgAgg{}
	for _, profile := range []string{"DomainProfile", "StandardProfile", "PublicProfile"} {
		if ctx.Err() != nil {
			break
		}
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, base+profile+`\Logging`, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		path, _, err := k.GetStringValue("LogFilePath")
		if err != nil {
			path, _, _ = k.GetStringValue("FileName")
		}
		allow, _, err := k.GetIntegerValue("LogSuccessfulConnections")
		if err != nil {
			allow, _, _ = k.GetIntegerValue("LogAllowedConnections")
		}
		deny, _, _ := k.GetIntegerValue("LogDroppedPackets")
		k.Close()
		trafficMergeLogConfig(byPath, profile, path, allow == 1, deny == 1)
	}
	return byPath
}

// StartTrafficAccessMonitor 启动指定来源的后台采集。成功返回后订阅/文件句柄已打开；
// 失败返回具体原因，调用方应保持关闭状态。ctx 取消或 Close 都会释放资源。
func StartTrafficAccessMonitor(ctx context.Context, kind, path string, allowOK, denyOK bool) (*TrafficAccessMonitor, error) {
	switch kind {
	case TrafficSourceSecurity:
		return startTrafficSecurityMonitor(ctx, allowOK, denyOK)
	case TrafficSourceTextLog:
		if !trafficLocalLogPath(path) {
			return nil, errors.New("仅支持本地防火墙日志文件")
		}
		return startTrafficTextMonitor(ctx, path)
	case TrafficSourceSessions:
		return startTrafficSessionMonitor(ctx)
	}
	return nil, errors.New("未知的访问日志来源类型")
}

func trafficRenderEventXML(event uintptr) (string, error) {
	var used, propCount uint32
	procEvtRender.Call(0, event, 1, 0, 0, uintptr(unsafe.Pointer(&used)), uintptr(unsafe.Pointer(&propCount)))
	if used == 0 || used > 1<<20 {
		return "", errors.New("事件 XML 长度无效或超过 1 MiB")
	}
	buf := make([]uint16, int(used)/2+4)
	r1, _, _ := procEvtRender.Call(0, event, 1, uintptr(len(buf)*2), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&used)), uintptr(unsafe.Pointer(&propCount)))
	if r1 == 0 {
		return "", errors.New("渲染事件 XML 失败")
	}
	return windows.UTF16ToString(buf), nil
}

func trafficFormatGUID(g *windows.GUID) string {
	if g == nil {
		return ""
	}
	d := g.Data4
	return fmt.Sprintf("%08x-%04x-%04x-%02x%02x-%02x%02x%02x%02x%02x%02x",
		g.Data1, g.Data2, g.Data3, d[0], d[1], d[2], d[3], d[4], d[5], d[6], d[7])
}

func (m *TrafficAccessMonitor) resolveWPFFilter(filterRTID string) (filterKey, filterName string) {
	id, err := strconv.ParseUint(strings.TrimSpace(filterRTID), 10, 64)
	if err != nil || id == 0 || m.engine == 0 {
		return "", ""
	}
	var filterPtr unsafe.Pointer
	r1, _, _ := procFwpmFilterByID.Call(m.engine, uintptr(id), uintptr(unsafe.Pointer(&filterPtr)))
	if r1 != 0 || filterPtr == nil {
		return "", ""
	}
	defer func() {
		p := filterPtr
		if p != nil && procFwpmFreeMemory.Find() == nil {
			procFwpmFreeMemory.Call(uintptr(unsafe.Pointer(&p)))
		}
	}()
	// FWPM_FILTER0 在 x64 下：offset 0 为 filterKey GUID(16B)，offset 16 为 displayData.name 指针。
	g := (*windows.GUID)(filterPtr)
	namePtr := *(**uint16)(unsafe.Add(filterPtr, 16))
	if namePtr != nil {
		filterName = windows.UTF16PtrToString(namePtr)
	}
	return trafficFormatGUID(g), filterName
}

// NewCallback 创建的入口随进程存活，只注册一次。Native Context 使用整数，
// 不向 Windows 传递由 Go 管理的指针，也不让回调永久持有已关闭会话。
var (
	trafficSubscriptions        sync.Map
	trafficSubscriptionID       atomic.Uintptr
	trafficSubscriptionCallback = sync.OnceValue(func() uintptr {
		return syscall.NewCallback(trafficOnSecurityEvent)
	})
)

func trafficOnSecurityEvent(action, userCtx, event uintptr) uintptr {
	value, ok := trafficSubscriptions.Load(userCtx)
	if !ok {
		return 0
	}
	m := value.(*TrafficAccessMonitor)
	if action == 0 {
		select {
		case m.errCh <- uint32(event):
		default:
		}
		return 0
	}
	if action != 1 || event == 0 {
		return 0
	}
	// 回调中的事件句柄由事件服务在回调返回时释放，订阅方只关闭订阅句柄。
	xmlText, err := trafficRenderEventXML(event)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return 0
	}
	if err != nil {
		m.parseFail++
		return 0
	}
	select {
	case m.ch <- xmlText:
	default:
		m.dropped++
	}
	return 0
}

func startTrafficSecurityMonitor(parent context.Context, allowOK, denyOK bool) (*TrafficAccessMonitor, error) {
	if !allowOK && !denyOK {
		return nil, errors.New("当前审计策略未启用筛选平台连接的成功或失败审核，无可用事件类别")
	}
	if err := procEvtSubscribe.Find(); err != nil {
		return nil, errors.New("wevtapi EvtSubscribe 不可用：" + err.Error())
	}
	if err := procEvtRender.Find(); err != nil {
		return nil, errors.New("wevtapi EvtRender 不可用：" + err.Error())
	}
	var query string
	switch {
	case allowOK && denyOK:
		query = "*[System[(EventID=5156 or EventID=5157)]]"
	case allowOK:
		query = "*[System[(EventID=5156)]]"
	default:
		query = "*[System[(EventID=5157)]]"
	}
	chan16, _ := windows.UTF16FromString("Security")
	query16, err := windows.UTF16FromString(query)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	m := &TrafficAccessMonitor{
		cancel: cancel, doneCh: make(chan struct{}),
		ch: make(chan string, 8192), errCh: make(chan uint32, 32),
		nextSeq: 1, lastOK: time.Now(),
	}
	m.subID = trafficSubscriptionID.Add(1)
	trafficSubscriptions.Store(m.subID, m)

	hSub, _, e1 := procEvtSubscribe.Call(
		0, 0,
		uintptr(unsafe.Pointer(&chan16[0])), uintptr(unsafe.Pointer(&query16[0])),
		0, m.subID, trafficSubscriptionCallback(),
		0x1001, // EvtSubscribeToFutureEvents | EvtSubscribeTolerateQueryErrors
	)
	runtime.KeepAlive(chan16)
	runtime.KeepAlive(query16)
	if hSub == 0 {
		trafficSubscriptions.Delete(m.subID)
		cancel()
		msg := "订阅 Security 日志失败"
		if e1 != nil && e1 != syscall.Errno(0) {
			if pe, ok := e1.(syscall.Errno); ok && pe == windows.ERROR_ACCESS_DENIED {
				msg = "权限不足：订阅 Security 日志被拒绝（需管理员或 Event Log Readers 权限）"
			} else {
				msg += "：" + e1.Error()
			}
		}
		return nil, errors.New(msg)
	}
	m.sub = hSub

	// 打开 WFP 引擎只读句柄用于按 FilterRTID 查筛选器标识（失败不阻断事件读取）。
	if procFwpmEngineOpen.Find() == nil && procFwpmFilterByID.Find() == nil && procFwpmEngineClose.Find() == nil && procFwpmFreeMemory.Find() == nil {
		var eng uintptr
		r1, _, _ := procFwpmEngineOpen.Call(0, 10, 0, 0, uintptr(unsafe.Pointer(&eng))) // RPC_C_AUTHN_WINNT = 10
		if r1 == 0 {
			m.engine = eng
		}
	}

	go m.securityLoop(ctx)
	context.AfterFunc(ctx, func() { _ = m.Close() })
	return m, nil
}

func (m *TrafficAccessMonitor) securityLoop(ctx context.Context) {
	defer close(m.doneCh)
	defer func() {
		m.mu.Lock()
		eng := m.engine
		m.engine = 0
		m.mu.Unlock()
		if eng != 0 && procFwpmEngineClose.Find() == nil {
			procFwpmEngineClose.Call(eng)
		}
	}()

	drives := trafficReadDosDevices()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	filterCache := make(map[string][2]string)
	wasInterrupted := false

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		var xmls []string
		for len(xmls) < 512 {
			select {
			case s := <-m.ch:
				xmls = append(xmls, s)
			default:
				goto drained
			}
		}
	drained:
		var interrupt []uint32
		for {
			select {
			case code := <-m.errCh:
				interrupt = append(interrupt, code)
			default:
				goto errsDrained
			}
		}
	errsDrained:
		if len(interrupt) > 0 {
			seenCode := interrupt[0]
			m.addGap(fmt.Sprintf("%s 订阅通知中断（错误码 %d），可能存在观测缺口", time.Now().Format("15:04:05"), seenCode))
			m.setError(fmt.Sprintf("安全日志订阅中断（错误码 %d）；已保留现有记录和最后成功时间", seenCode))
			wasInterrupted = true
		}
		if len(xmls) == 0 {
			continue
		}
		procCache := make(map[uint32]Process)
		var batch []TrafficAccessEvent
		failCount := 0
		for _, xmlText := range xmls {
			if ctx.Err() != nil {
				return
			}
			ev, err := ParseTrafficSecurityXML(xmlText)
			if err != nil {
				failCount++
				continue
			}
			if ev.Flow.Process.PID != 0 {
				pid := ev.Flow.Process.PID
				live, ok := procCache[pid]
				if !ok {
					live = trafficProcessByPID(pid)
					procCache[pid] = live
				}
				evPath := trafficConvertNTPath(ev.Flow.Process.Path, drives)
				if evPath != "" {
					ev.Flow.Process.Path = evPath
					parts := strings.Split(strings.ReplaceAll(evPath, "/", `\`), `\`)
					ev.Flow.Process.Name = parts[len(parts)-1]
				}
				if live.Identified() && !ev.Flow.At.Before(live.Started) && strings.EqualFold(evPath, live.Path) {
					// 当前实例与事件路径一致时补上启动时间等核实信息。
					ev.Flow.Process.Started = live.Started
					ev.Flow.Process.App = live.App
					ev.Flow.Process.Services = live.Services
					ev.Flow.Process.Problem = live.Problem
					ev.Flow.Evidence += "    路径与当前进程实例核对一致"
				} else {
					ev.Flow.Process.Problem = live.Problem
					ev.Flow.Evidence += "    路径取自事件当时 Application 字段"
					if live.Problem != "" {
						ev.FieldNote = strings.TrimSpace(ev.FieldNote + "；" + live.Problem + "（路径按事件当时字段保留）")
					}
				}
			}
			if ev.FilterRTID != "" && m.engine != 0 {
				if cached, ok := filterCache[ev.FilterRTID]; ok {
					ev.FilterKey, ev.FilterName = cached[0], cached[1]
				} else {
					fk, fn := m.resolveWPFFilter(ev.FilterRTID)
					if len(filterCache) > 8192 {
						filterCache = make(map[string][2]string)
					}
					filterCache[ev.FilterRTID] = [2]string{fk, fn}
					ev.FilterKey, ev.FilterName = fk, fn
				}
			}
			batch = append(batch, ev)
		}
		if failCount > 0 {
			m.mu.Lock()
			m.parseFail += uint64(failCount)
			m.mu.Unlock()
		}
		if len(batch) > 0 {
			if wasInterrupted {
				m.addGap(fmt.Sprintf("%s 安全日志恢复收到事件，中断至恢复之间为观测缺口", time.Now().Format("15:04:05")))
				wasInterrupted = false
			}
			m.clearError()
			for _, ev := range batch {
				m.pushEvent(ev)
			}
		}
	}
}

func startTrafficTextMonitor(parent context.Context, path string) (*TrafficAccessMonitor, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("防火墙文本日志路径为空")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("打开防火墙文本日志失败：%w", err)
	}
	fields, err := trafficReadLogHeaderFields(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("读取日志大小失败：%w", err)
	}
	ctx, cancel := context.WithCancel(parent)
	m := &TrafficAccessMonitor{
		cancel: cancel, doneCh: make(chan struct{}), path: path,
		nextSeq: 1, lastOK: time.Now(), lastErr: "",
	}
	m.fields = fields
	m.offset = fi.Size() // 仅采集开启之后新追加的事件
	m.ch = make(chan string, 1)
	m.errCh = make(chan uint32, 1)
	go m.textLoop(ctx, f)
	return m, nil
}

func trafficReadLogHeaderFields(f *os.File) ([]string, error) {
	buf := make([]byte, 32*1024)
	n, err := f.ReadAt(buf, 0)
	if err != nil && err != io.EOF {
		return nil, fmt.Errorf("读取日志头失败：%w", err)
	}
	var fields []string
	for _, raw := range strings.Split(string(buf[:n]), "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if strings.HasPrefix(line, "#Fields:") {
			fields = strings.Fields(strings.TrimSpace(strings.TrimPrefix(line, "#Fields:")))
		}
	}
	if len(fields) == 0 {
		// 新文件可能只有首行部分写入，给一次宽松读取；仍必须有表头才允许开启。
		return nil, errors.New("日志头中尚未找到 #Fields 字段说明，无法按格式解析")
	}
	joined := strings.ToLower(strings.Join(fields, " "))
	for _, req := range []string{"date", "time", "src-ip", "dst-ip"} {
		if !strings.Contains(joined, req) {
			return nil, fmt.Errorf("日志头 #Fields 缺少必要字段 %s，拒绝按猜测解析", req)
		}
	}
	return fields, nil
}

func (m *TrafficAccessMonitor) textLoop(ctx context.Context, f *os.File) {
	defer close(m.doneCh)
	defer func() { _ = f.Close() }()
	m.mu.Lock()
	offset := m.offset
	fields := m.fields
	m.mu.Unlock()

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	inOutage := false
	var rem []byte

	reopen := func() (*os.File, error) {
		nf, err := os.Open(m.path)
		if err != nil {
			return nil, err
		}
		fs, err := trafficReadLogHeaderFields(nf)
		if err != nil {
			nf.Close()
			return nil, err
		}
		fields = fs
		offset = 0
		rem = nil
		return nf, nil
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		fst, err1 := f.Stat()
		pst, err2 := os.Stat(m.path)
		if err1 != nil || err2 != nil || !os.SameFile(fst, pst) {
			// 轮换或路径文件被替换：标记断点并尝试从新文件头开始读取。
			nf, rerr := reopen()
			if rerr != nil {
				if !inOutage {
					m.addGap(fmt.Sprintf("%s 文本日志不可用：%s", time.Now().Format("15:04:05"), rerr.Error()))
					inOutage = true
				}
				m.setError("防火墙文本日志暂时不可读（可能正在轮换）：" + rerr.Error())
				continue
			}
			f.Close()
			f = nf
			if !inOutage {
				m.addGap(fmt.Sprintf("%s 文本日志发生轮换，旧句柄偏移作废，已标记记录断点", time.Now().Format("15:04:05")))
			}
			inOutage = false
			m.clearError()
		}
		fi, err := f.Stat()
		if err != nil {
			continue
		}
		if fi.Size() < offset {
			m.addGap(fmt.Sprintf("%s 文本日志被截断（大小回退），存在记录断点", time.Now().Format("15:04:05")))
			if nf, rerr := reopen(); rerr == nil {
				f.Close()
				f = nf
			} else {
				m.setError("文本日志截断后表头不可用：" + rerr.Error())
				inOutage = true
				continue
			}
		}
		readSize := fi.Size() - offset
		if readSize <= 0 {
			if inOutage {
				inOutage = false
				m.addGap(fmt.Sprintf("%s 文本日志恢复读取，已标记此前观测缺口", time.Now().Format("15:04:05")))
				m.clearError()
			}
			continue
		}
		if readSize > 4*1024*1024 {
			readSize = 4 * 1024 * 1024
		}
		buf := make([]byte, int(readSize))
		n, rerr := f.ReadAt(buf, offset)
		if rerr != nil && rerr != io.EOF {
			if !inOutage {
				m.addGap(fmt.Sprintf("%s 文本日志读取失败：%s", time.Now().Format("15:04:05"), rerr.Error()))
				inOutage = true
			}
			m.setError("读取防火墙文本日志失败：" + rerr.Error())
			continue
		}
		offset += int64(n)
		data := append(rem, buf[:n]...)
		lastNL := bytes.LastIndexByte(data, '\n')
		if lastNL < 0 {
			if len(data) > 65536 {
				rem = nil
				m.mu.Lock()
				m.parseFail++
				m.mu.Unlock()
			} else {
				rem = append([]byte(nil), data...)
			}
			continue
		}
		rem = append([]byte(nil), data[lastNL+1:]...)
		if inOutage {
			inOutage = false
			m.addGap(fmt.Sprintf("%s 文本日志恢复读取", time.Now().Format("15:04:05")))
			m.clearError()
		}
		var batch []TrafficAccessEvent
		failures := 0
		lines := strings.Split(string(data[:lastNL+1]), "\n")
		for _, raw := range lines {
			line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "#") {
				if strings.HasPrefix(line, "#Fields:") {
					nf := strings.Fields(strings.TrimSpace(strings.TrimPrefix(line, "#Fields:")))
					if len(nf) > 0 {
						fields = nf
					}
				}
				continue
			}
			if len(fields) == 0 {
				failures++
				continue
			}
			ev, ok := ParseTrafficFirewallLine(line, fields)
			if !ok {
				failures++
				continue
			}
			batch = append(batch, ev)
		}
		if failures > 0 {
			m.mu.Lock()
			m.parseFail += uint64(failures)
			m.mu.Unlock()
		}
		for _, ev := range batch {
			m.pushEvent(ev)
		}
		if failures == 0 {
			m.clearError()
		} else {
			m.setError(fmt.Sprintf("部分日志行解析失败（本轮 %d 行，累计失败已单独计数）", failures))
		}
	}
}
