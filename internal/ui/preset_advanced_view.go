package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
)

// presetCounts is the count line under the basic form: how many addresses,
// gateways and DNS servers the draft holds, how many of them are beyond what
// the form shows — the first address, the first gateway and the first two
// DNS servers — and what the draft does with the interface metric, which is
// a different thing from the gateway metrics in the gateway list.
func (a *App) presetCounts() string {
	return fmt.Sprintf("高级列表：%s  %s  %s  接口跃点 %s",
		countRows("IP", a.Pre.IPs, 1), countRows("网关", a.Pre.GWs, 1), countRows("DNS", a.Pre.DNS, 2), a.presetMetricLabel())
}

// presetMetricLabel names the draft's interface metric choice.
func (a *App) presetMetricLabel() string {
	switch a.Pre.Draft.InterfaceMetric.Effective() {
	case model.ModeAuto:
		return "自动"
	case model.ModeManual:
		if v, err := strconv.Atoi(strings.TrimSpace(a.Pre.MetricValue)); err == nil {
			return strconv.Itoa(v)
		}
		return "手动（未填）"
	}
	return "不改"
}

// countRows is "N 个 noun", with "（附加 M）" when more than shown are set.
func countRows(noun string, rows []AddressRow, shown int) string {
	n := 0
	for _, r := range rows {
		if strings.TrimSpace(r.Value) != "" {
			n++
		}
	}
	s := fmt.Sprintf("%d 个 %s", n, noun)
	if extra := n - shown; extra > 0 {
		s += fmt.Sprintf("（附加 %d）", extra)
	}
	return s
}

// presetListsToggleLabel is the button that expands and collapses the lists.
func (a *App) presetListsToggleLabel() string {
	if a.Pre.ListsOpen {
		return nsLabel("收起高级列表", "Hide advanced lists")
	}
	return nsLabel("编辑高级列表", "Edit advanced lists")
}

// presetListCols 按可用宽度缩放高级列表列宽，保证窄窗口和英文下字段与操作列仍能排下。
func presetListCols(width float32) (ip, mask, gw, dns float32) {
	ip, mask, gw, dns = colIP, colMask, colGW, colDNS
	if !(width > 0) {
		return
	}
	controls := float32(2*listMoveW+listDeleteW) + 5*rowGap
	avail := width - controls - 4
	if avail <= 0 {
		return
	}
	if half := avail / 2; half < ip {
		ip, mask = half, half
	}
	if gwAvail := avail - colMetric; gwAvail < gw {
		gw = max(float32(96), gwAvail)
	}
	if dnsAvail := width - float32(2*listMoveW+listDeleteW) - 4*rowGap - 4; dnsAvail < dns {
		dns = max(float32(140), dnsAvail)
	}
	return
}

// togglePresetLists expands or collapses the advanced lists. Opening them
// first writes the form into the first rows, so the lists start from what
// the form shows (the same rule as a save).
func (a *App) togglePresetLists() {
	if a.Pre.ListsOpen {
		a.Pre.ListsOpen = false
		return
	}
	if a.Pre.Edit.Mode != 0 {
		a.pushAddress()
		a.pushGateway()
	}
	a.pushDNS()
	a.Pre.ListsOpen = true
}

// presetLists draws the editor's advanced lists: every address, gateway and
// DNS server of the draft on its own tab, the first of each being the entry
// the basic form shows, and above them the draft's interface metric choice —
// apart from the gateway metrics, which sit in the gateway list. Typing in
// that first row moves the form and typing in the form moves the row, as
// they are the same entry; the rows after it are the profile's additional
// entries, kept by every save.
func (a *App) presetLists(c *ui.Context, width float32) {
	if a.Pre.ListsTab != a.Pre.ListsLastTab {
		a.Pre.ListsDraft = AddressRow{}
		a.Pre.ListsLastTab = a.Pre.ListsTab
	}
	innerW := width
	if !(innerW > 0) {
		innerW = 480
	}
	g := networkFormGrid(innerW)
	metricLabels := []string{nsLabel("不改", "Keep"), nsLabel("自动", "Auto"), nsLabel("手动", "Manual")}
	metricActive := 0
	switch a.Pre.Draft.InterfaceMetric.Effective() {
	case model.ModeAuto:
		metricActive = 1
	case model.ModeManual:
		metricActive = 2
	}
	ui.Row(c).MinHeight(rowH).Gap(g.gap).AlignItems(ui.Center).Children(func() {
		metricLabel := nsLabel("接口跃点：", "Interface metric:")
		nsTooltip(c, ui.Text(c, metricLabel).Width(g.label).Shrink(0).FontSize(bodySize).FontWeight(weightMedium).
			TextColor(colLabel).SingleLine().Ellipsis("…"), metricLabel)
		netEditorSegment(c, strings.TrimRight(metricLabel, ":："), metricLabels, metricActive, bodySize, rowH, false, presetSegmentWidth(metricLabels, bodySize), func(i int) {
			switch i {
			case 0:
				a.Pre.Draft.InterfaceMetric.Mode = model.ModeKeep
			case 1:
				a.Pre.Draft.InterfaceMetric.Mode = model.ModeAuto
			case 2:
				a.Pre.Draft.InterfaceMetric.Mode = model.ModeManual
			}
		})
		inlineField(c, &a.Pre.MetricValue, 72, rowH-2, bodySize).
			Disabled(a.Pre.Draft.InterfaceMetric.Mode != model.ModeManual).Placeholder("1..9999")
		nsHelp(c, nsLabel("接口跃点", "Interface metric"), nsLabel(
			"接口跃点只影响网卡自身优先级；与网关列表里的跃点数不是同一项。",
			"The interface metric sets the adapter's own priority; it is separate from the gateway metrics in the gateway list."))
	})
	ui.Tabs(c, &a.Pre.ListsTab,
		nsLabel("IP 地址", "IP addresses"), nsLabel("网关地址", "Gateways"), nsLabel("DNS 服务器", "DNS servers")).
		Height(34).FontSize(bodySize)
	ui.Column(c).Gap(rowGap).Children(func() {
		switch a.Pre.ListsTab {
		case 0:
			a.presetIPRows(c, innerW)
		case 1:
			a.presetGatewayRows(c, innerW)
		default:
			a.presetDNSRows(c, innerW)
		}
	})
}

