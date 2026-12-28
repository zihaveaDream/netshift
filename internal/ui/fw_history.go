package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

type fwHistoryState struct {
	items, unfinishedShown []fw.Snapshot
	issues                 []fw.SnapshotIssue
	err                    string
	loading, readingPlan   bool
	loaded                 bool
	at                     time.Time
	serial, planSerial     uint64
	promptedUnfinished     string
	planSource             *fwHistSource
}

const (
	fwHistTypeKey   = "h_type"
	fwHistKindKey   = "h_kind"
	fwHistStatusKey = "h_status"
	fwHistRangeKey  = "h_range"
)

var fwHistTypeOptions = []string{"全部类型", "手动备份", "自动记录"}
var fwHistKindOptions = []string{"全部操作", "手动备份", "变更", "恢复", "撤销", "标签"}
var fwHistStatusOptions = []string{"全部结果", "处理成功", "部分或失败", "未完成", "已撤销", "范围不完整"}
var fwHistRangeOptions = []string{"全部时间", "最近 24 小时", "最近 7 天", "最近 30 天"}

func (a *App) fwRefreshHistory(ctx context.Context) {
	s := &a.fw
	if a.store == nil {
		return
	}
	if ctx == nil {
		ctx = s.viewCtx
	}
	if ctx == nil {
		return
	}
	st := &s.history
	st.planSerial++
	st.readingPlan = false
	st.serial++
	serial, dir, readSerial := st.serial, a.store.Dir, s.readSerial
	st.loading = true
	a.invalidateWindows("main")
	go func() {
		items, issues, err := fw.ListSnapshots(dir)
		a.postAffectingIf([]string{"main"}, func() bool {
			if serial != st.serial {
				return false
			}
			st.loading = false
			if ctx.Err() != nil || a.store == nil || a.store.Dir != dir || s.viewCtx != ctx || s.readSerial != readSerial || s.writing {
				return false
			}
			st.loaded = true
			if err != nil {
				// 目录不可读时保留上一份列表和最后成功时间，绝不以空历史替换。
				st.err = err.Error()
				return true
			}
			st.items, st.issues, st.err, st.at = items, issues, "", time.Now()
			var un []fw.Snapshot
			var fpParts []string
			for _, it := range items {
				if !it.Finished {
					un = append(un, it)
					fpParts = append(fpParts, it.ID)
				}
			}
			fp := strings.Join(fpParts, ",")
			if len(un) > 0 && st.promptedUnfinished != fp && len(s.dialogs) == 0 {
				st.promptedUnfinished = fp
				st.unfinishedShown = un
				a.fwHistPromptUnfinished(un)
			}
			return true
		})
	}()
}

func fwHistFilterVal(v *fwViewState, key string, opts []string) string {
	if s, ok := v.Filters[key]; ok && s != "" {
		for _, o := range opts {
			if o == s {
				return s
			}
		}
	}
	return opts[0]
}

func fwHistFilterSelect(c *ui.Context, v *fwViewState, key string, opts []string, width float32) {
	val := fwHistFilterVal(v, key, opts)
	if sel := ui.Select(c, &val, opts).Width(width).MinWidth(0).PaddingX(8).Height(rowH - 2).FontSize(bodySize).Label(opts[0]); sel.Changed() {
		v.Filters[key] = val
		v.ResetScroll()
	}
}

func fwHistKindMatch(kindLabel string, s fw.Snapshot) bool {
	switch kindLabel {
	case "手动备份":
		return s.Kind == fw.Manual
	case "变更":
		return s.Kind == fw.Change
	case "恢复":
		return s.Kind == fw.Restore
	case "撤销":
		return s.Kind == fw.Undo
	case "标签":
		return s.Kind == fw.Labels
	}
	return true
}

func fwHistCanUndo(s fw.Snapshot) bool {
	if s.Kind == fw.Manual || s.UndoneBy != "" {
		return false
	}
	results := make(map[string]fw.Result, len(s.Results))
	for _, r := range s.Results {
		results[r.StepID] = r
	}
	for _, st := range s.Steps {
		if st.CanUndo(results[st.ID]) {
			return true
		}
	}
	return false
}

