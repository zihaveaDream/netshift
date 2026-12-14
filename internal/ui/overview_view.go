package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/netcfg"
)

// OverviewView draws the adapter overview: every visible adapter with its
// identity, connection state, all addresses, DNS source and servers,
// gateways, interface and route metrics, the system's actual default egress
// (with missing or tied readings named), and matching saved presets. Cards
// support select, double-click edit, copy and GUID favorites; the comparison
// panel compares two adapters field by field.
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
			ui.Column(c).Padding(windowPad).Gap(rowGap).Children(func() {
				a.overviewSummaryPanel(c, egress, total, favCount)
				if a.Overview.CompareOpen {
					a.overviewComparePanel(c, egress)
				}
				if total == 0 {
					panel(c, tr("overview.list.title"), 0, func() {
						hint(c, "没有可显示的网卡。请刷新数据，或在主界面开启显示虚拟/VPN 网卡。")
					})
					return
				}
				for _, ad := range a.adapters {
					a.overviewCard(c, ad, egress)
				}
			})
		})
		footerBar(c, func() {
			button(c, tr("overview.refresh_egress"), 148, a.overviewRefreshTableAsync).Disabled(a.busyNow())
			button(c, tr("overview.reload_prefs"), 112, func() {
				a.overviewReloadSettings()
				if a.Overview.SettingsErr != "" {
					a.setStatus("✗ 读取偏好失败：" + a.Overview.SettingsErr)
				} else {
					a.setStatus("✓ 已重新读取收藏与命名组合")
				}
			})
			button(c, tr("overview.wizard"), 96, a.openRouteWizard)
			button(c, tr("overview.pro_route"), 112, a.openRoute)
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("overview") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
}

func (a *App) overviewSummaryPanel(c *ui.Context, egress EgressInfo, total, favCount int) {
	headerRight := func() {
		pill(c, fmt.Sprintf("可见网卡 %d", total), colTextMuted, colSurfaceSubtle, colBorderSoft)
		if favCount > 0 {
			pill(c, fmt.Sprintf("已收藏 %d", favCount), colInfo, colInfoBg, colInfoBorder)
		}
		if a.Overview.CompareOpen {
			quickChip(c, "收起对比", false, func() { a.Overview.CompareOpen = false })
		} else {
			quickChip(c, "两卡对比", false, func() {
				a.Overview.CompareOpen = true
				a.overviewComparePair()
			})
		}
	}
	panelHeader(c, "网卡总览与系统默认出口", 0, headerRight, func() {
		fg, bg, border := colTextMuted, colSurfaceSubtle, colBorderSoft
		label := "默认出口"
		switch egress.State {
		case EgressOK:
			fg, bg, border = colSuccess, colSuccessBg, colSuccessBorder
			label = "默认出口已确定"
		case EgressTie:
			fg, bg, border = colWarn, colWarnBg, colWarnBorder
			label = "默认出口并列"
		case EgressMissing:
			fg, bg, border = colWarn, colWarnBg, colWarnBorder
			label = "默认出口信息缺失"
		case EgressNone:
			fg, bg, border = colWarn, colWarnBg, colWarnBorder
			label = "无默认路由"
		case EgressError:
			fg, bg, border = colDanger, colDangerBg, colDangerBorder
			label = "读取失败"
		case EgressUnknown:
			fg, bg, border = colInfo, colInfoBg, colInfoBorder
			label = "未读取路由表"
		}
		ui.Row(c).Gap(rowGap).AlignItems(ui.Center).Children(func() {
			pill(c, label, fg, bg, border)
			ui.Text(c, egress.Summary).FontSize(bodySize).TextColor(colText).Grow(1)
		})
		if egress.Read && !egress.TableAt.IsZero() {
			hint(c, fmt.Sprintf("判定依据：路由表读取于 %s 的活动默认路由（0.0.0.0/0），总跃点 = 路由跃点 + 网卡接口跃点；缺失或并列时不会猜测。",
				egress.TableAt.Format("2006-01-02 15:04:05")))
		} else {
			hint(c, "尚未读取路由表；点击「刷新路由表与出口」后按活动默认路由的路由跃点与接口跃点综合判断。")
		}
		if egress.State == EgressTie || egress.State == EgressMissing || egress.State == EgressError || egress.State == EgressNone {
			if len(egress.Candidates) > 0 {
				ui.Column(c).Gap(2).Children(func() {
					for i, cand := range egress.Candidates {
						state := "有效"
						text := candidateSummary(cand)
						if !cand.EffectiveKnown {
							state = "缺失"
							text = candidateName(cand) + " · 缺少" + strings.Join(cand.Missing, "、")
						} else if egress.State == EgressTie && cand.Effective == egress.Effective {
							state = "并列"
						}
						ui.Row(c.Key(fmt.Sprintf("ov-egress-%d", i))).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, text).FontSize(hintSize).TextColor(colTextMuted).Grow(1)
							if state != "有效" {
								pill(c, state, colWarn, colWarnBg, colWarnBorder)
							}
						})
					}
				})
			}
		}
		if a.Overview.TableErr != "" {
			note(c, "读取路由表失败："+a.Overview.TableErr)
		}
		if a.Overview.SettingsErr != "" {
			note(c, "偏好文件问题："+a.Overview.SettingsErr)
		}
		if a.HiddenVirtualCount > 0 && !a.ShowVirtualVPN {
			hint(c, fmt.Sprintf("当前隐藏了 %d 个虚拟/VPN 网卡（默认出口仍按全部网卡的路由表判断）；需要在主界面确认后显示它们。", a.HiddenVirtualCount))
		} else if a.ShowVirtualVPN {
			hint(c, "已开启显示虚拟/VPN 网卡；总览列出全部可见网卡。")
		}
	})
}

