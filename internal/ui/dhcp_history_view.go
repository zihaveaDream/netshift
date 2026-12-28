package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/hostsys"
	"netshift/internal/macaddr"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

const dhcpAdapterFilterAll = "全部网卡"

// dhcpHistoryPageSize is how many rows the history list draws at a time;
// the pager moves by one page. The default limit of 50 fits one page.
const dhcpHistoryPageSize = 50

// dhcpHistoryRow is one entry of the history with its index in the full list,
// so a row's buttons act on the right entry whatever the filter shows. The
// entry itself is the record's identity: a button drawn for it finds it again
// by record, even when a refresh has moved it since. When 合并同配置展示 is on
// a row is one configuration: entry is its newest record, firstAt/lastAt and
// count carry the group's summary, and indices/entries list every record of
// the group (newest first).
type dhcpHistoryRow struct {
	index       int
	entry       model.DHCPHistoryEntry
	firstAt     time.Time
	lastAt      time.Time
	count       int
	merged      bool
	indices     []int
	entries     []model.DHCPHistoryEntry
	favorites   int
	allFavorite bool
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
		return fmt.Sprintf("%s (%d)", tr("main.dhcp.history"), n)
	}
	return tr("main.dhcp.history")
}

// dhcpHistoryCountLabel is the badge of the history window: the entries
// against the limit, or 无限制.
func (a *App) dhcpHistoryCountLabel() string {
	n := len(a.dhcpHistory.Entries)
	if a.dhcpHistory.Unlimited {
		return fmt.Sprintf("已记录 %d 条（无限制）", n)
	}
	return fmt.Sprintf("已记录 %d / %d 条", n, a.dhcpHistory.EffectiveLimit())
}

// dhcpHistoryAdapterOptions lists the filter's choices: 全部网卡, then every
// adapter the history knows, the most recent first (the history's cached list).
func (a *App) dhcpHistoryAdapterOptions() []string {
	adapters := a.dhcpHistory.Adapters()
	out := make([]string, 0, len(adapters)+1)
	out = append(out, dhcpAdapterFilterAll)
	return append(out, adapters...)
}

// dhcpHistoryFilteredIndices returns the indices in the history that pass
// the query, adapter and 只看收藏 filters, newest first.
func (a *App) dhcpHistoryFilteredIndices() []int {
	adapter := strings.TrimSpace(a.DHCPHist.AdapterFilter)
	if adapter == dhcpAdapterFilterAll {
		adapter = ""
	}
	idx := a.dhcpHistory.Filter(a.DHCPHist.Query, adapter)
	if !a.DHCPHist.FavoritesOnly {
		return idx
	}
	out := make([]int, 0, len(idx))
	for _, j := range idx {
		if j >= 0 && j < len(a.dhcpHistory.Entries) && a.dhcpHistory.Entries[j].Favorite {
			out = append(out, j)
		}
	}
	return out
}

// filteredDHCPHistory returns the entries the window shows: those of the
// selected adapter whose search text (see model.DHCPHistoryEntry.SearchText)
// contains the query, case-insensitively, optionally only favorites, and when
// 合并同配置展示 is on one row per configuration (see MergeConfigs). The
// history answers from its index, so a frame costs one lookup, not a scan; the
// rows carry the entry's index in the full list.
func (a *App) filteredDHCPHistory() []dhcpHistoryRow {
	indices := a.dhcpHistoryFilteredIndices()
	if a.DHCPHist.MergeSameConfig {
		groups := a.dhcpHistory.MergeConfigs(indices)
		out := make([]dhcpHistoryRow, len(groups))
		for i, g := range groups {
			rep := g.Entry
			rep.FirstAt, rep.LastAt, rep.Count = g.FirstAt, g.LastAt, g.Count
			row := dhcpHistoryRow{entry: rep, firstAt: g.FirstAt, lastAt: g.LastAt, count: g.Count,
				merged: true, indices: g.Indices, favorites: g.Favorites, allFavorite: g.AllFavorite}
			if len(g.Indices) > 0 {
				row.index = g.Indices[0]
			}
			row.entries = make([]model.DHCPHistoryEntry, 0, len(g.Indices))
			for _, j := range g.Indices {
				if j >= 0 && j < len(a.dhcpHistory.Entries) {
					row.entries = append(row.entries, a.dhcpHistory.Entries[j])
				}
			}
			out[i] = row
		}
		return out
	}
	out := make([]dhcpHistoryRow, len(indices))
	for i, j := range indices {
		e := a.dhcpHistory.Entries[j]
		row := dhcpHistoryRow{index: j, entry: e, firstAt: e.EffectiveFirstAt(), lastAt: e.EffectiveLastAt(),
			count: e.EffectiveCount(), allFavorite: e.Favorite}
		if e.Favorite {
			row.favorites = 1
		}
		out[i] = row
	}
	return out
}

