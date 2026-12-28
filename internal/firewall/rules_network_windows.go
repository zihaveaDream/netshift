//go:build windows

package firewall

import (
	"context"
	"fmt"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	rulesCLSIDNetworkList = rulesMustGUID("DCB00C01-570F-4A9B-8D69-199FDBA5723B")
	rulesIIDNetworkList   = rulesMustGUID("DCB00000-570F-4A9B-8D69-199FDBA5723B")
)

// 首屏和完整策略共用同一份按网卡 GUID 读取的网络类型。失败时不发布半份目录。
func rulesNetworkList(ctx context.Context) (map[string][]string, error) {
	categories := make(map[string][]string)
	err := rulesCOMTask(ctx, func() error {
		manager, err := rulesCoCreate(&rulesCLSIDNetworkList, &rulesIIDNetworkList)
		if err != nil {
			return err
		}
		defer rulesComRelease(manager)
		var enum unsafe.Pointer
		hr := rulesComCall(manager, 9, uintptr(unsafe.Pointer(&enum))) // GetNetworkConnections
		if int32(hr) < 0 || enum == nil {
			return rulesHResultErr("打开网络连接目录", hr)
		}
		defer rulesComRelease(enum)
		for n := 0; ; n++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			if n == 4096 {
				return fmt.Errorf("网络连接数量超出预判范围")
			}
			var conn unsafe.Pointer
			var got uint32
			hr = rulesComCall(enum, 8, 1, uintptr(unsafe.Pointer(&conn)), uintptr(unsafe.Pointer(&got))) // Next
			if int32(hr) < 0 {
				return rulesHResultErr("枚举网络连接", hr)
			}
			if got == 0 {
				break
			}
			guid, category, err := rulesNetworkCategory(conn)
			rulesComRelease(conn)
			if err != nil {
				return err
			}
			if guid != "" {
				categories[guid] = append(categories[guid], category)
			}
		}
		return nil
	}, false)
	if err != nil {
		return nil, err
	}
	return categories, nil
}

func rulesCatalogProfiles(ctx context.Context, adapters []Adapter, categories map[string][]string) ([]Profile, []Adapter, error) {
	ads := append([]Adapter(nil), adapters...)
	var profiles []Profile
	err := rulesCOMTask(ctx, func() error {
		pol, err := rulesCoCreate(&rulesCLSIDFwPolicy2, &rulesIIDFwPolicy2)
		if err != nil {
			return err
		}
		defer rulesComRelease(pol)
		var gaps []string
		profiles = rulesEffectiveProfiles(pol, ads, nil, &gaps)
		if len(gaps) > 0 {
			return fmt.Errorf("生效配置读取不完整：%s", gaps[0])
		}
		rulesBindProfiles(profiles, ads, func(ad *Adapter, name string) bool {
			return containsString(categories[rulesNormalizeGUID(ad.GUID)], name)
		})
		return nil
	}, false)
	if err != nil {
		return nil, nil, err
	}
	return profiles, ads, nil
}

// 接口及方法顺序见 Windows SDK netlistmgr.h。
func rulesNetworkCategory(conn unsafe.Pointer) (string, string, error) {
	var connected int16
	if hr := rulesComCall(conn, 9, uintptr(unsafe.Pointer(&connected))); int32(hr) < 0 {
		return "", "", rulesHResultErr("读取网络连接状态", hr)
	}
	if connected == 0 {
		return "", "", nil
	}
	var id windows.GUID
	if hr := rulesComCall(conn, 12, uintptr(unsafe.Pointer(&id))); int32(hr) < 0 {
		return "", "", rulesHResultErr("读取网络连接的网卡标识", hr)
	}
	var network unsafe.Pointer
	if hr := rulesComCall(conn, 7, uintptr(unsafe.Pointer(&network))); int32(hr) < 0 || network == nil {
		return "", "", rulesHResultErr("读取连接所属网络", hr)
	}
	defer rulesComRelease(network)
	var category uint32
	if hr := rulesComCall(network, 18, uintptr(unsafe.Pointer(&category))); int32(hr) < 0 {
		return "", "", rulesHResultErr("读取网络类别", hr)
	}
	if category > 2 {
		return "", "", fmt.Errorf("未知的网络类别 %d", category)
	}
	return rulesNormalizeGUID(id.String()), [...]string{Public, Private, Domain}[category], nil
}

