package ui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

var fwEvidenceSourceLabels = []string{"外部客户端", "本机回环", "本机接口地址"}
var fwEvidenceMethodLabels = []string{"新连接", "既有会话（单独参考）"}
var fwEvidenceOutcomeLabels = []string{"未验证", "成功", "超时", "拒绝", "失败"}

const (
	fwEvidenceList = iota
	fwEvidenceNew
)

type fwEvidenceDraft struct {
	dir, scopeID                             string
	index                                    fw.HistoryAccessIndex
	loadErr                                  string
	formErr                                  string
	saving                                   bool
	dialog                                   *fwDialog
	tab, listPage                            int
	scroll                                   [2]ui.ScrollState
	showSummary, showPolicy                  bool
	expanded                                 map[string]bool
	sourceKindLabel, sourceAddr, sourceLabel string
	targetAddr, protocol, portText           string
	methodLabel, outcomeLabel, atText        string
	listening, networkPath, appResponse      string
	blockEvents, note, successResponse       string
	baseline                                 string
}

func fwEvidenceCode(label string) string {
	switch label {
	case "外部客户端":
		return fw.HistoryAccessSourceExternal
	case "本机回环":
		return fw.HistoryAccessSourceLoopback
	case "本机接口地址":
		return fw.HistoryAccessSourceInterface
	case "新连接":
		return fw.HistoryAccessMethodNew
	case "既有会话（单独参考）":
		return fw.HistoryAccessMethodExisting
	case "成功":
		return fw.HistoryAccessOutcomeSuccess
	case "超时":
		return fw.HistoryAccessOutcomeTimeout
	case "拒绝":
		return fw.HistoryAccessOutcomeRefused
	case "失败":
		return fw.HistoryAccessOutcomeFailed
	case "未验证":
		return fw.HistoryAccessOutcomeUnverified
	}
	return ""
}

func fwEvidenceLabelForCode(kind string, code string) string {
	switch code {
	case fw.HistoryAccessSourceExternal:
		return "外部客户端"
	case fw.HistoryAccessSourceLoopback:
		return "本机回环"
	case fw.HistoryAccessSourceInterface:
		return "本机接口地址"
	case fw.HistoryAccessMethodNew:
		return "新连接"
	case fw.HistoryAccessMethodExisting:
		return "既有会话（单独参考）"
	case fw.HistoryAccessOutcomeSuccess:
		return "成功"
	case fw.HistoryAccessOutcomeTimeout:
		return "超时"
	case fw.HistoryAccessOutcomeRefused:
		return "拒绝"
	case fw.HistoryAccessOutcomeFailed:
		return "失败"
	case fw.HistoryAccessOutcomeUnverified:
		return "未验证"
	}
	return kind
}

func (d *fwEvidenceDraft) localAddrs(a *App) []string {
	var out []string
	for _, ad := range a.fw.policy.Adapters {
		out = append(out, ad.Addresses...)
	}
	return out
}

func (d *fwEvidenceDraft) fingerprint() string {
	return strings.Join([]string{
		d.sourceKindLabel, d.sourceAddr, d.sourceLabel, d.targetAddr, d.protocol, d.portText,
		d.methodLabel, d.outcomeLabel, d.atText, d.listening, d.networkPath, d.appResponse, d.blockEvents, d.note, d.successResponse,
	}, "\x00")
}

func (d *fwEvidenceDraft) dirty() bool { return d.fingerprint() != d.baseline }

