package ui

import (
	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
)

// AppearanceView draws the appearance settings page. Controls edit the draft
// and the preview panel redraws immediately with the selected tokens; only
// 「应用并保存」 writes settings.json and updates the other windows.
func (a *App) AppearanceView(c *ui.Context) {
	useTheme(c)
	a.appearanceEnsureLoaded()
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(colGap).Children(func() {
				panel(c, "主题与配色", 0, func() {
					theme := a.Appearance.Draft.EffectiveTheme()
					ui.RadioGroup(c, func() {
						if ui.Radio(c, &theme, model.AppearanceThemeLight, "浅色（默认）").FontSize(bodySize).Changed() {
							a.Appearance.Draft.Theme = ""
						}
						if ui.Radio(c, &theme, model.AppearanceThemeDark, "深色").FontSize(bodySize).Changed() {
							a.Appearance.Draft.Theme = model.AppearanceThemeDark
						}
						if ui.Radio(c, &theme, model.AppearanceThemeSystem, "跟随系统").FontSize(bodySize).Changed() {
							a.Appearance.Draft.Theme = model.AppearanceThemeSystem
						}
						if ui.Radio(c, &theme, model.AppearanceThemeHighContrast, "高对比度").FontSize(bodySize).Changed() {
							a.Appearance.Draft.Theme = model.AppearanceThemeHighContrast
						}
					}).Row().Gap(colGap)
					hint(c, "跟随系统会随系统的浅色/深色与高对比度设置切换；高对比度使用黑白高反差配色。")
				})
				panel(c, "布局与字体", 0, func() {
					density := a.Appearance.Draft.EffectiveDensity()
					ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "布局密度:").Width(labelWNarrow).FontSize(bodySize).TextColor(colLabel).SingleLine()
						ui.RadioGroup(c, func() {
							if ui.Radio(c, &density, model.AppearanceDensityStandard, "标准").FontSize(bodySize).Changed() {
								a.Appearance.Draft.Density = ""
							}
							if ui.Radio(c, &density, model.AppearanceDensityCompact, "紧凑").FontSize(bodySize).Changed() {
								a.Appearance.Draft.Density = model.AppearanceDensityCompact
							}
						}).Row().Gap(colGap)
					})
					scale := a.Appearance.Draft.EffectiveFontScale()
					ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "字体大小:").Width(labelWNarrow).FontSize(bodySize).TextColor(colLabel).SingleLine()
						ui.RadioGroup(c, func() {
							if ui.Radio(c, &scale, model.AppearanceFontScaleStandard, "标准").FontSize(bodySize).Changed() {
								a.Appearance.Draft.FontScale = ""
							}
							if ui.Radio(c, &scale, model.AppearanceFontScaleLarge, "大字体").FontSize(bodySize).Changed() {
								a.Appearance.Draft.FontScale = model.AppearanceFontScaleLarge
							}
						}).Row().Gap(colGap)
					})
					font := a.Appearance.Draft.EffectiveFont()
					ui.RadioGroup(c, func() {
						ui.Text(c, "界面字体:").Width(labelWNarrow).FontSize(bodySize).TextColor(colLabel).SingleLine()
						if ui.Radio(c, &font, model.AppearanceFontSerif, "思源宋体（现有）").FontSize(bodySize).Changed() {
							a.Appearance.Draft.Font = ""
						}
						if ui.Radio(c, &font, model.AppearanceFontYaHei, "微软雅黑 UI").FontSize(bodySize).Changed() {
							a.Appearance.Draft.Font = model.AppearanceFontYaHei
						}
						if ui.Radio(c, &font, model.AppearanceFontSystem, "系统 UI").FontSize(bodySize).Changed() {
							a.Appearance.Draft.Font = model.AppearanceFontSystem
						}
						if ui.Radio(c, &font, model.AppearanceFontMono, "数字等宽").FontSize(bodySize).Changed() {
							a.Appearance.Draft.Font = model.AppearanceFontMono
						}
					}).Row().Gap(colGap)
					hint(c, "颜色、字重和尺寸集中维护；代码区保持与浅色/深色背景的区分。")
				})
				a.appearancePreviewPanel(c)
				a.launchSettingsPanel(c)
				a.dataDirectoryPanel(c)
				if msg := a.appearanceSettingsError(); msg != "" {
					note(c, "设置读取/保存异常："+msg)
				}
			})
		})
		footerBar(c, func() {
			primaryButton(c, "应用并保存", 132, func() { _ = a.appearanceApplyDraft() }).Disabled(a.busyNow())
			button(c, "恢复默认", 112, func() { _ = a.appearanceRestoreDefaults() }).Disabled(a.busyNow())
			ui.Spacer(c).Grow(1)
			button(c, "关闭", 84, func() { a.closeWindow("appearance") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
	a.dataDirectoryDialog(c)
	a.launchDialogs(c)
}

// appearancePreviewPanel draws a real sample of the draft palette, typography
// and code block, using the same token table as the applied UI.
func (a *App) appearancePreviewPanel(c *ui.Context) {
	p, l, font := a.appearancePreview()
	ui.Column(c).Background(p.Background).Border(1, p.Border).Radius(l.cardRadius).
		Padding(l.panelPad).Gap(l.rowGap).Children(func() {
		ui.Row(c).Height(l.panelHeaderH-l.rowGap).PaddingX(l.panelPad).AlignItems(ui.Center).
			Background(p.PanelHeader).Border(1, p.BorderSoft).Radius(l.ctrlRadius).Children(func() {
			ui.Box(c).Size(3.5, 14).Background(p.Accent).Radius(2)
			ui.Text(c, "预览（选择后立即更新，应用后全局生效）").Font(font).FontSize(l.titleSize).
				FontWeight(weightHeading).TextColor(p.Text).SingleLine()
		})
		ui.Column(c).Background(p.Surface).Border(1, p.Border).Radius(l.cardRadius).
			Padding(l.panelPad).Gap(l.rowGap).Children(func() {
			ui.Text(c, "正文示例：网卡配置与分流路由").Font(font).FontSize(l.bodySize).
				FontWeight(weightRegular).TextColor(p.Text).SingleLine()
			longNameText(c, "提示示例：改动会在应用前预览差异，失败时保留原配置。", font, l.hintSize, p.TextMuted)
			ui.Row(c).Height(l.rowH).Gap(l.rowGap).AlignItems(ui.Center).Children(func() {
				b := ui.ButtonBase(c).Height(l.buttonH).PaddingX(l.panelPad*0.8).AlignItems(ui.Center).Justify(ui.Center).
					Background(p.Accent).Border(1, p.AccentPressed).Radius(l.ctrlRadius)
				b.Children(func() {
					ui.Text(c, "主要操作").Font(font).FontSize(l.bodySize).TextColor(p.AccentText).SingleLine()
				})
				longNameText(c, "Intel(R) Ethernet Connection (17) I219-LM · 办公室有线网卡（超长名称预览）", font, l.hintSize, p.Label).Grow(1)
			})
			ui.Row(c).Height(l.rowH - l.rowGap).Gap(l.rowGap).AlignItems(ui.Center).Children(func() {
				pillWith(p, c, "成功", p.Success, p.SuccessBg, p.SuccessBorder, font, l.hintSize)
				pillWith(p, c, "警告", p.Warn, p.WarnBg, p.WarnBorder, font, l.hintSize)
				pillWith(p, c, "错误", p.Danger, p.DangerBg, p.DangerBorder, font, l.hintSize)
			})
			ui.Column(c).Background(p.CodeBg).Radius(l.ctrlRadius).Padding(l.panelPad / 2).Children(func() {
				ui.Text(c, "> route add 10.0.0.0 mask 255.0.0.0 192.168.1.1 if 12").
					Font(monoFont).FontSize(l.hintSize).TextColor(p.CodeText).SingleLine()
				ui.Text(c, "# 代码区与浅色/深色背景保持清晰区分").
					Font(monoFont).FontSize(l.hintSize).TextColor(p.CodeMuted).SingleLine()
			})
		})
	})
}

func pillWith(p appearancePalette, c *ui.Context, text string, fg, bg, border ui.Color, font string, size float32) ui.Element {
	return ui.Row(c).Height(22).PaddingX(8).AlignItems(ui.Center).Background(bg).Border(1, border).Radius(11).Children(func() {
		ui.Text(c, text).Font(font).FontSize(size).FontWeight(weightRegular).TextColor(fg).SingleLine()
	})
}
