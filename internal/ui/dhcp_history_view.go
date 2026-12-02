package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/hostsys"
	"netshift/internal/macaddr"
	"netshift/internal/model"
	"netshift/internal/netcfg"
)

const dhcpAdapterFilterAll = "全部网卡"

// dhcpHistoryRow is one entry of the history with its index in the full list,
// so a row's buttons act on the right entry whatever the filter shows.
type dhcpHistoryRow struct {
	index int
	entry model.DHCPHistoryEntry
}

// loadDHCPHistory reads the history from disk into the app and seeds the
// window's limit fields from it. A file that cannot be read is reported in
// dhcpHistoryErr and the window, never in the way of starting the app.
func (a *App) loadDHCPHistory() {
	h, err := a.store.LoadDHCPHistory()
	a.dhcpHistory = h
	if err != nil {
		a.dhcpHistoryErr = err.Error()
	} else {
		a.dhcpHistoryErr = ""
	}
	a.DHCPHist.AdapterFilter = dhcpAdapterFilterAll
	a.syncDHCPHistLimit()
}

// syncDHCPHistLimit copies the history's limit settings into the window's
// fields: the stored limit as text, and the 无限制 flag.
func (a *App) syncDHCPHistLimit() {
	a.DHCPHist.LimitText = a.dhcpHistory.LimitText()
	a.DHCPHist.Unlimited = a.dhcpHistory.Unlimited
}

// dhcpHistoryChipLabel is the main window's entry to the history: the count
// of entries when there are any.
func (a *App) dhcpHistoryChipLabel() string {
	if n := len(a.dhcpHistory.Entries); n > 0 {
		return fmt.Sprintf("DHCP 历史 (%d)", n)
	}
	return "DHCP 历史"
}

// dhcpHistoryCountLabel is the badge of the history window: the entries
// against the limit, or 无限制.
func (a *App) dhcpHistoryCountLabel() string {
	n := len(a.dhcpHistory.Entries)
	if a.dhcpHistory.Unlimited {
		return fmt.Sprintf("已记录 %d 条 · 无限制", n)
	}
	return fmt.Sprintf("已记录 %d / %d 条", n, a.dhcpHistory.EffectiveLimit())
}

// dhcpHistoryAdapterOptions lists the filter's choices: 全部网卡, then every
// adapter the history knows, the most recent first.
func (a *App) dhcpHistoryAdapterOptions() []string {
	seen := map[string]bool{}
	out := []string{dhcpAdapterFilterAll}
	for _, e := range a.dhcpHistory.Entries {
		if e.Adapter == "" || seen[e.Adapter] {
			continue
		}
		seen[e.Adapter] = true
		out = append(out, e.Adapter)
	}
	return out
}

// filteredDHCPHistory returns the entries the window shows: those of the
// selected adapter whose adapter, type, address, mask, gateway, DNS, MAC or
// source contains the query, case-insensitively.
func (a *App) filteredDHCPHistory() []dhcpHistoryRow {
	q := strings.ToLower(strings.TrimSpace(a.DHCPHist.Query))
	filter := strings.TrimSpace(a.DHCPHist.AdapterFilter)
	var out []dhcpHistoryRow
	for i, e := range a.dhcpHistory.Entries {
		if filter != "" && filter != dhcpAdapterFilterAll && e.Adapter != filter {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(dhcpHistorySearchText(e)), q) {
			continue
		}
		out = append(out, dhcpHistoryRow{index: i, entry: e})
	}
	return out
}

// dhcpHistorySearchText is what the search box matches an entry against.
func dhcpHistorySearchText(e model.DHCPHistoryEntry) string {
	return strings.Join([]string{e.Adapter, e.AdapterType, e.IP, e.Mask, e.Gateway,
		strings.Join(e.DNS, " "), e.MAC, e.Source, e.At.Format("2006-01-02 15:04:05")}, " ")
}

