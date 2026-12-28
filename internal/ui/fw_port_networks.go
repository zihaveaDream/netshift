package ui

import (
	"slices"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// 每个网络只保留展示所需的摘要和完整来源，不把假设条件下的规则标成实际命中。
type portNetworkResult struct {
	name, label, rule string
	tone              int
	sources           []fw.AddressRange
}

func portNetworkRows(c *ui.Context, rows []portNetworkResult, expanded bool) {
	for _, row := range rows {
		text := row.label
		if len(row.sources) > 0 {
			limit := 2
			if expanded {
				limit = len(row.sources)
			}
			text += "（" + portSourceSummary(row.sources, limit) + "）"
		} else if expanded && row.rule != "" {
			text += "（规则：" + row.rule + "）"
		}
		trafficKV(c, row.name, text)
	}
}

func comparablePortSources(f trafficFamilyVerdict) bool {
	if f.Status != fw.VerdictOnlyIP {
		return true
	}
	return len(f.sources) > 0 && !slices.ContainsFunc(f.sources, func(span fw.AddressRange) bool {
		return !span.First.IsValid() || !span.Last.IsValid() || span.First.Is4() != (f.Family == fw.IPv4) ||
			span.First.Zone() != "" || span.Last.Zone() != ""
	})
}

// 按同一监听地址逐个网络核对，既比较动作及其依据，也比较未截断的来源区间。
func comparePortNetworks(g trafficPortGroup, ad fw.Adapter, flow fw.Flow, out trafficFamilyVerdict, index *fw.ListenerIndex) trafficFamilyVerdict {
	rows, note := index.CompareNetworks(ad, flow)
	var first trafficFamilyVerdict
	var networks []portNetworkResult
	var different, sourceDiff, uncertain, invalidSource bool
	for _, row := range rows {
		item := out
		item.DefaultInbound = row.DefaultInbound
		item = trafficAddressResult(item, row.Verdict, row.Sources)
		if item.ReadFailed {
			out.Status, out.ReadFailed = fw.VerdictUnknown, true
			out.Reason = fwRuleProfileShort(row.Name) + "网络：" + item.Reason
			return out
		}
		label, tone := trafficFamilyLabel(g, item, row.Name)
		result := portNetworkResult{name: fwRuleProfileShort(row.Name) + "网络", label: label, tone: tone, sources: item.sources}
		for _, rel := range item.Verdict.Related {
			if rel.Category == fw.RelApplicable && actionText(rel.Rule.Action) == item.Status {
				result.rule = firstNonEmptyUI(rel.Rule.Name, rel.Rule.ID.Name)
				break
			}
		}
		if len(networks) == 0 {
			first = item
		} else {
			different = different || networks[0].label != label
			sourceDiff = sourceDiff || !samePortSources(first, item)
		}
		if !comparablePortSources(item) {
			invalidSource = true
			result.label = "来源范围未核实"
		}
		uncertain = uncertain || !item.PolicyOK && item.Status != fw.VerdictProtOff
		networks = append(networks, result)
	}
	if len(rows) == 1 && !invalidSource {
		// Windows 按 GUID 明确提供了唯一的活动网络类型。
		first.networkNote = note + "适用" + networks[0].name + "。"
		return first
	}
	switch {
	case len(rows) == 0:
		// 没有可验证的配置范围时，保留采集端返回的具体原因。
	case invalidSource:
		note += "规则中的来源范围未能按当前地址族核实。"
	case sourceDiff:
		note += "不同网络允许的来源 IP 或网段不同。"
	case different:
		note += "不同网络的入站判定有差异。"
	case uncertain:
		note += "部分网络还需结合具体连接条件判断。"
	default:
		note += "各网络的入站策略判定一致。"
		first.networkNote, first.networks = note, networks
		first.Reason, first.Verdict.Reason = note, note
		first.Verdict.Related = nil
		if first.Status != fw.VerdictOnlyIP {
			first.Restrict, first.Sub = "", note
		}
		for _, row := range rows[1:] {
			if row.DefaultInbound != first.DefaultInbound {
				first.DefaultInbound = ""
			}
		}
		return first
	}
	return portNetworkUnclear(out, note, networks)
}

func portNetworkUnclear(out trafficFamilyVerdict, note string, networks []portNetworkResult) trafficFamilyVerdict {
	out.networkNote, out.networks = note, networks
	out.Reason, out.Status = note, fw.VerdictUnknown
	out.Verdict = fw.Verdict{Summary: fw.VerdictUnknown, Unknown: true, Reason: note}
	return out
}
