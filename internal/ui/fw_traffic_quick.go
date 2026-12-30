package ui

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

const (
	quickAddSources  = "添加允许的 IP/网段"
	quickOnlySources = "指定 IP/网段" // 保留原草稿的独占含义。
	quickModeWidth   = 206
)

var trafficQuickModeOptions = []string{"保持原值", "允许", "阻止", quickAddSources, quickOnlySources, "仅本机", "恢复默认"}
var trafficQuickModeLabels = []string{"保持不变", portRuleAllow, portRuleDeny, quickAddSources, "仅允许指定 IP/网段", portLocalOnly, "恢复默认"}

func quickNeedsSources(mode string) bool {
	return mode == quickAddSources || mode == quickOnlySources
}

type trafficQuickRow struct {
	mode                     string // 快捷草稿与高级编辑器之间传递的选项
	remoteText               string
	selected                 bool // 指定适配器勾选
	base                     *fw.Step
	mappedIn                 bool
	mappedMode, mappedRemote string
	remoteTouched            bool
}

type trafficQuickDraft struct {
	dlg           *fwDialog
	title         string
	appLabel      string
	proto         string
	localPort     uint16
	portText      string
	pathText      string
	bindText      string
	fams          []string
	origin        []fw.Flow
	source        *trafficPortGroup
	editor        *fwRuleEditorState
	warnings      []string
	kind          string
	wholeProgram  bool
	policyVersion string
	tagVersion    string

	adapters   []fw.Adapter
	rows       map[string]*trafficQuickRow
	resetFrame map[string]quickResetSelection // 本帧中行提示与按钮状态共用的匹配结果
	// passthrough 保留快捷界面未映射的高级步骤，切到高级或预览时不丢失。
	passthrough                     []fw.Step
	onlySelected                    bool
	initialSig                      string
	passthroughSig                  string
	returned                        []fw.Step
	returnedSig                     string
	previewBlocker, advancedBlocker string
	checking                        bool
	closed                          bool
	errText                         string
	gen                             uint64
}

func quickRowModeValid(mode string) bool {
	for _, m := range trafficQuickModeOptions {
		if m == mode {
			return true
		}
	}
	return false
}

// fwOpenQuick 只接收有实际监听或绑定的端口来源，禁止从空规则补出 TCP 或任意端口。
func (a *App) fwOpenQuick(req fw.Request) {
	s := &a.fw
	d := &trafficQuickDraft{
		kind: req.Kind, wholeProgram: req.WholeProgram,
		warnings: append([]string(nil), req.Warnings...),
		origin:   append([]fw.Flow(nil), req.Origin...),
		rows:     make(map[string]*trafficQuickRow),
	}
	if d.kind != fw.Manual && d.kind != fw.Change {
		d.kind = fw.Change
	}
	d.policyVersion = req.PolicyVersion
	if d.policyVersion == "" {
		d.policyVersion = s.policy.Version
	}
	d.tagVersion = req.TagVersion
	if d.tagVersion == "" {
		d.tagVersion = s.tags.Version
	}

	groups := buildTrafficPortGroups(d.origin)
	if len(groups) != 1 || len(groups[0].Bindings) == 0 {
		a.fwDetails("缺少端口来源", "请从当前监听端口或 UDP 绑定重新打开快捷配置。")
		return
	}
	refFlow := d.origin[0]
	source := groups[0]
	if live, ok := s.traffic.portGroup(source.Key); ok {
		// 起点可能已按选中网卡缩小范围，失效检查始终对照打开时的完整绑定。
		source = live
	}
	source.Bindings = slices.Clone(source.Bindings)
	d.source = &source
	d.proto = refFlow.Protocol
	d.localPort = refFlow.LocalPort
	d.portText = strconv.Itoa(int(d.localPort))
	p := refFlow.Process
	d.appLabel = firstNonEmptyUI(p.App, p.Name, "应用程序")
	d.pathText = firstNonEmptyUI(p.Path, "路径未知（"+firstNonEmptyUI(p.Problem, "未读取到路径")+"）")
	d.title = fmt.Sprintf("%s / %s %s", d.appLabel, d.proto, d.portText)
	bindSet := make(map[string]bool)
	famSet := make(map[string]bool)
	for _, f := range d.origin {
		if f.LocalAddr != "" {
			bindSet[f.LocalAddr] = true
		}
		fam := f.Family
		if fam == "" {
			fam = trafficIPFamilyOf(f.LocalAddr)
		}
		if fam != "" {
			famSet[fam] = true
		}
	}
	if len(bindSet) > 0 {
		var parts []string
		for addr := range bindSet {
			parts = append(parts, addr)
		}
		// 排序保证显示稳定。
		sortStringsLocal(parts)
		d.bindText = strings.Join(parts, ", ")
	} else {
		d.bindText = "按规则本地地址条件（绑定地址未指定）"
	}
	for _, fam := range []string{fw.IPv4, fw.IPv6} {
		if famSet[fam] {
			d.fams = append(d.fams, fam)
		}
	}

	d.adapters = a.fwConnectedAdapters()
	if len(d.adapters) == 0 {
		a.fwDetails("网卡列表尚未就绪", "当前未能读取网卡列表，无法按适配器设置入站权限。请先刷新策略与端口页。")
		return
	}
	for i, ad := range d.adapters {
		d.adapters[i] = snapshotPortAdapter(ad)
		guid := trafficNormGUID(ad.GUID)
		d.rows[guid] = &trafficQuickRow{mode: "保持原值"}
	}
	if len(req.Steps) > 0 {
		a.restoreQuickSteps(d, req)
	}
	d.passthroughSig = quickStepsFingerprint(d.passthrough)
	d.initialSig = d.signature()

	title := d.title
	if len([]rune(title)) > 30 {
		title = "配置 " + d.proto + " " + d.portText
	}
	dlgVal := fwDialog{
		Title: title, Width: 650, Drawer: true,
		quick:  d,
		Cancel: "取消",
		Dirty:  func() bool { return d.signature() != d.initialSig },
		Locked: func() bool { return d.checking || s.writing },
		OnClose: func() {
			d.closed = true
			d.gen++
			d.checking = false
		},
	}
	dlgVal.Body = func(c *ui.Context) { a.fwQuickBody(c, d) }
	dlgVal.Actions = func(c *ui.Context) {
		bw := fwButtonWidth("高级编辑", "预览变更")
		nsTooltip(c, button(c, "高级编辑", bw, func() { a.switchQuickToAdvanced(d) }).Disabled(d.advancedBlocker != ""), firstNonEmptyUI(d.advancedBlocker, "保留程序、协议、端口、地址和网卡，进入高级编辑"))
		preview := primaryButton(c, "预览变更", bw, func() { a.previewQuickDraft(d) }).Disabled(d.previewBlocker != "")
		if d.previewBlocker != "" {
			nsTooltip(c, preview, d.previewBlocker)
		}
	}
	// fwPush 内部按值存储副本，必须保存其返回的指针以进行栈内身份比较。
	d.dlg = a.fwPush(dlgVal)
}

