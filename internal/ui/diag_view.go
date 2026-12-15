package ui

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"
)

// DiagView draws the one-click connectivity diagnostic window: concurrent
// gateway / DNS / internet reachability + custom TCP port tester.
func (a *App) DiagView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	ad := a.currentAdapter()
	gw := firstOr(ad.Gateways)
	headerRight := func() {
		if a.Diag.Running {
			pill(c, nsLabel("正在诊断", "Running"), colInfo, colInfoBg, colInfoBorder)
		} else if !a.Diag.Report.At.IsZero() {
			pill(c, nsLabel("更新于 ", "Updated ")+a.Diag.Report.At.Format("15:04:05"), colTextMuted, colSurfaceSubtle, colBorderSoft)
		}
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(colGap).Children(func() {
				a.localDiagnosticPanel(c)
				nsSection(c, "network", tr("diag.basic.title"), nsLabel("测试网关、DNS 解析与外网连通性；结果使用系统路由与解析器，未绑定到单张网卡，无应答时状态为未知。", "Tests gateway, DNS resolution and internet connectivity; results use the system routing table and resolver rather than a single adapter, and no reply is reported as unknown."), headerRight, func() {
					if ctx := a.diagnosticContext(); ctx != "" {
						hint(c, ctx)
					}
					toolFormRow(c, tr("diag.dns"), func() {
						textField(c, &a.Diag.DNSArg, 0).Grow(1).MinWidth(0).Placeholder("www.baidu.com")
					})
					toolFormRow(c, tr("diag.internet"), func() {
						monoField(c, &a.Diag.InternetArg, 0).Grow(1).MinWidth(0).Placeholder("223.5.5.5")
					})
					toolFormRow(c, nsLabel("检测网关：", "Gateway:"), func() {
						longNameText(c, emptyDash(gw), monoFont, bodySize, colText).Grow(1)
						primaryButton(c, tr("diag.run"), localeWidth(132, 162), a.runBasicDiag).Disabled(a.Diag.Running)
					})
					if len(a.Diag.Report.Items) > 0 {
						ui.Column(c).Children(func() {
							for _, it := range a.Diag.Report.Items {
								diagResultRow(c, it.Name, it.Target, it.Detail, it.OK)
							}
						})
					}
				})

				nsSection(c, "port", tr("diag.tcp.title"), nsLabel("对指定主机与端口发起 TCP 连接探测；结果仅表示探测当时该端口是否可连接。", "Probes TCP connectivity to the given host and port; the result only reports whether the port was connectable at that moment."), func() {
					if a.Diag.PortRunning {
						pill(c, nsLabel("正在探测", "Checking"), colInfo, colInfoBg, colInfoBorder)
					} else if count := len(a.Diag.PortResults); count > 0 {
						pill(c, fmt.Sprintf(nsLabel("%d 条记录", "%d results"), count), colTextMuted, colSurfaceSubtle, colBorderSoft)
					}
				}, func() {
					toolFormRow(c, tr("diag.host"), func() {
						monoField(c, &a.Diag.PortHost, 0).Grow(1).MinWidth(0).Placeholder(nsLabel("IP 地址或域名", "IP address or host name"))
					})
					toolFormRow(c, tr("diag.port"), func() {
						monoField(c, &a.Diag.PortNum, 0).Grow(1).MinWidth(0).Placeholder("80")
						button(c, tr("diag.probe"), localeWidth(132, 162), func() {
							a.runPortProbe(a.Diag.PortHost, parsePortText(a.Diag.PortNum))
						}).Disabled(a.Diag.PortRunning)
					})
					toolField(c, nsLabel("常用端口：", "Presets:"), func() {
						ports := []struct {
							port  int
							label string
						}{
							{22, "22 SSH"},
							{80, "80 HTTP"},
							{443, "443 HTTPS"},
							{445, "445 SMB"},
							{3306, "3306 MySQL"},
							{3389, "3389 RDP"},
						}
						toolChoiceGrid(c, len(ports), 3, 9*hintSize, func() {
							for _, p := range ports {
								quickChip(c, p.label, a.Diag.PortRunning, func() {
									a.Diag.PortNum = strconv.Itoa(p.port)
									a.runPortProbe(a.Diag.PortHost, p.port)
								}).Height(rowH - 2)
							}
						})
					})
					if len(a.Diag.PortResults) > 0 {
						toolList(c, nsLabel("端口记录", "Port results"), len(a.Diag.PortResults), 5, rowH+6, func() {
							for i, it := range a.Diag.PortResults {
								diagResultRow(c.Key(fmt.Sprintf("port-%d-%s", i, it.Target)), "", it.Target, it.Detail, it.OK)
							}
						})
					}
				})
			})
		})
		footerBar(c, func() {
			button(c, tr("diag.clear"), localeWidth(136, 172), func() {
				a.Diag.PortResults = nil
				a.setStatus("已清空端口探测记录")
			}).Disabled(len(a.Diag.PortResults) == 0)
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("diag") })
		})
		statusBar(c, a.statusText(), a.Version(), a.Diag.Running || a.Diag.PortRunning)
	})
}

// 地址与结论分列，长错误可换行；连接失败不推断端口关闭。
func diagResultRow(c *ui.Context, name, target, detail string, ok bool) {
	toolDataRow(c).PaddingY(5).Children(func() {
		ui.Row(c).Width(localeWidth(70, 94)).Shrink(0).Center().Children(func() {
			switch {
			case ok && name == "":
				pill(c, nsLabel("已连接", "Connected"), colSuccess, colSuccessBg, colSuccessBorder)
			case ok:
				pill(c, nsLabel("正常", "OK"), colSuccess, colSuccessBg, colSuccessBorder)
			case name == "":
				pill(c, nsLabel("未连接", "Failed"), colDanger, colDangerBg, colDangerBorder)
			default:
				pill(c, nsLabel("未知", "Unknown"), colWarn, colWarnBg, colWarnBorder)
			}
		})
		if name != "" {
			longNameText(c, name, "", bodySize, colText).Width(82)
		}
		longNameText(c, target, monoFont, hintSize, colLabel).Width(160)
		ui.Text(c, detail).Grow(1).MinWidth(0).FontSize(hintSize).TextColor(colTextMuted).Wrap()
	})
}
