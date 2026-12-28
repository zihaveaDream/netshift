package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/hostsys"
	"netshift/internal/macaddr"
	"netshift/internal/netcfg"
)

// deviceDialogState 保存主窗口四个设备弹窗的临时状态。弹窗关闭时逐项清理，
// 避免把编辑草稿、目标网卡绑定或滚动位置留到下一次打开。
type deviceDialogState struct {
	adaptersSeen   bool
	adaptersScroll ui.ScrollState

	liveSeen   bool
	liveScroll ui.ScrollState

	switchSeen      bool
	switchScroll    ui.ScrollState
	switchName      string
	switchGUID      string
	switchHasTarget bool
	switchTarget    ndAdapterSnapshot
	switchError     string

	systemSeen          bool
	systemScroll        ui.ScrollState
	systemName          string
	systemGUID          string
	systemHasAdapter    bool
	systemDevice        ndAdapterSnapshot
	systemComputer      string
	systemOrigComputer  string
	systemWorkgroup     string
	systemOrigWorkgroup string
	systemMAC           string
	systemOrigMAC       string
	systemHasMAC        bool
	systemRestoreMAC    bool
	systemPreview       bool
	systemRunning       bool
	systemError         string
	systemPlan          systemEditPlan
}

// ndAdapterSnapshot 是弹窗打开时记下的真实设备信息。网卡身份以 GUID 为准，
// 名称和地址只用于显示，避免异步刷新把另一张网卡的内容带进弹窗。
type ndAdapterSnapshot struct {
	Name        string
	Description string
	GUID        string
	Index       int
	Category    netcfg.AdapterCategory
	IfType      uint32
	StatusRaw   string
	TypeRaw     string
	Speed       string
	Metric      netcfg.InterfaceMetric
	IPv4        []string
}

type deviceChangeRow struct {
	Label string
	Old   string
	New   string
}

type systemEditPlan struct {
	Computer        string
	Workgroup       string
	MAC             string
	ChangeComputer  bool
	ChangeWorkgroup bool
	ChangeMAC       bool
	RestoreMAC      bool
	Rows            []deviceChangeRow
}

type systemCommitResult struct {
	message        string
	err            error
	doneComputer   bool
	doneWorkgroup  bool
	doneMACRestore bool
	doneMACSet     bool
}

// 设备弹窗的系统写入边界；测试用显式 fake 替换，避免触碰真实网卡、注册表或计算机信息。
var (
	ndSetAdapterEnabled = netcfg.SetAdapterEnabled
	ndRenameComputer    = hostsys.Rename
	ndJoinWorkgroup     = hostsys.JoinWorkgroup
	ndMACSet            = macaddr.Set
	ndMACRestore        = macaddr.Restore
)

func ndSnapshot(ad netcfg.Adapter) ndAdapterSnapshot {
	return ndAdapterSnapshot{
		Name:        ad.Name,
		Description: ad.Description,
		GUID:        ad.GUID,
		Index:       ad.Index,
		Category:    ad.Category,
		IfType:      ad.IfType,
		StatusRaw:   ad.Status(),
		TypeRaw:     ad.TypeLabel(),
		Speed:       ad.SpeedLabel(),
		Metric:      ad.InterfaceMetric,
		IPv4:        append([]string(nil), ad.IPv4...),
	}
}

func (d *deviceDialogState) resetAdapters() {
	d.adaptersSeen = false
	d.adaptersScroll = ui.ScrollState{}
}

func (d *deviceDialogState) resetLive() {
	d.liveSeen = false
	d.liveScroll = ui.ScrollState{}
}

func (d *deviceDialogState) resetSwitch() {
	d.switchSeen = false
	d.switchScroll = ui.ScrollState{}
	d.switchName = ""
	d.switchGUID = ""
	d.switchHasTarget = false
	d.switchTarget = ndAdapterSnapshot{}
	d.switchError = ""
}

func (d *deviceDialogState) resetSystem() {
	d.systemSeen = false
	d.systemScroll = ui.ScrollState{}
	d.systemName = ""
	d.systemGUID = ""
	d.systemHasAdapter = false
	d.systemDevice = ndAdapterSnapshot{}
	d.systemComputer = ""
	d.systemOrigComputer = ""
	d.systemWorkgroup = ""
	d.systemOrigWorkgroup = ""
	d.systemMAC = ""
	d.systemOrigMAC = ""
	d.systemHasMAC = false
	d.systemRestoreMAC = false
	d.systemPreview = false
	d.systemRunning = false
	d.systemError = ""
	d.systemPlan = systemEditPlan{}
}

func (a *App) ndOpenSwitch(d *deviceDialogState) {
	d.switchSeen = true
	d.switchScroll = ui.ScrollState{}
	d.switchName = ""
	d.switchGUID = ""
	d.switchHasTarget = false
	d.switchTarget = ndAdapterSnapshot{}
	d.switchError = ""
	if ad, ok := a.currentAdapterOK(); ok {
		d.switchName = ad.Name
		d.switchGUID = ad.GUID
		d.switchHasTarget = true
		d.switchTarget = ndSnapshot(ad)
	}
}

func (a *App) ndOpenSystem(d *deviceDialogState) {
	d.systemSeen = true
	d.systemScroll = ui.ScrollState{}
	d.systemHasAdapter = false
	d.systemDevice = ndAdapterSnapshot{}
	d.systemName = ""
	d.systemGUID = ""
	d.systemHasMAC = false
	d.systemMAC = ""
	d.systemOrigMAC = ""
	d.systemRestoreMAC = false
	d.systemPreview = false
	d.systemRunning = false
	d.systemError = ""
	d.systemPlan = systemEditPlan{}
	d.systemComputer = strings.TrimSpace(a.host.Name)
	d.systemOrigComputer = d.systemComputer
	d.systemWorkgroup = strings.TrimSpace(a.host.Workgroup)
	d.systemOrigWorkgroup = d.systemWorkgroup
	if ad, ok := a.currentAdapterOK(); ok {
		d.systemHasAdapter = true
		d.systemName = ad.Name
		d.systemGUID = ad.GUID
		d.systemDevice = ndSnapshot(ad)
		if norm, err := macaddr.Normalize(ad.MAC); err == nil {
			formatted := macaddr.Format(norm)
			d.systemHasMAC = true
			d.systemMAC = formatted
			d.systemOrigMAC = formatted
		}
	}
}

