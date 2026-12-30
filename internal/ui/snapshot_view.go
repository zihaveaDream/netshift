package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/configsvc"
	"netshift/internal/locale"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

const (
	snapshotFilterAllAdapters  = "全部网卡"
	snapshotFilterAllLocations = "全部地点"
)

// snapshotRow is one record of the history window with the history it is in.
type snapshotRow struct {
	rec *model.Snapshot
	h   *model.AdapterHistory
}

// 视图只读已发布的数据，磁盘查询留给启动和显式刷新。
func (a *App) snapshotHistories() []*model.AdapterHistory {
	a.Snap.mu.Lock()
	out := make([]*model.AdapterHistory, 0, len(a.Snap.entries))
	for _, e := range a.Snap.entries {
		if e.h != nil && len(e.h.Entries) > 0 {
			out = append(out, e.h)
		}
	}
	a.Snap.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		x, y := out[i].Latest(), out[j].Latest()
		if x == nil || y == nil {
			return x != nil
		}
		if x.At.Equal(y.At) {
			return x.ID < y.ID
		}
		return x.At.After(y.At)
	})
	return out
}

// snapshotRows lists the records of every history that pass the filters,
// newest first. The adapter filter is by connection name, as the dropdown
// shows it.
func (a *App) snapshotRows(histories []*model.AdapterHistory) []snapshotRow {
	q := strings.ToLower(strings.TrimSpace(a.Snap.Query))
	var out []snapshotRow
	for _, h := range histories {
		if a.Snap.Adapter != "" && a.Snap.Adapter != snapshotFilterAllAdapters && h.Adapter.Name != a.Snap.Adapter {
			continue
		}
		for _, rec := range h.Entries {
			if a.Snap.Location != "" && a.Snap.Location != snapshotFilterAllLocations && rec.Location != a.Snap.Location {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(snapshotSearchText(rec)), q) {
				continue
			}
			out = append(out, snapshotRow{rec: rec, h: h})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].rec.At.After(out[j].rec.At) })
	return out
}

func snapshotSearchText(rec *model.Snapshot) string {
	parts := []string{rec.Adapter.Name, rec.Source, rec.Note, rec.Location, rec.Before.Summary(), rec.Result}
	if rec.After != nil {
		parts = append(parts, rec.After.Summary())
	}
	if rec.Target != nil {
		parts = append(parts, rec.Target.Summary())
	}
	parts = append(parts, rec.Scope.Fields()...)
	return strings.Join(parts, " ")
}

// snapshotPage is the slice of rows the window draws, by SnapshotState.Page;
// a changed filter starts over at the first page.
func (a *App) snapshotPage(total int) (start, end int) {
	key := a.Snap.Query + "\x00" + a.Snap.Adapter + "\x00" + a.Snap.Location
	if key != a.Snap.pageKey {
		a.Snap.Page, a.Snap.pageKey = 0, key
	}
	pages := (total + snapshotPageSize - 1) / snapshotPageSize
	if pages < 1 {
		pages = 1
	}
	if a.Snap.Page >= pages {
		a.Snap.Page = pages - 1
	}
	start = a.Snap.Page * snapshotPageSize
	if start > total {
		start = total
	}
	end = start + snapshotPageSize
	if end > total {
		end = total
	}
	return start, end
}

// snapshotLocationOptions lists the sites the loaded records were taken at.
func (a *App) snapshotLocationOptions(histories []*model.AdapterHistory) []string {
	seen := map[string]bool{}
	out := []string{snapshotFilterAllLocations}
	for _, h := range histories {
		for _, loc := range h.Locations() {
			if !seen[loc] {
				seen[loc] = true
				out = append(out, loc)
			}
		}
	}
	return out
}

// SnapshotHistoryView draws the standalone configuration history window.
// It keeps the old test entry and delegates to the embeddable page.
func (a *App) SnapshotHistoryView(c *ui.Context) {
	a.snapshotPageView(c, false)
}

// snapshotPageView draws the configuration history page: temporary
// configurations with their countdown on top, the timeline of every
// adapter's changes under the filters. Comparison is a modal, independent of
// the timeline's scroll position and the restore confirmation flow.
func (a *App) snapshotPageView(c *ui.Context, embedded bool) {
	useTheme(c)
	a.localeEnsureLoaded()
	histories := a.snapshotHistories()
	if a.Snap.Adapter != "" && a.Snap.Adapter != snapshotFilterAllAdapters && !a.snapshotAdapterKnown(histories, a.Snap.Adapter) {
		a.Snap.Adapter = snapshotFilterAllAdapters
	}
	if a.Snap.Location != "" && a.Snap.Location != snapshotFilterAllLocations && !stringInList(a.snapshotLocationOptions(histories), a.Snap.Location) {
		a.Snap.Location = snapshotFilterAllLocations
	}
	rows := a.snapshotRows(histories)
	pending := a.PendingRestores()
	ui.Column(c).Key("snapshot-page").Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Key("snapshot-page-scroll").Grow(1).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(colGap).Children(func() {
				if len(pending) > 0 || a.Snap.UnfinishedAtStart > 0 {
					a.snapshotPendingPanel(c, pending)
				}
				a.snapshotTimelinePanel(c, histories, rows)
			})
		})
		footerBar(c, func() {
			button(c, tr("common.refresh"), 84, a.refreshSnapshots).Disabled(a.busyNow() || a.ApplyBusy())
			if len(pending) > 0 {
				button(c, tr("snapshot.keep_all"), 96, func() { a.keepAllSnapshots() }).Disabled(a.busyNow())
			}
			ui.Spacer(c).Grow(1)
			if embedded && a.work.toolHistory {
				button(c, nsLabel("返回工具箱", "Back to toolbox"), 0, a.openToolbox)
			} else if embedded {
				button(c, nsLabel("返回网络配置", "Back to network"), 0, a.showNetworkPage)
			} else {
				button(c, tr("common.close"), 84, func() { a.closeWindow("snapshots") })
			}
		})
		if !embedded {
			statusBar(c, a.statusText(), a.Version(), a.busyNow())
		}
	})
	if id := a.Snap.Selected; id != "" && !a.restorePreviewOpen() && a.Snap.ConfirmID == "" && !a.Snap.ExitOpen {
		rec := a.snapshotRowOf(rows, id).rec
		if a.Snap.comparison == nil || a.Snap.comparison.ID != id {
			if rec == nil {
				a.closeSnapshotComparison()
			} else {
				a.Snap.comparison = rec.Clone()
			}
		}
		if selected := a.Snap.comparison; selected != nil {
			a.snapshotCompareDialog(c, selected, rec == nil)
		}
	}
	if !embedded {
		a.snapshotDialogs(c)
	}
}

