package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
)

// filteredProfiles returns the profiles the presets list shows: the search
// matches the name, location, adapter, computer, every IP, mask, gateway and
// DNS server and the note/colour tag; the type filter narrows by address mode
// or duplicate configuration; favourite and pinned switches narrow further.
// The result is ordered by the stored sort mode.
func (a *App) filteredProfiles() []model.Profile {
	a.ensureProfilePrefs()
	q := strings.ToLower(strings.TrimSpace(a.Pre.Query))
	filter := strings.TrimSpace(a.Pre.TypeFilter)
	adapterFilter := strings.TrimSpace(a.Pre.RecSources.AdapterTypeFilter)
	var dups map[string][]string
	if filter == "重复配置" {
		dups = duplicateProfiles(a.profiles)
	}
	var adapterTypes map[string]string
	needAdapterFilter := adapterFilter != "" && adapterFilter != profileAdapterTypeAll
	if needAdapterFilter {
		adapterTypes = a.profileAdapterTypes()
	}
	// 搜索结果通常只占列表的一小部分，避免为每个按键预分配整份方案库。
	var out []model.Profile
	if q == "" && !needAdapterFilter && !a.Pre.OnlyFavorites && !a.Pre.OnlyPinned && (filter == "" || filter == "全部类型") {
		out = append(out, a.profiles...)
		sortProfilesForDisplay(out, a.Pre.Prefs)
		return out
	}
	for _, p := range a.profiles {
		if !a.profileMatchesSearch(p, q) {
			continue
		}
		if !a.profileMatchesType(p, filter, dups) {
			continue
		}
		if needAdapterFilter && !profileMatchesAdapterType(adapterTypes[p.Name], adapterFilter) {
			continue
		}
		pref := a.Pre.Prefs.Pref(p.Name)
		if a.Pre.OnlyFavorites && !pref.Favorite {
			continue
		}
		if a.Pre.OnlyPinned && !pref.Pinned {
			continue
		}
		out = append(out, p)
	}
	sortProfilesForDisplay(out, a.Pre.Prefs)
	return out
}

// loadIntoEditor puts a profile into the presets editor: a clone as the
// draft, every entry as a row, and the basic form showing the first ones.
// The draft keeps the profile's adapter, so saving an edit targets the
// adapter it was saved for, not the one the main window has selected.
func (a *App) loadIntoEditor(p model.Profile) {
	a.Pre.Name = p.Name
	a.Pre.EditingOld = p.Name
	a.Pre.Location = p.Location
	a.Pre.Draft = p.Clone()
	// A profile that carries no metric setting shows as 不改, the choice that
	// applies nothing, so the radios always have a selection.
	if !a.Pre.Draft.InterfaceMetric.Mode.IsKnown() {
		a.Pre.Draft.InterfaceMetric.Mode = model.ModeKeep
	}
	a.Pre.MetricValue = ""
	if a.Pre.Draft.InterfaceMetric.Mode == model.ModeManual {
		a.Pre.MetricValue = strconv.Itoa(a.Pre.Draft.InterfaceMetric.Value)
	}
	a.Pre.IPs, a.Pre.GWs, a.Pre.DNS = profileRows(p)
	a.Pre.Edit = Form{}
	a.Pre.Edit.LoadFrom(p)
	a.loadEditorPrefs(p.Name)
}

// presetTextWidth 按字号粗略估算文字宽度，用于分段按钮和底栏在中文、英文下自适应宽度。
func presetTextWidth(text string, fontSize float32) float32 {
	var w float32
	for _, r := range text {
		if r > 0x2e80 {
			w += fontSize
		} else {
			w += fontSize * 0.58
		}
	}
	return w
}

// presetSegmentWidth 估算 netEditorSegment 三个分段按钮所需的宽度。
func presetSegmentWidth(labels []string, fontSize float32) float32 {
	total := float32(8)
	for i, label := range labels {
		if i > 0 {
			total += 2
		}
		total += presetTextWidth(label, fontSize) + 8 + 4
	}
	return total
}

// presetFieldRow 对齐预设编辑器的标签列与控件列，与主窗表单保持同一基线和间距。
func presetFieldRow(c *ui.Context, label string, width, gap float32, fn func()) {
	ui.Row(c).MinHeight(rowH).Gap(gap).AlignItems(ui.Center).Children(func() {
		nsTooltip(c, ui.Text(c, label).Width(width).Shrink(0).FontSize(bodySize).FontWeight(weightMedium).
			TextColor(colLabel).SingleLine().Ellipsis("…"), label)
		fn()
	})
}

// presetModeHead 绘制与网络配置页一致的分组标题行：图标、标题、可选帮助和分段模式按钮；
// 宽度不足时把分段按钮换到下一行，避免英文或窄窗挤压文字。
func (a *App) presetModeHead(c *ui.Context, key, glyph, title, help string, labels []string, active int, rowWidth float32, onPick func(int)) {
	if active < 0 || active >= len(labels) {
		active = -1
	}
	titleRow := func(grow bool) {
		row := ui.Row(c).Gap(6).AlignItems(ui.Center)
		if grow {
			row = row.Grow(1).MinWidth(0)
		}
		row.Children(func() {
			nsIcon(c, glyph, 16, colAccent)
			t := nsTooltip(c, ui.Text(c, title).FontSize(bodySize).FontWeight(weightHeading).TextColor(colText).
				SingleLine().MinWidth(0).Shrink(1), title)
			if grow {
				t = t.Ellipsis("…")
			}
			if help != "" {
				nsHelp(c, title, help)
			}
		})
	}
	segW := max(presetSegmentWidth(labels, bodySize), (4*bodySize+20)*3+14)
	titleW := float32(16+6) + presetTextWidth(title, bodySize) + 6 + 20
	if rowWidth <= 0 {
		rowWidth = segW
	}
	if rowWidth >= titleW+8+segW {
		ui.Row(c.Key(key)).MinHeight(rowH).Gap(8).AlignItems(ui.Center).Children(func() {
			titleRow(true)
			netEditorSegment(c, title, labels, active, bodySize, rowH, false, segW, onPick)
		})
		return
	}
	ui.Column(c.Key(key)).Gap(6).Children(func() {
		titleRow(false)
		netEditorSegment(c, title, labels, active, bodySize, rowH, false, rowWidth, onPick)
	})
}