// ndResolveAdapter 按打开弹窗时记录的 GUID 与名称在当前缓存中找回同一张网卡。
// 缺少 GUID、名称变化或同名不同 GUID 都视为目标已变化，不再退回名称匹配。
func (a *App) ndResolveAdapter(name, guid string) (netcfg.Adapter, bool) {
	name = strings.TrimSpace(name)
	wantGUID := strings.Trim(strings.TrimSpace(guid), "{}")
	if name == "" || wantGUID == "" {
		return netcfg.Adapter{}, false
	}
	for _, ad := range a.adapters {
		adGUID := strings.Trim(strings.TrimSpace(ad.GUID), "{}")
		if ad.Name == name && adGUID != "" && strings.EqualFold(adGUID, wantGUID) {
			return ad, true
		}
	}
	return netcfg.Adapter{}, false
}

// ndCurrentBoundAdapter 检查打开开关弹窗时记录的网卡是否仍是当前选中的那张。
// GUID 为空、同名换卡或重命名都必须拒绝，不能再用名称兜底切错卡。
func (a *App) ndCurrentBoundAdapter(name, guid string) (netcfg.Adapter, bool) {
	name = strings.TrimSpace(name)
	wantGUID := strings.Trim(strings.TrimSpace(guid), "{}")
	if name == "" || wantGUID == "" {
		return netcfg.Adapter{}, false
	}
	ad, ok := a.currentAdapterOK()
	if !ok {
		return netcfg.Adapter{}, false
	}
	adGUID := strings.Trim(strings.TrimSpace(ad.GUID), "{}")
	if ad.Name != name || adGUID == "" || !strings.EqualFold(adGUID, wantGUID) {
		return ad, false
	}
	return ad, true
}

// ndMatchLiveAdapter 在 worker 中按实时列表核对目标网卡的 GUID、名称，必要时核对原 MAC。
func ndMatchLiveAdapter(list []netcfg.Adapter, name, guid, mac string) (netcfg.Adapter, bool) {
	name = strings.TrimSpace(name)
	wantGUID := strings.Trim(strings.TrimSpace(guid), "{}")
	if name == "" || wantGUID == "" {
		return netcfg.Adapter{}, false
	}
	for _, ad := range list {
		adGUID := strings.Trim(strings.TrimSpace(ad.GUID), "{}")
		if strings.TrimSpace(ad.Name) != name || adGUID == "" || !strings.EqualFold(adGUID, wantGUID) {
			continue
		}
		if mac != "" && ndMACCurrent(ad.MAC) != ndMACCurrent(mac) {
			return netcfg.Adapter{}, false
		}
		return ad, true
	}
	return netcfg.Adapter{}, false
}

// ndToggleAdapterLive 在后台写启停前重新读取实时网卡列表并校验锁状态。
func ndToggleAdapterLive(a *App, name, guid string, on bool) error {
	if err := a.LaunchWriteBlocked(); err != nil {
		return err
	}
	list, err := a.listAdapters()
	if err != nil {
		return fmt.Errorf("%s%w", nsLabel("读取网卡列表失败，未执行网卡启停：",
			"Failed to read adapters; adapter switch was not executed: "), err)
	}
	ad, ok := ndMatchLiveAdapter(list, name, guid, "")
	if !ok {
		return fmt.Errorf("%s", nsLabel("目标网卡已变化或不存在（GUID 或名称不一致），未执行网卡启停。",
			"The target adapter changed or is gone (GUID or name mismatch); nothing was executed."))
	}
	if err := a.LaunchWriteBlocked(); err != nil {
		return err
	}
	return ndSetAdapterEnabled(ad.Name, on)
}

func ndDeviceIconName(category netcfg.AdapterCategory, ifType uint32) string {
	switch category {
	case netcfg.CategoryVPN:
		return "shield"
	case netcfg.CategoryVirtual:
		return "network"
	case netcfg.CategoryWiFi:
		return "wifi"
	}
	if ifType == 71 {
		return "wifi"
	}
	return "port"
}

func ndDeviceTile(c *ui.Context, s ndAdapterSnapshot) ui.Element {
	return ui.Row(c).Size(38, 38).AlignItems(ui.Center).Justify(ui.Center).
		Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(10).Children(func() {
		nsIcon(c, ndDeviceIconName(s.Category, s.IfType), 20, colAccent)
	})
}

func ndStatusPill(c *ui.Context, statusRaw string) ui.Element {
	text := adapterTerm(statusRaw)
	if strings.TrimSpace(text) == "" {
		text = "—"
	}
	switch statusRaw {
	case "已连接":
		return pill(c, text, colSuccess, colSuccessBg, colSuccessBorder)
	case "无 IP":
		return pill(c, text, colWarn, colWarnBg, colWarnBorder)
	default:
		return pill(c, text, colDanger, colDangerBg, colDangerBorder)
	}
}

// ndAdapterColumnWidths 返回选择网卡卡片右侧状态列与操作列的固定宽度及卡片内间距。
// 同一弹窗里的所有网卡共用同一组宽度，让两列的中心上下对齐；窄屏时收缩列宽和
// 间距，把剩余宽度留给左侧名称与详情，避免长名称或译文把右侧文字挤掉。
func ndAdapterColumnWidths(panelW float32) (statusW, actionW, gap float32) {
	switch {
	case panelW >= 460:
		return 104, 88, 10
	case panelW >= 360:
		return 100, 80, 8
	default:
		return 96, 76, 6
	}
}

func ndMetricText(m netcfg.InterfaceMetric) string {
	if !m.Read {
		return nsLabel("未知", "Unknown")
	}
	switch m.Automatic {
	case netcfg.Yes:
		return fmt.Sprintf("%s (%d)", nsLabel("自动", "Automatic"), m.Value)
	case netcfg.No:
		return fmt.Sprintf("%s %d", nsLabel("手动", "Manual"), m.Value)
	default:
		return fmt.Sprintf("%s %d%s", nsLabel("当前", "Current"), m.Value,
			nsLabel("（自动/手动未知）", " (auto/manual unknown)"))
	}
}

func ndDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func ndFactRow(c *ui.Context, label, value string) {
	ui.Row(c).MinHeight(22).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).Width(localeWidth(86, 112)).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
		longNameText(c, ndDash(value), "", hintSize, colText).Grow(1)
	})
}

func ndFactLines(c *ui.Context, label string, values []string) {
	if len(values) == 0 {
		values = []string{"—"}
	}
	ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
		ui.Text(c, label).Width(localeWidth(86, 112)).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			for _, v := range values {
				longNameText(c, ndDash(v), "", hintSize, colText).Grow(1)
			}
		})
	})
}

func ndErrorBanner(c *ui.Context, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	ui.Row(c).PaddingX(9).PaddingY(6).Background(colDangerBg).Border(1, colDangerBorder).Radius(ctrlRadius).
		Children(func() {
			ui.Text(c, text).FontSize(hintSize).TextColor(colDanger).Grow(1).MinWidth(0)
		})
}

func ndDialogHeader(c *ui.Context, title, help string, closeFn func()) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(titleSize + 2).FontWeight(weightHeading).TextColor(colText).
			SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
		if help != "" {
			nsHelp(c, title, help)
		}
		nsTooltip(c, nsAction(c, "close", "", closeFn), nsLabel("关闭", "Close"))
	})
}