func fwHistHasFailure(s fw.Snapshot) bool {
	if strings.Contains(s.Status, "失败") || strings.Contains(s.Status, "部分") || strings.Contains(s.Status, "待恢复") {
		return true
	}
	for _, r := range s.Results {
		if r.Problem != "" || strings.Contains(r.Status, "失败") || strings.Contains(r.Status, "部分") || strings.Contains(r.Status, "未验证") || strings.Contains(r.Status, "待恢复") {
			return true
		}
	}
	return false
}

func fwHistStatusMatch(status string, s fw.Snapshot) bool {
	switch status {
	case "处理成功":
		return s.Finished && !fwHistHasFailure(s) && s.UndoneBy == ""
	case "部分或失败":
		return s.Finished && fwHistHasFailure(s)
	case "未完成":
		return !s.Finished
	case "已撤销":
		return s.UndoneBy != ""
	case "范围不完整":
		return !s.Complete || len(s.Missing) > 0
	}
	return true
}

func fwHistSearchText(s fw.Snapshot) string {
	parts := []string{s.Name, s.ID, s.Kind, fwHistKindLabel(s.Kind), s.Status, fwHistStatusText(s), s.ParentID, s.Device, fwHistTimeText(s.At)}
	for _, r := range s.Rules {
		parts = append(parts, r.Name, r.ID.Name, r.Program, r.LocalPort)
	}
	for _, st := range s.Steps {
		if st.Before != nil {
			parts = append(parts, st.Before.Name, st.Before.ID.Name)
		}
	}
	for _, r := range s.Results {
		parts = append(parts, r.Status, r.Problem)
	}
	return strings.ToLower(strings.Join(parts, " "))
}

