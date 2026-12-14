package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/store"
)

// openQuickFill opens the quick-fill management window. The main window's
// quick-fill row reads the same preferences from a.work.Quick.
func (a *App) openQuickFill() {
	a.ensureQuickFill()
	a.openWindow("quickfill", "快填管理 - NetShift", 720, 720, 620, 520, a.QuickFillView)
}

// quickFillRow draws the main form's quick-fill chips: the original built-in
// mask and DNS chips stay first, followed by recently used values, custom
// entries and the management entry. Mask chips follow the explicit address
// mode; DNS chips follow the explicit DNS mode.
func (a *App) quickFillRow(c *ui.Context, auto, dnsOff bool) {
	a.ensureQuickFill()
	prefs := a.work.Quick.Prefs
	ui.Row(c).Wrap().Gap(5).AlignItems(ui.Center).Children(func() {
		ui.Text(c, tr("main.quick.label")).FontSize(hintSize).TextColor(colLabel).SingleLine()
		shownMask := map[string]bool{}
		for _, preset := range quickFillBuiltinMasks {
			p := preset
			shownMask[p.Mask] = true
			quickChip(c, p.Label, auto, func() { a.quickFillUsesMask(p.Mask) }).
				Tooltip("内置子网掩码 " + p.Mask)
		}
		shownDNS := map[string]bool{}
		for _, preset := range quickFillBuiltinDNS {
			p := preset
			shownDNS[p.Entry] = true
			quickChip(c, p.Label, dnsOff, func() { a.quickFillUsesDNS(p.Entry) }).
				Tooltip("内置 " + quickFillDNSTooltip(p.Entry))
		}
		for _, mask := range prefs.RecentMasks {
			if shownMask[mask] {
				continue
			}
			shownMask[mask] = true
			m := mask
			quickChip(c, quickFillMaskLabel(m), auto, func() { a.quickFillUsesMask(m) }).
				Tooltip("最近使用掩码 " + m)
		}
		for _, mask := range prefs.CustomMasks {
			if shownMask[mask] {
				continue
			}
			shownMask[mask] = true
			m := mask
			quickChip(c, quickFillMaskLabel(m), auto, func() { a.quickFillUsesMask(m) }).
				Tooltip("自定义掩码 " + m)
		}
		for _, entry := range prefs.RecentDNS {
			if shownDNS[entry] {
				continue
			}
			shownDNS[entry] = true
			e := entry
			quickChip(c, quickFillDNSLabel(e), dnsOff, func() { a.quickFillUsesDNS(e) }).
				Tooltip("最近使用 " + quickFillDNSTooltip(e))
		}
		for _, entry := range prefs.CustomDNS {
			if shownDNS[entry] {
				continue
			}
			shownDNS[entry] = true
			e := entry
			quickChip(c, quickFillDNSLabel(e), dnsOff, func() { a.quickFillUsesDNS(e) }).
				Tooltip("自定义 " + quickFillDNSTooltip(e))
		}
		quickChip(c, tr("main.quick.manage"), false, a.openQuickFill).
			Tooltip("编辑自定义及最近使用的 DNS / 掩码快填；所有快填只改表单草稿，不写入系统")
		if a.work.Quick.Err != "" {
			quickChip(c, "⚠ 快填偏好异常", false, a.openQuickFill).Tooltip(a.work.Quick.Err)
		}
	})
}