func ndModalSize(c *ui.Context) (float32, float32) {
	width, height := c.Size()
	panelW := width - 80
	if panelW > 560 {
		panelW = 560
	}
	if panelW < 120 {
		panelW = 120
	}
	bodyH := height - 200
	if bodyH > 460 {
		bodyH = 460
	}
	if bodyH < 100 {
		bodyH = 100
	}
	return panelW, bodyH
}

func ndCardBody(c *ui.Context, fn func()) {
	nsCard(c).Children(func() {
		ui.Column(c).Padding(10).Gap(8).Children(fn)
	})
}

// networkDeviceDialogs 绘制主窗口的四个设备弹窗。主控每帧在根节点调用一次；
// Open 由主窗口设置，ESC、点击遮罩或关闭按钮都会把对应标志置回 false 并清理状态。
func (a *App) networkDeviceDialogs(c *ui.Context) {
	useTheme(c)
	d := &a.work.Devices

	if a.work.AdaptersOpen {
		if !d.adaptersSeen {
			d.adaptersSeen = true
			d.adaptersScroll = ui.ScrollState{}
		}
		a.ndAdaptersDialog(c, d)
		if !a.work.AdaptersOpen {
			d.resetAdapters()
		}
	} else if d.adaptersSeen {
		d.resetAdapters()
	}

	if a.work.LiveOpen {
		if !d.liveSeen {
			d.liveSeen = true
			d.liveScroll = ui.ScrollState{}
		}
		a.ndLiveDialog(c, d)
		if !a.work.LiveOpen {
			d.resetLive()
		}
	} else if d.liveSeen {
		d.resetLive()
	}

	if a.work.SwitchOpen {
		if !d.switchSeen {
			a.ndOpenSwitch(d)
		}
		a.ndSwitchDialog(c, d)
		if !a.work.SwitchOpen {
			d.resetSwitch()
		}
	} else if d.switchSeen {
		d.resetSwitch()
	}

	if a.work.SystemOpen {
		if !d.systemSeen {
			a.ndOpenSystem(d)
		}
		a.ndSystemDialog(c, d)
		// 写入进行中不允许关闭弹窗，避免结果到达时状态已清空。
		if d.systemRunning && !a.work.SystemOpen && !a.isClosed() {
			a.work.SystemOpen = true
		}
		if !a.work.SystemOpen {
			d.resetSystem()
		}
	} else if d.systemSeen {
		d.resetSystem()
	}
}

func (a *App) ndAdaptersDialog(c *ui.Context, d *deviceDialogState) {
	panelW, bodyH := ndModalSize(c)
	ui.Modal(c, &a.work.AdaptersOpen, func() {
		ui.Column(c).Width(panelW).Gap(10).Children(func() {
			ndDialogHeader(c, nsLabel("选择网卡", "Select adapter"), nsLabel(
				"选择要配置的网卡。各网卡未提交的草稿会分别保留。",
				"Choose the adapter to configure. Uncommitted drafts stay with each adapter."), func() {
				a.work.AdaptersOpen = false
				d.resetAdapters()
			})
			ui.Scroll(c).Key("nd-adapters-scroll").MaxHeight(bodyH).TrackScroll(&d.adaptersScroll).Children(func() {
				ui.Column(c).Shrink(0).Gap(8).Children(func() {
					if len(a.adapters) == 0 {
						ui.Text(c, nsLabel("没有可用的网卡。", "No adapters available.")).
							FontSize(bodySize).TextColor(colTextMuted)
					}
					statusW, actionW, gap := ndAdapterColumnWidths(panelW)
					for _, item := range a.adapters {
						ad := item
						snap := ndSnapshot(ad)
						current := ad.Name == a.adapter && (ad.GUID == a.adapterGUID || a.adapterGUID == "")
						ndCardBody(c, func() {
							ui.Row(c).Gap(gap).AlignItems(ui.Center).Children(func() {
								ndDeviceTile(c, snap).Shrink(0)
								ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
									longNameText(c, ad.Name, "", bodySize, colText)
									nsTooltip(c, ui.Text(c, fmt.Sprintf("%s%s", nsLabel("IPv4：", "IPv4: "),
										ndDash(strings.Join(ad.IPv4, "、")))).
										FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").
										MinWidth(0), strings.Join(ad.IPv4, "、"))
									nsTooltip(c, ui.Text(c, adapterTerm(snap.TypeRaw)+"  "+ndDash(snap.Description)).
										FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").
										MinWidth(0), snap.Description)
								})
								ui.Row(c).Width(statusW).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
									ndStatusPill(c, snap.StatusRaw).Shrink(0)
								})
								ui.Row(c).Width(actionW).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
									if current {
										nsAction(c, "check", nsLabel("使用中", "In use"), nil).Width(actionW).Disabled(true).Shrink(0)
									} else {
										nsTooltip(c, nsAction(c, "", nsLabel("切换", "Switch"), func() {
											label := ad.Label()
											a.work.AdaptersOpen = false
											d.resetAdapters()
											a.selectAdapterByLabel(label)
											a.RefreshTrayMenu()
										}).Width(actionW).Border(1, colControlBorder), ad.Label()).TextColor(colAccent).Shrink(0)
									}
								})
							})
						})
					}
					ui.Divider(c)
					ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
						nsTooltip(c, nsAction(c, "layers", a.virtualToggleButtonLabel(), func() {
							a.work.AdaptersOpen = false
							d.resetAdapters()
							a.toggleVirtualVPN()
						}), nsLabel(
							"虚拟与 VPN 网卡默认隐藏；显示前会再次确认，隐藏则立即生效。",
							"Virtual and VPN adapters are hidden by default; showing them asks for confirmation first, hiding applies at once."))
						if a.VirtualFallback {
							ui.Text(c, nsLabel("当前未检测到物理网卡，暂保留全部虚拟/VPN 网卡。",
								"No physical adapter was found; all virtual/VPN adapters are kept for now.")).
								FontSize(hintSize).TextColor(colWarn).Grow(1).MinWidth(0)
						} else if a.HiddenVirtualCount > 0 {
							ui.Text(c, fmt.Sprintf(nsLabel("当前屏蔽 %d 个虚拟/VPN 网卡。",
								"%d virtual/VPN adapters are hidden."), a.HiddenVirtualCount)).
								FontSize(hintSize).TextColor(colTextMuted).Grow(1).MinWidth(0)
						}
					})
				})
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c).Grow(1)
				button(c, nsLabel("取消", "Cancel"), 0, func() {
					a.work.AdaptersOpen = false
					d.resetAdapters()
				})
			})
		})
	})
}

