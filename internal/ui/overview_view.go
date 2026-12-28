package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/netcfg"
)

// OverviewView draws the adapter overview: a compact egress summary with its
// determination details in help, every visible adapter as a compact card
// (primary values visible, low-frequency identity and description details in
// the card help), and matching saved presets. Cards keep select, double-click
// edit, copy and GUID favorites; the comparison panel compares two adapters
// field by field.
func (a *App) OverviewView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	a.overviewEnsureSettings()
	egress := a.overviewEgress()
	total := len(a.adapters)
	favCount := 0
	for _, ad := range a.adapters {
		if a.Overview.Settings.IsFavorite(ad.GUID) {
			favCount++
		}
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(colGap).Children(func() {
				a.overviewSummaryPanel(c, egress, total, favCount)
				if a.Overview.CompareOpen {
					a.overviewComparePanel(c, egress)
				}
				if total == 0 {
					nsSection(c, "network", tr("overview.list.title"), "", nil, func() {
						toolEmpty(c, "network", nsLabel("没有可显示的网卡", "No adapters to show"),
							nsLabel("在主窗口刷新网卡，或开启显示虚拟和 VPN 网卡", "Refresh in the main window or show virtual and VPN adapters"))
					})
					return
				}
				for _, ad := range a.adapters {
					a.overviewCard(c, ad, egress)
				}
			})
		})
		footerBar(c, func() {
			fbtn := func(label string, fn func()) ui.Element {
				return button(c, label, localeWidth(140, 182), fn).PaddingX(8).Shrink(0)
			}
			fbtn(tr("overview.refresh_egress"), func() { a.overviewRefreshFor("overview") }).Disabled(a.busyNow())
			fbtn(tr("overview.reload_prefs"), func() {
				a.overviewReloadSettings()
				if a.Overview.SettingsErr != "" {
					a.setActionStatus("overview", tr("overview.reload_prefs"), "✗ "+nsLabel("读取偏好失败：", "Failed to read preferences: ")+a.Overview.SettingsErr)
				} else {
					a.setActionStatus("overview", tr("overview.reload_prefs"), "✓ "+nsLabel("已重新读取收藏与命名组合", "Favorites and named combinations reloaded"))
				}
			})
			fbtn(tr("overview.wizard"), a.openRouteWizard)
			fbtn(tr("overview.pro_route"), a.openRoute)
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("overview") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
}

// overviewSummaryPanel renders the compact top section: one conclusion line
// for the default egress, key missing items or tie names, reading time and
// adapter counts; the determination basis and candidate routes live in help.
func (a *App) overviewSummaryPanel(c *ui.Context, egress EgressInfo, total, favCount int) {
	var right func()
	if a.Overview.CompareOpen {
		right = func() {
			nsAction(c, "split", nsLabel("收起对比", "Hide compare"), func() { a.Overview.CompareOpen = false })
		}
	} else {
		right = func() {
			nsAction(c, "split", nsLabel("两卡对比", "Compare"), func() {
				a.Overview.CompareOpen = true
				a.overviewComparePair()
			})
		}
	}
	sectionHelp := overviewEgressHelp(egress)
	nsSection(c, "network", nsLabel("系统默认出口", "Default egress"), sectionHelp, right, func() {
		fg, bg, border, label := overviewEgressBadge(egress)
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			pill(c, label, fg, bg, border)
			ui.Text(c, overviewEgressHeadline(egress)).Font(monoFont).FontSize(bodySize).FontWeight(weightMedium).TextColor(colText).Grow(1).MinWidth(0).Wrap()
		})
		meta := make([]string, 0, 5)
		if egress.Read && !egress.TableAt.IsZero() {
			meta = append(meta, nsLabel("路由表读取于 ", "Routes read at ")+egress.TableAt.Format("2006-01-02 15:04:05"))
		} else {
			meta = append(meta, nsLabel("尚未读取路由表", "Routing table not read"))
		}
		meta = append(meta, fmt.Sprintf(nsLabel("可见网卡 %d", "%d visible"), total))
		if favCount > 0 {
			meta = append(meta, fmt.Sprintf(nsLabel("已收藏 %d", "%d favorite"), favCount))
		}
		if a.HiddenVirtualCount > 0 && !a.ShowVirtualVPN {
			meta = append(meta, fmt.Sprintf(nsLabel("已隐藏 %d 张虚拟/VPN 网卡",
				"%d virtual/VPN adapters hidden"), a.HiddenVirtualCount))
		} else if a.ShowVirtualVPN {
			meta = append(meta, nsLabel("包含虚拟/VPN 网卡", "Virtual/VPN adapters shown"))
		}
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			for i, m := range meta {
				if i > 0 {
					ui.Box(c).Size(1, 11).Shrink(0).Background(colBorderSoft)
				}
				ui.Text(c, m).FontSize(hintSize).TextColor(colTextMuted)
			}
		})
		if egress.State == EgressError || a.Overview.TableErr != "" {
			msg := egress.Err
			if msg == "" {
				msg = a.Overview.TableErr
			}
			if msg != "" {
				note(c, nsLabel("读取路由表失败：", "Failed to read routing table: ")+msg)
			}
		}
		if a.Overview.SettingsErr != "" {
			note(c, nsLabel("偏好文件问题：", "Preferences file issue: ")+a.Overview.SettingsErr)
		}
	})
}