// dhcpHistoryRowsForIndices builds rows for just the given slice of filtered
// indices; the view calls it with the current page only so a frame costs one
// page, not the whole history. Single rows carry no per-row entry slices: only
// merged groups need them for group actions.
func (a *App) dhcpHistoryRowsForIndices(indices []int) []dhcpHistoryRow {
	out := make([]dhcpHistoryRow, 0, len(indices))
	for _, j := range indices {
		if j < 0 || j >= len(a.dhcpHistory.Entries) {
			continue
		}
		e := a.dhcpHistory.Entries[j]
		row := dhcpHistoryRow{index: j, entry: e, firstAt: e.EffectiveFirstAt(), lastAt: e.EffectiveLastAt(),
			count: e.EffectiveCount(), allFavorite: e.Favorite}
		if e.Favorite {
			row.favorites = 1
		}
		out = append(out, row)
	}
	return out
}

// dhcpHistoryRowsForGroups builds page rows from merged groups that were
// already cut to the current page.
func (a *App) dhcpHistoryRowsForGroups(groups []model.DHCPLeaseGroup) []dhcpHistoryRow {
	out := make([]dhcpHistoryRow, 0, len(groups))
	for _, g := range groups {
		rep := g.Entry
		rep.FirstAt, rep.LastAt, rep.Count = g.FirstAt, g.LastAt, g.Count
		row := dhcpHistoryRow{entry: rep, firstAt: g.FirstAt, lastAt: g.LastAt, count: g.Count,
			merged: true, favorites: g.Favorites, allFavorite: g.AllFavorite}
		if len(g.Indices) > 0 {
			row.index = g.Indices[0]
		}
		row.entries = make([]model.DHCPHistoryEntry, 0, len(g.Indices))
		for _, j := range g.Indices {
			if j >= 0 && j < len(a.dhcpHistory.Entries) {
				row.entries = append(row.entries, a.dhcpHistory.Entries[j])
			}
		}
		out = append(out, row)
	}
	return out
}

// dhcpHistoryPage is the slice of rows the list draws: the current page. A
// query or filter other than the one the page was turned for starts over at
// the first page; a list that shrank clamps the page to its last one.
func (a *App) dhcpHistoryPage(total int) (start, end int) {
	s := &a.DHCPHist
	if s.Query != s.pageQuery || s.AdapterFilter != s.pageFilter || s.MergeSameConfig != s.pageMerge || s.FavoritesOnly != s.pageFav {
		s.Page = 0
		s.pageQuery, s.pageFilter = s.Query, s.AdapterFilter
		s.pageMerge, s.pageFav = s.MergeSameConfig, s.FavoritesOnly
	}
	pages := (total + dhcpHistoryPageSize - 1) / dhcpHistoryPageSize
	if pages < 1 {
		pages = 1
	}
	if s.Page >= pages {
		s.Page = pages - 1
	}
	start = s.Page * dhcpHistoryPageSize
	if start > total {
		start = total
	}
	end = start + dhcpHistoryPageSize
	if end > total {
		end = total
	}
	return start, end
}

