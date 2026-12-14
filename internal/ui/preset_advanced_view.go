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
	return fmt.Sprintf("高级列表：%s · %s · %s · 接口跃点 %s",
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
		return "收起高级列表"
	}
	return "编辑高级列表"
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
func (a *App) presetLists(c *ui.Context) {
	if a.Pre.ListsTab != a.Pre.ListsLastTab {
		a.Pre.ListsDraft = AddressRow{}
		a.Pre.ListsLastTab = a.Pre.ListsTab
	}
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "接口跃点:").Width(labelW).FontSize(bodySize).TextColor(colLabel).SingleLine()
		ui.RadioGroup(c, func() {
			ui.Radio(c, &a.Pre.Draft.InterfaceMetric.Mode, model.ModeKeep, "不改").FontSize(bodySize)
			ui.Radio(c, &a.Pre.Draft.InterfaceMetric.Mode, model.ModeAuto, "自动").FontSize(bodySize)
			ui.Radio(c, &a.Pre.Draft.InterfaceMetric.Mode, model.ModeManual, "手动").FontSize(bodySize)
		}).Row().Gap(colGap)
		inlineField(c, &a.Pre.MetricValue, 72, rowH-4, bodySize).
			Disabled(a.Pre.Draft.InterfaceMetric.Mode != model.ModeManual).Placeholder("1..9999")
	})
	ui.Tabs(c, &a.Pre.ListsTab, "IP 地址", "网关地址", "DNS 服务器").Height(34).FontSize(bodySize)
	ui.Column(c).Gap(rowGap).Children(func() {
		switch a.Pre.ListsTab {
		case 0:
			a.presetIPRows(c)
		case 1:
			a.presetGatewayRows(c)
		default:
			a.presetDNSRows(c)
		}
	})
}

func (a *App) presetIPRows(c *ui.Context) {
	hint(c, "第 1 行就是上方的「IP 地址 / 子网掩码」；其余为附加地址，保存时全部保留。")
	tableHeader(c, headerCol{"地址", colIP}, headerCol{"掩码", colMask})
	total := len(a.Pre.IPs)
	for i := range a.Pre.IPs {
		i := i
		listRow(c, fmt.Sprintf("preset-ip-row-%d", i), i, total, func() {
			if inlineField(c, &a.Pre.IPs[i].Value, colIP, rowH-4, bodySize).Placeholder("192.168.1.10").Changed() && i == 0 {
				a.pullFirstToForm()
			}
			if inlineField(c, &a.Pre.IPs[i].Mask, colMask, rowH-4, bodySize).Placeholder("255.255.255.0").Changed() && i == 0 {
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
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		inlineField(c, &a.Pre.ListsDraft.Value, colIP, rowH-2, bodySize).Placeholder("新增 IP 地址")
		inlineField(c, &a.Pre.ListsDraft.Mask, colMask, rowH-2, bodySize).Placeholder("255.255.255.0")
		button(c, "添加", 84, a.addPresetIP)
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

func (a *App) presetGatewayRows(c *ui.Context) {
	hint(c, "第 1 行就是上方的「默认网关」；跃点数留空表示由系统决定，其余为附加网关。")
	tableHeader(c, headerCol{"网关", colGW}, headerCol{"跃点数", colMetric})
	total := len(a.Pre.GWs)
	for i := range a.Pre.GWs {
		i := i
		listRow(c, fmt.Sprintf("preset-gw-row-%d", i), i, total, func() {
			if inlineField(c, &a.Pre.GWs[i].Value, colGW, rowH-4, bodySize).Placeholder("192.168.1.1").Changed() && i == 0 {
				a.pullFirstToForm()
			}
			inlineField(c, &a.Pre.GWs[i].Metric, colMetric, rowH-4, bodySize).Placeholder("自动")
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
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		inlineField(c, &a.Pre.ListsDraft.Value, colGW, rowH-2, bodySize).Placeholder("新增网关地址")
		inlineField(c, &a.Pre.ListsDraft.Metric, colMetric, rowH-2, bodySize).Placeholder("跃点")
		button(c, "添加", 84, a.addPresetGateway)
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

func (a *App) presetDNSRows(c *ui.Context) {
	hint(c, "前 2 行就是上方的「首选 / 备用 DNS」；其余为附加 DNS，按顺序写入。")
	tableHeader(c, headerCol{"DNS", colDNS})
	total := len(a.Pre.DNS)
	for i := range a.Pre.DNS {
		i := i
		listRow(c, fmt.Sprintf("preset-dns-row-%d", i), i, total, func() {
			if inlineField(c, &a.Pre.DNS[i].Value, colDNS, rowH-4, bodySize).Placeholder("8.8.8.8").Changed() && i < 2 {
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
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		inlineField(c, &a.Pre.ListsDraft.Value, colDNS, rowH-2, bodySize).Placeholder("新增 DNS 服务器")
		button(c, "添加", 84, a.addPresetDNS)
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
