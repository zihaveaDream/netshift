package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/configsvc"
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

// SnapshotHistoryView draws the configuration history window: the
// temporary configurations with their countdown on top, the timeline of
// every adapter's changes under the filters, a comparison panel for the
// selected record, and the dialogs of a restore that needs confirmation,
// of a plan, of a note, and of the exit.
func (a *App) SnapshotHistoryView(c *ui.Context) {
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
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(colGap).Children(func() {
				if len(pending) > 0 || a.Snap.UnfinishedAtStart > 0 {
					a.snapshotPendingPanel(c, pending)
				}
				a.snapshotTimelinePanel(c, histories, rows)
				if a.Snap.Selected != "" {
					if row := a.snapshotRowOf(rows, a.Snap.Selected); row.rec != nil {
						a.snapshotComparePanel(c, row)
					}
				}
			})
		})
		footerBar(c, func() {
			button(c, tr("common.refresh"), 84, a.refreshSnapshots).Disabled(a.busyNow() || a.ApplyBusy())
			if len(pending) > 0 {
				button(c, tr("snapshot.keep_all"), 96, func() { a.keepAllSnapshots() }).Disabled(a.busyNow())
			}
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("snapshots") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
	a.snapshotDialogs(c)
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
	histories, errs := a.readSnapshots()
	if len(errs) > 0 {
		a.setSnapshotErr(errs[0])
		a.setStatus(fmt.Sprintf("⚠ 配置历史刷新失败，已保留当前记录（%d 项错误）：%v", len(errs), errs[0]))
		return
	}
	a.publishSnapshots(histories, nil, startedAt)
	a.releaseSnapshotTimer()
	a.ensureSnapshotTimer()
	a.setStatus("✓ 配置历史已刷新")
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
	panelHeader(c, tr("snapshot.temp.title"), 0, func() {
		if n := a.Snap.UnfinishedAtStart; n > 0 {
			pill(c, fmt.Sprintf("上次运行未完成 %d 项", n), colWarn, colWarnBg, colWarnBorder)
		}
		pill(c, fmt.Sprintf("待恢复 %d 项", len(pending)), colWarn, colWarnBg, colWarnBorder)
	}, func() {
		hint(c, "临时配置到时自动恢复到变更前的状态；计时只在 NetShift 运行期间进行，关闭后到期的记录会在下次启动时提示。")
		for _, s := range pending {
			a.snapshotPendingRow(c, s, now)
		}
		if n := a.Snap.UnfinishedAtStart; n > 0 && len(pending) == 0 {
			hint(c, "上次运行未完成的临时配置已处理。")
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
	ui.Row(c.Key("pending:"+s.ID)).Height(44).PaddingX(6).Gap(6).AlignItems(ui.Center).
		Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
		ui.Column(c).Width(300).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, fmt.Sprintf("[%s] %s · %s", s.Adapter.Name, s.Source, s.At.Format("01-02 15:04:05"))).FontSize(bodySize).TextColor(colText).
				SingleLine().Ellipsis("…").MinWidth(0)
			ui.Text(c, fmt.Sprintf("变更前 %s → 变更后 %s", s.Before.Summary(), afterSummary(s))).FontSize(hintSize).TextColor(colTextMuted).
				SingleLine().Ellipsis("…").MinWidth(0)
		})
		pill(c, pendingText(s, now), fg, bg, bdr)
		ui.Spacer(c).Grow(1)
		if unfinished {
			ui.Text(c, "⚠ 上次运行未完成，不会自动恢复").FontSize(hintSize).TextColor(colDanger).SingleLine().
				Tooltip("这项临时配置来自上次运行，本次只提示；请选择恢复或保留")
			quickChip(c, "保留", false, func() { _ = a.KeepRestore(s.ID) })
			dangerButton(c, tr("snapshot.restore_now"), 92, func() { a.restoreSnapshotRecord(s.ID, snapshotSourceRestore, false) }).Disabled(a.busyNow())
			return
		}
		if plan.Held != "" {
			reason := plan.Held
			if r := []rune(reason); len(r) > 40 {
				reason = string(r[:40]) + "…"
			}
			ui.Text(c, "⚠ "+reason).FontSize(hintSize).TextColor(colDanger).SingleLine().MinWidth(0).Tooltip(plan.Held)
			if strings.HasPrefix(plan.Held, "恢复失败") || strings.HasPrefix(plan.Held, "回读") {
				// A failed or unverified restore: the retry runs the same checks.
				primaryButton(c, tr("snapshot.retry"), 64, func() { a.restoreSnapshotRecord(s.ID, snapshotSourceRestore, false) }).Disabled(a.busyNow())
			} else {
				primaryButton(c, tr("snapshot.confirm_restore"), 92, func() { a.restoreSnapshotRecord(s.ID, snapshotSourceRestore, true) }).Disabled(a.busyNow())
			}
			quickChip(c, "保留", false, func() { _ = a.KeepRestore(s.ID) })
			return
		}
		quickChip(c, "保留", false, func() { _ = a.KeepRestore(s.ID) })
		if plan.Mode == model.RestoreTimed && plan.Confirm == nil {
			quickChip(c, "+15 分钟", false, func() { _ = a.ExtendRestore(s.ID, 15) })
		}
		dangerButton(c, "立即恢复", 92, func() { a.restoreSnapshotRecord(s.ID, snapshotSourceRestore, false) }).Disabled(a.busyNow())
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
	const (
		colTime   float32 = 128
		colIf     float32 = 104
		colChange float32 = 300
		colResult float32 = 96
		colAction float32 = 330
	)
	start, end := a.snapshotPage(len(rows))
	headerRight := func() {
		if a.Snap.Selected != "" {
			quickChip(c, "关闭对比", false, func() { a.Snap.Selected = "" })
		}
		if filtered := strings.TrimSpace(a.Snap.Query) != "" || a.Snap.Adapter != snapshotFilterAllAdapters || a.Snap.Location != snapshotFilterAllLocations; filtered {
			pill(c, fmt.Sprintf("筛选出 %d 条", len(rows)), colWarn, colWarnBg, colWarnBorder)
			quickChip(c, "清除筛选", false, func() {
				a.Snap.Query, a.Snap.Adapter, a.Snap.Location = "", snapshotFilterAllAdapters, snapshotFilterAllLocations
			})
		}
		if pages := (len(rows) + snapshotPageSize - 1) / snapshotPageSize; pages > 1 {
			quickChip(c, "‹ 上一页", a.Snap.Page == 0, func() { a.Snap.Page-- })
			pill(c, fmt.Sprintf("第 %d / %d 页", a.Snap.Page+1, pages), colSurfaceSubtle, colSurface, colBorderSoft)
			quickChip(c, "下一页 ›", a.Snap.Page >= pages-1, func() { a.Snap.Page++ })
			quickChip(c, "末页", a.Snap.Page >= pages-1, func() { a.Snap.Page = pages - 1 })
		}
	}
	panelHeader(c, tr("snapshot.history.title"), 0, headerRight, func() {
		if a.Snap.Adapter == "" {
			a.Snap.Adapter = snapshotFilterAllAdapters
		}
		if a.Snap.Location == "" {
			a.Snap.Location = snapshotFilterAllLocations
		}
		formRow(c, "筛选记录:", func() {
			searchField(c, &a.Snap.Query, "按网卡、来源、备注、地点、地址或结果筛选").Grow(1)
			ui.Select(c, &a.Snap.Adapter, a.snapshotAdapterOptions(histories)).Width(200).Height(rowH - 2).FontSize(bodySize)
			ui.Select(c, &a.Snap.Location, a.snapshotLocationOptions(histories)).Width(160).Height(rowH - 2).FontSize(bodySize)
		})
		if err := a.SnapshotErr(); err != "" {
			note(c, err)
		}
		ui.Row(c).Height(24).PaddingX(7).Gap(6).AlignItems(ui.Center).Children(func() {
			headerCell := func(label string, width float32) {
				ui.Text(c, label).Width(width).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
			}
			headerCell("时间", colTime)
			headerCell("网卡", colIf)
			headerCell("变更前 → 变更后", colChange)
			headerCell("结果", colResult)
			ui.Text(c, "操作").Width(colAction).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
		})
		switch {
		case len(rows) == 0 && len(histories) == 0:
			ui.Column(c).PaddingY(14).Gap(4).Children(func() {
				hint(c, "暂无配置历史。修改网卡配置前会自动记录变更前的状态，可随时在这里恢复。")
			})
		case len(rows) == 0:
			hint(c, "没有匹配当前筛选条件的记录。")
		default:
			ui.Column(c).Gap(4).Children(func() {
				for _, row := range rows[start:end] {
					a.snapshotRowView(c, row, colTime, colIf, colChange, colResult, colAction)
				}
			})
		}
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
func (a *App) snapshotRowView(c *ui.Context, row snapshotRow, colTime, colIf, colChange, colResult, colAction float32) {
	rec := row.rec
	now := a.clock()
	bg := colSurfaceSubtle
	if rec.Important() {
		bg = ui.Hex("#fff9f7")
	}
	ui.Row(c.Key("snap:"+rec.ID)).Height(52).PaddingX(6).Gap(6).AlignItems(ui.Center).
		Background(bg).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
		ui.Column(c).Width(colTime).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, rec.At.Format("2006-01-02 15:04:05")).FontSize(hintSize).TextColor(colText).SingleLine().Ellipsis("…").MinWidth(0)
			ui.Text(c, rec.Source).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0)
		})
		ui.Column(c).Width(colIf).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, rec.Adapter.Name).FontSize(bodySize).TextColor(colText).SingleLine().Ellipsis("…").MinWidth(0)
			ui.Text(c, rec.Location).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0)
		})
		ui.Column(c).Width(colChange).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, rec.Before.Summary()+" → "+afterSummary(rec)).FontSize(bodySize).TextColor(colText).SingleLine().Ellipsis("…").MinWidth(0)
			ui.Text(c, scopeLine(rec)).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0)
		})
		ui.Column(c).Width(colResult).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, emptyDash(rec.Result)).FontSize(hintSize).TextColor(colText).SingleLine().Ellipsis("…").MinWidth(0)
			if rec.Restore != nil {
				ui.Text(c, pendingText(rec, now)).FontSize(hintSize).TextColor(colDanger).SingleLine().Ellipsis("…").MinWidth(0)
			} else if rec.Note != "" {
				ui.Text(c, rec.Note).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0).Tooltip(rec.Note)
			}
		})
		ui.Row(c).Width(colAction).Gap(4).AlignItems(ui.Center).Justify(ui.End).Children(func() {
			quickChip(c, "恢复", a.busyNow(), func() { a.restoreSnapshotRecord(rec.ID, snapshotSourceRestore, false) })
			quickChip(c, "对比", false, func() {
				if a.Snap.Selected == rec.ID {
					a.Snap.Selected = ""
				} else {
					a.Snap.Selected = rec.ID
				}
			})
			quickChip(c, "另存预设", false, func() { a.SaveSnapshotAsPreset(rec.ID) })
			quickChip(c, lockLabel(rec), false, func() { _ = a.LockSnapshot(rec.ID, !rec.Locked) })
			quickChip(c, "备注", false, func() {
				a.Snap.NoteID, a.Snap.NoteText = rec.ID, rec.Note
			})
			quickChip(c, "临时…", false, func() {
				a.Snap.PlanID, a.Snap.PlanMinutes, a.Snap.PlanConfirm = rec.ID, 30, 0
			})
		})
	})
	if rec.ID == a.Snap.PlanID {
		a.snapshotPlanEditor(c, rec)
	}
	if rec.ID == a.Snap.NoteID {
		a.snapshotNoteEditor(c, rec)
	}
}

