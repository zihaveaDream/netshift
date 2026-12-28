//go:build windows

package firewall

import (
	"encoding/json"
	"strconv"
	"strings"
)

func rulesMergeStores(device string, pers, act rulesStoreSnapshot, adapters []Adapter) ([]Rule, []Rule) {
	persIDCount := map[string]int{}
	for _, rp := range pers.rules {
		persIDCount[rp.nativeID]++
	}
	actIDCount := map[string]int{}
	for _, rp := range act.rules {
		actIDCount[rp.nativeID]++
	}

	rulesOut := make([]Rule, 0, len(pers.rules)+len(act.rules))
	persIdxByID := map[string]int{}
	outKeySet := map[string]bool{}
	for _, rp := range pers.rules {
		r := rulesBuildRuleFromRaw(device, rulesStorePersistent, rp, pers.filters, adapters, true, persIDCount[rp.nativeID])
		if rp.nativeID != "" {
			if _, exists := persIdxByID[rp.nativeID]; !exists {
				persIdxByID[rp.nativeID] = len(rulesOut)
			}
		}
		outKeySet[r.Key()] = true
		rulesOut = append(rulesOut, r)
	}

	activeOut := make([]Rule, 0, len(act.rules))
	for _, arp := range act.rules {
		ar := rulesBuildRuleFromRaw(device, rulesStoreActive, arp, act.filters, adapters, false, actIDCount[arp.nativeID])
		ar.Active = ar.Enabled
		if arp.nativeID != "" {
			// 来源不同的同标识对象必须独立保留。未知来源无法证明是本地实例。
			local := arp.policyStoreType == 1 || (arp.policyStoreType == 0 &&
				(strings.EqualFold(arp.policyStoreSrc, rulesStorePersistent) || strings.EqualFold(arp.policyStoreSrc, "Local")))
			idx, present := persIdxByID[arp.nativeID]
			if present && local && arp.installDate != "" && rulesOut[idx].Extra["InstallDate"] != "" && arp.installDate != rulesOut[idx].Extra["InstallDate"] {
				local = false
				rulesOut[idx].Writable = false
				rulesOut[idx].ReadOnlyReason = "活动与持久规则的实例时间不一致"
				rulesOut[idx].Missing = append(rulesOut[idx].Missing, "实例连续性")
			}
			if present && local && persIDCount[arp.nativeID] == 1 && actIDCount[arp.nativeID] == 1 {
				persR := rulesOut[idx]
				// 同一持久实例在活动集中保持相同 RuleID 与 Instance，标签与关联分析一致。
				ar.ID = persR.ID
				ar.Instance = persR.Instance
				ar.Origin = persR.Origin
				ar.Writable = persR.Writable
				ar.ReadOnlyReason = persR.ReadOnlyReason
				ar.Persistent = true
				rulesOut[idx].Active = ar.Enabled
			} else {
				ar.Persistent = false
				ar.Writable = false
				if ar.ReadOnlyReason != "" {
					ar.ReadOnlyReason += "；"
				}
				ar.ReadOnlyReason += "仅存在于 ActiveStore 中，非本地持久规则，本地改写不适用"
			}
		} else {
			ar.Persistent = false
			ar.Writable = false
		}
		activeOut = append(activeOut, ar)
		if !ar.Persistent && (ar.Instance == "" || !outKeySet[ar.Key()]) {
			outKeySet[ar.Key()] = true
			rulesOut = append(rulesOut, CloneRule(ar))
		}
	}

	for i := range rulesOut {
		rulesOut[i].Version = rulesRuleVersion(rulesOut[i])
	}
	for i := range activeOut {
		activeOut[i].Version = rulesRuleVersion(activeOut[i])
	}
	return rulesOut, activeOut
}