func (a *App) presetIPRows(c *ui.Context, width float32) {
	ipW, maskW, _, _ := presetListCols(width)
	ui.Row(c).Height(24).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		ui.Text(c, nsLabel("地址", "Address")).Width(ipW).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
		ui.Text(c, nsLabel("掩码", "Mask")).Width(maskW).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
		ui.Spacer(c).Grow(1)
		nsHelp(c, nsLabel("IP 列表", "IP list"), nsLabel(
			"第 1 行就是上方的「IP 地址 / 子网掩码」；其余为附加地址，保存时全部保留。",
			"Row 1 mirrors the IP address / subnet mask above; the rest are extra addresses and all are kept when saving."))
	})
	total := len(a.Pre.IPs)
	for i := range a.Pre.IPs {
		i := i
		listRow(c, fmt.Sprintf("preset-ip-row-%d", i), i, total, func() {
			if inlineField(c, &a.Pre.IPs[i].Value, ipW, rowH-4, bodySize).Placeholder("192.168.1.10").Changed() && i == 0 {
				a.pullFirstToForm()
			}
			if inlineField(c, &a.Pre.IPs[i].Mask, maskW, rowH-4, bodySize).Placeholder("255.255.255.0").Changed() && i == 0 {
				a.pullFirstToForm()
			}
		},
			func() { a.moveRow(a.Pre.IPs, i, -1); a.pullFirstToForm() },
			func() { a.moveRow(a.Pre.IPs, i, +1); a.pullFirstToForm() },
			func() { a.Pre.IPs = append(a.Pre.IPs[:i], a.Pre.IPs[i+1:]...); a.pullFirstToForm() },
		)
		if i < len(a.Pre.IPs) {
			if row := a.Pre.IPs[i]; row.Value != "" {
				if err := model.ValidateIPv4(row.Value); err != nil {
					note(c, err.Error())
				} else if err := model.ValidateMask(row.Mask); err != nil {
					note(c, err.Error())
				}
			}
		}
	}
	ui.Divider(c)
	ui.Row(c).MinHeight(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		inlineField(c, &a.Pre.ListsDraft.Value, ipW, rowH-2, bodySize).Placeholder(nsLabel("新增 IP 地址", "New IP address"))
		inlineField(c, &a.Pre.ListsDraft.Mask, maskW, rowH-2, bodySize).Placeholder("255.255.255.0")
		listAddButton(c, a.addPresetIP)
	})
}

// addPresetIP appends the add row's address to the draft.
func (a *App) addPresetIP() {
	ip := strings.TrimSpace(a.Pre.ListsDraft.Value)
	if ip == "" {
		a.setStatus("✗ 请先填写 IP 地址")
		return
	}
	if err := model.ValidateIPv4(ip); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	mask := strings.TrimSpace(a.Pre.ListsDraft.Mask)
	if mask == "" {
		mask = "255.255.255.0"
	}
	if err := model.ValidateMask(mask); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	a.Pre.IPs = append(a.Pre.IPs, AddressRow{Value: ip, Mask: mask})
	a.Pre.ListsDraft = AddressRow{}
	a.pullFirstToForm()
	a.setStatus("✓ 已添加 IP " + ip)
}

