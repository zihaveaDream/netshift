package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

type fwRuleDraftSeed struct {
	stepIdx int
	before  *fw.Rule
	draft   fw.Rule
	kind    string
}

// 基本设置和高级设置共享同一份草稿。仅从端口快捷配置进入时保留返回入口。
type fwRuleEditorState struct {
	baseReq      fw.Request
	policyVer    string
	tagVer       string
	seeds        []fwRuleDraftSeed // 创建后不增删，保证结构体字段指针稳定
	advanced     bool
	fromQuick    bool
	showSeeds    bool
	section      int
	showSplit    bool
	wholeProgram bool

	dirLabel       string
	actionLabel    string
	protoLabel     string
	ifaceTypeLabel string
	protoCustom    string

	programAny     bool
	programText    string
	serviceAny     bool
	serviceText    string
	localAny       bool
	localAddrText  string
	remoteAny      bool
	remoteAddrText string

	localPortAny   bool
	localPortText  string
	remotePortAny  bool
	remotePortText string
	icmpAny        bool
	icmpText       string

	tagSel      map[string]bool
	customTags  []string
	newTagText  string
	origTagList []fw.Tag
	tagError    string

	riskAck       bool
	riskScope     string
	originalScope fwEditorScope
	blocker       string
	psCheckNote   string
	errText       string
	errFields     map[string]string
	splitSummary  string
	previewSteps  []fw.Step
	previewWarns  []string

	initialSig string
}

func (a *App) fwOpenEditor(req fw.Request) {
	a.fwOpenRuleDraft(req, false)
}

func (a *App) fwOpenEditorFromQuick(req fw.Request) {
	parent := a.fwTop()
	if parent == nil || parent.quick == nil || len(req.Origin) == 0 || len(req.Steps) == 0 {
		a.fwNotice("请从原端口快捷配置中选择要调整的权限。")
		return
	}
	// 未改动快捷条件时，恢复拆分前的组合字段及局部输入。继续编辑使用独立副本，
	// 即使放弃本次编辑，也不会污染上一次返回到快捷配置的草稿。
	if saved := parent.quick.editor; saved != nil && saved.policyVer == req.PolicyVersion &&
		saved.tagVer == req.TagVersion && saved.wholeProgram == req.WholeProgram &&
		reflect.DeepEqual(saved.baseReq.Origin, req.Origin) && reflect.DeepEqual(saved.previewSteps, req.Steps) {
		ed := *saved
		ed.seeds = slices.Clone(saved.seeds)
		for i := range ed.seeds {
			ed.seeds[i].draft = fw.CloneRule(ed.seeds[i].draft)
		}
		ed.tagSel = maps.Clone(saved.tagSel)
		ed.customTags = slices.Clone(saved.customTags)
		ed.advanced = true
		ed.initialSig = ed.signature()
		a.fwPushRuleEditor(&ed)
		return
	}
	a.fwOpenRuleDraft(req, true)
}

func (a *App) fwOpenRuleDraft(req fw.Request, fromQuick bool) {
	if len(req.Steps) == 0 {
		if req.Kind != "" && req.Kind != fw.Create || len(req.Origin) != 0 {
			a.fwNotice("来源缺少可编辑的规则条件，请返回原配置。")
			return
		}
		draft := fw.Rule{
			Name: "NetShift 规则", Direction: fw.Inbound, Action: fw.Allow, Protocol: fw.TCP,
			Program: fw.Any, Service: fw.Any,
			LocalAddr: fw.Any, RemoteAddr: fw.Any, LocalPort: fw.Any, RemotePort: fw.Any,
			Interfaces: []string{fw.Any}, Profiles: []string{fw.Any}, InterfaceType: fw.Any,
			Enabled: true, Persistent: true,
			ID: fw.RuleID{Device: a.fw.policy.Device, Source: fw.OriginNetShift, Store: "PersistentStore"},
		}
		req.Steps = []fw.Step{{Kind: fw.Create, After: &draft}}
		if req.Kind == "" {
			req.Kind = fw.Create
		}
	}

	ed := &fwRuleEditorState{
		baseReq:      req,
		fromQuick:    fromQuick,
		advanced:     fromQuick,
		policyVer:    req.PolicyVersion,
		tagVer:       req.TagVersion,
		wholeProgram: req.WholeProgram,
		tagSel:       map[string]bool{},
		errFields:    map[string]string{},
	}
	if ed.policyVer == "" {
		ed.policyVer = a.fw.policy.Version
	}
	if ed.tagVer == "" {
		ed.tagVer = a.fw.tags.Version
	}
	for i, st := range req.Steps {
		if st.Kind != fw.Create && st.Kind != fw.Edit {
			// 伴随删除、恢复默认和启停等意图只透传，绝不从 Before 猜测编辑目标。
			continue
		}
		if st.After == nil || st.Kind == fw.Create && st.Before != nil || st.Kind == fw.Edit && st.Before == nil {
			a.fwNotice("规则草稿缺少明确的原对象或目标条件，请返回原配置。")
			return
		}
		if st.Kind == fw.Edit && !st.Before.Writable {
			a.fwDetails("原规则不可编辑", st.Before.ReadOnlyReason+"\n\n可在详情中选择「另存为新草稿」，不覆盖原件。")
			return
		}
		seed := fwRuleDraftSeed{
			stepIdx: i,
			draft:   fw.CloneRule(*st.After),
			kind:    st.Kind,
		}
		if st.Before != nil {
			b := fw.CloneRule(*st.Before)
			seed.before = &b
		}
		ed.seeds = append(ed.seeds, seed)
	}
	if len(ed.seeds) == 0 {
		a.fwNotice("恢复默认、删除或启停操作请直接在原配置中预览。")
		return
	}

	// 初始化主草稿的 UI 字段（之后不再从 draft 反向覆盖标签字段，保证用户点击不被覆盖）。
	r0 := &ed.seeds[0].draft
	ed.dirLabel = fwRuleDirLabel(r0.Direction)
	if r0.Direction != fw.Inbound && r0.Direction != fw.Outbound && r0.Direction != fw.Both {
		ed.dirLabel = "入站"
	}
	ed.actionLabel = fwRuleActionLabel(r0.Action)
	ed.protoLabel, ed.protoCustom = fwEditorProtoLabelInit(r0.Protocol)
	ed.ifaceTypeLabel = fwIfaceTypeLabelToUI(r0.InterfaceType)

	ed.programAny = normalizeAnyUIText(r0.Program) == fw.Any
	if !ed.programAny {
		ed.programText = r0.Program
	}
	ed.serviceAny = normalizeAnyUIText(r0.Service) == fw.Any
	if !ed.serviceAny {
		ed.serviceText = r0.Service
	}
	ed.localAny = normalizeAnyUIText(r0.LocalAddr) == fw.Any
	if !ed.localAny {
		ed.localAddrText = r0.LocalAddr
	}
	ed.remoteAny = normalizeAnyUIText(r0.RemoteAddr) == fw.Any
	if !ed.remoteAny {
		ed.remoteAddrText = r0.RemoteAddr
	}
	ed.localPortAny = normalizeAnyUIText(r0.LocalPort) == fw.Any
	if !ed.localPortAny {
		ed.localPortText = r0.LocalPort
	}
	ed.remotePortAny = normalizeAnyUIText(r0.RemotePort) == fw.Any
	if !ed.remotePortAny {
		ed.remotePortText = r0.RemotePort
	}
	ed.icmpAny = r0.ICMP == fw.Any || r0.ICMP == ""
	if !ed.icmpAny {
		ed.icmpText = r0.ICMP
	}
	for _, tg := range a.fw.tags.Tags {
		ed.tagSel[tg.Name] = false
	}
	seed := ed.seeds[0]
	if seed.before != nil {
		ed.origTagList = slices.Clone(a.fw.tags.ByInstance[seed.before.Key()])
	}
	selected := ed.origTagList
	if st := req.Steps[seed.stepIdx]; st.ChangeTags {
		ed.origTagList = slices.Clone(st.TagsBefore)
		selected = st.TagsAfter
	}
	for _, tg := range selected {
		if _, known := ed.tagSel[tg.Name]; !known {
			ed.customTags = append(ed.customTags, tg.Name)
		}
		ed.tagSel[tg.Name] = true
	}

	// 首次同步，让 draft 与 UI 输入框初值完全一致。
	ed.freezeScope()
	ed.syncFromUI(a.fw.policy)
	ed.initialSig = ed.signature()
	a.fwPushRuleEditor(ed)
}