// QuickFillView is the management page for custom and recently used DNS /
// mask quick fills. Every save goes through the quick_fill namespace with
// failure protection: the lists change only after the file write succeeds.
func (a *App) QuickFillView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	a.ensureQuickFill()
	q := &a.work.Quick
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(colGap).Children(func() {
				if q.Err != "" {
					note(c, "快填偏好读取/保存异常："+q.Err)
				}
				hint(c, "快填只修改草稿。添加、修改或删除快填条目后，程序会立即保存列表。")
				panelHeader(c, "自定义掩码", 0, func() {
					pill(c, fmt.Sprintf("%d/%d", len(q.Prefs.CustomMasks), store.QuickFillMaxCustom), colTextMuted, colSurfaceSubtle, colBorderSoft)
				}, func() {
					ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
						textField(c, &q.MaskInput, 0).Grow(1).Placeholder("如 /26 或 255.255.255.192")
						label := "添加掩码"
						if q.MaskEditing != "" {
							label = "保存修改"
						}
						primaryButton(c, label, 104, func() { a.quickFillAddMask() }).Disabled(a.busyNow())
						if q.MaskEditing != "" {
							button(c, "取消编辑", 92, a.quickFillCancelMaskEdit)
						}
					})
					if q.MaskEditing != "" {
						hint(c, "正在编辑自定义掩码："+quickFillMaskText(q.MaskEditing))
					}
					if q.MaskErr != "" {
						note(c, q.MaskErr)
					}
					hint(c, "支持 0~32 前缀（/26、26）或连续点分掩码，重复或无效输入不会保存。")
					if len(q.Prefs.CustomMasks) == 0 {
						hint(c, "暂无自定义掩码。")
					} else {
						for _, mask := range q.Prefs.CustomMasks {
							m := mask
							quickFillManageRow(c, quickFillMaskText(m),
								func() { a.quickFillEditMask(m) },
								func() { a.quickFillDeleteMask(m) })
						}
					}
				})
				panelHeader(c, "自定义 DNS", 0, func() {
					pill(c, fmt.Sprintf("%d/%d", len(q.Prefs.CustomDNS), store.QuickFillMaxCustom), colTextMuted, colSurfaceSubtle, colBorderSoft)
				}, func() {
					ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
						textField(c, &q.DNSInput, 0).Grow(1).Placeholder("如 1.1.1.1 或 223.5.5.5, 223.6.6.6")
						label := "添加 DNS"
						if q.DNSEditing != "" {
							label = "保存修改"
						}
						primaryButton(c, label, 104, func() { a.quickFillAddDNS() }).Disabled(a.busyNow())
						if q.DNSEditing != "" {
							button(c, "取消编辑", 92, a.quickFillCancelDNSEdit)
						}
					})
					if q.DNSEditing != "" {
						hint(c, "正在编辑自定义 DNS："+quickFillDNSText(q.DNSEditing))
					}
					if q.DNSErr != "" {
						note(c, q.DNSErr)
					}
					hint(c, fmt.Sprintf("每个条目 1~%d 个 IPv4 DNS，用逗号或空格分隔；组内和列表重复项会自动去重。", store.QuickFillMaxDNSServers))
					if len(q.Prefs.CustomDNS) == 0 {
						hint(c, "暂无自定义 DNS。")
					} else {
						for _, entry := range q.Prefs.CustomDNS {
							e := entry
							quickFillManageRow(c, quickFillDNSText(e),
								func() { a.quickFillEditDNS(e) },
								func() { a.quickFillDeleteDNS(e) })
						}
					}
				})
				panelHeader(c, "最近使用", 0, func() {
					quickChip(c, "清空最近掩码", len(q.Prefs.RecentMasks) == 0 || a.busyNow(), func() { a.quickFillClearRecentMasks() })
					quickChip(c, "清空最近 DNS", len(q.Prefs.RecentDNS) == 0 || a.busyNow(), func() { a.quickFillClearRecentDNS() })
				}, func() {
					hint(c, fmt.Sprintf("只保留最近使用的 %d 条，重复使用会置顶；列表有界，读取或保存失败时保留原有状态。", store.QuickFillMaxRecent))
					ui.Row(c).Wrap().Gap(rowGap).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "最近掩码:").Width(labelWNarrow).FontSize(bodySize).TextColor(colLabel).SingleLine()
						if len(q.Prefs.RecentMasks) == 0 {
							hint(c, "暂无")
						} else {
							for _, mask := range q.Prefs.RecentMasks {
								m := mask
								quickChip(c, quickFillMaskLabel(m), false, func() { a.quickFillUsesMask(m) }).
									Tooltip("使用最近掩码 " + m + "（仅草稿；修改后请关闭本窗口到主界面查看）")
							}
						}
					})
					ui.Row(c).Wrap().Gap(rowGap).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "最近 DNS:").Width(labelWNarrow).FontSize(bodySize).TextColor(colLabel).SingleLine()
						if len(q.Prefs.RecentDNS) == 0 {
							hint(c, "暂无")
						} else {
							for _, entry := range q.Prefs.RecentDNS {
								e := entry
								quickChip(c, quickFillDNSLabel(e), false, func() { a.quickFillUsesDNS(e) }).
									Tooltip("使用最近 DNS " + quickFillDNSText(e))
							}
						}
					})
					if len(q.Prefs.RecentMasks) > 0 || len(q.Prefs.RecentDNS) > 0 {
						hint(c, "在最近使用中点击条目标签可直接填入主界面草稿（仍受显式地址/DNS 模式限制）；下方可逐条移除。")
						for _, mask := range q.Prefs.RecentMasks {
							m := mask
							quickFillManageRow(c, "最近掩码 "+quickFillMaskText(m), nil,
								func() { a.quickFillRemoveRecentMask(m) })
						}
						for _, entry := range q.Prefs.RecentDNS {
							e := entry
							quickFillManageRow(c, "最近 DNS "+quickFillDNSText(e), nil,
								func() { a.quickFillRemoveRecentDNS(e) })
						}
					}
				})
			})
		})
		footerBar(c, func() {
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("quickfill") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
}

func quickFillManageRow(c *ui.Context, text string, onEdit, onDelete func()) {
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		longNameText(c, text, "", bodySize, colText).Grow(1)
		if onEdit != nil {
			button(c, "编辑", 64, onEdit)
		}
		button(c, "删除", 64, onDelete)
	})
}

// quickFillCopyTextWithStatus copies the whole address/mask, gateway and DNS
// group and reports whether anything was copied. Kept beside the management
// page for the workspace copy area.
func (a *App) copyQuickFillGroup(c *ui.Context) bool {
	text := a.quickFillCopyText()
	if strings.TrimSpace(text) == "" {
		a.setStatus("✗ 当前没有可整组复制的地址、掩码、网关或 DNS")
		return false
	}
	c.WriteClipboard(text)
	a.setStatus("✓ 已整组复制地址/掩码、网关与 DNS，可用智能粘贴精确回填")
	return true
}