func (a *App) snapshotAdapterKnown(histories []*model.AdapterHistory, name string) bool {
	for _, h := range histories {
		if h.Adapter.Name == name {
			return true
		}
	}
	return false
}

// refreshSnapshots reloads every history from its files.
func (a *App) refreshSnapshots() {
	if a.isClosed() || a.busyNow() || a.ApplyBusy() {
		return
	}
	a.Snap.mu.Lock()
	startedAt := a.Snap.StartedAt
	a.Snap.mu.Unlock()
	title := nsLabel("刷新配置历史", "Refresh history")
	histories, errs := a.readSnapshots()
	if len(errs) > 0 {
		a.setSnapshotErr(errs[0])
		a.setActionStatus("main", title, fmt.Sprintf("⚠ 配置历史刷新失败，已保留当前记录（%d 项错误）：%v", len(errs), errs[0]))
		return
	}
	a.publishSnapshots(histories, nil, startedAt)
	a.releaseSnapshotTimer()
	a.ensureSnapshotTimer()
	a.setActionStatus("main", title, "✓ 配置历史已刷新")
}

func (a *App) keepAllSnapshots() {
	for _, s := range a.PendingRestores() {
		_ = a.KeepRestore(s.ID)
	}
}

func (a *App) snapshotRowOf(rows []snapshotRow, id string) snapshotRow {
	for _, r := range rows {
		if r.rec.ID == id {
			return r
		}
	}
	return snapshotRow{}
}

// snapshotPendingPanel draws the temporary configurations: the countdown of
// each, and 保留 / 延长 / 立即恢复; one held by an external change asks for
// the confirmation instead.
func (a *App) snapshotPendingPanel(c *ui.Context, pending []*model.Snapshot) {
	now := a.clock()
	help := nsLabel(
		"临时配置到时自动恢复到变更前的状态；计时只在 NetShift 运行期间进行，关闭后到期的记录会在下次启动时提示。",
		"Temporary configurations restore to the state before the change when due. The countdown runs only while NetShift is open; records that expire after closing are reported at the next start.")
	nsSection(c, "clock", tr("snapshot.temp.title"), help, func() {
		if n := a.Snap.UnfinishedAtStart; n > 0 {
			pill(c, fmt.Sprintf(nsLabel("上次运行未完成 %d 项", "%d unfinished from last run"), n), colWarn, colWarnBg, colWarnBorder)
		}
		pill(c, fmt.Sprintf(nsLabel("待恢复 %d 项", "%d pending restore"), len(pending)), colWarn, colWarnBg, colWarnBorder)
	}, func() {
		for _, s := range pending {
			a.snapshotPendingRow(c, s, now)
		}
		if n := a.Snap.UnfinishedAtStart; n > 0 && len(pending) == 0 {
			hint(c, nsLabel("上次运行未完成的临时配置已处理。", "Temporary configurations left by the last run have been handled."))
		}
	})
}