// DHCPHistoryView draws the DHCP lease history window: the limit and the
// filters on top, the entries as rows, one page at a time, and the actions in
// the footer.
func (a *App) DHCPHistoryView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	// The filter's choices, read once per frame: a filter whose adapter is
	// gone from the history (deleted, cleared) falls back to 全部网卡 rather
	// than showing nothing forever.
	options := a.dhcpHistoryAdapterOptions()
	if a.DHCPHist.AdapterFilter != dhcpAdapterFilterAll && !stringInList(options, a.DHCPHist.AdapterFilter) {
		a.DHCPHist.AdapterFilter = dhcpAdapterFilterAll
	}
	indices := a.dhcpHistoryFilteredIndices()
	rawCount := len(indices)
	totalRows := rawCount
	var rows []dhcpHistoryRow
	if a.DHCPHist.MergeSameConfig {
		groups := a.dhcpHistory.MergeConfigs(indices)
		totalRows = len(groups)
		start, end := a.dhcpHistoryPage(totalRows)
		rows = a.dhcpHistoryRowsForGroups(groups[start:end])
	} else {
		start, end := a.dhcpHistoryPage(totalRows)
		rows = a.dhcpHistoryRowsForIndices(indices[start:end])
	}
	_, height := c.Size()
	// 常规窗口只滚动记录；极矮窗口或读取错误时，整页滚动以保留所有操作。
	pinned := height >= 390+4*rowH && a.dhcpHistoryErr == ""
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		content := func() {
			nsSection(c, "sliders", tr("dhcp.limit.title"), nsLabel("保留上限为任意正整数，勾选「无限制」则永不裁剪；快捷值立即生效。收藏的记录永不裁剪；首次/最近时间与获取次数按同一网卡同一配置累计，被动刷新不增加次数。", "The retention limit accepts any positive integer; checking Unlimited never trims and quick values apply immediately. Favorites are never trimmed; first/latest time and count are accumulated per adapter and configuration, and passive refreshes do not increase the count."), func() {
				pill(c, a.dhcpHistoryCountLabel(), colInfo, colInfoBg, colInfoBorder)
				if favs := a.dhcpHistoryFavoriteCount(); favs > 0 {
					pill(c, fmt.Sprintf("收藏 %d 条（不参与裁剪）", favs), colWarn, colWarnBg, colWarnBorder)
				}
			}, func() {
				toolFormRow(c, "保留上限：", func() {
					monoField(c, &a.DHCPHist.LimitText, 84).Disabled(a.DHCPHist.Unlimited || a.busyNow())
					if ui.Checkbox(c, &a.DHCPHist.Unlimited, "无限制").FontSize(bodySize).Disabled(a.busyNow()).Changed() {
						a.saveDHCPHistoryLimit()
					}
					for _, n := range []int{50, 200, 500} {
						n := n
						quickChip(c, fmt.Sprint(n), a.busyNow(), func() { a.applyDHCPHistoryLimit(n, false) }).Width(54).Height(rowH - 4)
					}
					ui.Spacer(c).Grow(1)
					button(c, tr("dhcp.save_limit"), localeWidth(104, 114), a.saveDHCPHistoryLimit).Disabled(a.busyNow())
				})
				toolFormRow(c, "筛选记录：", func() {
					nsTooltip(c, searchField(c, &a.DHCPHist.Query, nsLabel("搜索网卡、地址或备注", "Search adapters, addresses or notes")).Grow(1).MinWidth(0), nsLabel("支持网卡、IP、网关、DNS、MAC、GUID、服务器或备注", "Search by adapter, IP, gateway, DNS, MAC, GUID, server or note"))
					ui.Select(c, &a.DHCPHist.AdapterFilter, options).Width(200).Height(rowH - 2).FontSize(bodySize)
				})
				toolFormRow(c, "显示选项：", func() {
					ui.Checkbox(c, &a.DHCPHist.MergeSameConfig, "合并同配置展示").FontSize(bodySize)
					ui.Box(c).Width(colGap)
					ui.Checkbox(c, &a.DHCPHist.FavoritesOnly, "只看收藏").FontSize(bodySize)
				})
				note(c, a.dhcpHistoryErr)
			}).Shrink(0)
			a.dhcpHistoryListPanel(c, rows, rawCount, totalRows, pinned)
		}
		if pinned {
			ui.Column(c).Grow(1).MinHeight(0).Padding(windowPad).Gap(colGap).Children(content)
		} else {
			ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
				ui.Column(c).Padding(windowPad).Gap(colGap).Children(content)
			})
		}
		footerBar(c, func() {
			primaryButton(c, tr("dhcp.collect"), 124, a.collectDHCPNow).Disabled(a.busyNow())
			button(c, tr("dhcp.copy_all"), 124, func() { a.copyAllDHCPHistory(c) }).Disabled(len(a.dhcpHistory.Entries) == 0)
			dangerButton(c, tr("dhcp.clear"), 124, func() { a.DHCPHist.ConfirmClear = true }).Disabled(len(a.dhcpHistory.Entries) == 0 || a.busyNow())
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("dhcp-history") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow() || a.DHCPHist.exporting)
	})
	if a.DHCPHist.ConfirmClear {
		res := ui.AlertDialog(c, &a.DHCPHist.ConfirmClear, "确认清空 DHCP 历史",
			fmt.Sprintf("将删除全部 %d 条 DHCP 自动获取记录（保留上限设置不变），此操作不可恢复。\n确定清空吗？", len(a.dhcpHistory.Entries)),
			"取消", "确认清空")
		if res == 1 {
			a.clearDHCPHistory()
		}
	}
	if a.DHCPHist.ConfirmExport {
		path := a.DHCPHist.PendingExport
		res := ui.AlertDialog(c, &a.DHCPHist.ConfirmExport, "确认覆盖导出文件",
			fmt.Sprintf("文件已存在：\n%s\n\n覆盖后该文件原有内容将被替换，确定覆盖吗？", path),
			"取消", "确认覆盖")
		switch res {
		case 1:
			doc := a.DHCPHist.exportSnapshot
			a.DHCPHist.exportSnapshot = nil
			a.DHCPHist.PendingExport = ""
			a.writeDHCPExport(path, doc, true)
		case 0:
			a.DHCPHist.exportSnapshot = nil
			a.DHCPHist.PendingExport = ""
			a.setStatus("已取消导出，原文件保持不变")
		default:
			if !a.DHCPHist.ConfirmExport {
				a.DHCPHist.exportSnapshot = nil
				a.DHCPHist.PendingExport = ""
			}
		}
	}
}

// 表头、记录和操作共用列宽。先给地址和操作留足空间，额外宽度分给网卡与 DNS。
type dhcpColumns struct {
	detail, stamp, adapter, ip, gateway, actions, gap float32
	stackActions                                      bool
}

func dhcpColumnsFor(width float32) dhcpColumns {
	inner := width - 2*(windowPad+panelPad+1+7)
	g := dhcpColumns{
		detail: 24, stamp: 6 * bodySize, ip: 12 * hintSize, gateway: 9 * hintSize,
		actions: 13*bodySize + 2*unit, gap: 6,
	}
	available := func() float32 {
		return inner - g.detail - g.stamp - g.ip - g.gateway - g.actions - 6*g.gap
	}
	if available() < 5*bodySize+9*hintSize {
		g.detail, g.stamp, g.gap = 22, 5.8*bodySize, 5
		g.gateway, g.actions = 8.5*hintSize, 12*bodySize+2*unit
	}
	room := available()
	if room < 4.8*bodySize+8.5*hintSize {
		g.stackActions = true
		room += g.actions + g.gap
	}
	g.adapter = min(12*bodySize, room-8.5*hintSize, max(4.8*bodySize, room*0.42))
	return g
}

