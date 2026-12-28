package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
)

// 前缀下拉与手输共用同一份掩码草稿。
var mainPrefixes = func() []string {
	values := make([]string, 33)
	for i := range values {
		values[i] = "/" + strconv.Itoa(i)
	}
	return values
}()

func networkFieldName(id string) string {
	switch id {
	case "ip":
		return nsLabel("编辑 IP 地址", "Edit IP address")
	case "mask":
		return nsLabel("编辑子网掩码", "Edit subnet mask")
	case "gateway":
		return nsLabel("编辑默认网关", "Edit gateway")
	case "dns1":
		return nsLabel("编辑首选 DNS", "Edit primary DNS")
	default:
		return nsLabel("编辑备用 DNS", "Edit secondary DNS")
	}
}

// networkEditor 绘制主窗口右栏的 IPv4 与 DNS 编辑卡片。传入右栏可用宽高，
// 纵向溢出由外层滚动容器处理；卡片本身保持最小高度并把底部操作栏压在底部。
// 所有字段仍直接绑定 App.Form / App.Adv，校验、草稿保护与提交沿用既有路径。
func (a *App) networkEditor(c *ui.Context, width, height float32) {
	if !(width > 0) {
		width = 571
	}
	if !(height > 0) {
		height = 516
	}
	a.localeEnsureLoaded()

	live, _, hasLive := a.currentLive()
	liveForm := Form{}
	if hasLive {
		liveForm = live.Form
	}
	busy := a.busyNow()
	formErr := a.formError()
	changes := a.draftChanges()
	changeCount := len(changes)
	dirty := hasLive && a.draftDiffers(live)

	addrManual := a.Form.Mode == formAddressManual
	addrDisabled := !addrManual
	dnsChoice := a.Form.DNSChoice()
	dnsManual := dnsChoice == model.ModeManual
	dnsDisabled := !dnsManual

	fieldChanged := func(cur, base string) bool {
		return hasLive && normFormField(cur) != normFormField(base)
	}

	// 默认高度按 48+34×3+34×2+… 与间距计算，保证 1020×620 下完整显示在 516 DIP 内；
	// 紧凑尺寸压缩留白，大窗口只在逻辑尺寸范围内适度放大字号与间距，不跟随物理屏二次放大。
	scale := float32(1)
	if bodySize > 14 {
		scale = bodySize / 14
	}
	if hintSize > 12 && hintSize/12 > scale {
		scale = hintSize / 12
	}
	compact := width < 480 || height < 492 || rowH < 30
	extra := float32(0)
	if !compact && height > 520 {
		extra = min((height-520)/120, float32(1.2))
	}
	headerH := float32(48)*scale + extra*10
	groupH := float32(32)*scale + extra*6
	fieldH := float32(34)*scale + extra*8
	smallH := float32(34)*scale + extra*4
	actionsH := float32(52)*scale + extra*10
	gapBlock := float32(9)*scale + extra*2
	gapInner := float32(8)*scale + extra*4
	gapField := float32(6)*scale + extra*3
	padX := float32(16)
	if width >= 600 {
		padX = 22
	}
	padTop := float32(8)*scale + extra*3
	if compact {
		headerH = float32(44) * scale
		groupH = float32(30) * scale
		fieldH = float32(32) * scale
		smallH = float32(32) * scale
		actionsH = float32(48) * scale
		gapBlock = float32(6) * scale
		gapInner = float32(6) * scale
		gapField = float32(6) * scale
		padX = 12
		padTop = float32(6) * scale
		extra = 0
	}
	if width < 360 {
		padX = 10
	}
	// 字体随逻辑高度温和增长：默认中文正文 14、辅助 12、标题 16、输入 15.5。
	titleFont := titleSize + extra*2
	labelFont := bodySize + extra
	inputFont := bodySize + 1.5 + extra*1.5
	segFont := bodySize + extra
	smallFont := hintSize + extra
	buttonFont := bodySize + extra
	selectFont := hintSize + 1.5 + extra
	if compact {
		titleFont = max(titleSize-1, 15)
		labelFont = bodySize
		inputFont = bodySize + 1
		segFont = hintSize + 0.5
		smallFont = hintSize
		buttonFont = bodySize
		selectFont = hintSize + 1.5
	}
	innerWidth := width - 2 - 2*padX
	if innerWidth < 0 {
		innerWidth = 0
	}
	g := networkFormGrid(innerWidth)
	// 按钮两侧对称留白，复制图标只占右侧留白，悬停时文字仍在正中。
	copySize := min(labelFont+1, 15)
	overhang := max(float32(0), g.gap-4)
	maskW, _ := c.MeasureText(0, ui.Span{Text: tr("main.ipv4.mask"), Size: labelFont, Weight: weightHeading})
	g.label = max(g.label, maskW+2*(copySize+6-overhang))
	modeStack := innerWidth < 320

	actionH := float32(32)*scale + extra*5
	if compact {
		actionH = float32(30) * scale
	}
	inputH := fieldH - 2*scale
	if inputH < 22 {
		inputH = 22
	}
	// 三列表单共用的行高、按钮高与输入内边距。
	headBtnH := float32(30)*scale + extra*4
	smallBtnH := float32(30)*scale + extra*4
	if compact {
		headBtnH = float32(28) * scale
		smallBtnH = float32(28) * scale
	}
	inputPadX := float32(10) + extra*2
	if compact {
		inputPadX = 9
	}
	minInputW := inputFont*0.6*15 + 2*inputPadX + 2
	segPadX := float32(10)
	if compact {
		segPadX = 8
	}
	segW := (4*segFont+2*segPadX)*3 + 14

	modes := netEditorModes()
	addrActive := a.Form.Mode
	if addrActive < 0 || addrActive > 2 {
		addrActive = -1
	}
	dnsActive := 0
	switch dnsChoice {
	case model.ModeManual:
		dnsActive = 1
	case model.ModeKeep:
		dnsActive = 2
	}

	// 标签单击复制右栏输入值，输入框本身仍支持原生选取、编辑和快捷键。
	fieldLabel := func(text, value string, changed bool) {
		fg := colLabel
		fw := weightRegular
		if changed {
			fg = colAccent
			fw = weightHeading
		}
		link := a.networkCopyButton(c, text, value, "", true).Width(g.label + 2*overhang).MarginX(-overhang).
			Height(inputH).Shrink(0).Center()
		showCopy := strings.TrimSpace(value) != "" && value != "—" && (link.Hovered() || link.FocusVisible())
		if showCopy {
			link.Background(colAccentSoft)
			fg = colAccentSoftText
		}
		link.Children(func() {
			ui.Text(c, text).Width(g.label).TextAlign(ui.Center).FontSize(labelFont).FontWeight(fw).TextColor(fg).SingleLine().Ellipsis("…")
			if showCopy {
				copyIndicator(c, copySize, fg).Right(3).Top((inputH - copySize) / 2)
			}
		})
	}

	// 输入框包在等宽父容器里，草稿还原按钮绝对定位到输入框内最右，不参与列宽计算。
	inputField := func(value *string, changed, disabled bool, fieldID, placeholder string) (ui.Element, ui.Element) {
		var in ui.Element
		padR := inputPadX
		if changed {
			padR = inputPadX + 24 + 4
		}
		wrap := ui.Row(c).Grow(1).MinWidth(minInputW).Height(inputH).AlignItems(ui.Center).Children(func() {
			in = addressInputStyle(ui.TextInput(c, value)).Label(networkFieldName(fieldID)).Grow(1).MinWidth(0).Height(inputH).
				Padding(0, padR, 0, inputPadX).FontSize(inputFont).FontWeight(weightInput).
				Placeholder(placeholder)
			if changed {
				in = in.Border(1, colAccent)
			}
			if disabled {
				in = in.Disabled(true)
			}
			if changed {
				nsTooltip(c, nsAction(c, "undo", "", func() { a.restoreDraftField(fieldID) }).
					Width(24).Height(24).PaddingX(0).Radius(ctrlRadius).TextColor(colAccent), nsLabel("还原为当前值", "Restore live value")).Disabled(busy).
					Absolute().Right(4).Top((inputH - 24) / 2)
			}
		})
		return wrap, in
	}

	toolButton := func(glyph, label string, click func(), disabled bool, tip string) ui.Element {
		fg := colText
		if disabled {
			fg = colTextMuted
		}
		b := ui.ButtonBase(c).Width(g.action).MinWidth(g.action).Height(inputH).PaddingX(6).Gap(5).
			Radius(ctrlRadius).AlignItems(ui.Center).Justify(ui.Center).
			Background(colSurface).Border(1, colBorder).TextColor(fg).Shrink(0)
		if !disabled && b.Hovered() {
			fg = colAccent
			b = b.Background(colSurfaceHover).Border(1, colAccent)
		}
		if disabled {
			b = b.Disabled(true)
		}
		if label != "" {
			b = b.Label(label)
		}
		b = b.TextColor(fg).OnClick(click)
		if tip != "" {
			b = nsTooltip(c, b, tip)
		}
		b.Children(func() {
			if glyph != "" {
				nsIcon(c, glyph, 15, fg)
			}
			if label != "" {
				toolFont := bodySize - 1
				if label == "Clear gateway" && g.action < 110 {
					toolFont = min(toolFont, 11.5)
				}
				ui.Text(c, label).FontSize(toolFont).FontWeight(weightMedium).TextColor(fg).
					SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
			}
		})
		return b
	}

	detectAction := func() ui.Element {
		return toolButton("shield", nsLabel("检测冲突", "Check"), a.checkConflictOnly, addrDisabled || busy,
			nsLabel("用 ARP 与 ICMP 检测当前填写的 IPv4 地址是否冲突", "Check the typed IPv4 address for conflicts with ARP and ICMP"))
	}

	fieldRow := func(key string, children func()) {
		ui.Row(c.Key(key)).Height(fieldH).Gap(g.gap).AlignItems(ui.Center).Children(children)
	}

	slot := func(children func()) ui.Element {
		return ui.Row(c).Width(g.action).MinWidth(g.action).Height(inputH).Shrink(0).
			AlignItems(ui.Center).Justify(ui.Center).Children(children)
	}

	headIcon := float32(18) + extra*2
	if compact {
		headIcon = 17
	}
	headPadX := float32(10)
	advPadX := float32(8)
	if compact {
		headPadX = 8
		advPadX = 6
	}
	modeHead := func(key, icon, title string, active int, onPick func(int)) {
		titleRow := func(grow bool) {
			row := ui.Row(c).Gap(6).AlignItems(ui.Center)
			if grow {
				row = row.Grow(1).MinWidth(0)
			}
			row.Children(func() {
				nsIcon(c, icon, headIcon, colAccent)
				nsTooltip(c, ui.Text(c, title).FontSize(labelFont).FontWeight(weightHeading).TextColor(colText).
					SingleLine().Ellipsis("…").MinWidth(0).Shrink(1), title)
			})
		}
		if modeStack {
			ui.Column(c.Key(key)).Gap(gapField).Children(func() {
				titleRow(false)
				netEditorSegment(c, title, modes, active, segFont, groupH, compact, innerWidth, onPick)
			})
			return
		}
		ui.Row(c.Key(key)).Height(groupH).Gap(8).AlignItems(ui.Center).Children(func() {
			titleRow(true)
			netEditorSegment(c, title, modes, active, segFont, groupH, compact, segW, onPick)
		})
	}

	quickLane := func(dns, disabled bool) {
		a.networkQuickLane(c, dns, disabled, innerWidth, g)
	}

	card := nsCard(c).MinHeight(height).Shrink(0)
	card.Children(func() {
		// 顶部标题与操作。
		ui.Row(c.Key("network-editor-head")).Height(headerH).PaddingX(padX).
			Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).
			BorderWidth(0, 0, 1, 0).BorderColor(colBorderSoft).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
				title := tr("main.ipv4.title")
				nsTooltip(c, ui.Text(c, title).FontSize(titleFont).FontWeight(weightHeading).TextColor(colText).
					SingleLine().Ellipsis("…").MinWidth(0).Shrink(1), title)
				nsTooltip(c, nsAction(c, "paste", nsLabel("智能粘贴", "Smart paste"), func() {
					a.openSmartPasteWith(c.ReadClipboard())
				}).Height(headBtnH).PaddingX(headPadX).TextColor(colAccentSoftText).FontWeight(weightHeading).
					Background(colAccentSoft).Radius(ctrlRadius).Shrink(0).Disabled(busy), nsLabel("解析剪贴板中的 IP、掩码、网关与 DNS，预览后再填入草稿", "Parse IP, mask, gateway and DNS from the clipboard, preview before filling the draft"))
			})
			nsTooltip(c, nsAction(c, "sliders", nsLabel("高级选项", "Advanced"), a.openAdvanced).
				Height(headBtnH).PaddingX(advPadX).Shrink(0).Disabled(busy), nsLabel("打开高级选项：多地址、网关、DNS 与接口跃点", "Open advanced options: extra addresses, gateways, DNS and interface metric"))
		})

		// 正文与底部冲突/重置行。
		ui.Column(c.Key("network-editor-body")).Grow(1).Padding(padTop, padX, 0, padX).
			Gap(gapBlock).Children(func() {
			if text, important := a.SnapshotCountdownText(); text != "" {
				fg, bg, bdr := colWarn, colWarnBg, colWarnBorder
				if important {
					fg, bg, bdr = colDanger, colDangerBg, colDangerBorder
				}
				cdH := 30*scale + extra*4
				if compact {
					cdH = 30 * scale
				}
				ui.Row(c.Key("network-editor-countdown")).Height(cdH).PaddingX(8).Gap(6).
					AlignItems(ui.Center).Background(bg).Border(1, bdr).Radius(ctrlRadius).Children(func() {
					nsTooltip(c, ui.Text(c, text).FontSize(smallFont).TextColor(fg).SingleLine().
						Ellipsis("…").MinWidth(0).Grow(1), text)
					if id := a.nearestPendingSnapshot(); id != "" {
						nsTooltip(c, nsAction(c, "", tr("main.ipv4.keep_restore"), func() { _ = a.KeepRestore(id) }).
							Disabled(busy), nsLabel("保留临时配置，不再自动恢复", "Keep the temporary configuration"))
						nsTooltip(c, nsAction(c, "", tr("main.ipv4.restore_now"), func() {
							a.openRestorePreview(id)
						}).Disabled(busy), nsLabel("立即恢复临时配置修改前的状态", "Restore the state before the temporary configuration"))
					}
				})
			}

			// IP 地址分配。
			ui.Column(c.Key("network-editor-ip")).Gap(gapInner).Children(func() {
				modeHead("network-editor-ip-mode", "globe", nsLabel("IP 地址分配", "IP address assignment"), addrActive, func(i int) {
					a.Form.Mode = i
				})
				ui.Column(c).Gap(gapField).Children(func() {
					fieldRow("network-editor-ip-row", func() {
						d := fieldChanged(a.Form.IP, liveForm.IP) && !addrDisabled
						fieldLabel(tr("main.ipv4.ip"), a.Form.IP, d)
						_, in := inputField(&a.Form.IP, d, addrDisabled, "ip", "192.168.1.10")
						if in.Changed() {
							a.work.ipEditing = true
						}
						_, suffix, slash := strings.Cut(a.Form.IP, "/")
						if a.work.ipEditing && (!in.Focused() || in.Submitted() || (slash && len(suffix) == 2 && !strings.Contains(suffix, "."))) {
							a.normalizeMainIPInput()
							a.work.ipEditing = false
						}
						slot(func() {
							detectAction()
						})
					})
					fieldRow("network-editor-mask-row", func() {
						d := fieldChanged(a.Form.Mask, liveForm.Mask) && !addrDisabled
						fieldLabel(tr("main.ipv4.mask"), a.Form.Mask, d)
						_, in := inputField(&a.Form.Mask, d, addrDisabled, "mask", "255.255.255.0")
						if in.Changed() {
							a.work.maskEditing = true
						}
						if a.work.maskEditing && (!in.Focused() || in.Submitted() || (strings.HasPrefix(a.Form.Mask, "/") && len(a.Form.Mask) == 3)) {
							a.normalizeMainMaskInput()
							a.work.maskEditing = false
						}
						prefix := maskPrefixText(a.Form.Mask)
						slot(func() {
							sel := nsTooltip(c, ui.Select(c, &prefix, mainPrefixes).Width(g.action).MinWidth(g.action).PaddingX(8).Height(inputH).
								Shrink(0).FontSize(selectFont).
								Label(nsLabel("选择子网前缀", "Select subnet prefix")), nsLabel("选择子网前缀", "Select subnet prefix")).Disabled(addrDisabled || busy)
							if sel.Changed() && !addrDisabled && !busy {
								a.Form.Mask = prefix
								a.normalizeMainMaskInput()
								a.work.maskEditing = false
							}
						})
					})
					fieldRow("network-editor-gateway-row", func() {
						d := fieldChanged(a.Form.Gateway, liveForm.Gateway) && !addrDisabled
						fieldLabel(tr("main.ipv4.gateway"), a.Form.Gateway, d)
						inputField(&a.Form.Gateway, d, addrDisabled, "gateway", "192.168.1.1")
						slot(func() {
							clearDisabled := busy || addrDisabled || strings.TrimSpace(a.Form.Gateway) == ""
							toolButton(nsLabel("close", ""), nsLabel("清空网关", "Clear gateway"), func() {
								a.Form.Gateway = ""
								a.syncFormToAdvanced()
								a.setActionStatus("main", nsLabel("已清空网关", "Gateway cleared"), nsLabel("✓ 仅修改草稿", "✓ Draft only"))
							}, clearDisabled, nsLabel("清空默认网关草稿", "Clear the gateway draft"))
						})
					})
				})
				quickLane(false, addrDisabled)
			})

			ui.Box(c).Height(1).Background(colBorderSoft)

			// DNS 服务器。
			ui.Column(c.Key("network-editor-dns")).Gap(gapInner).Children(func() {
				modeHead("network-editor-dns-mode", "server", nsLabel("DNS 服务器", "DNS servers"), dnsActive, func(i int) {
					switch i {
					case 0:
						a.Form.DNSMode = model.ModeAuto
					case 1:
						a.Form.DNSMode = model.ModeManual
					case 2:
						a.Form.DNSMode = model.ModeKeep
					}
				})
				ui.Column(c).Gap(gapField).Children(func() {
					fieldRow("network-editor-dns1-row", func() {
						d := fieldChanged(a.Form.DNS1, liveForm.DNS1) && !dnsDisabled
						fieldLabel(tr("main.ipv4.dns1"), a.Form.DNS1, d)
						inputField(&a.Form.DNS1, d, dnsDisabled, "dns1", "192.168.1.1")
						slot(func() {})
					})
					fieldRow("network-editor-dns2-row", func() {
						d := fieldChanged(a.Form.DNS2, liveForm.DNS2) && !dnsDisabled
						fieldLabel(tr("main.ipv4.dns2"), a.Form.DNS2, d)
						inputField(&a.Form.DNS2, d, dnsDisabled, "dns2", "8.8.8.8")
						slot(func() {})
					})
					if dnsManual {
						if extraDNS := netEditorExtraDNS(a.Adv.DNS); extraDNS != "" {
							extraRowH := 26 * scale
							if !compact {
								extraRowH += extra * 5
							}
							ui.Row(c.Key("network-editor-extra-dns")).Height(extraRowH).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Text(c, nsLabel("附加 DNS", "Extra DNS")).FontSize(smallFont).TextColor(colTextMuted).SingleLine().Shrink(0)
								nsTooltip(c, ui.Text(c, extraDNS).FontSize(smallFont).TextColor(colText).Font(monoFont).
									SingleLine().Ellipsis("…").MinWidth(0).Grow(1), extraDNS)
								nsTooltip(c, nsAction(c, "", nsLabel("清除", "Clear"), func() {
									if len(a.Adv.DNS) > 2 {
										a.Adv.DNS = cloneRows(a.Adv.DNS[:2])
									}
									a.syncFormToAdvanced()
									a.setActionStatus("main", nsLabel("已清除附加 DNS", "Extra DNS cleared"), nsLabel("✓ 仅修改草稿", "✓ Draft only"))
								}).Disabled(busy), nsLabel("清除附加 DNS 草稿，只保留前两个服务器", "Clear extra DNS drafts and keep the first two servers"))
							})
						}
					}
				})
				quickLane(true, dnsDisabled)
			})

			if formErr != nil {
				note(c, formErr.Error())
			}

			// 冲突预检、恢复自动获取与 DHCP 历史。
			ui.Row(c.Key("network-editor-small-actions")).MinHeight(smallH).PaddingY(4*scale).
				Gap(8+extra*2).AlignItems(ui.Center).Wrap().
				BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).Children(func() {
				ui.Checkbox(c, &a.Conflict.Enabled, nsLabel("应用前检测 IP 冲突", "Pre-check IP conflict")).
					FontSize(smallFont).Disabled(addrDisabled)
				ui.Spacer(c).Grow(1)
				nsTooltip(c, nsAction(c, "rotate", nsLabel("恢复自动获取", "Restore DHCP"), a.applyDHCP).
					Height(smallBtnH).PaddingX(8).Disabled(busy), nsLabel("预览将 IP 和 DNS 同时设为自动获取，保留接口跃点", "Preview switching IP and DNS to automatic while keeping the interface metric"))
				nsTooltip(c, nsAction(c, "history", a.dhcpHistoryChipLabel(), a.openDHCPHistory).
					Height(smallBtnH).PaddingX(8), nsLabel("查看网卡通过 DHCP 自动获取过的地址历史，可一键填入静态草稿", "View DHCP lease history and fill a static draft"))
			})
		})

		// 底部操作栏：差异计数/重置、存为方案、预览变更。
		previewDisabled := netEditorPreviewDisabled(busy, formErr, hasLive, dirty)
		changeLabel := nsLabel("与当前配置一致", "Matches current")
		changeGlyph := "check"
		changeDisabled := !hasLive
		switch {
		case hasLive && changeCount > 0:
			changeLabel = nsLabel(fmt.Sprintf("%d 项待应用", changeCount), fmt.Sprintf("%d pending", changeCount))
			changeGlyph = "arrow"
			changeDisabled = false
		case !hasLive:
			changeLabel = nsLabel("差异未知", "Changes unknown")
			changeGlyph = "alert"
		}
		if busy {
			changeDisabled = true
		}
		bottomRadius := cardRadius - 1
		if bottomRadius < 0 {
			bottomRadius = 0
		}
		footerGap := float32(8)
		if compact {
			footerGap = 6
		}
		ui.Row(c.Key("network-editor-actions")).MinHeight(actionsH).PaddingX(padX).PaddingY(8*scale).
			Gap(footerGap).AlignItems(ui.Center).
			Background(colSurfaceSubtle).BorderWidth(1, 0, 0, 0).BorderColor(colBorderSoft).
			Radius(0, 0, bottomRadius, bottomRadius).Children(func() {
			nsTooltip(c, nsAction(c, changeGlyph, changeLabel, func() { a.work.DiffOpen = true }).
				Height(actionH).PaddingX(6).TextColor(colAccent).FontWeight(weightHeading).
				MinWidth(0).Shrink(1).Disabled(changeDisabled), nsLabel("查看当前草稿与真实配置的逐项差异", "View the field-by-field draft differences"))
			nsTooltip(c, nsAction(c, "", nsLabel("重置", "Reset"), func() { a.work.ResetOpen = true }).
				Height(actionH).PaddingX(8).Shrink(0).
				Disabled(busy || !hasLive || !dirty), nsLabel("恢复为当前网卡的读数", "Restore the current adapter readings"))
			ui.Spacer(c).Grow(1)
			nsTooltip(c, netEditorSecondary(c, "save", nsLabel("存为方案", "Save profile"), a.saveCurrent, busy, actionH, buttonFont, compact), nsLabel("把当前表单与附加条目存为可复用方案", "Save the form and extra rows as a reusable profile"))
			nsTooltip(c, netEditorPrimary(c, "arrow", nsLabel("预览变更", "Preview changes"), func() {
				a.finishAddressInput()
				a.applyNow()
			}, previewDisabled, actionH, buttonFont, compact), nsLabel("预览变更（Ctrl + Enter）", "Preview changes (Ctrl + Enter)"))
		})
	})
}