func overviewEgressBadge(egress EgressInfo) (fg, bg, border ui.Color, label string) {
	switch egress.State {
	case EgressOK:
		return colSuccess, colSuccessBg, colSuccessBorder, nsLabel("已确定", "Active")
	case EgressTie:
		return colWarn, colWarnBg, colWarnBorder, nsLabel("出口并列", "Tied")
	case EgressMissing:
		return colWarn, colWarnBg, colWarnBorder, nsLabel("信息缺失", "Incomplete")
	case EgressNone:
		return colWarn, colWarnBg, colWarnBorder, nsLabel("无默认路由", "No default route")
	case EgressError:
		return colDanger, colDangerBg, colDangerBorder, nsLabel("读取失败", "Read failed")
	default:
		return colInfo, colInfoBg, colInfoBorder, nsLabel("未读取路由表", "Routing table unread")
	}
}

// overviewEgressHeadline returns the single concise conclusion line under the
// state badge: the winning egress for a known result, winner names for a tie,
// or the key missing items for an incomplete reading.
func overviewEgressHeadline(egress EgressInfo) string {
	switch egress.State {
	case EgressOK:
		return fmt.Sprintf(nsLabel("%s    %s → %s    总跃点 %d", "%s    %s → %s    Metric %d"), egress.AdapterName, egress.InterfaceIP, egress.Gateway, egress.Effective)
	case EgressTie:
		names := make([]string, 0, len(egress.Candidates))
		for _, cand := range egress.Candidates {
			if cand.EffectiveKnown && cand.Effective == egress.Effective {
				names = append(names, overviewCandidateShortName(cand))
			}
		}
		if len(names) == 0 {
			names = egress.Tied
		}
		return fmt.Sprintf(nsLabel("总跃点 %d：", "Total metric %d: "), egress.Effective) +
			strings.Join(names, nsLabel("、", ", "))
	case EgressMissing:
		parts := make([]string, 0, len(egress.Candidates))
		for _, cand := range egress.Candidates {
			if !cand.EffectiveKnown {
				parts = append(parts, overviewCandidateShortName(cand)+nsLabel(" 缺少", " missing ")+
					strings.Join(cand.Missing, nsLabel("、", ", ")))
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, nsLabel("；", "; "))
		}
		return egress.Summary
	case EgressNone:
		return egress.Summary
	case EgressError:
		return nsLabel("无法判断系统实际默认出口", "Unable to determine the system default egress")
	case EgressUnknown:
		return nsLabel("点击「刷新路由表与出口」读取活动默认路由", "Use Refresh routes & egress to read active default routes")
	default:
		return egress.Summary
	}
}