func (a *App) ndLiveDialog(c *ui.Context, d *deviceDialogState) {
	panelW, bodyH := ndModalSize(c)
	ui.Modal(c, &a.work.LiveOpen, func() {
		ui.Column(c).Width(panelW).Gap(10).Children(func() {
			ndDialogHeader(c, nsLabel("当前配置", "Live configuration"), nsLabel(
				"以下为所选网卡的实时读数，不包含未应用的草稿。",
				"Live values read from the selected adapter; uncommitted drafts are not included."), func() {
				a.work.LiveOpen = false
				d.resetLive()
			})
			ui.Scroll(c).Key("nd-live-scroll").Height(bodyH).TrackScroll(&d.liveScroll).Children(func() {
				ui.Column(c).Shrink(0).Gap(10).Children(func() {
					ad, ok := a.currentAdapterOK()
					if !ok {
						ui.Text(c, nsLabel("没有可用的网卡。", "No adapters available.")).
							FontSize(bodySize).TextColor(colTextMuted)
						return
					}
					snap := ndSnapshot(ad)
					ndCardBody(c, func() {
						ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
							ndDeviceTile(c, snap)
							ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
								ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
									longNameText(c, ad.Name, "", bodySize, colText).Grow(1)
									ndStatusPill(c, snap.StatusRaw)
								})
								nsTooltip(c, ui.Text(c, adapterTerm(snap.TypeRaw)+"  "+ndDash(snap.Description)).
									FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").
									MinWidth(0), snap.Description)
							})
						})
					})

					ndCardBody(c, func() {
						ui.Text(c, nsLabel("地址与网关", "Addresses and gateways")).
							FontSize(bodySize).FontWeight(weightHeading).TextColor(colText)
						mode := nsLabel("静态配置", "Static")
						if ad.DHCP {
							mode = nsLabel("自动获取 (DHCP)", "Automatic (DHCP)")
						}
						ndFactRow(c, nsLabel("地址模式", "Address mode"), mode)
						var addrLines []string
						for i, ip := range ad.IPv4 {
							mask := ""
							if i < len(ad.Masks) {
								mask = ad.Masks[i]
							}
							if mask != "" {
								addrLines = append(addrLines, ip+"/"+mask)
							} else {
								addrLines = append(addrLines, ip)
							}
						}
						ndFactLines(c, nsLabel("IPv4 地址", "IPv4 addresses"), addrLines)
						var gwLines []string
						for _, gw := range ad.Gateways {
							if m, ok := ad.GatewayMetrics[gw]; ok && ad.GatewayMetrics != nil {
								gwLines = append(gwLines, fmt.Sprintf("%s (%s %d)", gw, nsLabel("跃点", "metric"), m))
							} else {
								gwLines = append(gwLines, gw)
							}
						}
						ndFactLines(c, nsLabel("默认网关", "Default gateways"), gwLines)
					})

					ndCardBody(c, func() {
						ui.Text(c, "DNS").FontSize(bodySize).FontWeight(weightHeading).TextColor(colText)
						dnsMode, metricText := localeAdapterDetails(ad)
						ndFactRow(c, nsLabel("DNS 模式", "DNS mode"), dnsMode)
						ndFactLines(c, nsLabel("DNS 服务器", "DNS servers"), ad.DNS)
						ndFactRow(c, nsLabel("接口跃点", "Interface metric"), metricText)
					})

					ndCardBody(c, func() {
						ui.Text(c, nsLabel("设备信息", "Device")).
							FontSize(bodySize).FontWeight(weightHeading).TextColor(colText)
						ndFactRow(c, nsLabel("MAC 地址", "MAC address"), macaddr.Format(ad.MAC))
						ndFactRow(c, nsLabel("接口索引", "Interface index"), fmt.Sprintf("%d", ad.Index))
						ndFactRow(c, "GUID", ad.GUID)
						ndFactRow(c, nsLabel("链路速率", "Link speed"), snap.Speed)
					})
				})
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c).Grow(1)
				button(c, nsLabel("关闭", "Close"), 0, func() {
					a.work.LiveOpen = false
					d.resetLive()
				})
			})
		})
	})
}

func (a *App) ndRequestSwitch(d *deviceDialogState, on bool) {
	if a.busyNow() {
		d.switchError = nsLabel("正在执行其他操作，请稍后再试。", "Another operation is running. Try again later.")
		return
	}
	if a.main == nil {
		d.switchError = nsLabel("没有主窗口，未执行网卡启停。", "No main window; adapter switch was not executed.")
		return
	}
	if !d.switchHasTarget || strings.TrimSpace(d.switchName) == "" || strings.TrimSpace(d.switchGUID) == "" {
		d.switchError = nsLabel("目标网卡信息不完整（缺少 GUID），未执行操作；请关闭后重新打开。",
			"The target adapter is incomplete (missing GUID), so nothing was executed. Close and reopen the dialog.")
		return
	}
	if _, ok := a.ndCurrentBoundAdapter(d.switchName, d.switchGUID); !ok {
		d.switchError = nsLabel("当前所选网卡已变化，未执行操作；请关闭后重新打开。",
			"The selected adapter changed, so nothing was executed. Close and reopen the dialog.")
		return
	}
	a.work.SwitchOpen = false
	d.resetSwitch()
	a.toggleAdapter(on)
}