func (a *App) fwPushRuleEditor(ed *fwRuleEditorState) {
	req := ed.baseReq
	title := req.Title
	if ed.fromQuick {
		title = "编辑端口规则"
	} else if len(req.Origin) > 0 {
		title = "按连接配置规则"
	} else if title == "" {
		if req.Kind == fw.Edit {
			title = "编辑防火墙规则"
		} else {
			title = "新增防火墙规则"
		}
	}
	a.fw.rules.editor = ed
	var d *fwDialog
	d = a.fwPush(fwDialog{
		Title: title, Width: 700, Drawer: true,
		Cancel: "取消",
		Dirty: func() bool {
			return ed.signature() != ed.initialSig
		},
		Locked: func() bool { return a.fw.writing },
		Body: func(c *ui.Context) {
			a.fwRuleEditorBody(c, ed)
			if fwDraftReadMessage(ed.errText) {
				ed.errText = ""
			}
			d.Error = firstNonEmptyUI(ed.previewProblem(), ed.errText)
		},
		Confirm: func(c *ui.Context) {
			if ed.riskScope != "" {
				ui.Checkbox(c, &ed.riskAck, "我已了解扩大作用范围的风险，继续预览").FontSize(bodySize).TextColor(colWarn).Shrink(0)
			}
		},
		Actions: func(c *ui.Context) {
			bw := fwButtonWidth("返回快捷配置", "生成变更预览")
			if ed.fromQuick {
				button(c, "返回快捷配置", bw, func() { a.fwEditorReturnToQuick(ed) }).Disabled(a.fw.writing || ed.previewDisabled() && ed.signature() != ed.initialSig)
			}
			preview := primaryButton(c, "生成变更预览", bw, func() {
				a.fwRuleEditorPreview(ed)
			}).Disabled(ed.previewDisabled() || a.fw.writing)
			if problem := ed.previewProblem(); problem != "" {
				nsTooltip(c, preview, problem)
			}
		},
	})
	d.OnClose = func() {
		if a.fw.rules.editor == ed {
			a.fw.rules.editor = nil
		}
	}
}

func fwEditorProtoLabelInit(p string) (string, string) {
	switch p {
	case fw.TCP:
		return "TCP", ""
	case fw.UDP:
		return "UDP", ""
	case fw.TCPUDP:
		return "TCP 和 UDP", ""
	case fw.ICMPv4:
		return "ICMPv4", ""
	case fw.ICMPv6:
		return "ICMPv6", ""
	case fw.Any:
		return "任意协议", ""
	case "":
		return "协议未读取", ""
	default:
		return "自定义协议（保留）", p
	}
}

func normalizeAnyUIText(s string) string {
	t := strings.TrimSpace(s)
	if t == fw.Any || strings.EqualFold(t, "Any") {
		return fw.Any
	}
	return t
}

func fwIfaceTypeLabelToUI(t string) string {
	switch t {
	case fw.RuleIfaceWired:
		return "有线网络"
	case fw.RuleIfaceWireless:
		return "无线网络"
	case fw.RuleIfaceRemoteAccess:
		return "远程访问"
	default:
		return "全部类型"
	}
}

func fwIfaceTypeFromUI(s string) string {
	switch s {
	case "有线网络":
		return fw.RuleIfaceWired
	case "无线网络":
		return fw.RuleIfaceWireless
	case "远程访问":
		return fw.RuleIfaceRemoteAccess
	}
	return fw.Any
}

func (ed *fwRuleEditorState) primary() *fw.Rule { return &ed.seeds[0].draft }

func (ed *fwRuleEditorState) syncFromUI(policy fw.Policy) {
	r := ed.primary()
	r.Direction = fw.Inbound
	if ed.dirLabel == "出站" {
		r.Direction = fw.Outbound
	} else if ed.dirLabel == "双向" {
		r.Direction = fw.Both
	}
	switch ed.actionLabel {
	case "阻止":
		r.Action = fw.Block
	default:
		r.Action = fw.Allow
	}
	switch ed.protoLabel {
	case "TCP":
		r.Protocol = fw.TCP
	case "UDP":
		r.Protocol = fw.UDP
	case "TCP 和 UDP":
		r.Protocol = fw.TCPUDP
	case "ICMPv4":
		r.Protocol = fw.ICMPv4
	case "ICMPv6":
		r.Protocol = fw.ICMPv6
	case "任意协议":
		r.Protocol = fw.Any
	default:
		r.Protocol = ed.protoCustom
	}

	if ed.programAny {
		r.Program = fw.Any
	} else {
		r.Program = strings.TrimSpace(ed.programText)
	}
	if ed.serviceAny {
		r.Service = fw.Any
	} else {
		r.Service = strings.TrimSpace(ed.serviceText)
	}
	if ed.localAny {
		r.LocalAddr = fw.Any
	} else {
		r.LocalAddr = strings.TrimSpace(ed.localAddrText)
	}
	if ed.remoteAny {
		r.RemoteAddr = fw.Any
	} else {
		r.RemoteAddr = strings.TrimSpace(ed.remoteAddrText)
	}
	if ed.localPortAny {
		r.LocalPort = fw.Any
	} else {
		r.LocalPort = strings.TrimSpace(ed.localPortText)
	}
	if ed.remotePortAny {
		r.RemotePort = fw.Any
	} else {
		r.RemotePort = strings.TrimSpace(ed.remotePortText)
	}
	if ed.icmpAny {
		r.ICMP = fw.Any
	} else {
		r.ICMP = strings.TrimSpace(ed.icmpText)
	}
	r.InterfaceType = fwIfaceTypeFromUI(ed.ifaceTypeLabel)
	if r.InterfaceType == "" {
		r.InterfaceType = fw.Any
	}
	if r.ID.Device == "" {
		r.ID.Device = policy.Device
	}
	if r.ID.Store == "" {
		r.ID.Store = "PersistentStore"
	}
}

