package ui

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

type fwHistTagChoice struct {
	Name, OrigColor string
	Color           ui.Color
	Action          int // 0 保持，1 明确添加，-1 明确移除
	Base            string
	Have, Total     int
}

type fwHistTagDraft struct {
	dir, tagVersion      string
	rules                []fw.Rule
	original             map[string][]fw.Tag
	choices              []fwHistTagChoice
	custom               string
	customColor          ui.Color
	err, info            string
	showRules, showInfo  bool
	palette              string
	rulePage, choicePage int
	saving               bool
}

func fwHistColorHex(c ui.Color) string {
	return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
}

func fwHistTagColor(hexText string) ui.Color {
	c, err := fw.NormalizeTagColor(hexText)
	if err != nil {
		return ui.Hex("#64748B")
	}
	return ui.Hex(c)
}

func fwHistSameTags(a, b []fw.Tag) bool {
	if len(a) != len(b) {
		return false
	}
	mb := make(map[string]fw.Tag, len(b))
	for _, t := range b {
		mb[strings.ToLower(t.Name)] = t
	}
	for _, ta := range a {
		tb, ok := mb[strings.ToLower(ta.Name)]
		if !ok || !strings.EqualFold(ta.Color, tb.Color) {
			return false
		}
	}
	return true
}

func (d *fwHistTagDraft) colorChanged(c fwHistTagChoice) bool {
	return !strings.EqualFold(d.colorHexOf(c), c.OrigColor)
}

func (d *fwHistTagDraft) colorHexOf(c fwHistTagChoice) string { return fwHistColorHex(c.Color) }

func (d *fwHistTagDraft) dirty() bool {
	if strings.TrimSpace(d.custom) != "" {
		return true
	}
	for _, c := range d.choices {
		if c.Action != 0 || d.colorChanged(c) {
			return true
		}
	}
	return false
}

func (d *fwHistTagDraft) buildSteps() ([]fw.Step, error) {
	customName := ""
	customTag := fw.Tag{}
	if raw := strings.TrimSpace(d.custom); raw != "" {
		name, err := fw.ValidateTagName(raw)
		if err != nil {
			return nil, err
		}
		customName = name
		customTag = fw.Tag{Name: name, Color: fwHistColorHex(d.customColor)}
		for _, c := range d.choices {
			if strings.EqualFold(c.Name, customName) {
				if c.Action < 0 {
					return nil, fmt.Errorf("自定义标签「%s」同时被设为移除，请先调整该标签状态", c.Name)
				}
				// 同名输入复用现有目录项，避免把自定义色的初始值写到全部关联。
				customTag = fw.Tag{Name: c.Name, Color: fwHistColorHex(c.Color)}
			}
		}
	}
	catalog := make(map[string]fw.Tag)
	for _, c := range d.choices {
		catalog[strings.ToLower(c.Name)] = fw.Tag{Name: c.Name, Color: fwHistColorHex(c.Color)}
	}
	var steps []fw.Step
	var colorUpdates []fw.Tag
	for _, c := range d.choices {
		if d.colorChanged(c) {
			colorUpdates = append(colorUpdates, fw.Tag{Name: c.Name, Color: fwHistColorHex(c.Color)})
		}
	}
	for _, r := range d.rules {
		orig := d.original[r.Key()]
		byName := make(map[string]fw.Tag, len(orig))
		var order []string
		for _, t := range orig {
			k := strings.ToLower(t.Name)
			if _, ok := byName[k]; !ok {
				order = append(order, k)
			}
			byName[k] = t
		}
		for _, c := range d.choices {
			k := strings.ToLower(c.Name)
			switch c.Action {
			case 1:
				nt := catalog[k]
				nt.Name = c.Name
				if old, ok := byName[k]; ok {
					nt.Name = old.Name // 已有同名（仅大小写不同）关联复用原名称。
					nt.Color = fwHistColorHex(c.Color)
				}
				if _, exists := byName[k]; !exists {
					order = append(order, k)
				}
				byName[k] = nt
			case -1:
				if _, exists := byName[k]; exists {
					delete(byName, k)
				}
			default:
				// 保持关系，但目录改色对已关联实例同步生效。
				if t, ok := byName[k]; ok {
					t.Color = fwHistColorHex(c.Color)
					byName[k] = t
				}
			}
		}
		if customName != "" {
			k := strings.ToLower(customName)
			if old, ok := byName[k]; ok {
				customTag.Name = old.Name
			}
			if _, ok := byName[k]; !ok {
				order = append(order, k)
			}
			byName[k] = customTag
		}
		final := make([]fw.Tag, 0, len(order))
		for _, k := range order {
			if t, ok := byName[k]; ok {
				final = append(final, t)
			}
		}
		if !fwHistSameTags(orig, final) {
			beforeRule, afterRule := r, r
			steps = append(steps, fw.Step{
				ID: fmt.Sprintf("tag-step-%d", len(steps)+1), Kind: fw.Labels,
				Reason: "仅修改本地标签，不改变 Windows 规则", Before: &beforeRule, After: &afterRule,
				ChangeTags: true, TagsBefore: append([]fw.Tag{}, orig...), TagsAfter: final,
			})
		}
	}
	if len(colorUpdates) > 0 {
		steps = append(steps, fw.Step{
			ID: fmt.Sprintf("tag-step-%d", len(steps)+1), Kind: fw.Labels,
			Reason: "更新本地标签颜色目录", ChangeTags: false, TagsAfter: colorUpdates,
		})
	}
	return steps, nil
}

