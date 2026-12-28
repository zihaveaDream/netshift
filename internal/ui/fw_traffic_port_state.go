package ui

import (
	"slices"
	"strconv"
	"strings"

	fw "netshift/internal/firewall"
)

// 只在端口判定缓存未命中时整理来源。排序后合并同一地址族、作用域内重叠或
// 相邻的区间；未识别的原生关键字保留原值，不能按任意地址处理。
func normalizedPortSources(sources []string) []fw.AddressRange {
	var spans []fw.AddressRange
	for _, source := range sources {
		ranges, err := fw.ParseAddresses(source)
		if err != nil {
			spans = append(spans, fw.AddressRange{Text: strings.TrimSpace(source)})
			continue
		}
		spans = append(spans, ranges...)
	}
	slices.SortFunc(spans, func(a, b fw.AddressRange) int {
		if diff := strings.Compare(a.First.Zone(), b.First.Zone()); diff != 0 {
			return diff
		}
		if diff := a.First.Compare(b.First); diff != 0 {
			return diff
		}
		if diff := a.Last.Compare(b.Last); diff != 0 {
			return diff
		}
		return strings.Compare(a.Text, b.Text)
	})
	merged := spans[:0]
	for _, span := range spans {
		if len(merged) != 0 {
			prev := &merged[len(merged)-1]
			if !span.First.IsValid() && !prev.First.IsValid() && span.Text == prev.Text {
				continue
			}
			if span.First.IsValid() && span.First.BitLen() == prev.First.BitLen() &&
				span.First.Zone() == prev.First.Zone() &&
				(span.First.Compare(prev.Last) <= 0 || span.First == prev.Last.Next()) {
				if span.Last.Compare(prev.Last) > 0 {
					prev.Last = span.Last
					prev.Text = prev.First.String() + "-" + prev.Last.String()
				}
				continue
			}
		}
		merged = append(merged, span)
	}
	return merged
}

func samePortSources(a, b trafficFamilyVerdict) bool {
	if a.Status != fw.VerdictOnlyIP || b.Status != fw.VerdictOnlyIP {
		return true
	}
	return slices.EqualFunc(a.sources, b.sources, func(x, y fw.AddressRange) bool {
		return x.First == y.First && x.Last == y.Last && (x.First.IsValid() || x.Text == y.Text)
	})
}

func portSourceSummary(ranges []fw.AddressRange, limit int) string {
	if len(ranges) == 0 {
		return ""
	}
	items := make([]string, min(limit, len(ranges)))
	for i := range items {
		items[i] = ranges[i].Text
	}
	text := "受限来源：" + strings.Join(items, ", ")
	if len(ranges) > len(items) {
		text += " 等 " + strconv.Itoa(len(ranges)) + " 段"
	}
	return text
}

// 重名时把可区分的短标识放在名称前，窄列即使省略长名称也能选对接口。
func fwAdapterDisplayName(ad fw.Adapter, ads []fw.Adapter) string {
	name := firstNonEmptyUI(ad.Name, "未命名接口")
	guid := trafficNormGUID(ad.GUID)
	digits := 0
	for _, other := range ads {
		otherGUID := trafficNormGUID(other.GUID)
		if otherGUID == guid || !strings.EqualFold(firstNonEmptyUI(other.Name, "未命名接口"), name) {
			continue
		}
		digits = max(digits, min(4, len(guid)))
		for digits < len(guid) && strings.HasSuffix(otherGUID, guid[len(guid)-digits:]) {
			digits++
		}
	}
	if digits == 0 {
		return name
	}
	if digits > 8 {
		// 尾段重复时显示按 GUID 排序的稳定序号，不用可复用的接口索引关联对象。
		n := 1
		for _, other := range ads {
			if strings.EqualFold(name, firstNonEmptyUI(other.Name, "未命名接口")) && trafficNormGUID(other.GUID) < guid {
				n++
			}
		}
		return "#" + strconv.Itoa(n) + " " + name
	}
	return "[" + guid[len(guid)-digits:] + "] " + name
}