func rulesBuildRuleFromRaw(device, store string, rp rulesRawRuleProps, fs rulesFilterSnapshot, adapters []Adapter, persistent bool, idCount int) Rule {
	r := Rule{
		ID:         RuleID{Device: device, Source: "", Store: store, Name: rp.nativeID},
		Persistent: persistent,
		Extra:      map[string]string{},
	}
	r.Name = firstNonEmpty(rp.elementName, rp.displayName, rp.nativeID)
	if rp.installDate != "" {
		r.Extra["InstallDate"] = rp.installDate
	}
	if len(rp.remoteKeywords) > 0 {
		r.Extra["RemoteDynamicKeywordAddresses"] = strings.Join(rp.remoteKeywords, ", ")
	}
	r.Description = rp.description
	r.Group = firstNonEmpty(rp.displayGroup, rp.ruleGroup)
	if rp.ruleGroup != "" {
		r.Extra["RuleGroupRaw"] = rp.ruleGroup
	}
	if rp.displayGroup != "" {
		r.Extra["DisplayGroup"] = rp.displayGroup
	}
	if rp.policyStoreSrc != "" {
		r.Extra["PolicyStoreSource"] = rp.policyStoreSrc
	}
	r.Extra["PolicyStoreSourceType"] = strconv.FormatUint(rp.policyStoreType, 10)
	if rp.owner != "" {
		r.Extra["Owner"] = rp.owner
	}
	if rp.policyAppID != "" {
		r.Extra["PolicyAppId"] = rp.policyAppID
	}
	if rp.status != "" {
		r.Extra["Status"] = rp.status
	}
	r.Extra["PrimaryStatus"] = strconv.FormatUint(rp.primaryStatus, 10)
	if rp.edgeTraversal != 0 {
		r.Extra["EdgeTraversalPolicy"] = strconv.FormatUint(rp.edgeTraversal, 10)
	}
	if rp.looseSourceMap {
		r.Extra["LooseSourceMapping"] = "true"
	}
	if rp.localOnlyMap {
		r.Extra["LocalOnlyMapping"] = "true"
	}
	if len(rp.platforms) > 0 {
		r.Extra["Platforms"] = strings.Join(rp.platforms, ",")
	}

	if rp.enabled == 1 {
		r.Enabled = true
	} else if rp.enabled == 2 {
		r.Enabled = false
	} else {
		r.Missing = append(r.Missing, "Enabled")
	}
	switch rp.direction {
	case 1:
		r.Direction = Inbound
	case 2:
		r.Direction = Outbound
	default:
		r.Missing = append(r.Missing, "Direction")
	}
	switch rp.action {
	case 2:
		r.Action = Allow
	case 4:
		r.Action = Block
	default:
		r.Missing = append(r.Missing, "Action")
	}
	r.Profiles, r.Extra["ProfilesRaw"] = rulesProfilesFromBitmask(rp.profiles)
	if len(r.Profiles) == 0 {
		r.Missing = append(r.Missing, "Profiles")
	}

	editBlock := []string{}
	if fs.port.ok && !fs.port.incomplete[rp.nativeID] {
		items := fs.port.items[rp.nativeID]
		if len(items) == 0 {
			r.Protocol, r.LocalPort, r.RemotePort = Any, Any, Any
		} else if len(items) > 1 {
			editBlock = append(editBlock, "规则关联了多个端口/协议筛选器")
			r.Protocol, r.LocalPort, r.RemotePort = Any, Any, Any
			r.Extra["MultiPortFilter"] = "1"
		} else {
			pf := items[0]
			proto, protoOK := rulesCIMProtocol(pf.protocol)
			r.Protocol = proto
			if !protoOK {
				r.Missing = append(r.Missing, "Protocol")
				r.Extra["ProtocolRaw"] = pf.protocol
			}
			lp, lRaw, lSimple := rulesPortsFromCIM(pf.localPort)
			rp2, rRaw, rSimple := rulesPortsFromCIM(pf.remotePort)
			if proto == TCP || proto == UDP || proto == "" {
				r.LocalPort, r.RemotePort = lp, rp2
				if lRaw != "" {
					r.Extra["LocalPortRaw"] = lRaw
				}
				if rRaw != "" {
					r.Extra["RemotePortRaw"] = rRaw
				}
				if !lSimple || !rSimple {
					editBlock = append(editBlock, "原生端口关键字超出当前表达范围")
				}
			} else {
				r.LocalPort, r.RemotePort = Any, Any
				if !lSimple {
					r.Extra["LocalPortRaw"] = lRaw
					editBlock = append(editBlock, "非端口协议附带特殊端口条件")
				}
				if !rSimple {
					r.Extra["RemotePortRaw"] = rRaw
					editBlock = append(editBlock, "非端口协议附带特殊远端端口条件")
				}
			}
			if proto == ICMPv4 || proto == ICMPv6 {
				icmpStr := strings.Join(pf.icmpType, ",")
				canon, err := canonicalICMP(proto, icmpStr)
				if err != nil {
					r.ICMP = Any
					r.Extra["ICMPRaw"] = icmpStr
					editBlock = append(editBlock, "ICMP 类型/代码超出原生编辑表达范围："+icmpStr)
				} else {
					r.ICMP = canon
				}
			} else {
				r.ICMP = ""
			}
			if pf.negated {
				editBlock = append(editBlock, "端口筛选器为取反（IsNegated）条件")
			}
			if pf.dynamic != 0 {
				r.Extra["DynamicTransport"] = strconv.FormatUint(pf.dynamic, 10)
				editBlock = append(editBlock, "含动态传输目标条件（DynamicTransport）")
			}
		}
	} else {
		r.Missing = append(r.Missing, "Filter:port")
		r.Protocol, r.LocalPort, r.RemotePort = "", "", ""
	}

	if fs.addr.ok && !fs.addr.incomplete[rp.nativeID] {
		items := fs.addr.items[rp.nativeID]
		if len(items) == 0 {
			r.LocalAddr, r.RemoteAddr = Any, Any
		} else if len(items) > 1 {
			editBlock = append(editBlock, "规则关联了多个地址筛选器")
			r.LocalAddr, r.RemoteAddr = "", ""
		} else {
			af := items[0]
			la, lRaw, lCanon := rulesAddressesFromCIM(af.localAddr)
			ra, rRaw, rCanon := rulesAddressesFromCIM(af.remoteAddr)
			r.LocalAddr, r.RemoteAddr = la, ra
			if lRaw != "" {
				r.Extra["LocalAddressRaw"] = lRaw
			}
			if rRaw != "" {
				r.Extra["RemoteAddressRaw"] = rRaw
			}
			if !lCanon || !rCanon {
				// 地址关键字（如 LocalSubnet）在界面原样展示，未改动时原样写回。
				r.Extra["AddressKeyword"] = "1"
			}
			if af.negated {
				editBlock = append(editBlock, "地址筛选器为取反（IsNegated）条件")
			}
		}
	} else {
		r.Missing = append(r.Missing, "Filter:address")
		r.LocalAddr, r.RemoteAddr = "", ""
	}

	if fs.app.ok && !fs.app.incomplete[rp.nativeID] {
		items := fs.app.items[rp.nativeID]
		if len(items) == 0 {
			r.Program = Any
		} else if len(items) > 1 {
			r.Program = Any
			editBlock = append(editBlock, "规则关联了多个应用程序筛选器")
		} else {
			r.Program = normalizeAnyToken(items[0].appPath)
			if r.Program == "" {
				r.Program = Any
			}
			if items[0].pkg != "" && !strings.EqualFold(items[0].pkg, "Any") {
				r.Extra["Package"] = items[0].pkg
			}
			if items[0].negated {
				editBlock = append(editBlock, "应用筛选器为取反条件")
			}
		}
	} else {
		r.Missing = append(r.Missing, "Filter:application")
		r.Program = ""
	}

	if fs.service.ok && !fs.service.incomplete[rp.nativeID] {
		items := fs.service.items[rp.nativeID]
		if len(items) == 0 {
			r.Service = Any
		} else if len(items) > 1 {
			r.Service = Any
			editBlock = append(editBlock, "规则关联了多个服务筛选器")
		} else {
			r.Service = normalizeAnyToken(items[0].serviceName)
			if r.Service == "" {
				r.Service = Any
			}
			if items[0].negated {
				editBlock = append(editBlock, "服务筛选器为取反条件")
			}
		}
	} else {
		r.Missing = append(r.Missing, "Filter:service")
		r.Service = ""
	}

	if fs.iface.ok && !fs.iface.incomplete[rp.nativeID] {
		items := fs.iface.items[rp.nativeID]
		if len(items) == 0 {
			r.Interfaces = []string{Any}
		} else if len(items) > 1 {
			r.Interfaces = nil
			editBlock = append(editBlock, "规则关联了多个网卡筛选器")
		} else {
			aliases := items[0].ifaceAlias
			isAll := len(aliases) == 0
			for _, a := range aliases {
				if strings.EqualFold(strings.TrimSpace(a), "Any") || strings.TrimSpace(a) == Any {
					isAll = true
				}
			}
			if isAll {
				r.Interfaces = []string{Any}
			} else {
				rawJSON, _ := json.Marshal(aliases)
				r.Extra["InterfaceAliasesRaw"] = string(rawJSON)
				guids := rulesResolveInterfaceTokens(aliases, adapters)
				r.Interfaces = guids
				unresolved := rulesUnresolvedInterfaceTokens(aliases, adapters)
				if len(unresolved) > 0 {
					r.Extra["UnresolvedInterfaces"] = strings.Join(unresolved, ", ")
					editBlock = append(editBlock, "接口别名无法唯一映射到当前网卡")
				}
				if len(guids) == 0 {
					editBlock = append(editBlock, "网卡别名未匹配到本机 GUID（适配器离线或已移除），原选择保留在原始别名中")
				}
			}
			if items[0].negated {
				editBlock = append(editBlock, "网卡筛选器为取反条件")
			}
		}
	} else {
		r.Missing = append(r.Missing, "Filter:interface")
		r.Interfaces = nil
	}

	if fs.ifaceType.ok && !fs.ifaceType.incomplete[rp.nativeID] {
		items := fs.ifaceType.items[rp.nativeID]
		if len(items) == 0 {
			r.InterfaceType = Any
		} else if len(items) > 1 {
			r.InterfaceType = Any
			editBlock = append(editBlock, "规则关联了多个网卡类型筛选器")
		} else {
			switch items[0].ifaceType {
			case 0:
				r.InterfaceType = Any
			case 1:
				r.InterfaceType = RuleIfaceWired
			case 2:
				r.InterfaceType = RuleIfaceWireless
			case 4:
				r.InterfaceType = RuleIfaceRemoteAccess
			default:
				r.InterfaceType = strconv.FormatUint(items[0].ifaceType, 10)
				editBlock = append(editBlock, "网卡类型为组合位掩码 "+r.InterfaceType)
			}
			if items[0].negated {
				editBlock = append(editBlock, "网卡类型筛选器为取反条件")
			}
		}
	} else {
		r.Missing = append(r.Missing, "Filter:interfaceType")
		r.InterfaceType = ""
	}

	if fs.security.ok && !fs.security.incomplete[rp.nativeID] {
		items := fs.security.items[rp.nativeID]
		if len(items) > 1 {
			editBlock = append(editBlock, "规则关联了多个安全筛选器")
		} else if len(items) == 1 {
			sf := items[0]
			specUser := func(s string) bool {
				t := strings.TrimSpace(s)
				return t != "" && !strings.EqualFold(t, "Any") && t != Any
			}
			if sf.auth != 0 {
				r.Extra["SecurityAuth"] = strconv.FormatUint(sf.auth, 10)
			}
			if sf.encryption != 0 {
				r.Extra["SecurityEncryption"] = strconv.FormatUint(sf.encryption, 10)
			}
			if sf.overrideBlk {
				r.Extra["SecurityOverrideBlock"] = "true"
			}
			if specUser(sf.localUsers) {
				r.Extra["SecurityLocalUsers"] = sf.localUsers
			}
			if specUser(sf.remoteUsers) {
				r.Extra["SecurityRemoteUsers"] = sf.remoteUsers
			}
			if specUser(sf.remoteMach) {
				r.Extra["SecurityRemoteMachines"] = sf.remoteMach
			}
			// 安全筛选器在编辑时不做属性覆盖，由原生 ModifyInstance 原样保留。
			if sf.negated {
				editBlock = append(editBlock, "安全筛选器为取反条件")
			}
		}
	} else {
		r.Missing = append(r.Missing, "Filter:security")
	}

	origin, reason, nativeWritable := rulesClassifyOrigin(rp, persistent)
	r.Origin = origin
	r.ID.Source = origin
	if !persistent && rp.policyStoreSrc != "" {
		r.ID.Source = origin + ":" + rp.policyStoreSrc
	}
	// 原生时间可读时用于区分标识复用。其余来源结合完整重读确认的
	// 移除记录保护关联，显示名、列表位置和规则条件均不作为实例标识。
	if r.ID.Valid() && idCount == 1 {
		r.Instance = rulesHashHex(stringKey(r.ID.Key(), rp.installDate, rp.policyRuleName))
	}
	if origin == OriginThirdPart && r.Extra["OriginNote"] == "" {
		r.Extra["OriginNote"] = "第三方应用来源规则：写入后应用可能重新生成或修改该规则"
	}
	if idCount != 1 || rp.nativeID == "" {
		nativeWritable = false
		if reason != "" {
			reason += "；"
		}
		reason += "原生实例标识缺失或不唯一，禁止按显示名写入"
	}

	for _, key := range []string{"SecurityAuth", "SecurityEncryption", "SecurityOverrideBlock", "SecurityLocalUsers",
		"SecurityRemoteUsers", "SecurityRemoteMachines", "Package", "PolicyAppId", "LooseSourceMapping", "LocalOnlyMapping", "Platforms", "EdgeTraversalPolicy",
		"RemoteDynamicKeywordAddresses", "DynamicTransport"} {
		if r.Extra[key] != "" {
			editBlock = append(editBlock, "需保留的原生附加条件："+key)
		}
	}
	if len(editBlock) > 0 {
		r.Extra["UnsupportedConditions"] = strings.Join(editBlock, "；")
	}
	r.Writable = nativeWritable && len(r.Missing) == 0 && len(editBlock) == 0
	if !r.Writable {
		parts := []string{}
		if reason != "" {
			parts = append(parts, reason)
		}
		if len(r.Missing) > 0 {
			parts = append(parts, "字段或筛选器读取不完整："+strings.Join(r.Missing, "、"))
		}
		parts = append(parts, editBlock...)
		if len(parts) == 0 {
			parts = append(parts, "当前来源或条件不支持原生条件编辑")
		}
		r.ReadOnlyReason = strings.Join(parts, "；")
	}
	return r
}