func (ed *fwRuleEditorState) signature() string {
	// 只记录能被用户编辑的值，原始输入也单独保留。未导出的 seed 字段不会进入 JSON。
	drafts := make([]fw.Rule, len(ed.seeds))
	for i := range ed.seeds {
		drafts[i] = ed.seeds[i].draft
		// 首次加载补齐设备标识属于后台读数，不是用户编辑。
		drafts[i].ID.Device = ""
	}
	payload := struct {
		Drafts []fw.Rule
		Text   []string
		Flags  []bool
		Tags   []string
	}{
		Drafts: drafts,
		Text: []string{ed.dirLabel, ed.actionLabel, ed.protoLabel, ed.protoCustom, ed.ifaceTypeLabel,
			ed.programText, ed.serviceText, ed.localAddrText, ed.remoteAddrText,
			ed.localPortText, ed.remotePortText, ed.icmpText, ed.newTagText},
		Flags: []bool{ed.programAny, ed.serviceAny, ed.localAny, ed.remoteAny,
			ed.localPortAny, ed.remotePortAny, ed.icmpAny, ed.wholeProgram, ed.riskAck},
		Tags: ed.currentSelectedTagsOnly(),
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return fmt.Sprintf("%#v", payload)
	}
	return string(b)
}

func (ed *fwRuleEditorState) currentSelectedTagsOnly() []string {
	var names []string
	for name, on := range ed.tagSel {
		if on {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func (ed *fwRuleEditorState) selectedTags(idx fw.TagIndex) []fw.Tag {
	names := ed.currentSelectedTagsOnly()
	byLower := map[string]fw.Tag{}
	if i := ed.seeds[0].stepIdx; i < len(ed.baseReq.Steps) {
		for _, t := range ed.baseReq.Steps[i].TagsAfter {
			byLower[strings.ToLower(t.Name)] = t
		}
	}
	for _, t := range idx.Tags {
		byLower[strings.ToLower(t.Name)] = t
	}
	var out []fw.Tag
	for _, n := range names {
		if t, ok := byLower[strings.ToLower(n)]; ok {
			out = append(out, t)
		} else {
			out = append(out, fw.Tag{Name: n, Color: "#4F6BED"})
		}
	}
	return out
}

func (ed *fwRuleEditorState) previewDisabled() bool {
	return ed.previewProblem() != ""
}

func (ed *fwRuleEditorState) previewProblem() string {
	switch {
	case ed.blocker != "":
		return ed.blocker
	case len(ed.errFields) != 0:
		return ed.firstErrorSummary()
	case ed.tagError != "":
		return ed.tagError
	case strings.TrimSpace(ed.newTagText) != "":
		return "请先添加或清空尚未提交的标签名称。"
	case ed.riskScope != "" && !ed.riskAck:
		return "调整会扩大作用范围，请先确认影响或收窄条件。"
	case len(ed.previewSteps) == 0:
		return "没有可提交的规则步骤。"
	}
	return ""
}

func (a *App) fwRuleEditorBody(c *ui.Context, ed *fwRuleEditorState) {
	// 先同步并计算本轮校验与拆分预览，让错误与禁用状态在当前帧一致显示。
	a.fwEditorComputeValidation(ed)

	ui.Column(c).Gap(8).Children(func() {
		ui.Row(c).Gap(12).Wrap().AlignItems(ui.Center).Children(func() {
			mode := 0
			if ed.advanced {
				mode = 1
			}
			ui.Segmented(c, &mode, "基本设置", "高级设置")
			ed.advanced = mode == 1
			ui.Spacer(c).Grow(1)
			nsAction(c, "split", boolOnOff(ed.showSplit, "收起拆分影响", "预览拆分影响"), func() {
				a.fwEditorComputeValidation(ed)
				ed.showSplit = !ed.showSplit
			}).Disabled(ed.splitSummary == "")
		})
		if len(ed.baseReq.Origin) > 0 {
			f := ed.baseReq.Origin[0]
			origin := fmt.Sprintf("%s %d    %s", f.Protocol, ruleServicePort(f, f.Direction), firstNonEmptyUI(f.Process.Name, f.Process.App, "应用程序"))
			ui.Text(c, "来源："+origin).FontSize(hintSize).FontFeatures("tnum").TextColor(colLabel).Wrap()
		}
		if len(ed.baseReq.Steps) > 1 {
			fwMoreButton(c, fmt.Sprintf("一并预览的其他 %d 项", len(ed.baseReq.Steps)-1), &ed.showSeeds)
			if ed.showSeeds {
				fwPanel(c, func() {
					for i, st := range ed.baseReq.Steps {
						if i == ed.seeds[0].stepIdx {
							continue
						}
						r := st.After
						if r == nil {
							r = st.Before
						}
						if r != nil {
							fwFormLine(c, fmt.Sprintf("第 %d 项", i+1), firstNonEmptyUI(st.Reason, r.Name)+"\n"+fwRuleDirLabel(r.Direction)+" "+fwRuleProtocolText(*r)+" "+fwRulePortsSummary(*r))
						}
					}
				})
			}
		}

		for _, warning := range ed.baseReq.Warnings {
			fwCaption(c, warning)
		}

		if !ed.advanced {
			fwPanel(c, func() { a.fwEditorQuickFields(c, ed) })
		} else {
			a.fwEditorAdvancedFields(c, ed)
		}
		if ed.splitSummary != "" && (ed.showSplit || len(ed.previewSteps) > 1) {
			title, rest, _ := strings.Cut(ed.splitSummary, "\n")
			fwCaption(c, title)
			if ed.showSplit && rest != "" {
				fwPanel(c, func() { fwCaption(c, rest) })
			}
		}
	})
}

func (ed *fwRuleEditorState) firstErrorSummary() string {
	order := []string{"name", "dir", "action", "proto", "ports", "lport", "rport", "laddr", "raddr", "icmp", "prog", "svc", "iface", "iftype", "prof", "tags", "general"}
	for _, k := range order {
		if msg, ok := ed.errFields[k]; ok {
			return msg
		}
	}
	for _, msg := range ed.errFields {
		return msg
	}
	return ""
}

func fwFieldErrText(c *ui.Context, ed *fwRuleEditorState, key string) {
	if msg, ok := ed.errFields[key]; ok {
		ui.Text(c, msg).FontSize(hintSize).TextColor(colDanger).Wrap()
	}
}

func (a *App) fwEditorQuickFields(c *ui.Context, ed *fwRuleEditorState) {
	r := ed.primary()
	// 1. 名称、动作、方向与状态
	fwFormRow(c, "名称（必填）", 104, func() {
		textField(c, &r.Name, 0).Grow(1).MinWidth(150).Label("规则名称")
	})
	fwFieldErrText(c, ed, "name")
	fwFormRow(c, "方向 / 动作", 104, func() {
		ui.Select(c, &ed.dirLabel, []string{"入站", "出站", "双向"}).Width(110)
		ui.Select(c, &ed.actionLabel, []string{"允许", "阻止"}).Width(100)
		ui.Checkbox(c, &r.Enabled, "启用").FontSize(bodySize)
	})
	fwFieldErrText(c, ed, "dir")
	fwFieldErrText(c, ed, "action")

	// 协议与端口（与高级设置共用字段）
	fwFormRow(c, "协议", 104, func() {
		opts := []string{"TCP", "UDP"}
		if ed.protoLabel != "TCP" && ed.protoLabel != "UDP" {
			opts = append(opts, ed.protoLabel)
		}
		ui.Select(c, &ed.protoLabel, opts).Width(180).Label("规则协议")
	})
	fwFieldErrText(c, ed, "proto")

	fwFormRow(c, "本地端口", 104, func() {
		ui.Checkbox(c, &ed.localPortAny, "任意").FontSize(bodySize)
		monoField(c, &ed.localPortText, 0).MinWidth(150).Grow(1).Disabled(ed.localPortAny).Placeholder("例如 20128,4000-4010").Label("规则本地端口")
	})
	fwFieldErrText(c, ed, "lport")
	fwFormRow(c, "远端端口", 104, func() {
		ui.Checkbox(c, &ed.remotePortAny, "任意").FontSize(bodySize)
		monoField(c, &ed.remotePortText, 0).MinWidth(150).Grow(1).Disabled(ed.remotePortAny).Placeholder("1–65535 或区间").Label("规则远端端口")
	})
	fwFieldErrText(c, ed, "rport")

	// 程序与描述
	fwFormRow(c, "程序路径", 104, func() {
		ui.Checkbox(c, &ed.programAny, "全部程序").FontSize(bodySize)
		nsTooltip(c, textField(c, &ed.programText, 0).MinWidth(180).Grow(1).Disabled(ed.programAny).Placeholder("完整程序路径"), ed.programText)
	})
	fwFieldErrText(c, ed, "prog")
	fwFormRow(c, "描述", 104, func() {
		textField(c, &r.Description, 0).MinWidth(150).Grow(1).Placeholder("可选")
	})

	// 保留高级设置中的条件和标签。
	advItems := []string{}
	if !ed.localAny {
		val := ed.localAddrText
		if val == "" {
			val = "（尚未填写，待校验）"
		}
		advItems = append(advItems, "本地地址限制："+val)
	}
	if !ed.remoteAny {
		val := ed.remoteAddrText
		if val == "" {
			val = "（尚未填写，待校验）"
		}
		advItems = append(advItems, "远端地址限制："+val)
	}
	if ed.serviceText != "" && !ed.serviceAny {
		advItems = append(advItems, "服务："+ed.serviceText)
	}
	if len(r.Interfaces) > 0 && !(len(r.Interfaces) == 1 && r.Interfaces[0] == fw.Any) {
		advItems = append(advItems, "指定网卡："+fwRuleIfaceSummary(*r, a.fw.policy.Adapters))
	}
	if fwRuleProfilesText(r.Profiles) != "全部配置文件" {
		advItems = append(advItems, "配置文件："+fwRuleProfilesText(r.Profiles))
	}
	if r.InterfaceType != "" && r.InterfaceType != fw.Any {
		advItems = append(advItems, "网卡类型："+fwRuleIfaceTypeLabel(r.InterfaceType))
	}
	if names := ed.currentSelectedTagsOnly(); len(names) > 0 {
		advItems = append(advItems, "本地标签："+strings.Join(names, "、"))
	}
	if len(advItems) > 0 {
		fwSectionTitle(c, "已保留的高级设置")
		for _, text := range advItems {
			ui.Text(c, text).FontSize(hintSize).FontFeatures("tnum").TextColor(colLabel).Wrap()
		}
	}
}

func (a *App) fwEditorAdvancedFields(c *ui.Context, ed *fwRuleEditorState) {
	policy := a.fw.policy
	r := ed.primary()

	ui.Row(c).Children(func() {
		ui.Segmented(c, &ed.section, "基本条件", "地址与端口", "网卡与网络", "本地标签")
	})
	fwPanel(c, func() {
		switch ed.section {
		case 0:
			fwFormRow(c, "名称（必填）", 108, func() {
				textField(c, &r.Name, 0).Grow(1).MinWidth(150).Label("规则名称")
				ui.Checkbox(c, &r.Enabled, "启用").FontSize(bodySize)
			})
			fwFieldErrText(c, ed, "name")
			// 重名提示：展示同名来源与差异，不阻止创建独立对象。
			var dupNotes []string
			for _, other := range policy.Rules {
				if before := ed.seeds[0].before; before != nil && before.Key() == other.Key() {
					continue
				}
				if strings.EqualFold(other.Name, strings.TrimSpace(r.Name)) && strings.TrimSpace(r.Name) != "" {
					if len(dupNotes) < 3 {
						dupNotes = append(dupNotes, fmt.Sprintf("%s（%s    %s    端口 %s）", other.Origin, fwRuleDirLabel(other.Direction), other.Protocol, other.LocalPort))
					}
				}
			}
			if len(dupNotes) > 0 {
				fwCaption(c, "已有同名规则："+strings.Join(dupNotes, "；"))
			}
			fwFormRow(c, "描述", 108, func() { textField(c, &r.Description, 0).Grow(1).MinWidth(150).Placeholder("可选") })

			fwFormRow(c, "方向与动作", 108, func() {
				ui.Select(c, &ed.dirLabel, []string{"入站", "出站", "双向"}).Width(140)
				ui.Select(c, &ed.actionLabel, []string{"允许", "阻止"}).Width(140)
			})
			fwFieldErrText(c, ed, "dir")
			fwFieldErrText(c, ed, "action")
			if ed.dirLabel == "双向" {
				fwCaption(c, "双向将拆分为入站和出站两条规则。")
			}
			fwFormRow(c, "程序", 108, func() {
				ui.Checkbox(c, &ed.programAny, "全部程序").FontSize(bodySize)
				nsTooltip(c, textField(c, &ed.programText, 0).MinWidth(180).Grow(1).Disabled(ed.programAny).Placeholder("完整程序路径"), ed.programText)
			})
			fwFieldErrText(c, ed, "prog")
			fwFormRow(c, "服务短名", 108, func() {
				ui.Checkbox(c, &ed.serviceAny, "全部服务").FontSize(bodySize)
				textField(c, &ed.serviceText, 0).Grow(1).MinWidth(150).Disabled(ed.serviceAny).Placeholder("例如 Spooler")
				button(c, "校验", 0, func() {
					p := fw.Any
					if !ed.programAny {
						p = strings.TrimSpace(ed.programText)
					}
					s := fw.Any
					if !ed.serviceAny {
						s = strings.TrimSpace(ed.serviceText)
					}
					err := fw.ValidateProgramService(p, s)
					if err != nil {
						ed.psCheckNote = err.Error()
					} else {
						svcInfo := fw.ServiceSummary(s)
						if svcInfo != "" {
							ed.psCheckNote = "校验通过。" + svcInfo
						} else {
							ed.psCheckNote = "程序路径与服务条件格式校验通过"
						}
					}
				})
			})
			fwFieldErrText(c, ed, "svc")
			if ed.psCheckNote != "" {
				fwCaption(c, ed.psCheckNote)
			}

			// 协议与 ICMP
			fwFormRow(c, "协议", 108, func() {
				opts := []string{"TCP", "UDP", "TCP 和 UDP", "ICMPv4", "ICMPv6", "任意协议"}
				if ed.protoLabel == "自定义协议（保留）" || ed.protoLabel == "协议未读取" {
					opts = append(opts, ed.protoLabel)
				}
				ui.Select(c, &ed.protoLabel, opts).Width(190).Label("规则协议")
			})
			fwFieldErrText(c, ed, "proto")
			if r.Protocol == fw.ICMPv4 || r.Protocol == fw.ICMPv6 {
				fwFormRow(c, "ICMP 类型:代码", 108, func() {
					ui.Checkbox(c, &ed.icmpAny, "任意类型与代码").FontSize(bodySize)
					monoField(c, &ed.icmpText, 0).Grow(1).MinWidth(155).Disabled(ed.icmpAny).Placeholder("例如 8:*,3:0 或 8")
				})
				fwFieldErrText(c, ed, "icmp")
				fwCaption(c, "类型和代码的范围为 0–255，多项用英文逗号分隔。ICMPv4 使用 IPv4，ICMPv6 使用 IPv6。")
			}

		// 地址与端口
		case 1:
			fwCaption(c, "本地指这台电脑，远端指与它通信的设备。")
			fwFormRow(c, "本地地址", 108, func() {
				ui.Checkbox(c, &ed.localAny, "任意").FontSize(bodySize)
				monoField(c, &ed.localAddrText, 0).Grow(1).MinWidth(155).Disabled(ed.localAny).Placeholder("IP、网段或地址范围").Label("规则本地地址")
			})
			fwFieldErrText(c, ed, "laddr")
			fwFormRow(c, "本地端口", 108, func() {
				ui.Checkbox(c, &ed.localPortAny, "任意").FontSize(bodySize)
				monoField(c, &ed.localPortText, 0).Grow(1).MinWidth(155).Disabled(ed.localPortAny).Placeholder("例如 20128,4000-4010").Label("规则本地端口")
			})
			fwFieldErrText(c, ed, "lport")
			fwFormRow(c, "远端地址", 108, func() {
				ui.Checkbox(c, &ed.remoteAny, "任意").FontSize(bodySize)
				monoField(c, &ed.remoteAddrText, 0).Grow(1).MinWidth(155).Disabled(ed.remoteAny).Placeholder("入站来源地址 / 出站目的地址").Label("规则远端地址")
			})
			fwFieldErrText(c, ed, "raddr")
			fwFormRow(c, "远端端口", 108, func() {
				ui.Checkbox(c, &ed.remotePortAny, "任意").FontSize(bodySize)
				monoField(c, &ed.remotePortText, 0).Grow(1).MinWidth(155).Disabled(ed.remotePortAny).Placeholder("客户端临时源端口通常保持任意").Label("规则远端端口")
			})
			fwFieldErrText(c, ed, "rport")

			// 协议切换后残留端口需明确确认清除，绝不自动放宽或丢弃。
			if _, ok := ed.errFields["ports"]; ok {
				ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
					button(c, "确认清除端口条件（设为任意）", 0, func() {
						ed.localPortAny = true
						ed.localPortText = ""
						ed.remotePortAny = true
						ed.remotePortText = ""
						ed.primary().LocalPort = fw.Any
						ed.primary().RemotePort = fw.Any
					})
					fwFieldErrText(c, ed, "ports")
				})
			}

			// 地址规范化覆盖网段提示
			if !ed.localAny {
				fwFormLine(c, "本地地址覆盖", fwAddrCanonicalHint(ed.localAddrText))
			}
			if !ed.remoteAny {
				fwFormLine(c, "远端地址覆盖", fwAddrCanonicalHint(ed.remoteAddrText))
			}

		// 适配器（GUID）与网卡类型
		case 2:
			fwSectionTitle(c, "适用网卡")
			allIface := len(r.Interfaces) == 1 && r.Interfaces[0] == fw.Any
			adapters := a.fwTrafficAdapters()
			connected := a.fwConnectedAdapters()
			ui.Row(c).Gap(8).Wrap().Children(func() {
				button(c, map[bool]string{true: "已选：全部网卡", false: "选择全部网卡"}[allIface], 0, func() {
					ed.primary().Interfaces = []string{fw.Any}
				}).Height(26)
				if len(connected) == 0 {
					fwCaption(c, "当前没有可选的在线网卡，已保留草稿和原网卡选择。")
				} else {
					fwCaption(c, "点击网卡名称选择或取消。已选的离线网卡保留原设置。")
				}
			})
			ui.Row(c).Gap(6).Wrap().Children(func() {
				online := map[string]bool{}
				for _, ad := range connected {
					online[trafficNormGUID(ad.GUID)] = true
				}
				for _, ad := range adapters {
					guid := strings.ToUpper(ad.GUID)
					selected := !allIface && trafficContainsNormGUID(r.Interfaces, trafficNormGUID(guid))
					if !selected && !online[trafficNormGUID(guid)] {
						continue
					}
					label := fwAdapterDisplayName(ad, adapters)
					if !online[trafficNormGUID(guid)] {
						label += "（离线）"
					}
					if selected {
						label = "✓ " + label
					}
					nsTooltip(c, styledChip(c, label, colAccent, false, func() {
						dr := ed.primary()
						dr.Interfaces = toggleGUIDInList(dr.Interfaces, guid)
					}), ad.Name+"\n网卡标识："+guid+"\n地址："+strings.Join(ad.Addresses, "、"))
				}
			})
			// 离线或列表外已选 GUID 保留显示
			for _, g := range r.Interfaces {
				if g == fw.Any {
					continue
				}
				known := false
				for _, ad := range adapters {
					if trafficNormGUID(ad.GUID) == trafficNormGUID(g) {
						known = true
						break
					}
				}
				if !known {
					gg := g
					nsTooltip(c, styledChip(c, "保留离线选择 "+fwRuleShortID(g), colWarn, false, func() {
						dr := ed.primary()
						dr.Interfaces = removeStrFold(dr.Interfaces, gg)
					}), "该 GUID 不在当前网卡列表，已保留原选择；点击可移除："+g)
				}
			}
			fwFieldErrText(c, ed, "iface")
			fwFormRow(c, "网卡类型", 108, func() {
				ui.Select(c, &ed.ifaceTypeLabel, []string{"全部类型", "有线网络", "无线网络", "远程访问"}).Width(150)
			})
			fwFieldErrText(c, ed, "iftype")

			// 配置文件
			fwSectionTitle(c, "网络类型")
			ui.Row(c).Gap(8).Wrap().Children(func() {
				for _, prName := range []string{fw.Domain, fw.Private, fw.Public} {
					pn := prName
					sel := containsStr(r.Profiles, fw.Any) || containsStr(r.Profiles, pn)
					lbl := fwRuleProfileShort(pn)
					for _, pr := range policy.Profiles {
						if pr.Name == pn {
							st := "未激活"
							if pr.Active {
								st = "当前活动"
							}
							lbl += "（" + st + "）"
							break
						}
					}
					if sel {
						lbl = "✓ " + lbl
					}
					styledChip(c, lbl, colAccent, false, func() {
						toggleProfileInRule(ed.primary(), pn)
					})
				}
			})
			fwFieldErrText(c, ed, "prof")
			fwCaption(c, "只在所选网卡和网络类型同时匹配时生效。")

			// 附加原条件保留摘要（受保护字段只读展示，不在此放宽）
			if before := ed.seeds[0].before; before != nil {
				protected := fwRuleRetainedNotes(*before)
				if len(protected) > 0 {
					ui.Column(c).Padding(6, 10).Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Gap(3).Children(func() {
						ui.Text(c, "原规则附加条件（原生写入时原样保留，不随编辑丢失）").FontSize(hintSize).FontWeight(weightMedium)
						for _, pn := range protected {
							ui.Text(c, "• "+pn).FontSize(hintSize).TextColor(colLabel).Wrap()
						}
					})
				}
			}

		// 本地标签
		case 3:
			fwCaption(c, "标签仅保存在本机。")
			ui.Row(c).Gap(5).Wrap().Children(func() {
				if len(a.fw.tags.Tags) == 0 && len(ed.customTags) == 0 {
					hint(c, "当前尚无本地标签，可在下方输入新标签名")
				}
				for _, tg := range a.fw.tags.Tags {
					tgCopy := tg
					lbl := tg.Name
					if ed.tagSel[tgCopy.Name] {
						lbl = "✓ " + lbl
					}
					styledChip(c, lbl, fwRuleTagColor(tgCopy.Color), false, func() {
						ed.tagSel[tgCopy.Name] = !ed.tagSel[tgCopy.Name]
					})
				}
				for _, ct := range ed.customTags {
					ctCopy := ct
					nsTooltip(c, styledChip(c, "✓ "+ctCopy, colAccent, false, func() {
						ed.customTags = removeStrExact(ed.customTags, ctCopy)
						delete(ed.tagSel, ctCopy)
					}), "点击移除自定义标签")
				}
			})
			// 标签错误统一放在固定提示栏，避免在输入框下重复或滚出视野。
			fwFormRow(c, "自定义标签", 108, func() {
				field := textField(c, &ed.newTagText, 170).Placeholder("1–14 个字符").Label("新标签名称")
				if field.Changed() {
					ed.tagError = ""
				}
				if ed.tagError != "" {
					field.BorderColor(colDanger)
				}
				button(c, "添加标签", 0, func() {
					ed.tagError = addEditorCustomTag(ed, ed.newTagText)
					if ed.tagError == "" {
						ed.newTagText = ""
					}
				})
			})
		}
	})

	// 在基本条件或需要确认扩大范围时说明同程序影响。
	if ed.section != 0 {
		return
	}
	progPath := strings.TrimSpace(ed.programText)
	if !ed.programAny && progPath != "" {
		a.fwEditorSharedProgramBox(c, ed, policy, progPath)
	}
	ui.Row(c).Gap(10).Wrap().Children(func() {
		ui.Checkbox(c, &ed.wholeProgram, "按整个程序应用（扩展到该程序其他端口/服务）").FontSize(hintSize)
	})
}

func (a *App) fwEditorSharedProgramBox(c *ui.Context, ed *fwRuleEditorState, policy fw.Policy, progPath string) {
	samePortSet := map[string]bool{}
	sameSvcSet := map[string]bool{}
	for _, f := range ed.baseReq.Origin {
		if f.Process.Path == "" || !strings.EqualFold(f.Process.Path, progPath) {
			continue
		}
		if f.LocalPort != 0 {
			samePortSet[fmt.Sprint(f.LocalPort)] = true
		}
		if len(f.Process.Services) > 0 {
			sameSvcSet[strings.Join(f.Process.Services, ",")] = true
		}
	}
	indistinctMsg := fwEditorIndistinguishableMsg(ed)
	// 也检查现有规则中同路径但不同端口范围对象，提示受影响规则。
	overlapRules := []string{}
	for _, ex := range policy.Rules {
		if ex.Program == progPath && ex.Program != fw.Any {
			if ex.LocalPort != ed.primary().LocalPort || ex.Protocol != ed.primary().Protocol {
				if len(overlapRules) < 4 {
					overlapRules = append(overlapRules, fmt.Sprintf("%s（%s 端口 %s）", ex.Name, fwRuleProtoLabel(ex.Protocol), ex.LocalPort))
				}
			}
		}
	}
	if len(samePortSet) > 1 || len(overlapRules) > 0 {
		ui.Text(c, "共享程序提示：同一路径程序还涉及其他本地端口或既有规则，默认保留当前端口与地址限制。").FontSize(hintSize).TextColor(colAccent).Wrap()
	}
	if len(overlapRules) > 0 {
		fwCaption(c, "同路径既有规则示例："+strings.Join(overlapRules, "；"))
	}
	if len(sameSvcSet) > 0 {
		var svcs []string
		for s := range sameSvcSet {
			svcs = append(svcs, s)
		}
		slices.Sort(svcs)
		fwCaption(c, "观测到的服务："+strings.Join(svcs, ", ")+"。服务名称只用于核对所属程序。")
	}
	if indistinctMsg != "" {
		ui.Text(c, indistinctMsg).FontSize(hintSize).TextColor(colDanger).Wrap()
	}
}

func (a *App) fwEditorNeedsRiskAck(ed *fwRuleEditorState, expanded []fw.Rule) bool {
	if ed.wholeProgram || ed.originalScope.extends(expanded) {
		return true
	}
	if ed.primary().LocalPort == fw.Any && ed.programText != "" {
		for i := 1; i < len(ed.baseReq.Origin); i++ {
			f0, f1 := ed.baseReq.Origin[0], ed.baseReq.Origin[i]
			if f0.Process.Path != "" && strings.EqualFold(f0.Process.Path, f1.Process.Path) && f0.LocalPort != f1.LocalPort {
				return true
			}
		}
	}
	return false
}

func (a *App) fwEditorBlocker(ed *fwRuleEditorState) string {
	if a.fw.writing {
		return "正在应用其他变更。"
	}
	if problem := a.fw.draftReadProblem(); problem != "" {
		return problem
	}
	// 独立新建允许在首轮读取中填写。首次就绪只绑定空版本；旧版本不可被刷新覆盖。
	if ed.baseReq.Kind == fw.Create && ed.baseReq.ParentID == "" && !ed.fromQuick && len(ed.baseReq.Origin) == 0 &&
		len(ed.seeds) == 1 && ed.seeds[0].before == nil && ed.seeds[0].kind == fw.Create {
		if ed.policyVer == "" {
			ed.policyVer = a.fw.policy.Version
		}
		if ed.tagVer == "" {
			ed.tagVer = a.fw.tags.Version
		}
	}
	if ed.policyVer != a.fw.policy.Version || ed.tagVer != a.fw.tags.Version {
		return "策略或标签已更新，请重新核对原规则。"
	}
	if ed.fromQuick {
		return a.fwQuickOriginProblem()
	}
	if a.fw.tab == fwConnections && len(ed.baseReq.Origin) != 0 {
		return a.fwConnOriginProblem(ed.baseReq.Origin[0])
	}
	return ""
}

func (a *App) fwEditorComputeValidation(ed *fwRuleEditorState) {
	ed.errFields = map[string]string{}
	ed.previewSteps = nil
	ed.previewWarns = nil
	ed.syncFromUI(a.fw.policy)
	ed.blocker = a.fwEditorBlocker(ed)

	dr := ed.primary()
	if strings.TrimSpace(dr.Name) == "" {
		ed.errFields["name"] = "名称去除首尾空白后不能为空"
	}
	for _, ct := range ed.customTags {
		if msg := fwRuleValidateTagName(ct); msg != "" {
			ed.errFields["tags"] = msg
			break
		}
	}

	// 自定义标签复用大小写规则
	tagIndex := a.fw.tags

	var allExpanded []fw.Rule
	expanded := make(map[int][]fw.Rule, len(ed.seeds))
	for i, seed := range ed.seeds {
		draft := seed.draft
		if i == 0 {
			draft = *ed.primary()
		}
		if strings.TrimSpace(draft.Name) == "" {
			if i != 0 {
				ed.errFields["name"] = fmt.Sprintf("第 %d 份草稿名称不能为空", i+1)
			}
			continue
		}
		exp, err := fw.ExpandRule(context.Background(), a.fw.policy, draft)
		if err != nil {
			key := fwEditorErrorField(err.Error())
			if key == "ports" {
				ed.errFields["ports"] = err.Error()
			} else if _, exists := ed.errFields[key]; !exists {
				ed.errFields[key] = err.Error()
			}
			continue
		}
		expanded[seed.stepIdx] = exp
		allExpanded = append(allExpanded, exp...)
	}
	if len(allExpanded) == 0 && len(ed.errFields) == 0 {
		ed.errFields["general"] = "没有可生成的规则组合"
	}

	// FW-R05 单应用不可区分检测
	if !ed.wholeProgram && ed.primary().Program != fw.Any {
		if msg := fwEditorIndistinguishableMsg(ed); msg != "" {
			ed.errFields["prog"] = msg
		}
	}

	// 根据已经校验和配对的实际组合判定，禁止在输入无效时沿用之前的风险确认。
	var scope string
	if len(ed.errFields) == 0 && a.fwEditorNeedsRiskAck(ed, expanded[ed.seeds[0].stepIdx]) {
		scope = strings.Join([]string{dr.Direction, dr.Action, dr.Protocol, dr.Program, dr.Service,
			dr.LocalAddr, dr.RemoteAddr, dr.LocalPort, dr.RemotePort, dr.ICMP, dr.InterfaceType,
			strings.Join(dr.Interfaces, ","), strings.Join(dr.Profiles, ","), fmt.Sprint(ed.wholeProgram), fmt.Sprint(dr.Enabled)}, "\x00")
	}
	if ed.riskScope != scope {
		ed.riskAck = false
		ed.riskScope = scope
	}

	// 汇总拆分文字与预览 Steps（仅作草稿预览按钮状态，不在编辑器直接写系统）。
	if len(ed.errFields) == 0 && len(allExpanded) > 0 {
		var sumLines []string
		// 组合摘要按拆分组合枚举（方向 × 协议 × 地址族）
		combos := []string{}
		seenCombo := map[string]bool{}
		for _, r := range allExpanded {
			k := fwRuleDirLabel(r.Direction) + "    " + fwRuleProtoLabel(r.Protocol) + "    " + fw.RulesFamilyOf(r)
			if !seenCombo[k] {
				seenCombo[k] = true
				combos = append(combos, k)
			}
		}
		sumLines = append(sumLines, fmt.Sprintf("输入条件拆分为 %d 条原生规则。", len(allExpanded)), strings.Join(combos, "；"))
		showN := len(allExpanded)
		if showN > 6 {
			showN = 6
		}
		for i := 0; i < showN; i++ {
			r := allExpanded[i]
			sumLines = append(sumLines, fmt.Sprintf("     #%d %s %s 本地 %s:%s 远端 %s:%s", i+1, fwRuleDirLabel(r.Direction), fwRuleProtoLabel(r.Protocol), r.LocalAddr, r.LocalPort, r.RemoteAddr, r.RemotePort))
		}
		if len(allExpanded) > showN {
			sumLines = append(sumLines, fmt.Sprintf("  ……其余 %d 条将在变更预览中逐条列出", len(allExpanded)-showN))
		}
		ed.splitSummary = strings.Join(sumLines, "\n")

		ed.previewSteps = ed.buildSteps(expanded, ed.selectedTags(tagIndex), a.fw.policy.Device)
	} else {
		ed.splitSummary = ""
	}

	// 风险提示汇总
	if ed.wholeProgram {
		ed.previewWarns = append(ed.previewWarns, "用户明确选择按整个程序应用：可能覆盖同一路径程序的其他服务、端口和现有规则")
	}
	if ed.riskScope != "" && ed.riskAck {
		warning := "这条规则将适用于更多设备、端口或程序。请核对变更前后的差异。"
		if original := ed.seeds[0].before; original != nil && dr.Direction == fw.Inbound && dr.Action == fw.Allow &&
			dr.Enabled && original.RemoteAddr != dr.RemoteAddr && len(ed.previewSteps) == 1 {
			other := *dr
			other.RemoteAddr = original.RemoteAddr
			if fw.ChangeSameConditions(*original, other) {
				warning = "允许的来源将从 " + fwRuleAnyText(original.RemoteAddr, "所有设备") + " 改为 " +
					fwRuleAnyText(dr.RemoteAddr, "所有设备") + "。其他设备也可能访问。"
			}
		}
		ed.previewWarns = append(ed.previewWarns, warning)
	}
}

// buildSteps 按原请求顺序插入拆分项。删除、恢复默认、启停等伴随步骤不参与规则编辑。
func (ed *fwRuleEditorState) buildSteps(expanded map[int][]fw.Rule, selectedTags []fw.Tag, device string) []fw.Step {
	var steps []fw.Step
	tagsChanged := ed.tagsChangedAgainstOrig(selectedTags)
	for i, original := range ed.baseReq.Steps {
		rules, editable := expanded[i]
		if !editable {
			steps = append(steps, original)
			continue
		}
		for j, r := range rules {
			step := original
			if step.ID == "" || j > 0 {
				step.ID = fmt.Sprintf("editor-step-%d-%d", i+1, j+1)
			}
			if step.Group == "" {
				step.Group = fmt.Sprintf("editor-seed-%d", i)
			}
			if len(rules) > 1 {
				step.Reason = fmt.Sprintf("第 %d 组拆分的第 %d/%d 项", i+1, j+1, len(rules))
			}
			after := fw.CloneRule(r)
			if original.Kind == fw.Edit && j == 0 {
				before := fw.CloneRule(*original.Before)
				step.Before = &before
				after.ID = before.ID
			} else {
				// 只让第一项替换原实例，新增项的原生标识由变更流程分配。
				step.Kind, step.Before = fw.Create, nil
				after.ID = fw.RuleID{Device: device, Store: "PersistentStore", Source: fw.OriginNetShift}
				after.Instance, after.Version = "", ""
			}
			step.After = &after
			if i == ed.seeds[0].stepIdx {
				step.ChangeTags = tagsChanged || j > 0 && len(selectedTags) > 0
				step.TagsBefore, step.TagsAfter = nil, nil
				if step.ChangeTags {
					if step.Before != nil {
						step.TagsBefore = slices.Clone(ed.origTagList)
					}
					step.TagsAfter = slices.Clone(selectedTags)
				}
			}
			steps = append(steps, step)
		}
	}
	return steps
}

func (a *App) fwRuleEditorPreview(ed *fwRuleEditorState) {
	a.fwEditorComputeValidation(ed)
	if ed.previewDisabled() {
		return
	}
	ed.errText = ""
	req := ed.buildQuickReturnRequest()
	if ed.fromQuick {
		a.fwQuickEditorPreview(req)
		return
	}
	a.fwPreview(req)
}

func (a *App) fwEditorReturnToQuick(ed *fwRuleEditorState) {
	if !ed.fromQuick || a.fw.rules.editor != ed || a.fw.writing {
		return
	}
	stack := a.fw.dialogs
	if len(stack) < 2 || stack[len(stack)-2].quick == nil {
		a.fwNotice("原快捷配置已关闭，当前草稿已保留。")
		return
	}
	if ed.signature() == ed.initialSig {
		a.fwPop()
		return
	}
	a.fwEditorComputeValidation(ed)
	if ed.previewDisabled() {
		return
	}
	req := ed.buildQuickReturnRequest()
	parent := stack[len(stack)-2]
	a.fwPop()
	a.fwReturnToQuick(req)
	parent.quick.editor = ed
}

// 预览与返回快捷配置使用同一份已校验步骤，保留原始来源、版本、标签和风险说明。
func (ed *fwRuleEditorState) buildQuickReturnRequest() fw.Request {
	req := ed.baseReq
	if req.Kind == "" {
		req.Kind = boolOnOff(ed.seeds[0].before != nil, fw.Change, fw.Create)
	}
	if req.Title == "" {
		req.Title = "规则变更预览"
	}
	req.PolicyVersion, req.TagVersion = ed.policyVer, ed.tagVer
	req.Steps = slices.Clone(ed.previewSteps)
	req.Origin = slices.Clone(ed.baseReq.Origin)
	req.WholeProgram = ed.wholeProgram
	req.Warnings = append(slices.Clone(ed.baseReq.Warnings), ed.previewWarns...)
	return req
}

func (ed *fwRuleEditorState) tagsChangedAgainstOrig(sel []fw.Tag) bool {
	if len(sel) != len(ed.origTagList) {
		return true
	}
	curNames := map[string]bool{}
	for _, t := range sel {
		curNames[strings.ToLower(t.Name)] = true
	}
	for _, t := range ed.origTagList {
		if !curNames[strings.ToLower(t.Name)] {
			return true
		}
	}
	return false
}

func fwRuleValidateTagName(name string) string {
	if n := len([]rune(strings.TrimSpace(name))); n < 1 || n > 14 {
		return "自定义标签去除首尾空白后须为 1–14 个字符"
	}
	if _, err := fw.ValidateTagName(name); err != nil {
		return err.Error()
	}
	return ""
}

func addEditorCustomTag(ed *fwRuleEditorState, raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "标签名称不能为空"
	}
	if msg := fwRuleValidateTagName(s); msg != "" {
		return msg
	}
	// 英文大小写不同复用已有标签
	if ed.tagSel == nil {
		ed.tagSel = map[string]bool{}
	}
	for name, on := range ed.tagSel {
		if strings.EqualFold(name, s) {
			if !on {
				ed.tagSel[name] = true
			}
			return ""
		}
	}
	ed.customTags = append(ed.customTags, s)
	ed.tagSel[s] = true
	return ""
}

