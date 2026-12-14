package ui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
)

// workspaceMetrics is the responsive grid of the main window. The breakpoints
// follow G2: full dual column at 1100 DIP and up, standard dual column from
// 944 to 1099, compact dual column from 780 to 943, and one scrolling column
// below 780.
type workspaceMetrics struct {
	layout     workspaceLayout
	pad        float32
	gap        float32
	rightWidth float32
}

const (
	workspaceSingleMax   = 779
	workspaceCompactMax  = 943
	workspaceStandardMax = 1099
)

func workspaceMetricsFor(width float32) workspaceMetrics {
	switch {
	case width <= float32(workspaceSingleMax):
		return workspaceMetrics{layout: layoutSingle, pad: 10, gap: 10}
	case width <= float32(workspaceCompactMax):
		return workspaceMetrics{layout: layoutCompact, pad: 10, gap: 10, rightWidth: 336}
	case width <= float32(workspaceStandardMax):
		return workspaceMetrics{layout: layoutStandard, pad: 14, gap: 14, rightWidth: 372}
	default:
		return workspaceMetrics{layout: layoutFull, pad: 14, gap: 14, rightWidth: 420}
	}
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

// workspacePanels draws the main column's panels inside a non-shrinking
// column so the scroll container measures their full stacked height. In
// single-column mode the IPv4/DNS form comes first, then the adapter truth,
// presets, draft diff and system settings.
func (a *App) workspacePanels(c *ui.Context, m workspaceMetrics, single bool) {
	ui.Column(c).Shrink(0).Gap(m.gap).Children(func() {
		if single {
			a.ipv4Panel(c)
		}
		a.hardwarePanel(c)
		a.realConfigPanel(c)
		a.commonPresetsPanel(c)
		a.draftPanel(c)
		a.systemPanel(c)
	})
}

// realConfigPanel shows the adapter's live, read-only configuration as the
// truth the draft and its diff are compared against.
func (a *App) realConfigPanel(c *ui.Context) {
	ad, hasAd := a.currentAdapterOK()
	headerRight := func() {
		quickChip(c, tr("main.real.overview"), a.busyNow(), a.openAdapterOverview)
		quickChip(c, tr("main.real.environments"), a.busyNow(), a.openEnvironments)
		if !hasAd {
			pill(c, tr("main.real.unselected"), colWarn, colWarnBg, colWarnBorder)
			return
		}
		if ad.DHCP {
			pill(c, tr("main.real.dhcp"), colInfo, colInfoBg, colInfoBorder)
		} else {
			pill(c, tr("main.real.static"), colTextMuted, colSurfaceSubtle, colBorderSoft)
		}
	}
	panelHeader(c, tr("main.real.title"), 0, headerRight, func() {
		if a.adaptersErr != "" {
			note(c, trf("main.real.load_failed", map[string]string{"error": a.adaptersErr}))
		}
		if !hasAd {
			hint(c, tr("main.real.none"))
			return
		}
		kv := func(label, value string) {
			ui.Row(c).Height(24).Gap(rowGap).AlignItems(ui.Center).Children(func() {
				ui.Text(c, label).Width(localeWidth(84, 116)).FontSize(hintSize).FontWeight(weightHeading).TextColor(colLabel).SingleLine()
				longNameText(c, value, "", hintSize, colText).Grow(1)
			})
		}
		kv(tr("main.real.adapter"), ad.Name+" · "+adapterTerm(ad.TypeLabel())+" · "+adapterTerm(ad.Status()))
		ips := tr("main.real.none_value")
		if len(ad.IPv4) > 0 {
			var parts []string
			for i, ip := range ad.IPv4 {
				mask := ""
				if i < len(ad.Masks) {
					mask = ad.Masks[i]
				}
				if mask != "" {
					parts = append(parts, ip+"/"+mask)
				} else {
					parts = append(parts, ip)
				}
			}
			ips = strings.Join(parts, "、")
		}
		kv(tr("main.real.ipmask"), ips)
		gws := tr("main.real.none_value")
		if len(ad.Gateways) > 0 {
			gws = strings.Join(ad.Gateways, "、")
		}
		kv(tr("main.real.gateway"), gws)
		dns := tr("main.real.none_value")
		if len(ad.DNS) > 0 {
			dns = strings.Join(ad.DNS, "、")
		}
		source, metric := localeAdapterDetails(ad)
		kv("DNS", source+" · "+dns)
		kv(tr("main.real.metric"), metric)
		if ad.GUID != "" {
			kv("GUID", ad.GUID)
		}
	})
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

// commonPresetsPanel lists the most used and recent profiles for one-click
// filling into the draft or applying through the unified plan. Filling never
// writes to the system.
func (a *App) commonPresetsPanel(c *ui.Context) {
	list := a.commonFilteredProfiles()
	headerRight := func() {
		pill(c, fmt.Sprintf("%d", len(list)), colTextMuted, colSurfaceSubtle, colBorderSoft)
	}
	panelHeader(c, tr("main.presets.title"), 0, headerRight, func() {
		field := textField(c, &a.work.PresetQuery, 0).Grow(1).Placeholder(tr("main.presets.search"))
		if a.work.SearchFocus {
			field = field.Focus()
			a.work.SearchFocus = false
		}
		if len(a.profiles) == 0 {
			hint(c, tr("main.presets.empty"))
			return
		}
		if a.work.PresetQuery == "" && !a.isLoading() {
			result, err := a.computeRecommendations(time.Now())
			if err != nil {
				hint(c, trf("main.presets.recommend_unavailable", map[string]string{"error": err.Error()}))
			} else if len(result.Candidates) > 0 {
				top := result.Candidates[0]
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					longNameText(c, trf("main.presets.recommend", map[string]string{"name": top.ProfileName, "reasons": strings.Join(top.Reasons, "、")}), "", hintSize, colLabel).Grow(1)
					quickChip(c, tr("main.presets.view_recommend"), a.busyNow(), func() {
						a.openPresets()
						a.recommendationSelect(top.ProfileName)
						a.Pre.RecOpen = true
					})
				})
			}
		}
		if len(list) == 0 {
			hint(c, tr("main.presets.no_match"))
			return
		}
		max := len(list)
		if max > 5 {
			max = 5
		}
		ui.Column(c).Gap(4).Children(func() {
			for i := 0; i < max; i++ {
				p := list[i]
				key := fmt.Sprintf("common-%d-%s", i, p.Name)
				ui.Row(c.Key(key)).Height(bodySize+hintSize+14).PaddingX(6).Gap(6).AlignItems(ui.Center).
					Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(0).Children(func() {
						pref := a.Pre.Prefs.Pref(p.Name)
						prefix := ""
						if pref.Pinned {
							prefix = tr("main.presets.pinned_prefix")
						} else if pref.Favorite {
							prefix = tr("main.presets.favorite_prefix")
						}
						longNameText(c, prefix+p.Name, "", bodySize, colText).FontWeight(weightHeading)
						ui.Text(c, profileSubtitle(p)).FontSize(hintSize).TextColor(colTextMuted).
							SingleLine().Ellipsis("…").MinWidth(0)
					})
					quickChip(c, tr("main.presets.fill"), a.busyNow(), func() { a.loadProfileIntoDraft(p) }).
						Tooltip("只填入表单草稿，不写入系统；确认后点「应用配置」")
					quickChip(c, tr("main.presets.apply"), a.busyNow(), func() { a.applyProfile(p) }).
						Tooltip("通过统一计划预览并确认后应用到当前网卡")
				})
			}
		})
		if len(list) > max {
			hint(c, trf("main.presets.more", map[string]string{"count": strconv.Itoa(len(list))}))
		}
	})
}