// presetAction 绘制预设页的紧凑图标按钮，沿用 nsAction 的外观并补上禁用态与语义色，
// 窄面板下允许收缩省略，保证工具栏不出界。
func presetAction(c *ui.Context, glyph, label string, disabled bool, click func()) ui.Element {
	return presetActionTone(c, glyph, label, disabled, 0, click)
}

func presetActionTone(c *ui.Context, glyph, label string, disabled bool, tone int, click func()) ui.Element {
	b := nsAction(c, glyph, label, click).Shrink(1)
	switch {
	case disabled:
		b = b.Disabled(true).TextColor(colTextMuted)
	case tone == 1:
		b = b.TextColor(colAccent)
	case tone == 2:
		b = b.TextColor(colDanger)
	}
	return b
}

// presetFooterButton 绘制底栏按钮：tone 0 为无边框次要按钮，1 为主按钮，2 为删除按钮；
// compact 时隐藏图标并收窄内边距，让窄窗口或大字号下底部操作仍然排得下。
func presetFooterButton(c *ui.Context, glyph, label string, tone int, disabled, compact bool, click func()) ui.Element {
	fg := colLabel
	pad := float32(8)
	if compact {
		pad = 5
	}
	bg := ui.Transparent
	switch tone {
	case 1:
		if disabled {
			fg = colLabel
		} else {
			fg, bg = colPrimaryText, colPrimary
		}
	case 2:
		if disabled {
			fg = colTextMuted
		} else {
			fg = colDanger
		}
	default:
		if disabled {
			fg = colTextMuted
		}
	}
	b := ui.ButtonBase(c).Height(buttonH).PaddingX(pad).Gap(5).AlignItems(ui.Center).Justify(ui.Center).
		Background(bg).Radius(ctrlRadius + 1).Shrink(1).MinWidth(0).Disabled(disabled)
	if disabled && tone == 1 {
		b = b.Background(colControlBorder)
	}
	if !disabled && b.Hovered() {
		switch tone {
		case 1:
			b = b.Background(colPrimaryHover)
		case 2:
			b = b.Background(colDangerBg)
		default:
			b = b.Background(colSurfaceHover)
			fg = colAccent
		}
	}
	if !disabled && b.Pressed() {
		switch tone {
		case 1:
			b = b.Background(colPrimaryPressed)
		case 2:
			b = b.Background(colDangerBg)
		default:
			b = b.Background(colSurfacePressed)
		}
	}
	if label != "" {
		b = b.Label(label)
	}
	b = b.OnClick(click)
	return b.Children(func() {
		if glyph != "" && !compact {
			nsIcon(c, glyph, 16, fg)
		}
		ui.Text(c, label).FontSize(bodySize).FontWeight(weightMedium).TextColor(fg).
			SingleLine().Ellipsis("…").MinWidth(0)
	})
}

// presetTileStyle 按方案的地址模式选择列表图标，颜色标签存在时叠加该标签色。
func presetTileStyle(p model.Profile, pref model.ProfilePreference) (string, ui.Color, ui.Color) {
	glyph, fg, bg := "server", colAccent, colAccentSoft
	switch p.EffectiveAddressMode() {
	case model.ModeAuto:
		glyph, fg, bg = "refresh", colInfo, colInfoBg
	case model.ModeKeep:
		glyph, fg, bg = "rotate", colWarn, colWarnBg
	}
	if tag := model.NormalizeProfileColorTag(pref.ColorTag); tag != model.ProfileColorNone {
		fg = profileColorUI(tag)
		bg = fg.Mix(colSurface, 0.84)
	}
	return glyph, fg, bg
}

// presetListRowHeight 按字号与附加说明行数估算列表行高，避免大字体或备注、重复提示被裁切。
func presetListRowHeight(p model.Profile, pref model.ProfilePreference, dups map[string][]string) float32 {
	h := bodySize + hintSize + 26
	if pref.Note != "" {
		h += hintSize + 2
	}
	if len(dups[p.Name]) > 0 {
		h += hintSize + 2
	}
	return h
}

// PresetsView 绘制独立预设窗口：保留旧测试入口，内部复用可内嵌的预设页。
func (a *App) PresetsView(c *ui.Context) {
	a.presetsPage(c, false)
}