func (a *App) ndSwitchDialog(c *ui.Context, d *deviceDialogState) {
	panelW, bodyH := ndModalSize(c)
	ui.Modal(c, &a.work.SwitchOpen, func() {
		ui.Column(c).Width(panelW).Gap(10).Children(func() {
			ndDialogHeader(c, nsLabel("启用或禁用网卡", "Enable or disable adapter"), "", func() {
				a.work.SwitchOpen = false
				d.resetSwitch()
			})
			ui.Scroll(c).Key("nd-switch-scroll").Height(bodyH).TrackScroll(&d.switchScroll).Children(func() {
				ui.Column(c).Shrink(0).Gap(10).Children(func() {
					ndErrorBanner(c, d.switchError)
					if !d.switchHasTarget {
						ui.Text(c, nsLabel("没有可用的网卡。", "No adapters available.")).
							FontSize(bodySize).TextColor(colTextMuted)
						return
					}
					ui.Text(c, nsLabel(
						"断线或未获取地址只表示链路当前未连接，不等同于网卡已被禁用。只有明确点击下方选项才会执行启用或禁用。",
						"Disconnected or no IP only means the link is down; it is not the same as the adapter being disabled. Nothing runs until you click one of the choices below.")).
						FontSize(hintSize).TextColor(colTextMuted)
					_, bindingOK := a.ndCurrentBoundAdapter(d.switchName, d.switchGUID)
					if !bindingOK {
						ndErrorBanner(c, nsLabel("当前所选网卡已变化或目标网卡已不存在，两个选项已停用；请关闭后重新打开。",
							"The selected adapter changed or the target adapter is gone. Both choices are disabled; close and reopen the dialog."))
					}
					ndCardBody(c, func() {
						ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
							ndDeviceTile(c, d.switchTarget)
							ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
								ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
									longNameText(c, d.switchTarget.Name, "", bodySize, colText).Grow(1)
									ndStatusPill(c, d.switchTarget.StatusRaw)
								})
								nsTooltip(c, ui.Text(c, adapterTerm(d.switchTarget.TypeRaw)+"  "+ndDash(d.switchTarget.Description)).
									FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").
									MinWidth(0), d.switchTarget.Description)
								nsTooltip(c, ui.Text(c, fmt.Sprintf("%s%s", nsLabel("IPv4：", "IPv4: "),
									ndDash(strings.Join(d.switchTarget.IPv4, "、")))).
									FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").
									MinWidth(0), strings.Join(d.switchTarget.IPv4, "、"))
							})
						})
					})
					disabled := a.busyNow() || !bindingOK
					ndCardBody(c, func() {
						ui.Text(c, nsLabel("启用", "Enable")).FontSize(hintSize).
							FontWeight(weightHeading).TextColor(colSuccess)
						ui.Text(c, nsLabel("启用后网卡恢复连接，并按当前配置获取地址。",
							"Enabling brings the adapter back up and lets it obtain addresses as configured.")).
							FontSize(hintSize).TextColor(colTextMuted)
						button(c, nsLabel("启用所选网卡", "Enable this adapter"), 0, func() {
							a.ndRequestSwitch(d, true)
						}).Disabled(disabled)
					})
					ndCardBody(c, func() {
						ui.Text(c, nsLabel("禁用", "Disable")).FontSize(hintSize).
							FontWeight(weightHeading).TextColor(colDanger)
						ui.Text(c, nsLabel("禁用后该网卡断开连接，草稿会保留。",
							"Disabling takes the adapter down; drafts are kept.")).
							FontSize(hintSize).TextColor(colTextMuted)
						button(c, nsLabel("禁用所选网卡", "Disable this adapter"), 0, func() {
							a.ndRequestSwitch(d, false)
						}).TextColor(colDanger).Disabled(disabled)
					})
					if a.busyNow() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Spinner(c).Size(13, 13)
							ui.Text(c, nsLabel("正在执行，请稍候…", "Working, please wait…")).
								FontSize(hintSize).TextColor(colTextMuted)
						})
					}
				})
			})
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c).Grow(1)
				button(c, nsLabel("取消", "Cancel"), 0, func() {
					a.work.SwitchOpen = false
					d.resetSwitch()
				})
			})
		})
	})
}

func ndSystemPlanFor(d *deviceDialogState) (systemEditPlan, string) {
	var plan systemEditPlan
	computer := strings.TrimSpace(d.systemComputer)
	workgroup := strings.TrimSpace(d.systemWorkgroup)
	if computer != d.systemOrigComputer {
		if err := hostsys.ValidateName(computer); err != nil {
			return plan, nsLabel("计算机名无效：", "Invalid computer name: ") + err.Error()
		}
		plan.ChangeComputer = true
		plan.Computer = computer
		plan.Rows = append(plan.Rows, deviceChangeRow{
			Label: nsLabel("计算机名", "Computer name"),
			Old:   ndDash(d.systemOrigComputer),
			New:   computer,
		})
	}
	if workgroup != d.systemOrigWorkgroup {
		if err := hostsys.ValidateWorkgroup(workgroup); err != nil {
			return plan, nsLabel("工作组无效：", "Invalid workgroup: ") + err.Error()
		}
		plan.ChangeWorkgroup = true
		plan.Workgroup = workgroup
		plan.Rows = append(plan.Rows, deviceChangeRow{
			Label: nsLabel("工作组", "Workgroup"),
			Old:   ndDash(d.systemOrigWorkgroup),
			New:   workgroup,
		})
	}
	if d.systemHasMAC {
		if d.systemRestoreMAC {
			plan.RestoreMAC = true
			plan.Rows = append(plan.Rows, deviceChangeRow{
				Label: nsLabel("MAC 地址", "MAC address"),
				Old:   ndDash(d.systemOrigMAC),
				New:   nsLabel("原始 MAC（清除自定义地址）", "Original MAC (clears custom address)"),
			})
		} else {
			norm, err := macaddr.Normalize(strings.TrimSpace(d.systemMAC))
			if err != nil {
				return plan, nsLabel("MAC 地址无效：", "Invalid MAC address: ") + err.Error()
			}
			formatted := macaddr.Format(norm)
			plan.MAC = formatted
			if formatted != d.systemOrigMAC {
				plan.ChangeMAC = true
				plan.Rows = append(plan.Rows, deviceChangeRow{
					Label: nsLabel("MAC 地址", "MAC address"),
					Old:   ndDash(d.systemOrigMAC),
					New:   formatted,
				})
			}
		}
	}
	if len(plan.Rows) == 0 {
		return plan, nsLabel("计算机与网卡设置没有变化。", "No changes to the computer or adapter settings.")
	}
	return plan, ""
}

func ndSystemReason(a *App) string {
	text := strings.TrimSpace(a.statusText())
	text = strings.TrimPrefix(text, "✗ ")
	text = strings.TrimPrefix(text, "⚠ ")
	return text
}

func (a *App) ndPreviewSystem(d *deviceDialogState) {
	plan, msg := ndSystemPlanFor(d)
	if msg != "" {
		d.systemPreview = false
		d.systemPlan = systemEditPlan{}
		d.systemError = msg
		d.systemScroll.Y = 0
		return
	}
	d.systemError = ""
	d.systemPlan = plan
	d.systemPreview = true
	d.systemScroll.Y = 0
}

func (a *App) ndBackSystemEdit(d *deviceDialogState) {
	d.systemPreview = false
	d.systemPlan = systemEditPlan{}
	d.systemError = ""
	d.systemScroll.Y = 0
}