// DHCPHistoryView draws the DHCP lease history window: the limit and the
// filters on top, the entries as rows, and the actions in the footer.
func (a *App) DHCPHistoryView(c *ui.Context) {
	useTheme(c)
	// A filter whose adapter is gone from the history (deleted, cleared)
	// falls back to 全部网卡 rather than showing nothing forever.
	if a.DHCPHist.AdapterFilter != dhcpAdapterFilterAll && !stringInList(a.dhcpHistoryAdapterOptions(), a.DHCPHist.AdapterFilter) {
		a.DHCPHist.AdapterFilter = dhcpAdapterFilterAll
	}
	rows := a.filteredDHCPHistory()
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(colGap).Children(func() {
				panelHeader(c, "记录上限与筛选", 0, func() {
					pill(c, a.dhcpHistoryCountLabel(), colInfo, colInfoBg, colInfoBorder)
				}, func() {
					formRow(c, "保留上限:", func() {
						inlineField(c, &a.DHCPHist.LimitText, 84, rowH-2, bodySize).Disabled(a.DHCPHist.Unlimited)
						if ui.Checkbox(c, &a.DHCPHist.Unlimited, "无限制").FontSize(bodySize).Changed() {
							a.saveDHCPHistoryLimit()
						}
						for _, n := range []int{50, 200, 500} {
							n := n
							quickChip(c, fmt.Sprint(n), false, func() { a.applyDHCPHistoryLimit(n, false) })
						}
						quickChip(c, "无限制", false, func() { a.applyDHCPHistoryLimit(0, true) })
						ui.Spacer(c).Grow(1)
						primaryButton(c, "保存上限", 92, a.saveDHCPHistoryLimit)
					})
					formRow(c, "筛选记录:", func() {
						searchField(c, &a.DHCPHist.Query, "按网卡、IP、网关、DNS、MAC 或来源筛选").Grow(1)
						ui.Select(c, &a.DHCPHist.AdapterFilter, a.dhcpHistoryAdapterOptions()).Width(200).Height(rowH - 2).FontSize(bodySize)
					})
					hint(c, "上限为任意正整数（如 100、1000、10000），勾选「无限制」则永不裁剪；快捷值立即生效。")
					note(c, a.dhcpHistoryErr)
				})
				a.dhcpHistoryListPanel(c, rows)
			})
		})
		footerBar(c, func() {
			button(c, "立即采集当前", 124, a.collectDHCPNow).Disabled(a.busyNow())
			button(c, "复制全部", 96, func() { a.copyAllDHCPHistory(c) }).Disabled(len(a.dhcpHistory.Entries) == 0)
			dangerButton(c, "清空历史", 96, func() { a.DHCPHist.ConfirmClear = true }).Disabled(len(a.dhcpHistory.Entries) == 0)
			ui.Spacer(c).Grow(1)
			button(c, "关闭", 84, func() { a.closeWindow("dhcp-history") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
	if a.DHCPHist.ConfirmClear {
		res := ui.AlertDialog(c, &a.DHCPHist.ConfirmClear, "确认清空 DHCP 历史",
			fmt.Sprintf("将删除全部 %d 条 DHCP 自动获取记录（保留上限设置不变），此操作不可恢复。\n确定清空吗？", len(a.dhcpHistory.Entries)),
			"取消", "确认清空")
		if res == 1 {
			a.clearDHCPHistory()
		}
	}
}

// dhcpHistoryListPanel draws the entries: a header row and one card per
// entry with its lease and the 填入静态 / 复制 / 删除 buttons.
func (a *App) dhcpHistoryListPanel(c *ui.Context, rows []dhcpHistoryRow) {
	// The header and the rows share these column widths.
	const (
		colTime   float32 = 132
		colIf     float32 = 104
		colIP     float32 = 152
		colGw     float32 = 100
		colAction float32 = 172
	)
	headerRight := func() {
		if strings.TrimSpace(a.DHCPHist.Query) != "" || a.DHCPHist.AdapterFilter != dhcpAdapterFilterAll {
			pill(c, fmt.Sprintf("筛选出 %d 条", len(rows)), colWarn, colWarnBg, colWarnBorder)
			quickChip(c, "清除筛选", false, func() {
				a.DHCPHist.Query = ""
				a.DHCPHist.AdapterFilter = dhcpAdapterFilterAll
			})
		}
	}
	panelHeader(c, "DHCP 自动获取记录", 0, headerRight, func() {
		headerCell := func(label string, width float32) {
			ui.Text(c, label).Width(width).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
		}
		// The header sits over the rows' content: a row card has a 1px border
		// around the same padding, so the header takes one pixel more.
		ui.Row(c).Height(24).PaddingX(7).Gap(6).AlignItems(ui.Center).Children(func() {
			headerCell("时间", colTime)
			headerCell("网卡", colIf)
			headerCell("IPv4 / 掩码", colIP)
			headerCell("默认网关", colGw)
			ui.Text(c, "DNS").Grow(1).MinWidth(0).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
			ui.Box(c).Width(colAction)
		})
		switch {
		case len(a.dhcpHistory.Entries) == 0:
			ui.Column(c).PaddingY(14).Gap(4).Children(func() {
				hint(c, "暂无 DHCP 自动获取记录。")
				hint(c, "网卡通过 DHCP 获取到有效 IPv4 后会自动记录在此处（169.254 自动地址不计入），也可点击下方「立即采集当前」。")
			})
		case len(rows) == 0:
			ui.Column(c).PaddingY(14).Gap(4).Children(func() {
				hint(c, "没有匹配当前筛选条件的记录。")
			})
		default:
			ui.Column(c).Gap(4).Children(func() {
				for _, row := range rows {
					a.dhcpHistoryRow(c, row, colTime, colIf, colIP, colGw, colAction)
				}
			})
		}
	}).Grow(1)
}

// dhcpHistoryRow draws one entry as a two-line card on the table columns.
func (a *App) dhcpHistoryRow(c *ui.Context, row dhcpHistoryRow, colTime, colIf, colIP, colGw, colAction float32) {
	e := row.entry
	ui.Row(c.Key(fmt.Sprintf("dhcp-%d-%s-%s", row.index, e.Adapter, e.IP))).Height(44).PaddingX(6).Gap(6).
		AlignItems(ui.Center).Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
		ui.Column(c).Width(colTime).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, e.At.Format("2006-01-02 15:04:05")).FontSize(hintSize).TextColor(colText).
				SingleLine().Ellipsis("…").MinWidth(0)
			ui.Text(c, emptyDash(e.Source)).FontSize(hintSize).TextColor(colTextMuted).
				SingleLine().Ellipsis("…").MinWidth(0).Tooltip("来源：" + e.Source)
		})
		ui.Column(c).Width(colIf).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, e.Adapter).FontSize(bodySize).TextColor(colText).SingleLine().Ellipsis("…").MinWidth(0)
			ui.Text(c, e.AdapterType).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0)
		})
		ui.Column(c).Width(colIP).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, e.IP).FontSize(bodySize).TextColor(colText).SingleLine().Ellipsis("…").MinWidth(0)
			ui.Text(c, dhcpMaskLabel(e.Mask)).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0)
		})
		ui.Text(c, emptyDash(e.Gateway)).Width(colGw).FontSize(hintSize).TextColor(colText).SingleLine().Ellipsis("…").MinWidth(0)
		ui.Text(c, emptyDash(strings.Join(e.DNS, ", "))).Grow(1).MinWidth(0).FontSize(hintSize).TextColor(colText).
			SingleLine().Ellipsis("…").MinWidth(0).Tooltip("DNS：" + strings.Join(e.DNS, ", "))
		ui.Row(c).Width(colAction).Gap(4).AlignItems(ui.Center).Justify(ui.End).Children(func() {
			quickChip(c, "填入静态", false, func() { a.fillStaticFromDHCP(e) }).
				Tooltip("将该记录的 IP / 掩码 / 网关 / DNS 填入主界面并切为「使用以下地址」")
			quickChip(c, "复制", false, func() { a.copyDHCPEntry(c, e) })
			dangerChip(c, "删除", false, func() { a.deleteDHCPEntryAt(row.index) })
		})
	})
}