func (d *fwHistTagDraft) rebuildBaseline(tags fw.TagIndex, catalog []fw.Tag) {
	d.tagVersion = tags.Version
	d.original = make(map[string][]fw.Tag, len(d.rules))
	for _, r := range d.rules {
		d.original[r.Key()] = append([]fw.Tag{}, tags.ByInstance[r.Key()]...)
	}
	// 仅在保存成功或无草稿时替换选择和颜色基线。
	d.choices = buildFWHistTagChoices(d.rules, catalog, tags.ByInstance)
	d.custom, d.palette = "", ""
}

func buildFWHistTagChoices(rules []fw.Rule, catalog []fw.Tag, byInstance map[string][]fw.Tag) []fwHistTagChoice {
	type entry struct {
		name, color string
	}
	entries := make(map[string]*entry)
	var order []string
	add := func(t fw.Tag) {
		name := strings.TrimSpace(t.Name)
		if name == "" {
			return
		}
		key := strings.ToLower(name)
		if e, ok := entries[key]; ok {
			if e.color == "" && t.Color != "" {
				e.color = t.Color
			}
			return
		}
		color := t.Color
		if color == "" {
			color = "#64748B"
		}
		entries[key] = &entry{name: name, color: color}
		order = append(order, key)
	}
	for _, t := range catalog {
		add(t)
	}
	for _, t := range fw.HistoryCommonTags() {
		add(t)
	}
	for _, r := range rules {
		for _, t := range byInstance[r.Key()] {
			add(t)
		}
	}
	out := make([]fwHistTagChoice, 0, len(order))
	for _, key := range order {
		e := entries[key]
		have := 0
		for _, r := range rules {
			for _, t := range byInstance[r.Key()] {
				if strings.EqualFold(t.Name, e.name) {
					have++
					break
				}
			}
		}
		base := "未选"
		if have == len(rules) && len(rules) > 0 {
			base = "全选"
		} else if have > 0 {
			base = "部分选中"
		}
		out = append(out, fwHistTagChoice{
			Name: e.name, Color: fwHistColorHexToUI(e.color), OrigColor: strings.ToUpper(e.color),
			Base: base, Have: have, Total: len(rules),
		})
	}
	return out
}