func (a *App) dhcpHistoryListPanel(c *ui.Context, rows []dhcpHistoryRow, rawCount, totalRows int, pinned bool) {
	width, _ := c.Size()
	g := dhcpColumnsFor(width)
	filtered := strings.TrimSpace(a.DHCPHist.Query) != "" || a.DHCPHist.AdapterFilter != dhcpAdapterFilterAll || a.DHCPHist.FavoritesOnly
	headerRight := func() {
		if len(a.dhcpHistory.Entries) == 0 {
			return
		}
		if a.DHCPHist.MergeSameConfig {
			pill(c, fmt.Sprintf("筛选出 %d 条，合并为 %d 组", rawCount, totalRows), colInfo, colInfoBg, colInfoBorder)
		} else if filtered {
			pill(c, fmt.Sprintf("筛选出 %d 条", totalRows), colInfo, colInfoBg, colInfoBorder)
		}
		if filtered {
			quickChip(c, "清除筛选", false, func() {
				a.DHCPHist.Query = ""
				a.DHCPHist.AdapterFilter = dhcpAdapterFilterAll
				a.DHCPHist.FavoritesOnly = false
				a.DHCPHist.Page = 0
			})
			quickChip(c, "复制筛选", rawCount == 0, func() { a.copyFilteredDHCPHistory(c, a.filteredDHCPHistory()) })
		}
		nsTooltip(c, quickChip(c, "导出筛选", rawCount == 0 || a.DHCPHist.exporting || a.DHCPHist.ConfirmExport, a.startDHCPExport), "导出全部符合条件的原始记录，包含其他页和合并前的记录")
	}
	help := nsLabel("网卡通过 DHCP 获取有效 IPv4 后自动记录，排除 169.254 自动地址。点击行首箭头查看租约、获取次数与网卡标识。合并展示时，列表显示同配置的最新记录。", "Valid IPv4 leases are recorded automatically, excluding 169.254 addresses. Expand a row for lease details, acquisition times and adapter identity. Merged rows show the latest record.")
	nsSection(c, "history", tr("dhcp.list.title"), help, headerRight, func() {
		toolPager(c, &a.DHCPHist.Page, (totalRows+dhcpHistoryPageSize-1)/dhcpHistoryPageSize)
		toolHead(c).Gap(g.gap).Shrink(0).Children(func() {
			ui.Box(c).Width(g.detail).Shrink(0)
			toolHeading(c, nsLabel("时间", "Time"), g.stamp)
			toolHeading(c, nsLabel("网卡", "Adapter"), g.adapter)
			toolHeading(c, nsLabel("IPv4 / 掩码", "IPv4 / mask"), g.ip)
			toolHeading(c, nsLabel("默认网关", "Gateway"), g.gateway)
			toolHeading(c, "DNS", 0)
			if !g.stackActions {
				toolHeading(c, nsLabel("操作", "Actions"), g.actions).TextAlign(ui.Center)
			}
		})
		if len(a.dhcpHistory.Entries) == 0 {
			if a.dhcpHistoryErr == "" {
				toolEmpty(c, "clock", nsLabel("暂无 DHCP 自动获取记录。", "No DHCP leases yet"), nsLabel("选择「立即采集当前」读取现有租约", "Choose Collect now to read current leases"))
			}
			return
		}
		if len(rows) == 0 {
			toolEmpty(c, "search", nsLabel("没有匹配当前筛选条件的记录。", "No matching leases"), nsLabel("修改条件或清除筛选", "Edit or clear the filters"))
			return
		}
		body := func() {
			for _, row := range rows {
				a.dhcpHistoryRow(c, row, g)
			}
		}
		if pinned {
			ui.Scroll(c.Key(a.DHCPHist.Page)).Label("DHCP 记录列表").Grow(1).MinHeight(0).MarginEnd(-panelPad).Children(func() {
				ui.Column(c).PaddingEnd(panelPad).Children(body)
			})
		} else {
			ui.Column(c).Children(body)
		}
	}).Grow(1).MinHeight(0)
}