// presetsPage 绘制预设页内容：embedded 为 true 时填满主窗口内容区，不再重复状态栏和独立窗口关闭按钮。
func (a *App) presetsPage(c *ui.Context, embedded bool) {
	useTheme(c)
	a.localeEnsureLoaded()
	a.ensureProfilePrefs()
	a.ensureRecommendations()
	if a.Pre.TypeFilter == "" {
		a.Pre.TypeFilter = "全部类型"
	}
	if a.Pre.RecSources.AdapterTypeFilter == "" {
		a.Pre.RecSources.AdapterTypeFilter = profileAdapterTypeAll
	}
	if a.Pre.SortLabel == "" {
		a.Pre.SortLabel = profileSortLabel(a.Pre.Prefs.SortMode)
	}
	list := a.filteredProfiles()
	width, height := c.Size()
	pageW := width
	if embedded {
		pageW = width - 2*networkSideInset(width)
	}
	m := workspaceMetricsFor(pageW)
	backLabel := nsLabel("返回网络配置", "Back to network")
	backGlyph := ""
	backClick := a.showNetworkPage
	if !embedded {
		backLabel = tr("common.close")
		backGlyph = "close"
		backClick = func() { a.closeWindow("presets") }
	}
	type presetFooterItem struct {
		glyph, label string
		tone         int
		disabled     bool
		click        func()
	}
	items := []presetFooterItem{
		{backGlyph, backLabel, 0, false, backClick},
		{"alert", tr("presets.delete"), 2, a.busyNow(), a.deleteCurrentProfile},
		{"arrow", tr("presets.load_main"), 0, a.busyNow(), a.loadEditorIntoMain},
		{"save", tr("presets.save"), 0, a.busyNow(), func() { a.saveEditor(false) }},
		{"plus", tr("presets.save_as"), 0, a.busyNow(), func() { a.saveEditor(true) }},
		{"check", tr("presets.apply"), 1, a.busyNow(), a.applyEditor},
	}
	footerGap := float32(4)
	estimateFooter := func(compact bool) float32 {
		total := float32(0)
		for i, it := range items {
			if i > 0 {
				total += footerGap
			}
			pad := float32(8)
			if compact {
				pad = 5
			}
			w := pad*2 + presetTextWidth(it.label, bodySize)
			if !compact && it.glyph != "" {
				w += 16 + 5
			}
			total += w
		}
		return total
	}
	availFooterW := pageW - 2*m.padX
	compactFooter := width < 900 || bodySize >= 15
	if estimateFooter(false)+8 > availFooterW {
		compactFooter = true
	}
	scrollFooter := estimateFooter(compactFooter)+4 > availFooterW
	renderItems := func(withSpacer bool) {
		fbtn := func(i int) {
			it := items[i]
			b := presetFooterButton(c, it.glyph, it.label, it.tone, it.disabled, compactFooter, it.click)
			if scrollFooter {
				b = b.Shrink(0)
			}
		}
		for i := 0; i < 2; i++ {
			fbtn(i)
		}
		if withSpacer {
			ui.Spacer(c).Grow(1)
		} else {
			ui.Box(c).Width(8)
		}
		for i := 2; i < len(items); i++ {
			fbtn(i)
		}
	}
	ui.Column(c).Key("presets-page").Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		if m.layout == layoutSingle {
			// 窄屏把列表和编辑器上下排列，外层滚动保证两块内容都能到达底部。
			listH := max(float32(280), min(float32(360), height*0.55))
			editorH := max(float32(420), min(float32(560), height*0.9))
			contentW := max(float32(240), pageW-2*m.padX)
			ui.Scroll(c).Key("presets-page-scroll").Grow(1).MinHeight(0).Children(func() {
				ui.Column(c).Padding(m.pad, m.padX).Gap(m.gap).Children(func() {
					ui.Column(c).Height(listH).Children(func() {
						a.presetsListPanel(c, list, contentW, true)
					})
					ui.Column(c).Height(editorH).Children(func() {
						a.presetsEditorPanel(c, contentW)
					})
				})
			})
		} else {
			leftW := pageW - 2*m.padX - m.gap - m.rightWidth
			ui.Row(c).Grow(1).MinHeight(0).Padding(m.pad, m.padX).Gap(m.gap).AlignItems(ui.Stretch).Children(func() {
				a.presetsListPanel(c, list, leftW, false)
				a.presetsEditorPanel(c, m.rightWidth)
			})
		}
		footerH := buttonH + 14
		if scrollFooter {
			ui.Row(c).Height(footerH).Shrink(0).PaddingX(m.padX).AlignItems(ui.Center).
				Background(colSurface).BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Children(func() {
				ui.ScrollHorizontal(c).Key("presets-footer-scroll").Height(buttonH + 2).Grow(1).Gap(4).AlignItems(ui.Center).Children(func() {
					renderItems(false)
				})
			})
		} else {
			ui.Row(c).Height(footerH).Shrink(0).PaddingX(m.padX).Gap(footerGap).AlignItems(ui.Center).
				Background(colSurface).BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Children(func() {
				renderItems(true)
			})
		}
		if !embedded {
			statusBar(c, a.statusText(), a.Version(), a.busyNow())
		}
	})
	if a.Pre.ConfirmDelete {
		a.presetDeleteDialog(c)
	}
	if a.Pre.ConflictOpen {
		a.presetConflictDialog(c)
	}
}

// presetDeleteDialog asks before removing the profile 删除当前方案 named,
// which is the selected profile's original name — not the name in the editor,
// which may be an unsaved rename of another profile.
func (a *App) presetDeleteDialog(c *ui.Context) {
	name := a.Pre.DeleteTarget
	message := fmt.Sprintf("确定删除方案「%s」吗？此操作不可恢复。", name)
	if typed := strings.TrimSpace(a.Pre.Name); a.Pre.EditingOld == name && typed != name {
		message += fmt.Sprintf("\n编辑器中的名称「%s」尚未保存，不受影响。", typed)
	}
	res := ui.AlertDialog(c, &a.Pre.ConfirmDelete, "确认删除方案", message, "取消", "确认删除")
	if res == 1 {
		a.confirmDeleteProfile(name)
	}
	if res != -1 {
		a.Pre.DeleteTarget = ""
	}
}

// presetConflictDialog settles a save whose name another saved profile has:
// overwrite that one, save under the next free number, or change nothing.
func (a *App) presetConflictDialog(c *ui.Context) {
	if a.Pre.Pending == nil {
		a.Pre.ConflictOpen = false
		return
	}
	res := ui.AlertDialog(c, &a.Pre.ConflictOpen, "方案名冲突", a.conflictMessage(a.Pre.Pending), "取消", "自动编号", "覆盖")
	if res != -1 {
		a.resolveSaveConflict(res)
	}
}

// reloadProfiles replaces the saved profiles with what ip.dat holds now and
// refreshes the tray. The editor is not thrown away: a draft that is not
// saved as it stands — a new one, or a selected profile changed since it was
// loaded — stays untouched and the status says so; an unchanged editor
// showing a profile the file still holds switches to the file's new copy;
// one whose profile the file no longer has keeps its content as a new draft.
// A file that does not load leaves the list as it was.
func (a *App) reloadProfiles() {
	title := nsLabel("重新加载方案", "Reload profiles")
	if a.isLoading() {
		a.setActionStatus("main", title, "⚠ 数据尚未加载完成，暂不能重新加载方案")
		return
	}
	loaded, err := a.store.Load()
	if err != nil {
		a.setActionStatus("main", title, "✗ "+err.Error())
		return
	}
	dirty := a.editorDirty()
	selected := a.Pre.EditingOld
	a.profiles = loaded
	a.RefreshTrayMenu()
	note := ""
	switch {
	case dirty:
		note = "，编辑器中未保存的草稿已保留"
	case selected != "":
		if p := a.profileNamed(selected); p != nil {
			a.loadIntoEditor(*p)
		} else {
			a.Pre.EditingOld = ""
			note = fmt.Sprintf("，方案「%s」已不在文件中，编辑器保留其内容，可另存为新方案", selected)
		}
	}
	a.setActionStatus("main", title, fmt.Sprintf("✓ 已重新加载 %d 个方案%s", len(loaded), note))
}

