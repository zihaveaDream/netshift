package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
)

// RouteWizardState is the split-routing wizard's state. It prepares the
// existing RouteState (B1's precise plan, execution and undo) and never
// writes routes itself.
type RouteWizardState struct {
	Step int // 0: choose roles/networks, 1: review precise plan, 2: result

	InternetGUID  string
	BusinessGUID  string
	Targets       []routing.Target
	CustomNet     string
	Gateway       string
	RemoveDefault bool // explicit opt-in only; false (keep default) by default

	ComboName     string
	SelectedCombo string
	HistoryNets   []routing.Target

	Err     string
	Reading bool
	planGen uint64
	readGen uint64
	review  *wizardReview
	result  *routing.Run
}

// wizardAdapterByGUID resolves a visible adapter strictly by GUID. A missing
// GUID is never matched by name: a re-created adapter with the same name is a
// different identity and must be selected again.
func wizardAdapterByGUID(list []netcfg.Adapter, guid string) (netcfg.Adapter, bool) {
	key := model.NormalizeGUID(guid)
	if key == "" {
		return netcfg.Adapter{}, false
	}
	for _, ad := range list {
		if model.NormalizeGUID(ad.GUID) == key {
			return ad, true
		}
	}
	return netcfg.Adapter{}, false
}

func wizardAdapterByChoice(list []netcfg.Adapter, choice string) (netcfg.Adapter, bool) {
	for _, ad := range list {
		if overviewAdapterChoice(ad) == choice {
			return ad, true
		}
	}
	return netcfg.Adapter{}, false
}

func (a *App) wizardInternetAdapter() (netcfg.Adapter, bool) {
	return wizardAdapterByGUID(a.adapters, a.Wizard.InternetGUID)
}

func (a *App) wizardBusinessAdapter() (netcfg.Adapter, bool) {
	return wizardAdapterByGUID(a.adapters, a.Wizard.BusinessGUID)
}

func egressPreferredAdapter(visible []netcfg.Adapter, egress EgressInfo) (netcfg.Adapter, bool) {
	if egress.State != EgressOK {
		return netcfg.Adapter{}, false
	}
	return wizardAdapterByGUID(visible, egress.AdapterGUID)
}

// prepareRouteWizard loads the wizard's local sources and fills missing
// adapter roles: the business card defaults to the current adapter, the
// internet card to the system default egress adapter when known, otherwise
// another visible adapter. Existing user choices are preserved.
func (a *App) prepareRouteWizard() {
	a.overviewEnsureSettings()
	a.Wizard.HistoryNets = historyRouteNetworks(a.dhcpHistory.Entries, a.snapshotHistories())
	vis := a.adapters
	if len(vis) == 0 {
		a.Wizard.Err = "没有可见网卡，请先刷新网卡信息"
		return
	}
	biz, bizOK := wizardAdapterByGUID(vis, a.Wizard.BusinessGUID)
	if !bizOK {
		if cur, ok := a.currentAdapterOK(); ok {
			biz = cur
		} else {
			biz = vis[0]
		}
		a.Wizard.BusinessGUID = model.NormalizeGUID(biz.GUID)
		a.Wizard.Gateway = strings.TrimSpace(firstOr(biz.Gateways))
	}
	if _, ok := wizardAdapterByGUID(vis, a.Wizard.InternetGUID); !ok {
		egress := a.overviewEgress()
		inet, ok := egressPreferredAdapter(vis, egress)
		if !ok || (inet.Name == biz.Name && len(vis) > 1) {
			inet = vis[0]
			for _, ad := range vis {
				if ad.Name != biz.Name {
					inet = ad
					break
				}
			}
		}
		a.Wizard.InternetGUID = model.NormalizeGUID(inet.GUID)
	}
	if a.Wizard.Step < 0 || a.Wizard.Step > 2 {
		a.Wizard.Step = 0
	}
	if a.Wizard.Err == "没有可见网卡，请先刷新网卡信息" && len(vis) > 0 {
		a.Wizard.Err = ""
	}
}