// dhcpMaskLabel is the mask line of a row: the mask and its prefix length.
func dhcpMaskLabel(mask string) string {
	mask = strings.TrimSpace(mask)
	if mask == "" {
		return "-"
	}
	if p := model.MaskPrefix(mask); p >= 0 {
		return fmt.Sprintf("%s (/%d)", mask, p)
	}
	return mask
}

// applyDHCPHistoryLimit is a limit chip: it sets the fields and saves at once.
func (a *App) applyDHCPHistoryLimit(limit int, unlimited bool) {
	a.DHCPHist.Unlimited = unlimited
	if !unlimited {
		a.DHCPHist.LimitText = strconv.Itoa(limit)
	}
	a.saveDHCPHistoryLimit()
}

// saveDHCPHistoryLimit applies the limit fields to the history and saves it.
// Anything but a positive whole number is refused, and the fields go back to
// the saved settings so the window never shows a limit the file does not have.
func (a *App) saveDHCPHistoryLimit() {
	unlimited := a.DHCPHist.Unlimited
	limit := a.dhcpHistory.Limit
	if !unlimited {
		n, err := strconv.Atoi(strings.TrimSpace(a.DHCPHist.LimitText))
		if err != nil || n < 1 {
			a.syncDHCPHistLimit()
			a.setStatus("✗ 保留条数必须为大于 0 的整数")
			return
		}
		limit = n
	}
	if err := a.dhcpHistory.SetLimit(limit, unlimited); err != nil {
		a.syncDHCPHistLimit()
		a.setStatus("✗ " + err.Error())
		return
	}
	a.syncDHCPHistLimit()
	if err := a.store.SaveDHCPHistory(a.dhcpHistory); err != nil {
		a.setStatus("✗ 保存 DHCP 历史失败：" + err.Error())
		return
	}
	if unlimited {
		a.setStatus("✓ 已设为无限制：DHCP 历史不再裁剪")
	} else {
		a.setStatus(fmt.Sprintf("✓ 保留上限已保存：%d 条", limit))
	}
}