// presetsListPanel 绘制左侧方案列表：顶部搜索与筛选合并为紧凑的三行，管理动作收拢为平按钮组，
// 下方是带图标色块、选择条与自适应行高的方案卡片；分组、收藏、置顶、复制、批量改地点和上下移动全部保留。
func (a *App) presetsListPanel(c *ui.Context, list []model.Profile, width float32, fill bool) {
	a.ensureProfilePrefs()
	if a.Pre.TypeFilter == "" {
		a.Pre.TypeFilter = "全部类型"
	}
	if a.Pre.RecSources.AdapterTypeFilter == "" {
		a.Pre.RecSources.AdapterTypeFilter = profileAdapterTypeAll
	}
	if a.Pre.SortLabel == "" {
		a.Pre.SortLabel = profileSortLabel(a.Pre.Prefs.SortMode)
	}
	dups := duplicateProfiles(a.profiles)
	innerW := width - 2*panelPad - 2
	if !(innerW > 0) {
		innerW = 340
	}
	compactPanel := innerW < 320
	// 两排筛选控件共用列宽，避免筛选值变化时输入框或排序列移动。
	typeSelectW := min(float32(148), innerW*0.42)
	headerRight := func() {
		nsTooltip(c, nsAction(c, "refresh", "", a.reloadProfiles).Size(28, 28).Label(tr("presets.reload")), tr("presets.reload")).Disabled(a.busyNow())
		pill(c, fmt.Sprintf("%d", len(list)), colTextMuted, colSurfaceSubtle, colBorderSoft)
	}
	card := nsSection(c, "layers", tr("presets.list.title"),
		nsLabel("可搜索名称、地点、网卡、IP、掩码、网关、DNS 和备注。可按地址模式、重复配置或网卡类型筛选。收藏、置顶和批量修改的地点保存在本机。单击方案只载入编辑器，不修改系统。",
			"Search by name, location, adapter, IP, mask, gateway, DNS or notes. Filter by address mode, duplicates or adapter type. Favorites, pins and bulk location edits are stored locally. Selecting a profile loads a draft without changing the system."),
		headerRight, func() {
			ui.Row(c).Height(rowH).Gap(8).AlignItems(ui.Center).Children(func() {
				c.Key("presets-search")
				nsTooltip(c, searchField(c, &a.Pre.Query, nsLabel("搜索方案", "Search profiles")).Grow(1).MinWidth(0), tr("presets.search"))
				c.Key("presets-type-filter")
				ui.Select(c, &a.Pre.TypeFilter, profileTypeFilters).Width(typeSelectW).MinWidth(0).PaddingX(9).Height(rowH - 2).FontSize(hintSize).Shrink(0)
			})
			ui.Row(c).Height(rowH).Gap(8).AlignItems(ui.Center).Children(func() {
				c.Key("presets-adapter-filter")
				ui.Select(c, &a.Pre.RecSources.AdapterTypeFilter, profileAdapterTypeFilters).Grow(1).MinWidth(0).PaddingX(9).Height(rowH - 2).FontSize(hintSize)
				nsHelp(c, tr("presets.local_adapter_link"), nsLabel("按方案保存的网卡名或推荐绑定的网卡 GUID 关联本地网卡类型。", "Uses the saved adapter name or the adapter GUID in the recommendation binding to find the local adapter type."))
				c.Key("presets-sort")
				sel := ui.Select(c, &a.Pre.SortLabel, profileSortLabels).Width(typeSelectW).MinWidth(0).PaddingX(9).Height(rowH - 2).FontSize(hintSize).Shrink(0)
				if sel.Changed() {
					a.applySortLabel()
				}
			})
			ui.Row(c).MinHeight(24).Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Checkbox(c, &a.Pre.OnlyFavorites, tr("presets.only_favorites")).FontSize(hintSize)
				ui.Checkbox(c, &a.Pre.OnlyPinned, tr("presets.only_pinned")).FontSize(hintSize)
				ui.Checkbox(c, &a.Pre.GroupByLocation, tr("presets.group_by_location")).FontSize(hintSize)
			})
			if a.Pre.PrefsErr != "" {
				note(c, trf("presets.prefs_error", map[string]string{"error": a.Pre.PrefsErr}))
			}
			if a.Pre.BatchMode {
				if compactPanel {
					ui.Column(c).Gap(4).Children(func() {
						c.Key("presets-batch-location")
						textField(c, &a.Pre.BatchLocation, 0).Grow(1).Placeholder(tr("presets.batch_location"))
						ui.Row(c).MinHeight(26).Gap(4).AlignItems(ui.Center).Children(func() {
							quickChip(c, tr("presets.apply_selected"), a.busyNow(), a.applyBatchLocation)
							quickChip(c, tr("presets.cancel_batch"), false, a.toggleBatchMode)
						})
					})
				} else {
					ui.Row(c).Height(rowH).Gap(4).AlignItems(ui.Center).Children(func() {
						c.Key("presets-batch-location")
						textField(c, &a.Pre.BatchLocation, 0).Grow(1).MinWidth(0).Placeholder(tr("presets.batch_location"))
						quickChip(c, tr("presets.apply_selected"), a.busyNow(), a.applyBatchLocation)
						quickChip(c, tr("presets.cancel_batch"), false, a.toggleBatchMode)
					})
				}
				hint(c, trf("presets.batch_hint", map[string]string{"count": strconv.Itoa(a.batchCheckedCount())}))
			}
			var area ui.Element
			if len(list) == 0 {
				// 空状态占满筛选区和底部工具栏之间的可用空间。
				area = ui.Column(c).Center().Label(nsLabel("方案列表空状态", "Profile list empty state"))
			} else {
				area = ui.Scroll(c)
			}
			area.Grow(1).MinHeight(0).Children(func() {
				if len(list) == 0 {
					hasFilter := strings.TrimSpace(a.Pre.Query) != "" ||
						(a.Pre.TypeFilter != "" && a.Pre.TypeFilter != "全部类型") ||
						a.Pre.OnlyFavorites || a.Pre.OnlyPinned ||
						(a.Pre.RecSources.AdapterTypeFilter != "" && a.Pre.RecSources.AdapterTypeFilter != profileAdapterTypeAll)
					ui.Column(c).Label(nsLabel("方案列表空状态内容", "Profile list empty state content")).
						AlignItems(ui.Center).Gap(5).Children(func() {
						iconSize, emptyTitleSize := float32(30), bodySize+0.5
						if compactPanel {
							iconSize, emptyTitleSize = 26, bodySize
						}
						nsIcon(c, "layers", iconSize, colTextMuted.Mix(colSurface, .55))
						if hasFilter {
							msg := tr("presets.empty_filter")
							nsTooltip(c, ui.Text(c, msg).FontSize(hintSize).TextColor(colTextMuted).
								TextAlign(ui.Center).Wrap().Width(innerW), msg)
							return
						}
						title, desc := tr("main.presets.empty_title"), tr("presets.empty")
						nsTooltip(c, ui.Text(c, title).FontSize(emptyTitleSize).FontWeight(weightMedium).TextColor(colText).
							TextAlign(ui.Center).SingleLine(), title)
						nsTooltip(c, ui.Text(c, desc).FontSize(hintSize).TextColor(colTextMuted).
							TextAlign(ui.Center).Wrap().Width(innerW), desc)
					})
					return
				}
				renderRow := func(p model.Profile) {
					selected := a.Pre.EditingOld == p.Name || (a.Pre.EditingOld == "" && a.Pre.Name == p.Name)
					pref := a.Pre.Prefs.Pref(p.Name)
					rowHeight := presetListRowHeight(p, pref, dups)
					row := ui.Row(c.Key("preset-" + p.Name)).Height(rowHeight).PaddingX(8).Gap(8).
						AlignItems(ui.Center).Radius(ctrlRadius)
					switch {
					case selected:
						row = row.Background(colAccentSoft).Border(1, colAccent)
					case row.Hovered():
						row = row.Background(colSurfaceHover).Border(1, colBorder)
					default:
						row = row.Background(colSurface).Border(1, colBorderSoft)
					}
					row.OnClick(func() {
						if a.Pre.BatchMode {
							a.toggleBatchChecked(p.Name)
							return
						}
						a.Pre.Selected = a.profileIndex(p.Name)
						a.loadIntoEditor(p)
						a.setStatus("已选择方案 " + p.Name)
					}).Children(func() {
						if a.Pre.BatchMode {
							marked := a.Pre.Checked[p.Name]
							boxBg, boxBdr := colSurface, colBorder
							if marked {
								boxBg, boxBdr = colAccentSoft, colAccent
							}
							ui.Row(c).Width(18).Height(18).Shrink(0).Background(boxBg).Border(1, boxBdr).
								Radius(4).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
								if marked {
									nsIcon(c, "check", 13, colAccent)
								}
							})
						}
						tileGlyph, tileFg, tileBg := presetTileStyle(p, pref)
						ui.Row(c).Width(30).Height(30).Shrink(0).Background(tileBg).Radius(9).
							AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							nsIcon(c, tileGlyph, 16, tileFg)
						})
						// MinWidth(0) 让文字列可收缩，名称与附加说明单行省略并在提示中保留全文。
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
								nsTooltip(c, ui.Text(c, p.Name).FontSize(bodySize).FontWeight(weightHeading).TextColor(colText).
									SingleLine().Ellipsis("…").MinWidth(0).Grow(1), p.Name)
								if pref.Favorite {
									ui.Text(c, tr("presets.favorite_badge")).FontSize(hintSize).TextColor(colWarn).SingleLine()
								}
								if pref.Pinned {
									ui.Text(c, tr("presets.pinned_badge")).FontSize(hintSize).TextColor(colAccent).SingleLine()
								}
							})
							sub := profileSubtitle(p)
							nsTooltip(c, ui.Text(c, sub).FontSize(hintSize).TextColor(colTextMuted).
								SingleLine().Ellipsis("…").MinWidth(0), sub)
							if pref.Note != "" {
								noteText := trf("presets.note_prefix", map[string]string{"note": pref.Note})
								nsTooltip(c, ui.Text(c, noteText).FontSize(hintSize).TextColor(colTextMuted).
									SingleLine().Ellipsis("…").MinWidth(0), noteText)
							}
							if peers := dups[p.Name]; len(peers) > 0 {
								dupText := trf("presets.duplicate_prefix", map[string]string{"peers": strings.Join(peers, "、")})
								nsTooltip(c, ui.Text(c, dupText).FontSize(hintSize).TextColor(colWarn).
									SingleLine().Ellipsis("…").MinWidth(0), dupText)
							}
						})
						if p.Usage > 0 {
							ui.Text(c, fmt.Sprintf(nsLabel("%d 次", "%d uses"), p.Usage)).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
						}
					})
				}
				ui.Column(c).Gap(6).Children(func() {
					if a.Pre.GroupByLocation {
						for _, g := range groupProfilesByLocation(list) {
							g := g
							collapsed := a.Pre.Prefs.IsCollapsed(g.Key)
							arrow := "down"
							if collapsed {
								arrow = "right"
							}
							heading := groupHeading(g, collapsed)
							ui.Row(c.Key("preset-group-"+g.Key)).Height(28).PaddingX(8).Gap(6).AlignItems(ui.Center).
								Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).
								OnClick(func() { a.toggleLocationCollapsed(g.Key) }).Children(func() {
								nsIcon(c, arrow, 14, colTextMuted)
								nsTooltip(c, ui.Text(c, heading).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).
									SingleLine().Ellipsis("…").MinWidth(0).Grow(1), heading)
							})
							if collapsed {
								continue
							}
							for _, p := range g.Profiles {
								renderRow(p)
							}
						}
						return
					}
					for _, p := range list {
						renderRow(p)
					}
				})
			})
			if !a.Pre.BatchMode {
				a.presetListActions(c, innerW)
			}
		})
	if fill {
		card = card.Width(width).Grow(1).Shrink(0)
	} else if width > 0 {
		card = card.Width(width).Shrink(0)
	} else {
		card = card.Grow(1)
	}
}