func (a *App) presetGatewayRows(c *ui.Context, width float32) {
	_, _, gwW, _ := presetListCols(width)
	ui.Row(c).Height(24).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		ui.Text(c, nsLabel("网关", "Gateway")).Width(gwW).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
		ui.Text(c, nsLabel("跃点数", "Metric")).Width(colMetric).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
		ui.Spacer(c).Grow(1)
		nsHelp(c, nsLabel("网关列表", "Gateway list"), nsLabel(
			"第 1 行就是上方的「默认网关」；跃点数留空表示由系统决定，其余为附加网关。",
			"Row 1 mirrors the default gateway above; a blank metric is chosen by the system and the rest are extra gateways."))
	})
	total := len(a.Pre.GWs)
	for i := range a.Pre.GWs {
		i := i
		listRow(c, fmt.Sprintf("preset-gw-row-%d", i), i, total, func() {
			if inlineField(c, &a.Pre.GWs[i].Value, gwW, rowH-4, bodySize).Placeholder("192.168.1.1").Changed() && i == 0 {
				a.pullFirstToForm()
			}
			inlineField(c, &a.Pre.GWs[i].Metric, colMetric, rowH-4, bodySize).Placeholder(nsLabel("自动", "Auto"))
		},
			func() { a.moveRow(a.Pre.GWs, i, -1); a.pullFirstToForm() },
			func() { a.moveRow(a.Pre.GWs, i, +1); a.pullFirstToForm() },
			func() { a.Pre.GWs = append(a.Pre.GWs[:i], a.Pre.GWs[i+1:]...); a.pullFirstToForm() },
		)
		if i < len(a.Pre.GWs) {
			if row := a.Pre.GWs[i]; row.Value != "" {
				if err := model.ValidateIPv4(row.Value); err != nil {
					note(c, err.Error())
				} else if ms := strings.TrimSpace(row.Metric); ms != "" {
					if _, err := parseMetricText(ms, row.Value); err != nil {
						note(c, err.Error())
					}
				}
			}
		}
	}
	ui.Divider(c)
	ui.Row(c).MinHeight(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		inlineField(c, &a.Pre.ListsDraft.Value, gwW, rowH-2, bodySize).Placeholder(nsLabel("新增网关地址", "New gateway"))
		inlineField(c, &a.Pre.ListsDraft.Metric, colMetric, rowH-2, bodySize).Placeholder(nsLabel("跃点", "Metric"))
		listAddButton(c, a.addPresetGateway)
	})
}

// addPresetGateway appends the add row's gateway to the draft.
func (a *App) addPresetGateway() {
	gw := strings.TrimSpace(a.Pre.ListsDraft.Value)
	if gw == "" {
		a.setStatus("✗ 请先填写网关地址")
		return
	}
	if err := model.ValidateIPv4(gw); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	metric := strings.TrimSpace(a.Pre.ListsDraft.Metric)
	if _, err := parseMetricText(metric, gw); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	a.Pre.GWs = append(a.Pre.GWs, AddressRow{Value: gw, Metric: metric})
	a.Pre.ListsDraft = AddressRow{}
	a.pullFirstToForm()
	a.setStatus("✓ 已添加网关 " + gw)
}

func (a *App) presetDNSRows(c *ui.Context, width float32) {
	_, _, _, dnsW := presetListCols(width)
	ui.Row(c).Height(24).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "DNS").Width(dnsW).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
		ui.Spacer(c).Grow(1)
		nsHelp(c, nsLabel("DNS 列表", "DNS list"), nsLabel(
			"前 2 行就是上方的「首选 / 备用 DNS」；其余为附加 DNS，按顺序写入。",
			"Rows 1–2 mirror the primary / secondary DNS above; the rest are extra servers written in order."))
	})
	total := len(a.Pre.DNS)
	for i := range a.Pre.DNS {
		i := i
		listRow(c, fmt.Sprintf("preset-dns-row-%d", i), i, total, func() {
			if inlineField(c, &a.Pre.DNS[i].Value, dnsW, rowH-4, bodySize).Placeholder("8.8.8.8").Changed() && i < 2 {
				a.pullFirstToForm()
			}
		},
			func() { a.moveRow(a.Pre.DNS, i, -1); a.pullFirstToForm() },
			func() { a.moveRow(a.Pre.DNS, i, +1); a.pullFirstToForm() },
			func() { a.Pre.DNS = append(a.Pre.DNS[:i], a.Pre.DNS[i+1:]...); a.pullFirstToForm() },
		)
		if i < len(a.Pre.DNS) {
			if row := a.Pre.DNS[i]; row.Value != "" {
				if err := model.ValidateIPv4(row.Value); err != nil {
					note(c, err.Error())
				}
			}
		}
	}
	ui.Divider(c)
	ui.Row(c).MinHeight(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		inlineField(c, &a.Pre.ListsDraft.Value, dnsW, rowH-2, bodySize).Placeholder(nsLabel("新增 DNS 服务器", "New DNS server"))
		listAddButton(c, a.addPresetDNS)
	})
}

// addPresetDNS appends the add row's server to the draft.
func (a *App) addPresetDNS() {
	d := strings.TrimSpace(a.Pre.ListsDraft.Value)
	if d == "" {
		a.setStatus("✗ 请先填写 DNS 服务器")
		return
	}
	if err := model.ValidateIPv4(d); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	a.Pre.DNS = append(a.Pre.DNS, AddressRow{Value: d})
	a.Pre.ListsDraft = AddressRow{}
	a.pullFirstToForm()
	a.setStatus("✓ 已添加 DNS " + d)
}
