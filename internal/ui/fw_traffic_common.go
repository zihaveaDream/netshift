package ui

import (
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

const (
	trafficToneNeutral = iota
	trafficToneOK
	trafficToneDanger
	trafficToneWarn
	trafficToneInfo
	trafficToneMuted
)

func trafficToneColors(tone int) (fg, bg, bd ui.Color) {
	switch tone {
	case trafficToneOK:
		return colSuccess, colSuccessBg, colSuccessBorder
	case trafficToneDanger:
		return colDanger, colDangerBg, colDangerBorder
	case trafficToneWarn:
		return colWarn, colWarnBg, colWarnBorder
	case trafficToneInfo:
		return colAccent, colAccentSoft, colBorder
	case trafficToneMuted:
		return colTextMuted, colSurfaceSubtle, colBorderSoft
	default:
		return colLabel, colSurfaceSubtle, colBorder
	}
}

func trafficPill(c *ui.Context, text string, tone int) {
	fg, bg, bd := trafficToneColors(tone)
	pill(c, text, fg, bg, bd)
}

func trafficNormGUID(s string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(s), "{}"))
}

func trafficCanonGUID(s string) string {
	return trafficNormGUID(s)
}

func trafficStripZone(s string) string {
	s = strings.TrimSpace(s)
	if a, err := netip.ParseAddr(s); err == nil {
		return a.WithZone("").String()
	}
	if i := strings.LastIndexByte(s, '%'); i > 0 {
		return s[:i]
	}
	return s
}

func trafficShortTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.In(time.Local).Format("15:04:05")
}

func trafficFullTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.In(time.Local).Format("2006-01-02 15:04:05")
}

func trafficDirLabel(d string) string {
	switch d {
	case fw.Inbound:
		return "入站"
	case fw.Outbound:
		return "出站"
	default:
		return "未知"
	}
}

func trafficDirSymbol(d string) string {
	switch d {
	case fw.Inbound:
		return "↙ 入站"
	case fw.Outbound:
		return "↗ 出站"
	default:
		return "? 未知"
	}
}

func trafficResultLabel(r string) string {
	switch r {
	case fw.TrafficEstablished:
		return "已建立"
	case fw.Allow:
		return "允许"
	case fw.Block:
		return "阻止"
	default:
		return "未知"
	}
}

// trafficNICOptions 返回以标签到规范化 GUID 映射的网卡下拉项；重名网卡附 GUID 尾段区分。
func trafficNICOptions(ads []fw.Adapter) (labels []string, guidByLabel map[string]string) {
	guidByLabel = map[string]string{"全部网卡": ""}
	labels = []string{"全部网卡"}
	used := map[string]bool{"全部网卡": true}
	for _, ad := range ads {
		label := fwAdapterDisplayName(ad, ads)
		for used[label] {
			label += "*"
		}
		used[label] = true
		labels = append(labels, label)
		guidByLabel[label] = trafficCanonGUID(ad.GUID)
	}
	return labels, guidByLabel
}

func trafficNICSelect(c *ui.Context, v *fwViewState, ads []fw.Adapter, width float32) {
	labels, guidByLabel := trafficNICOptions(ads)
	curGUID := trafficNormGUID(v.Filters["nicGUID"])
	curLabel := labels[0]
	if curGUID != "" {
		curLabel = ""
		for label, g := range guidByLabel {
			if trafficNormGUID(g) == curGUID {
				curLabel = label
				break
			}
		}
	}
	if curLabel == "" {
		curLabel = "原网卡已断开"
		labels = append(labels, curLabel)
		guidByLabel[curLabel] = curGUID
	}
	sel := nsTooltip(c, ui.Select(c, &curLabel, labels).Width(width).MinWidth(0).PaddingX(8).Height(rowH-2).FontSize(bodySize).Shrink(0).
		Label("网卡筛选"), "仅列出已连接且有地址的网卡，包括虚拟网卡")
	if sel.Changed() {
		if g := guidByLabel[curLabel]; g != "" {
			v.Filters["nicGUID"] = trafficNormGUID(g)
		} else {
			delete(v.Filters, "nicGUID")
		}
		v.ResetScroll()
	}
}