// profileIndex returns the position of name in a.profiles, or -1.
func (a *App) profileIndex(name string) int {
	for i := range a.profiles {
		if a.profiles[i].Name == name {
			return i
		}
	}
	return -1
}

// 选中项操作固定在列表下沿，筛选和排序只影响上方列表。
func (a *App) presetListActions(c *ui.Context, innerW float32) {
	name := a.selectedSavedProfile()
	pref := a.profilePref(name)
	favorite, pin := tr("presets.favorite"), tr("presets.pin")
	if pref.Favorite {
		favorite = tr("presets.unfavorite")
	}
	if pref.Pinned {
		pin = tr("presets.unpin")
	}
	busy := a.busyNow()
	ui.Row(c).Height(36).Padding(7, 0, 0, 0).Gap(4).AlignItems(ui.Center).
		BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Children(func() {
		icon := func(glyph, label string, active bool, fn func()) {
			b := nsTooltip(c, nsAction(c, glyph, "", fn).Label(label), label).Size(28, 28).Shrink(0).Disabled(busy || name == "")
			if active {
				b.Background(colAccentSoft).TextColor(colAccentSoftText)
			} else if name == "" || busy {
				b.TextColor(colTextMuted)
			}
		}
		icon("star", favorite, pref.Favorite, a.toggleFavoriteSelected)
		icon("pinTop", pin, pref.Pinned, a.togglePinnedSelected)
		icon("copy", tr("presets.copy"), false, a.copySelectedProfile)
		ui.Box(c).Size(1, 14).Background(colBorder)
		icon("up", tr("presets.move_up"), false, func() { a.moveSelectedProfile(-1) })
		icon("down", tr("presets.move_down"), false, func() { a.moveSelectedProfile(1) })
		ui.Spacer(c).Grow(1)
		batch := tr("presets.batch_location_action")
		glyph := "pin"
		if innerW < 210+presetTextWidth(batch, bodySize-1) {
			glyph = ""
		}
		nsTooltip(c, presetAction(c, glyph, batch, busy, a.toggleBatchMode), batch)
	})
}

