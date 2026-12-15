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
				a.appearanceLanguagePanel(c)
				nsSection(c, "palette", tr("theme.title"), tr("theme.explain"), nil, func() {
					theme := a.Appearance.Draft.EffectiveTheme()
					ui.RadioGroup(c, func() {
						if ui.Radio(c, &theme, model.AppearanceThemeLight, tr("theme.light")).FontSize(bodySize).Changed() {
							a.Appearance.Draft.Theme = ""
						}
						if ui.Radio(c, &theme, model.AppearanceThemeDark, tr("theme.dark")).FontSize(bodySize).Changed() {
							a.Appearance.Draft.Theme = model.AppearanceThemeDark
						}
						if ui.Radio(c, &theme, model.AppearanceThemeSystem, tr("theme.system")).FontSize(bodySize).Changed() {
							a.Appearance.Draft.Theme = model.AppearanceThemeSystem
						}
						if ui.Radio(c, &theme, model.AppearanceThemeHighContrast, tr("theme.contrast")).FontSize(bodySize).Changed() {
							a.Appearance.Draft.Theme = model.AppearanceThemeHighContrast
						}
					}).Row().Gap(colGap)
				})
				nsSection(c, "sliders", tr("theme.fonts"), tr("theme.explain2"), nil, func() {
					a.appearanceAccentRow(c)
					a.appearanceWeightRow(c)
					density := a.Appearance.Draft.EffectiveDensity()
					ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
						ui.Text(c, tr("theme.density")).Width(labelWNarrow).FontSize(bodySize).TextColor(colLabel).SingleLine()
						ui.RadioGroup(c, func() {
							if ui.Radio(c, &density, model.AppearanceDensityStandard, tr("theme.normal")).FontSize(bodySize).Changed() {
								a.Appearance.Draft.Density = ""
							}
							if ui.Radio(c, &density, model.AppearanceDensityCompact, tr("theme.compact")).FontSize(bodySize).Changed() {
								a.Appearance.Draft.Density = model.AppearanceDensityCompact
							}
						}).Row().Gap(colGap)
					})
					scale := a.Appearance.Draft.EffectiveFontScale()
					ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
						ui.Text(c, tr("theme.size")).Width(labelWNarrow).FontSize(bodySize).TextColor(colLabel).SingleLine()
						ui.RadioGroup(c, func() {
							if ui.Radio(c, &scale, model.AppearanceFontScaleStandard, tr("theme.normal")).FontSize(bodySize).Changed() {
								a.Appearance.Draft.FontScale = ""
							}
							if ui.Radio(c, &scale, model.AppearanceFontScaleLarge, tr("theme.large")).FontSize(bodySize).Changed() {
								a.Appearance.Draft.FontScale = model.AppearanceFontScaleLarge
							}
						}).Row().Gap(colGap)
					})
					font := a.Appearance.Draft.EffectiveFont()
					ui.RadioGroup(c, func() {
						ui.Text(c, tr("theme.font")).Width(labelWNarrow).FontSize(bodySize).TextColor(colLabel).SingleLine()
						if ui.Radio(c, &font, model.AppearanceFontSerif, tr("theme.serif")).FontSize(bodySize).Changed() {
							a.Appearance.Draft.Font = model.AppearanceFontSerif
						}
						if ui.Radio(c, &font, model.AppearanceFontYaHei, tr("theme.yahei")).FontSize(bodySize).Changed() {
							a.Appearance.Draft.Font = model.AppearanceFontYaHei
						}
						if ui.Radio(c, &font, model.AppearanceFontSystem, tr("theme.default")).FontSize(bodySize).Changed() {
							a.Appearance.Draft.Font = ""
						}
						if ui.Radio(c, &font, model.AppearanceFontMono, tr("theme.mono")).FontSize(bodySize).Changed() {
							a.Appearance.Draft.Font = model.AppearanceFontMono
						}
					}).Row().Gap(colGap)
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
			primaryButton(c, tr("theme.apply"), localeWidth(132, 156), func() { _ = a.appearanceApplyDraft() }).Disabled(a.busyNow())
			button(c, tr("theme.reset"), 112, func() { _ = a.appearanceRestoreDefaults() }).Disabled(a.busyNow())
			ui.Spacer(c).Grow(1)
			button(c, tr("common.close"), 84, func() { a.closeWindow("appearance") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
	a.dataDirectoryDialog(c)
	a.launchDialogs(c)
}

// appearanceAccentDisabled reports whether the accent choice is locked by an
// explicit high-contrast theme or the system high-contrast setting.
func (a *App) appearanceAccentDisabled() bool {
	theme := a.Appearance.Draft.Normalize().EffectiveTheme()
	if theme == model.AppearanceThemeHighContrast {
		return true
	}
	return theme == model.AppearanceThemeSystem && a.Appearance.SystemHighContrast
}

// appearanceAccentRow 绘制强调色色板（钴蓝 / 青绿 / 紫罗兰）。
func (a *App) appearanceAccentRow(c *ui.Context) {
	current := a.Appearance.Draft.EffectiveAccent()
	disabled := a.appearanceAccentDisabled()
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		ui.Text(c, nsLabel("强调色", "Accent")).Width(labelWNarrow).FontSize(bodySize).FontWeight(weightMedium).TextColor(colLabel).SingleLine()
		choices := []struct {
			value, zh, en string
		}{
			{model.AppearanceAccentBlue, "钴蓝", "Cobalt"},
			{model.AppearanceAccentTeal, "青绿", "Teal"},
			{model.AppearanceAccentViolet, "紫罗兰", "Violet"},
		}
		for _, choice := range choices {
			choice := choice
			active := current == choice.value
			bg, bdr, fg := colSurface, colBorder, colLabel
			if active && !disabled {
				bg, bdr, fg = colAccentSoft, colAccent, colAccentSoftText
			}
			b := ui.ButtonBase(c).Height(buttonH-2).PaddingX(10).Gap(6).AlignItems(ui.Center).Justify(ui.Center).
				Background(bg).Border(1, bdr).Radius(ctrlRadius).Disabled(disabled)
			if !disabled && b.Hovered() {
				b = b.Background(colAccentSoft).Border(1, colAccent)
				fg = colAccentSoftText
			}
			b.OnClick(func() {
				if disabled {
					return
				}
				if choice.value == model.AppearanceAccentBlue {
					a.Appearance.Draft.Accent = ""
				} else {
					a.Appearance.Draft.Accent = choice.value
				}
			}).Children(func() {
				ui.Box(c).Size(12, 12).Background(accentSwatchColor(choice.value)).Radius(6)
				ui.Text(c, nsLabel(choice.zh, choice.en)).FontSize(hintSize).FontWeight(weightMedium).TextColor(fg).SingleLine()
			})
		}
	})
}

