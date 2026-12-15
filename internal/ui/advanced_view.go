package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// AdvancedView draws the advanced options with the same Fluent card header,
// unified footer bar and status bar used across all other windows.
func (a *App) AdvancedView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	if a.Adv.Tab != a.Adv.LastTab {
		a.Adv.Draft = AddressRow{}
		a.Adv.LastTab = a.Adv.Tab
	}
	tabTitles := []string{tr("advanced.panel.ip"), tr("advanced.panel.gateway"), tr("advanced.panel.dns"), tr("advanced.panel.other")}
	tabTitle := tabTitles[0]
	tabGlyph, tabHelp := "network", ""
	if a.Adv.Tab >= 0 && a.Adv.Tab < len(tabTitles) {
		tabTitle = tabTitles[a.Adv.Tab]
	}
	switch a.Adv.Tab {
	case 0:
		tabGlyph = "network"
		tabHelp = nsLabel("一份配置可以带多个 IP 地址，第 1 个作为主地址同步至主界面。",
			"One configuration can hold multiple IP addresses; the first one syncs to the main form.")
	case 1:
		tabGlyph = "split"
		tabHelp = nsLabel("网关与跃点数，第一个网关写入主界面；跃点数留空表示由系统决定。",
			"Gateways and metrics: the first gateway is written to the main form; an empty metric lets Windows decide.")
	case 2:
		tabGlyph = "server"
		tabHelp = nsLabel("DNS 服务器按顺序写入：第 1 个为首选，其余为备用。",
			"DNS servers are written in order: the first is preferred and the rest are alternates.")
	default:
		tabGlyph = "sliders"
	}
	ad, hasAd := a.currentAdapterOK()
	headerRight := func() {
		if hasAd {
			pill(c, ad.Name, colInfo, colInfoBg, colInfoBorder)
		}
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Column(c).Grow(1).Padding(windowPad).Gap(rowGap).Children(func() {
			ui.Tabs(c, &a.Adv.Tab, tr("advanced.tab.ip"), tr("advanced.tab.gateway"), tr("advanced.tab.dns"), tr("advanced.tab.other")).Height(34).FontSize(bodySize)
			nsSection(c, tabGlyph, tabTitle, tabHelp, headerRight, func() {
				ui.Scroll(c).Grow(1).Children(func() {
					ui.Column(c).Gap(rowGap).Children(func() {
						switch a.Adv.Tab {
						case 0:
							a.advancedIPs(c)
						case 1:
							a.advancedGateways(c)
						case 2:
							a.advancedDNS(c)
						default:
							a.advancedOther(c)
						}
					})
				})
			}).Grow(1)
		})
		footerBar(c, func() {
			ui.Spacer(c).Grow(1)
			nsHelp(c, nsLabel("应用范围", "Apply scope"), tr("advanced.hint"))
			button(c, tr("advanced.apply_page"), 148, func() { a.advancedApply(true) }).Disabled(a.busyNow() || a.Adv.Tab == 3)
			primaryButton(c, tr("common.apply"), 96, func() { a.advancedApply(false) }).Disabled(a.busyNow())
			button(c, tr("common.back"), 84, func() { a.closeWindow("advanced") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
}

func (a *App) advancedIPs(c *ui.Context) {
	tableHeader(c, headerCol{"地址", colIP}, headerCol{"掩码", colMask})
	ui.Column(c).Gap(unit).Children(func() {
		total := len(a.Adv.IPs)
		for i := range a.Adv.IPs {
			i := i
			key := fmt.Sprintf("ip-row-%d", i)
			listRow(c, key, i, total, func() {
				inlineField(c, &a.Adv.IPs[i].Value, colIP, rowH-4, bodySize).Placeholder("192.168.1.10")
				inlineField(c, &a.Adv.IPs[i].Mask, colMask, rowH-4, bodySize).Placeholder("255.255.255.0")
			},
				func() { a.moveRow(a.Adv.IPs, i, -1) },
				func() { a.moveRow(a.Adv.IPs, i, +1) },
				func() { a.Adv.IPs = append(a.Adv.IPs[:i], a.Adv.IPs[i+1:]...) },
			)
			if i < len(a.Adv.IPs) {
				row := a.Adv.IPs[i]
				if err := model.ValidateIPv4(row.Value); row.Value != "" && err != nil {
					note(c, err.Error())
				} else if err := model.ValidateMask(row.Mask); row.Mask != "" && err != nil {
					note(c, err.Error())
				}
			}
		}
	})
	ui.Divider(c)
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		inlineField(c, &a.Adv.Draft.Value, colIP, rowH-2, bodySize).Placeholder("新增 IP 地址")
		inlineField(c, &a.Adv.Draft.Mask, colMask, rowH-2, bodySize).Placeholder("255.255.255.0")
		listAddButton(c, func() {
			ip := strings.TrimSpace(a.Adv.Draft.Value)
			if ip == "" {
				a.setStatus("✗ 请先填写 IP 地址")
				return
			}
			if err := model.ValidateIPv4(ip); err != nil {
				a.setStatus("✗ " + err.Error())
				return
			}
			mask := strings.TrimSpace(a.Adv.Draft.Mask)
			if mask == "" {
				mask = "255.255.255.0"
			}
			if err := model.ValidateMask(mask); err != nil {
				a.setStatus("✗ " + err.Error())
				return
			}
			a.Adv.IPs = append(a.Adv.IPs, AddressRow{Value: ip, Mask: mask})
			a.Adv.Draft = AddressRow{}
			a.setStatus("✓ 已添加 IP " + ip)
		})
	})
}

func (a *App) advancedGateways(c *ui.Context) {
	tableHeader(c, headerCol{"网关", colGW}, headerCol{"跃点数", colMetric})
	ui.Column(c).Gap(unit).Children(func() {
		total := len(a.Adv.GWs)
		for i := range a.Adv.GWs {
			i := i
			key := fmt.Sprintf("gw-row-%d", i)
			listRow(c, key, i, total, func() {
				inlineField(c, &a.Adv.GWs[i].Value, colGW, rowH-4, bodySize).Placeholder("192.168.1.1")
				inlineField(c, &a.Adv.GWs[i].Metric, colMetric, rowH-4, bodySize).Placeholder("自动")
			},
				func() { a.moveRow(a.Adv.GWs, i, -1) },
				func() { a.moveRow(a.Adv.GWs, i, +1) },
				func() { a.Adv.GWs = append(a.Adv.GWs[:i], a.Adv.GWs[i+1:]...) },
			)
			if i < len(a.Adv.GWs) {
				row := a.Adv.GWs[i]
				if err := model.ValidateIPv4(row.Value); row.Value != "" && err != nil {
					note(c, err.Error())
				} else if ms := strings.TrimSpace(row.Metric); ms != "" {
					if m, err := strconv.Atoi(ms); err != nil || m < 0 || m > 9999 {
						note(c, "跃点数应为 0..9999 的整数："+ms)
					}
				}
			}
		}
	})
	ui.Divider(c)
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		inlineField(c, &a.Adv.Draft.Value, colGW, rowH-2, bodySize).Placeholder("新增网关地址")
		inlineField(c, &a.Adv.Draft.Metric, colMetric, rowH-2, bodySize).Placeholder("跃点")
		listAddButton(c, func() {
			gw := strings.TrimSpace(a.Adv.Draft.Value)
			if gw == "" {
				a.setStatus("✗ 请先填写网关地址")
				return
			}
			if err := model.ValidateIPv4(gw); err != nil {
				a.setStatus("✗ " + err.Error())
				return
			}
			ms := strings.TrimSpace(a.Adv.Draft.Metric)
			if ms != "" {
				if m, err := strconv.Atoi(ms); err != nil || m < 0 || m > 9999 {
					a.setStatus("✗ 跃点数应为 0..9999 的整数")
					return
				}
			}
			a.Adv.GWs = append(a.Adv.GWs, AddressRow{Value: gw, Metric: ms})
			a.Adv.Draft = AddressRow{}
			a.setStatus("✓ 已添加网关 " + gw)
		})
	})
}