func rulesProfilesFromBitmask(mask uint64) ([]string, string) {
	raw := strconv.FormatUint(mask, 10)
	if mask == 0 || mask == 7 || mask == 0x7fffffff {
		return []string{Any}, raw
	}
	var out []string
	if mask&1 != 0 {
		out = append(out, Domain)
	}
	if mask&2 != 0 {
		out = append(out, Private)
	}
	if mask&4 != 0 {
		out = append(out, Public)
	}
	if len(out) == 0 || mask&^uint64(7) != 0 {
		return nil, raw
	}
	return out, raw
}

func rulesCIMProtocol(p string) (string, bool) {
	t := strings.TrimSpace(p)
	switch strings.ToLower(t) {
	case "tcp", "6":
		return TCP, true
	case "udp", "17":
		return UDP, true
	case "icmpv4", "icmp", "1":
		return ICMPv4, true
	case "icmpv6", "ipv6-icmp", "58":
		return ICMPv6, true
	case "any", "*":
		return Any, true
	case "":
		return "", false
	default:
		if n, err := strconv.Atoi(t); err == nil && n >= 0 && n <= 255 {
			return strconv.Itoa(n), true
		}
		return t, false
	}
}

func rulesNativeProtocol(p string) string {
	switch p {
	case TCP:
		return "TCP"
	case UDP:
		return "UDP"
	case ICMPv4:
		return "ICMPv4"
	case ICMPv6:
		return "ICMPv6"
	case Any, "":
		return "Any"
	default:
		return p
	}
}

