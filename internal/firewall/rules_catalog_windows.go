//go:build windows

package firewall

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	rulesIIDEnumVariant = rulesMustGUID("00020404-0000-0000-C000-000000000046")
	rulesIIDRule        = rulesMustGUID("AF230D27-BABA-4E42-ACED-F524F22CFCE2")
	rulesIIDRule3       = rulesMustGUID("B21563FF-D696-4222-AB46-4E89B73AB34A")
)

func rulesInterface(obj unsafe.Pointer, iid *windows.GUID) (unsafe.Pointer, error) {
	var ptr unsafe.Pointer
	hr := rulesComCall(obj, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&ptr)))
	if int32(hr) < 0 || ptr == nil {
		return nil, rulesHResultErr("读取防火墙接口", hr)
	}
	return ptr, nil
}

// INetFwPolicy2 的目录只用于先行展示。它不提供可定位写入的持久规则 ID，
// 保留空的原生标识和策略版本，不参与标签匹配、写入、恢复和最终策略判定。
func rulesQuickCatalog(ctx context.Context, device string) (Policy, error) {
	p := Policy{Device: device, Missing: []string{catalogPending}}
	err := rulesCOMTask(ctx, func() error {
		pol, err := rulesCoCreate(&rulesCLSIDFwPolicy2, &rulesIIDFwPolicy2)
		if err != nil {
			return err
		}
		defer rulesComRelease(pol)
		var list, unknown unsafe.Pointer
		hr := rulesComCall(pol, 18, uintptr(unsafe.Pointer(&list))) // INetFwPolicy2::get_Rules
		if int32(hr) < 0 || list == nil {
			return rulesHResultErr("打开规则目录", hr)
		}
		defer rulesComRelease(list)
		hr = rulesComCall(list, 11, uintptr(unsafe.Pointer(&unknown))) // INetFwRules::get__NewEnum
		if int32(hr) < 0 || unknown == nil {
			return rulesHResultErr("打开规则枚举器", hr)
		}
		defer rulesComRelease(unknown)
		enum, err := rulesInterface(unknown, &rulesIIDEnumVariant)
		if err != nil {
			return err
		}
		defer rulesComRelease(enum)
		for i := 0; i < 65536; i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			var value rulesVariant
			var n uint32
			hr = rulesComCall(enum, 3, 1, uintptr(unsafe.Pointer(&value)), uintptr(unsafe.Pointer(&n))) // IEnumVARIANT::Next
			if int32(hr) < 0 {
				return rulesHResultErr("枚举系统防火墙规则", hr)
			}
			if n == 0 {
				return nil
			}
			if (value.vt != 9 && value.vt != 13) || value.data == 0 {
				rulesVarClear(&value)
				return fmt.Errorf("规则枚举器返回未知类型")
			}
			obj, err := rulesInterface(*(*unsafe.Pointer)(unsafe.Pointer(&value.data)), &rulesIIDRule)
			rulesVarClear(&value)
			if err != nil {
				return err
			}
			r := rulesCatalogEntry(obj)
			rulesComRelease(obj)
			// 标识仅供当前临时列表绘制，ID.Name 保持为空。
			r.ID = RuleID{Device: device, Source: OriginUnknown, Store: "INetFwPolicy2"}
			r.Instance = "view-" + strconv.Itoa(i)
			p.Rules = append(p.Rules, r)
		}
		return fmt.Errorf("规则目录过大，请查看完整策略列表")
	}, false)
	if err != nil {
		return Policy{}, err
	}
	sort.SliceStable(p.Rules, func(i, j int) bool { return p.Rules[i].Name < p.Rules[j].Name })
	return p, nil
}

// 仅使用 Windows SDK netfw.h 定义的 INetFwRule 属性读取方法。
func rulesCatalogEntry(obj unsafe.Pointer) Rule {
	r := Rule{Origin: "Windows 规则目录", ReadOnlyReason: "目录只供浏览，需核实原生标识与策略来源后才能修改",
		Missing: []string{"原生规则身份", "策略来源"}}
	text := func(ptr unsafe.Pointer, slot int, field string) string {
		var str *uint16
		hr := rulesComCall(ptr, slot, uintptr(unsafe.Pointer(&str)))
		if int32(hr) < 0 {
			r.Missing = append(r.Missing, field)
			return ""
		}
		if str == nil {
			return ""
		}
		defer rulesSysFreeBSTR(uintptr(unsafe.Pointer(str)))
		return windows.UTF16PtrToString(str)
	}
	number := func(slot int) int32 {
		var n int32
		if int32(rulesComCall(obj, slot, uintptr(unsafe.Pointer(&n)))) < 0 {
			return -1
		}
		return n
	}
	r.Name, r.Program, r.Service = text(obj, 7, "Name"), text(obj, 11, "ApplicationName"), text(obj, 13, "ServiceName")
	if r.Name == "" {
		r.Name = "名称未读取"
	}
	if proto := number(15); proto >= 0 {
		if proto == 256 {
			r.Protocol = Any
		} else {
			r.Protocol, _ = rulesCIMProtocol(strconv.Itoa(int(proto)))
		}
	}
	if r.Protocol == TCP || r.Protocol == UDP {
		r.LocalPort, r.RemotePort = text(obj, 17, "LocalPorts"), text(obj, 19, "RemotePorts")
	}
	r.LocalAddr, r.RemoteAddr = text(obj, 21, "LocalAddresses"), text(obj, 23, "RemoteAddresses")
	switch number(27) {
	case 1:
		r.Direction = Inbound
	case 2:
		r.Direction = Outbound
	}
	var enabled int16
	if int32(rulesComCall(obj, 33, uintptr(unsafe.Pointer(&enabled)))) >= 0 {
		r.Enabled = enabled != 0
	} else {
		r.Missing = append(r.Missing, "Enabled")
	}
	if mask := number(37); mask > 0 {
		r.Profiles, _ = rulesProfilesFromBitmask(uint64(mask))
	}
	switch number(41) {
	case 0:
		r.Action = Block
	case 1:
		r.Action = Allow
	}
	if !r.Enabled || r.Direction != Inbound || !listenerProtocol(r.Protocol) {
		return r
	}

	// 先排除与进程不符的应用包。逐条 get_Interfaces 会重复查询系统网卡，
	// 接口限制、动态传输目标和安全条件交给 WMI 批量核实。
	r.Missing = append(r.Missing, "网卡及高级筛选条件")
	ext, err := rulesInterface(obj, &rulesIIDRule3)
	if err != nil {
		r.Missing = append(r.Missing, "INetFwRule3")
		return r
	}
	defer rulesComRelease(ext)
	if value := text(ext, 45, "Package"); !isCIMAny(value) {
		r.Extra = map[string]string{"Package": value, "UnsupportedConditions": "应用包限制"}
	}
	return r
}

func publishRulesCatalog(ctx context.Context, device string, publish func(Policy)) error {
	if publish == nil {
		return nil
	}
	c, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	p, err := rulesQuickCatalog(c, device)
	if err == nil && ctx.Err() == nil && len(p.Rules) > 0 {
		publish(p)
	}
	return err
}