func fwHistColorHexToUI(hexText string) ui.Color { return fwHistTagColor(hexText) }

// 关联按当前规则实例核对，不让同名新规则继承打开窗口时的选择。
func (d *fwHistTagDraft) targetChanged(p fw.Policy) bool {
	instances := make(map[string]bool, len(p.Rules))
	for _, r := range p.Rules {
		instances[r.Key()] = true
	}
	for _, r := range d.rules {
		if !instances[r.Key()] {
			return true
		}
	}
	return false
}

func (a *App) fwOpenTags(rules []fw.Rule) {
	if a.store == nil || len(rules) == 0 {
		a.fwNotice("请先选择要标记的规则")
		return
	}
	frozen, err := fw.Clone(rules)
	if err != nil {
		a.fwDetails("无法打开标签编辑", err.Error())
		return
	}
	// 去重并按精确实例保留；不以显示名称合并同名规则。
	seen := make(map[string]bool, len(frozen))
	uniq := frozen[:0]
	for _, r := range frozen {
		if !seen[r.Key()] {
			seen[r.Key()] = true
			uniq = append(uniq, r)
		}
	}
	frozen = append([]fw.Rule(nil), uniq...)
	for _, r := range frozen {
		if r.Instance == "" {
			a.fwDetails("规则身份待核实", fmt.Sprintf("规则「%s」缺少实例标识，请重新读取规则后再试。", r.Name))
			return
		}
	}
	d := &fwHistTagDraft{
		dir: a.store.Dir, rules: frozen,
		customColor: fwHistColorHexToUI("#2563EB"),
	}
	d.rebuildBaseline(a.fw.tags, fwHistCloneTags(a.fw.tags.Tags))

	var dlg *fwDialog
	version := ""
	stale := false
	tagChanged := func() bool { return a.fw.tags.Version != d.tagVersion }
	save := func() {
		if d.saving || stale || tagChanged() || a.fw.writing || a.fwTop() != dlg {
			return
		}
		if a.store == nil || a.store.Dir != d.dir {
			d.err = "数据目录已切换，请重新打开标签编辑窗口。"
			return
		}
		steps, err := d.buildSteps()
		if err != nil {
			d.err = err.Error()
			a.invalidateWindows("main")
			return
		}
		if len(steps) == 0 {
			d.err = ""
			a.fwFeedback("标签和颜色没有变化")
			a.invalidateWindows("main")
			return
		}
		if err := a.fwBeginWrite(false); err != nil {
			d.err = err.Error()
			a.invalidateWindows("main")
			return
		}
		d.saving, d.err, d.info = true, "", "正在核对实例并保存本地标签…"
		a.invalidateWindows("main")
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		go func() {
			defer cancel()
			var outTags fw.TagIndex
			var snapErr, commitErr, historyUpdateErr error
			var pNow fw.Policy
			pNow, err = fw.ReadPolicy(ctx)
			if err == nil && d.targetChanged(pNow) {
				err = fmt.Errorf("所选规则已移除或身份发生变化，草稿已保留，请重新选择规则")
			}
			if err == nil {
				var freshTags fw.TagIndex
				freshTags, err = fw.ReadTags(d.dir, pNow)
				if err == nil && freshTags.Version != d.tagVersion {
					err = fmt.Errorf("本地标签已被其他操作修改，草稿已保留；请重新打开标签窗口核对")
				}
				if err == nil {
					// 以当前读数填充 TagsBefore，Steps 中的实例键不变。
					for i := range steps {
						ref := steps[i].Before
						if ref == nil {
							ref = steps[i].After
						}
						if ref != nil && steps[i].ChangeTags {
							steps[i].TagsBefore = append([]fw.Tag{}, freshTags.ByInstance[ref.Key()]...)
						}
					}
					ifNames := make(map[string]string, len(pNow.Adapters))
					for _, ad := range pNow.Adapters {
						ifNames[ad.GUID] = ad.Name
					}
					snapRules := make([]fw.Rule, len(d.rules))
					copy(snapRules, d.rules)
					snap := fw.Snapshot{
						Schema: fw.SnapshotSchema, ID: fw.NewSnapshotID("tags"), Device: pNow.Device,
						Name: fmt.Sprintf("本地标签调整（%d 个实例）", len(d.rules)), Kind: fw.Labels, At: time.Now(),
						PolicyVersion: pNow.Version, TagVersion: freshTags.Version, InterfaceNames: ifNames,
						Rules: snapRules, Tags: freshTags, Steps: steps, Complete: len(pNow.Missing) == 0,
						Status: "标签写入前快照",
					}
					snapErr = fw.SaveSnapshot(d.dir, snap)
					if snapErr == nil {
						outTags, commitErr = fw.CommitTags(d.dir, pNow, freshTags.Version, steps)
						results := make([]fw.Result, 0, len(steps))
						for _, st := range steps {
							prob := ""
							if commitErr != nil {
								prob = commitErr.Error()
							}
							results = append(results, fw.Result{
								StepID: st.ID, Status: map[bool]string{true: "本地标签已回读", false: "本地标签未保存"}[commitErr == nil],
								Problem: prob, Written: commitErr == nil, Verified: commitErr == nil,
								TagsVerified: commitErr == nil, At: time.Now(),
							})
						}
						snap.Results, snap.Finished = results, true
						snap.Status = "标签已保存并回读"
						if commitErr != nil {
							snap.Status = "标签保存失败，请重新读取核对"
						}
						historyUpdateErr = fw.SaveSnapshot(d.dir, snap)
					}
				}
			}
			a.postAffectingIf([]string{"main"}, func() bool {
				a.fwEndWrite()
				d.saving = false
				if a.fwTop() != dlg || a.store == nil || a.store.Dir != d.dir {
					return true
				}
				switch {
				case err != nil:
					d.err, d.info = err.Error(), ""
				case snapErr != nil:
					d.err, d.info = "标签未保存，写入前快照失败（原标签未改动）："+snapErr.Error(), ""
				case commitErr != nil:
					d.err, d.info = "标签保存失败："+commitErr.Error(), ""
					if historyUpdateErr != nil {
						d.err += "\n历史记录更新失败：" + historyUpdateErr.Error()
					}
				default:
					d.err, d.info = "", ""
					if historyUpdateErr != nil {
						d.err = "标签已保存，历史记录更新失败：" + historyUpdateErr.Error()
					} else {
						a.fwFeedback(fmt.Sprintf("已保存标签（选中 %d 条规则）", len(d.rules)))
					}
					catCopy := fwHistCloneTags(outTags.Tags)
					d.rebuildBaseline(outTags, catCopy)
					if a.store != nil && a.store.Dir == d.dir {
						a.fw.tags = outTags
						a.fw.tagErr = ""
					}
				}
				return true
			})
		}()
	}

	dlg = a.fwPush(fwDialog{
		Title: "编辑标签", Cancel: "取消", Width: 720, Drawer: true,
		Dirty:  d.dirty,
		Locked: func() bool { return d.saving },
		Body: func(c *ui.Context) {
			dlg.Error = d.err
			if version != a.fw.policy.Version {
				version = a.fw.policy.Version
				stale = d.targetChanged(a.fw.policy)
			}
			if stale {
				dlg.Error = "所选规则已移除或身份发生变化，草稿已保留，请重新选择规则。"
			} else if tagChanged() && !d.saving {
				dlg.Error = boolOnOff(d.dirty(), "标签已更新，草稿已保留。请核对后重新打开标签编辑。", "标签已更新，请重新读取。")
			}
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, fmt.Sprintf("已选 %d 条规则", len(d.rules))).FontSize(bodySize).FontWeight(weightHeading).FontFeatures("tnum")
				fwMoreButton(c, "规则清单", &d.showRules)
			})
			if d.showRules {
				lo, hi := fwHistDetailPage(c, len(d.rules), &d.rulePage, 20)
				for _, r := range d.rules[lo:hi] {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						nsTooltip(c, ui.Text(c, r.Name).Grow(1).MinWidth(0).FontSize(bodySize).Wrap(), r.Name+"\n"+r.ID.Name+"\n"+r.Instance)
						fwText(c, r.Origin, 100, false).Shrink(0)
						nsTooltip(c, fwData(c, shortFWHistInstance(r.Instance), 126, false).Shrink(0), r.Instance+"\n"+fwHistRuleScope(r))
					})
				}
			}
			ui.Text(c, "移除标签会保留规则，临时规则需手动删除").FontSize(bodySize).FontWeight(weightMedium).TextColor(colWarn).Wrap()
			a.fwHistTagChoices(c, d)
			fwMoreButton(c, "标签说明", &d.showInfo)
			if d.showInfo {
				fwPanel(c, func() {
					fwCaption(c, "标签只关联选中的规则实例，同名的新规则需重新添加。")
					fwCaption(c, "保持原有关系，或为所选规则统一添加、移除对应标签。英文名称忽略大小写。")
					fwCaption(c, "临时规则标签不设到期时间，退出或重启后仍会保留。")
					trafficKV(c, "保存目录", d.dir)
				})
			}
		},
		Actions: func(c *ui.Context) {
			width := fwButtonWidth("标签关联状态", "重新读取", "保存标签")
			if d.saving {
				nsTooltip(c, ui.Spinner(c).Size(14, 14), d.info)
			}
			button(c, "标签关联状态", width, func() {
				a.fwHistTagLinkStatuses(d.dir)
			}).Label("标签操作：标签关联状态").Shrink(0).Disabled(d.saving)
			button(c, "重新读取", width, func() {
				if d.saving || a.store == nil || d.dir != a.store.Dir {
					return
				}
				if d.dirty() {
					d.err = "已保留未保存的标签，请先保存或取消编辑。"
					return
				}
				tags, err := fw.ReadTags(d.dir, a.fw.policy)
				if err != nil {
					d.err = "重新读取标签失败：" + err.Error()
					return
				}
				d.rebuildBaseline(tags, fwHistCloneTags(tags.Tags))
				a.fw.tags, a.fw.tagErr = tags, ""
				d.err = ""
				a.fwFeedback("已重新读取标签")
			}).Label("标签操作：重新读取").Shrink(0).Disabled(d.saving)
			primaryButton(c, "保存标签", width, save).Label("标签操作：保存标签").Shrink(0).Disabled(d.saving || a.fw.writing || stale || tagChanged())
		},
	})
}