// 主行只展示现场核对所需的两行读数。展开状态、备注草稿均按记录键关联。
func (a *App) dhcpHistoryRow(c *ui.Context, row dhcpHistoryRow, g dhcpColumns) {
	e := row.entry
	key := e.Key()
	expanded := a.DHCPHist.detailKey == key
	editing := a.DHCPHist.NoteEditKey == key
	record := ui.Column(c.Key("dhcp:"+key)).Padding(7).Gap(unit).
		BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft)
	if editing || expanded {
		record.Background(colSurface.Mix(colAccentSoft, 0.48))
	} else if record.Hovered() {
		record.Background(colSurfaceHover)
	}
	record.Children(func() {
		ui.Row(c).MinHeight(rowH + 16).Gap(g.gap).AlignItems(ui.Center).Children(func() {
			glyph, detailLabel := "right", nsLabel("展开租约详情", "Show lease details")
			if expanded {
				glyph, detailLabel = "down", nsLabel("收起租约详情", "Hide lease details")
			}
			nsTooltip(c, nsAction(c, glyph, "", func() {
				if expanded {
					a.DHCPHist.detailKey = ""
				} else {
					a.DHCPHist.detailKey = key
				}
			}).Width(g.detail).PaddingX(0).Label(detailLabel+" "+e.IP), detailLabel+"\n"+dhcpLeaseInfoText(e))
			ui.Column(c).Width(g.stamp).Shrink(0).Gap(unit).Children(func() {
				date, clock := "-", "-"
				if !e.At.IsZero() {
					date, clock = e.At.Format("2006-01-02"), e.At.Format("15:04:05")
				}
				nsTooltip(c, ui.Text(c, date).Font(monoFont).FontSize(bodySize).TextColor(colText).SingleLine(), dhcpSummaryText(row))
				ui.Text(c, clock).Font(monoFont).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
			})
			ui.Column(c).Width(g.adapter).Shrink(0).Gap(unit).Children(func() {
				longNameText(c, emptyDash(e.Adapter), "", bodySize, colText).FontWeight(weightMedium)
				longNameText(c, emptyDash(e.Source), "", hintSize, colTextMuted)
			})
			ui.Column(c).Width(g.ip).Shrink(0).Gap(unit).Children(func() {
				longNameText(c, e.IP, monoFont, bodySize+1, colText).FontWeight(weightHeading)
				longNameText(c, dhcpMaskLabel(e.Mask), monoFont, hintSize, colTextMuted)
			})
			longNameText(c, emptyDash(e.Gateway), monoFont, hintSize, colText).Width(g.gateway).Shrink(0)
			ui.Column(c).Grow(1).MinWidth(0).Gap(unit).Children(func() {
				if len(e.DNS) == 0 {
					hint(c, "—")
				}
				fullDNS := strings.Join(e.DNS, "\n")
				for i, server := range e.DNS[:min(2, len(e.DNS))] {
					ink := colText
					if i == 1 {
						ink = colTextMuted
					}
					nsTooltip(c, ui.Text(c, server).Font(monoFont).FontSize(hintSize).TextColor(ink).SingleLine().Ellipsis("…").MinWidth(0), fullDNS)
				}
			})
			if !g.stackActions {
				ui.Column(c).Width(g.actions).Shrink(0).Gap(2).Children(func() { a.dhcpRowActions(c, row, g) })
			}
		})
		if g.stackActions {
			ui.Row(c).Wrap().Gap(unit).AlignItems(ui.Center).Justify(ui.End).Children(func() { a.dhcpRowActions(c, row, g) })
		}
		if !expanded && (row.count > 1 || len(e.DNS) > 2 || (!editing && e.Note != "")) {
			ui.Row(c).MarginStart(g.detail + g.gap).AlignItems(ui.Center).Gap(rowGap).Children(func() {
				if row.count > 1 {
					pill(c, fmt.Sprintf(nsLabel("共 %d 次", "%d leases"), row.count), colInfo, colInfoBg, colInfoBorder)
				}
				if len(e.DNS) > 2 {
					nsTooltip(c, pill(c, fmt.Sprintf("DNS +%d", len(e.DNS)-2), colLabel, colSurfaceSubtle, colBorder), strings.Join(e.DNS, "\n"))
				}
				if !editing && e.Note != "" {
					longNameText(c, nsLabel("备注：", "Note: ")+e.Note, "", hintSize, colLabel).Grow(1)
				}
			})
		}
		if editing {
			ui.Row(c).MarginStart(g.detail + g.gap).Gap(rowGap).AlignItems(ui.Center).Children(func() {
				ui.Text(c, nsLabel("备注：", "Note:")).FontSize(hintSize).TextColor(colLabel)
				inlineField(c, &a.DHCPHist.NoteText, 0, rowH-2, bodySize).Grow(1).MinWidth(0)
				primaryButton(c, tr("dhcp.save_note"), 104, func() { a.saveDHCPNote(row) }).Disabled(a.busyNow())
				button(c, tr("common.cancel"), 80, a.cancelDHCPNoteEdit)
			})
		}
		if expanded {
			dhcpLeaseDetailPanel(c, row, g.detail+g.gap)
		}
	})
}

func (a *App) dhcpRowActions(c *ui.Context, row dhcpHistoryRow, g dhcpColumns) {
	e, busy := row.entry, a.busyNow()
	action := func(label string, width float32, disabled bool, click func()) ui.Element {
		return nsAction(c, "", label, click).Width(width * (g.actions - 2*unit) / 13).PaddingX(1).Height(max(24, buttonH-6)).Disabled(disabled)
	}
	primary := func() {
		nsTooltip(c, action("填入静态", 5, busy, func() { a.fillStaticFromDHCP(e) }).
			Background(colAccentSoft).TextColor(colAccentSoftText), "填写主界面的 IP、掩码、网关与全部 DNS，切为静态地址")
		action("复制", 3.5, false, func() { a.copyDHCPEntry(c, e) })
		action("删除", 4.5, busy, func() {
			if row.merged && len(row.entries) > 1 {
				a.deleteDHCPRows(row)
			} else {
				a.deleteDHCPEntry(e)
			}
		}).TextColor(colDanger)
	}
	secondary := func() {
		action("存为方案", 5, busy, func() { a.saveDHCPAsProfile(row, false) })
		action("备注", 3.5, busy, func() { a.startDHCPNoteEdit(row) })
		label := "收藏"
		if row.allFavorite {
			label = "取消收藏"
		}
		fav := nsTooltip(c, action(label, 4.5, busy, func() { a.toggleDHCPFavorite(row) }), "收藏的记录不参与上限裁剪")
		if row.allFavorite {
			fav.TextColor(colAccentSoftText).Background(colAccentSoft)
		}
	}
	if g.stackActions {
		primary()
		secondary()
		return
	}
	ui.Row(c).Gap(unit).Center().Children(primary)
	ui.Row(c).Gap(unit).Center().Children(secondary)
}