// fillStaticFromDHCP puts a record's lease into the main window as a static
// configuration, ready to apply.
func (a *App) fillStaticFromDHCP(e model.DHCPHistoryEntry) {
	a.Form.Mode = 1
	a.Form.IP = strings.TrimSpace(e.IP)
	a.Form.Mask = strings.TrimSpace(e.Mask)
	a.Form.Gateway = strings.TrimSpace(e.Gateway)
	a.Form.DNS1, a.Form.DNS2 = "", ""
	if len(e.DNS) > 0 {
		a.Form.DNS1 = e.DNS[0]
	}
	if len(e.DNS) > 1 {
		a.Form.DNS2 = e.DNS[1]
	}
	a.loadAdvancedFromForm()
	msg := fmt.Sprintf("✓ 已将 %s 填入主界面静态 IP，确认后点「应用配置」", a.Form.IP)
	if ad, ok := a.currentAdapterOK(); ok && e.Adapter != "" && e.Adapter != ad.Name {
		msg += fmt.Sprintf("（记录来自网卡 %s，当前网卡为 %s）", e.Adapter, ad.Name)
	}
	a.setStatus(msg)
}

// dhcpHistoryEntryText is one entry as plain text, for the clipboard.
func dhcpHistoryEntryText(e model.DHCPHistoryEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "时间：%s\n", e.At.Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "网卡：%s", emptyDash(e.Adapter))
	if e.AdapterType != "" {
		fmt.Fprintf(&b, "（%s）", e.AdapterType)
	}
	b.WriteByte('\n')
	fmt.Fprintf(&b, "IPv4：%s\n", e.IP)
	fmt.Fprintf(&b, "子网掩码：%s\n", emptyDash(e.Mask))
	fmt.Fprintf(&b, "默认网关：%s\n", emptyDash(e.Gateway))
	fmt.Fprintf(&b, "DNS：%s\n", emptyDash(strings.Join(e.DNS, ", ")))
	fmt.Fprintf(&b, "MAC：%s\n", emptyDash(macaddr.Format(e.MAC)))
	fmt.Fprintf(&b, "来源：%s", emptyDash(e.Source))
	return b.String()
}