func lockLabel(rec *model.Snapshot) string {
	if rec.Locked {
		return "解锁"
	}
	return "锁定"
}

func scopeLine(rec *model.Snapshot) string {
	s := rec.Scope.String()
	if rec.Important() {
		s += " · 重要"
	}
	if rec.Locked {
		s += " · 已锁定"
	}
	if len(rec.Involved) > 0 {
		s += " · " + strings.Join(rec.Involved, "；")
	}
	return s
}

// snapshotPlanEditor sets a record's plan: the duration, the confirm window,
// and 设定 or 取消.
func (a *App) snapshotPlanEditor(c *ui.Context, rec *model.Snapshot) {
	ui.Row(c.Key("plan:"+rec.ID)).Height(40).PaddingX(6).Gap(6).AlignItems(ui.Center).
		Background(colSurface).Border(1, colInfoBorder).Radius(ctrlRadius).Children(func() {
		ui.Text(c, "变更 "+rec.At.Format("15:04:05")+" 临时保留：").FontSize(hintSize).TextColor(colLabel).SingleLine()
		for _, m := range []int{5, 15, 30, 60} {
			m := m
			label := fmt.Sprintf("%d 分钟", m)
			if a.Snap.PlanMinutes == m {
				pill(c, label, colAccentText, colAccent, colAccent)
			} else {
				quickChip(c, label, false, func() { a.Snap.PlanMinutes = m })
			}
		}
		if a.Snap.PlanMinutes == 0 {
			pill(c, "本次会话", colAccentText, colAccent, colAccent)
		} else {
			quickChip(c, "本次会话", false, func() { a.Snap.PlanMinutes = 0 })
		}
		ui.Text(c, "确认时限:").FontSize(hintSize).TextColor(colLabel).SingleLine()
		for _, s := range []int{15, 30, 60, 120} {
			s := s
			label := fmt.Sprintf("%d 秒", s)
			if a.Snap.PlanConfirm == s {
				pill(c, label, colAccentText, colAccent, colAccent)
			} else {
				quickChip(c, label, false, func() { a.Snap.PlanConfirm = s })
			}
		}
		if a.Snap.PlanConfirm == 0 {
			pill(c, "关闭", colAccentText, colAccent, colAccent)
		} else {
			quickChip(c, "关闭", false, func() { a.Snap.PlanConfirm = 0 })
		}
		ui.Spacer(c).Grow(1)
		primaryButton(c, "设定", 64, func() {
			id := a.Snap.PlanID
			a.Snap.PlanID = ""
			if err := a.ScheduleRestore(id, a.Snap.PlanMinutes, a.Snap.PlanConfirm); err != nil {
				a.setStatus("✗ 设定临时配置失败：" + err.Error())
			}
		})
		button(c, tr("common.cancel"), 64, func() { a.Snap.PlanID = "" })
	})
}