func dhcpLeaseDetailPanel(c *ui.Context, row dhcpHistoryRow, inset float32) {
	e := row.entry
	server, expiry := strings.TrimSpace(e.Server), dhcpTimeText(e.ExpiresAt)
	if server == "" {
		server = nsLabel("未知", "Unknown")
	}
	if e.ExpiresAt.IsZero() {
		expiry = nsLabel("未知", "Unknown")
	}
	ui.Column(c).MarginStart(inset).Padding(10, 12).Gap(rowGap).Background(colSurface).Radius(ctrlRadius).Children(func() {
		toolFacts(c, 3,
			toolFact{nsLabel("首次获取", "First acquired"), dhcpTimeText(row.firstAt), monoFont},
			toolFact{nsLabel("最近获取", "Last acquired"), dhcpTimeText(row.lastAt), monoFont},
			toolFact{nsLabel("获取次数", "Acquisitions"), fmt.Sprint(row.count), monoFont},
			toolFact{nsLabel("DHCP 服务器", "DHCP server"), server, monoFont},
			toolFact{nsLabel("租约到期", "Lease expiry"), expiry, monoFont},
			toolFact{nsLabel("网卡类型", "Adapter type"), e.AdapterType, ""},
		)
		ui.Text(c, "GUID："+dhcpGUIDText(e)).FontSize(hintSize).TextColor(colLabel).Wrap()
		if len(e.DNS) > 2 {
			ui.Text(c, "DNS："+strings.Join(e.DNS, ", ")).Font(monoFont).FontSize(hintSize).TextColor(colLabel).Wrap()
		}
		if e.Note != "" {
			ui.Text(c, nsLabel("备注：", "Note: ")+e.Note).FontSize(bodySize).TextColor(colText).Wrap()
		}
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
// the saved settings so the window never shows a limit the file does not
// have. When the file cannot be written, the limit and the entries it would
// have cut are put back as they were.
func (a *App) saveDHCPHistoryLimit() {
	if a.isLoading() {
		a.syncDHCPHistLimit()
		a.setStatus("⚠ 数据尚未加载完成，暂不能修改保留上限")
		return
	}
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
	before := a.dhcpHistory.Clone()
	if err := a.dhcpHistory.SetLimit(limit, unlimited); err != nil {
		a.syncDHCPHistLimit()
		a.setStatus("✗ " + err.Error())
		return
	}
	a.syncDHCPHistLimit()
	if err := a.saveDHCPHistorySync(); err != nil {
		a.restoreDHCPAfterFailedSave(before)
		a.setStatus("✗ 保存 DHCP 历史失败，已恢复修改前的上限和记录：" + err.Error())
		return
	}
	if unlimited {
		a.setStatus("✓ 已设为无限制：DHCP 历史不再裁剪")
	} else {
		a.setStatus(fmt.Sprintf("✓ 保留上限已保存：%d 条", limit))
	}
}

// fillStaticFromDHCP puts a record's lease into the main window as a static
// configuration, ready to apply: address, mask, gateway and every DNS server
// in the recorded order. The status says the lease is a historical snapshot
// (how old it is, whether its recorded expiry has passed, or that the expiry
// is unknown) so the user checks the address is still assigned.
func (a *App) fillStaticFromDHCP(e model.DHCPHistoryEntry) {
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能填入主界面")
		return
	}
	a.Form.Mode = 1
	a.Form.IP = strings.TrimSpace(e.IP)
	a.Form.Mask = strings.TrimSpace(e.Mask)
	a.Form.Gateway = strings.TrimSpace(e.Gateway)
	a.Form.DNS1, a.Form.DNS2 = "", ""
	dns := make([]string, 0, len(e.DNS))
	for _, d := range e.DNS {
		if d = strings.TrimSpace(d); d != "" {
			dns = append(dns, d)
		}
	}
	if len(dns) > 0 {
		a.Form.DNS1 = dns[0]
	}
	if len(dns) > 1 {
		a.Form.DNS2 = dns[1]
	}
	a.loadAdvancedFromForm()
	// Keep the third and later servers in order: the advanced DNS table is
	// what the request and profile builders read, not only the two form slots.
	for _, d := range dns[minInt(2, len(dns)):] {
		a.Adv.DNS = append(a.Adv.DNS, AddressRow{Value: d})
	}
	a.showNetworkPage()
	msg := fmt.Sprintf("✓ 已将 %s 填入主界面静态 IP，确认后点「预览变更」", a.Form.IP)
	if ad, ok := a.currentAdapterOK(); ok && e.Adapter != "" && e.Adapter != ad.Name {
		msg += fmt.Sprintf("（记录来自网卡 %s，当前网卡为 %s）", e.Adapter, ad.Name)
	}
	msg += dhcpLeaseAgeText(e, time.Now())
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
	b.WriteByte('\n')
	fmt.Fprintf(&b, "GUID：%s\n", dhcpGUIDText(e))
	fmt.Fprintf(&b, "首次获取：%s\n", dhcpTimeText(e.EffectiveFirstAt()))
	fmt.Fprintf(&b, "最近获取：%s\n", dhcpTimeText(e.EffectiveLastAt()))
	fmt.Fprintf(&b, "获取次数：%d\n", e.EffectiveCount())
	server := strings.TrimSpace(e.Server)
	if server == "" {
		server = "未知"
	}
	expiry := "未知"
	if !e.ExpiresAt.IsZero() {
		expiry = e.ExpiresAt.Format("2006-01-02 15:04:05")
	}
	fmt.Fprintf(&b, "DHCP 服务器：%s\n", server)
	fmt.Fprintf(&b, "租约到期：%s\n", expiry)
	fmt.Fprintf(&b, "备注：%s\n", emptyDash(e.Note))
	fmt.Fprintf(&b, "收藏：%s", map[bool]string{true: "是", false: "否"}[e.Favorite])
	return b.String()
}

// copyDHCPEntry copies one record to the clipboard.
func (a *App) copyDHCPEntry(c *ui.Context, e model.DHCPHistoryEntry) {
	copyWithNotice(c, dhcpHistoryEntryText(e), e.IP)
	a.setStatus("✓ 已复制 " + e.IP + " 的记录到剪贴板")
}

// copyAllDHCPHistory copies every record to the clipboard, newest first.
func (a *App) copyAllDHCPHistory(c *ui.Context) {
	if len(a.dhcpHistory.Entries) == 0 {
		a.setActionStatus("dhcp-history", nsLabel("复制记录", "Copy records"), "✗ 暂无 DHCP 历史记录可复制")
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "NetShift DHCP 历史记录（共 %d 条）\n", len(a.dhcpHistory.Entries))
	for i, e := range a.dhcpHistory.Entries {
		fmt.Fprintf(&b, "\n#%d\n", i+1)
		b.WriteString(dhcpHistoryEntryText(e))
		b.WriteByte('\n')
	}
	copyWithNotice(c, b.String(), fmt.Sprintf(nsLabel("%d 条 DHCP 记录", "%d DHCP records"), len(a.dhcpHistory.Entries)))
	a.setStatus(fmt.Sprintf("✓ 已复制全部 %d 条 DHCP 历史记录到剪贴板", len(a.dhcpHistory.Entries)))
}

// copyFilteredDHCPHistory copies the rows the filter shows, newest first,
// and says how many that is, as opposed to 复制全部.
func (a *App) copyFilteredDHCPHistory(c *ui.Context, rows []dhcpHistoryRow) {
	if len(rows) == 0 {
		a.setActionStatus("dhcp-history", nsLabel("复制记录", "Copy records"), "✗ 筛选结果为空，没有可复制的记录")
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "NetShift DHCP 历史记录（筛选出 %d 条）\n", len(rows))
	for i, row := range rows {
		fmt.Fprintf(&b, "\n#%d\n", i+1)
		b.WriteString(dhcpHistoryEntryText(row.entry))
		b.WriteByte('\n')
	}
	copyWithNotice(c, b.String(), fmt.Sprintf(nsLabel("%d 条 DHCP 记录", "%d DHCP records"), len(rows)))
	a.setStatus(fmt.Sprintf("✓ 已复制筛选出的 %d 条 DHCP 历史记录（复制全部为 %d 条）", len(rows), len(a.dhcpHistory.Entries)))
}

// deleteDHCPEntry removes one record, found again by its identity at the
// moment of the click, and saves. A record that is gone already (deleted
// elsewhere, or cut by a limit) removes nothing; when the file cannot be
// written, the record is put back.
func (a *App) deleteDHCPEntry(entry model.DHCPHistoryEntry) {
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能删除记录")
		return
	}
	if _, ok := a.dhcpHistory.Find(entry); !ok {
		a.setStatus("⚠ 该记录已不存在（列表已更新），未删除任何记录")
		return
	}
	before := a.dhcpHistory.Clone()
	if !a.dhcpHistory.Delete(entry) {
		return
	}
	if err := a.saveDHCPHistorySync(); err != nil {
		a.restoreDHCPAfterFailedSave(before)
		a.setStatus("✗ 保存 DHCP 历史失败，已恢复删除前的记录：" + err.Error())
		return
	}
	a.setStatus(fmt.Sprintf("✓ 已删除 1 条 DHCP 记录，剩余 %d 条", len(a.dhcpHistory.Entries)))
}

// clearDHCPHistory removes every record; the limit settings stay. When the
// file cannot be written, the records are put back.
func (a *App) clearDHCPHistory() {
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能清空历史")
		return
	}
	n := len(a.dhcpHistory.Entries)
	before := a.dhcpHistory.Clone()
	a.dhcpHistory.Clear()
	if err := a.saveDHCPHistorySync(); err != nil {
		a.restoreDHCPAfterFailedSave(before)
		a.setStatus("✗ 保存 DHCP 历史失败，已恢复清空前的记录：" + err.Error())
		return
	}
	a.setStatus(fmt.Sprintf("✓ 已清空 %d 条 DHCP 历史记录（保留上限设置未变）", n))
}