func (a *App) fwHistTagChoices(c *ui.Context, d *fwHistTagDraft) {
	const stateW, actionW, colorW = 122, 106, 62
	lo, hi := fwHistDetailPage(c, len(d.choices), &d.choicePage, 30)
	fwGridHead(c, func() {
		ui.Text(c, "标签").Grow(1).MinWidth(0).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel)
		fwHeading(c, "当前状态", stateW)
		fwHeading(c, "调整为", actionW)
		fwHeading(c, "颜色", colorW)
	})
	options := []string{"保持不变", "添加", "移除"}
	for i := lo; i < hi; i++ {
		choice := &d.choices[i]
		key := "tag-" + choice.Name
		changed := d.colorChanged(*choice)
		open := d.palette == key
		var detail func()
		if changed || open {
			detail = func() {
				if open {
					d.drawPalette(c, key, &choice.Color, choice.OrigColor)
				}
				if changed {
					impact := countFWHistTagImpact(a, choice.Name)
					ui.Text(c, fmt.Sprintf("改色将同步到全部同名标签，当前关联 %d 条规则。", impact)).FontSize(hintSize).FontFeatures("tnum").TextColor(colWarn).Wrap()
				}
			}
		}
		fwGridRow(c, key, choice.Action != 0 || changed, func() {
			nsTooltip(c, ui.Text(c, choice.Name).Grow(1).MinWidth(0).FontSize(bodySize).FontWeight(weightMedium).SingleLine().Ellipsis("…"), choice.Name)
			state := choice.Base
			if choice.Have > 0 && choice.Have < choice.Total {
				state = fmt.Sprintf("部分 %d/%d", choice.Have, choice.Total)
			}
			nsTooltip(c, fwText(c, state, stateW, true).Shrink(0).FontFeatures("tnum"), fmt.Sprintf("%s，%d / %d", choice.Base, choice.Have, choice.Total))
			val := options[0]
			if choice.Action > 0 {
				val = options[1]
			} else if choice.Action < 0 {
				val = options[2]
			}
			if ui.Select(c, &val, options).Width(actionW).MinWidth(0).Height(rowH - 2).PaddingX(8).Shrink(0).FontSize(bodySize).Label("调整标签 " + choice.Name).Disabled(d.saving).Changed() {
				choice.Action = map[string]int{options[0]: 0, options[1]: 1, options[2]: -1}[val]
				d.err = ""
			}
			d.drawSwatch(c, key, "标签颜色 "+choice.Name, choice.Color, colorW)
		}, detail)
	}
	custom := strings.TrimSpace(d.custom)
	var existing *fwHistTagChoice
	for i := range d.choices {
		if strings.EqualFold(d.choices[i].Name, custom) {
			existing = &d.choices[i]
			break
		}
	}
	ui.Row(c).PaddingX(fwGridInset).Gap(fwGridGap).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "自定义标签").FontSize(bodySize).FontWeight(weightMedium).Shrink(0)
		if textField(c, &d.custom, 0).Grow(1).MinWidth(0).Placeholder("选填，1–14 个字符").Disabled(d.saving).Label("自定义标签（选填）").Changed() {
			d.err = ""
		}
		fwData(c, fmt.Sprintf("%d / 14", utf8.RuneCountInString(custom)), 80, false).Shrink(0)
		if existing != nil {
			d.drawSwatch(c, "existing", "已有标签颜色 "+existing.Name, existing.Color, colorW)
		} else {
			d.drawSwatch(c, "custom", "自定义标签颜色", d.customColor, colorW)
		}
	})
	if existing != nil {
		fwCaption(c, "复用标签「"+existing.Name+"」及其颜色。")
		if d.palette == "existing" {
			d.drawPalette(c, "existing", &existing.Color, existing.OrigColor)
		}
	} else if d.palette == "custom" {
		d.drawPalette(c, "custom", &d.customColor, "#2563EB")
	}
}