func (a *App) snapshotPendingRow(c *ui.Context, s *model.Snapshot, now time.Time) {
	plan := s.Restore
	unfinished := a.unfinishedAtStart(s)
	fg, bg, bdr := colWarn, colWarnBg, colWarnBorder
	if s.Important() || plan.Held != "" || unfinished {
		fg, bg, bdr = colDanger, colDangerBg, colDangerBorder
	}
	width, _ := c.Size()
	narrow := width < 820
	details := func() ui.Element {
		col := ui.Column(c).MinWidth(0).Gap(2)
		if narrow {
			col = col.Grow(1)
		} else {
			col = col.Width(300)
		}
		return col.Children(func() {
			titleLine := fmt.Sprintf("[%s] %s  %s", s.Adapter.Name, s.Source, s.At.Format("01-02 15:04:05"))
			nsTooltip(c, ui.Text(c, titleLine).FontSize(bodySize).TextColor(colText).
				SingleLine().Ellipsis("…").MinWidth(0), titleLine)
			changeLine := fmt.Sprintf(nsLabel("变更前 %s → 变更后 %s", "Before %s → after %s"), s.Before.Summary(), afterSummary(s))
			nsTooltip(c, ui.Text(c, changeLine).FontSize(hintSize).TextColor(colTextMuted).
				SingleLine().Ellipsis("…").MinWidth(0), changeLine)
		})
	}
	actions := func() {
		keepLabel := nsLabel("保留", "Keep")
		if unfinished {
			nsTooltip(c, ui.Text(c, nsLabel("⚠ 上次运行未完成，不会自动恢复", "⚠ Left unfinished by the last run; will not restore automatically")).
				FontSize(hintSize).TextColor(colDanger).SingleLine().
				Shrink(1).MinWidth(0).Ellipsis("…"), nsLabel("这项临时配置来自上次运行，本次只提示；请选择恢复或保留", "This temporary configuration comes from the last run and is only reported now; restore or keep it"))
			quickChip(c, keepLabel, false, func() { _ = a.KeepRestore(s.ID) })
			dangerButton(c, tr("snapshot.restore_now"), 92, func() { a.snapshotRestoreManual(s.ID) }).Disabled(a.busyNow())
			return
		}
		if plan.Held != "" {
			reason := plan.Held
			if r := []rune(reason); len(r) > 40 {
				reason = string(r[:40]) + "…"
			}
			nsTooltip(c, ui.Text(c, "⚠ "+reason).FontSize(hintSize).TextColor(colDanger).SingleLine().
				Shrink(1).MinWidth(0).Ellipsis("…"), plan.Held)
			if strings.HasPrefix(plan.Held, "恢复失败") || strings.HasPrefix(plan.Held, "回读") {
				// A failed or unverified restore: the retry runs the same checks.
				primaryButton(c, tr("snapshot.retry"), 64, func() { a.snapshotRestoreManual(s.ID) }).Disabled(a.busyNow())
			} else {
				primaryButton(c, tr("snapshot.confirm_restore"), 92, func() { a.snapshotRestoreManual(s.ID) }).Disabled(a.busyNow())
			}
			quickChip(c, keepLabel, false, func() { _ = a.KeepRestore(s.ID) })
			return
		}
		quickChip(c, keepLabel, false, func() { _ = a.KeepRestore(s.ID) })
		if plan.Mode == model.RestoreTimed && plan.Confirm == nil {
			quickChip(c, nsLabel("+15 分钟", "+15 min"), false, func() { _ = a.ExtendRestore(s.ID, 15) })
		}
		dangerButton(c, tr("snapshot.restore_now"), 92, func() { a.snapshotRestoreManual(s.ID) }).Disabled(a.busyNow())
	}
	if narrow {
		ui.Column(c.Key("pending-narrow:"+s.ID)).Padding(6).Gap(4).
			Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				details()
				pill(c, pendingText(s, now), fg, bg, bdr)
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(actions)
		})
		return
	}
	ui.Row(c.Key("pending:"+s.ID)).Height(44).PaddingX(6).Gap(6).AlignItems(ui.Center).
		Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
		details()
		pill(c, pendingText(s, now), fg, bg, bdr)
		ui.Spacer(c).Grow(1)
		actions()
	})
}

func pendingText(s *model.Snapshot, now time.Time) string {
	if s.Restore.Held != "" {
		return "待处理"
	}
	if s.Restore.Confirm != nil && !now.Before(s.Restore.Confirm.Due) {
		return "确认已超时"
	}
	return s.Restore.DueText(now)
}

func afterSummary(s *model.Snapshot) string {
	if s.After != nil {
		return s.After.Summary()
	}
	if s.Target != nil {
		return s.Target.Summary() + "（目标）"
	}
	return "未记录"
}