// draftPanel shows how the current draft differs from the live adapter, with
// per-item restore and discard-all, plus the smart paste entry. It is the
// main window's change count and safety surface.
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

func (a *App) draftPanel(c *ui.Context) {
	changes := a.draftChanges()
	headerRight := func() {
		if len(changes) > 0 {
			pill(c, trf("main.draft.pending", map[string]string{"count": strconv.Itoa(len(changes))}), colAccentText, colAccent, colAccent)
		} else {
			pill(c, tr("main.draft.nochanges"), colSuccess, colSuccessBg, colSuccessBorder)
		}
	}
	panelHeader(c, tr("main.draft.title"), 0, headerRight, func() {
		if a.draftExternalNote() {
			ui.Row(c).PaddingX(8).PaddingY(5).Background(colInfoBg).Border(1, colInfoBorder).Radius(ctrlRadius).
				AlignItems(ui.Center).Children(func() {
				ui.Text(c, tr("main.draft.external")).FontSize(hintSize).TextColor(colInfo).SingleLine()
			})
		}
		if len(changes) == 0 {
			hint(c, tr("main.draft.aligned"))
		} else {
			ui.Column(c).Gap(3).Children(func() {
				for _, ch := range changes {
					ch := ch
					ui.Row(c.Key("diff-" + ch.ID)).Height(24).PaddingX(4).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, ch.Label).Width(66).FontSize(hintSize).FontWeight(weightHeading).TextColor(colAccent).SingleLine()
						ui.Text(c, ch.Current).FontSize(hintSize).TextColor(colAccent).SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
						ui.Text(c, tr("main.draft.live")).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
						ui.Text(c, ch.Live).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
						quickChip(c, tr("main.draft.restore"), false, func() { a.restoreDraftField(ch.ID) })
					})
				}
			})
		}
		actionRow(c, func() {
			button(c, tr("main.draft.smart_paste"), 0, func() { a.openSmartPasteWith(c.ReadClipboard()) }).Grow(1).Disabled(a.busyNow()).
				Tooltip("解析 IP/CIDR、Excel、多行中英文配置与 DNS 列表，先预览再填入表单")
			dangerButton(c, tr("main.draft.discard"), 0, a.discardCurrentDraft).Grow(1).Disabled(a.busyNow() || len(changes) == 0)
		})
		snap2, hasSnap2 := a.currentSnapshot()
		ui.Row(c).Height(24).Gap(6).AlignItems(ui.Center).Children(func() {
			if hasSnap2 {
				ui.Text(c, trf("main.draft.last_backup", map[string]string{"summary": snap2.Summary, "time": snap2.At.Format("15:04:05")})).
					FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
			} else {
				ui.Text(c, tr("main.draft.no_backup")).FontSize(hintSize).TextColor(colTextMuted).SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
			}
			quickChip(c, tr("main.draft.copy_group"), false, func() { a.copyQuickFillGroup(c) }).Tooltip("复制地址/掩码（含附加地址）、全部网关与全部 DNS；智能粘贴可原样精确回填")
			quickChip(c, tr("main.draft.rollback_snapshot"), !hasSnap2 || a.busyNow(), a.rollbackSnapshot).Tooltip("把网卡恢复为上次修改前保存的快照")
			quickChip(c, tr("main.draft.view_history"), false, a.openSnapshotHistory).Tooltip("按网卡 GUID 的完整配置历史：对比、恢复与临时配置")
		})
	})
}