// openRouteWizard opens the split-routing wizard. It reads the local routing
// table (off the UI thread when a window exists) so the egress impact shown
// rests on an actual reading; the professional route window stays available.
func (a *App) openRouteWizard() {
	a.prepareRouteWizard()
	a.overviewRefreshTableAsync()
	a.openWindow("route-wizard", "内网分流向导 - NetShift", 940, 820, 760, 580, a.RouteWizardView)
}

func (a *App) wizardSetInternetByChoice(choice string) {
	ad, ok := wizardAdapterByChoice(a.adapters, choice)
	if !ok {
		a.Wizard.Err = "所选互联网卡不在可见网卡列表中"
		return
	}
	if model.NormalizeGUID(ad.GUID) == a.Wizard.InternetGUID {
		return
	}
	a.Wizard.InternetGUID = model.NormalizeGUID(ad.GUID)
	a.Wizard.Step = 0
	a.Wizard.Err = ""
	a.Wizard.planGen++
	a.setStatus("已选择互联网卡 [" + ad.Name + "]")
}

func (a *App) wizardSetBusinessByChoice(choice string) {
	ad, ok := wizardAdapterByChoice(a.adapters, choice)
	if !ok {
		a.Wizard.Err = "所选业务卡不在可见网卡列表中"
		return
	}
	if model.NormalizeGUID(ad.GUID) == a.Wizard.BusinessGUID {
		return
	}
	a.Wizard.BusinessGUID = model.NormalizeGUID(ad.GUID)
	a.Wizard.Gateway = strings.TrimSpace(firstOr(ad.Gateways))
	if a.Wizard.Gateway == "" {
		a.Wizard.Gateway = routing.GatewayFor(ad.Gateways, a.savedGatewayForLocation(), "")
	}
	a.Wizard.Step = 0
	a.Wizard.Err = ""
	a.Wizard.planGen++
	a.setStatus("已选择业务卡 [" + ad.Name + "]，下一跳网关 " + emptyDash(a.Wizard.Gateway))
}

func (a *App) wizardToggleTarget(t routing.Target) {
	a.Wizard.Targets = toggleRouteWizardTarget(a.Wizard.Targets, t)
	a.Wizard.Step = 0
	a.Wizard.Err = ""
	a.Wizard.planGen++
	state := "已选择"
	if !hasRouteWizardTarget(a.Wizard.Targets, t) {
		state = "已移除"
	}
	a.setStatus(state + "网段 " + t.CIDR() + fmt.Sprintf("，已选 %d 个", len(a.Wizard.Targets)))
}

func (a *App) wizardAddCustomTarget() {
	input := strings.TrimSpace(a.Wizard.CustomNet)
	if input == "" {
		a.Wizard.Err = "请填写自定义网段（如 10.20.0.0/16）"
		return
	}
	t, err := routing.ParseTarget(input, "255.255.255.0")
	if err != nil {
		a.Wizard.Err = err.Error()
		return
	}
	if hasRouteWizardTarget(a.Wizard.Targets, t) {
		a.Wizard.CustomNet = ""
		a.Wizard.Err = "网段 " + t.CIDR() + " 已在已选列表中"
		return
	}
	a.Wizard.Targets = append(a.Wizard.Targets, t)
	a.Wizard.CustomNet = ""
	a.Wizard.Step = 0
	a.Wizard.Err = ""
	a.Wizard.planGen++
	a.setStatus("✓ 已添加自定义网段 " + t.CIDR())
}