// collectDHCPNow records the selected adapter's current lease on request,
// even when it is unchanged. Without a window (tests, or before the main
// window is up) the cached adapter list stands in for a fresh one. When the
// record's save fails, the record is undone (see recordDHCPFromAdapters) and
// the status says so, with the lease and the way to retry; the refresh that
// follows records the lease again passively, and if that save succeeds the
// status says the record landed with the refresh's source instead.
func (a *App) collectDHCPNow() {
	if a.isLoading() {
		a.setActionStatus("dhcp-history", tr("dhcp.collect"), "⚠ 数据尚未加载完成，暂不能采集")
		return
	}
	name := a.adapter
	if name == "" {
		a.setActionStatus("dhcp-history", tr("dhcp.collect"), "✗ 没有可用的网卡")
		return
	}
	if a.main == nil {
		list := a.allAdapters
		if len(list) == 0 {
			list = a.adapters
		}
		if a.dhcpPersistAsync() {
			a.collectDHCPAsync(list, a.host, false)
			return
		}
		// Recorded before the refresh so the passive recorder adds no twin.
		a.recordDHCPFromAdapters(list, "手动采集", name)
		forcedErr := a.dhcpHistoryErr
		a.applyRefreshedData(list, a.host, false)
		a.setActionStatus("dhcp-history", tr("dhcp.collect"), a.dhcpCollectStatus(list, forcedErr))
		return
	}
	a.asyncAction("dhcp-history", tr("dhcp.collect"), "正在采集当前网卡的 DHCP 租约…", func() (string, error) {
		list, err := netcfg.List()
		if err != nil {
			return "", err
		}
		host, _ := hostsys.Current()
		a.post(func() {
			if a.dhcpPersistAsync() {
				a.collectDHCPAsync(list, host, true)
				return
			}
			a.recordDHCPFromAdapters(list, "手动采集", name)
			forcedErr := a.dhcpHistoryErr
			a.applyRefreshedData(list, host, false)
			a.RefreshTrayMenu()
			a.setActionStatus("dhcp-history", tr("dhcp.collect"), a.dhcpCollectStatus(list, forcedErr))
		})
		return "", nil
	})
}