func trafficAdapterKey(ad fw.Adapter, ads []fw.Adapter) string {
	parts := []string{trafficNormGUID(ad.GUID), strconv.FormatBool(ad.Up),
		strconv.Itoa(ad.Index), strconv.Itoa(ad.IPv6Index), ad.Problem, strings.Join(ad.Profiles, ",")}
	for _, ip := range trafficUsableIPs(ad, "") {
		address := ip.String()
		if trafficAmbiguousIP(ip, ad, ads) {
			address += "#shared"
		}
		parts = append(parts, address)
	}
	return strings.Join(parts, "|")
}

func snapshotPortAdapter(ad fw.Adapter) fw.Adapter {
	ad.Addresses, ad.Profiles = slices.Clone(ad.Addresses), slices.Clone(ad.Profiles)
	return ad
}

func trafficBindingKey(g trafficPortGroup) string {
	keys := make([]string, 0, len(g.Bindings))
	for _, b := range g.Bindings {
		keys = append(keys, b.Family+"|"+b.Flow.LocalAddr+"|"+trafficNormGUID(b.Flow.InterfaceGUID)+"|"+strconv.FormatBool(b.Flow.InterfaceInferred))
	}
	slices.Sort(keys)
	return strings.Join(keys, ",")
}

func trafficAdapterByGUID(ads []fw.Adapter, guid string) (fw.Adapter, bool) {
	key := trafficNormGUID(guid)
	for _, ad := range ads {
		if key != "" && trafficNormGUID(ad.GUID) == key {
			return ad, true
		}
	}
	return fw.Adapter{}, false
}

func (ts *fwTrafficState) portGroup(key string) (trafficPortGroup, bool) {
	for i := range ts.ports {
		if ts.ports[i].Key == key {
			return ts.ports[i], true
		}
	}
	return trafficPortGroup{}, false
}

func portIdentityProblem(p fw.Process) string {
	path := strings.TrimPrefix(cleanPathLocal(p.Path), "\\\\?\\")
	if !p.Identified() || !(len(path) > 3 && path[1:3] == ":\\" || strings.HasPrefix(path, "\\\\")) || strings.ContainsAny(path, "*?") {
		return "进程身份未核实：" + firstNonEmptyUI(p.Problem, "缺少完整路径、进程 ID 或启动时间") + "。已暂停程序级配置。"
	}
	return ""
}

func sameTrafficPort(g, live trafficPortGroup) bool {
	return g.Key == live.Key && g.Process.PID == live.Process.PID && g.Process.Started.Equal(live.Process.Started) &&
		strings.EqualFold(g.Process.Path, live.Process.Path) && g.Process.Problem == live.Process.Problem &&
		g.Protocol == live.Protocol && g.LocalPort == live.LocalPort && g.AllAddrsText == live.AllAddrsText &&
		trafficBindingKey(g) == trafficBindingKey(live)
}

func (ts *fwTrafficState) portSampleProblem(g trafficPortGroup) string {
	if ts.portsErr != "" && len(ts.portsMissing) == 0 {
		return "端口数据已过期，请重新读取。"
	}
	if trafficGroupInMissing(g, ts.portsMissing) {
		return "部分绑定读取失败，请重新读取。"
	}
	live, ok := ts.portGroup(g.Key)
	if !ok || !sameTrafficPort(g, live) {
		return "原进程已结束或绑定已变化。"
	}
	if ts.adaptersErr != "" {
		return "网卡信息读取失败，请重新读取。"
	}
	return ""
}

func portAdapterChanged(ad fw.Adapter, current []fw.Adapter) bool {
	live, ok := trafficAdapterByGUID(current, ad.GUID)
	return !ok || !live.Up || live.Index != ad.Index || live.IPv6Index != ad.IPv6Index ||
		!slices.Equal(trafficUsableIPs(ad, ""), trafficUsableIPs(live, ""))
}