// profileColorUI maps a colour tag to the palette colour of its list bar.
func profileColorUI(tag string) ui.Color {
	switch model.NormalizeProfileColorTag(tag) {
	case model.ProfileColorRed:
		return colDanger
	case model.ProfileColorOrange, model.ProfileColorYellow:
		return colWarn
	case model.ProfileColorGreen:
		return colSuccess
	case model.ProfileColorBlue:
		return colInfo
	case model.ProfileColorPurple:
		return colAccent
	}
	return colBorder
}

// profileSubtitle is the second line of a profile row: the location, then
// the address or 自动获取, with a placeholder when a static profile has no
// address so the row keeps its height.
func profileSubtitle(p model.Profile) string {
	detail := p.PrimaryIP()
	if p.DHCP {
		detail = "自动获取 (DHCP)"
	} else if detail == "" {
		detail = "未配置 IP"
	}
	if p.Location != "" {
		detail = p.Location + "  " + detail
	}
	return detail
}

func (a *App) presetsEditorPanel(c *ui.Context, width float32) {
	// mygo 的覆盖式滚动条占 6 DIP，两侧各有 3 DIP 点击区。
	// 轨道延伸到卡片内边距，正文在轨道左侧另留 3 DIP。
	const gutter = 15
	innerW := width - panelPad - gutter - 2
	if !(innerW > 0) {
		innerW = 520
	}
	g := networkFormGrid(innerW)
	auto := a.Pre.Edit.Mode != formAddressManual
	dnsChoice := a.Pre.Edit.DNSChoice()
	dnsOff := dnsChoice != model.ModeManual
	addrActive := a.Pre.Edit.Mode
	if addrActive < formAddressAuto || addrActive > formAddressKeep {
		addrActive = -1
	}
	dnsActive := 0
	switch dnsChoice {
	case model.ModeManual:
		dnsActive = 1
	case model.ModeKeep:
		dnsActive = 2
	}
	// editMono and editText bind a field of the form; onInput runs
	// in the frame the user typed in it, so the row the form shows
	// follows the form as it changes (see pushAddress and the rest).
	editMono := func(key, label string, value *string, disabled bool, ph string, onInput func()) {
		presetFieldRow(c, label, g.label, g.gap, func() {
			c.Key(key)
			in := monoField(c, value, 0).Grow(1).MinWidth(0).Disabled(disabled).Placeholder(ph)
			if onInput != nil && in.Changed() {
				onInput()
			}
		})
	}
	editText := func(key, label string, value *string, ph string) {
		presetFieldRow(c, label, g.label, g.gap, func() {
			c.Key(key)
			textField(c, value, 0).Grow(1).MinWidth(0).Placeholder(ph)
		})
	}
	countBar := func() {
		counts := a.presetCounts()
		ui.Row(c).MinHeight(rowH).PaddingX(8).Gap(6).AlignItems(ui.Center).
			Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
			nsIcon(c, "layers", 14, colTextMuted)
			nsTooltip(c, ui.Text(c, counts).FontSize(hintSize).TextColor(colTextMuted).
				SingleLine().Ellipsis("…").MinWidth(0).Grow(1), counts)
		})
	}
	modes := netEditorModes()
	recommend, advanced := a.presetRecommendToggleLabel(), a.presetListsToggleLabel()
	iconsOnly := innerW < 210+presetTextWidth(recommend+advanced, bodySize-1)
	nsSection(c, "sliders", tr("presets.editor.title"),
		nsLabel("编辑内容会保留为草稿。保存或另存会更新方案库。应用时先预览差异，确认后才修改系统。",
			"Edits stay in a draft. Saving updates your profiles. Applying previews changes and asks for confirmation before updating the system."),
		func() {
			toggle := func(glyph, label string, active bool, fn func()) {
				text := label
				if iconsOnly {
					text = ""
				}
				b := nsTooltip(c, nsAction(c, glyph, text, fn).Label(label), label).Shrink(0)
				if active {
					b.Background(colAccentSoft).TextColor(colAccentSoftText)
				}
			}
			toggle("flash", recommend, a.Pre.RecOpen, a.togglePresetRecommendations)
			toggle("sliders", advanced, a.Pre.ListsOpen, a.togglePresetLists)
		}, func() {
			// 展开时让列表直接出现在标题下，避免小窗口里点开后看不到内容。
			c.Key(fmt.Sprintf("preset-editor-%t-%t", a.Pre.ListsOpen, a.Pre.RecOpen))
			ui.Scroll(c).Label(nsLabel("方案编辑滚动区", "Profile editor scroll area")).
				Grow(1).MinHeight(0).MarginEnd(-panelPad).Children(func() {
				ui.Column(c).PaddingEnd(gutter).Gap(rowGap).Children(func() {
					if a.Pre.ListsOpen {
						countBar()
						a.presetLists(c, innerW)
						ui.Divider(c)
					}
					if a.Pre.RecOpen {
						a.presetRecommendPanel(c)
					}
					presetFieldRow(c, tr("presets.name"), g.label, g.gap, func() {
						c.Key("presets-name")
						textField(c, &a.Pre.Name, 0).Grow(1).MinWidth(0).Placeholder(tr("presets.name_placeholder"))
					})
					presetFieldRow(c, tr("presets.location"), g.label, g.gap, func() {
						c.Key("presets-location")
						textField(c, &a.Pre.Location, 0).Grow(1).MinWidth(0).Placeholder(tr("presets.location_placeholder"))
						presetAction(c, "copy", tr("presets.inherit"), false, a.inheritFromLocation).Shrink(0)
					})
					ui.Divider(c)
					a.presetModeHead(c, "presets-mode-ip", "globe", nsLabel("IP 地址分配", "IP address assignment"),
						nsLabel("自动获取使用 DHCP。手动设置会写入 IP、掩码和网关。选择保持不变可单独修改 DNS。", "Use DHCP, enter the IP, mask and gateway manually, or keep the address unchanged to edit DNS only."),
						modes, addrActive, innerW, func(i int) { a.Pre.Edit.Mode = i })
					editMono("presets-ip", tr("main.ipv4.ip"), &a.Pre.Edit.IP, auto, "192.168.1.10", a.pushAddress)
					editMono("presets-mask", tr("main.ipv4.mask"), &a.Pre.Edit.Mask, auto, "255.255.255.0", a.pushAddress)
					editMono("presets-gateway", tr("main.ipv4.gateway"), &a.Pre.Edit.Gateway, auto, "192.168.1.1", a.pushGateway)
					// The DNS servers are chosen apart from the address, as on the main
					// window: a form that carries no choice shows automatic, which is
					// what the old records meant.
					ui.Divider(c)
					a.presetModeHead(c, "presets-mode-dns", "server", nsLabel("DNS 设置", "DNS settings"),
						nsLabel("手动设置会按首选、备用和高级列表的顺序写入 DNS。保持不变会沿用当前 DNS。", "Manual mode writes primary, secondary and additional DNS servers in order. Keep leaves the current servers unchanged."),
						modes, dnsActive, innerW, func(i int) {
							switch i {
							case 0:
								a.Pre.Edit.DNSMode = model.ModeAuto
							case 1:
								a.Pre.Edit.DNSMode = model.ModeManual
							case 2:
								a.Pre.Edit.DNSMode = model.ModeKeep
							}
						})
					editMono("presets-dns1", tr("main.ipv4.dns1"), &a.Pre.Edit.DNS1, dnsOff, "192.168.1.1", a.pushDNS)
					editMono("presets-dns2", tr("main.ipv4.dns2"), &a.Pre.Edit.DNS2, dnsOff, "8.8.8.8", a.pushDNS)
					if !a.Pre.ListsOpen {
						countBar()
					}
					ui.Divider(c)
					editText("presets-computer", tr("main.computer.name"), &a.Pre.Edit.Computer, nsLabel("可选，留空不修改", "Optional, leave blank to keep"))
					editText("presets-workgroup", tr("main.computer.workgroup"), &a.Pre.Edit.Workgroup, nsLabel("可选，留空不修改", "Optional, leave blank to keep"))
					editMono("presets-mac", tr("main.mac.label"), &a.Pre.Edit.MAC, false, nsLabel("可选，AA-BB-CC-DD-EE-FF", "Optional, AA-BB-CC-DD-EE-FF"), nil)
					ui.Divider(c)
					presetFieldRow(c, tr("presets.note"), g.label, g.gap, func() {
						c.Key("presets-note")
						textField(c, &a.Pre.Note, 0).Grow(1).MinWidth(0).Placeholder(tr("presets.note_placeholder"))
					})
					presetFieldRow(c, tr("presets.color"), g.label, g.gap, func() {
						c.Key("presets-color")
						ui.Select(c, &a.Pre.ColorLabel, profileColorLabels).Width(96).Height(rowH - 2).FontSize(bodySize)
						presetAction(c, "save", tr("presets.save_note"), false, a.saveNoteTagSelected)
					})
				})
			})
		}).Grow(1).MinWidth(0)
}