// systemPanel keeps computer name, workgroup and MAC in a collapsed-by-default
// disclosure so the main window leads with adapter truth, presets and drafts.
func (a *App) systemPanel(c *ui.Context) {
	panel(c, tr("main.system.title"), 0, func() {
		ui.Collapsible(c, tr("main.system.collapse"), &a.work.SystemOpen, func() {
			ui.Column(c).Gap(rowGap).Children(func() {
				a.computerPanel(c)
				a.macPanel(c)
			})
		})
		if !a.work.SystemOpen {
			hint(c, tr("main.system.hint"))
		}
	})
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
		ui.Column(c).Width(560).Gap(rowGap).Children(func() {
			ui.Text(c, tr("main.paste.title")).FontSize(titleSize).FontWeight(weightHeading).TextColor(colText).SingleLine()
			hint(c, "粘贴 IP/CIDR、Excel 表格行、多行中英文配置、ipconfig 输出或 DNS 列表；先预览并手动确认，只填入表单草稿，绝不直接写入系统。")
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
						ui.Text(c, "⚠ "+w).FontSize(hintSize).TextColor(colWarn).SingleLine().Ellipsis("…").MinWidth(0).Tooltip(w)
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
		a.setStatus("✗ 粘贴内容未通过校验，未填入表单")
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
	a.setStatus(fmt.Sprintf("✓ 已填入预览结果（%s）到表单草稿，未写入系统；确认后点「应用配置」", res.Format))
	return true
}