func fwHistFiltered(v *fwViewState, all []fw.Snapshot) []fw.Snapshot {
	q := strings.ToLower(strings.TrimSpace(v.Query))
	typ := fwHistFilterVal(v, fwHistTypeKey, fwHistTypeOptions)
	kind := fwHistFilterVal(v, fwHistKindKey, fwHistKindOptions)
	status := fwHistFilterVal(v, fwHistStatusKey, fwHistStatusOptions)
	rng := fwHistFilterVal(v, fwHistRangeKey, fwHistRangeOptions)
	now := time.Now()
	out := make([]fw.Snapshot, 0, len(all))
	for _, s := range all {
		if q != "" && !strings.Contains(fwHistSearchText(s), q) {
			continue
		}
		if typ == "手动备份" && s.Kind != fw.Manual {
			continue
		}
		if typ == "自动记录" && s.Kind == fw.Manual {
			continue
		}
		if !fwHistKindMatch(kind, s) || !fwHistStatusMatch(status, s) {
			continue
		}
		switch rng {
		case "最近 24 小时":
			if s.At.IsZero() || now.Sub(s.At) > 24*time.Hour {
				continue
			}
		case "最近 7 天":
			if s.At.IsZero() || now.Sub(s.At) > 7*24*time.Hour {
				continue
			}
		case "最近 30 天":
			if s.At.IsZero() || now.Sub(s.At) > 30*24*time.Hour {
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

func fwHistKindLabel(kind string) string {
	switch kind {
	case fw.Manual:
		return "手动备份"
	case fw.Change:
		return "自动变更"
	case fw.Restore:
		return "恢复"
	case fw.Undo:
		return "撤销"
	case fw.Labels:
		return "标签"
	}
	return "其他记录"
}

func fwHistStatusText(s fw.Snapshot) string {
	switch {
	case !s.Finished:
		return "未完成"
	case s.UndoneBy != "":
		return "已撤销"
	case s.Kind == fw.Manual:
		if !s.Complete || len(s.Missing) != 0 {
			return "部分备份"
		}
		return "完整备份"
	case fwHistHasFailure(s):
		return "有失败项"
	case !s.Complete || len(s.Missing) != 0:
		return "部分范围"
	default:
		return "已完成"
	}
}

func fwHistStatusColor(s fw.Snapshot) ui.Color {
	switch fwHistStatusText(s) {
	case "有失败项":
		return colDanger
	case "未完成", "部分范围", "部分备份":
		return colWarn
	case "已撤销":
		return colLabel
	}
	return colSuccess
}

func fwHistRuleStats(s fw.Snapshot) (recoverable, readOnly, tagAssoc int) {
	for _, r := range s.Rules {
		if r.Writable {
			recoverable++
		} else {
			readOnly++
		}
	}
	seen := make(map[string]bool)
	for k, tags := range s.Tags.ByInstance {
		if len(tags) > 0 && !seen[k] {
			tagAssoc++
			seen[k] = true
		}
	}
	if tagAssoc == 0 {
		seenKey := make(map[string]bool)
		for _, st := range s.Steps {
			if st.ChangeTags {
				ref := st.Before
				if ref == nil {
					ref = st.After
				}
				if ref != nil && !seenKey[ref.Key()] {
					seenKey[ref.Key()] = true
					tagAssoc++
				}
			}
		}
	}
	return
}

func (a *App) fwHistoryPage(c *ui.Context, w, h float32) {
	v := a.fwView()
	st := &a.fw.history
	ui.Column(c).Fill().Gap(8).Children(func() {
		ui.Row(c).Shrink(0).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			a.fwSearch(c, "搜索名称、编号、操作或结果", min(350, w*0.36))
			nsAction(c, "refresh", "刷新", func() { a.fwRefreshHistory(a.fw.viewCtx) }).Disabled(st.loading || a.fw.writing)
			if st.loading || st.readingPlan {
				ui.Spinner(c).Size(14, 14)
			}
			ui.Spacer(c).Grow(1)
			bw := fwButtonWidth("实际访问记录", "备份当前规则")
			button(c, "实际访问记录", bw, a.fwHistOpenEvidencePrompt).Shrink(0)
			primaryButton(c, "备份当前规则", bw, a.fwOpenManualBackup).Shrink(0).Disabled(a.fw.writing)
		})
		ui.Row(c).Gap(6).Wrap().Shrink(0).AlignItems(ui.Center).Children(func() {
			fwHistFilterSelect(c, v, fwHistTypeKey, fwHistTypeOptions, 114)
			fwHistFilterSelect(c, v, fwHistKindKey, fwHistKindOptions, 114)
			fwHistFilterSelect(c, v, fwHistRangeKey, fwHistRangeOptions, 126)
			fwHistFilterSelect(c, v, fwHistStatusKey, fwHistStatusOptions, 132)
			fwAction(c, "清除筛选", 84, colLabel, v.ClearFilters)
		})
		banner := func(text string, color ui.Color, detail func()) {
			bh := max(rowH, float32(30))
			ui.Row(c).Height(bh).Shrink(0).AlignItems(ui.Center).Gap(8).PaddingX(4).Children(func() {
				nsTooltip(c, ui.Text(c, text).FontSize(hintSize).TextColor(color).SingleLine().Grow(1).MinWidth(0).Ellipsis("…"), text)
				if detail != nil {
					nsAction(c, "", "详情", detail)
				}
			})
		}
		if st.err != "" {
			banner("历史目录读取失败（旧列表保留，最后成功 "+fwHistTimeText(st.at)+"）："+st.err, colDanger, func() {
				a.fwDetails("历史读取失败", st.err+"\n\n原快照文件未被空列表或新备份覆盖。")
			})
		}
		if len(st.issues) > 0 {
			banner(fmt.Sprintf("%d 个历史文件未通过完整性或版本校验；其余记录正常显示，损坏文件不会被覆盖。", len(st.issues)), colDanger, func() {
				var lines []string
				for _, iss := range st.issues {
					lines = append(lines, iss.File+"\n"+iss.Problem)
				}
				a.fwDetails("损坏或不兼容的历史文件", strings.Join(lines, "\n\n"))
			})
		}
		var unfinished []fw.Snapshot
		for _, s := range st.items {
			if !s.Finished {
				unfinished = append(unfinished, s)
			}
		}
		if len(unfinished) > 0 {
			banner(fmt.Sprintf("发现 %d 条未完成记录（可能由写入中断或进程退出造成），请选择查看、撤销或恢复。", len(unfinished)), colWarn, func() {
				a.fwHistPromptUnfinished(unfinished)
			})
		}
		rows := fwHistFiltered(v, st.items)
		a.fwCounts(len(rows), len(st.items), st.at)
		rows = fwGridPage(v, rows, func(item fw.Snapshot) fwOrderKey {
			switch v.Sort {
			case "count":
				return fwOrderKey{n: int64(len(item.Rules))}
			case "time":
				return fwOrderKey{n: item.At.UnixNano()}
			case "kind":
				return fwTextKey(fwHistKindLabel(item.Kind))
			case "status":
				return fwTextKey(fwHistStatusText(item))
			default:
				return fwTextKey(item.Name)
			}
		})
		width := fwHistColumns(w)
		fwGridHead(c, func() {
			fwSortHeading(c, v, "name", "备份名称", width.name, true)
			fwSortHeading(c, v, "time", "时间", width.at, false)
			if width.kind > 0 {
				fwSortHeading(c, v, "kind", "类型", width.kind, false)
			}
			if width.count > 0 {
				fwSortHeading(c, v, "count", "规则数", width.count, false)
			}
			fwSortHeading(c, v, "status", "状态", width.status, false)
			fwHeading(c, "操作", width.actions)
		})
		if len(rows) == 0 {
			switch {
			case st.loading && len(st.items) == 0:
				toolEmpty(c, "history", "正在读取规则快照…", "")
			case st.err != "" && len(st.items) == 0:
				toolEmpty(c, "history", "历史目录暂时不可读", "查看上方原因后重试")
			case len(st.items) == 0:
				toolEmpty(c, "history", "暂无备份", "选择「备份当前规则」保存本机规则和防护设置")
			default:
				a.fwNoMatch(c)
			}
			return
		}
		numbers := fwHistShortIDs(st.items, width.at)
		fwGridScroll(c, v, "规则快照列表", rows, func(s fw.Snapshot) {
			a.fwHistRow(c, s, width, numbers[s.ID])
		})
	})
}

type fwHistWidths struct {
	name, at, kind, count, status, actions float32
}

// 窄窗先把类型和条数移到提示与展开区；保留精确到秒的时间和固定操作列。
func fwHistColumns(w float32) fwHistWidths {
	x := fwHistWidths{at: 166, kind: 80, count: 68, status: 82, actions: 5*64 + 4*fwButtonGap}
	cols := 6
	if w < 920 {
		x.at, x.actions = 136, 5*60+4*fwButtonGap
	}
	if w < 850 {
		x.kind = 0
		cols--
	}
	if w < 760 {
		x.count = 0
		cols--
	}
	if w < 690 {
		x.at, x.status = 112, 70
	}
	x.name = max(0, fwGridWidth(w, cols)-x.at-x.kind-x.count-x.status-x.actions)
	return x
}

func fwHistTimeText(t time.Time) string {
	if t.IsZero() {
		return "未记录"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func fwHistRowTime(at time.Time, width float32) string {
	if at.IsZero() || width >= 166 {
		return fwHistTimeText(at)
	}
	if width < 130 {
		return at.Local().Format("01-02 15:04:05")
	}
	return at.Local().Format("06-01-02 15:04:05")
}

// 在完整列表上编号，跨筛选、排序和分页保留同一标记。尾号也重复时改用组内序号。
func fwHistShortIDs(items []fw.Snapshot, timeWidth float32) map[string]string {
	groups := make(map[string][]string)
	for _, s := range items {
		key := s.Name + "\x00" + fwHistRowTime(s.At, timeWidth)
		groups[key] = append(groups[key], s.ID)
	}
	out := make(map[string]string)
	for _, ids := range groups {
		if len(ids) < 2 {
			continue
		}
		seen := make(map[string]bool, len(ids))
		for _, id := range ids {
			short := id[max(0, len(id)-5):]
			out[id] = "#" + short
			seen[short] = true
		}
		if len(seen) != len(ids) {
			for i, id := range ids {
				out[id] = fmt.Sprintf("#%d", i+1)
			}
		}
	}
	return out
}

func (a *App) fwHistRow(c *ui.Context, s fw.Snapshot, width fwHistWidths, number string) {
	v := a.fwView()
	expanded := v.Expanded[s.ID]
	stamp := fwHistTimeText(s.At)
	short := fwHistRowTime(s.At, width.at)
	rec, ro, tags := fwHistRuleStats(s)
	tip := fmt.Sprintf("%s\n%s\n编号：%s\n%s，规则 %d 条\n%s", s.Name, stamp, s.ID, fwHistKindLabel(s.Kind), len(s.Rules), nonEmptyFWHist(s.Status, fwHistStatusText(s)))
	var detail func()
	if expanded {
		detail = func() {
			ui.Column(c).Padding(10).Gap(5).Background(colSurfaceSubtle).Radius(ctrlRadius).Children(func() {
				fwSectionTitle(c, s.Name)
				fwHistNumericKV(c, "备份时间", stamp)
				fwHistNumericKV(c, "备份编号", s.ID)
				trafficKV(c, "备份范围", fmt.Sprintf("%s，可恢复 %d 条，只读参考 %d 条，%d 条规则有标签", fwHistKindLabel(s.Kind), rec, ro, tags))
				if len(s.Steps) > 0 {
					trafficKV(c, "执行情况", fmt.Sprintf("%d 个步骤，%d 条结果", len(s.Steps), len(s.Results)))
				}
				fwHistMissing(c, s)
			})
		}
	}
	fwGridRow(c, "snap-"+s.ID, expanded || v.Current == s.ID, func() {
		ui.Row(c).Width(width.name).MinWidth(0).Gap(4).AlignItems(ui.Center).Children(func() {
			nsTooltip(c, fwText(c, s.Name, width.name, true).Grow(1).TextAlign(ui.Start), tip)
			if number != "" {
				nsTooltip(c, fwData(c, number, 50, false).Shrink(0), "编号："+s.ID)
			}
		})
		nsTooltip(c, fwData(c, short, width.at, false), stamp+"\n编号："+s.ID)
		if width.kind > 0 {
			fwText(c, fwHistKindLabel(s.Kind), width.kind, false)
		}
		if width.count > 0 {
			nsTooltip(c, fwData(c, fmt.Sprint(len(s.Rules)), width.count, true), fmt.Sprintf("规则范围\n可恢复：%d 条\n只读参考：%d 条", rec, ro))
		}
		nsTooltip(c, fwText(c, fwHistStatusText(s), width.status, true).TextColor(fwHistStatusColor(s)), tip)
		a.fwHistRowActions(c, &s, width.actions)
	}, detail)
}

func nonEmptyFWHist(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func (a *App) fwHistRowActions(c *ui.Context, s *fw.Snapshot, width float32) {
	v := a.fwView()
	fwActionRow(c, width, 5, func(bw float32) {
		start := func(mode string) {
			v.Current, v.Selected[s.ID] = s.ID, true
			a.fwHistLoadForPlan(s.ID, mode)
		}
		nsTooltip(c, fwAction(c, "恢复", bw, colAccent, func() { start(fw.Restore) }).Disabled(a.fw.writing || !fwHistCanRestore(*s)), "选择要恢复的规则、标签和防护设置")
		if fwHistCanUndo(*s) {
			nsTooltip(c, fwAction(c, "撤销", bw, colLabel, func() { start(fw.Undo) }).Disabled(a.fw.writing), "撤销本次已核实的变更")
		} else {
			ui.Box(c).Width(bw).Shrink(0)
		}
		fwAction(c, "详情", bw, colLabel, func() { a.fwHistDetails(s.ID) })
		fwAction(c, boolOnOff(v.Expanded[s.ID], "收起", "展开"), bw, colLabel, func() { v.Expanded[s.ID] = !v.Expanded[s.ID] })
		nsTooltip(c, fwAction(c, "访问记录", bw, colLabel, func() { a.fwOpenEvidence(s.ID) }), "查看或录入这份备份的实际访问结果")
	})
}

func fwHistCanRestore(s fw.Snapshot) bool {
	return len(s.Steps) > 0 || len(s.Rules) > 0 || len(s.Profiles) > 0
}

func (a *App) fwHistLoadForPlan(id, mode string) {
	a.fwHistReadPlan(id, mode, nil)
}

func (a *App) fwHistReadPlan(id, mode string, source *fwHistSource) {
	s := &a.fw
	if a.store == nil || s.viewCtx == nil || s.writing || source.problem(a) != "" {
		return
	}
	expected := s.history.findSnapshot(id)
	if source != nil {
		expected = &source.snap
	}
	s.history.planSerial++
	ctx, dir, serial := s.viewCtx, a.store.Dir, s.history.planSerial
	topBefore, origin, readSerial, historySerial := a.fwTop(), a.fwView(), s.readSerial, s.history.serial
	s.history.readingPlan = true
	a.invalidateWindows("main")
	go func() {
		snap, err := fw.LoadSnapshot(dir, id)
		a.postAffectingIf([]string{"main"}, func() bool {
			if serial != s.history.planSerial {
				return false
			}
			s.history.readingPlan = false
			if ctx.Err() != nil || s.viewCtx != ctx || s.view != origin || a.store == nil || a.store.Dir != dir ||
				s.writing || s.readSerial != readSerial || s.history.serial != historySerial || a.fwTop() != topBefore {
				return true
			}
			if err != nil || expected != nil && !fwHistSameSnapshot(*expected, snap) {
				msg := "原备份已变更，请重新读取备份列表后再操作。"
				if err != nil {
					msg = "原备份不可用，请重新读取备份列表。\n" + err.Error()
				}
				if source != nil {
					source.invalid = msg
				} else {
					a.fwDetails("备份不可用", msg)
				}
				return true
			}
			a.fwHistOpenPlan(snap, mode)
			return true
		})
	}()
}

func (a *App) fwHistPromptUnfinished(list []fw.Snapshot) {
	frozen, _ := fw.Clone(list)
	if len(frozen) == 0 {
		return
	}
	numbers := fwHistShortIDs(frozen, 166)
	a.fwPush(fwDialog{
		Title: "存在未完成的历史记录", Cancel: "稍后处理",
		Body: func(c *ui.Context) {
			fwCaption(c, "写入可能中断。请先核对系统现状，再决定是否恢复或撤销。")
			for _, s := range frozen {
				ui.Row(c.Key("unfin-" + s.ID)).Padding(8).Background(colSurfaceSubtle).Radius(ctrlRadius).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						fwSectionTitle(c, s.Name)
						ui.Text(c, strings.TrimSpace(fwHistTimeText(s.At)+"    "+numbers[s.ID])).Font(monoFont).FontFeatures("tnum").FontSize(bodySize)
						nsTooltip(c, ui.Text(c, fmt.Sprintf("%d 个步骤，%d 条结果", len(s.Steps), len(s.Results))).FontSize(hintSize), "编号："+s.ID+"\n"+s.Status)
					})
					button(c, "查看详情", fwButtonWidth("查看详情"), func() { a.fwHistDetails(s.ID) }).Shrink(0)
				})
			}
		},
		Actions: func(c *ui.Context) {
			button(c, "重新读取", fwButtonWidth("重新读取"), func() {
				a.fwPop()
				a.fwRefresh()
			})
		},
	})
}

func (a *App) fwOpenManualBackup() {
	if a.store == nil || a.fw.writing {
		return
	}
	name, dir := "", a.store.Dir
	var saving, technical bool
	var dlg *fwDialog
	dlg = a.fwPush(fwDialog{
		Title: "备份当前规则", Cancel: "取消", Width: 680, Drawer: true,
		Dirty:  func() bool { return !saving && strings.TrimSpace(name) != "" },
		Locked: func() bool { return saving },
		Body: func(c *ui.Context) {
			p := a.fw.policy
			formRowW(c, "备份名称", 84, func() {
				textField(c, &name, 0).Grow(1).MinWidth(0).Placeholder("留空则按时间生成名称").Disabled(saving).Label("备份名称（选填）")
			})
			fwPanel(c, func() {
				switch {
				case p.Device == "" || p.Version == "":
					ui.Text(c, "正在等待完整策略。读取完成后可保存备份。").TextColor(colWarn).Wrap()
				case a.fw.policyErr != "" || a.fw.tagErr != "":
					ui.Text(c, "范围待核实：当前读数已过期，重新读取失败将停止备份。").TextColor(colWarn).Wrap()
				case len(p.Missing) > 0:
					ui.Text(c, "部分备份：以下来源缺失，将只保存可读取的内容。").TextColor(colWarn).Wrap()
					fwCaption(c, strings.Join(p.Missing, "、"))
				default:
					fwSectionTitle(c, "完整备份")
				}
				fwCaption(c, "保存时重新读取本机全部规则、网络防护设置和标签，范围与筛选、勾选无关。")
				if p.Version != "" {
					writable, tagged := 0, 0
					for _, r := range p.Rules {
						if r.Writable {
							writable++
						}
						if len(a.fw.tags.ByInstance[r.Key()]) != 0 {
							tagged++
						}
					}
					trafficKV(c, "当前规则", fmt.Sprintf("可恢复 %d 条，只读参考 %d 条，%d 条有标签", writable, len(p.Rules)-writable, tagged))
				}
				fwHistProfiles(c, p.Profiles)
			})
			fwMoreButton(c, "技术信息", &technical)
			if technical {
				fwPanel(c, func() {
					trafficKV(c, "保存目录", dir)
					trafficKV(c, "设备标识", nonEmptyFWHist(p.Device, "未读取"))
					trafficKV(c, "策略版本", nonEmptyFWHist(p.Version, "未读取"))
					fwCaption(c, "备份包含网卡标识和名称。同名备份按编号和时间区分。")
					fwCaption(c, "备份不含访问记录、活动连接、进程、其他应用设置、系统审计和网卡 IP 配置。")
					if problem := a.fwProblems(); problem != "" {
						fwCaption(c, problem)
					}
				})
			}
		},
		Actions: func(c *ui.Context) {
			if saving {
				ui.Spinner(c).Size(14, 14)
				hint(c, "正在读取并保存备份…")
			}
			primaryButton(c, "保存备份", fwButtonWidth("保存备份"), func() {
				if saving || a.fw.writing || a.fwTop() != dlg {
					return
				}
				if a.store == nil || a.store.Dir != dir {
					dlg.Error = "数据目录已切换，请重新打开备份窗口。"
					return
				}
				if err := a.fwBeginWrite(false); err != nil {
					dlg.Error = err.Error()
					a.invalidateWindows("main")
					return
				}
				saving, dlg.Error = true, ""
				backupName := name
				a.invalidateWindows("main")
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
					defer cancel()
					pNow, err := fw.ReadPolicy(ctx)
					var snap fw.Snapshot
					if err == nil && pNow.Device == "" {
						err = fmt.Errorf("重新读取策略缺少本机标识，已停止备份")
					}
					if err == nil {
						var tagsNow fw.TagIndex
						tagsNow, err = fw.ReadTags(dir, pNow)
						if err == nil {
							snap, err = fw.NewManualSnapshot(pNow, tagsNow, backupName)
						}
					}
					if err == nil {
						err = fw.SaveSnapshot(dir, snap)
					}
					var backErr error
					if err == nil {
						back, lerr := fw.LoadSnapshot(dir, snap.ID)
						if lerr != nil {
							backErr = lerr
						} else if back.ID != snap.ID || back.Name != snap.Name {
							backErr = fmt.Errorf("备份回读身份不一致")
						}
					}
					a.postAffectingIf([]string{"main"}, func() bool {
						a.fwEndWrite()
						saving = false
						if a.fwTop() != dlg || a.store == nil || a.store.Dir != dir {
							return true
						}
						switch {
						case err != nil:
							dlg.Error = "备份失败：" + err.Error()
						case backErr != nil:
							dlg.Error = "备份已保存，回读校验失败：" + backErr.Error()
						default:
							a.fwPop()
							a.fwFeedback(fmt.Sprintf("已保存%s「%s」，共 %d 条规则", fwHistStatusText(snap), snap.Name, len(snap.Rules)))
						}
						return true
					})
				}()
			}).Label("保存备份").Disabled(saving || a.fw.writing || a.fw.policy.Device == "" || a.fw.policy.Version == "")
		},
	})
}

func (a *App) fwHistOpenEvidencePrompt() {
	scope := ""
	var dlg *fwDialog
	dlg = a.fwPush(fwDialog{
		Title: "实际访问记录", Cancel: "取消", Width: 560,
		Body: func(c *ui.Context) {
			formRowW(c, "关联编号", 76, func() {
				if textField(c, &scope, 0).Grow(1).MinWidth(0).Placeholder("例如 tcp:10808").Label("关联编号").Changed() {
					dlg.Error = ""
				}
			})
			fwCaption(c, "输入端口服务键、规则实例标识、操作或备份编号，查看和记录实测结果。")
		},
		Actions: func(c *ui.Context) {
			primaryButton(c, "打开记录", fwButtonWidth("打开记录"), func() {
				id := strings.TrimSpace(scope)
				if id == "" {
					dlg.Error = "请填写关联编号"
					a.invalidateWindows("main")
					return
				}
				a.fwPop()
				a.fwOpenEvidence(id)
			})
		},
	})
}