// copyDHCPEntry copies one record to the clipboard.
func (a *App) copyDHCPEntry(c *ui.Context, e model.DHCPHistoryEntry) {
	c.WriteClipboard(dhcpHistoryEntryText(e))
	a.setStatus("✓ 已复制 " + e.IP + " 的记录到剪贴板")
}

// copyAllDHCPHistory copies every record to the clipboard, newest first.
func (a *App) copyAllDHCPHistory(c *ui.Context) {
	if len(a.dhcpHistory.Entries) == 0 {
		a.setStatus("✗ 暂无 DHCP 历史记录可复制")
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "NetShift DHCP 历史记录（共 %d 条）\n", len(a.dhcpHistory.Entries))
	for i, e := range a.dhcpHistory.Entries {
		fmt.Fprintf(&b, "\n#%d\n", i+1)
		b.WriteString(dhcpHistoryEntryText(e))
		b.WriteByte('\n')
	}
	c.WriteClipboard(b.String())
	a.setStatus(fmt.Sprintf("✓ 已复制全部 %d 条 DHCP 历史记录到剪贴板", len(a.dhcpHistory.Entries)))
}

// deleteDHCPEntryAt removes one record of the full list and saves.
func (a *App) deleteDHCPEntryAt(index int) {
	if !a.dhcpHistory.DeleteAt(index) {
		return
	}
	if err := a.store.SaveDHCPHistory(a.dhcpHistory); err != nil {
		a.setStatus("✗ 保存 DHCP 历史失败：" + err.Error())
		return
	}
	a.setStatus(fmt.Sprintf("✓ 已删除 1 条 DHCP 记录，剩余 %d 条", len(a.dhcpHistory.Entries)))
}

// clearDHCPHistory removes every record; the limit settings stay.
func (a *App) clearDHCPHistory() {
	n := len(a.dhcpHistory.Entries)
	a.dhcpHistory.Clear()
	if err := a.store.SaveDHCPHistory(a.dhcpHistory); err != nil {
		a.setStatus("✗ 保存 DHCP 历史失败：" + err.Error())
		return
	}
	a.setStatus(fmt.Sprintf("✓ 已清空 %d 条 DHCP 历史记录（保留上限设置未变）", n))
}

// collectDHCPNow records the selected adapter's current lease on request,
// even when it is unchanged. Without a window (tests, or before the main
// window is up) the cached adapter list stands in for a fresh one.
func (a *App) collectDHCPNow() {
	name := a.adapter
	if name == "" {
		a.setStatus("✗ 没有可用的网卡")
		return
	}
	report := func(list []netcfg.Adapter) string {
		ad, found := adapterByName(list, name)
		if !found {
			return "✗ 未检测到网卡 [" + name + "]"
		}
		if ok, reason := a.dhcpRecordable(ad); !ok {
			return "⚠ [" + name + "] " + reason + "，未采集"
		}
		return fmt.Sprintf("✓ 已采集 [%s] 当前 DHCP 租约：%s", name, ad.UsableIPv4())
	}
	if a.main == nil {
		list := a.allAdapters
		if len(list) == 0 {
			list = a.adapters
		}
		// Recorded before the refresh so the passive recorder adds no twin.
		a.recordDHCPFromAdapters(list, "手动采集", name)
		a.applyRefreshedData(list, a.host, false)
		a.setStatus(report(list))
		return
	}
	a.async("正在采集当前网卡的 DHCP 租约…", func() (string, error) {
		list, err := netcfg.List()
		if err != nil {
			return "", err
		}
		host, _ := hostsys.Current()
		msg := report(list)
		a.post(func() {
			a.recordDHCPFromAdapters(list, "手动采集", name)
			a.applyRefreshedData(list, host, false)
			a.RefreshTrayMenu()
			a.setStatus(msg)
		})
		return "", nil
	})
}

// stringInList reports whether list holds s exactly.
func stringInList(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