func (a *App) fwQuickBody(c *ui.Context, d *trafficQuickDraft) {
	// 不将渲染缓存带到点击、复核或下一帧。
	defer func() { d.resetFrame = nil }()
	s := &a.fw
	locked := d.checking || s.writing
	p := d.origin[0].Process
	liveAdapters := a.fwConnectedAdapters()
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		nsIcon(c, "monitor", 16, colTextMuted)
		process := firstNonEmptyUI(p.Name, d.appLabel) + "（PID " + trafficPID(p.PID) + "）"
		nsTooltip(c, ui.Text(c, process).FontSize(bodySize-1).TextColor(colLabel).SingleLine().Ellipsis("…").Grow(1).MinWidth(0), d.pathText)
		nsTooltip(c, nsAction(c, "info", "程序信息", func() {
			a.fwPush(fwDialog{Title: "程序信息", Width: 580, Cancel: "关闭", Body: func(c *ui.Context) {
				fwPanel(c, func() {
					trafficKV(c, "进程", process)
					trafficKV(c, "程序路径", d.pathText)
					trafficKV(c, "本地地址", d.bindText)
				})
			}})
		}).Shrink(0), "查看进程、完整路径和本地地址")
	})
	targetCount := 0
	for _, ad := range d.adapters {
		if d.hasBoundAddress(ad) {
			targetCount++
		}
	}
	ui.Row(c).AlignItems(ui.Center).Wrap().Gap(8).Children(func() {
		fwSectionTitle(c, "外部访问权限")
		ui.Spacer(c).Grow(1)
		bw := fwButtonWidth("全部设为仅本机", "全部保持原值")
		nsTooltip(c, button(c, "全部设为仅本机", bw, func() {
			for _, ad := range d.adapters {
				if !d.hasBoundAddress(ad) {
					continue
				}
				r := d.ensureQuickRow(ad)
				r.mode, r.selected = "仅本机", true
			}
			d.errText = ""
		}).Label("全部设为仅本机").Shrink(0).Disabled(locked || targetCount == 0), "阻止从当前外部接口访问，保留本机回环")
		button(c, "全部保持原值", bw, func() {
			for _, ad := range d.adapters {
				r := d.ensureQuickRow(ad)
				r.mode, r.remoteText, r.selected = "保持原值", "", false
				r.remoteTouched = false
			}
			d.onlySelected = false
			d.errText = ""
		}).Label("全部保持原值").Shrink(0).Disabled(locked)
	})
	noLoop, invalidSource := false, false
	ui.Column(c).Shrink(0).Radius(cardRadius).Clip().Background(colSurface).Border(1, colBorderSoft).Children(func() {
		ui.Row(c).Padding(7, 14).Gap(10).AlignItems(ui.Center).Background(colSurfaceSubtle).Children(func() {
			ui.Text(c, "网卡").FontSize(hintSize).TextColor(colLabel).Grow(1).MinWidth(0)
			fwText(c, "当前状态", 112, false)
			fwText(c, "调整为", quickModeWidth, false)
		})
		for i, ad := range d.adapters {
			if live, ok := trafficAdapterByGUID(liveAdapters, ad.GUID); ok && !portAdapterChanged(ad, liveAdapters) {
				ad = live
			}
			r := d.ensureQuickRow(ad)
			displayName := fwAdapterDisplayName(ad, d.adapters)
			available := d.hasBoundAddress(ad)
			if i > 0 {
				ui.Box(c).Height(1).Background(colBorderSoft)
			}
			ui.Column(c.Key(trafficNormGUID(ad.GUID))).Padding(8, 14).Gap(6).Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					if d.onlySelected {
						if ui.Checkbox(c, &r.selected, "").Label("选择网卡 " + displayName).Disabled(locked || !available || r.mode != "保持原值").Changed() {
							d.errText = ""
						}
					}
					name := strings.TrimPrefix(displayName, "VMware Network Adapter ")
					nsTooltip(c, ui.Text(c, name).Grow(1).MinWidth(0).FontSize(bodySize).FontWeight(weightMedium).TextColor(colText).SingleLine().Ellipsis("…"), ad.Name+"\n"+ad.GUID)
					ui.Box(c).Width(112).Shrink(0).Center().Children(func() {
						nv := a.trafficNICCached(*d.source, ad, liveAdapters, s.traffic.portsMissing)
						status, tone := trafficNICLabel(*d.source, nv)
						text := ui.Text(c, status).FontSize(hintSize).TextColor(trafficToneFG(tone)).MaxWidth(112).TextAlign(ui.Center).Wrap()
						if status != portPlaceholder {
							nsTooltip(c, text, trafficNICTooltip(*d.source, nv, ad))
						}
					})
					value := trafficQuickModeLabels[slices.Index(trafficQuickModeOptions, r.mode)]
					implicitBlock := d.onlySelected && available && !r.selected && r.mode == "保持原值"
					if implicitBlock {
						value = portRuleDeny
					}
					sel := ui.Select(c, &value, trafficQuickModeLabels).Width(quickModeWidth).Height(rowH).Shrink(0).FontSize(bodySize).Label("目标权限 " + displayName).Disabled(locked || !available)
					if sel.Changed() {
						r.mode = trafficQuickModeOptions[slices.Index(trafficQuickModeLabels, value)]
						r.selected = implicitBlock || r.mode != "保持原值"
						r.remoteTouched = false
						d.errText = ""
					}
					if available && r.mode != "恢复默认" {
						nsTooltip(c, sel, a.quickTargetSummary(d, ad, r))
					} else if !available {
						nsTooltip(c, sel, "该网卡没有已核实的外部绑定。")
					}
				})
				if quickNeedsSources(r.mode) {
					editing := false
					ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
						fwCaption(c, "允许来源")
						field := monoField(c, &r.remoteText, 0).Grow(1).MinWidth(0).Disabled(locked).
							Placeholder("例如 192.168.2.0/24，多个用逗号分隔").Label("允许来源 IP 或网段 " + displayName)
						editing = field.Focused() && !field.Submitted()
						r.remoteTouched = r.remoteTouched || field.Focused() || field.Changed() || field.Submitted()
						if field.Changed() {
							d.errText = ""
						}
					})
					if msg := d.remoteProblem(ad, r); msg != "" {
						invalidSource = true
						if r.remoteTouched && !editing {
							ui.Text(c, msg).FontSize(hintSize).TextColor(colDanger).Wrap()
						} else {
							fwCaption(c, "输入有效的 IP 或网段后即可预览。")
						}
					} else {
						fwCaption(c, a.quickTargetSummary(d, ad, r))
					}
				} else if r.mode == "恢复默认" {
					if d.resetFrame == nil {
						d.resetFrame = make(map[string]quickResetSelection)
					}
					fwCaption(c, a.quickTargetSummary(d, ad, r))
				}
				if r.mode == "仅本机" && !d.quickHasLoopbackBinding() {
					noLoop = true
				}
			})
		}
	})
	if targetCount > 1 {
		if ui.Checkbox(c, &d.onlySelected, "拦截来自未勾选网卡的访问").FontSize(bodySize - 1).Disabled(locked).Changed() {
			d.errText = ""
		}
		if d.onlySelected {
			fwChangeBanner(c, "勾选要保留的网卡。未勾选的网卡将禁止外部访问。", colWarnBg, colWarnBorder, colWarn)
		}
	}
	if noLoop {
		fwChangeBanner(c, "未检测到单独的回环监听，请确认程序支持本机访问。", colWarnBg, colWarnBorder, colWarn)
	}
	if len(d.passthrough) > 0 {
		fwPanel(c, func() {
			fwCaption(c, fmt.Sprintf("已保留高级编辑器传来的 %d 项扩展条件，将一并预览。", len(d.passthrough)))
			ui.Row(c).Children(func() {
				button(c, "移除这 "+strconv.Itoa(len(d.passthrough))+" 项扩展步骤", 0, func() { d.passthrough = nil; d.passthroughSig = "" }).Disabled(locked)
			})
		})
	}
	d.previewBlocker, d.advancedBlocker = d.quickButtonProblems(a)
	if fwDraftReadMessage(d.errText) {
		// 进程复核期间可能恰逢策略刷新。等待状态只跟随本帧读数。
		d.errText = ""
	}
	d.dlg.Error = d.errText
	if fwDraftReadMessage(d.previewBlocker) {
		d.dlg.Error = d.previewBlocker
	} else if d.previewBlocker == quickNoIntent {
		fwCaption(c, d.previewBlocker)
	} else if d.previewBlocker == "" && d.advancedBlocker != "" {
		fwCaption(c, d.advancedBlocker)
	} else if d.checking {
		fwCaption(c, d.previewBlocker)
	} else if !invalidSource && d.errText == "" {
		d.dlg.Error = d.previewBlocker
	}
}