func (a *App) overviewCard(c *ui.Context, ad netcfg.Adapter, egress EgressInfo) {
	key := overviewKey(ad)
	fields := adapterOverviewFields(ad, a.profiles, a.Overview.TableEntries, a.Overview.TableRead, egress)
	fav := a.Overview.Settings.IsFavorite(ad.GUID)
	role := egress.RoleOf(ad)
	card := ui.Column(c.Key("ov-card-" + key)).OnClick(func() { a.overviewSelect(ad) }).Children(func() {
		panelHeader(c, ad.Name, 0, func() {
			if role != "非默认出口" {
				switch {
				case role == "系统默认出口":
					pill(c, "系统默认出口", colSuccess, colSuccessBg, colSuccessBorder)
				case role == "默认出口并列":
					pill(c, "默认出口并列", colWarn, colWarnBg, colWarnBorder)
				default:
					pill(c, role, colWarn, colWarnBg, colWarnBorder)
				}
			}
			if fav {
				pill(c, "已收藏", colInfo, colInfoBg, colInfoBorder)
			}
			quickChip(c, map[bool]string{true: "已收藏", false: "收藏"}[fav], strings.TrimSpace(ad.GUID) == "", func() {
				a.overviewToggleFavorite(ad)
			}).Tooltip("按网卡 GUID 收藏，网卡改名后仍保留")
			quickChip(c, "复制", false, func() {
				c.WriteClipboard(overviewCopyText(ad, a.profiles, a.Overview.TableEntries, a.Overview.TableRead, egress))
				a.setStatus("✓ 已复制网卡 [" + ad.Name + "] 的概览信息")
			})
		}, func() {
			for _, f := range fields {
				f := f
				ui.Row(c).PaddingY(2).Gap(8).AlignItems(ui.Start).Children(func() {
					ui.Text(c, f.Label+":").Width(132).FontSize(hintSize).TextColor(colLabel).SingleLine()
					ui.Text(c, f.Value).FontSize(bodySize).TextColor(colText).Grow(1)
					if f.Missing {
						pill(c, "缺失", colWarn, colWarnBg, colWarnBorder)
					}
				})
			}
			hint(c, "单击选中，双击打开编辑；默认出口角色由上方路由表读取结果综合判断。")
		})
	})
	// The card itself is clickable: one click selects, a double click edits.
	if card.DoubleClicked() {
		a.overviewEditAdapter(ad)
	}
	_ = card
}

// overviewAdapterChoice returns the select label of ad for the compare panel.
func overviewAdapterChoice(ad netcfg.Adapter) string {
	return fmt.Sprintf("%s · %s", ad.Label(), ad.TypeLabel())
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
	panelHeader(c, "两卡对比", 0, func() {
		pill(c, "字段级对比", colTextMuted, colSurfaceSubtle, colBorderSoft)
	}, func() {
		if len(a.adapters) < 2 {
			hint(c, "至少需要两张可见网卡才能进行两卡对比。")
			return
		}
		choices := make([]string, 0, len(a.adapters))
		for _, ad := range a.adapters {
			choices = append(choices, overviewAdapterChoice(ad))
		}
		a.overviewComparePair()
		curA := overviewChoiceFor(a.adapters, a.Overview.CompareA)
		curB := overviewChoiceFor(a.adapters, a.Overview.CompareB)
		formRow(c, "网卡 A:", func() {
			sel := ui.Select(c, &curA, choices).Width(320).Height(rowH - 2).FontSize(bodySize)
			if sel.Changed() {
				if k := overviewKeyForChoice(a.adapters, curA); k != "" {
					a.Overview.CompareA = k
				}
			}
		})
		formRow(c, "网卡 B:", func() {
			sel := ui.Select(c, &curB, choices).Width(320).Height(rowH - 2).FontSize(bodySize)
			if sel.Changed() {
				if k := overviewKeyForChoice(a.adapters, curB); k != "" {
					a.Overview.CompareB = k
				}
			}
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
		ui.Row(c).Height(26).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "对比项").Width(110).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
			ui.Text(c, adA.Name).Width(290).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
			ui.Text(c, adB.Name).Width(290).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
			ui.Text(c, "结果").Width(80).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
		})
		for i := range fieldsA {
			fa, fb := fieldsA[i], fieldsB[i]
			state := "相同"
			fg, bg, border := colSuccess, colSuccessBg, colSuccessBorder
			switch {
			case fa.Missing || fb.Missing:
				state = "有缺失"
				fg, bg, border = colWarn, colWarnBg, colWarnBorder
			case fa.Value != fb.Value:
				state = "不同"
				fg, bg, border = colInfo, colInfoBg, colInfoBorder
			}
			ui.Row(c.Key(fmt.Sprintf("ov-cmp-%d", i))).PaddingY(3).Gap(8).AlignItems(ui.Start).Children(func() {
				ui.Text(c, fa.Label).Width(110).FontSize(hintSize).TextColor(colLabel).SingleLine()
				ui.Text(c, fa.Value).Width(290).FontSize(hintSize).TextColor(colText)
				ui.Text(c, fb.Value).Width(290).FontSize(hintSize).TextColor(colText)
				pill(c, state, fg, bg, border)
			})
		}
	})
}