func fwEditorIndistinguishableMsg(ed *fwRuleEditorState) string {
	prog := strings.TrimSpace(ed.programText)
	if prog == "" {
		return ""
	}
	byCond := map[string]map[string]bool{}
	for _, f := range ed.baseReq.Origin {
		if f.Process.Path == "" || !strings.EqualFold(f.Process.Path, prog) {
			continue
		}
		svcPart := ""
		if ed.primary().Service != fw.Any {
			svcPart = ed.primary().Service
		}
		cond := strings.Join([]string{f.Protocol, fmt.Sprint(f.LocalPort), f.LocalAddr, f.RemoteAddr, fmt.Sprint(f.RemotePort), f.InterfaceGUID, svcPart}, "|")
		if byCond[cond] == nil {
			byCond[cond] = map[string]bool{}
		}
		ident := f.Process.App
		if ident == "" {
			ident = strings.Join(f.Process.Services, ",")
		}
		if ident == "" {
			ident = f.Process.Name
		}
		if ident == "" {
			ident = fmt.Sprintf("pid-%d", f.Process.PID)
		}
		byCond[cond][ident] = true
	}
	for _, set := range byCond {
		if len(set) > 1 {
			return "现有条件不足以区分应用：程序路径与可执行匹配条件完全相同的多个实例无法单靠当前条件隔离。请进入高级编辑补充服务或条件，或明确整个程序范围"
		}
	}
	return ""
}