// snapshotTimelinePanel draws the filters and the records, one page at a time.
func (a *App) snapshotTimelinePanel(c *ui.Context, histories []*model.AdapterHistory, rows []snapshotRow) {
	width, _ := c.Size()
	narrow := width < 820
	stackActions := width < localeWidth(980, 1100) || (bodySize > 15 && width < 1240)
	scale := bodySize / 14
	timeBase, ifBase, resultBase, actionBase := float32(128), float32(102), float32(90), float32(360)
	if currentUILanguage() == locale.English {
		timeBase, ifBase, resultBase, actionBase = 132, 108, 96, 444
	}
	colTime := timeBase * scale
	colIf := ifBase * scale
	colResult := resultBase * scale
	colAction := actionBase * scale
	if a.Snap.Adapter == "" {
		a.Snap.Adapter = snapshotFilterAllAdapters
	}
	if a.Snap.Location == "" {
		a.Snap.Location = snapshotFilterAllLocations
	}
	start, end := a.snapshotPage(len(rows))
	pages := (len(rows) + snapshotPageSize - 1) / snapshotPageSize
	filtered := strings.TrimSpace(a.Snap.Query) != "" || a.Snap.Adapter != snapshotFilterAllAdapters || a.Snap.Location != snapshotFilterAllLocations
	help := nsLabel(
		"记录按网卡 GUID 归档，在修改网卡配置前自动保存。对比只查看差异；恢复会先预览，再确认写入。锁定可以保留重要记录，临时配置可设置自动恢复。",
		"Configuration history (by adapter GUID) is ordered by time. Restore writes the recorded pre-change state back after comparing and confirming; Compare only shows differences from the live state without writing; Save preset stores a profile; Lock marks a record important; Note adds a description; Schedule sets an automatic restore. Sources distinguish configuration change, last rollback, snapshot restore, timed restore, unconfirmed restore and exit restore.")
	headerRight := func() {
		if filtered {
			pill(c, fmt.Sprintf(nsLabel("筛选出 %d 条", "%d matched"), len(rows)), colInfo, colInfoBg, colInfoBorder)
			quickChip(c, nsLabel("清除筛选", "Clear filters"), false, func() {
				a.Snap.Query, a.Snap.Adapter, a.Snap.Location = "", snapshotFilterAllAdapters, snapshotFilterAllLocations
				a.Snap.Page = 0
			})
		}
	}
	var right func()
	if filtered {
		right = headerRight
	}
	filterLabel := nsLabel("筛选记录：", "Filter:")
	searchHint := nsLabel("搜索网卡、地址或备注", "Search adapters, addresses or notes")
	nsSection(c, "history", tr("snapshot.history.title"), help, right, func() {
		if narrow {
			ui.Text(c, filterLabel).FontSize(bodySize).FontWeight(weightMedium).TextColor(colLabel).SingleLine()
			c.Key("snapshot-search")
			searchField(c, &a.Snap.Query, searchHint)
			ui.Row(c).Gap(rowGap).AlignItems(ui.Center).Children(func() {
				c.Key("snapshot-adapter-filter")
				ui.Select(c, &a.Snap.Adapter, a.snapshotAdapterOptions(histories)).Grow(1).Height(rowH - 2).FontSize(bodySize)
				c.Key("snapshot-location-filter")
				ui.Select(c, &a.Snap.Location, a.snapshotLocationOptions(histories)).Grow(1).Height(rowH - 2).FontSize(bodySize)
			})
		} else {
			toolFormRow(c, filterLabel, func() {
				c.Key("snapshot-search")
				searchField(c, &a.Snap.Query, searchHint).Grow(1).MinWidth(0)
				c.Key("snapshot-adapter-filter")
				ui.Select(c, &a.Snap.Adapter, a.snapshotAdapterOptions(histories)).Width(localeWidth(188, 200)).Height(rowH - 2).FontSize(bodySize)
				c.Key("snapshot-location-filter")
				ui.Select(c, &a.Snap.Location, a.snapshotLocationOptions(histories)).Width(localeWidth(150, 164)).Height(rowH - 2).FontSize(bodySize)
			})
		}
		if err := a.SnapshotErr(); err != "" {
			note(c, err)
		}
		toolPager(c, &a.Snap.Page, pages)
		table := func() {
			toolHead(c).PaddingX(9).Gap(8).Children(func() {
				toolHeading(c, nsLabel("时间", "Time"), colTime)
				toolHeading(c, nsLabel("网卡", "Adapter"), colIf)
				toolHeading(c, nsLabel("变更前 → 变更后", "Before → After"), 0)
				toolHeading(c, nsLabel("结果", "Result"), colResult).TextAlign(ui.Center)
				if !stackActions {
					toolHeading(c, nsLabel("操作", "Actions"), colAction).TextAlign(ui.Center)
				}
			})
			switch {
			case len(rows) == 0 && a.SnapshotErr() != "":
				// 读取失败时保留上方的具体原因，避免误报空历史。
			case len(rows) == 0 && (len(histories) == 0 || !filtered):
				toolEmpty(c, "history", nsLabel("暂无配置历史", "No configuration history yet"),
					nsLabel("修改网络配置前，当前设置会自动保存到这里", "Current settings are saved here before configuration changes"))
			case len(rows) == 0:
				toolEmpty(c, "search", nsLabel("没有匹配当前筛选条件的记录。", "No records match the current filters."),
					nsLabel("修改条件或清除筛选", "Edit or clear the filters"))
			default:
				ui.Column(c).Gap(6).Children(func() {
					for _, row := range rows[start:end] {
						a.snapshotRowView(c, row, colTime, colIf, colResult, colAction, stackActions)
					}
				})
			}
		}
		table()
	}).Grow(1)
}

