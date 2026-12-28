//go:build windows && amd64

package firewall

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows 本机只读动态存储。字段及枚举见 [MS-FASP] 2.2 FW_RULE、
// FW_PORTS、FW_ADDRESSES。FirewallAPI 的本机导出不是稳定的 SDK 接口，
// 仅在支持 2.32 的 x64 系统使用，无法解释时整批回到原有目录和 WMI。
var (
	listenerDLL   = windows.NewLazySystemDLL("FirewallAPI.dll")
	listenerOpen  = listenerDLL.NewProc("FWOpenPolicyStore")
	listenerClose = listenerDLL.NewProc("FWClosePolicyStore")
	listenerEnum  = listenerDLL.NewProc("FWEnumFirewallRules")
	listenerFree  = listenerDLL.NewProc("FWFreeFirewallRulesByHandle")
)

const (
	listenerSchema              = 0x0220
	listenerDynamicStore        = 5
	listenerReadOnly            = 1
	listenerAllStatus           = 0xffff0000
	listenerAllProfiles         = 0x7fffffff
	listenerResolveNamesAndApps = 0x01 | 0x04
)

// 这些指针只在枚举结果释放前有效，索引只保留复制出的 Go 值。
type listenerArray[T any] struct {
	Count uint32
	Data  *T
}

func (a listenerArray[T]) values() ([]T, error) {
	if a.Count > 10000 || (a.Count != 0 && a.Data == nil) {
		return nil, fmt.Errorf("防火墙条件列表无效，数量 %d", a.Count)
	}
	return unsafe.Slice(a.Data, a.Count), nil
}

type listenerPorts struct {
	Keywords uint16
	Ranges   listenerArray[PortRange]
}

type listenerSubnet4 struct{ IP, Mask uint32 }
type listenerSubnet6 struct {
	IP   [16]byte
	Bits uint32
}
type listenerAddresses struct {
	Keywords4, Keywords6 uint32
	Subnets4             listenerArray[listenerSubnet4]
	Ranges4              listenerArray[[2]uint32]
	Subnets6             listenerArray[listenerSubnet6]
	Ranges6              listenerArray[[2][16]byte]
}

type listenerNativeRule struct {
	Next                  *listenerNativeRule
	Schema                uint16
	ID, Name, Description *uint16
	Profiles, Direction   uint32
	Protocol              uint16
	// 协议联合体。仅 TCP 和 UDP 分支可按两份 FW_PORTS 读取。
	LocalPorts, RemotePorts            listenerPorts
	Local, Remote                      listenerAddresses
	Interfaces                         listenerArray[windows.GUID]
	InterfaceTypes                     uint32
	Application, Service               *uint16
	Action                             uint32
	Flags                              uint16
	RemoteMachines, RemoteUsers, Group *uint16
	Platforms                          listenerArray[[4]byte]
	Status, Origin                     uint32
	GPO                                *uint16
	Reserved                           uint32
	Metadata                           unsafe.Pointer
	LocalUsers, Package, Owner         *uint16
	TrustTuple                         uint32
	NetworkNames                       listenerArray[*uint16]
	SecurityRealm                      *uint16
	Flags2                             uint16
	RemoteServers                      listenerArray[*uint16]
	BinaryName                         *uint16
	Compartment                        uint32
	Provider                           windows.GUID
	DynamicIDs                         listenerArray[windows.GUID]
}

func nativeListenerRules(ctx context.Context) (rules []Rule, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, proc := range []*windows.LazyProc{listenerOpen, listenerClose, listenerEnum, listenerFree} {
		if err := proc.Find(); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var store uintptr
	code, _, _ := listenerOpen.Call(listenerSchema, 0, listenerDynamicStore, listenerReadOnly, 0, uintptr(unsafe.Pointer(&store)))
	if code != 0 || store == 0 {
		return nil, fmt.Errorf("打开活动策略失败：%d", code)
	}
	defer listenerClose.Call(store)
	var count uint32
	var first *listenerNativeRule
	code, _, _ = listenerEnum.Call(store, listenerAllStatus, listenerAllProfiles, listenerResolveNamesAndApps, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&first)))
	if code != 0 {
		return nil, fmt.Errorf("枚举活动规则失败：%d", code)
	}
	if first != nil {
		// 规则布局由打开存储时的版本决定，须在关闭同一句柄前按该版本释放。
		defer listenerFree.Call(store, uintptr(unsafe.Pointer(first)))
	}
	if count == 0 || count > 65536 || first == nil {
		return nil, fmt.Errorf("活动规则数量异常：%d", count)
	}
	// 在当前 goroutine 内隔离非兼容的原生布局，禁止发布部分枚举。
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	defer func() {
		if v := recover(); v != nil {
			if _, ok := v.(interface {
				runtime.Error
				Addr() uintptr
			}); !ok {
				panic(v)
			}
			rules, err = nil, fmt.Errorf("活动规则的原生结构不可读")
		}
	}()
	seen := make(map[string]bool, count)
	rules = make([]Rule, 0, count/2)
	for r := first; r != nil; r = r.Next {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(seen) >= int(count) || r.Schema < 0x200 || r.Schema > listenerSchema || r.ID == nil || r.Direction < 1 || r.Direction > 2 || r.Protocol > 256 {
			return nil, fmt.Errorf("活动规则结构异常")
		}
		id := windows.UTF16PtrToString(r.ID)
		if id == "" || seen[id] {
			return nil, fmt.Errorf("活动规则标识无效或重复")
		}
		seen[id] = true
		if r.Direction != 1 || (r.Protocol != 6 && r.Protocol != 17 && r.Protocol != 256) {
			continue
		}
		rule, e := r.listenerRule(id)
		if e != nil {
			return nil, e
		}
		rules = append(rules, rule)
	}
	if len(seen) != int(count) {
		return nil, fmt.Errorf("活动规则枚举不完整")
	}
	return rules, nil
}