// saveCurrent opens the presets window with the main window's whole
// configuration — the form and every extra address, gateway and DNS server of
// the advanced tables — loaded as a new profile.
func (a *App) saveCurrent() {
	a.loadCurrentIntoEditor()
	a.openPresets()
	a.setStatus("确认方案名后点「另存为新方案」")
}

// loadCurrentIntoEditor puts the main window's whole configuration into the
// presets editor as a new profile, under the name profileName suggests. It
// is the loading half of saveCurrent, on its own so it runs without a window.
func (a *App) loadCurrentIntoEditor() {
	a.Pre.Name = a.profileName()
	a.Pre.EditingOld = ""
	a.Pre.Selected = -1
	a.Pre.Draft = a.buildFullProfile(a.Pre.Name, a.Pre.Location)
	if !a.Pre.Draft.InterfaceMetric.Mode.IsKnown() {
		a.Pre.Draft.InterfaceMetric.Mode = model.ModeKeep
	}
	a.Pre.MetricValue = ""
	if a.Pre.Draft.InterfaceMetric.Mode == model.ModeManual {
		a.Pre.MetricValue = strconv.Itoa(a.Pre.Draft.InterfaceMetric.Value)
	}
	a.Pre.IPs, a.Pre.GWs, a.Pre.DNS = profileRows(a.Pre.Draft)
	a.Pre.Edit = a.Form
	a.Pre.Edit.DNSMode = a.Form.DNSChoice()
}

