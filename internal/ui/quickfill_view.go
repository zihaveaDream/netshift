package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/store"
)

// openQuickFill opens the quick-fill management window. The main window's
// quick-fill rows read the same preferences from a.work.Quick.
func (a *App) openQuickFill() {
	a.ensureQuickFill()
	a.openWindow("quickfill", tr("window.quickfill"), 720, 720, 620, 520, a.QuickFillView)
}

func quickFillCard(c *ui.Context, icon, title, help string, headerRight func(), fn func()) ui.Element {
	return nsSection(c, icon, title, help, headerRight, fn)
}

func quickFillDeleteAction(c *ui.Context, label string, onClick func()) ui.Element {
	b := ui.ButtonBase(c).Height(28).PaddingX(8).AlignItems(ui.Center).Justify(ui.Center).Radius(ctrlRadius)
	if b.Hovered() {
		b = b.Background(colSurfaceHover)
	}
	b.OnClick(onClick).Children(func() {
		ui.Text(c, label).FontSize(hintSize).FontWeight(weightRegular).TextColor(colDanger).SingleLine()
	})
	return b
}

func quickFillManageRow(c *ui.Context, name, value string, disabled bool, onUse, onEdit, onDelete func()) {
	ui.Row(c).Gap(rowGap).PaddingY(3).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			nsTooltip(c, ui.Text(c, name).FontSize(bodySize).TextColor(colText).SingleLine().Ellipsis("…").
				MinWidth(0), name)
			if value != "" {
				nsTooltip(c, ui.Text(c, value).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").
					MinWidth(0), value)
			}
		})
		nsAction(c, "", nsLabel("填入", "Fill"), onUse).Shrink(0).Disabled(disabled)
		if onEdit != nil {
			nsAction(c, "", nsLabel("编辑", "Edit"), onEdit).Shrink(0)
		}
		if onDelete != nil {
			quickFillDeleteAction(c, nsLabel("删除", "Delete"), onDelete).Shrink(0)
		}
	})
}