func (d *fwEvidenceDraft) recordFromForm(a *App) (fw.HistoryAccessRecord, error) {
	port64, err := strconv.ParseUint(strings.TrimSpace(d.portText), 10, 16)
	if err != nil || port64 == 0 {
		return fw.HistoryAccessRecord{}, fmt.Errorf("端口须为 1–65535 的整数")
	}
	atText := strings.TrimSpace(d.atText)
	var at time.Time
	if strings.Contains(atText, "T") {
		at, err = time.Parse(time.RFC3339, atText)
	} else {
		at, err = time.ParseInLocation("2006-01-02 15:04:05", atText, time.Local)
		if err != nil {
			at, err = time.ParseInLocation("2006-01-02 15:04", atText, time.Local)
		}
	}
	if err != nil || at.IsZero() {
		return fw.HistoryAccessRecord{}, fmt.Errorf("时间格式无效，请填写 YYYY-MM-DD HH:MM:SS（本地时区）或 RFC3339")
	}
	rec := fw.HistoryAccessRecord{
		ScopeID: d.scopeID, SourceKind: fwEvidenceCode(d.sourceKindLabel),
		SourceAddr: d.sourceAddr, SourceLabel: d.sourceLabel, TargetAddr: d.targetAddr,
		Protocol: d.protocol, Port: uint16(port64), Method: fwEvidenceCode(d.methodLabel),
		Outcome: fwEvidenceCode(d.outcomeLabel), Note: d.note, At: at,
	}
	switch rec.Outcome {
	case fw.HistoryAccessOutcomeSuccess:
		// 成功回执与失败时的客户端错误分开保存草稿，切换结果不得复用隐藏证据。
		rec.AppResponse = strings.TrimSpace(d.successResponse)
		switch rec.AppResponse {
		case "", "未知", "未检查", "未查", "未验证", "成功":
			return fw.HistoryAccessRecord{}, fmt.Errorf("请填写实际收到的应用响应或客户端回执")
		}
	case fw.HistoryAccessOutcomeFailed, fw.HistoryAccessOutcomeTimeout, fw.HistoryAccessOutcomeRefused:
		rec.Listening, rec.NetworkPath = d.listening, d.networkPath
		rec.AppResponse, rec.BlockEvents = d.appResponse, d.blockEvents
	}
	return fw.ValidateAccessRecord(rec, d.localAddrs(a))
}

func (d *fwEvidenceDraft) reload(dir string) {
	idx, err := fw.LoadAccessRecords(dir)
	if err != nil {
		d.loadErr = err.Error()
		return
	}
	d.index, d.loadErr = idx, ""
}

func fwEvidenceOutcomeText(r fw.HistoryAccessRecord) string {
	base := fwEvidenceLabelForCode("未验证", r.Outcome)
	if r.Method == fw.HistoryAccessMethodExisting {
		return "既有会话：" + base
	}
	return base
}

func (d *fwEvidenceDraft) switchPage(tab int) {
	if d.tab == tab || d.saving {
		return
	}
	d.scroll[d.tab] = d.dialog.scroll
	d.tab = tab
	d.dialog.scroll = d.scroll[tab]
}

func (d *fwEvidenceDraft) afterSave() {
	d.formErr, d.loadErr = "", ""
	d.listening, d.networkPath, d.appResponse, d.blockEvents, d.note, d.successResponse = "", "", "", "", "", ""
	d.outcomeLabel = "未验证"
	d.atText = time.Now().Local().Format("2006-01-02 15:04:05")
	d.baseline = d.fingerprint()
	d.switchPage(fwEvidenceList)
	d.scroll, d.dialog.scroll = [2]ui.ScrollState{}, ui.ScrollState{}
	d.listPage = 0
}