func fwEditorErrorField(msg string) string {
	switch {
	case strings.Contains(msg, "不使用端口"):
		return "ports"
	case strings.Contains(msg, "本地端口"):
		return "lport"
	case strings.Contains(msg, "远端端口"):
		return "rport"
	case strings.Contains(msg, "本地地址"):
		return "laddr"
	case strings.Contains(msg, "远端地址") || strings.Contains(msg, "地址族") || strings.Contains(msg, "配对"):
		return "raddr"
	case strings.Contains(msg, "ICMP"):
		return "icmp"
	case strings.Contains(msg, "协议"):
		return "proto"
	case strings.Contains(msg, "方向"):
		return "dir"
	case strings.Contains(msg, "动作"):
		return "action"
	case strings.Contains(msg, "程序"):
		return "prog"
	case strings.Contains(msg, "服务"):
		return "svc"
	case strings.Contains(msg, "网卡类型"):
		return "iftype"
	case strings.Contains(msg, "网卡"):
		return "iface"
	case strings.Contains(msg, "配置文件"):
		return "prof"
	default:
		return "general"
	}
}

func fwAddrCanonicalHint(input string) string {
	items := []string{}
	for _, part := range strings.Split(input, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			items = append(items, p)
		}
	}
	// 用公共解析器确认规范值；错误输入由主校验展示错误。
	joined := strings.Join(items, ",")
	// ExpandRule 内部走 ParseAddresses；此处仅显示规范化覆盖结果。
	v4, v6, err := fw.SplitAddresses(joined)
	if err != nil {
		return "地址格式待修正（" + joined + "）"
	}
	var out []string
	if v4 != "" {
		out = append(out, "IPv4: "+v4)
	}
	if v6 != "" {
		out = append(out, "IPv6: "+v6)
	}
	return strings.Join(out, "；")
}

