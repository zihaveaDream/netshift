package ui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
)

// workspaceMetrics is the responsive grid of the main window. The breakpoints
// follow G2: full dual column at 1100 DIP and up, standard dual column from
// 944 to 1099, compact dual column from 780 to 943, and one scrolling column
// below 780.
type workspaceMetrics struct {
	layout     workspaceLayout
	pad, padX  float32
	gap        float32
	rightWidth float32
}

const (
	workspaceSingleMax   = 779
	workspaceCompactMax  = 943
	workspaceStandardMax = 1099
)

func workspaceMetricsFor(width float32) workspaceMetrics {
	m := workspaceMetrics{layout: layoutFull, pad: 14, padX: 22, gap: 18}
	switch {
	case width <= workspaceSingleMax:
		return workspaceMetrics{layout: layoutSingle, pad: 10, padX: 12, gap: 10}
	case width <= workspaceCompactMax:
		m = workspaceMetrics{layout: layoutCompact, pad: 8, padX: 12, gap: 10}
	case width <= workspaceStandardMax:
		m = workspaceMetrics{layout: layoutStandard, pad: 10, padX: 16, gap: 12}
	}
	available := width - 2*m.padX - m.gap
	left := max(float32(297), min(float32(490), float32(int((width-2*m.padX)*.41+.5))))
	// 大窗增加实值区占比，缩短右栏的输入距离；标准与紧凑布局保留原有中线。
	if m.layout == layoutFull {
		left = min(548, float32(int(available*.4375+.5)))
	}
	if m.layout == layoutCompact {
		left = max(297, float32(int((width-2*m.padX)*.39+.5)))
	}
	m.rightWidth = available - left
	return m
}

// workspaceLayoutName names a breakpoint for tests and reports.
func workspaceLayoutName(l workspaceLayout) string {
	switch l {
	case layoutSingle:
		return "single"
	case layoutCompact:
		return "compact"
	case layoutStandard:
		return "standard"
	case layoutFull:
		return "full"
	}
	return "unknown"
}

// 置顶与收藏优先；固定快捷键不受临时搜索词影响。
func (a *App) commonProfiles() []model.Profile {
	a.ensureProfilePrefs()
	list := append([]model.Profile(nil), a.profiles...)
	prefs := a.Pre.Prefs
	sortProfilesForDisplay(list, prefs)
	sort.SliceStable(list, func(i, j int) bool {
		left, right := prefs.Pref(list[i].Name), prefs.Pref(list[j].Name)
		if left.Pinned != right.Pinned {
			return left.Pinned
		}
		if left.Favorite != right.Favorite {
			return left.Favorite
		}
		if prefs.SortMode != model.ProfileSortDefault && prefs.SortMode != "" {
			return false
		}
		if !left.LastUsedAt.Equal(right.LastUsedAt) {
			return left.LastUsedAt.After(right.LastUsedAt)
		}
		if list[i].Usage != list[j].Usage {
			return list[i].Usage > list[j].Usage
		}
		if !list[i].UpdatedAt.Equal(list[j].UpdatedAt) {
			return list[i].UpdatedAt.After(list[j].UpdatedAt)
		}
		return list[i].Name < list[j].Name
	})
	return list
}

func (a *App) commonFilteredProfiles() []model.Profile {
	q := strings.ToLower(strings.TrimSpace(a.work.PresetQuery))
	list := a.commonProfiles()
	if q == "" {
		return list
	}
	var out []model.Profile
	for _, p := range list {
		if a.profileMatchesSearch(p, q) {
			out = append(out, p)
		}
	}
	return out
}

// maskPrefixText shows the CIDR prefix of a dotted mask, e.g. /24.
func maskPrefixText(mask string) string {
	if p := model.MaskPrefix(strings.TrimSpace(mask)); p >= 0 {
		return "/" + strconv.Itoa(p)
	}
	return ""
}

func (a *App) finishAddressInput() {
	if a.work.ipEditing {
		a.normalizeMainIPInput()
	}
	if a.work.maskEditing {
		a.normalizeMainMaskInput()
	}
	a.work.ipEditing, a.work.maskEditing = false, false
}