func (a *App) fwOpenEvidence(id string) {
	scope := strings.TrimSpace(id)
	if scope == "" {
		a.fwNotice("缺少访问记录关联编号")
		return
	}
	if a.store == nil {
		a.fwNotice("数据目录不可用")
		return
	}
	d := &fwEvidenceDraft{
		dir: a.store.Dir, scopeID: scope, sourceKindLabel: fwEvidenceSourceLabels[0],
		protocol: fw.TCP, methodLabel: fwEvidenceMethodLabels[0], outcomeLabel: "未验证", expanded: make(map[string]bool),
		atText: time.Now().Local().Format("2006-01-02 15:04:05"), portText: "",
	}
	// 关联编号若是 tcp:端口 / udp:端口，只预填协议和端口，绝不预填未测结果。
	if proto, portText, ok := strings.Cut(scope, ":"); ok {
		if p := strings.ToUpper(proto); p == fw.TCP || p == fw.UDP {
			if n, err := strconv.ParseUint(portText, 10, 16); err == nil && n > 0 {
				d.protocol, d.portText = p, portText
			}
		}
	}
	d.reload(d.dir)
	d.baseline = d.fingerprint()

	save := func() {
		if d.saving || a.fw.writing || d.tab != fwEvidenceNew || d.loadErr != "" || a.fwTop() != d.dialog {
			return
		}
		rec, err := d.recordFromForm(a)
		if err != nil {
			d.formErr = err.Error()
			a.invalidateWindows("main")
			return
		}
		if a.store == nil || a.store.Dir != d.dir {
			d.formErr = "数据目录已切换，本次草稿不会写入其他目录"
			a.invalidateWindows("main")
			return
		}
		if err := a.fwBeginWrite(false); err != nil {
			d.formErr = err.Error()
			a.invalidateWindows("main")
			return
		}
		expected := d.index.Version
		localAddrs := d.localAddrs(a)
		d.saving, d.formErr = true, ""
		a.invalidateWindows("main")
		go func() {
			out, err := fw.CommitAccessRecord(d.dir, expected, rec, localAddrs)
			a.postAffectingIf([]string{"main"}, func() bool {
				a.fwEndWrite()
				d.saving = false
				if a.fwTop() != d.dialog || a.store == nil || a.store.Dir != d.dir {
					return true
				}
				if err != nil {
					d.formErr = err.Error()
				} else {
					d.index = out
					d.afterSave()
					a.fwFeedback("已保存实际访问记录：" + fwEvidenceHeadline(rec))
				}
				return true
			})
		}()
	}

	d.dialog = a.fwPush(fwDialog{
		Title: "实际访问记录", Cancel: "关闭", Width: 840, Drawer: true,
		Dirty:  d.dirty,
		Locked: func() bool { return d.saving },
		Body: func(c *ui.Context) {
			ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
				tab := d.tab
				ui.Tabs(c, &tab, "记录", "新增").Disabled(d.saving)
				d.switchPage(tab)
				nsTooltip(c, ui.Text(c, "关联编号："+d.scopeID).FontSize(hintSize).TextColor(colLabel).Grow(1).MinWidth(0).SingleLine().Ellipsis("…"), d.scopeID)
			})
			d.dialog.Error = ""
			if a.store == nil || a.store.Dir != d.dir {
				d.dialog.Error = "数据目录已切换，请重新打开访问记录。"
			} else if d.loadErr != "" {
				d.dialog.Error = "访问记录读取失败，请重新读取：" + d.loadErr
			} else if d.tab == fwEvidenceNew {
				d.dialog.Error = d.formErr
			}
			if d.tab == fwEvidenceList {
				a.fwEvidenceRecords(c, d)
			} else {
				d.drawForm(c)
			}
		},
		Actions: func(c *ui.Context) {
			width := fwButtonWidth("重新读取", "新增记录", "返回记录", "保存记录")
			if d.saving {
				ui.Spinner(c).Size(14, 14)
				hint(c, "正在保存记录…")
			}
			if d.tab == fwEvidenceList || d.loadErr != "" {
				button(c, "重新读取", width, func() {
					if a.store == nil || a.store.Dir != d.dir {
						return
					}
					d.reload(d.dir)
					if d.loadErr == "" {
						d.formErr = ""
						a.fwFeedback("已重新读取实际访问记录")
					}
				}).Shrink(0).Disabled(d.saving)
			}
			if d.tab == fwEvidenceList {
				primaryButton(c, "新增记录", width, func() { d.switchPage(fwEvidenceNew) }).Shrink(0).Disabled(d.saving)
			} else {
				button(c, "返回记录", width, func() { d.switchPage(fwEvidenceList) }).Shrink(0).Disabled(d.saving)
				primaryButton(c, "保存记录", width, save).Shrink(0).Disabled(d.saving || a.fw.writing || d.loadErr != "")
			}
		},
	})
}