func (a *App) ndCommitSystem(d *deviceDialogState) {
	if d.systemRunning {
		return
	}
	if len(d.systemPlan.Rows) == 0 {
		d.systemPreview = false
		d.systemError = nsLabel("计算机与网卡设置没有变化。", "No changes to the computer or adapter settings.")
		d.systemScroll.Y = 0
		return
	}
	if a.busyNow() {
		d.systemError = nsLabel("正在执行其他操作，请稍后再试。", "Another operation is running. Try again later.")
		d.systemScroll.Y = 0
		return
	}
	if !a.permitWrite(true) {
		msg := ndSystemReason(a)
		if msg == "" {
			msg = nsLabel("当前无法写入系统。", "System writes are not available.")
		}
		d.systemError = msg
		d.systemScroll.Y = 0
		return
	}
	if a.main == nil {
		d.systemError = nsLabel("没有主窗口，未执行系统写入，草稿已保留。",
			"No main window; system writes were not executed and the draft was kept.")
		d.systemScroll.Y = 0
		return
	}
	plan := d.systemPlan
	var macAdapter netcfg.Adapter
	if plan.ChangeMAC || plan.RestoreMAC {
		if strings.TrimSpace(d.systemGUID) == "" || strings.TrimSpace(d.systemOrigMAC) == "" {
			d.systemPreview = false
			d.systemError = nsLabel("目标网卡信息不完整（缺少 GUID 或原 MAC），未执行写入，请关闭后重新打开。",
				"The target adapter is incomplete (missing GUID or original MAC), so nothing was written. Close and reopen this dialog.")
			d.systemScroll.Y = 0
			return
		}
		ad, ok := a.ndResolveAdapter(d.systemName, d.systemGUID)
		if !ok {
			d.systemPreview = false
			d.systemError = nsLabel("目标网卡已不存在或已更换，请关闭后重新打开。",
				"The target adapter no longer exists or was replaced. Close and reopen this dialog.")
			d.systemScroll.Y = 0
			return
		}
		if ndMACCurrent(ad.MAC) != d.systemOrigMAC {
			d.systemPreview = false
			d.systemError = nsLabel("网卡 MAC 已发生变化，请返回修改后重新预览。",
				"The adapter MAC changed. Go back and preview again.")
			d.systemScroll.Y = 0
			return
		}
		macAdapter = ad
	}
	if plan.ChangeComputer && strings.TrimSpace(a.host.Name) != d.systemOrigComputer {
		d.systemPreview = false
		d.systemError = nsLabel("计算机信息已发生变化，请返回修改后重新预览。",
			"Computer information changed. Go back and preview again.")
		d.systemScroll.Y = 0
		return
	}
	if plan.ChangeWorkgroup && strings.TrimSpace(a.host.Workgroup) != d.systemOrigWorkgroup {
		d.systemPreview = false
		d.systemError = nsLabel("计算机信息已发生变化，请返回修改后重新预览。",
			"Computer information changed. Go back and preview again.")
		d.systemScroll.Y = 0
		return
	}
	d.systemRunning = true
	d.systemError = ""
	label := nsLabel("正在应用计算机与网卡设置…", "Applying computer and adapter settings…")
	started := a.asyncAction("main", nsLabel("计算机与网卡", "Computer and adapter"), label, func() (string, error) {
		res := ndApplySystemPlan(plan, macAdapter, a)
		if a.main != nil && !a.isClosed() {
			a.post(func() { a.ndFinishSystemCommit(d, plan, res) })
		}
		if res.err != nil {
			return "", res.err
		}
		return res.message, nil
	})
	if !started {
		d.systemRunning = false
		if msg := ndSystemReason(a); msg != "" {
			d.systemError = msg
		}
		d.systemScroll.Y = 0
	}
}

func ndMACCurrent(raw string) string {
	norm, err := macaddr.Normalize(raw)
	if err != nil {
		return ""
	}
	return macaddr.Format(norm)
}

func ndApplySystemPlan(plan systemEditPlan, macAdapter netcfg.Adapter, a *App) systemCommitResult {
	var res systemCommitResult
	var done []string
	fail := func(failed string, err error, skipped []string) systemCommitResult {
		var b strings.Builder
		if len(done) > 0 {
			b.WriteString(nsLabel("部分完成：", "Partially completed: "))
			b.WriteString(strings.Join(done, nsLabel("；", "; ")))
			b.WriteString(nsLabel("；", "; "))
		}
		b.WriteString(failed)
		b.WriteString(nsLabel("失败：", " failed: "))
		b.WriteString(err.Error())
		if len(skipped) > 0 {
			b.WriteString(nsLabel("；未执行：", "; not attempted: "))
			b.WriteString(strings.Join(skipped, nsLabel("、", ", ")))
		}
		res.message = b.String()
		res.err = fmt.Errorf("%s", res.message)
		return res
	}
	if plan.ChangeComputer {
		if err := a.LaunchWriteBlocked(); err != nil {
			return fail(nsLabel("计算机名", "Computer name"), err, ndSkippedItems(plan, "computer"))
		}
		if _, err := ndRenameComputer(plan.Computer); err != nil {
			skipped := ndSkippedItems(plan, "computer")
			return fail(nsLabel("计算机名", "Computer name"), err, skipped)
		}
		res.doneComputer = true
		done = append(done, nsLabel("计算机名已写入，重启后生效：", "Computer name written, takes effect after restart: ")+plan.Computer)
	}
	if plan.ChangeWorkgroup {
		if err := a.LaunchWriteBlocked(); err != nil {
			return fail(nsLabel("工作组", "Workgroup"), err, ndSkippedItems(plan, "workgroup"))
		}
		if _, err := ndJoinWorkgroup(plan.Workgroup); err != nil {
			skipped := ndSkippedItems(plan, "workgroup")
			return fail(nsLabel("工作组", "Workgroup"), err, skipped)
		}
		res.doneWorkgroup = true
		done = append(done, nsLabel("工作组已写入，重启后生效：", "Workgroup written, takes effect after restart: ")+plan.Workgroup)
	}
	if plan.RestoreMAC || plan.ChangeMAC {
		if err := a.LaunchWriteBlocked(); err != nil {
			return fail(nsLabel("MAC 地址", "MAC address"), err, nil)
		}
		list, listErr := a.listAdapters()
		if listErr != nil {
			return fail(nsLabel("MAC 地址", "MAC address"),
				fmt.Errorf("%s%w", nsLabel("读取实时网卡列表失败，未写入 MAC：",
					"Failed to read live adapters; MAC was not written: "), listErr), nil)
		}
		live, ok := ndMatchLiveAdapter(list, macAdapter.Name, macAdapter.GUID, ndMACCurrent(macAdapter.MAC))
		if !ok {
			a.postAdapterRefresh(list, false)
			return fail(nsLabel("MAC 地址", "MAC address"),
				fmt.Errorf("%s", nsLabel("目标网卡已变化或不存在（GUID、名称或原 MAC 不一致），未写入 MAC。",
					"The target adapter changed or is gone (GUID, name or original MAC mismatch); MAC was not written.")), nil)
		}
		if err := a.LaunchWriteBlocked(); err != nil {
			return fail(nsLabel("MAC 地址", "MAC address"), err, nil)
		}
		var err error
		if plan.RestoreMAC {
			err = ndMACRestore(live)
		} else {
			err = ndMACSet(live, plan.MAC)
		}
		if err != nil {
			a.ndRefreshAdapterNow()
			return fail(nsLabel("MAC 地址", "MAC address"), err, nil)
		}
		if plan.RestoreMAC {
			res.doneMACRestore = true
			done = append(done, nsLabel("MAC 已还原为原始地址（网卡已重启）",
				"MAC restored to the original address (adapter restarted)"))
		} else {
			res.doneMACSet = true
			done = append(done, nsLabel("MAC 已改为 ", "MAC changed to ")+plan.MAC+
				nsLabel("（网卡已重启）", " (adapter restarted)"))
		}
		a.ndRefreshMACSuccess(live.Name)
	}
	res.message = strings.Join(done, nsLabel("；", "; "))
	if res.message == "" {
		res.message = nsLabel("计算机与网卡设置已提交；需重启的项目尚未生效",
			"Computer and adapter settings were submitted; items requiring a restart are not in effect yet")
	}
	return res
}