func (a *App) advancedDNS(c *ui.Context) {
	mode := a.Form.DNSMode
	if !mode.IsKnown() {
		// A legacy form shows what applying it will mean (a list is manual,
		// an empty one automatic); touching a radio records an explicit mode.
		mode = (model.Profile{DNS: dnsRows(a.Adv.DNS)}).EffectiveDNSMode()
	}
	shown := mode
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		ui.RadioGroup(c, func() {
			ui.Radio(c, &mode, model.ModeAuto, "自动获取 DNS").FontSize(bodySize)
			ui.Radio(c, &mode, model.ModeManual, "使用以下 DNS").FontSize(bodySize)
			ui.Radio(c, &mode, model.ModeKeep, "DNS 保持不变").FontSize(bodySize)
		}).Row().Gap(colGap)
	})
	if mode != shown {
		a.Form.DNSMode = mode
	}
	manual := mode == model.ModeManual
	switch mode {
	case model.ModeManual:
		// 顺序写入规则已在标题旁的 nsHelp 中说明。
	case model.ModeAuto:
		hint(c, "当前为自动获取 DNS：下列列表不会写入，由 DHCP 下发。")
	default:
		hint(c, "当前 DNS 保持不变：本页不写入 DNS，下列列表仅是草稿。")
	}
	tableHeader(c, headerCol{"DNS", colDNS})
	ui.Column(c).Gap(unit).Children(func() {
		total := len(a.Adv.DNS)
		for i := range a.Adv.DNS {
			i := i
			key := fmt.Sprintf("dns-row-%d", i)
			listRow(c, key, i, total, func() {
				inlineField(c, &a.Adv.DNS[i].Value, colDNS, rowH-4, bodySize).Disabled(!manual).Placeholder("8.8.8.8")
			},
				func() { a.moveRow(a.Adv.DNS, i, -1) },
				func() { a.moveRow(a.Adv.DNS, i, +1) },
				func() { a.Adv.DNS = append(a.Adv.DNS[:i], a.Adv.DNS[i+1:]...) },
			)
			if i < len(a.Adv.DNS) {
				row := a.Adv.DNS[i]
				if err := model.ValidateIPv4(row.Value); row.Value != "" && err != nil {
					note(c, err.Error())
				}
			}
		}
	})
	ui.Divider(c)
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		inlineField(c, &a.Adv.Draft.Value, colDNS, rowH-2, bodySize).Disabled(!manual).Placeholder("新增 DNS 服务器")
		listAddButton(c, func() {
			d := strings.TrimSpace(a.Adv.Draft.Value)
			if d == "" {
				a.setStatus("✗ 请先填写 DNS 服务器")
				return
			}
			if err := model.ValidateIPv4(d); err != nil {
				a.setStatus("✗ " + err.Error())
				return
			}
			a.Adv.DNS = append(a.Adv.DNS, AddressRow{Value: d})
			a.Adv.Draft = AddressRow{}
			a.setStatus("✓ 已添加 DNS " + d)
		}).Disabled(!manual)
	})
}