func (d *fwEvidenceDraft) drawForm(c *ui.Context) {
	fwCaption(c, "按真实测试填写。外部访问须从其他设备发起新连接，本机和既有会话单独记录。")
	const labelWidth = 88
	formRowW(c, "来源类型", labelWidth, func() {
		ui.Select(c, &d.sourceKindLabel, fwEvidenceSourceLabels).Width(160).Height(rowH - 2).FontSize(bodySize).Label("来源类型").Disabled(d.saving)
		textField(c, &d.sourceLabel, 0).MinWidth(0).Grow(1).Placeholder("来源说明（选填）").Disabled(d.saving).Label("来源说明")
	})
	formRowW(c, "来源 IP", labelWidth, func() {
		placeholder := map[string]string{
			"外部客户端":  "外部客户端的实际 IP",
			"本机回环":   "本机回环地址，例如 127.0.0.1 或 ::1",
			"本机接口地址": "本机网卡的非回环 IP",
		}
		monoField(c, &d.sourceAddr, 0).MinWidth(0).Grow(1).Placeholder(placeholder[d.sourceKindLabel]).Disabled(d.saving).Label("来源 IP")
	})
	formRowW(c, "目标 IP", labelWidth, func() {
		monoField(c, &d.targetAddr, 0).MinWidth(0).Grow(1).Placeholder("实际访问的目标 IP").Disabled(d.saving).Label("目标 IP")
	})
	formRowW(c, "协议和端口", labelWidth, func() {
		ui.Select(c, &d.protocol, []string{fw.TCP, fw.UDP}).Width(100).Height(rowH - 2).FontSize(bodySize).Label("协议").Disabled(d.saving)
		monoField(c, &d.portText, 0).MinWidth(0).Grow(1).Placeholder("1–65535").Disabled(d.saving).Label("目标端口")
	})
	formRowW(c, "方式和时间", labelWidth, func() {
		ui.Select(c, &d.methodLabel, fwEvidenceMethodLabels).Width(196).Height(rowH - 2).FontSize(bodySize).Label("验证方式").Disabled(d.saving)
		monoField(c, &d.atText, 0).MinWidth(0).Grow(1).Disabled(d.saving).Label("测试时间")
	})
	formRowW(c, "访问结果", labelWidth, func() {
		if ui.Select(c, &d.outcomeLabel, fwEvidenceOutcomeLabels).Width(132).Height(rowH - 2).FontSize(bodySize).Label("访问结果").Disabled(d.saving).Changed() {
			d.formErr = ""
		}
	})
	field := func(label, placeholder string, val *string) {
		formRowW(c, label, labelWidth, func() {
			textField(c.Key(label), val, 0).Grow(1).MinWidth(0).Placeholder(placeholder).Disabled(d.saving).Label(label)
		})
	}
	switch d.outcomeLabel {
	case "成功":
		field("应用响应", "填写实际收到的响应或客户端回执摘要", &d.successResponse)
	case "失败", "超时", "拒绝":
		fwCaption(c, "按实测情况填写以下四项。证据不全时，记录为「访问失败，原因未知」。")
		field("监听检查", "监听地址和端口的检查结果", &d.listening)
		field("网络路径", "路径、路由或网卡依据", &d.networkPath)
		field("响应或错误", "应用响应或客户端错误摘要", &d.appResponse)
		field("阻止事件", "阻止事件编号或摘要", &d.blockEvents)
	}
	field("补充备注", "测试工具或其他背景（选填）", &d.note)
}

func fwEvidenceHeadline(r fw.HistoryAccessRecord) string {
	return fmt.Sprintf("%s → %s，%s %d，%s，%s", r.SourceAddr, r.TargetAddr, r.Protocol, r.Port, fwHistTimeText(r.At), fwEvidenceOutcomeText(r))
}

func fwEvidenceRecordDetails(c *ui.Context, r fw.HistoryAccessRecord) {
	source := fwEvidenceLabelForCode("未记录来源类型", r.SourceKind)
	if r.SourceLabel != "" {
		source += "（" + r.SourceLabel + "）"
	}
	trafficKV(c, "来源", source)
	fwHistNumericKV(c, "来源 IP", r.SourceAddr)
	fwHistNumericKV(c, "目标 IP", r.TargetAddr)
	fwHistNumericKV(c, "协议和端口", fmt.Sprintf("%s %d", r.Protocol, r.Port))
	fwHistNumericKV(c, "测试时间", fwHistTimeText(r.At))
	trafficKV(c, "访问结果", fwEvidenceLabelForCode("未记录方式", r.Method)+"，"+fwEvidenceLabelForCode("未验证", r.Outcome))
	if r.Reason != "" {
		trafficKV(c, "记录说明", r.Reason)
	}
	for _, pair := range [][2]string{{"监听检查", r.Listening}, {"网络路径", r.NetworkPath}, {"应用响应", r.AppResponse}, {"阻止事件", r.BlockEvents}, {"补充备注", r.Note}} {
		if pair[1] != "" {
			trafficKV(c, pair[0], pair[1])
		}
	}
}