// QuickFillView is the management page for custom and recently used DNS /
// mask quick fills plus optional custom display names. Every save goes
// through the quick_fill namespace with failure protection: the lists and
// names change only after the file write succeeds.
func (a *App) QuickFillView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	a.ensureQuickFill()
	q := &a.work.Quick
	labelW := localeWidth(5*hintSize, 8*hintSize)
	actionW := localeWidth(7*bodySize, 9*bodySize)
	maskDisabled := a.Form.Mode != formAddressManual || a.busyNow()
	dnsDisabled := a.Form.DNSChoice() != model.ModeManual || a.busyNow()
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(colGap).Children(func() {
				if q.Err != "" {
					note(c, nsLabel("快填偏好读取/保存异常：", "Quick fill read/save error: ")+q.Err)
				}

				quickFillCard(c, "sliders", nsLabel("自定义掩码", "Custom subnet masks"),
					nsLabel("快填只修改草稿，不写入系统。自定义名称可留空，修改后自动保存；支持 0~32 前缀（/26、26）或连续点分掩码；显示名称最多 20 个字符且不可重名，重复或无效输入不会保存。",
						"Quick fills only edit the draft and never write to the system. Display names are optional and save automatically; names follow edited addresses and are cleaned up when entries are removed. Supports prefixes 0-32 (/26, 26) or contiguous dotted masks. Display names are at most 20 characters and must be unique; duplicate or invalid input is not saved."),
					func() {
						pill(c, fmt.Sprintf("%d/%d", len(q.Prefs.CustomMasks), store.QuickFillMaxCustom), colTextMuted, colSurfaceSubtle, colBorderSoft)
					}, func() {
						ui.Row(c).Wrap().Gap(rowGap).AlignItems(ui.Center).Children(func() {
							ui.Text(c, nsLabel("显示名称", "Display name")).Width(labelW).FontSize(hintSize).TextColor(colLabel).SingleLine().Shrink(0)
							textField(c, &q.MaskNameInput, 0).Label(nsLabel("掩码显示名称", "Mask display name")).Grow(1).MinWidth(120).
								Placeholder(nsLabel("例如：设备网段（可留空）", "e.g. Lab network (optional)"))
						})
						ui.Row(c).Wrap().Gap(rowGap).AlignItems(ui.Center).Children(func() {
							ui.Text(c, nsLabel("掩码", "Mask")).Width(labelW).FontSize(hintSize).TextColor(colLabel).SingleLine().Shrink(0)
							textField(c, &q.MaskInput, 0).Label(nsLabel("掩码值", "Subnet mask value")).Grow(1).MinWidth(160).
								Placeholder(nsLabel("如 /26 或 255.255.255.192", "e.g. /26 or 255.255.255.192"))
							label := nsLabel("添加掩码", "Add mask")
							if q.MaskEditing != "" {
								label = nsLabel("保存修改", "Save changes")
							}
							primaryButton(c, label, actionW, func() { a.quickFillAddMask() }).Disabled(a.busyNow()).Shrink(0)
							if q.MaskEditing != "" {
								button(c, nsLabel("取消编辑", "Cancel"), 0, a.quickFillCancelMaskEdit).Shrink(0)
							}
						})
						if q.MaskEditing != "" {
							hint(c, nsLabel("正在编辑自定义掩码：", "Editing custom mask: ")+quickFillMaskText(q.MaskEditing)+
								nsLabel("（可只改显示名称）", " (display name can be changed alone)"))
						}
						if q.MaskErr != "" {
							note(c, q.MaskErr)
						}
						if len(q.Prefs.CustomMasks) == 0 {
							hint(c, nsLabel("暂无自定义掩码。", "No custom masks yet."))
						} else {
							for _, mask := range q.Prefs.CustomMasks {
								m := mask
								quickFillManageRow(c, quickFillMaskDisplayName(q.Prefs, m), quickFillMaskText(m), maskDisabled, func() {
									if a.quickFillMaskFrom("quickfill", m) {
										a.showNetworkPage()
									}
								},
									func() { a.quickFillEditMask(m) },
									func() { a.quickFillDeleteMask(m) })
							}
						}
					})

				quickFillCard(c, "server", nsLabel("自定义 DNS", "Custom DNS"),
					fmt.Sprintf(nsLabel("每个条目 1~%d 个 IPv4 DNS，用逗号或空格分隔；组内和列表重复项会自动去重。显示名称最多 20 个字符且不可重名。",
						"Each entry holds 1-%d IPv4 DNS servers separated by commas or spaces; duplicates are removed. Display names are at most 20 characters and must be unique."), store.QuickFillMaxDNSServers),
					func() {
						pill(c, fmt.Sprintf("%d/%d", len(q.Prefs.CustomDNS), store.QuickFillMaxCustom), colTextMuted, colSurfaceSubtle, colBorderSoft)
					}, func() {
						ui.Row(c).Wrap().Gap(rowGap).AlignItems(ui.Center).Children(func() {
							ui.Text(c, nsLabel("显示名称", "Display name")).Width(labelW).FontSize(hintSize).TextColor(colLabel).SingleLine().Shrink(0)
							textField(c, &q.DNSNameInput, 0).Label(nsLabel("DNS 显示名称", "DNS display name")).Grow(1).MinWidth(120).
								Placeholder(nsLabel("例如：办公内网（可留空）", "e.g. Office DNS (optional)"))
						})
						ui.Row(c).Wrap().Gap(rowGap).AlignItems(ui.Center).Children(func() {
							ui.Text(c, nsLabel("DNS", "DNS")).Width(labelW).FontSize(hintSize).TextColor(colLabel).SingleLine().Shrink(0)
							textField(c, &q.DNSInput, 0).Label(nsLabel("DNS 地址", "DNS addresses")).Grow(1).MinWidth(160).
								Placeholder(nsLabel("如 1.1.1.1 或 223.5.5.5, 223.6.6.6", "e.g. 1.1.1.1 or 223.5.5.5, 223.6.6.6"))
							label := nsLabel("添加 DNS", "Add DNS")
							if q.DNSEditing != "" {
								label = nsLabel("保存修改", "Save changes")
							}
							primaryButton(c, label, actionW, func() { a.quickFillAddDNS() }).Disabled(a.busyNow()).Shrink(0)
							if q.DNSEditing != "" {
								button(c, nsLabel("取消编辑", "Cancel"), 0, a.quickFillCancelDNSEdit).Shrink(0)
							}
						})
						if q.DNSEditing != "" {
							hint(c, nsLabel("正在编辑自定义 DNS：", "Editing custom DNS: ")+quickFillDNSText(q.DNSEditing)+
								nsLabel("（可只改显示名称）", " (display name can be changed alone)"))
						}
						if q.DNSErr != "" {
							note(c, q.DNSErr)
						}
						if len(q.Prefs.CustomDNS) == 0 {
							hint(c, nsLabel("暂无自定义 DNS。", "No custom DNS yet."))
						} else {
							for _, entry := range q.Prefs.CustomDNS {
								e := entry
								quickFillManageRow(c, quickFillDNSDisplayName(q.Prefs, e), quickFillDNSText(e), dnsDisabled, func() {
									if a.quickFillDNSFrom("quickfill", e) {
										a.showNetworkPage()
									}
								},
									func() { a.quickFillEditDNS(e) },
									func() { a.quickFillDeleteDNS(e) })
							}
						}
					})

				quickFillCard(c, "history", nsLabel("最近使用", "Recently used"),
					fmt.Sprintf(nsLabel("只保留最近使用的 %d 条，重复使用会置顶；列表有界，读取或保存失败时保留原有状态。点击「填入」可回填主界面草稿（仍受手动地址/DNS 模式限制）；删除仅移除最近记录。",
						"Keeps only the newest %d entries; reuse moves an entry to the top. Reads or saves that fail keep the previous state. Use Fill to apply an entry to the main draft (manual address/DNS mode still applies); Delete only removes the recent record."), store.QuickFillMaxRecent),
					func() {
						pill(c, fmt.Sprintf("%d/%d", len(q.Prefs.RecentMasks)+len(q.Prefs.RecentDNS), store.QuickFillMaxRecent*2), colTextMuted, colSurfaceSubtle, colBorderSoft)
					}, func() {
						ui.Row(c).Wrap().Gap(rowGap).AlignItems(ui.Center).Children(func() {
							quickClearMask := nsAction(c, "", nsLabel("清空最近掩码", "Clear recent masks"), func() { a.quickFillClearRecentMasks() })
							if len(q.Prefs.RecentMasks) == 0 || a.busyNow() {
								quickClearMask = quickClearMask.Disabled(true)
							}
							quickClearDNS := nsAction(c, "", nsLabel("清空最近 DNS", "Clear recent DNS"), func() { a.quickFillClearRecentDNS() })
							if len(q.Prefs.RecentDNS) == 0 || a.busyNow() {
								quickClearDNS = quickClearDNS.Disabled(true)
							}
							nsTooltip(c, quickClearMask, nsLabel("清空最近使用的掩码", "Clear recently used masks"))
							nsTooltip(c, quickClearDNS, nsLabel("清空最近使用的 DNS", "Clear recently used DNS"))
						})
						if len(q.Prefs.RecentMasks) == 0 {
							hint(c, nsLabel("最近掩码：暂无", "Recent masks: none"))
						} else {
							for _, mask := range q.Prefs.RecentMasks {
								m := mask
								quickFillManageRow(c, quickFillMaskDisplayName(q.Prefs, m), quickFillMaskText(m), maskDisabled,
									func() {
										if a.quickFillMaskFrom("quickfill", m) {
											a.showNetworkPage()
										}
									},
									nil, func() { a.quickFillRemoveRecentMask(m) })
							}
						}
						if len(q.Prefs.RecentDNS) == 0 {
							hint(c, nsLabel("最近 DNS：暂无", "Recent DNS: none"))
						} else {
							for _, entry := range q.Prefs.RecentDNS {
								e := entry
								quickFillManageRow(c, quickFillDNSDisplayName(q.Prefs, e), quickFillDNSText(e), dnsDisabled,
									func() {
										if a.quickFillDNSFrom("quickfill", e) {
											a.showNetworkPage()
										}
									},
									nil, func() { a.quickFillRemoveRecentDNS(e) })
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

// quickFillCopyTextWithStatus copies the whole address/mask, gateway and DNS
// group and reports whether anything was copied. Kept beside the management
// page for the workspace copy area.
func (a *App) copyQuickFillGroup(c *ui.Context) bool {
	text := a.quickFillCopyText()
	if strings.TrimSpace(text) == "" {
		a.setActionStatus("main", tr("main.draft.copy_group"), "✗ 当前没有可整组复制的地址、掩码、网关或 DNS")
		return false
	}
	copyWithNotice(c, text, nsLabel("整组配置", "Configuration group"))
	a.setStatus("✓ 已整组复制地址/掩码、网关与 DNS，可用智能粘贴精确回填")
	return true
}
