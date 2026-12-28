package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/store"
)

type quickFillLaneEntry struct {
	key     string
	label   string
	tooltip string
	click   func()
}

func quickFillMaskFullValue(mask string) string {
	label := quickFillMaskLabel(mask)
	if label != mask {
		return mask + " (" + label + ")"
	}
	return mask
}

// quickFillCurrentDNSEntry 以与快填相同的规范化形式返回当前草稿中的 DNS 组合。
func (a *App) quickFillCurrentDNSEntry() string {
	if a.Form.DNSChoice() != model.ModeManual {
		return ""
	}
	var values []string
	if v := strings.TrimSpace(a.Form.DNS1); v != "" {
		values = append(values, v)
	}
	if v := strings.TrimSpace(a.Form.DNS2); v != "" {
		values = append(values, v)
	}
	for i := 2; i < len(a.Adv.DNS); i++ {
		if v := strings.TrimSpace(a.Adv.DNS[i].Value); v != "" {
			values = append(values, v)
		}
	}
	if len(values) == 0 {
		return ""
	}
	normalized, ok := store.NormalizeQuickFillDNS(strings.Join(values, ","))
	if !ok {
		return ""
	}
	return normalized
}

func (a *App) quickFillLaneSelected(dns bool, key string) bool {
	if dns {
		return a.quickFillCurrentDNSEntry() == key
	}
	if a.Form.Mode != formAddressManual {
		return false
	}
	mask, ok := store.NormalizeQuickFillMask(a.Form.Mask)
	return ok && mask == key
}

// networkQuickLane 绘制主界面独立的掩码或 DNS 快填行：内置、自定义、最近条目
// 按顺序排列，末尾按钮进入管理页；条目只在手动模式下可点击，且只改表单草稿。
func (a *App) networkQuickLane(c *ui.Context, dns, disabled bool, innerWidth float32, g formGrid) {
	a.localeEnsureLoaded()
	a.ensureQuickFill()
	prefs := a.work.Quick.Prefs

	var entries []quickFillLaneEntry
	seen := map[string]bool{}
	add := func(key string) {
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		entry := quickFillLaneEntry{key: key}
		if dns {
			entry.label = quickFillDNSDisplayName(prefs, key)
			entry.tooltip = entry.label + nsLabel("：", ": ") + quickFillDNSText(key)
			entry.click = func() { a.quickFillUsesDNS(key) }
		} else {
			entry.label = quickFillMaskDisplayName(prefs, key)
			entry.tooltip = entry.label + nsLabel("：", ": ") + quickFillMaskFullValue(key)
			entry.click = func() { a.quickFillUsesMask(key) }
		}
		entries = append(entries, entry)
	}

	if dns {
		for _, preset := range quickFillBuiltinDNS {
			add(preset.Entry)
		}
		for _, entry := range prefs.CustomDNS {
			add(entry)
		}
		for _, entry := range prefs.RecentDNS {
			add(entry)
		}
	} else {
		for _, preset := range quickFillBuiltinMasks {
			add(preset.Mask)
		}
		for _, mask := range prefs.CustomMasks {
			add(mask)
		}
		for _, mask := range prefs.RecentMasks {
			add(mask)
		}
	}

	chipH := float32(26)
	if innerWidth >= 570 {
		chipH = 30
	}
	chipFont := hintSize
	if innerWidth >= 475 {
		chipFont += .5
	}
	// 与输入框共用宽度。每个按钮预留完整的常见名称，较长的自定义名称提供提示。
	room := innerWidth - g.label - g.action - 2*g.gap
	limit := min(4, max(1, int((room+6)/(chipFont*5.6+6))))
	if !dns {
		limit = min(limit, 3)
	}
	shown := min(len(entries), limit)
	more := len(entries) - shown
	manageLabel := nsLabel("管理", "Manage")
	if more > 0 {
		manageLabel = fmt.Sprintf("%s (%d)", nsLabel("更多", "More"), more)
	}
	labelText := nsLabel("掩码快填", "Mask fill")
	manageTip := nsLabel("管理掩码快填", "Manage mask quick fills")
	if dns {
		labelText = nsLabel("DNS 快填", "DNS quick fill")
		manageTip = nsLabel("管理 DNS 快填", "Manage DNS quick fills")
	}

	row := ui.Row(c).Height(chipH).Gap(g.gap).AlignItems(ui.Center)
	if innerWidth > 0 {
		row = row.Width(innerWidth)
	}
	row.Children(func() {
		ui.Text(c, labelText).Width(g.label).TextAlign(ui.Center).FontSize(chipFont + 0.5).TextColor(colTextMuted).SingleLine().Shrink(0)
		ui.Row(c).Grow(1).Gap(6).AlignItems(ui.Center).MinWidth(0).Clip().Children(func() {
			for _, entry := range entries[:shown] {
				e := entry
				selected := !disabled && a.quickFillLaneSelected(dns, e.key)
				fg := colText
				if disabled {
					fg = colTextMuted
				} else if selected {
					fg = colAccent
				}
				chip := ui.ButtonBase(c).Height(chipH).PaddingX(9).AlignItems(ui.Center).Justify(ui.Center).
					Background(colSurfaceSubtle).Border(1, colBorder).Radius(ctrlRadius).
					Disabled(disabled).Shrink(1).MinWidth(0)
				if selected {
					chip = chip.Background(colSurfaceHover).Border(1, colAccent)
				}
				if !disabled && chip.Hovered() {
					chip = chip.Background(colSurfaceHover).Border(1, colAccent)
					fg = colAccent
				}
				tip := e.tooltip
				if disabled {
					if dns {
						tip += "\n" + nsLabel("请先将 DNS 切换为手动设置", "Switch DNS to manual first")
					} else {
						tip += "\n" + nsLabel("请先将 IP 地址切换为手动设置", "Switch IP addressing to manual first")
					}
				}
				nsTooltip(c, chip.OnClick(e.click), tip).Children(func() {
					ui.Text(c, e.label).FontSize(chipFont).TextColor(fg).SingleLine().Ellipsis("…").
						Shrink(1).MinWidth(0)
				})
			}
		})
		manage := ui.ButtonBase(c).Width(g.action).Height(chipH).Gap(6).PaddingX(5).AlignItems(ui.Center).Justify(ui.Center).
			Shrink(0).Radius(ctrlRadius)
		manageFg := colAccent
		if manage.Hovered() {
			manage = manage.Background(colSurfaceHover)
		}
		nsTooltip(c, manage.OnClick(a.openQuickFill).Label(manageTip), manageTip).Children(func() {
			if g.action >= 100 {
				nsIcon(c, "sliders", 14, manageFg)
			}
			ui.Text(c, manageLabel).FontSize(chipFont).FontWeight(weightMedium).TextColor(manageFg).
				SingleLine().Shrink(0)
		})
	})
}