// overviewCandidateShortName is the compact candidate name used on the
// summary line; full interface, gateway and metric details stay in help.
func overviewCandidateShortName(cand EgressCandidate) string {
	switch {
	case cand.AdapterOK && cand.AdapterName != "":
		return cand.AdapterName
	case cand.InterfaceIP != "":
		return cand.InterfaceIP + nsLabel(" 经 ", " via ") + cand.Gateway
	default:
		return nsLabel("经 ", "via ") + cand.Gateway
	}
}

// 每个候选出口只占一行，完整接口信息仍可在网卡详情和复制内容中查看。
func overviewEgressHelp(egress EgressInfo) string {
	lines := []string{
		nsLabel("比较所有网卡的默认路由 (0.0.0.0/0)，含隐藏网卡。", "Compares default routes (0.0.0.0/0) on all adapters, including hidden ones."),
		nsLabel("总跃点 = 路由跃点 + 接口跃点，越低越优先。", "The lowest sum of route and interface metrics wins."),
	}
	if len(egress.Candidates) > 0 {
		lines = append(lines, "")
		for i, cand := range egress.Candidates {
			if i == 4 {
				lines = append(lines, nsLabel("更多候选请查看路由表。", "See the routing table for other candidates."))
				break
			}
			if cand.EffectiveKnown {
				lines = append(lines, fmt.Sprintf("%s    %d + %d = %d", overviewCandidateShortName(cand), cand.RouteMetric, cand.InterfaceMetric, cand.Effective))
			} else {
				lines = append(lines, overviewCandidateShortName(cand)+nsLabel("，缺少", ", missing ")+
					strings.Join(cand.Missing, "、"))
			}
		}
	}

	return strings.Join(lines, "\n")
}

// overviewRoleBadge maps the full egress role to a compact card badge, or an
// empty label for adapters that are not part of the default route.
func overviewRoleBadge(role string) (label string, fg, bg, border ui.Color) {
	switch role {
	case "系统默认出口":
		return nsLabel("系统默认出口", "System default"), colSuccess, colSuccessBg, colSuccessBorder
	case "默认出口并列":
		return nsLabel("默认出口并列", "Default tied"), colWarn, colWarnBg, colWarnBorder
	case "默认出口无法判断（信息缺失）":
		return nsLabel("信息缺失", "Info missing"), colWarn, colWarnBg, colWarnBorder
	case "默认出口未判断（未读取路由表）":
		return nsLabel("未读取路由表", "Routes unread"), colInfo, colInfoBg, colInfoBorder
	case "默认出口未判断（读取失败）":
		return nsLabel("读取失败", "Read failed"), colDanger, colDangerBg, colDangerBorder
	case "无默认路由":
		return nsLabel("无默认路由", "No default route"), colWarn, colWarnBg, colWarnBorder
	default:
		return "", colTextMuted, colSurfaceSubtle, colBorderSoft
	}
}