func (a *App) snapshotAdapterOptions(histories []*model.AdapterHistory) []string {
	seen := map[string]bool{}
	out := []string{snapshotFilterAllAdapters}
	for _, h := range histories {
		name := strings.TrimSpace(h.Adapter.Name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// snapshotRowView draws one record: the change, its outcome, and its actions;
// with the plan or the note dialog open, under it.
func (a *App) snapshotRowView(c *ui.Context, row snapshotRow, colTime, colIf, colResult, colAction float32, stackActions bool) {
	rec := row.rec
	now := a.clock()
	bg := colSurface
	bdr := colBorderSoft
	if rec.Important() {
		bg = colSurface.Mix(colWarnBg, 0.44)
	}
	if a.Snap.Selected == rec.ID {
		if !rec.Important() {
			bg = colAccentSoft
		}
		bdr = colAccent
	}
	info := func() {
		ui.Column(c).Width(colTime).MinWidth(0).Gap(2).Children(func() {
			at := rec.At.Format("2006-01-02 15:04:05")
			longNameText(c, at, monoFont, hintSize, colText)
			longNameText(c, emptyDash(rec.Source), "", hintSize, colTextMuted)
		})
		ui.Column(c).Width(colIf).MinWidth(0).Gap(2).Children(func() {
			longNameText(c, rec.Adapter.Name, "", bodySize-0.5, colText).FontWeight(weightMedium)
			longNameText(c, emptyDash(rec.Location), "", hintSize, colTextMuted)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			longNameText(c, rec.Before.Summary()+" → "+afterSummary(rec), "", bodySize-0.5, colText)
			longNameText(c, scopeLine(rec), "", hintSize, colTextMuted)
		})
		ui.Column(c).Width(colResult).MinWidth(0).Gap(2).Children(func() {
			snapshotResultBadge(c, rec)
			if rec.Restore != nil {
				due := pendingText(rec, now)
				nsTooltip(c, ui.Text(c, due).FontSize(hintSize).TextColor(colDanger).SingleLine().Ellipsis("…").MinWidth(0), due)
			} else if rec.Note != "" {
				nsTooltip(c, ui.Text(c, rec.Note).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0), rec.Note)
			} else if detail := snapshotResultDetail(rec.Result); detail != "" {
				fg := colTextMuted
				if strings.HasPrefix(rec.Result, "失败") || strings.HasPrefix(rec.Result, "明确不符") || strings.HasPrefix(rec.Result, "未生效") {
					fg = colDanger
				}
				nsTooltip(c, ui.Text(c, detail).FontSize(hintSize).TextColor(fg).SingleLine().Ellipsis("…").MinWidth(0), rec.Result)
			}
		})
	}
	actions := func() {
		snapshotRestoreRowButton(c, nsLabel("恢复", "Restore"), a.busyNow(), func() { a.snapshotRestoreManual(rec.ID) })
		snapshotCompareRowButton(c, nsLabel("对比", "Compare"), a.Snap.Selected == rec.ID, func() {
			a.Snap.Selected = rec.ID
			a.Snap.comparison = rec.Clone()
		})
		nsAction(c, "", nsLabel("另存预设", "Save preset"), func() { a.SaveSnapshotAsPreset(rec.ID) }).Shrink(0)
		nsAction(c, "", lockLabel(rec), func() { _ = a.LockSnapshot(rec.ID, !rec.Locked) }).Shrink(0)
		nsAction(c, "", nsLabel("备注", "Note"), func() {
			a.Snap.NoteID, a.Snap.NoteText = rec.ID, rec.Note
		}).Shrink(0)
		nsAction(c, "", nsLabel("定时恢复", "Schedule"), func() {
			a.Snap.PlanID, a.Snap.PlanMinutes, a.Snap.PlanConfirm = rec.ID, 30, 0
		}).Shrink(0)
	}
	container := ui.Column(c.Key("snap:"+rec.ID)).Padding(6, 8).Background(bg).Border(1, bdr).Radius(ctrlRadius)
	container.Children(func() {
		ui.Row(c).MinHeight(48).Gap(8).AlignItems(ui.Center).Children(func() {
			info()
			if !stackActions {
				ui.Row(c).Width(colAction).Gap(5).Center().Children(actions)
			}
		})
		if stackActions {
			ui.Row(c.Key("snap-actions:" + rec.ID)).MinHeight(32).Wrap().Gap(4).AlignItems(ui.Center).Justify(ui.End).Children(actions)
		}
	})
	if rec.ID == a.Snap.PlanID {
		a.snapshotPlanEditor(c, rec)
	}
	if rec.ID == a.Snap.NoteID {
		a.snapshotNoteEditor(c, rec)
	}
}

// snapshotRestoreRowButton 是每行最突出的恢复操作，使用强调色填充便于与轻操作区分。
func snapshotRestoreRowButton(c *ui.Context, label string, disabled bool, click func()) ui.Element {
	bg, fg, bdr := colAccent, colAccentText, colAccent
	if disabled {
		bg, fg, bdr = colSurfaceSubtle, colTextMuted, colBorderSoft
	}
	b := ui.ButtonBase(c).Height(28).PaddingX(8).Gap(4).Radius(6).Shrink(0).
		Background(bg).Border(1, bdr).AlignItems(ui.Center).Justify(ui.Center).Disabled(disabled)
	if !disabled && b.Hovered() {
		b = b.Background(colAccentHover).Border(1, colAccentHover)
	}
	if !disabled && b.Pressed() {
		b = b.Background(colAccentPressed).Border(1, colAccentPressed)
	}
	return b.OnClick(click).Children(func() {
		nsIcon(c, "rotate", 14, fg)
		ui.Text(c, label).FontSize(bodySize - 1).FontWeight(weightMedium).TextColor(fg).SingleLine()
	})
}

// snapshotCompareRowButton 打开当前记录的只读对比弹窗。
func snapshotCompareRowButton(c *ui.Context, label string, active bool, click func()) ui.Element {
	bg, fg, bdr := colSurface, colAccent, colBorder
	if active {
		bg, fg, bdr = colAccentSoft, colAccentSoftText, colAccent
	}
	b := ui.ButtonBase(c).Height(28).PaddingX(8).Gap(4).Radius(6).Shrink(0).
		Background(bg).Border(1, bdr).AlignItems(ui.Center).Justify(ui.Center)
	if b.Hovered() {
		b = b.Background(colSurfaceHover).Border(1, colAccent)
	}
	if b.Pressed() {
		b = b.Background(colSurfacePressed)
	}
	return b.OnClick(click).Children(func() {
		nsIcon(c, "split", 14, fg)
		ui.Text(c, label).FontSize(bodySize - 1).FontWeight(weightMedium).TextColor(fg).SingleLine()
	})
}

// snapshotResultBadge 把执行结果压成短状态徽章，完整结论仍保留在悬浮提示和对比面板中。
func snapshotResultBadge(c *ui.Context, rec *model.Snapshot) ui.Element {
	short, fg, bg, bdr := snapshotResultStyle(rec.Result)
	badge := pill(c, short, fg, bg, bdr).AlignItems(ui.Center).Justify(ui.Center)
	if trimmed := strings.TrimSpace(rec.Result); trimmed != "" {
		badge = nsTooltip(c, badge, trimmed)
	}
	return badge
}

func snapshotResultShort(result string) string {
	s := strings.TrimSpace(result)
	if s == "" {
		return "-"
	}
	for _, sep := range []string{"：", "（", "(", "；"} {
		if i := strings.Index(s, sep); i > 0 {
			s = s[:i]
		}
	}
	if s == "" {
		return "-"
	}
	return s
}

func snapshotResultDetail(result string) string {
	s := strings.TrimSpace(result)
	if s == "" {
		return ""
	}
	for _, sep := range []string{"：", "（", "("} {
		if i := strings.Index(s, sep); i >= 0 && i < len(s)-len(sep) {
			return strings.TrimSpace(s[i+len(sep):])
		}
	}
	return ""
}

func snapshotResultStyle(result string) (string, ui.Color, ui.Color, ui.Color) {
	short := snapshotResultShort(result)
	switch {
	case short == "-":
		return short, colTextMuted, colSurfaceSubtle, colBorderSoft
	case strings.HasPrefix(short, "已验证"):
		return short, colSuccess, colSuccessBg, colSuccessBorder
	case strings.HasPrefix(short, "部分验证"):
		return short, colWarn, colWarnBg, colWarnBorder
	case strings.HasPrefix(short, "失败"), strings.HasPrefix(short, "明确不符"), strings.HasPrefix(short, "未生效"):
		return short, colDanger, colDangerBg, colDangerBorder
	case strings.HasPrefix(short, "未验证"), strings.HasPrefix(short, "未确认"):
		return short, colWarn, colWarnBg, colWarnBorder
	default:
		return short, colLabel, colSurfaceSubtle, colBorderSoft
	}
}

func lockLabel(rec *model.Snapshot) string {
	if rec.Locked {
		return nsLabel("解锁", "Unlock")
	}
	return nsLabel("锁定", "Lock")
}

func scopeLine(rec *model.Snapshot) string {
	s := rec.Scope.String()
	if rec.Important() {
		s += "  " + nsLabel("重要", "Important")
	}
	if rec.Locked {
		s += "  " + nsLabel("已锁定", "Locked")
	}
	if len(rec.Involved) > 0 {
		s += "  " + strings.Join(rec.Involved, "；")
	}
	return s
}

// snapshotPlanEditor sets a record's plan: the duration, the confirm window,
// and 设定 or 取消.
func (a *App) snapshotPlanEditor(c *ui.Context, rec *model.Snapshot) {
	ui.Row(c.Key("plan:"+rec.ID)).MinHeight(40).Padding(6).Wrap().Gap(6).AlignItems(ui.Center).
		Background(colSurface).Border(1, colInfoBorder).Radius(ctrlRadius).Children(func() {
		ui.Text(c, fmt.Sprintf(nsLabel("变更 %s 临时保留：", "Keep change at %s temporarily:"), rec.At.Format("15:04:05"))).FontSize(hintSize).TextColor(colLabel).SingleLine()
		for _, m := range []int{5, 15, 30, 60} {
			m := m
			label := fmt.Sprintf(nsLabel("%d 分钟", "%d min"), m)
			if a.Snap.PlanMinutes == m {
				pill(c, label, colAccentText, colAccent, colAccent)
			} else {
				quickChip(c, label, false, func() { a.Snap.PlanMinutes = m })
			}
		}
		sessionLabel := nsLabel("本次会话", "This session")
		if a.Snap.PlanMinutes == 0 {
			pill(c, sessionLabel, colAccentText, colAccent, colAccent)
		} else {
			quickChip(c, sessionLabel, false, func() { a.Snap.PlanMinutes = 0 })
		}
		ui.Text(c, nsLabel("确认时限:", "Confirm within:")).FontSize(hintSize).TextColor(colLabel).SingleLine()
		for _, s := range []int{15, 30, 60, 120} {
			s := s
			label := fmt.Sprintf(nsLabel("%d 秒", "%d sec"), s)
			if a.Snap.PlanConfirm == s {
				pill(c, label, colAccentText, colAccent, colAccent)
			} else {
				quickChip(c, label, false, func() { a.Snap.PlanConfirm = s })
			}
		}
		if a.Snap.PlanConfirm == 0 {
			pill(c, nsLabel("关闭", "Off"), colAccentText, colAccent, colAccent)
		} else {
			quickChip(c, nsLabel("关闭", "Off"), false, func() { a.Snap.PlanConfirm = 0 })
		}
		ui.Spacer(c).Grow(1)
		primaryButton(c, nsLabel("设定", "Set"), 64, func() {
			id := a.Snap.PlanID
			a.Snap.PlanID = ""
			if err := a.ScheduleRestore(id, a.Snap.PlanMinutes, a.Snap.PlanConfirm); err != nil {
				a.setActionStatus("main", nsLabel("设定临时配置", "Set temporary configuration"), "✗ 设定临时配置失败："+err.Error())
			}
		})
		button(c, tr("common.cancel"), 64, func() { a.Snap.PlanID = "" })
	})
}

// snapshotNoteEditor edits a record's note.
func (a *App) snapshotNoteEditor(c *ui.Context, rec *model.Snapshot) {
	ui.Row(c.Key("note:"+rec.ID)).Height(rowH).PaddingX(6).Gap(6).AlignItems(ui.Center).
		Background(colSurface).Border(1, colInfoBorder).Radius(ctrlRadius).Children(func() {
		ui.Text(c, nsLabel("备注:", "Note:")).FontSize(hintSize).TextColor(colLabel).SingleLine()
		c.Key("snapshot-note-input")
		ui.TextInput(c, &a.Snap.NoteText).Height(rowH - 4).FontSize(bodySize).Grow(1).Placeholder(nsLabel("如：客户现场临时地址，离开前恢复", "e.g. temporary on-site address; restore before leaving"))
		primaryButton(c, tr("common.save"), 64, func() {
			id := a.Snap.NoteID
			a.Snap.NoteID = ""
			noteTitle := nsLabel("保存备注", "Save note")
			if err := a.SetSnapshotNote(id, a.Snap.NoteText); err != nil {
				a.setActionStatus("main", noteTitle, "✗ 保存备注失败："+err.Error())
			} else {
				a.setActionStatus("main", noteTitle, "✓ 备注已保存")
			}
		})
		button(c, tr("common.cancel"), 64, func() { a.Snap.NoteID = "" })
	})
}

func (a *App) closeSnapshotComparison() {
	a.Snap.Selected, a.Snap.comparison = "", nil
}

// 对比只使用打开时的记录副本和界面已读取的网卡，不触发恢复或现场查询。
func (a *App) snapshotCompareDialog(c *ui.Context, rec *model.Snapshot, removed bool) {
	w, h := c.Size()
	width := min(float32(840), w-80)
	open := true
	closeDialog := a.closeSnapshotComparison
	ui.Modal(c.Key("snapshot-compare-modal"), &open, func() {
		ui.Column(c).Width(width).Gap(10).Children(func() {
			ndDialogHeader(c, nsLabel("配置对比", "Comparison"), "", closeDialog)
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				nsIcon(c, "network", 16, colAccent)
				nsTooltip(c, ui.Text(c, rec.Adapter.Name).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontWeight(weightHeading).FontSize(bodySize).TextColor(colText), rec.Adapter.Name)
				ui.Text(c, rec.At.Format("2006-01-02 15:04:05")).Font(monoFont).FontSize(hintSize).TextColor(colTextMuted).Shrink(0)
			})
			ui.Scroll(c).Key("compare:" + rec.ID).Label(nsLabel("配置对比内容", "Comparison details")).MaxHeight(max(100, h-212)).Children(func() {
				ui.Column(c).Shrink(0).PaddingEnd(14).Gap(10).Children(func() {
					if removed {
						note(c, nsLabel("原记录已移除，当前显示打开时的内容。", "The record was removed. Showing the copy opened earlier."))
					}
					a.snapshotCompareBody(c, rec, width-16)
				})
			})
			ui.Row(c).Shrink(0).Justify(ui.End).Padding(10, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Children(func() {
				button(c, nsLabel("关闭对比", "Close comparison"), 0, closeDialog).AutoFocus()
			})
		})
	})
	if !open {
		a.closeSnapshotComparison()
	}
}

func (a *App) snapshotCompareBody(c *ui.Context, rec *model.Snapshot, tableW float32) {
	check, checkFound := a.cachedAdapterFor(rec)
	if !checkFound {
		hint(c, nsLabel("网卡已不存在或被更换，无法对比当前状态。", "The adapter no longer exists or was replaced; cannot compare with the live state."))
	} else {
		diff := configsvc.Compare(stateTarget(check.Name, rec.Before), check)
		fieldW := localeWidth(112, 132)
		verdictW := localeWidth(96, 116)
		valW := (tableW - fieldW - verdictW) / 2
		var items []configsvc.Item
		for _, it := range diff.Items {
			if it.State != configsvc.StateSkipped {
				items = append(items, it)
			}
		}
		ui.Column(c).Shrink(0).Border(1, colBorderSoft).Radius(ctrlRadius).Clip().Children(func() {
			ui.Row(c).MinHeight(30).AlignItems(ui.Center).Background(colSurfaceSubtle).
				BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft).Children(func() {
				headerCell := func(label string, width float32, grow bool) {
					cell := ui.Box(c).Padding(5, 10)
					if grow {
						cell = cell.Grow(1).MinWidth(0)
					} else {
						cell = cell.Width(width)
					}
					cell.Children(func() {
						ui.Text(c, label).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).
							Wrap().MinWidth(0)
					})
				}
				headerCell(nsLabel("字段", "Field"), fieldW, false)
				headerCell(nsLabel("记录（恢复后）", "Record (after restore)"), valW, false)
				headerCell(nsLabel("当前", "Current"), valW, false)
				headerCell(nsLabel("判定", "Verdict"), verdictW, true)
			})
			for i, it := range items {
				borderBottom := float32(1)
				if i == len(items)-1 {
					borderBottom = 0
				}
				targetBg, targetFg := colSurface, colText
				actualBg, actualFg := colSurface, colText
				verdictFg := colTextMuted
				switch it.State {
				case configsvc.StateDiffer:
					targetBg, targetFg = colAccentSoft, colAccentSoftText
					actualBg, actualFg = colDangerBg, colDanger
					verdictFg = colDanger
				case configsvc.StateUnknown:
					targetBg, targetFg = colWarnBg, colWarn
					actualBg, actualFg = colWarnBg, colWarn
					verdictFg = colWarn
				}
				ui.Row(c).AlignItems(ui.Stretch).BorderWidth(0, 0, borderBottom, 0).BorderColor(colBorderSoft).Children(func() {
					labelFg := colTextMuted
					labelWeight := weightRegular
					if it.State == configsvc.StateDiffer {
						labelFg, labelWeight = colLabel, weightHeading
					}
					ui.Column(c).Width(fieldW).Padding(5, 10).Justify(ui.Center).Children(func() {
						ui.Text(c, string(it.Field)).FontSize(bodySize - 1).FontWeight(labelWeight).TextColor(labelFg).
							Wrap().MinWidth(0)
					})
					valueCell := func(text string, bg, fg ui.Color) {
						ui.Column(c).Width(valW).Padding(5, 10).Justify(ui.Center).Background(bg).
							BorderWidth(0, 0, 0, 1).BorderColor(colBorderSoft).Children(func() {
							ui.Text(c, emptyDash(text)).FontSize(bodySize - 1).TextColor(fg).Wrap().MinWidth(0)
						})
					}
					valueCell(it.Target, targetBg, targetFg)
					valueCell(it.Actual, actualBg, actualFg)
					ui.Row(c).Grow(1).MinWidth(0).PaddingX(9).Gap(3).AlignItems(ui.Center).Children(func() {
						ui.Text(c, it.State.String()).FontSize(hintSize).TextColor(verdictFg).SingleLine()
						if detail := strings.TrimSpace(it.Detail); detail != "" {
							nsHelp(c, string(it.Field)+nsLabel("判定", " verdict"), detail)
						}
					})
				})
			}
		})
		if diff.AllMatch() && len(diff.Unverified()) == 0 {
			hint(c, nsLabel("当前配置与记录一致，恢复不会改动任何字段。", "The current configuration matches the record; restoring would change nothing."))
		}
	}
	meta := func() {
		if rec.Target != nil {
			hint(c, nsLabel("变更目标：", "Change target: ")+rec.Target.Summary()+nsLabel("；网关 ", "; gateways ")+strings.Join(rec.Target.GatewayAddresses(), ", "))
		}
		hint(c, nsLabel("恢复范围：", "Restore scope: ")+rec.Before.RestoreScope().String()+restoreCaveat(rec.Before))
		hint(c, nsLabel("结果：", "Result: ")+emptyDash(rec.Result))
		if len(rec.Involved) > 0 {
			hint(c, nsLabel("涉及：", "Involved: ")+strings.Join(rec.Involved, "；"))
		}
	}
	ui.Column(c).Gap(3).Children(meta)
}