func (a *App) fwEvidenceRecords(c *ui.Context, d *fwEvidenceDraft) {
	var records []fw.HistoryAccessRecord
	for _, r := range d.index.Records {
		if r.ScopeID == d.scopeID {
			records = append(records, r)
		}
	}
	fwCaption(c, "仅记录用户录入的实测结果。防火墙策略、访问日志和实测记录相互独立。")
	if len(records) == 0 {
		if d.loadErr == "" {
			fwCaption(c, "暂无记录，所有来源均未验证。")
		}
	} else {
		lo, hi := fwHistDetailPage(c, len(records), &d.listPage, 30)
		w, _ := c.Size()
		timeW := float32(164)
		if w < 910 {
			timeW = 112
		}
		const actionW = 92
		col := func(title string) {
			ui.Text(c, title).Basis(0).Grow(1).MinWidth(0).FontSize(hintSize).TextColor(colLabel).TextAlign(ui.Center)
		}
		fwGridHead(c, func() {
			col("来源 IP")
			col("目标 IP")
			fwHeading(c, "协议和端口", 80)
			fwHeading(c, "时间", timeW)
			fwHeading(c, "结果", 68)
			fwHeading(c, "操作", actionW)
		})
		for _, r := range records[lo:hi] {
			open := d.expanded[r.ID]
			var detail func()
			if open {
				detail = func() { fwPanel(c, func() { fwEvidenceRecordDetails(c, r) }) }
			}
			fwGridRow(c, "ev-"+r.ID, open, func() {
				tip := fwEvidenceHeadline(r) + "\n" + r.Reason
				for _, ip := range []string{r.SourceAddr, r.TargetAddr} {
					nsTooltip(c, fwData(c, ip, 0, false).Basis(0).Grow(1), tip)
				}
				fwData(c, fmt.Sprintf("%s %d", r.Protocol, r.Port), 80, false)
				stamp := fwHistTimeText(r.At)
				if timeW < 164 && !r.At.IsZero() {
					stamp = r.At.Local().Format("01-02 15:04:05")
				}
				nsTooltip(c, fwData(c, stamp, timeW, false), tip)
				state := fwEvidenceLabelForCode("未验证", r.Outcome)
				if r.Method == fw.HistoryAccessMethodExisting {
					state = "会话" + state
				}
				color := colWarn
				if r.Outcome == fw.HistoryAccessOutcomeSuccess {
					color = colSuccess
				} else if r.Outcome == fw.HistoryAccessOutcomeUnverified {
					color = colTextMuted
				}
				nsTooltip(c, fwText(c, state, 68, false).TextColor(color), tip)
				fwActionRow(c, actionW, 2, func(bw float32) {
					fwAction(c, boolOnOff(open, "收起", "详情"), bw, colAccent, func() { d.expanded[r.ID] = !open })
					fwAction(c, "删除", bw, colDanger, func() { a.fwHistConfirmDeleteEvidence(d, r.ID) }).Disabled(d.saving || a.fw.writing || d.loadErr != "")
				})
			}, detail)
		}
		fwMoreButton(c, "分来源结果", &d.showSummary)
		if d.showSummary {
			a.fwEvidenceSummary(c, d)
		}
	}
	fwMoreButton(c, "策略回读", &d.showPolicy)
	if d.showPolicy {
		fwPanel(c, func() {
			trafficKV(c, "防护状态", a.fwShield())
			fwHistNumericKV(c, "策略时间", fwHistTimeText(a.fw.policy.At))
			fwHistNumericKV(c, "策略版本", nonEmptyFWHist(a.fw.policy.Version, "未读取"))
			if a.fw.policyErr != "" {
				ui.Text(c, "策略读取异常："+a.fw.policyErr).TextColor(colWarn).Wrap()
			}
		})
	}
}