// collectDHCPAsync records the lease with the asynchronous writer, applies
// the refreshed list, and lets the completion callback set the final status
// (success or a retryable failure with the lease read back).
func (a *App) collectDHCPAsync(list []netcfg.Adapter, host hostsys.Info, tray bool) {
	added := a.recordDHCPFromAdaptersDone(list, "手动采集", a.adapter, func(_ int, res store.DHCPHistorySaveResult) {
		if res.Version != a.dhcpVersion {
			// A newer change owns the status now; only settle our own
			// pending indicator when it is still the one showing.
			if strings.HasPrefix(a.statusText(), "正在保存 DHCP 历史") {
				a.setActionStatus("dhcp-history", tr("dhcp.collect"), a.dhcpCollectReport(list))
			}
			return
		}
		if res.Err != nil && !res.Superseded {
			a.setActionStatus("dhcp-history", tr("dhcp.collect"), a.dhcpCollectStatus(list, res.Err.Error()))
			return
		}
		a.setActionStatus("dhcp-history", tr("dhcp.collect"), a.dhcpCollectReport(list))
	})
	a.applyRefreshedData(list, host, false)
	if tray && a.main != nil {
		a.RefreshTrayMenu()
	}
	if added == 0 {
		a.setActionStatus("dhcp-history", tr("dhcp.collect"), a.dhcpCollectReport(list))
	} else {
		a.setStatus("正在保存 DHCP 历史…")
	}
}

// dhcpCollectStatus is the status of 立即采集当前 after the record and the
// refresh that follows it. forcedErr is the manual record's save error, if
// any: when the refresh's own record saved the lease, the status says the
// record landed with the refresh's source; when that failed too, the lease
// was taken but nothing was saved, and the user can retry.
func (a *App) dhcpCollectStatus(list []netcfg.Adapter, forcedErr string) string {
	if forcedErr == "" {
		return a.dhcpCollectReport(list)
	}
	name := a.adapter
	lease := ""
	if ad, found := adapterByName(list, name); found {
		lease = ad.UsableIPv4()
	}
	if a.dhcpHistoryErr != "" {
		return fmt.Sprintf("✗ 已采集 [%s] 当前 DHCP 租约：%s，但保存 DHCP 历史失败；本次记录已撤销，可稍后重试：%s", name, lease, forcedErr)
	}
	return fmt.Sprintf("⚠ 已采集 [%s] 当前 DHCP 租约：%s；首次保存失败（%s），随后刷新时重试保存成功，记录来源为 自动检测", name, lease, forcedErr)
}

// dhcpCollectReport is the status of 立即采集当前 when the record went
// through: what the adapter holds, or why it was not collected.
func (a *App) dhcpCollectReport(list []netcfg.Adapter) string {
	name := a.adapter
	ad, found := adapterByName(list, name)
	if !found {
		return "✗ 未检测到网卡 [" + name + "]"
	}
	if ok, reason := a.dhcpRecordable(ad); !ok {
		return "⚠ [" + name + "] " + reason + "，未采集"
	}
	return fmt.Sprintf("✓ 已采集 [%s] 当前 DHCP 租约：%s", name, ad.UsableIPv4())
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