// netEditorPreviewDisabled 判断预览按钮是否禁用：忙碌或校验失败时禁用；
// 只有在真实读数可得且草稿确实没有变化时才按“无变化”禁用。读数未知时不禁用，
// 避免把尚未读到的状态误判成没有修改。
func netEditorPreviewDisabled(busy bool, formErr error, hasLive, dirty bool) bool {
	if busy || formErr != nil {
		return true
	}
	return hasLive && !dirty
}

// netEditorExtraDNS 返回高级表格中第三行起的附加 DNS 摘要。
func netEditorExtraDNS(rows []AddressRow) string {
	if len(rows) <= 2 {
		return ""
	}
	var values []string
	for _, row := range rows[2:] {
		if v := strings.TrimSpace(row.Value); v != "" {
			values = append(values, v)
		}
	}
	return strings.Join(values, nsLabel("，", ", "))
}

func netEditorModes() []string {
	return []string{nsLabel("自动获取", "Auto"), nsLabel("手动设置", "Manual"), nsLabel("保持不变", "Keep")}
}

// netEditorSegment 绘制白底蓝字的分段模式按钮，当前项使用白色凸起底并保持蓝色文字。
func netEditorSegment(c *ui.Context, group string, labels []string, active int, fontSize, height float32, compact bool, width float32, onPick func(int)) {
	padX := float32(4)
	if compact {
		padX = 2
	}
	innerH := height - 6
	if innerH < 20 {
		innerH = 20
	}
	row := ui.Row(c).Height(height).Padding(2).Gap(2).AlignItems(ui.Center).
		Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(8)
	if width > 0 {
		row = row.Width(width).MinWidth(width).Shrink(0)
	}
	row.Children(func() {
		for i, label := range labels {
			i, label := i, label
			selected := i == active
			fg := colTextMuted
			if selected {
				fg = colAccent
			}
			b := ui.ButtonBase(c).Height(innerH).PaddingX(padX).AlignItems(ui.Center).Justify(ui.Center).
				Radius(5).Background(ui.Transparent).Grow(1).Shrink(1).MinWidth(0)
			if selected {
				b = b.Background(colSurface).Border(1, colBorderSoft).Shadow(0, 1, 2, 0, colShadow)
				if activePalette.HighContrast {
					b = b.Background(colAccent)
					fg = colAccentText
				}
			} else if b.Hovered() {
				fg = colAccent
				b = b.Background(colSurfaceHover)
			}
			weight := weightRegular
			if selected {
				weight = weightHeading
			}
			b.Label(group + nsLabel("：", ": ") + label).OnClick(func() { onPick(i) }).Children(func() {
				ui.Text(c, label).FontSize(fontSize).FontWeight(weight).TextColor(fg).SingleLine().
					Ellipsis("…").Shrink(1).MinWidth(0)
			})
		}
	})
}