// 索引已按时间倒序，同一来源和端点下分别取最新的新连接与既有会话。
func (a *App) fwEvidenceSummary(c *ui.Context, d *fwEvidenceDraft) {
	type pair struct{ connection, session *fw.HistoryAccessRecord }
	type endpoint struct {
		sources  []string
		external map[string]*pair
		local    []*fw.HistoryAccessRecord
	}
	byEndpoint := make(map[string]*endpoint)
	var eps []string
	labels := map[string]string{}
	for i := range d.index.Records {
		r := &d.index.Records[i]
		if r.ScopeID != d.scopeID {
			continue
		}
		key := fmt.Sprintf("%s %s %d", r.TargetAddr, r.Protocol, r.Port)
		ep := byEndpoint[key]
		if ep == nil {
			ep = &endpoint{external: make(map[string]*pair)}
			byEndpoint[key] = ep
			eps = append(eps, key)
		}
		if r.SourceKind != fw.HistoryAccessSourceExternal {
			ep.local = append(ep.local, r)
			continue
		}
		if _, ok := labels[r.SourceAddr]; !ok {
			labels[r.SourceAddr] = r.SourceLabel
		}
		p := ep.external[r.SourceAddr]
		if p == nil {
			p = &pair{}
			ep.sources = append(ep.sources, r.SourceAddr)
			ep.external[r.SourceAddr] = p
		}
		if r.Method == fw.HistoryAccessMethodNew && p.connection == nil {
			p.connection = r
		}
		if r.Method == fw.HistoryAccessMethodExisting && p.session == nil {
			p.session = r
		}
	}
	sort.Strings(eps)
	fwCaption(c, "外部访问按来源和目标分别统计。未录入新连接的组合均为未验证。")
	for _, key := range eps {
		ep := byEndpoint[key]
		sort.Strings(ep.sources)
		fwPanel(c, func() {
			fwHistNumericKV(c, "目标", key)
			success := 0
			for _, src := range ep.sources {
				p := ep.external[src]
				label := src
				if labels[src] != "" {
					label += "（" + labels[src] + "）"
				}
				state := "新连接：未验证"
				if p.connection != nil {
					state = "新连接：" + fwEvidenceOutcomeText(*p.connection) + "    " + fwHistTimeText(p.connection.At)
					if p.connection.Outcome == fw.HistoryAccessOutcomeSuccess {
						success++
					}
				}
				if p.session != nil {
					state += "\n" + fwEvidenceOutcomeText(*p.session) + "    " + fwHistTimeText(p.session.At)
				}
				fwHistNumericKV(c, label, state)
			}
			if len(ep.external) == 0 {
				fwCaption(c, "外部新连接：未验证")
			} else {
				trafficKV(c, "外部新连接", fmt.Sprintf("最近一次访问成功的来源：%d 个", success))
			}
			for _, r := range ep.local {
				fwHistNumericKV(c, "本机参考", fwEvidenceHeadline(*r))
			}
		})
	}
}

func (a *App) fwHistConfirmDeleteEvidence(d *fwEvidenceDraft, recordID string) {
	if d.saving || a.fw.writing || d.loadErr != "" {
		return
	}
	var record fw.HistoryAccessRecord
	for _, r := range d.index.Records {
		if r.ID == recordID && r.ScopeID == d.scopeID {
			record = r
			break
		}
	}
	if record.ID == "" {
		a.fwNotice("未找到这条访问记录，请重新读取")
		return
	}
	expected := d.index.Version
	var dlg *fwDialog
	dlg = a.fwPush(fwDialog{
		Title: "删除访问记录", Cancel: "取消",
		Locked: func() bool { return d.saving },
		Body: func(c *ui.Context) {
			fwCaption(c, "只删除以下一条本地记录，保留其他访问记录、访问日志和防火墙规则。")
			fwPanel(c, func() { fwEvidenceRecordDetails(c, record) })
		},
		Actions: func(c *ui.Context) {
			dangerButton(c, "确认删除", fwButtonWidth("确认删除"), func() {
				if d.saving || a.fwTop() != dlg {
					return
				}
				if a.store == nil || a.store.Dir != d.dir || expected != d.index.Version {
					dlg.Error = "数据目录或记录已改变，请返回重新读取。"
					return
				}
				if err := a.fwBeginWrite(false); err != nil {
					dlg.Error = err.Error()
					return
				}
				d.saving, dlg.Error = true, ""
				go func() {
					out, err := fw.DeleteAccessRecord(d.dir, expected, record.ID)
					a.postAffectingIf([]string{"main"}, func() bool {
						a.fwEndWrite()
						d.saving = false
						if a.fwTop() != dlg || a.store == nil || a.store.Dir != d.dir {
							return true
						}
						if err != nil {
							dlg.Error = "删除访问记录失败：" + err.Error()
						} else {
							d.index = out
							delete(d.expanded, record.ID)
							a.fwPop()
							a.fwFeedback("已删除访问记录：" + fwEvidenceHeadline(record))
						}
						return true
					})
				}()
			}).Disabled(d.saving || a.fw.writing)
		},
	})
}