// ndRefreshMACSuccess 在 MAC 写入成功后沿用原有的网卡恢复跟踪；无主窗时只做一次即时刷新。
func (a *App) ndRefreshMACSuccess(adapterName string) {
	if a.main != nil {
		a.syncAdapterOnline(adapterName)
		return
	}
	a.ndRefreshAdapterNow()
}

// ndRefreshAdapterNow 在 MAC 写入失败或部分生效后立即刷新一次网卡列表。
func (a *App) ndRefreshAdapterNow() {
	list, err := a.listAdapters()
	if err != nil {
		return
	}
	a.postAdapterRefresh(list, false)
}

func ndSkippedItems(plan systemEditPlan, after string) []string {
	var out []string
	switch after {
	case "computer":
		if plan.ChangeWorkgroup {
			out = append(out, nsLabel("工作组", "Workgroup"))
		}
		fallthrough
	case "workgroup":
		if plan.RestoreMAC || plan.ChangeMAC {
			out = append(out, nsLabel("MAC 地址", "MAC address"))
		}
	}
	return out
}

func (a *App) ndFinishSystemCommit(d *deviceDialogState, plan systemEditPlan, res systemCommitResult) {
	d.systemRunning = false
	// 重启前不把已写入的计算机名/工作组当作系统实时值，避免主表单被误判成反向草稿；
	// 主表单内容和撤销基线保持原样，等重启或重新读取后再更新。
	if res.err == nil {
		a.work.SystemOpen = false
		d.resetSystem()
		return
	}
	// 部分成功时，把已完成的项目记为新的原值，未完成的项目保留草稿供重试。
	if res.doneComputer {
		d.systemOrigComputer = plan.Computer
		d.systemComputer = plan.Computer
	}
	if res.doneWorkgroup {
		d.systemOrigWorkgroup = plan.Workgroup
		d.systemWorkgroup = plan.Workgroup
	}
	if res.doneMACRestore {
		d.systemRestoreMAC = false
		d.systemOrigMAC = ""
		d.systemMAC = ""
	} else if res.doneMACSet {
		d.systemRestoreMAC = false
		d.systemOrigMAC = plan.MAC
		d.systemMAC = plan.MAC
	}
	d.systemPreview = false
	d.systemPlan = systemEditPlan{}
	d.systemError = res.message
	d.systemScroll.Y = 0
}

func ndSystemField(c *ui.Context, label string, compact bool, build func()) {
	ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
		ui.Text(c, label).FontSize(bodySize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
		build()
	})
}

func (a *App) ndSystemDialog(c *ui.Context, d *deviceDialogState) {
	panelW, bodyH := ndModalSize(c)
	compact := panelW < 420
	ui.Modal(c, &a.work.SystemOpen, func() {
		ui.Column(c).Width(panelW).Gap(10).Children(func() {
			title := nsLabel("计算机与网卡", "Computer and adapter")
			help := nsLabel(
				"计算机名和工作组对整台电脑生效。MAC 地址只影响所选网卡。",
				"The name and workgroup apply to the computer. The MAC address applies only to this adapter.")
			if d.systemPreview {
				title = nsLabel("预览计算机与网卡变更", "Preview computer and adapter changes")
				help = nsLabel(
					"确认后会按顺序逐项写入：计算机名、工作组、MAC 地址。某一项失败时会停止后续项目并提示已完成与未执行的部分。",
					"Confirmed changes are written one by one in order: computer name, workgroup, MAC address. If an item fails, later items stop and the completed and skipped parts are reported.")
			}
			ndDialogHeader(c, title, help, func() {
				if d.systemRunning {
					return
				}
				a.work.SystemOpen = false
				d.resetSystem()
			})
			ui.Scroll(c).Key("nd-system-scroll").Height(bodyH).TrackScroll(&d.systemScroll).Children(func() {
				ui.Column(c).Shrink(0).Gap(10).Children(func() {
					ndErrorBanner(c, d.systemError)
					if d.systemPreview {
						a.ndSystemPreviewBody(c, d, compact)
					} else {
						a.ndSystemEditBody(c, d, compact)
					}
				})
			})
			if d.systemPreview {
				ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
					button(c, nsLabel("取消", "Cancel"), 0, func() {
						a.work.SystemOpen = false
						d.resetSystem()
					}).Disabled(d.systemRunning)
					button(c, nsLabel("返回修改", "Back"), 0, func() {
						a.ndBackSystemEdit(d)
					}).Disabled(d.systemRunning)
					ui.Spacer(c).Grow(1)
					primaryButton(c, nsLabel("确认修改", "Confirm changes"), 0, func() {
						a.ndCommitSystem(d)
					}).Disabled(d.systemRunning || a.busyNow())
				})
				if d.systemRunning {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Spinner(c).Size(13, 13)
						ui.Text(c, nsLabel("正在依次应用，请稍候…", "Applying changes one by one, please wait…")).
							FontSize(hintSize).TextColor(colTextMuted)
					})
				}
			} else {
				ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
					button(c, nsLabel("重启电脑", "Restart PC"), 0, func() {
						if a.busyNow() {
							d.systemError = nsLabel("正在执行其他操作，请稍后再试。",
								"Another operation is running. Try again later.")
							d.systemScroll.Y = 0
							return
						}
						a.work.SystemOpen = false
						d.resetSystem()
						a.ConfirmRestart = true
					}).Disabled(d.systemRunning || a.busyNow())
					ui.Spacer(c).Grow(1)
					button(c, nsLabel("取消", "Cancel"), 0, func() {
						a.work.SystemOpen = false
						d.resetSystem()
					}).Disabled(d.systemRunning)
					primaryButton(c, nsLabel("预览变更", "Preview changes"), 0, func() {
						a.ndPreviewSystem(d)
					}).Disabled(d.systemRunning || a.busyNow())
				})
			}
		})
	})
}

