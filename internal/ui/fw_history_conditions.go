package ui

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	fw "netshift/internal/firewall"
)

// 附加条件只在技术信息中显示原生字段和值。普通视图按业务含义归类，
// 不把别名的 JSON 数组、策略存储编号或无法识别的系统值当作用户文案。
func fwHistExtraCategory(key string) string {
	switch key {
	case "InterfaceAliasesRaw", "UnresolvedInterfaces":
		return "网卡别名"
	case "LocalAddressRaw", "RemoteAddressRaw", "AddressKeyword", "RemoteDynamicKeywordAddresses":
		return "地址限制"
	case "LocalPortRaw", "RemotePortRaw", "MultiPortFilter", "ICMPRaw", "ProtocolRaw", "DynamicTransport":
		return "协议与端口限制"
	case "ProfilesRaw":
		return "适用网络"
	case "PolicyStoreSource", "PolicyStoreSourceType", "OriginNote", "Owner":
		return "规则来源"
	case "InstallDate", "PrimaryStatus", "Status":
		return "系统记录信息"
	case "RuleGroupRaw", "DisplayGroup":
		return "规则分组"
	case "Package", "PolicyAppId", "Platforms":
		return "应用和平台限制"
	case "SecurityAuth", "SecurityEncryption", "SecurityOverrideBlock":
		return "认证与加密要求"
	case "SecurityLocalUsers", "SecurityRemoteUsers", "SecurityRemoteMachines":
		return "用户和设备限制"
	case "EdgeTraversalPolicy", "LooseSourceMapping", "LocalOnlyMapping":
		return "连接与地址映射"
	default:
		return "其他系统条件"
	}
}

func fwHistExtraText(values map[string]string) string {
	if len(values) == 0 {
		return "无附加条件"
	}
	labels := make(map[string]bool)
	for key := range values {
		labels[fwHistExtraCategory(key)] = true
	}
	return strings.Join(slices.Sorted(maps.Keys(labels)), "、")
}

func fwHistExtraDelta(before, after map[string]string) string {
	var added, removed, changed []string
	for key, value := range after {
		old, exists := before[key]
		if !exists {
			added = append(added, fwHistExtraCategory(key))
		} else if old != value {
			changed = append(changed, fwHistExtraCategory(key))
		}
	}
	for key := range before {
		if _, exists := after[key]; !exists {
			removed = append(removed, fwHistExtraCategory(key))
		}
	}
	var parts []string
	add := func(verb string, labels []string) {
		if len(labels) > 0 {
			slices.Sort(labels)
			parts = append(parts, verb+strings.Join(slices.Compact(labels), "、"))
		}
	}
	add("新增", added)
	add("调整", changed)
	add("移除", removed)
	return firstNonEmptyUI(strings.Join(parts, "；"), "无变化")
}

func fwHistExtraRaw(values map[string]string) string {
	if len(values) == 0 {
		return "无附加条件"
	}
	var lines []string
	for _, key := range slices.Sorted(maps.Keys(values)) {
		lines = append(lines, key+"："+values[key])
	}
	return strings.Join(lines, "\n")
}

// 恢复比较当前值和备份值；撤销额外说明原改动及当前状态。三方冲突的选择仍由原计划处理。
func fwHistPlanExtra(f fw.HistoryFieldTriple, undo bool) string {
	decode := func(raw string) (map[string]string, bool) {
		var values map[string]string
		if raw != "" && json.Unmarshal([]byte(raw), &values) != nil {
			return nil, false
		}
		return values, true
	}
	before, okBefore := decode(f.Before)
	after, okAfter := decode(f.After)
	current, okCurrent := decode(f.Current)
	if !okBefore || !okAfter || !okCurrent {
		return "附加条件读取不完整，请展开技术信息核对。"
	}
	if !undo {
		return fwHistExtraDelta(current, after)
	}
	change := "原操作：" + fwHistExtraDelta(before, after)
	switch {
	case maps.Equal(current, before):
		return change + "。当前与操作前一致。"
	case maps.Equal(current, after):
		return change + "。当前与操作后一致。"
	default:
		return change + "。操作后又有变更：" + fwHistExtraDelta(after, current)
	}
}

// 历史名称仅用于显示。同一标识优先使用当前名称，绝不把历史网卡加入可执行的策略。
func fwHistAdapters(live []fw.Adapter, names map[string]string) []fw.Adapter {
	ads := make([]fw.Adapter, 0, len(live)+len(names))
	seen := map[string]bool{}
	add := func(ad fw.Adapter) {
		id := trafficNormGUID(ad.GUID)
		if id != "" && id != fw.Any && !seen[id] {
			seen[id] = true
			ads = append(ads, ad)
		}
	}
	for _, ad := range live {
		add(ad)
	}
	for _, id := range slices.Sorted(maps.Keys(names)) {
		add(fw.Adapter{GUID: id, Name: names[id]})
	}
	return ads
}

func fwHistAdapterNames(value string, adapters []fw.Adapter) string {
	var names []string
	seen := map[string]bool{}
	for _, raw := range strings.Split(value, ",") {
		guid := trafficNormGUID(raw)
		if guid == fw.Any {
			return "全部网卡"
		}
		if guid == "" || seen[guid] {
			continue
		}
		seen[guid] = true
		name := "未识别网卡（" + fwRuleShortID(guid) + "）"
		for _, ad := range adapters {
			if trafficNormGUID(ad.GUID) == guid {
				name = fwAdapterDisplayName(ad, adapters)
				break
			}
		}
		names = append(names, name)
	}
	return firstNonEmptyUI(strings.Join(names, "、"), "未读取")
}