func (a *App) overviewCard(c *ui.Context, ad netcfg.Adapter, egress EgressInfo) {
	key := overviewKey(ad)
	fields := adapterOverviewFields(ad, a.profiles, a.Overview.TableEntries, a.Overview.TableRead, egress)
	fav := a.Overview.Settings.IsFavorite(ad.GUID)
	role := egress.RoleOf(ad)
	selected := a.Overview.Selected == key
	card := nsCard(c).Key("ov-card-" + key).OnClick(func() { a.overviewSelect(ad) })
	if selected {
		card = card.Border(1, colAccent).Background(colSurface.Mix(colAccentSoft, 0.25))
	}
	card = card.PaddingX(16).PaddingY(panelPad).Gap(rowGap).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Height(26).Width(26).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
				Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(8).Children(func() {
				nsIcon(c, netAdapterGlyph(ad), 15, colAccent)
			})
			name := strings.TrimSpace(ad.Name)
			if name == "" {
				name = nsLabel("未命名网卡", "Unnamed adapter")
			}
			nsTooltip(c, ui.Text(c, name).FontSize(titleSize).FontWeight(weightHeading).TextColor(colText).
				SingleLine().Ellipsis("…").MinWidth(0).Shrink(1), name)
			nsTip(c, "info", name+nsLabel("详情", " details"), overviewCardHelp(fields))
			ui.Spacer(c).Grow(1)
			overviewStatusChip(c, ad)
			if rlabel, fg, bg, border := overviewRoleBadge(role); rlabel != "" {
				pill(c, rlabel, fg, bg, border)
			}
			favLabel := nsLabel("收藏", "Favorite")
			favGlyph := "star"
			favColor := colLabel
			if fav {
				favLabel = nsLabel("已收藏", "Favorited")
				favGlyph = "check"
				favColor = colAccent
			}
			nsTooltip(c, nsAction(c, favGlyph, favLabel, func() {
				a.overviewToggleFavorite(ad)
			}).Width(localeWidth(84, 106)).TextColor(favColor), nsLabel("按网卡 GUID 收藏，网卡改名后仍保留", "Favorited by adapter GUID, kept after renaming"))
			nsTooltip(c, nsAction(c, "copy", nsLabel("复制", "Copy"), func() {
				copyWithNotice(c, overviewCopyText(ad, a.profiles, a.Overview.TableEntries, a.Overview.TableRead, egress), ad.Name)
				a.setStatus("✓ " + nsLabel("已复制网卡 [", "Copied overview of [") + ad.Name + nsLabel("] 的概览信息", "]"))
			}).Width(localeWidth(84, 106)), nsLabel("复制完整概览信息，含 GUID 身份、全部地址与判定依据", "Copy the complete overview including GUID identity, all addresses and basis"))
		})
		ui.Box(c).Height(1).Background(colBorderSoft)
		// 网关只放地址。完整跃点分解留在网卡详情中；读数异常直接在卡片显示。
		gateway := fields[5]
		if !gateway.Missing {
			var addresses []string
			for _, gw := range ad.Gateways {
				if value := strings.TrimSpace(gw); value != "" {
					addresses = append(addresses, value)
				}
			}
			if len(addresses) > 0 {
				gateway.Value = strings.Join(addresses, nsLabel("、", ", "))
			}
		}
		overviewFieldGrid(c, []overviewCell{
			{label: nsLabel("IPv4 地址", "IPv4 addresses"), field: fields[3]},
			{label: nsLabel("网关", "Gateways"), field: gateway},
			{label: nsLabel("DNS", "DNS"), field: fields[4]},
			{label: nsLabel("接口跃点", "Interface metric"), field: fields[6]},
		})
		overviewFieldCell(c, nsLabel("匹配预设", "Matching presets"), fields[8], overviewCardInnerWidth(c), "")
	})
	// The card itself is clickable: one click selects, a double click edits.
	if card.DoubleClicked() {
		a.overviewEditAdapter(ad)
	}
	_ = card
}

// overviewCell is one visible primary field on an adapter card.
type overviewCell struct {
	label string
	field compareField
}

func overviewCardInnerWidth(c *ui.Context) float32 {
	sizeW, _ := c.Size()
	inner := sizeW - 2*windowPad - 32 - 2
	if inner < 200 {
		inner = 200
	}
	return inner
}

func overviewFieldGrid(c *ui.Context, cells []overviewCell) {
	inner := overviewCardInnerWidth(c)
	columns := 2
	if inner >= 4*19*bodySize+3*colGap {
		columns = 4
	}
	colW := (inner - float32(columns-1)*colGap) / float32(columns)
	ui.Grid(c).Columns(columns).Gap(colGap).Children(func() {
		for _, cell := range cells {
			overviewFieldCell(c, cell.label, cell.field, colW, monoFont)
		}
	})
}