// restoreCaveat names what a restore of the state leaves alone, and why:
// a DNS source or metric mode that was not read, or failed to read, is
// never assumed to be automatic.
func restoreCaveat(cs model.ConfigState) string {
	var parts []string
	switch cs.DNSSource {
	case model.DNSSourceUnknown:
		parts = append(parts, "DNS 来源未读取，不改动 DNS")
	case model.DNSSourceError:
		parts = append(parts, "DNS 来源读取失败（"+emptyDash(cs.ReadErr)+"），不改动 DNS")
	}
	switch cs.Metric.Mode {
	case model.MetricModeUnknown:
		parts = append(parts, "跃点模式未读取，不改动跃点")
	case model.MetricModeError:
		parts = append(parts, "跃点读取失败（"+emptyDash(cs.Metric.ReadErr)+"），不改动跃点")
	}
	if len(parts) == 0 {
		return ""
	}
	return "（" + strings.Join(parts, "；") + "）"
}

// cachedAdapterFor finds the record's adapter in the lists the window shows.
func (a *App) cachedAdapterFor(rec *model.Snapshot) (netcfg.Adapter, bool) {
	for _, list := range [][]netcfg.Adapter{a.adapters, a.allAdapters} {
		for _, ad := range list {
			guid := strings.TrimSpace(ad.GUID)
			switch {
			case rec.Adapter.GUID != "" && guid != "":
				if store.SnapshotKey(guid) == store.SnapshotKey(rec.Adapter.GUID) {
					return ad, true
				}
			case rec.Adapter.GUID == "" && guid == "" && ad.Name == rec.Adapter.Name:
				return ad, true
			}
		}
	}
	return netcfg.Adapter{}, false
}