// loadEditorIntoMain copies the editor's whole configuration into the main
// window: the basic form and the advanced tables, every address, gateway and
// DNS server of the draft. The editor keeps its own copy; the two no longer
// share anything.
func (a *App) loadEditorIntoMain() {
	title := nsLabel("载入方案", "Load profile")
	if a.isLoading() {
		a.setActionStatus("main", title, "⚠ 数据尚未加载完成，暂不能载入到主界面")
		return
	}
	p, err := a.profileFromEditor()
	if err != nil {
		a.setActionStatus("main", title, "✗ "+err.Error())
		return
	}
	a.Form.LoadFrom(p)
	a.loadAdvancedFromProfile(p)
	a.resetFormUndo()
	a.setActionStatus("main", title, "✓ 已载入到主界面，确认后点「预览变更」")
	a.showNetworkPage()
}

// saveEditor persists the editor as a profile: in place of the selected one
// (EditingOld) for 保存方案修改, as a new one for 另存为新方案. A name
// another saved profile already has is the user's call — overwrite it, save
// under the next free number, or cancel — so the save waits in a dialog
// instead of replacing it silently.
func (a *App) saveEditor(asNew bool) {
	title := nsLabel("保存方案", "Save profile")
	if asNew {
		title = nsLabel("另存为新方案", "Save as new profile")
	}
	if a.isLoading() {
		a.setActionStatus("main", title, "⚠ 数据尚未加载完成，暂不能保存方案")
		return
	}
	p, err := a.profileFromEditor()
	if err != nil {
		a.setActionStatus("main", title, "✗ "+err.Error())
		return
	}
	if err := p.Validate(); err != nil {
		a.setActionStatus("main", title, "✗ "+err.Error())
		return
	}
	oldName := ""
	if !asNew {
		oldName = a.Pre.EditingOld
	}
	if other := a.profileNamed(p.Name); other != nil && other.Name != oldName {
		a.Pre.Pending = &presetSave{profile: p, oldName: oldName, asNew: asNew}
		a.Pre.ConflictOpen = true
		return
	}
	saved := "✓ 已保存方案修改 " + p.Name
	if asNew {
		saved = "✓ 已另存为方案 " + p.Name
	}
	a.persistEditor(p, title, saved, func() error { return a.saveProfileModel(p, oldName, asNew) })
}

// inheritFromLocation fills the editor's mask/gateway/DNS from the most used
// profile of the same location, preserving an IP the user already typed, and
// writes them into the first rows as a save would.
func (a *App) inheritFromLocation() {
	title := nsLabel("从同地点继承", "Inherit from location")
	site := strings.TrimSpace(a.Pre.Location)
	if site == "" {
		a.setActionStatus("main", title, "✗ 请先填写项目地点")
		return
	}
	var pick *model.Profile
	for i := range a.profiles {
		p := &a.profiles[i]
		if p.Location != site || p.Name == a.Pre.Name {
			continue
		}
		if pick == nil || p.Usage > pick.Usage {
			pick = p
		}
	}
	if pick == nil {
		a.setActionStatus("main", title, "✗ 地点「"+site+"」还没有可继承的方案")
		return
	}
	if strings.TrimSpace(a.Pre.Edit.IP) == "" {
		a.Pre.Edit.IP = pick.PrimaryIP()
	}
	a.Pre.Edit.Mask = pick.PrimaryMask()
	a.Pre.Edit.Gateway = pick.PrimaryGateway()
	a.Pre.Edit.DNS1 = pick.PrimaryDNS()
	a.Pre.Edit.DNS2 = pick.SecondaryDNS()
	a.Pre.Edit.Mode = pickMode(pick)
	a.Pre.Edit.DNSMode = pick.EffectiveDNSMode()
	if a.Pre.Edit.Mode == formAddressManual {
		a.pushAddress()
		a.pushGateway()
	}
	a.pushDNS()
	a.setActionStatus("main", title, "✓ 已从方案「"+pick.Name+"」继承掩码/网关/DNS，可修改 IP")
}

func pickMode(p *model.Profile) int {
	if p.DHCP {
		return 0
	}
	return 1
}

// deleteCurrentProfile asks to delete the profile selected in the list, by
// its original name (EditingOld). A name typed into the editor is never a
// target: an unsaved draft, whatever it is called, cannot remove a saved
// profile, so with nothing selected the button refuses.
func (a *App) deleteCurrentProfile() {
	title := nsLabel("删除方案", "Delete profile")
	target := strings.TrimSpace(a.Pre.EditingOld)
	if target == "" {
		a.setActionStatus("main", title, "✗ 请先选择要删除的方案（只能删除列表中选中的已保存方案，不按编辑框中的名称）")
		return
	}
	if a.profileNamed(target) == nil {
		a.setActionStatus("main", title, "✗ 方案「"+target+"」已不在保存的方案中，请先重新加载方案")
		return
	}
	a.Pre.DeleteTarget = target
	a.Pre.ConfirmDelete = true
}

// applyEditor applies the editor's configuration, every entry of it, to the
// selected adapter.
func (a *App) applyEditor() {
	title := nsLabel("应用方案", "Apply profile")
	p, err := a.profileFromEditor()
	if err != nil {
		a.setActionStatus("main", title, "✗ "+err.Error())
		return
	}
	if err := p.Validate(); err != nil {
		a.setActionStatus("main", title, "✗ "+err.Error())
		return
	}
	a.applyProfile(p)
}