func listenerKeywords(mask uint32, names []string) ([]string, error) {
	if mask>>len(names) != 0 {
		return nil, fmt.Errorf("存在未知的防火墙关键字")
	}
	var parts []string
	for i, name := range names {
		if mask&(1<<i) != 0 {
			parts = append(parts, name)
		}
	}
	return parts, nil
}

func (p listenerPorts) text() (string, error) {
	parts, err := listenerKeywords(uint32(p.Keywords), []string{"RPC", "RPCEPMap", "Teredo", "IPHTTPSIn", "IPHTTPSOut", "DHCP", "PlayToDiscovery", "mDNS", "Cortana", "ProximalTcpCdp"})
	if err != nil {
		return "", err
	}
	spans, err := p.Ranges.values()
	if err != nil {
		return "", err
	}
	for _, span := range spans {
		if span.First == 0 || span.Last < span.First {
			return "", fmt.Errorf("原生端口段无效")
		}
		text := strconv.Itoa(int(span.First))
		if span.First != span.Last {
			text += "-" + strconv.Itoa(int(span.Last))
		}
		parts = append(parts, text)
	}
	ports, _, _ := rulesPortsFromCIM(parts)
	return ports, nil
}

func listenerIP4(n uint32) netip.Addr {
	var ip [4]byte
	binary.BigEndian.PutUint32(ip[:], n)
	return netip.AddrFrom4(ip)
}

func (a listenerAddresses) text() (string, error) {
	parts, err := listenerKeywords(a.Keywords4|a.Keywords6, []string{"LocalSubnet", "DNS", "DHCP", "WINS", "DefaultGateway", "Intranet", "Internet", "PlayToDevice", "RemoteIntranet", "CaptivePortal", "LocalAddresses"})
	if err != nil {
		return "", err
	}
	sub4, err := a.Subnets4.values()
	if err != nil {
		return "", err
	}
	sub6, err := a.Subnets6.values()
	if err != nil {
		return "", err
	}
	ranges4, err := a.Ranges4.values()
	if err != nil {
		return "", err
	}
	ranges6, err := a.Ranges6.values()
	if err != nil {
		return "", err
	}
	for _, s := range sub4 {
		mask := listenerIP4(s.Mask).As4()
		bits, width := net.IPMask(mask[:]).Size()
		if width != 32 {
			return "", fmt.Errorf("IPv4 子网掩码无效")
		}
		if bits == 32 {
			parts = append(parts, listenerIP4(s.IP).String())
		} else {
			parts = append(parts, netip.PrefixFrom(listenerIP4(s.IP), bits).Masked().String())
		}
	}
	for _, s := range sub6 {
		if s.Bits > 128 {
			return "", fmt.Errorf("IPv6 前缀长度无效")
		}
		if s.Bits == 128 {
			parts = append(parts, netip.AddrFrom16(s.IP).String())
		} else {
			parts = append(parts, netip.PrefixFrom(netip.AddrFrom16(s.IP), int(s.Bits)).Masked().String())
		}
	}
	for _, r := range ranges4 {
		if r[0] > r[1] {
			return "", fmt.Errorf("IPv4 地址范围无效")
		}
		if r[0] == r[1] {
			parts = append(parts, listenerIP4(r[0]).String())
		} else {
			parts = append(parts, listenerIP4(r[0]).String()+"-"+listenerIP4(r[1]).String())
		}
	}
	for _, r := range ranges6 {
		start, end := netip.AddrFrom16(r[0]), netip.AddrFrom16(r[1])
		if start.Compare(end) > 0 {
			return "", fmt.Errorf("IPv6 地址范围无效")
		}
		if start == end {
			parts = append(parts, start.String())
		} else {
			parts = append(parts, start.String()+"-"+end.String())
		}
	}
	addresses, _, _ := rulesAddressesFromCIM(parts)
	return addresses, nil
}