// normalizeMainIPInput accepts either a bare IPv4 address or an IP/CIDR (or
// IP/mask) pair in the main form: CIDR fills the mask too, and surrounding
// whitespace is trimmed.
func (a *App) normalizeMainIPInput() {
	v := strings.TrimSpace(a.Form.IP)
	if v == "" {
		a.Form.IP = ""
		return
	}
	if i := strings.IndexByte(v, '/'); i > 0 {
		ip := strings.TrimSpace(v[:i])
		mp := strings.TrimSpace(v[i+1:])
		if model.ValidateIPv4(ip) == nil {
			if p, err := strconv.Atoi(mp); err == nil && p >= 0 && p <= 32 {
				a.Form.IP = ip
				a.Form.Mask = model.PrefixMask(p)
				a.syncFormToAdvanced()
				return
			}
			if model.ValidateMask(mp) == nil {
				a.Form.IP = ip
				a.Form.Mask = mp
				a.syncFormToAdvanced()
				return
			}
		}
	}
	a.Form.IP = v
}

// normalizeMainMaskInput accepts a dotted mask or a bare/leading-slash CIDR
// prefix ("24" or "/24") in the mask field, converting to the dotted mask.
func (a *App) normalizeMainMaskInput() {
	v := strings.TrimSpace(a.Form.Mask)
	if v == "" {
		a.Form.Mask = ""
		return
	}
	pText := strings.TrimPrefix(v, "/")
	if p, err := strconv.Atoi(pText); err == nil {
		if p >= 0 && p <= 32 {
			a.Form.Mask = model.PrefixMask(p)
			a.syncFormToAdvanced()
			return
		}
	}
	if model.ValidateMask(v) == nil {
		a.Form.Mask = v
		a.syncFormToAdvanced()
		return
	}
	a.Form.Mask = v
}

// openSmartPasteWith opens the smart paste preview with the current clipboard
// text, parsed into a preview. Nothing is filled or written until the user
// confirms in the preview.
func (a *App) openSmartPasteWith(clipboard string) {
	a.paste.Open = true
	a.paste.Text = clipboard
	a.paste.Parsed = parseSmartPaste(clipboard)
	a.paste.ParsedAt = ""
}

// openSmartPaste is the test/headless entry point with explicit text.
func (a *App) openSmartPaste(text string) { a.openSmartPasteWith(text) }