func (d *fwHistTagDraft) drawSwatch(c *ui.Context, key, label string, color ui.Color, width float32) {
	ui.Box(c).Width(width).Shrink(0).Center().Children(func() {
		b := ui.ButtonBase(c).Size(34, 24).Center().Radius(ctrlRadius).Background(color).Border(1, colBorder).Label(label).Disabled(d.saving)
		if b.Hovered() || b.FocusVisible() || d.palette == key {
			b.Border(2, colAccent)
		}
		nsTooltip(c, b, "选择颜色："+fwHistColorHex(color)).OnClick(func() {
			if d.palette == key {
				d.palette = ""
			} else {
				d.palette = key
			}
		}).Children(func() {})
	})
}

func (d *fwHistTagDraft) drawPalette(c *ui.Context, key string, color *ui.Color, original string) {
	ui.Row(c.Key("palette-" + key)).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
		for _, hex := range []string{"#2563EB", "#7C3AED", "#DB2777", "#DC2626", "#EA580C", "#D97706", "#059669", "#0D9488", "#0284C7", "#64748B"} {
			ui.ButtonBase(c.Key(hex)).Size(22, 22).Background(ui.Hex(hex)).Border(1, colBorder).Radius(11).Label("选择颜色 " + hex).Disabled(d.saving).OnClick(func() { *color = ui.Hex(hex) }).Children(func() {})
		}
		ui.ColorWell(c, color).Label("自选颜色").Disabled(d.saving)
		fwData(c, fwHistColorHex(*color), 80, false)
		fwAction(c, "还原", 54, colLabel, func() { *color = fwHistTagColor(original) }).Disabled(d.saving)
	})
}