func isCIMAny(s string) bool {
	t := strings.TrimSpace(s)
	return t == "" || strings.EqualFold(t, "Any") || t == Any
}

// rulesPortsFromCIM 返回可展示值、原始 JSON（仅特殊关键字时非空）以及是否纯数字端口。
func rulesPortsFromCIM(items []string) (string, string, bool) {
	if len(items) == 0 {
		return Any, "", true
	}
	var nonAny []string
	hasAny := false
	simple := true
	for _, it := range items {
		if isCIMAny(it) {
			hasAny = true
			continue
		}
		if _, err := NormalizePorts(it); err != nil {
			simple = false
		}
		nonAny = append(nonAny, strings.TrimSpace(it))
	}
	if hasAny {
		if simple && len(nonAny) == 0 {
			return Any, "", true
		}
		raw, _ := json.Marshal(items)
		return Any, string(raw), false
	}
	joined := strings.Join(nonAny, ",")
	if simple {
		n, err := NormalizePorts(joined)
		if err == nil {
			return n, "", true
		}
	}
	raw, _ := json.Marshal(items)
	return joined, string(raw), false
}

func rulesAddressesFromCIM(items []string) (string, string, bool) {
	if len(items) == 0 {
		return Any, "", true
	}
	var nonAny []string
	for _, it := range items {
		if isCIMAny(it) {
			raw, _ := json.Marshal(items)
			if len(items) == 1 {
				return Any, "", true
			}
			return Any, string(raw), false
		}
		nonAny = append(nonAny, strings.TrimSpace(it))
	}
	joined := strings.Join(nonAny, ",")
	canon, err := canonicalAddressList(joined)
	if err == nil {
		return canon, "", true
	}
	raw, _ := json.Marshal(items)
	return joined, string(raw), false
}