func (a *App) wizardLoadCombo(name string) {
	a.overviewEnsureSettings()
	idx := a.Overview.Settings.FindCombo(name)
	if idx < 0 {
		a.Wizard.Err = "找不到命名组合：" + name
		return
	}
	c := a.Overview.Settings.RouteWizardCombos[idx]
	if c.BusinessGUID != "" {
		if _, ok := wizardAdapterByGUID(a.adapters, c.BusinessGUID); !ok {
			a.Wizard.Err = "命名组合引用的业务卡 GUID " + c.BusinessGUID + " 已不存在，请重新选择业务卡"
			return
		}
	}
	if c.InternetGUID != "" {
		if _, ok := wizardAdapterByGUID(a.adapters, c.InternetGUID); !ok {
			a.Wizard.Err = "命名组合引用的互联网卡 GUID " + c.InternetGUID + " 已不存在，请重新选择互联网卡"
			return
		}
	}
	if c.BusinessGUID != "" {
		a.Wizard.BusinessGUID = model.NormalizeGUID(c.BusinessGUID)
	}
	if c.InternetGUID != "" {
		a.Wizard.InternetGUID = model.NormalizeGUID(c.InternetGUID)
	}
	a.Wizard.Targets = targetsFromRouteNets(c.Networks)
	a.Wizard.Gateway = strings.TrimSpace(c.Gateway)
	a.Wizard.RemoveDefault = c.RemoveDefault
	a.Wizard.ComboName = c.Name
	a.Wizard.SelectedCombo = c.Name
	a.Wizard.Step = 0
	a.Wizard.Err = ""
	a.Wizard.planGen++
	a.setStatus("✓ 已载入命名组合 [" + c.Name + "]")
}

func (a *App) wizardSaveCombo() {
	a.overviewEnsureSettings()
	name := strings.TrimSpace(a.Wizard.ComboName)
	if name == "" {
		a.Wizard.Err = "请填写命名组合名称"
		return
	}
	biz, ok := a.wizardBusinessAdapter()
	if !ok {
		a.Wizard.Err = "请先选择有效的业务卡再保存命名组合"
		return
	}
	inet, ok := a.wizardInternetAdapter()
	if !ok {
		a.Wizard.Err = "请先选择有效的互联网卡再保存命名组合"
		return
	}
	if strings.EqualFold(inet.GUID, biz.GUID) || len(a.Wizard.Targets) == 0 {
		a.Wizard.Err = "请分别选择两张不同网卡并添加至少一个业务网段"
		return
	}
	if a.store == nil {
		a.Wizard.Err = "无法保存命名组合：存储未初始化"
		return
	}
	combo := model.RouteWizardCombo{
		Name:          name,
		InternetGUID:  model.NormalizeGUID(inet.GUID),
		BusinessGUID:  model.NormalizeGUID(biz.GUID),
		Networks:      routeNetsFromTargets(a.Wizard.Targets),
		Gateway:       strings.TrimSpace(a.Wizard.Gateway),
		RemoveDefault: a.Wizard.RemoveDefault,
		UpdatedAt:     time.Now(),
	}
	next := a.Overview.Settings.Clone()
	next.Normalize()
	next.UpsertCombo(combo)
	next.Normalize()
	if err := a.store.SaveSettings(next); err != nil {
		a.Wizard.Err = "保存命名组合失败：" + err.Error()
		a.Overview.SettingsErr = err.Error()
		a.setStatus("✗ " + a.Wizard.Err)
		return
	}
	a.Overview.Settings = next
	a.Overview.SettingsLoaded = true
	a.Overview.SettingsErr = ""
	a.Wizard.Err = ""
	a.Wizard.ComboName = name
	a.Wizard.SelectedCombo = name
	a.setStatus("✓ 已保存命名组合 [" + name + "]")
}

// 生成独立计划，保留主窗口中已经选中网卡的未提交草稿。
func (a *App) wizardBuildPlan(biz netcfg.Adapter) (routing.Plan, []routing.Target, string) {
	gw := strings.TrimSpace(a.Wizard.Gateway)
	if gw == "" {
		gw = strings.TrimSpace(firstOr(biz.Gateways))
	}
	targets := append([]routing.Target(nil), a.Wizard.Targets...)
	for i := range targets {
		targets[i].Direct = routing.IsDirectOn(biz.IPv4, biz.Masks, targets[i].Net, targets[i].Mask)
	}
	plan := routing.Plan{
		Adapter:     biz.Name,
		IfIndex:     a.routeAdapterIndex(biz),
		InterfaceIP: routing.InterfaceIP(gw, biz.IPv4, biz.Masks),
		Identity:    routeIdentityOf(biz),
		Targets:     targets,
		Gateway:     gw,
		KeepDefault: !a.Wizard.RemoveDefault,
	}
	return plan, targets, gw
}