// snapshotRestoreManual 是历史窗口显式点击恢复的统一入口：先对比再确认，
// 最后才进入原有 restoreSnapshotRecord。
func (a *App) snapshotRestoreManual(id string) {
	a.openRestorePreview(id)
}

// snapshotDialogs draws the dialogs: a manual restore's comparison and its
// second confirmation, a restore waiting for confirmation of the external
// changes, and the exit question.
func (a *App) snapshotDialogs(c *ui.Context) {
	if a.restorePreviewOpen() {
		a.manualRestorePreviewDialog(c)
	}
	if a.Snap.ConfirmID != "" {
		open := true
		msg := "网卡在这次变更之后被外部修改，恢复会覆盖这些改动：\n"
		for _, line := range a.Snap.ConfirmWhy {
			msg += "- " + line + "\n"
		}
		msg += "\n确定按快照恢复吗？"
		res := ui.AlertDialog(c, &open, "确认恢复：检测到外部修改", msg, "取消", "确认恢复")
		if res == 1 {
			id := a.Snap.ConfirmID
			why := append([]string(nil), a.Snap.ConfirmWhy...)
			a.Snap.ConfirmID = ""
			a.Snap.ConfirmWhy = nil
			a.approveExternalRestoreGuard(id, why)
		} else if res == 0 || !open {
			a.Snap.ConfirmID = ""
			a.Snap.ConfirmWhy = nil
		}
	}
	if a.Snap.ExitOpen {
		open := true
		n := len(a.PendingRestores())
		msg := fmt.Sprintf("还有 %d 项临时配置待恢复。\n「恢复并退出」先把它们恢复到变更前的状态再退出；「保留并退出」保留当前配置不再恢复。", n)
		if count := a.envActiveCount(); count > 0 {
			msg = fmt.Sprintf("当前有 %d 个活动网络环境，%d 项临时配置。\n「恢复并退出」先恢复临时配置，再退出环境并核对原值。\n「保留并退出」保留现状，环境恢复记录可在下次打开「网络环境」时使用。", count, n)
		}
		if note := a.Snap.exitNote; note != "" {
			msg = "退出已暂停：" + note + "\n\n" + msg
		}
		res := ui.AlertDialog(c, &open, "退出 NetShift", msg,
			"取消", "保留并退出", "恢复并退出")
		switch res {
		case 1:
			a.ExitKeepAll()
		case 2:
			a.ExitRestoreAll()
		default:
			if !open {
				a.ExitCancel()
			}
		}
	}
}

// nearestPendingSnapshot is the id of the plan due first, "" when none.
func (a *App) nearestPendingSnapshot() string {
	pending := a.PendingRestores()
	if len(pending) == 0 {
		return ""
	}
	nearest := pending[0]
	for _, s := range pending[1:] {
		if s.Restore.Due.Before(nearest.Restore.Due) {
			nearest = s
		}
	}
	return nearest.ID
}

// SnapshotCountdownText is the countdown the main window shows next to its
// rollback button: the nearest pending plan's, "" when none.
func (a *App) SnapshotCountdownText() (string, bool) {
	pending := a.PendingRestores()
	if len(pending) == 0 {
		return "", false
	}
	now := a.clock()
	nearest := pending[0]
	for _, s := range pending[1:] {
		if s.Restore.Due.Before(nearest.Restore.Due) {
			nearest = s
		}
	}
	return fmt.Sprintf("[%s] %s", nearest.Adapter.Name, pendingText(nearest, now)), nearest.Important() || nearest.Restore.Held != ""
}