// netEditorPrimary 绘制底部主操作按钮（强调色实心底，禁用时保留清晰底与可读字色）。
func netEditorPrimary(c *ui.Context, glyph, label string, click func(), disabled bool, height, fontSize float32, compact bool) ui.Element {
	padX := float32(14)
	if compact {
		padX = 10
	}
	bg, fg := colPrimary, colPrimaryText
	if disabled {
		bg, fg = colControlBorder, colLabel
	}
	b := ui.ButtonBase(c).Height(height).PaddingX(padX).Gap(6).AlignItems(ui.Center).Justify(ui.Center).
		Background(bg).Radius(ctrlRadius + 1).Shrink(0).Disabled(disabled)
	if disabled {
		b = b.Border(1, colBorderSoft)
	} else if b.Hovered() {
		b = b.Background(colPrimaryHover)
	}
	nsTooltip(c, b.OnClick(click), label).Children(func() {
		if label != "" {
			ui.Text(c, label).FontSize(fontSize).FontWeight(weightHeading).TextColor(fg).SingleLine()
		}
		if glyph != "" {
			nsIcon(c, glyph, 16, fg)
		}
	})
	return b
}

// netEditorSecondary 绘制底部次操作按钮（白底细边框，图标与文字并排）。
func netEditorSecondary(c *ui.Context, glyph, label string, click func(), disabled bool, height, fontSize float32, compact bool) ui.Element {
	padX := float32(12)
	if compact {
		padX = 8
	}
	fg := colText
	if disabled {
		fg = colTextMuted
	}
	b := ui.ButtonBase(c).Height(height).PaddingX(padX).Gap(6).AlignItems(ui.Center).Justify(ui.Center).
		Background(colSurface).Border(1, colBorder).Radius(ctrlRadius + 1).Shrink(0).Disabled(disabled)
	if !disabled && b.Hovered() {
		fg = colAccent
		b = b.Background(colSurfaceHover).Border(1, colAccent)
	}
	b.OnClick(click).Children(func() {
		if glyph != "" {
			nsIcon(c, glyph, 16, fg)
		}
		if label != "" {
			ui.Text(c, label).FontSize(fontSize).FontWeight(weightMedium).TextColor(fg).SingleLine()
		}
	})
	return b
}