// wizardReview freezes the review independently of the professional route editor.
type wizardReview struct {
	plan                     routing.Plan
	internet                 routing.AdapterIdentity
	assessment               routing.Assessment
	at                       time.Time
	generation, professional uint64
	selection, selectedGUID  string
}

func (a *App) wizardPreparePlan() {
	w := &a.Wizard
	w.Err, w.Step, w.review = "", 0, nil
	w.planGen++
	biz, ok := a.wizardBusinessAdapter()
	if !ok {
		w.Err = "请选择有效的业务卡"
		return
	}
	inet, ok := a.wizardInternetAdapter()
	if !ok || model.NormalizeGUID(inet.GUID) == model.NormalizeGUID(biz.GUID) {
		w.Err = "互联网卡和业务卡必须是两张不同的可用网卡"
		return
	}
	if len(w.Targets) == 0 {
		w.Err = "请至少选择一个内网业务网段"
		return
	}
	plan, _, gw := a.wizardBuildPlan(biz)
	if err := plan.Validate(); err != nil {
		w.Err = err.Error()
		return
	}
	w.Gateway = gw
	review := &wizardReview{
		plan: plan, internet: routeIdentityOf(inet), generation: w.planGen, professional: a.Route.previewGen,
		selection: a.adapter, selectedGUID: a.adapterGUID,
	}
	read := a.routeReader()
	w.readGen++
	gen := w.readGen
	show := func(text string, err error) {
		if gen != w.readGen {
			return
		}
		w.Reading = false
		if review.generation != w.planGen {
			return
		}
		a.overviewSetTable(text, err)
		if err != nil {
			w.Err = "读取路由表失败：" + err.Error()
			a.setStatus("✗ " + w.Err)
			return
		}
		review.at = a.Overview.TableAt
		review.assessment = routing.Assess(plan, a.Overview.TableEntries, a.routeLocalAddresses())
		if err := review.assessment.Blocking(); err != nil {
			w.Err = err.Error()
			return
		}
		w.Step, w.review = 1, review
		a.setStatus(fmt.Sprintf("✓ 已核对 %d 个网段，计划执行 %d 条命令", len(plan.Targets), review.assessment.ChangeCount()))
	}
	if a.main == nil {
		show(read())
		return
	}
	w.Reading = true
	if !a.async("正在读取 IPv4 路由表并生成分流计划…", func() (string, error) {
		text, err := read()
		a.post(func() { show(text, err) })
		return "", nil
	}) {
		w.Reading = false
	}
}

func (a *App) wizardConfirmApply() {
	w := &a.Wizard
	r := w.review
	if w.Step != 1 || r == nil || w.Reading || a.busyNow() {
		w.Err = "请先核对精确计划"
		return
	}
	if _, ok := a.wizardBusinessAdapter(); !ok {
		w.Err = "业务卡已不在可见列表中，未执行任何命令"
		return
	}
	if a.adapter != r.selection || a.adapterGUID != r.selectedGUID {
		w.Err = "当前选中网卡已变化，未执行任何命令；请返回重新核对精确计划"
		return
	}
	inet, ok := a.wizardInternetAdapter()
	if !ok || w.planGen != r.generation || a.Route.previewGen != r.professional ||
		!strings.EqualFold(inet.GUID, r.internet.GUID) || !strings.EqualFold(w.BusinessGUID, r.plan.Identity.GUID) ||
		w.RemoveDefault == r.plan.KeepDefault || strings.TrimSpace(w.Gateway) != r.plan.Gateway ||
		!slices.Equal(routeNetsFromTargets(w.Targets), routeNetsFromTargets(r.plan.Targets)) {
		w.Err = "网卡或分流计划已变化，请重新核对"
		return
	}
	read := a.routeLiveAdapters()
	job := routeJob{
		plan: r.plan, targets: r.plan.Targets, stamp: r.assessment.Fingerprint(),
		exe: a.routeExecutor(a.routeLocalAddresses()), note: routeApplyNote(r.plan.Targets),
		site: a.profileLocation(), sysName: a.Form.Computer,
		live: func() ([]netcfg.Adapter, error) {
			list, err := read()
			if err != nil {
				return nil, err
			}
			ad, found := wizardAdapterByGUID(list, r.internet.GUID)
			if !found || !ad.Up || ad.Index != r.internet.IfIndex || !slices.Equal(ad.IPv4, r.internet.IPs) || !slices.Equal(ad.Masks, r.internet.Masks) {
				return nil, fmt.Errorf("互联网卡状态已变化，已停止执行，请重新核对")
			}
			return list, nil
		},
	}
	w.Err, w.Step, w.result = "", 2, nil
	finish := func(run *routing.Run, logErr error) {
		a.Route.Last, a.Route.LogErr = run, logErr
		if run.Status.Changed() {
			a.Route.Undo = run.Record()
		}
		if run.Table != "" {
			a.overviewSetTable(run.Table, nil)
		}
		if w.review == r {
			w.result = run
		}
		a.setStatus(routeStatus(run.Summary(), logErr))
	}
	if a.main == nil {
		finish(a.runRoutePlan(job))
		return
	}
	if !a.async("正在配置内网分流路由…", func() (string, error) {
		run, logErr := a.runRoutePlan(job)
		a.post(func() { finish(run, logErr) })
		return "", nil
	}) {
		w.Step = 1
	}
}