// pasteDialog is the smart paste preview dialog: parse, show findings,
// warnings and errors, and only fill the form when 填入表单 is clicked.
func (a *App) pasteDialog(c *ui.Context) {
	if !a.paste.Open {
		return
	}
	ui.Modal(c, &a.paste.Open, func() {
		w, _ := c.Size()
		dialogW := min(float32(560), max(float32(320), w-32))
		ui.Column(c).Width(dialogW).Gap(rowGap).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, tr("main.paste.title")).FontSize(titleSize).FontWeight(weightHeading).TextColor(colText).SingleLine()
				nsHelp(c, nsLabel("智能粘贴", "Smart paste"),
					nsLabel("粘贴 IP/CIDR、Excel 表格行、多行中英文配置、ipconfig 输出或 DNS 列表；先预览并手动确认，只填入表单草稿，绝不直接写入系统。",
						"Paste IP/CIDR, Excel rows, multiline Chinese/English configurations, ipconfig output or DNS lists. Preview and confirm first; it only fills the form draft and never writes to the system directly."))
			})
			area := ui.TextArea(c, &a.paste.Text).Height(110).FontSize(bodySize)
			if area.Changed() {
				a.paste.Parsed = parseSmartPaste(a.paste.Text)
			}
			res := a.paste.Parsed
			if res.Format == "" && strings.TrimSpace(a.paste.Text) != "" {
				res = parseSmartPaste(a.paste.Text)
				a.paste.Parsed = res
			}
			if strings.TrimSpace(a.paste.Text) == "" && len(res.Errors) == 0 {
				res = SmartPasteResult{Format: "", Errors: []string{"请先在文本框中粘贴配置文本"}}
			}
			row := func(label, value string) {
				ui.Row(c).Height(22).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, label).Width(84).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
					ui.Text(c, value).FontSize(hintSize).TextColor(colText).SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
				})
			}
			if res.Format != "" {
				row("识别格式", res.Format)
			}
			if res.IP != "" || res.Mask != "" {
				row("IP 地址", emptyDash(res.IP))
				row("子网掩码", emptyDash(res.Mask))
			}
			if res.Gateway != "" {
				row("默认网关", res.Gateway)
			}
			if dns := res.AllDNS(); len(dns) > 0 {
				row("DNS 服务器", strings.Join(dns, "、"))
			}
			if len(res.ExtraIPs) > 0 {
				row("附加地址", rowsText(res.ExtraIPs, 0))
			}
			if len(res.ExtraGateways) > 0 {
				row("附加网关", rowsText(res.ExtraGateways, 0))
			}
			if len(res.Warnings) > 0 {
				ui.Column(c).Gap(2).Children(func() {
					for _, w := range res.Warnings {
						ui.Text(c, "⚠ "+w).FontSize(hintSize).TextColor(colWarn).MinWidth(0)
					}
				})
			}
			for _, e := range res.Errors {
				note(c, e)
			}
			ui.Row(c).Height(buttonH).Gap(rowGap).AlignItems(ui.Center).Justify(ui.End).Children(func() {
				button(c, tr("common.cancel"), 80, func() { a.paste.Open = false })
				primaryButton(c, tr("main.paste.fill"), 110, func() {
					if a.applyPastePreview() {
						a.paste.Open = false
					}
				}).Disabled(!res.Valid())
			})
		})
	})
}

// applyPastePreview copies the confirmed parse result into the main form and
// advanced tables as an uncommitted draft. It never calls an apply, plan,
// write or system API; the user still presses 应用配置 and confirms the plan.
func (a *App) applyPastePreview() bool {
	res := a.paste.Parsed
	if !res.Valid() {
		a.setActionStatus("main", nsLabel("智能粘贴", "Smart paste"), "✗ 粘贴内容未通过校验，未填入表单")
		return false
	}
	if res.IP != "" {
		a.Form.Mode = formAddressManual
		a.Form.IP = res.IP
	}
	if res.Mask != "" {
		a.Form.Mask = res.Mask
	}
	if res.Gateway != "" {
		a.Form.Gateway = res.Gateway
	}
	allDNS := res.AllDNS()
	if len(allDNS) > 0 {
		a.Form.DNSMode = model.ModeManual
		a.Form.DNS1, a.Form.DNS2 = "", ""
		a.Form.DNS1 = allDNS[0]
		if len(allDNS) > 1 {
			a.Form.DNS2 = allDNS[1]
		}
	}
	if res.IP != "" || res.Mask != "" {
		rows := []AddressRow{{Value: a.Form.IP, Mask: a.Form.Mask}}
		rows = append(rows, res.ExtraIPs...)
		a.Adv.IPs = rows
	}
	if res.Gateway != "" {
		rows := []AddressRow{{Value: a.Form.Gateway}}
		rows = append(rows, res.ExtraGateways...)
		a.Adv.GWs = rows
	}
	if len(allDNS) > 0 {
		a.Adv.DNS = nil
		a.Adv.DNS = append(a.Adv.DNS, AddressRow{Value: a.Form.DNS1})
		a.Adv.DNS = append(a.Adv.DNS, AddressRow{Value: a.Form.DNS2})
		for _, d := range res.ExtraDNS {
			a.Adv.DNS = append(a.Adv.DNS, AddressRow{Value: d})
		}
	}
	a.resetFormUndo()
	if ad, ok := a.currentAdapterOK(); ok {
		a.saveDraftFor(ad, a.workspaceLiveFor(ad))
	}
	a.setActionStatus("main", nsLabel("智能粘贴", "Smart paste"), fmt.Sprintf("✓ 已填入预览结果（%s）到表单草稿，未写入系统；确认后点「预览变更」", res.Format))
	return true
}