// appearanceWeightRow 绘制字重选项（重点加粗 / 整体加粗）。
func (a *App) appearanceWeightRow(c *ui.Context) {
	weight := a.Appearance.Draft.EffectiveWeight()
	ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
		ui.Text(c, nsLabel("字重", "Weight")).Width(labelWNarrow).FontSize(bodySize).FontWeight(weightMedium).TextColor(colLabel).SingleLine()
		ui.RadioGroup(c, func() {
			if ui.Radio(c, &weight, model.AppearanceWeightNormal, nsLabel("重点加粗", "Bold accents")).FontSize(bodySize).Changed() {
				a.Appearance.Draft.Weight = ""
			}
			if ui.Radio(c, &weight, model.AppearanceWeightStrong, nsLabel("整体加粗", "Bold text")).FontSize(bodySize).Changed() {
				a.Appearance.Draft.Weight = model.AppearanceWeightStrong
			}
		}).Row().Gap(colGap)
	})
}

// appearancePreviewPanel draws a real sample of the draft palette, typography
// and code block, using the same token table as the applied UI.
func (a *App) appearancePreviewPanel(c *ui.Context) {
	p, l, font := a.appearancePreview()
	w := appearanceWeightsFor(a.Appearance.Draft, p)
	ui.Column(c).Background(p.Background).Border(1, p.Border).Radius(l.cardRadius).
		Padding(l.panelPad).Gap(l.rowGap).Children(func() {
		ui.Row(c).MinHeight(l.panelHeaderH).Gap(7).PaddingX(l.panelPad).AlignItems(ui.Center).
			Background(p.PanelHeader).Border(1, p.BorderSoft).Radius(l.ctrlRadius).Children(func() {
			ui.Box(c).Size(3.5, 14).Background(p.Accent).Radius(2)
			title := nsLabel("外观预览", "Appearance preview")
			ui.Text(c, title).Font(font).FontSize(l.titleSize).FontWeight(w.Heading).TextColor(p.Text).SingleLine()
			nsHelp(c, title, nsLabel("选择后立即更新预览。点击「应用并保存」后，所有窗口使用新的外观。", "The preview updates immediately. Apply and save to use the new appearance in all windows."))
		})
		ui.Column(c).Background(p.Surface).Border(1, p.Border).Radius(l.cardRadius).
			Padding(l.panelPad).Gap(l.rowGap).Children(func() {
			ui.Text(c, "正文示例：网卡配置与分流路由").Font(font).FontSize(l.bodySize).
				FontWeight(w.Regular).TextColor(p.Text).SingleLine()
			longNameText(c, "提示示例：改动会在应用前预览差异，失败时保留原配置。", font, l.hintSize, p.TextMuted).FontWeight(w.Regular)
			ui.Row(c).Height(l.rowH).Gap(l.rowGap).AlignItems(ui.Center).Children(func() {
				b := ui.ButtonBase(c).Height(l.buttonH).PaddingX(l.panelPad*0.8).AlignItems(ui.Center).Justify(ui.Center).
					Background(p.Primary).Border(1, p.PrimaryPressed).Radius(l.ctrlRadius)
				b.Children(func() {
					ui.Text(c, "主要操作").Font(font).FontSize(l.bodySize).FontWeight(w.Heading).TextColor(p.PrimaryText).SingleLine()
				})
				longNameText(c, "Intel(R) Ethernet Connection (17) I219-LM  办公室有线网卡（超长名称预览）", font, l.hintSize, p.Label).FontWeight(w.Medium).Grow(1)
			})
			ui.Row(c).Height(l.rowH - l.rowGap).Gap(l.rowGap).AlignItems(ui.Center).Children(func() {
				pillWith(p, c, "强调色", p.AccentSoftText, p.AccentSoft, p.Accent, font, l.hintSize, w.Medium)
				pillWith(p, c, "成功", p.Success, p.SuccessBg, p.SuccessBorder, font, l.hintSize, w.Medium)
				pillWith(p, c, "警告", p.Warn, p.WarnBg, p.WarnBorder, font, l.hintSize, w.Medium)
				pillWith(p, c, "错误", p.Danger, p.DangerBg, p.DangerBorder, font, l.hintSize, w.Medium)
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

func pillWith(p appearancePalette, c *ui.Context, text string, fg, bg, border ui.Color, font string, size float32, weight int) ui.Element {
	return ui.Row(c).Height(22).PaddingX(8).AlignItems(ui.Center).Background(bg).Border(1, border).Radius(11).Children(func() {
		ui.Text(c, text).Font(font).FontSize(size).FontWeight(weight).TextColor(fg).SingleLine()
	})
}