func (a *App) ndSystemEditBody(c *ui.Context, d *deviceDialogState, compact bool) {
	if a.hostErr != "" {
		ui.Text(c, nsLabel("读取计算机信息失败：", "Failed to read computer information: ")+a.hostErr).
			FontSize(hintSize).TextColor(colWarn)
	}
	fields := func() {
		ndSystemField(c, nsLabel("计算机名", "Computer name"), compact, func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				in := textField(c, &d.systemComputer, 0).Grow(1).
					Placeholder(nsLabel("如 PC-0001", "e.g. PC-0001")).
					Disabled(d.systemRunning)
				if in.Changed() {
					d.systemError = ""
					d.systemPreview = false
				}
				nsTooltip(c, nsAction(c, "refresh", nsLabel("随机", "Random"), func() {
					d.systemComputer = hostsys.RandomName()
					d.systemError = ""
					d.systemPreview = false
				}), nsLabel("随机生成计算机名", "Random computer name")).Disabled(d.systemRunning)
			})
		})
		ndSystemField(c, nsLabel("工作组", "Workgroup"), compact, func() {
			in := textField(c, &d.systemWorkgroup, 0).
				Placeholder("WORKGROUP").Disabled(d.systemRunning)
			if in.Changed() {
				d.systemError = ""
				d.systemPreview = false
			}
		})
	}
	if compact {
		ui.Column(c).Gap(10).Children(fields)
	} else {
		ui.Row(c).Gap(10).AlignItems(ui.Start).Children(fields)
	}

	ndCardBody(c, func() {
		if !d.systemHasAdapter {
			ui.Text(c, nsLabel("没有可用的网卡，只能修改计算机名和工作组。",
				"No adapter is available; only the computer name and workgroup can be changed.")).
				FontSize(hintSize).TextColor(colTextMuted)
			return
		}
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ndDeviceTile(c, d.systemDevice)
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					longNameText(c, d.systemDevice.Name, "", bodySize, colText).Grow(1)
					ndStatusPill(c, d.systemDevice.StatusRaw)
				})
				nsTooltip(c, ui.Text(c, adapterTerm(d.systemDevice.TypeRaw)+"  "+ndDash(d.systemDevice.Description)).
					FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").
					MinWidth(0), d.systemDevice.Description)
			})
		})
		ui.Divider(c)
		ndFactRow(c, nsLabel("接口索引", "Interface index"), fmt.Sprintf("%d", d.systemDevice.Index))
		ndFactRow(c, nsLabel("接口跃点", "Interface metric"), ndMetricText(d.systemDevice.Metric))
		ndFactRow(c, nsLabel("连接状态", "Connection status"), adapterTerm(d.systemDevice.StatusRaw))
		ndFactRow(c, nsLabel("链路速率", "Link speed"), d.systemDevice.Speed)
	})

	ui.Column(c).Gap(6).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, nsLabel("MAC 地址", "MAC address")).FontSize(bodySize).
				FontWeight(weightHeading).TextColor(colLabel).SingleLine()
			ui.Spacer(c).Grow(1)
			nsTooltip(c, nsAction(c, "rotate", nsLabel("还原原始 MAC", "Restore original MAC"), func() {
				d.systemRestoreMAC = true
				d.systemError = ""
				d.systemPreview = false
			}), nsLabel("清除自定义 MAC，恢复网卡硬件原始地址；预览确认后执行",
				"Clear the custom MAC and restore the adapter's original hardware address; runs after preview confirmation")).
				Disabled(!d.systemHasMAC || d.systemRunning)
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			in := textField(c, &d.systemMAC, 0).Grow(1).
				Placeholder("AA-BB-CC-DD-EE-FF").
				Disabled(!d.systemHasMAC || d.systemRunning)
			if in.Changed() {
				d.systemRestoreMAC = false
				d.systemError = ""
				d.systemPreview = false
			}
			nsAction(c, "refresh", nsLabel("随机生成", "Random"), func() {
				d.systemMAC = macaddr.Format(macaddr.Random())
				d.systemRestoreMAC = false
				d.systemError = ""
				d.systemPreview = false
			}).Disabled(!d.systemHasMAC || d.systemRunning)
		})
		if !d.systemHasMAC {
			ui.Text(c, nsLabel("当前网卡没有可编辑的 MAC 地址。",
				"There is no editable MAC address for the selected or available adapter.")).
				FontSize(hintSize).TextColor(colTextMuted)
		} else if d.systemRestoreMAC {
			ui.Text(c, nsLabel("已选择还原原始 MAC；直接编辑上方输入框可改为填写新的 MAC。",
				"Original MAC restore is selected; editing the field above switches back to a custom MAC.")).
				FontSize(hintSize).TextColor(colAccent)
		}
	})
	ui.Text(c, nsLabel(
		"修改计算机名、工作组通常需要重启电脑；修改或还原 MAC 会短暂重启网卡并中断连接。",
		"Changing the computer name or workgroup usually requires a restart; changing or restoring the MAC briefly restarts the adapter and interrupts the link.")).
		FontSize(hintSize).TextColor(colTextMuted)
}

func (a *App) ndSystemPreviewBody(c *ui.Context, d *deviceDialogState, compact bool) {
	if d.systemHasAdapter {
		ndCardBody(c, func() {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ndDeviceTile(c, d.systemDevice)
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					longNameText(c, d.systemDevice.Name, "", bodySize, colText).Grow(1)
					nsTooltip(c, ui.Text(c, adapterTerm(d.systemDevice.TypeRaw)+"  "+ndDash(d.systemDevice.Description)).
						FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").
						MinWidth(0), d.systemDevice.Description)
				})
			})
		})
	}
	ui.Text(c, nsLabel("当前值 → 修改后", "Current value → after change")).
		FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
	for _, row := range d.systemPlan.Rows {
		row := row
		ndCardBody(c, func() {
			ui.Text(c, row.Label).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
			if compact {
				ui.Column(c).Gap(3).Children(func() {
					ui.Text(c, nsLabel("当前：", "Current: ")+row.Old).FontSize(hintSize).TextColor(colTextMuted)
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						nsIcon(c, "arrow", 14, colTextMuted)
						ui.Text(c, nsLabel("修改后：", "New: ")+row.New).FontSize(bodySize).
							FontWeight(weightHeading).TextColor(colAccent).Grow(1).MinWidth(0)
					})
				})
			} else {
				ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, row.Old).FontSize(bodySize).TextColor(colTextMuted)
					nsIcon(c, "arrow", 14, colTextMuted)
					ui.Text(c, row.New).FontSize(bodySize).FontWeight(weightHeading).
						TextColor(colAccent).Grow(1).MinWidth(0)
				})
			}
		})
	}
	ui.Text(c, nsLabel(
		"计算机名和工作组的修改通常需要重启电脑后生效；修改 MAC 会短暂中断网卡连接。",
		"Computer name and workgroup changes usually take effect after a restart; changing the MAC briefly interrupts the adapter link.")).
		FontSize(hintSize).TextColor(colTextMuted)
}