// wizardPredictEgress computes the before/after default egress from the
// cached routing table without touching the machine. It follows exactly what
// B1's Assess will delete: the active default route through the business
// card's gateway on the business card's interface.
func (a *App) wizardPredictEgress() (before, after EgressInfo, note string) {
	before = a.overviewEgress()
	if !before.Read || before.State == EgressError {
		return before, before, "路由表尚未读取或读取失败，暂不能计算出口影响"
	}
	if !a.Wizard.RemoveDefault {
		return before, before, "默认保留现有默认出口，不删除任何默认路由"
	}
	biz, ok := a.wizardBusinessAdapter()
	if !ok {
		return before, before, "业务卡未选择，无法计算删除默认路由后的出口"
	}
	gw := strings.TrimSpace(a.Wizard.Gateway)
	if gw == "" {
		gw = strings.TrimSpace(firstOr(biz.Gateways))
	}
	if gw == "" {
		return before, before, "未填写下一跳网关，不会删除默认路由"
	}
	iface := routing.InterfaceIP(gw, biz.IPv4, biz.Masks)
	filtered := make([]routing.RouteEntry, 0, len(a.Overview.TableEntries))
	for _, e := range a.Overview.TableEntries {
		if !e.Persistent && isDefaultRouteEntry(e) &&
			strings.TrimSpace(e.Gateway) == gw && strings.TrimSpace(e.Interface) == iface {
			continue
		}
		filtered = append(filtered, e)
	}
	after = deriveDefaultEgress(a.allAdapters, filtered, true, before.TableAt, nil)
	note = fmt.Sprintf("显式选择删除业务卡 [%s] 经 %s 的默认出口（接口 %s）", biz.Name, gw, iface)
	return before, after, note
}

// wizardTargetsImpact lists how each selected network would be reached after
// the plan: directly on the business card or through its gateway.
func (a *App) wizardTargetsImpact() []string {
	biz, ok := a.wizardBusinessAdapter()
	if !ok {
		return []string{"业务卡未选择"}
	}
	gw := strings.TrimSpace(a.Wizard.Gateway)
	if gw == "" {
		gw = strings.TrimSpace(firstOr(biz.Gateways))
	}
	out := make([]string, 0, len(a.Wizard.Targets))
	for _, t := range a.Wizard.Targets {
		if routing.IsDirectOn(biz.IPv4, biz.Masks, t.Net, t.Mask) {
			out = append(out, t.CIDR()+"：与业务卡 ["+biz.Name+"] 直连，不添加路由")
		} else {
			out = append(out, t.CIDR()+"：经业务卡 ["+biz.Name+"] 网关 "+emptyDash(gw)+" 转发")
		}
	}
	return out
}

func wizardRestoreText() string {
	return "恢复方式：应用后在「内网分流路由」点击「撤销上次分流」，按执行记录逆向删除本次新增的路由、恢复被删除的默认路由并逐条回读确认；外部改动过的路由会保留。"
}