func trafficOptionSelect(c *ui.Context, v *fwViewState, key, def string, options []string, width float32) {
	cur := v.Filters[key]
	found := false
	for _, opt := range options {
		if opt == cur {
			found = true
			break
		}
	}
	if !found {
		cur = def
	}
	sel := ui.Select(c, &cur, options).Width(max(width, bodySize*4+52)).MinWidth(0).PaddingX(8).Height(rowH - 2).FontSize(bodySize).Shrink(0).Label(def)
	if sel.Changed() {
		if cur == def {
			delete(v.Filters, key)
		} else {
			v.Filters[key] = cur
		}
		v.ResetScroll()
	}
}

func trafficPID(pid uint32) string {
	if pid == 0 {
		return "未知"
	}
	return fmt.Sprint(pid)
}

// 端点整体换行，避免长 IPv6 地址把端口的最后一两位挤到下一行。
func trafficEndpointKV(c *ui.Context, label, addr string, port uint16) {
	endpoint := fw.FormatTrafficEndpoint(addr, port)
	ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Text(c, label).Width(112).Shrink(0).FontSize(hintSize).TextColor(colLabel).FontWeight(weightMedium)
		ui.Text(c, endpoint).Font(monoFont).FontSize(bodySize).FontFeatures("tnum").TextColor(colText).
			SingleLine().Shrink(0)
	})
}

func trafficKV(c *ui.Context, label, val string) {
	ui.Row(c).Gap(10).AlignItems(ui.Start).Children(func() {
		ui.Text(c, label).Width(108).Shrink(0).FontSize(hintSize).TextColor(colLabel).FontWeight(weightMedium).Wrap()
		value := ui.Text(c, val).Grow(1).MinWidth(0).FontSize(bodySize).TextColor(colText).FontFeatures("tnum").Wrap()
		switch label {
		case "本机", "对端", "本地地址", "远端地址", "监听地址", "网卡地址", "端口", "进程 ID", "PID / 启动时间", "源端点", "目的端点", "本地端点", "远端端点", "开始记录", "最早保留", "采样时间", "源与目的", "IPv4", "IPv6":
			value.Font(monoFont)
		}
	})
}

func trafficProfileForAdapter(ad *fw.Adapter, p fw.Policy) string {
	if ad != nil && len(ad.Profiles) > 0 {
		return strings.Join(ad.Profiles, ",")
	}
	guid := trafficNormGUID(adGUIDOrEmpty(ad))
	var names []string
	for _, prof := range p.Profiles {
		if !prof.Active {
			continue
		}
		if guid != "" && trafficContainsNormGUID(prof.Interfaces, guid) {
			names = append(names, prof.Name)
		}
	}
	return strings.Join(names, ",")
}

// trafficFlowProfileName 返回单一确定的活动配置文件名；多配置文件时留空由
// fw.Analyze 按 InterfaceGUID 自行展开候选配置文件，避免拼接字符串导致规则不匹配。
func trafficFlowProfileName(ad *fw.Adapter) string {
	if ad != nil && len(ad.Profiles) == 1 {
		return strings.TrimSpace(ad.Profiles[0])
	}
	return ""
}

func adGUIDOrEmpty(ad *fw.Adapter) string {
	if ad == nil {
		return ""
	}
	return ad.GUID
}

func trafficContainsFold(list []string, want string) bool {
	for _, s := range list {
		if strings.EqualFold(strings.TrimSpace(s), want) {
			return true
		}
	}
	return false
}

func trafficContainsNormGUID(list []string, guid string) bool {
	for _, s := range list {
		if trafficNormGUID(s) == guid {
			return true
		}
	}
	return false
}

func trafficAdapterHasAddr(ad fw.Adapter, ip string) bool {
	ip = trafficStripZone(ip)
	for _, s := range ad.Addresses {
		if trafficStripZone(s) == ip {
			return true
		}
	}
	return false
}

func trafficAdapterFamilyIPs(ad fw.Adapter, family string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, s := range ad.Addresses {
		a, err := netip.ParseAddr(trafficStripZone(s))
		if err != nil {
			continue
		}
		if (family == fw.IPv4 && a.Is4()) || (family == fw.IPv6 && a.Is6()) {
			v := a.WithZone("").String()
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}