// moveRow swaps an entry with its neighbour, which the ↑ and ↓ buttons do.
func (a *App) moveRow(rows []AddressRow, i, delta int) {
	j := i + delta
	if j < 0 || j >= len(rows) {
		return
	}
	rows[i], rows[j] = rows[j], rows[i]
}

// readInterfaceMetric reads an interface's metric from Windows; a variable so
// tests can feed a reading instead of reading the machine.
var readInterfaceMetric = netcfg.ReadInterfaceMetricWithFallback

// loadInterfaceMetric reads the selected adapter's interface metric for the
// 其他功能 page — the effective value and whether Windows computes it — off
// the UI thread when a window is up, synchronously in headless tests. The
// reading is shown only if it is still about the adapter the window shows
// and no later read has started: the answer is matched against the GUID and
// index it was asked for and against a read counter. A reading that cannot be
// taken is reported as such, never guessed.
func (a *App) loadInterfaceMetric() {
	title := nsLabel("读取接口跃点", "Read interface metric")
	ad := a.currentAdapter()
	if ad.Name == "" {
		a.setActionStatus("advanced", title, "✗ 没有可用的网卡")
		return
	}
	guid, index, name := ad.GUID, ad.Index, ad.Name
	a.Adv.MetricReadGen++
	gen := a.Adv.MetricReadGen
	read := func() (netcfg.InterfaceMetric, error) {
		m := readInterfaceMetric(index)
		if !m.Read {
			return m, fmt.Errorf("无法读取 [%s] 的接口跃点（接口索引 %d）", name, index)
		}
		return m, nil
	}
	// show takes the reading into the page only while it is still current.
	show := func(m netcfg.InterfaceMetric, err error) {
		if !a.metricReadCurrent(gen, guid, index) {
			return
		}
		a.Adv.MetricRead = m
		if err != nil {
			a.setActionStatus("advanced", title, "✗ "+err.Error())
		} else {
			a.setActionStatus("advanced", title, "✓ ["+name+"] 当前接口跃点："+m.String())
		}
	}
	if a.main == nil {
		show(read())
		return
	}
	a.async("正在读取接口跃点…", func() (string, error) {
		m, err := read()
		a.post(func() { show(m, err) })
		return "", nil
	})
}