// overviewFieldCell draws a small label above its value so long addresses and
// gateway metrics wrap inside a fixed column without pushing the grid apart.
func overviewFieldCell(c *ui.Context, label string, field compareField, width float32, font string) {
	labelText := label
	fg := colText
	if field.Missing {
		labelText += nsLabel("（信息缺失）", " (incomplete)")
		fg = colWarn
	}
	value := strings.TrimSpace(field.Value)
	if value == "" {
		value = "—"
	}
	ui.Column(c).Width(width).MinWidth(0).Gap(4).Children(func() {
		nsTooltip(c, ui.Text(c, labelText).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…"), labelText)
		for _, line := range strings.Split(value, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			text := ui.Text(c, line).FontSize(bodySize).TextColor(fg).MinWidth(0).Wrap()
			if font != "" {
				text.Font(font)
			}
		}
	})
}

// overviewStatusChip mirrors the main window's status icon and label, adding
// the link speed on the same chip when the link is up.
func overviewStatusChip(c *ui.Context, ad netcfg.Adapter) {
	glyph, text := "alert", tr("main.real.unselected")
	fg, bg, border := colTextMuted, colSurfaceSubtle, colBorderSoft
	switch ad.Status() {
	case "已连接":
		glyph, text = "check", tr("main.status.connected")
		fg, bg, border = colSuccess, colSuccessBg, colSuccessBorder
	case "无 IP":
		glyph, text = "alert", tr("main.status.noip")
		fg, bg, border = colWarn, colWarnBg, colWarnBorder
	default:
		glyph, text = "close", tr("main.status.offline")
		fg, bg, border = colDanger, colDangerBg, colDangerBorder
	}
	if ad.Up {
		if sp := ad.SpeedLabel(); sp != "" {
			text += "  " + sp
		}
	}
	ui.Row(c).Height(22).Shrink(0).PaddingX(8).Gap(4).AlignItems(ui.Center).Justify(ui.Center).
		Background(bg).Border(1, border).Radius(11).Children(func() {
		nsIcon(c, glyph, 12, fg)
		ui.Text(c, text).FontSize(hintSize).FontWeight(weightMedium).TextColor(fg).SingleLine()
	})
}

// overviewCardHelp collects the low-frequency card details in one hover help:
// identity, type/description, full status, gateway metrics and full egress
// role, plus the click/double-click usage.
func overviewCardHelp(fields []compareField) string {
	lines := []string{nsLabel("单击选中网卡，双击编辑。复制可获取完整信息。", "Single-click selects; double-click opens edit.")}
	for _, idx := range []int{0, 1, 2, 5, 7} {
		if idx >= len(fields) {
			continue
		}
		f := fields[idx]
		line := f.Label + nsLabel("：", ": ") + f.Value
		if f.Missing {
			line += nsLabel("（含缺失项）", " (missing)")
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// overviewAdapterChoice returns the select label of ad for the compare panel.
func overviewAdapterChoice(ad netcfg.Adapter) string {
	return fmt.Sprintf("%s  %s", ad.Label(), ad.TypeLabel())
}

func overviewChoiceFor(adapters []netcfg.Adapter, key string) string {
	for _, ad := range adapters {
		if overviewKey(ad) == key {
			return overviewAdapterChoice(ad)
		}
	}
	if len(adapters) > 0 {
		return overviewAdapterChoice(adapters[0])
	}
	return ""
}

func overviewKeyForChoice(adapters []netcfg.Adapter, choice string) string {
	for _, ad := range adapters {
		if overviewAdapterChoice(ad) == choice {
			return overviewKey(ad)
		}
	}
	return ""
}

func (a *App) overviewComparePanel(c *ui.Context, egress EgressInfo) {
	nsSection(c, "split", nsLabel("两卡对比", "Compare adapters"),
		nsLabel("逐字段比较两张网卡的当前读数，标出相同、不同与有缺失的项。",
			"Compares two adapters field by field, marking equal, different and missing values."),
		func() {
			pill(c, nsLabel("字段级对比", "Field comparison"), colTextMuted, colSurfaceSubtle, colBorderSoft)
		}, func() {
			if len(a.adapters) < 2 {
				hint(c, nsLabel("至少需要两张可见网卡才能进行两卡对比。", "At least two visible adapters are needed to compare."))
				return
			}
			choices := make([]string, 0, len(a.adapters))
			for _, ad := range a.adapters {
				choices = append(choices, overviewAdapterChoice(ad))
			}
			a.overviewComparePair()
			curA := overviewChoiceFor(a.adapters, a.Overview.CompareA)
			curB := overviewChoiceFor(a.adapters, a.Overview.CompareB)
			innerW := overviewCompareInnerWidth(c)
			columns := 2
			if innerW < 50*bodySize {
				columns = 1
			}
			ui.Grid(c).Columns(columns).Gap(colGap).Children(func() {
				pick := func(label string, value, key *string) {
					ui.Column(c).MinWidth(0).Gap(unit).Children(func() {
						ui.Text(c, label).FontSize(hintSize).TextColor(colLabel).FontWeight(weightMedium)
						sel := nsTooltip(c, ui.Select(c, value, choices).MinWidth(0).Height(rowH).FontSize(bodySize), *value)
						if sel.Changed() {
							if k := overviewKeyForChoice(a.adapters, *value); k != "" {
								*key = k
							}
						}
					})
				}
				pick(nsLabel("网卡 A：", "Adapter A:"), &curA, &a.Overview.CompareA)
				pick(nsLabel("网卡 B：", "Adapter B:"), &curB, &a.Overview.CompareB)
			})
			adA, adB, ok := a.overviewComparePair()
			if !ok {
				return
			}
			// Resolve the selections made in this frame too, so a changed select
			// compares the newly chosen cards immediately.
			if curA != "" {
				if k := overviewKeyForChoice(a.adapters, curA); k != "" && k != a.Overview.CompareA {
					a.Overview.CompareA = k
				}
			}
			if curB != "" {
				if k := overviewKeyForChoice(a.adapters, curB); k != "" && k != a.Overview.CompareB {
					a.Overview.CompareB = k
				}
			}
			adA, adB, _ = a.overviewComparePair()
			fieldsA := adapterOverviewFields(adA, a.profiles, a.Overview.TableEntries, a.Overview.TableRead, egress)
			fieldsB := adapterOverviewFields(adB, a.profiles, a.Overview.TableEntries, a.Overview.TableRead, egress)
			cmpLabelW, cmpResultW, cmpValW, cmpGap := overviewCompareColumns(innerW - 14)
			toolHead(c).Gap(cmpGap).Children(func() {
				toolHeading(c, nsLabel("对比项", "Field"), cmpLabelW)
				toolHeading(c, adA.Name, cmpValW)
				toolHeading(c, adB.Name, cmpValW)
				toolHeading(c, nsLabel("结果", "Result"), cmpResultW).TextAlign(ui.Center)
			})
			for i := range fieldsA {
				fa, fb := fieldsA[i], fieldsB[i]
				state := nsLabel("相同", "Same")
				fg, bg, border := colSuccess, colSuccessBg, colSuccessBorder
				switch {
				case fa.Missing || fb.Missing:
					state = nsLabel("有缺失", "Missing")
					fg, bg, border = colWarn, colWarnBg, colWarnBorder
				case fa.Value != fb.Value:
					state = nsLabel("不同", "Different")
					fg, bg, border = colInfo, colInfoBg, colInfoBorder
				}
				toolDataRow(c.Key(fmt.Sprintf("ov-cmp-%d", i))).PaddingY(5).Gap(cmpGap).Children(func() {
					nsTooltip(c, ui.Text(c, fa.Label).Width(cmpLabelW).FontSize(hintSize).TextColor(colLabel).SingleLine().Ellipsis("…"), fa.Label)
					for _, value := range []string{fa.Value, fb.Value} {
						ui.Text(c, value).Width(cmpValW).MinWidth(0).FontSize(bodySize).TextColor(colText).Wrap()
					}
					ui.Row(c).Width(cmpResultW).Center().Children(func() { pill(c, state, fg, bg, border) })
				})
			}
		})
}

func overviewCompareInnerWidth(c *ui.Context) float32 {
	sizeW, _ := c.Size()
	inner := sizeW - 2*windowPad - 2*panelPad - 4
	if inner < 300 {
		inner = 300
	}
	return inner
}

// overviewCompareColumns fits the comparison table into the available width
// so narrow windows keep all columns and long names ellipsize instead of
// running past the panel edge.
func overviewCompareColumns(innerW float32) (labelW, resultW, valW, gap float32) {
	labelW, resultW, gap = 9*hintSize, localeWidth(68, 94), 8
	if innerW < 560 {
		labelW, resultW = 84, 54
	}
	valW = (innerW - labelW - resultW - 3*gap) / 2
	if valW < 88 {
		valW = 88
	}
	return
}