func fwRuleRetainedNotes(r fw.Rule) []string {
	var out []string
	if r.Extra["SecurityAuth"] != "" || r.Extra["SecurityEncryption"] != "" || r.Extra["SecurityLocalUsers"] != "" || r.Extra["SecurityRemoteUsers"] != "" {
		out = append(out, "IPsec/用户/计算机安全筛选条件（认证/加密/授权列表）")
	}
	if r.Extra["EdgeTraversalPolicy"] != "" {
		out = append(out, "边界遍历策略值 "+r.Extra["EdgeTraversalPolicy"])
	}
	if r.Extra["Package"] != "" {
		out = append(out, "应用包条件 Package="+r.Extra["Package"])
	}
	if r.Extra["DynamicTransport"] != "" {
		out = append(out, "动态传输条件值 "+r.Extra["DynamicTransport"])
	}
	if r.Extra["LocalPortRaw"] != "" || r.Extra["RemotePortRaw"] != "" {
		out = append(out, "原生端口关键字/特殊标记（未修改端口时原样写回）")
	}
	if r.Extra["AddressKeyword"] == "1" {
		out = append(out, "原生地址关键字（未修改地址时原样写回）")
	}
	if r.Extra["UnresolvedInterfaces"] != "" {
		out = append(out, "离线/未匹配网卡原别名："+r.Extra["UnresolvedInterfaces"]+"（未改动网卡选择时原样保留）")
	}
	return out
}