// MIB_IF_ROW2 的 EndPointInterface 解释网络标识为何可能缺失，不决定防火墙类别。
func rulesEndpointInterface(ad Adapter) (bool, error) {
	idx := ad.Index
	if idx == 0 {
		idx = ad.IPv6Index
	}
	if idx <= 0 || !rulesIsGUIDText(ad.GUID) {
		return false, fmt.Errorf("缺少网卡标识或接口索引")
	}
	row := windows.MibIfRow2{InterfaceIndex: uint32(idx)}
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &row); err != nil {
		return false, err
	}
	if row.OperStatus != windows.IfOperStatusUp || int(row.InterfaceIndex) != idx || normGUID(row.InterfaceGuid.String()) != normGUID(ad.GUID) {
		return false, fmt.Errorf("网卡连接状态或接口标识已变化")
	}
	const endpointInterface = 1 << 7
	return row.InterfaceAndOperStatusFlags&endpointInterface != 0, nil
}

// 完整读取先保存各配置文件的适用范围，再由 rulesBindProfiles 把 Interfaces
// 收窄为实际活动接口。禁止用其他网卡的活动类型补全未分配类型的网卡。
func rulesAttachAdapterProfiles(p *Policy, wmi rulesConnectionProfiles, nlm map[string][]string, nlmErr error, check func(Adapter) (bool, error)) {
	p.listenerNetworks = make(map[string]listenerNetwork)
	matches := func(ad *Adapter, name string) bool {
		return wmi.categories[ad.Index][name] || wmi.categories[ad.IPv6Index][name]
	}
	for j := range p.Adapters {
		ad := &p.Adapters[j]
		if !ad.Up || ad.Problem != "" {
			continue
		}
		if wmi.invalid[ad.Index] || wmi.invalid[ad.IPv6Index] {
			ad.Problem = "网络类型读取失败"
			// 仍阻止依赖完整策略的写入；端口页只影响这张网卡。
			p.Missing = append(p.Missing, "网络类型读取失败："+ad.GUID)
			continue
		}
		guid := normGUID(ad.GUID)
		byGUID := nlm[rulesNormalizeGUID(ad.GUID)]
		known := len(wmi.categories[ad.Index])+len(wmi.categories[ad.IPv6Index]) > 0
		if known {
			if len(byGUID) > 0 {
				for _, name := range []string{Domain, Private, Public} {
					if matches(ad, name) != slices.Contains(byGUID, name) {
						p.listenerNetworks[guid] = listenerNetwork{note: "Windows 按网卡标识和接口索引返回的网络类型不一致。"}
						break
					}
				}
			}
			continue
		}
		if len(ad.Addresses) == 0 {
			continue
		}
		if nlmErr != nil {
			ad.Problem = "读取网卡的网络类型失败：" + nlmErr.Error()
			continue
		}
		endpoint, err := check(*ad)
		if err != nil {
			ad.Problem = "核对网卡标识失败：" + err.Error()
			continue
		}
		p.listenerNetworks[guid] = rulesListenerNetwork(*ad, p.Profiles, byGUID, endpoint)
	}
	rulesBindProfiles(p.Profiles, p.Adapters, func(ad *Adapter, name string) bool {
		_, separate := p.listenerNetworks[normGUID(ad.GUID)]
		return ad.Problem == "" && !separate && matches(ad, name)
	})
}

func rulesListenerNetwork(ad Adapter, profiles []Profile, byGUID []string, endpoint bool) listenerNetwork {
	var scope listenerNetwork
	switch {
	case len(byGUID) != 0:
		scope.note = "已按网卡标识核对 Windows 返回的网络类型。"
	case endpoint:
		scope.note = "Windows 将这张网卡标为端点，未返回网络类型。"
	default:
		scope.note = "Windows 未返回这张网卡的网络类型。"
	}
	if len(byGUID) == 0 && !slices.ContainsFunc(profiles, func(pr Profile) bool { return pr.Active }) {
		return listenerNetwork{note: scope.note + "当前没有活动网络可供核对。"}
	}
	for _, name := range []string{Domain, Private, Public} {
		if len(byGUID) != 0 && !slices.Contains(byGUID, name) {
			continue
		}
		pr := profileByName(Policy{Profiles: profiles}, name)
		if pr == nil || containsString(pr.Missing, "ExcludedInterfaces") {
			return listenerNetwork{problem: networkProfileLabel(name) + "网络的网卡适用范围读取失败"}
		}
		if len(byGUID) != 0 && !pr.Active {
			return listenerNetwork{note: "网卡网络类型和 Windows 当前启用的网络类型不一致。"}
		}
		if !containsString(pr.Interfaces, Any) && !slices.ContainsFunc(pr.Interfaces, func(id string) bool { return normGUID(id) == normGUID(ad.GUID) }) {
			return listenerNetwork{note: scope.note + networkProfileLabel(name) + "网络已排除这张网卡。"}
		}
		scope.names = append(scope.names, name)
	}
	scope.compare = len(byGUID) == 0
	return scope
}