func (d *trafficQuickDraft) ensureQuickRow(ad fw.Adapter) *trafficQuickRow {
	guid := trafficNormGUID(ad.GUID)
	r, ok := d.rows[guid]
	if !ok || r == nil {
		r = &trafficQuickRow{mode: "保持原值"}
		d.rows[guid] = r
	}
	if !quickRowModeValid(r.mode) {
		r.mode = "保持原值"
	}
	return r
}

func (d *trafficQuickDraft) quickHasLoopbackBinding() bool {
	for _, f := range d.origin {
		if f.LocalAddr != "" {
			if ip, err := netip.ParseAddr(trafficStripZone(f.LocalAddr)); err == nil && ip.IsLoopback() {
				return true
			}
		}
	}
	return false
}

func (a *App) quickTargetSummary(d *trafficQuickDraft, ad fw.Adapter, r *trafficQuickRow) string {
	switch r.mode {
	case "保持原值", "":
		if d.onlySelected && !r.selected {
			return "未勾选，预览将列出该网卡的阻止规则。"
		}
		return "保持原值（预览时跳过此行）"
	case "允许":
		return "允许此网卡访问目标端口（不限制来源 IP）"
	case "阻止":
		return "阻止此网卡入站访问目标端口"
	case "仅本机":
		return "阻止经此接口访问，保留本机回环。"
	case quickAddSources:
		return "允许填写的来源访问，保留其他来源的现有权限。"
	case quickOnlySources:
		return "仅允许填写的来源访问，其他来源将被阻止。"
	case "恢复默认":
		return a.quickResetMatches(d, ad).summary()
	}
	return r.mode
}

func validateQuickRemote(raw string) (normalized string, errText string) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", "请填写允许访问的 IP 或网段。"
	}
	if t == fw.Any {
		return "", "如需允许任意来源，请选择「" + portRuleAllow + "」。"
	}
	ranges, err := fw.ParseAddresses(t)
	if err != nil {
		return "", "地址格式无效：" + err.Error()
	}
	if len(ranges) == 0 {
		return "", "请至少填写一个有效的 IP 或网段"
	}
	parts := make([]string, 0, len(ranges))
	for _, r := range ranges {
		parts = append(parts, r.Text)
	}
	return strings.Join(parts, ","), ""
}

func trafficIPFamilyOf(addr string) string {
	a, err := netip.ParseAddr(trafficStripZone(addr))
	if err != nil {
		return ""
	}
	if a.Is4() {
		return fw.IPv4
	}
	return fw.IPv6
}

func sortStringsLocal(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func trafficRemoteAllLoopback(raw string) bool {
	ranges, err := fw.ParseAddresses(raw)
	if err != nil || len(ranges) == 0 {
		return false
	}
	for _, r := range ranges {
		if !r.First.IsLoopback() || !r.Last.IsLoopback() {
			return false
		}
	}
	return true
}
