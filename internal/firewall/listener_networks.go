package firewall

import (
	"net/netip"
	"slices"
)

const listenerExcludedInterface = "接口被当前防火墙配置文件排除"

// 网络目录提供的只读补充证据。compare 表示只知道各网络的适用范围，未确认实际类别。
type listenerNetwork struct {
	names         []string
	note, problem string
	compare       bool
}

// 直连入站取自生效配置。出站动作和持久配置副本缺失时，仅在实际入站值
// 已由系统返回的情况下继续判定；编辑和预览仍检查完整策略。
func listenerProfileGap(profile *Profile) string {
	for _, field := range profile.Missing {
		if field == "DefaultOutboundAction" {
			continue
		}
		if field == "PersistentStore 配置文件" && profile.Local["effective.Enabled"] != "" &&
			profile.Local["effective.DefaultInbound"] == profile.DefaultInbound {
			continue
		}
		return field
	}
	if profile.Enabled && profile.DefaultInbound != Allow && profile.DefaultInbound != Block {
		return "DefaultInboundAction"
	}
	return ""
}

func (p Policy) listenerScope(ad Adapter) listenerNetwork {
	scope := listenerNetwork{names: ad.Profiles}
	if len(ad.Profiles) == 0 {
		var ok bool
		scope, ok = p.listenerNetworks[normGUID(ad.GUID)]
		if !ok || p.Version == "" {
			return listenerNetwork{note: "Windows 未返回这张网卡的网络类型。"}
		}
	}
	for _, name := range scope.names {
		profile := profileByName(p, name)
		if profile == nil {
			return listenerNetwork{problem: "未能读取" + networkProfileLabel(name) + "网络配置"}
		}
		if gap := listenerProfileGap(profile); gap != "" {
			return listenerNetwork{problem: networkProfileLabel(name) + "网络缺少配置：" + gap}
		}
	}
	return scope
}

// ListenerNetworkStatus 分开返回网卡归属说明和读取错误，供端口提示与页脚共用。
func (p Policy) ListenerNetworkStatus(ad Adapter) (note, problem string) {
	if ad.Problem == listenerExcludedInterface {
		return "当前防火墙配置已排除这张网卡。", ""
	}
	if ad.Problem != "" || !p.HasListenerPolicy() {
		return "", ad.Problem
	}
	scope := p.listenerScope(ad)
	return scope.note, scope.problem
}

// ListenerProfileResult 是在指定网络条件下的判断，不能作为实际流量或变更操作的依据。
type ListenerProfileResult struct {
	Name, DefaultInbound string
	Verdict              Verdict
	Sources              []string
}

// CompareNetworks 只复用本次监听索引与生效规则，不改变策略、网卡归属或任一规则。
// 仅在具备三类网络的适用范围证据时，才能逐个代入未激活的配置文件。
func (i *ListenerIndex) CompareNetworks(ad Adapter, f Flow) ([]ListenerProfileResult, string) {
	p := i.policy
	key := normGUID(ad.GUID)
	proto := normProto(f.Protocol)
	if !directListener(f) || proto != TCP && proto != UDP || key == "" || key != normGUID(f.InterfaceGUID) ||
		!ad.Up || ad.Problem != "" || p.ActiveRules == nil || len(p.Missing) != 0 {
		return nil, "缺少核对入站权限的必要条件。"
	}
	scope := p.listenerScope(ad)
	if scope.problem != "" {
		return nil, scope.problem
	}
	names, note := scope.names, scope.note
	if len(names) == 0 {
		return nil, note
	}
	ip, err := netip.ParseAddr(f.LocalAddr)
	if err != nil || !ip.IsGlobalUnicast() && !ip.IsLinkLocalUnicast() || ip.Is4() != (f.Family == IPv4) {
		return nil, "监听地址尚未确定。"
	}
	matches := func(raw string) bool {
		addr, err := netip.ParseAddr(raw)
		return err == nil && addr.WithZone("") == ip.WithZone("")
	}
	current := false
	for _, sample := range p.Adapters {
		if normGUID(sample.GUID) != key {
			continue
		}
		if current || !sample.Up || sample.Problem != "" || sample.Index != ad.Index || sample.IPv6Index != ad.IPv6Index ||
			!slices.Equal(sample.Profiles, ad.Profiles) || !slices.ContainsFunc(sample.Addresses, matches) {
			return nil, "网卡标识、地址或网络类型已变化，请重新读取。"
		}
		current = true
	}
	if !current || !slices.ContainsFunc(ad.Addresses, matches) {
		return nil, "当前网卡地址与策略采样不一致，请重新读取。"
	}
	if scope.compare && !slices.Equal(names, []string{Domain, Private, Public}) {
		return nil, note + "缺少完整的网络适用范围。"
	}
	if len(ad.Profiles) > 1 {
		note = "这张网卡同时关联多个网络。"
	}
	// 仅复制策略头、网卡和单个配置。规则条件保留原网卡、地址、端口、程序等限制。
	candidates := i.candidates(f, proto)
	view := p
	view.Adapters = []Adapter{ad}
	view.Profiles = make([]Profile, 1)
	rows := make([]ListenerProfileResult, 0, len(names))
	for _, name := range names {
		pr := profileByName(p, name)
		if pr == nil || !scope.compare && !pr.Active {
			return nil, note + "网络类型与当前启用的策略不一致。"
		}
		if pr.Enabled && !pr.MergeLocal {
			return nil, note + networkProfileLabel(name) + "网络限制本地规则合并，缺少逐条生效依据。"
		}
		view.Profiles[0] = *pr
		view.Profiles[0].Active = true
		view.Adapters[0].Profiles = []string{name}
		f.Profile = name
		var sources []string
		v := candidates.analyze(view, f, &sources)
		if v.Summary != VerdictOnlyIP {
			sources = nil
		}
		rows = append(rows, ListenerProfileResult{Name: name, DefaultInbound: pr.DefaultInbound, Verdict: v, Sources: sources})
	}
	return rows, note
}