func toggleGUIDInList(list []string, guid string) []string {
	out := []string{}
	found := false
	for _, s := range list {
		if s == fw.Any {
			continue
		}
		if trafficNormGUID(s) == trafficNormGUID(guid) {
			found = true
			continue
		}
		out = append(out, s)
	}
	if !found {
		out = append(out, guid)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func toggleProfileInRule(r *fw.Rule, name string) {
	cur := map[string]bool{}
	for _, p := range r.Profiles {
		if p == fw.Any {
			cur[fw.Domain], cur[fw.Private], cur[fw.Public] = true, true, true
		} else {
			cur[p] = true
		}
	}
	cur[name] = !cur[name]
	var next []string
	for _, p := range []string{fw.Domain, fw.Private, fw.Public} {
		if cur[p] {
			next = append(next, p)
		}
	}
	if len(next) == 0 {
		// 至少保留一项；不允许空列表隐式表示全部。
		return
	}
	r.Profiles = next
}

func removeStrExact(list []string, want string) []string {
	out := []string{}
	for _, s := range list {
		if s != want {
			out = append(out, s)
		}
	}
	return out
}

func removeStrFold(list []string, want string) []string {
	out := []string{}
	for _, s := range list {
		if !strings.EqualFold(s, want) {
			out = append(out, s)
		}
	}
	return out
}