// snapshotNoteEditor edits a record's note.
func (a *App) snapshotNoteEditor(c *ui.Context, rec *model.Snapshot) {
	ui.Row(c.Key("note:"+rec.ID)).Height(rowH).PaddingX(6).Gap(6).AlignItems(ui.Center).
		Background(colSurface).Border(1, colInfoBorder).Radius(ctrlRadius).Children(func() {
		ui.Text(c, "备注:").FontSize(hintSize).TextColor(colLabel).SingleLine()
		ui.TextInput(c, &a.Snap.NoteText).Height(rowH - 4).FontSize(bodySize).Grow(1).Placeholder("如：客户现场临时地址，离开前恢复")
		primaryButton(c, tr("common.save"), 64, func() {
			id := a.Snap.NoteID
			a.Snap.NoteID = ""
			if err := a.SetSnapshotNote(id, a.Snap.NoteText); err != nil {
				a.setStatus("✗ 保存备注失败：" + err.Error())
			} else {
				a.setStatus("✓ 备注已保存")
			}
		})
		button(c, tr("common.cancel"), 64, func() { a.Snap.NoteID = "" })
	})
}

// snapshotComparePanel shows the selected record against the adapter as it
// is now: what a restore would change, field by field, and the outcome the
// record keeps.
func (a *App) snapshotComparePanel(c *ui.Context, row snapshotRow) {
	rec := row.rec
	// The display compares against the list the window already shows; a
	// restore re-reads the machine for itself.
	check, checkFound := a.cachedAdapterFor(rec)
	panelHeader(c, "对比："+rec.Adapter.Name+" "+rec.At.Format("2006-01-02 15:04:05")+" 的记录与当前", 0, func() {
		quickChip(c, "关闭", false, func() { a.Snap.Selected = "" })
	}, func() {
		if !checkFound {
			hint(c, "网卡已不存在或被更换，无法对比当前状态。")
		} else {
			diff := configsvc.Compare(stateTarget(check.Name, rec.Before), check)
			ui.Row(c).Height(22).PaddingX(6).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "字段").Width(96).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
				ui.Text(c, "记录（恢复后）").Width(200).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
				ui.Text(c, "当前").Width(200).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
				ui.Text(c, "判定").Grow(1).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
			})
			for _, it := range diff.Items {
				if it.State == configsvc.StateSkipped {
					continue
				}
				fg := colText
				switch it.State {
				case configsvc.StateDiffer:
					fg = colDanger
				case configsvc.StateUnknown:
					fg = colWarn
				}
				ui.Row(c).Height(22).PaddingX(6).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, string(it.Field)).Width(96).FontSize(hintSize).TextColor(colText).SingleLine()
					ui.Text(c, emptyDash(it.Target)).Width(200).FontSize(hintSize).TextColor(fg).SingleLine().Ellipsis("…").MinWidth(0)
					ui.Text(c, emptyDash(it.Actual)).Width(200).FontSize(hintSize).TextColor(colText).SingleLine().Ellipsis("…").MinWidth(0)
					ui.Text(c, it.State.String()+" "+it.Detail).Grow(1).MinWidth(0).FontSize(hintSize).TextColor(fg).SingleLine().Ellipsis("…")
				})
			}
			if !diff.HasChanges() {
				hint(c, "当前配置与记录一致，恢复不会改动任何字段。")
			}
		}
		if rec.Target != nil {
			hint(c, "变更目标："+rec.Target.Summary()+"；网关 "+strings.Join(rec.Target.GatewayAddresses(), ", "))
		}
		hint(c, "恢复范围："+rec.Before.RestoreScope().String()+restoreCaveat(rec.Before))
		hint(c, "结果："+emptyDash(rec.Result))
		if len(rec.Involved) > 0 {
			hint(c, "涉及："+strings.Join(rec.Involved, "；"))
		}
	})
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

// snapshotDialogs draws the dialogs: a restore waiting for confirmation of
// the external changes, and the exit question.
func (a *App) snapshotDialogs(c *ui.Context) {
	if a.Snap.ConfirmID != "" {
		open := true
		msg := "网卡在这次变更之后被外部修改，恢复会覆盖这些改动：\n"
		for _, line := range a.Snap.ConfirmWhy {
			msg += "· " + line + "\n"
		}
		msg += "\n确定按快照恢复吗？"
		res := ui.AlertDialog(c, &open, "确认恢复：检测到外部修改", msg, "取消", "确认恢复")
		if res == 1 {
			id := a.Snap.ConfirmID
			a.Snap.ConfirmID = ""
			a.restoreSnapshotRecord(id, snapshotSourceRestore, true)
		} else if res == 0 || !open {
			a.Snap.ConfirmID = ""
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