func fwHistCloneTags(in []fw.Tag) []fw.Tag {
	return append([]fw.Tag{}, in...)
}

func countFWHistTagImpact(a *App, name string) int {
	count := 0
	for _, r := range a.fw.policy.Rules {
		for _, t := range a.fw.tags.ByInstance[r.Key()] {
			if strings.EqualFold(t.Name, name) {
				count++
				break
			}
		}
	}
	return count
}

func (a *App) fwHistTagLinkStatuses(dir string) {
	if a.store == nil || a.store.Dir != dir {
		return
	}
	states, err := fw.TagLinkStatuses(dir, a.fw.policy)
	if err != nil {
		a.fwDetails("标签关联状态读取失败", err.Error())
		return
	}
	expanded := map[string]bool{}
	var dlg *fwDialog
	dlg = a.fwPush(fwDialog{
		Title: "标签关联状态", Cancel: "关闭", Drawer: true,
		Body: func(c *ui.Context) {
			active := 0
			for _, st := range states {
				if st.Status == "有效" {
					active++
				}
			}
			fwSectionTitle(c, fmt.Sprintf("有效 %d 条，已移除或待核实 %d 条", active, len(states)-active))
			fwCaption(c, "同名新规则不会自动继承标签。重新标注只影响选中的当前规则。")
			for _, st := range states {
				if st.Status == "有效" {
					continue
				}
				fwPanel(c, func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, st.Status).FontWeight(weightMedium).TextColor(colWarn).Shrink(0)
						ui.Text(c, fwChangeTagsText(st.Tags)).Grow(1).MinWidth(0).FontSize(bodySize).Wrap()
						fwAction(c, boolOnOff(expanded[st.Key], "收起", "详情"), 54, colLabel, func() { expanded[st.Key] = !expanded[st.Key] })
					})
					reason := strings.ReplaceAll(st.Reason, "Instance 代次", "规则实例")
					fwCaption(c, reason)
					for _, r := range st.Candidates {
						ui.Text(c, r.Name).FontSize(bodySize).FontWeight(weightMedium).Wrap()
					}
					if expanded[st.Key] {
						trafficKV(c, "原规则标识", st.ID.Name)
						trafficKV(c, "存储位置", st.ID.Store)
						trafficKV(c, "规则实例", st.Instance)
						trafficKV(c, "内部标识", st.Key)
					}
					if len(st.Candidates) > 0 {
						button(c, "核对并重新标注", fwButtonWidth("核对并重新标注"), func() {
							a.fwOpenTags(st.Candidates)
						}).Disabled(a.fw.writing)
					}
				})
			}
		},
		Actions: func(c *ui.Context) {
			button(c, "重新读取", fwButtonWidth("重新读取"), func() {
				if a.store == nil || a.store.Dir != dir {
					dlg.Error = "数据目录已切换，请重新打开标签窗口。"
					return
				}
				next, err := fw.TagLinkStatuses(dir, a.fw.policy)
				if err != nil {
					dlg.Error = err.Error()
					return
				}
				states, dlg.Error = next, ""
				a.fwFeedback("已重新读取标签关联状态")
			})
		},
	})
}

func shortFWHistInstance(s string) string {
	runes := []rune(s)
	if len(runes) <= 12 {
		return s
	}
	return string(runes[:8]) + "…" + string(runes[len(runes)-3:])
}