// metricReadCurrent reports whether a metric read of generation gen, asked
// for the adapter with that GUID and index, is still the one to show: no
// later read has started and the window still shows that adapter.
func (a *App) metricReadCurrent(gen uint64, guid string, index int) bool {
	if a.Adv.MetricReadGen != gen {
		return false
	}
	cur := a.currentAdapter()
	return cur.GUID == guid && cur.Index == index
}

func (a *App) advancedOther(c *ui.Context) {
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, nsLabel("修改适配器跃点数", "Adapter metric")).FontSize(titleSize).FontWeight(weightHeading).TextColor(colText)
		nsHelp(c, nsLabel("接口跃点", "Interface metric"),
			nsLabel("跃点数越小，多网卡同时在线时优先级越高。接口跃点数是网卡自身的优先级；每个网关的跃点数在「网关地址」页单独设置，两者不同。",
				"A lower metric gives higher priority when multiple adapters are online. The interface metric is the adapter's own priority; each gateway's metric is set separately on the Gateways tab."))
	})
	// The page's choice is threefold: keep the metric as it is (the default —
	// a page nobody touched changes nothing), let Windows compute it, or set
	// the custom value. A page that carries no choice shows keep.
	metric := a.Adv.MetricMode
	if !metric.IsKnown() {
		metric = model.ModeKeep
	}
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		ui.RadioGroup(c, func() {
			ui.Radio(c, &metric, model.ModeKeep, "保持").FontSize(bodySize)
			ui.Radio(c, &metric, model.ModeAuto, "自动").FontSize(bodySize)
			ui.Radio(c, &metric, model.ModeManual, "手动").FontSize(bodySize)
		}).Row().Gap(colGap)
		inlineField(c, &a.Adv.MetricCustom, 96, rowH-2, bodySize).
			Disabled(metric != model.ModeManual).Placeholder("1..9999")
	})
	if metric != a.Adv.MetricMode {
		a.Adv.MetricMode = metric
		a.Adv.MetricAuto = metric != model.ModeManual
	}
	// What Windows holds now, read on demand: the effective value and
	// whether Windows computes it, 未知 until read.
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "当前实际值:").Width(84).FontSize(bodySize).TextColor(colLabel).SingleLine()
		reading := a.Adv.MetricRead.String()
		fg := colText
		if !a.Adv.MetricRead.Read {
			fg = colTextMuted
		}
		ui.Text(c, reading).FontSize(bodySize).TextColor(fg).SingleLine().Grow(1)
		button(c, "读取当前跃点", 112, a.loadInterfaceMetric).Disabled(a.busyNow())
	})
	ui.Divider(c)
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, nsLabel("IP 与 DNS 维护", "IP and DNS maintenance")).FontSize(titleSize).FontWeight(weightHeading).TextColor(colText)
		nsHelp(c, nsLabel("IP 与 DNS 维护", "IP and DNS maintenance"),
			nsLabel("「释放 / 更新 IP」仅对启用了 DHCP 自动获取的网卡生效。",
				"Release / renew IP only takes effect on adapters using automatic DHCP."))
	})
	ui.Column(c).Gap(rowGap).Children(func() {
		actionRow(c, func() {
			button(c, "释放适配器的 IP 地址", 0, a.releaseIP).Grow(1).Disabled(a.busyNow())
			button(c, "更新适配器的 IP 地址", 0, a.renewIP).Grow(1).Disabled(a.busyNow())
		})
		actionRow(c, func() {
			button(c, "清除 DNS 解析程序缓存", 0, a.flushDNS).Grow(1).Disabled(a.busyNow())
			button(c, "打开网络连接", 0, a.openNetworkConnections).Grow(1)
		})
	})
}