func rulesUnresolvedInterfaceTokens(aliases []string, adapters []Adapter) []string {
	var out []string
	for _, item := range aliases {
		t := strings.TrimSpace(item)
		if t == "" || isCIMAny(t) {
			continue
		}
		if rulesIsGUIDText(t) {
			continue
		}
		found := false
		for _, a := range adapters {
			if strings.EqualFold(a.Name, t) {
				found = true
				break
			}
		}
		if !found {
			out = append(out, t)
		}
	}
	return out
}

func rulesClassifyOrigin(rp rulesRawRuleProps, persistent bool) (origin, reason string, nativeWritable bool) {
	srcType := rp.policyStoreType
	src := strings.TrimSpace(rp.policyStoreSrc)
	if srcType == 2 || strings.HasPrefix(strings.ToUpper(src), "GPO:") || strings.EqualFold(src, "RSOP") {
		return OriginGPO, "组策略（GPO）来源，原策略受管理只读", false
	}
	if srcType == 6 || strings.EqualFold(src, "MDM") {
		return OriginMDM, "组织管理（MDM）来源，原策略受管理只读", false
	}
	if srcType == 5 {
		return OriginWindows, "系统硬编码规则（Hardcoded）只读", false
	}
	if srcType == 3 || srcType == 4 {
		return OriginWindows, "系统动态或自动生成的规则只读", false
	}
	if srcType > 6 || (srcType == 0 && !strings.EqualFold(src, rulesStorePersistent) && !strings.EqualFold(src, "Local")) {
		return OriginUnknown, "缺少可核实的策略来源", false
	}
	if strings.HasPrefix(rp.instanceID, "NetShift-") || strings.HasPrefix(rp.policyRuleName, "NetShift-") {
		return OriginNetShift, "", persistent
	}
	if !persistent {
		return OriginWindows, "非持久策略来源", false
	}
	if strings.HasPrefix(rp.ruleGroup, "@") || rulesIsGUIDText(rp.ruleGroup) {
		return OriginWindows, "", true
	}
	return OriginThirdPart, "", true
}