func (n *listenerNativeRule) listenerRule(id string) (Rule, error) {
	if n.Status != 0x10000 || n.Action < 2 || n.Action > 3 || n.Origin < 1 || n.Origin > 6 ||
		n.NetworkNames.Count != 0 || n.RemoteServers.Count != 0 || n.SecurityRealm != nil || n.BinaryName != nil ||
		n.Compartment != 0 || n.DynamicIDs.Count != 0 || n.Flags2&^0x3000 != 0 {
		return Rule{}, fmt.Errorf("活动规则含需通过 WMI 核实的条件")
	}
	r := Rule{ID: RuleID{Name: id, Store: rulesStoreActive, Source: strconv.Itoa(int(n.Origin))},
		Name: windows.UTF16PtrToString(n.Name), Direction: Inbound, Enabled: n.Flags&1 != 0, Action: Allow,
		Program: windows.UTF16PtrToString(n.Application), Service: windows.UTF16PtrToString(n.Service),
		LocalPort: Any, RemotePort: Any, Protocol: Any, InterfaceType: Any, Interfaces: []string{Any},
		ReadOnlyReason: "活动策略仅供端口判断"}
	r.Active = r.Enabled
	if r.Program == "" {
		r.Program = Any
	}
	if r.Service == "" {
		r.Service = Any
	}
	if n.Action == 2 {
		r.Action = Block
	}
	r.Profiles, _ = rulesProfilesFromBitmask(uint64(n.Profiles))
	if len(r.Profiles) == 0 {
		return Rule{}, fmt.Errorf("网络配置文件未知")
	}
	var err error
	if n.Protocol != 256 {
		r.Protocol, _ = rulesCIMProtocol(strconv.Itoa(int(n.Protocol)))
		if r.LocalPort, err = n.LocalPorts.text(); err != nil {
			return Rule{}, err
		}
		if r.RemotePort, err = n.RemotePorts.text(); err != nil {
			return Rule{}, err
		}
	}
	if r.LocalAddr, err = n.Local.text(); err != nil {
		return Rule{}, err
	}
	if r.RemoteAddr, err = n.Remote.text(); err != nil {
		return Rule{}, err
	}
	ids, err := n.Interfaces.values()
	if err != nil {
		return Rule{}, err
	}
	if len(ids) > 0 {
		r.Interfaces = nil
		for _, guid := range ids {
			r.Interfaces = append(r.Interfaces, rulesNormalizeGUID(guid.String()))
		}
	}
	switch n.InterfaceTypes {
	case 0:
	case 1:
		r.InterfaceType = RuleIfaceWired
	case 2:
		r.InterfaceType = RuleIfaceWireless
	case 4:
		r.InterfaceType = RuleIfaceRemoteAccess
	default:
		r.InterfaceType = strconv.Itoa(int(n.InterfaceTypes))
	}
	// 直接入站不穿越边缘隧道。保留所有安全、包身份及动态传输限制。
	var extra []string
	r.Extra = map[string]string{}
	if n.Flags&^0x189 != 0 || n.LocalUsers != nil || n.RemoteUsers != nil || n.RemoteMachines != nil {
		extra = append(extra, "安全或映射条件")
	}
	if n.Package != nil {
		r.Extra["Package"] = windows.UTF16PtrToString(n.Package)
		extra = append(extra, "应用包")
	}
	if n.TrustTuple != 0 {
		extra = append(extra, "动态传输目标")
	}
	if n.Platforms.Count != 0 {
		extra = append(extra, "操作系统版本")
	}
	if n.Protocol != 256 && n.LocalPorts.Keywords|n.RemotePorts.Keywords != 0 {
		extra = append(extra, "特殊端口")
	}
	if n.InterfaceTypes > 4 || n.InterfaceTypes == 3 {
		extra = append(extra, "网卡类型")
	}
	if n.Flags&0x188 != 0 {
		extra = append(extra, "需保留的原生附加条件：EdgeTraversalPolicy")
		switch {
		case n.Flags&0x100 != 0:
			r.Extra["EdgeTraversalPolicy"] = "2"
		case n.Flags&0x80 != 0:
			r.Extra["EdgeTraversalPolicy"] = "3"
		default:
			r.Extra["EdgeTraversalPolicy"] = "1"
		}
	}
	if len(extra) > 0 {
		r.Extra["UnsupportedConditions"] = strings.Join(extra, "、")
	}
	return r, nil
}
