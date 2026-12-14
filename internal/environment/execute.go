package environment

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"netshift/internal/configsvc"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/routing"
	"netshift/internal/sysnet"
)

// Executor is the system boundary of the environment package. Production
// fills it with netcfg, configsvc, routing and sysnet; tests inject fakes.
type Executor struct {
	ReadAdapters func() ([]netcfg.Adapter, error)
	// Config is the boundary configsvc.Execute uses for every adapter write
	// and read-back (the single-adapter path's own write functions).
	Config     configsvc.Executor
	ConfigOpts configsvc.ExecuteOptions
	// Routes runs and reads the routing table; Local is filled in from the
	// adapters read at the time of the call.
	Routes routing.Executor
	// ReadTable reads `route print -4`; nil means Routes.ReadTable.
	ReadTable func() (string, error)
	// ReadProxy / WriteProxy are the system proxy boundary (sysnet).
	ReadProxy  func() (ProxyConfig, error)
	WriteProxy func(ProxyConfig) error
	// SaveSnapshot persists the combined snapshot before any write; a
	// failure blocks the write.
	SaveSnapshot func(Snapshot) error
	// SaveExit / DropExit persist the active exit-restoration record.
	SaveExit func(ExitRecord) error
	DropExit func(envID string) error
	Now      func() time.Time
}

// Status is how an environment apply ended.
type Status string

const (
	StatusVerified     Status = "已验证"   // 所有改动项都已写入并回读验证
	StatusNoChange     Status = "无需变更"  // 系统已符合环境，未写入
	StatusBlocked      Status = "已阻止"   // 未执行任何写入
	StatusDrift        Status = "需重新确认" // 系统在预览后已变化，未写入
	StatusCompensated  Status = "失败已补偿" // 某步失败，本次已确认改变的项目已全部恢复
	StatusPartial      Status = "部分完成"  // 某步失败，且有项目未补偿成功或状态未定
	StatusExitVerified Status = "已恢复原值" // 退出环境，全部恢复
	StatusExitNothing  Status = "无需恢复"  // 退出环境，没有待恢复项
	StatusExitPartial  Status = "部分恢复"  // 退出环境，有项目未恢复
)

// ItemResult is one item's honest outcome in a report.
type ItemResult struct {
	Label   string
	Field   string
	Action  string
	Planned ItemState
	Outcome string
	Detail  string
}

// Result is what Execute or RestoreExit did and learned.
type Result struct {
	Status     Status
	Err        error
	Plan       *Plan
	Items      []ItemResult
	Routes     *routing.Run
	Exit       *ExitRecord
	SnapshotID string
	Warnings   []string
	// EnvName is the environment the result belongs to, for the report.
	EnvName string
}

// Outcome words of one item.
const (
	OutVerified    = "已验证"
	OutNoChange    = "无需变更"
	OutKept        = "保持"
	OutNotRun      = "未执行"
	OutFailed      = "失败"
	OutNotApplied  = "未生效"
	OutCompensated = "已补偿"
	OutUndoFailed  = "补偿失败"
	OutExternal    = "外部已更改，保留"
)

// Summary is the one-line report the status bar shows.
func (r Result) Summary() string {
	mark := "✓ "
	switch r.Status {
	case StatusVerified:
		mark = "✓ "
	case StatusNoChange, StatusExitNothing, StatusExitVerified:
		mark = "✓ "
	case StatusBlocked, StatusDrift, StatusCompensated, StatusPartial, StatusExitPartial:
		mark = "✗ "
	}
	head := string(r.Status)
	if r.Err != nil {
		head += "：" + r.Err.Error()
	}
	if len(r.Warnings) > 0 {
		head += "（" + strings.Join(r.Warnings, "；") + "）"
	}
	return mark + head
}

// Details lists the non-trivial item outcomes (verified, compensated,
// failed, external) for the report panel.
func (r Result) Details() []string {
	var out []string
	for _, it := range r.Items {
		switch it.Outcome {
		case OutKept, "":
			continue
		}
		line := it.Label + " " + it.Field + "：" + it.Outcome
		if it.Detail != "" {
			line += "（" + it.Detail + "）"
		}
		out = append(out, line)
	}
	return out
}

// outcomeOfItem is the item's outcome as the preview left it.
func outcomeOfItem(it Item) (string, string) {
	switch it.State {
	case ItemKeep:
		return OutKept, it.Detail
	case ItemMatch:
		return OutNoChange, it.Detail
	case ItemBlocked:
		return OutNotRun, it.Detail
	default:
		return "", ""
	}
}

func setItemOutcome(res *Result, label, field, outcome, detail string) {
	for i := range res.Items {
		if res.Items[i].Label == label && res.Items[i].Field == field {
			res.Items[i].Outcome = outcome
			if detail != "" || res.Items[i].Detail == "" {
				res.Items[i].Detail = detail
			}
			return
		}
	}
}

func adapterPlanOf(env *Environment, op *AdapterOp, live netcfg.Adapter) configsvc.Plan {
	target := targetOf(live.Name, op.Applied, op.Scope)
	req := requestOf(target)
	prev := ""
	if target.AddressMode == model.ModeAuto && !live.DHCP && len(live.IPv4) > 0 {
		prev = live.IPv4[0]
	}
	in := configsvc.Intent{
		Source:     "环境「" + env.Name + "」",
		Adapter:    live,
		Target:     target,
		Request:    req,
		Write:      configsvc.WriteFull,
		PrevStatic: prev,
	}
	return configsvc.NewPlan(in, live)
}

func outcomeText(out configsvc.Outcome) (string, string) {
	switch {
	case out.Err != nil:
		return OutFailed, out.Err.Error()
	case out.Success():
		return OutVerified, ""
	case out.NothingToDo:
		return OutNoChange, ""
	case out.Empty:
		return OutNoChange, ""
	default:
		return OutNotApplied, out.Summary()
	}
}

// Execute runs the confirmed plan of env against the system. It reads the
// live system, re-freezes the plan and refuses when the fingerprint differs
// from the confirmed preview (drift). It then persists the combined
// snapshot and the exit record before the first write, applies the adapters
// in environment order, the split routes, then the system proxy, and on any
// failure compensates only what this run confirmed it changed, keeping
// external changes and reporting each item honestly.
func (ex Executor) Execute(ctx context.Context, env *Environment, active *ExitRecord, confirmed string) Result {
	var res Result
	res.Items = []ItemResult{}
	if env != nil {
		res.EnvName = env.Name
	}
	if err := env.Validate(); err != nil {
		res.Status, res.Err = StatusBlocked, fmt.Errorf("环境无效，未执行任何写入：%w", err)
		return res
	}
	if err := ctx.Err(); err != nil {
		res.Status, res.Err = StatusBlocked, fmt.Errorf("已取消，未执行任何写入：%w", err)
		return res
	}
	live, err := ex.ReadLive()
	if err != nil {
		res.Status, res.Err = StatusBlocked, fmt.Errorf("读取网卡信息失败，未执行任何写入：%w", err)
		return res
	}
	now := ex.now()
	fresh := Build(env, live, active, now)
	res.Plan = fresh
	for _, it := range fresh.Items {
		oc, detail := outcomeOfItem(it)
		res.Items = append(res.Items, ItemResult{Label: it.Label, Field: it.Field, Action: it.Action, Planned: it.State, Outcome: oc, Detail: detail})
	}
	if fresh.Fingerprint != confirmed {
		res.Status, res.Err = StatusDrift, fmt.Errorf("系统状态在预览后已变化，未执行任何写入，请重新预览并确认")
		return res
	}
	if len(fresh.Blockers) > 0 {
		res.Status, res.Err = StatusBlocked, fmt.Errorf("%s", strings.Join(fresh.Blockers, "；"))
		return res
	}
	if fresh.NoChange {
		res.Status = StatusNoChange
		return res
	}

	// Combined snapshot and exit record are persisted before any write: a
	// failure there blocks the whole apply, so no change is ever made
	// without a record to restore it.
	snap := buildSnapshot(env, fresh, live, now)
	rec, notes := mergeExitRecord(env, fresh, active, now)
	res.Warnings = append(res.Warnings, notes...)
	if ex.SaveSnapshot != nil {
		if err := ex.SaveSnapshot(*snap); err != nil {
			res.Status, res.Err = StatusBlocked, fmt.Errorf("保存组合快照失败，未执行任何写入：%w", err)
			return res
		}
	}
	res.SnapshotID = snap.ID
	if ex.SaveExit != nil {
		if err := ex.SaveExit(*rec); err != nil {
			res.Status, res.Err = StatusBlocked, fmt.Errorf("保存退出恢复记录失败，未执行任何写入：%w", err)
			return res
		}
	}
	res.Exit = rec

	var (
		completed      []*AdapterOp
		failed         bool
		failErr        error
		failField      = ""
		failLabel      = ""
		routesChanged  bool
		routeUncertain bool
		routesUndo     *routing.UndoRecord
		proxyChanged   bool
	)

	// 1. Adapters, in environment order. Each one is frozen and its identity
	// checked against a fresh read right before it is written.
	for _, op := range fresh.Adapters {
		label := adapterLabel(op)
		if op.NothingToDo {
			for _, f := range []string{FieldAddress, FieldDNS, FieldMetric} {
				if op.Scope&modelScopeOfField(f) != 0 {
					setItemOutcome(&res, label, f, OutNoChange, "")
				}
			}
			continue
		}
		if failed {
			break
		}
		if err := ctx.Err(); err != nil {
			failed, failErr, failLabel = true, err, label
			break
		}
		ads, rerr := ex.ReadAdapters()
		if rerr != nil {
			failed, failErr, failLabel = true, fmt.Errorf("读取网卡信息失败，未执行任何写入：%w", rerr), label
			break
		}
		liveAd, found := findByGUID(ads, guidKey(op.GUID))
		if !found {
			failed, failLabel = true, label
			failErr = fmt.Errorf("网卡 GUID %s 不在当前系统中，未执行任何写入", op.GUID)
			break
		}
		if why := op.Identity.Check(liveAd); why != "" {
			failed, failLabel = true, label
			failErr = fmt.Errorf("网卡 [%s] 身份已变化（%s），未执行任何写入", op.Identity.Name, why)
			break
		}
		// 用组合预览的原始读数判断漂移，不能把刚发生的外部修改当作已确认基线。
		plan := adapterPlanOf(env, op, op.Live)
		if drift := plan.Drift(liveAd); drift != "" {
			failed, failLabel = true, label
			failErr = fmt.Errorf("写入前配置已变化（%s），请重新预览", drift)
			break
		}
		out := configsvc.Execute(ctx, plan, ex.Config, ex.ConfigOpts)
		if out.Written && out.Changed {
			completed = append(completed, op)
		}
		oc, detail := outcomeText(out)
		for _, f := range []string{FieldAddress, FieldDNS, FieldMetric} {
			if op.Scope&modelScopeOfField(f) != 0 {
				setItemOutcome(&res, label, f, oc, detail)
			}
		}
		if !out.Success() && !out.NothingToDo {
			failed, failLabel = true, label
			if out.Err != nil {
				failErr = out.Err
			} else {
				failErr = fmt.Errorf("%s", out.Summary())
			}
			if out.Result.Status != configsvc.StatusVerified && !out.Lease.Success() {
				failField = strings.Join(scopeFieldNames(op.Scope), "、")
			}
			break
		}
	}

	// 2. Split routes, through the adapter they name.
	if !failed && fresh.Routes != nil {
		oc, detail, changed, undoRec := ex.runRoutes(ctx, env, fresh.Routes, live, rec, active)
		routeUncertain = oc == OutUndoFailed
		setItemOutcome(&res, "分流路由", FieldRoutes, oc, detail)
		if oc == OutVerified || oc == OutNotApplied {
			routesChanged = changed
			routesUndo = undoRec
		}
		if oc != OutVerified && oc != OutNoChange {
			failed, failLabel = true, "分流路由"
			failErr = fmt.Errorf("%s", detail)
		}
	}

	// 3. System proxy, last: it depends on nothing else.
	if !failed && ctx.Err() != nil {
		failed, failErr = true, ctx.Err()
	}
	if !failed && fresh.Proxy != nil {
		oc, detail, changed := ex.runProxy(fresh.Proxy)
		setItemOutcome(&res, "系统代理", FieldProxy, oc, detail)
		// 写入成功但回读失败也必须核对归属并补偿，不能丢弃退出记录。
		proxyChanged = changed
		if oc != OutVerified && oc != OutNoChange {
			failed, failLabel = true, "系统代理"
			failErr = fmt.Errorf("%s", detail)
		}
	}

	if !failed {
		res.Status = StatusVerified
		res.Exit = rec
		rerr := ex.completeSnapshot(snap, fresh, "已验证", "")
		res.Warnings = append(res.Warnings, rerr...)
		return res
	}

	// Failure: compensate in reverse order — proxy, routes, then adapters.
	res.Err = failErr
	if failLabel != "" && !strings.Contains(failErr.Error(), failLabel) {
		res.Err = fmt.Errorf("[%s] %s：%w", failLabel, failField, failErr)
	}
	clean := !routeUncertain

	if proxyChanged {
		oc, detail := ex.compensateProxy(fresh.Proxy)
		setItemOutcome(&res, "系统代理", FieldProxy, oc, detail)
		if oc == OutCompensated || oc == OutNoChange {
			proxyChanged = false
			if rec.Proxy != nil {
				if oc == OutCompensated || detail == "已回到原值" {
					// The proxy no longer owes anything for this item; the
					// record keeps what it had before this apply.
					rec.Proxy = nil
				}
			}
		} else {
			clean = false
		}
	}

	if routesChanged && routesUndo != nil && !routesUndo.Empty() {
		oc, detail, left := ex.compensateRoutes(routesUndo, fresh.Routes.AdapterGUID)
		setItemOutcome(&res, "分流路由", FieldRoutes, oc, detail)
		if oc == OutCompensated || oc == OutNoChange {
			routesChanged = false
			rec.Routes = nil
		} else {
			clean = false
			rec.Routes = RouteExitOf(left, fresh.Routes.AdapterGUID)
			if active != nil {
				rec.Routes = mergeRouteExit(active.Routes.Clone(), rec.Routes)
			}
		}
	}

	// Adapters, last completed first.
	for i := len(completed) - 1; i >= 0; i-- {
		op := completed[i]
		label := adapterLabel(op)
		orig := rec.Adapter(op.GUID)
		if orig == nil {
			continue
		}
		// 本轮失败恢复到更新前，退出整个环境时才恢复到首次进入前。
		attempt := &AdapterOriginal{GUID: op.GUID, Name: op.Name, Before: op.Before, Applied: op.Applied, Scope: op.Scope}
		restoreScope := op.Scope
		if !rec.Routes.Unset() && (routeUncertain || routesChanged) && guidKey(rec.Routes.AdapterGUID) == guidKey(op.GUID) {
			// 撤销仍需按原接口地址确认身份，先保留该网卡的地址、网关和模式。
			restoreScope &^= modelScopeOfField(FieldAddress)
		}
		results, left := ex.restoreAdapter(ctx, op.GUID, attempt, restoreScope)
		if restoreScope != op.Scope {
			left |= op.Scope &^ restoreScope
			results[FieldAddress] = fieldOutcome{OutUndoFailed, "待分流路由撤销后再恢复接口地址"}
		}
		for _, f := range []string{FieldAddress, FieldDNS, FieldMetric} {
			if r, ok := results[f]; ok {
				setItemOutcome(&res, label, f, r.outcome, r.detail)
				if r.outcome != OutCompensated && r.outcome != OutNoChange && r.outcome != OutExternal {
					clean = false
				}
			}
		}
		// What is still owed keeps its original value in the record.
		orig.Scope = (orig.Scope &^ op.Scope) | left
	}
	// Operations that never completed (never ran, or their write changed
	// nothing) changed nothing, so they owe nothing back: drop their fields
	// from the record rather than ask for a pointless restore at exit.
	doneKeys := map[string]bool{}
	for _, op := range completed {
		doneKeys[guidKey(op.GUID)] = true
	}
	for _, op := range fresh.Adapters {
		if doneKeys[guidKey(op.GUID)] {
			continue
		}
		if orig := rec.Adapter(op.GUID); orig != nil {
			orig.Scope &^= op.Scope
		}
	}
	// 新的变更仍待补偿时，也要保留之前已生效的环境中未被此次接管的字段。
	if active != nil {
		for _, prev := range active.Adapters {
			if orig := rec.Adapter(prev.GUID); orig != nil {
				unaffected := prev.Scope &^ orig.Scope
				applyFields(&orig.Applied, prev.Applied, unaffected)
				orig.Scope |= unaffected
			}
		}
		if rec.Proxy == nil && active.Proxy != nil {
			prior := *active.Proxy
			rec.Proxy = &prior
		}
		if rec.Routes == nil {
			rec.Routes = active.Routes.Clone()
		}
	}
	// Drop adapters that owe nothing any more.
	kept := rec.Adapters[:0]
	for _, a := range rec.Adapters {
		if a.Scope != 0 {
			kept = append(kept, a)
		}
	}
	rec.Adapters = kept

	if clean {
		res.Status = StatusCompensated
	} else {
		res.Status = StatusPartial
	}
	if clean {
		// Everything is back where it was: the record goes back to what it
		// was before this apply (the previous active record, if any).
		if active != nil && !active.Empty() {
			if rerr := ex.saveExit(*active); rerr != nil {
				res.Warnings = append(res.Warnings, "退出恢复记录未能恢复为原记录："+rerr.Error())
			}
			res.Exit = active
		} else {
			if rerr := ex.dropExit(env.ID); rerr != nil {
				res.Warnings = append(res.Warnings, "退出恢复记录未能删除："+rerr.Error())
			}
			res.Exit = nil
		}
		werrs := ex.completeSnapshot(snap, fresh, string(res.Status)+"："+res.Err.Error(), "")
		res.Warnings = append(res.Warnings, werrs...)
		return res
	}
	rec.Pending = pendingNotes(res)
	if rerr := ex.saveExit(*rec); rerr != nil {
		res.Warnings = append(res.Warnings, "退出恢复记录未能保存："+rerr.Error())
	}
	res.Exit = rec
	werrs := ex.completeSnapshot(snap, fresh, string(res.Status)+"："+res.Err.Error(), "")
	res.Warnings = append(res.Warnings, werrs...)
	return res
}

func (ex Executor) saveExit(rec ExitRecord) error {
	if ex.SaveExit == nil {
		return nil
	}
	return ex.SaveExit(rec)
}

func (ex Executor) dropExit(envID string) error {
	if ex.DropExit == nil {
		return nil
	}
	return ex.DropExit(envID)
}

func pendingNotes(res Result) []string {
	var out []string
	for _, it := range res.Items {
		if it.Outcome == OutUndoFailed || it.Outcome == OutFailed || it.Outcome == OutNotApplied || it.Outcome == OutExternal {
			out = append(out, it.Label+" "+it.Field+"："+it.Outcome)
		}
	}
	return out
}

func adapterLabel(op *AdapterOp) string {
	name := strings.TrimSpace(op.Name)
	switch {
	case name != "" && strings.TrimSpace(op.Role) != "":
		return name + "（" + op.Role + "）"
	case name != "":
		return name
	default:
		return op.GUID
	}
}

func modelScopeOfField(field string) model.Scope {
	switch field {
	case FieldAddress:
		return model.ScopeMode | model.ScopeAddresses | model.ScopeGateways
	case FieldDNS:
		return model.ScopeDNS
	case FieldMetric:
		return model.ScopeMetric
	}
	return 0
}

func scopeFieldNames(scope model.Scope) []string {
	var out []string
	for _, f := range []struct {
		field string
		scope model.Scope
	}{{FieldAddress, model.ScopeMode}, {FieldDNS, model.ScopeDNS}, {FieldMetric, model.ScopeMetric}} {
		if scope&f.scope != 0 {
			out = append(out, f.field)
		}
	}
	return out
}

// runRoutes executes the frozen routing operation.
func (ex Executor) runRoutes(ctx context.Context, env *Environment, op *RouteOp, live Live, rec *ExitRecord, active *ExitRecord) (outcome, detail string, changed bool, undoRec *routing.UndoRecord) {
	if err := ctx.Err(); err != nil {
		return OutNotRun, "已取消：" + err.Error(), false, nil
	}
	ads, err := ex.ReadAdapters()
	if err != nil {
		return OutNotApplied, "读取网卡信息失败，未写入分流路由：" + err.Error(), false, nil
	}
	local := localOf(ads)
	rex := ex.Routes
	rex.Local = func() []routing.LocalAddress { return local }
	switch op.Kind {
	case RouteUndo:
		// Restoring the original value of the routes: undo what this
		// environment added earlier, guarded by the adapter's identity.
		ids := make([]routing.AdapterIdentity, 0, len(ads))
		for _, ad := range ads {
			ids = append(ids, routeIdentityOf(ad))
		}
		if why := op.Undo.Identity.Check(ids, op.Undo.InterfaceIP); why != "" {
			return OutNotApplied, "网卡身份已变化（" + why + "），未撤销分流路由", false, nil
		}
		run := rex.Undo(*op.Undo)
		if run == nil {
			return OutNoChange, "", false, nil
		}
		switch run.Status {
		case routing.StatusVerified:
			return OutVerified, run.Summary(), false, nil
		case routing.StatusNoChange:
			return OutNoChange, run.Summary(), false, nil
		default:
			left := remainingUndo(op.Undo, run)
			return OutNotApplied, run.Summary(), false, left
		}
	}
	ad, found := findByGUID(ads, guidKey(op.AdapterGUID))
	if !found {
		return OutNotApplied, fmt.Sprintf("分流路由指定的网卡 GUID %s 不在当前系统中", op.AdapterGUID), false, nil
	}
	ids := []routing.AdapterIdentity{routeIdentityOf(ad)}
	if why := op.Plan.Identity.Check(ids, op.Plan.InterfaceIP); why != "" {
		return OutNotApplied, "网卡身份已变化（" + why + "），未写入分流路由", false, nil
	}
	run := rex.Execute(op.Plan, op.Stamp)
	switch run.Status {
	case routing.StatusVerified:
		undoRec = run.Record()
		changed = undoRec != nil
		if changed {
			merged := mergeRouteExit(rec.Routes, RouteExitOf(undoRec, op.AdapterGUID))
			rec.Routes = merged
			if rerr := ex.saveExit(*rec); rerr != nil {
				// 交给统一补偿阶段处理，撤销失败时仍要保存剩余记录。
				return OutNotApplied, "保存退出恢复记录失败：" + rerr.Error(), true, undoRec
			}
		}
		return OutVerified, run.Summary(), changed, undoRec
	case routing.StatusNoChange:
		return OutNoChange, run.Summary(), false, nil
	case routing.StatusCompensated:
		// routing.Executor already undid everything this run owned.
		return OutFailed, run.Summary(), false, nil
	default:
		left := run.Record()
		if left != nil {
			rec.Routes = mergeRouteExit(rec.Routes, RouteExitOf(left, op.AdapterGUID))
			return OutNotApplied, run.Summary(), true, left
		}
		if run.Status == routing.StatusUndetermined || run.Status == routing.StatusPartial {
			return OutUndoFailed, run.Summary(), false, nil
		}
		return OutNotApplied, run.Summary(), false, nil
	}
}

// mergeRouteExit keeps the earlier owed routes and adds what the new run
// changed.
func mergeRouteExit(old *RouteExit, add *RouteExit) *RouteExit {
	if add == nil {
		return old
	}
	if old == nil {
		return add
	}
	out := old.Clone()
	out.Added = append(out.Added, add.Added...)
	if add.RemovedDefault != nil && out.RemovedDefault == nil {
		c := *add.RemovedDefault
		out.RemovedDefault = &c
		out.DefaultPersistent = add.DefaultPersistent
	}
	return out
}

// remainingUndo is the part of rec an undo run did not reverse.
func remainingUndo(rec *routing.UndoRecord, run *routing.Run) *routing.UndoRecord {
	if rec == nil {
		return nil
	}
	out := *rec
	n := len(rec.Added)
	var left []routing.RouteEntry
	for i, s := range run.Steps {
		if i >= n {
			break
		}
		if s.State != routing.StepDone && s.State != routing.StepSkipped {
			left = append(left, rec.Added[n-1-i])
		}
	}
	out.Added = left
	if n < len(run.Steps) {
		if s := run.Steps[n]; s.State == routing.StepDone || s.State == routing.StepSkipped {
			out.RemovedDefault = nil
		}
	}
	if out.Empty() {
		return nil
	}
	return &out
}

// envProxyWriteResult separates an independent notification failure from a
// real write error returned by the proxy boundary.
func envProxyWriteResult(err error) (notifyWarn string, writeErr error) {
	if err == nil {
		return "", nil
	}
	var ne *sysnet.ProxyNotifyError
	if errors.As(err, &ne) {
		if ne == nil || ne.Err == nil {
			return "系统代理通知失败", nil
		}
		return "系统代理通知失败：" + ne.Err.Error(), nil
	}
	return "", err
}

// runProxy applies or restores the system proxy with a read-back. It reuses
// sysnet's validation, scope, endpoint normalization and target matching.
func (ex Executor) runProxy(op *ProxyOp) (outcome, detail string, changed bool) {
	if ex.ReadProxy == nil || ex.WriteProxy == nil {
		return OutNotApplied, "系统代理读写未配置", false
	}
	if err := sysnet.ValidateProxyConfig(op.Target); err != nil {
		return OutNotApplied, "系统代理配置无效：" + err.Error(), false
	}
	cur, err := ex.ReadProxy()
	if err != nil {
		return OutNotApplied, "读取系统代理失败：" + err.Error(), false
	}
	scope := sysnet.NormalizeProxyScope(op.Target.Scope)
	if cur.Account != nil {
		if err := cur.Account.CheckWrite(scope); err != nil {
			return OutNotApplied, "系统代理操作账户检查未通过：" + err.Error(), false
		}
	}
	if sysnet.MatchesTarget(cur, op.Target) {
		return OutNoChange, "", false
	}
	if !sysnet.MatchesTarget(cur, op.Before) {
		return OutNotApplied, "系统代理已被外部修改（当前 " + cur.Text() + "），未写入", false
	}
	notifyWarn, writeErr := envProxyWriteResult(ex.WriteProxy(op.Target))
	if writeErr != nil {
		// A partial multi-scope write may have happened: let the failure path
		// verify and compensate through the same read/restore path.
		return OutFailed, "写入系统代理失败：" + writeErr.Error(), true
	}
	after, err := ex.ReadProxy()
	if err != nil {
		detail := "写入系统代理后回读失败：" + err.Error()
		if notifyWarn != "" {
			detail += "；" + notifyWarn
		}
		return OutNotApplied, detail, true
	}
	if !sysnet.MatchesTarget(after, op.Target) {
		detail := "写入系统代理后回读不一致（当前 " + after.Text() + "）"
		if notifyWarn != "" {
			detail += "；" + notifyWarn
		}
		return OutNotApplied, detail, true
	}
	return OutVerified, notifyWarn, true
}

// proxyScopeEndpoint returns one scope's endpoint from a full config.
func proxyScopeEndpoint(cfg ProxyConfig, scope sysnet.ProxyScope) sysnet.ProxyEndpoint {
	if scope == sysnet.ProxyScopeWinHTTP {
		return cfg.WinHTTPEndpoint()
	}
	return cfg.Endpoint()
}

// setProxyEndpoint returns cfg with one scope's endpoint replaced.
func setProxyEndpoint(cfg ProxyConfig, scope sysnet.ProxyScope, ep sysnet.ProxyEndpoint) ProxyConfig {
	out := sysnet.NormalizeConfig(cfg)
	if scope == sysnet.ProxyScopeWinHTTP {
		w := ep
		if !w.Enabled {
			w = sysnet.ProxyEndpoint{}
		}
		out.WinHTTP = &w
		return out
	}
	out.Enabled, out.Server, out.Override, out.PAC = ep.Enabled, ep.Server, ep.Override, ep.PAC
	return out
}

// compensateProxy puts the proxy back when it still holds what this run set.
// Multi-scope writes are compensated per scope: a scope that still holds the
// target is restored, a scope already back at its before value is skipped,
// and an externally changed scope is kept and reported.
func (ex Executor) compensateProxy(op *ProxyOp) (outcome, detail string) {
	if ex.ReadProxy == nil || ex.WriteProxy == nil {
		return OutUndoFailed, "系统代理读写未配置"
	}
	if err := sysnet.ValidateProxyConfig(op.Before); err != nil {
		return OutUndoFailed, "系统代理原值无效：" + err.Error()
	}
	cur, err := ex.ReadProxy()
	if err != nil {
		return OutUndoFailed, "补偿前读取系统代理失败：" + err.Error()
	}
	scope := sysnet.NormalizeProxyScope(op.Before.Scope)
	if cur.Account != nil {
		if err := cur.Account.CheckWrite(scope); err != nil {
			return OutUndoFailed, "系统代理操作账户检查未通过，未恢复：" + err.Error()
		}
		if op.Before.Account != nil && !cur.Account.SameAccount(*op.Before.Account) {
			return OutUndoFailed, "操作账户已变化，拒绝恢复系统代理"
		}
	}
	var toRestore []sysnet.ProxyScope
	external := false
	for _, sc := range sysnet.SortedScopes(scope) {
		curEP := proxyScopeEndpoint(cur, sc)
		beforeEP := proxyScopeEndpoint(op.Before, sc)
		targetEP := proxyScopeEndpoint(op.Target, sc)
		switch {
		case sysnet.EndpointSame(curEP, beforeEP):
		case sysnet.EndpointSame(curEP, targetEP):
			toRestore = append(toRestore, sc)
		default:
			external = true
		}
	}
	if len(toRestore) == 0 {
		if external {
			return OutExternal, "系统代理已被外部修改（当前 " + cur.Text() + "），保留"
		}
		return OutNoChange, "已回到原值"
	}
	var notifyParts []string
	for _, sc := range toRestore {
		desired := setProxyEndpoint(cur, sc, proxyScopeEndpoint(op.Before, sc))
		desired.Scope = sc
		desired.Account = nil
		warn, werr := envProxyWriteResult(ex.WriteProxy(desired))
		if werr != nil {
			return OutUndoFailed, "恢复系统代理（" + sc.Label() + "）失败：" + werr.Error()
		}
		if warn != "" {
			notifyParts = append(notifyParts, warn)
		}
		cur = desired
	}
	after, err := ex.ReadProxy()
	if err != nil {
		return OutUndoFailed, "恢复系统代理后回读失败：" + err.Error()
	}
	for _, sc := range toRestore {
		if !sysnet.EndpointSame(proxyScopeEndpoint(after, sc), proxyScopeEndpoint(op.Before, sc)) {
			return OutUndoFailed, "恢复系统代理后回读不一致（" + sc.Label() + "）"
		}
	}
	notifySuffix := ""
	if len(notifyParts) > 0 {
		notifySuffix = "；" + strings.Join(notifyParts, "；")
	}
	if external {
		return OutExternal, "部分作用域已恢复原值，另有作用域被外部修改而保留（当前 " + after.Text() + "）" + notifySuffix
	}
	return OutCompensated, "已恢复为 " + op.Before.Text() + notifySuffix
}

// compensateRoutes undoes what an earlier successful route step changed.
func (ex Executor) compensateRoutes(rec *routing.UndoRecord, adapterGUID string) (outcome, detail string, left *routing.UndoRecord) {
	ads, err := ex.ReadAdapters()
	if err != nil {
		return OutUndoFailed, "补偿前读取网卡信息失败：" + err.Error(), rec
	}
	ad, ok := findByGUID(ads, guidKey(adapterGUID))
	if !ok || rec.Identity.Check([]routing.AdapterIdentity{routeIdentityOf(ad)}, rec.InterfaceIP) != "" {
		return OutUndoFailed, "网卡身份或接口地址已变化，保留待撤销记录", rec
	}
	local := localOf(ads)
	rex := ex.Routes
	rex.Local = func() []routing.LocalAddress { return local }
	run := rex.Undo(*rec)
	if run == nil {
		return OutNoChange, "已回到原值", nil
	}
	switch run.Status {
	case routing.StatusVerified:
		return OutCompensated, run.Summary(), nil
	case routing.StatusNoChange:
		return OutNoChange, run.Summary(), nil
	default:
		return OutUndoFailed, run.Summary(), remainingUndo(rec, run)
	}
}

// fieldOutcome is one field's compensation result.
type fieldOutcome struct {
	outcome string
	detail  string
}

// restoreAdapter puts back the fields in scope from orig.Before, only while
// the live value is still what the environment set (orig.Applied): an
// external change is kept and reported. It returns each field's outcome and
// the scope that could not be restored.
func (ex Executor) restoreAdapter(ctx context.Context, guid string, orig *AdapterOriginal, scope model.Scope) (map[string]fieldOutcome, model.Scope) {
	out := map[string]fieldOutcome{}
	left := model.Scope(0)
	ads, err := ex.ReadAdapters()
	if err != nil {
		for _, f := range scopeFieldNames(scope) {
			out[f] = fieldOutcome{OutUndoFailed, "读取网卡信息失败：" + err.Error()}
		}
		return out, scope
	}
	ad, found := findByGUID(ads, guidKey(guid))
	if !found {
		for _, f := range scopeFieldNames(scope) {
			out[f] = fieldOutcome{OutUndoFailed, "网卡不在系统中，无法恢复原值"}
		}
		return out, scope
	}
	restore := model.Scope(0)
	for _, f := range scopeFieldNames(scope) {
		fieldScope := modelScopeOfField(f) & scope
		if fieldScope == 0 {
			continue
		}
		switch f {
		case FieldAddress:
			before := RestrictState(orig.Before, model.ScopeMode|model.ScopeAddresses|model.ScopeGateways)
			applied := RestrictState(orig.Applied, model.ScopeMode|model.ScopeAddresses|model.ScopeGateways)
			switch {
			case sameAddress(ad, before):
				out[f] = fieldOutcome{OutNoChange, "已是原值"}
			case sameAddress(ad, applied):
				restore |= model.ScopeMode | (fieldScope &^ model.ScopeMode)
				if before.DHCP {
					restore &^= model.ScopeAddresses | model.ScopeGateways
				}
			default:
				out[f] = fieldOutcome{OutExternal, "地址已被外部修改，保留当前值"}
			}
		case FieldDNS:
			if !ad.DNSMode.Known() {
				out[f] = fieldOutcome{OutUndoFailed, "DNS 来源未读取，无法确认是否仍为环境设置，保留"}
				left |= model.ScopeDNS
				continue
			}
			switch {
			case sameDNS(ad, orig.Before):
				out[f] = fieldOutcome{OutNoChange, "已是原值"}
			case sameDNS(ad, orig.Applied):
				restore |= model.ScopeDNS
			default:
				out[f] = fieldOutcome{OutExternal, "DNS 已被外部修改，保留当前值"}
			}
		case FieldMetric:
			if !ad.InterfaceMetric.Read || ad.InterfaceMetric.Automatic == netcfg.Unknown {
				out[f] = fieldOutcome{OutUndoFailed, "接口跃点来源未读取，无法确认是否仍为环境设置，保留"}
				left |= model.ScopeMetric
				continue
			}
			switch {
			case sameMetric(ad, orig.Before):
				out[f] = fieldOutcome{OutNoChange, "已是原值"}
			case sameMetric(ad, orig.Applied):
				restore |= model.ScopeMetric
			default:
				out[f] = fieldOutcome{OutExternal, "接口跃点已被外部修改，保留当前值"}
			}
		}
	}
	if restore == 0 {
		return out, left
	}
	if err := ctx.Err(); err != nil {
		for _, f := range fieldRestoreNames(restore) {
			out[f] = fieldOutcome{OutUndoFailed, "已取消：" + err.Error()}
		}
		return out, left | restore
	}
	target := targetOf(ad.Name, orig.Before, restore)
	req := requestOf(target)
	plan := configsvc.NewPlan(configsvc.Intent{Source: "恢复原值", Adapter: ad, Target: target, Request: req, Write: configsvc.WriteFull}, ad)
	if err := plan.Validate(); err != nil {
		for _, f := range fieldRestoreNames(restore) {
			out[f] = fieldOutcome{OutUndoFailed, "恢复计划无效：" + err.Error()}
		}
		return out, left | restore
	}
	oc := configsvc.Execute(ctx, plan, ex.Config, ex.ConfigOpts)
	ok := oc.Success() || oc.NothingToDo
	detail := ""
	if !ok {
		if oc.Err != nil {
			detail = oc.Err.Error()
		} else {
			detail = oc.Summary()
		}
	}
	for _, f := range fieldRestoreNames(restore) {
		if ok {
			out[f] = fieldOutcome{OutCompensated, "已恢复原值"}
		} else {
			out[f] = fieldOutcome{OutUndoFailed, "恢复原值失败：" + detail}
			left |= model.ScopeMode | model.ScopeAddresses | model.ScopeGateways
			if f != FieldAddress {
				left |= modelScopeOfField(f)
			}
		}
	}
	if !ok {
		// Only the fields this restore tried and failed to put back stay
		// owed; fields already at their original value or modified
		// externally owe nothing.
		for _, f := range fieldRestoreNames(restore) {
			if out[f].outcome == OutUndoFailed {
				left |= fieldRestoreScope(f)
			}
		}
	}
	return out, left
}

func fieldRestoreNames(scope model.Scope) []string {
	return scopeFieldNames(scope)
}

func fieldRestoreScope(field string) model.Scope {
	switch field {
	case FieldAddress:
		return model.ScopeMode | model.ScopeAddresses | model.ScopeGateways
	case FieldDNS:
		return model.ScopeDNS
	case FieldMetric:
		return model.ScopeMetric
	}
	return 0
}

// sameAddress compares the addressing of a state with a live adapter: the
// mode, and for a static one the IP/mask pairs and the gateway addresses.
func sameAddress(ad netcfg.Adapter, cs model.ConfigState) bool {
	if ad.DHCP != cs.DHCP {
		return false
	}
	if cs.DHCP {
		return true
	}
	if !samePairs(ad.IPv4, ad.Masks, cs.IPv4, cs.Masks) {
		return false
	}
	return sameSet(csGatewayAddrs(cs.Gateways), trimmed(ad.Gateways))
}

func sameDNS(ad netcfg.Adapter, cs model.ConfigState) bool {
	live := StateOf(ad)
	if live.DNSSource != cs.DNSSource {
		return false
	}
	if cs.DNSSource != model.DNSSourceManual {
		return true
	}
	return sameOrder(trimmed(live.DNS), trimmed(cs.DNS))
}

func sameMetric(ad netcfg.Adapter, cs model.ConfigState) bool {
	switch cs.Metric.Mode {
	case model.MetricModeAuto:
		return ad.InterfaceMetric.Automatic == netcfg.Yes
	case model.MetricModeManual:
		return ad.InterfaceMetric.Automatic == netcfg.No && ad.InterfaceMetric.Value == cs.Metric.Value
	}
	return false
}

func csGatewayAddrs(gs []model.Gateway) []string {
	var out []string
	for _, g := range gs {
		if a := strings.TrimSpace(g.Addr); a != "" {
			out = append(out, a)
		}
	}
	return out
}

func trimmed(vs []string) []string {
	var out []string
	for _, v := range vs {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func samePairs(ipsA, masksA, ipsB, masksB []string) bool {
	a := pairSet(ipsA, masksA)
	b := pairSet(ipsB, masksB)
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func pairSet(ips, masks []string) map[string]bool {
	out := map[string]bool{}
	for i, ip := range trimmed(ips) {
		mask := ""
		if i < len(trimmed(masks)) {
			mask = trimmed(masks)[i]
		}
		out[ip+"/"+mask] = true
	}
	return out
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x := append([]string(nil), a...)
	y := append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if !strings.EqualFold(x[i], y[i]) {
			return false
		}
	}
	return true
}

func sameOrder(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// buildSnapshot freezes the complete combination before the first write.
func buildSnapshot(env *Environment, plan *Plan, live Live, now time.Time) *Snapshot {
	sn := &Snapshot{ID: fmt.Sprintf("%s@%s", env.ID, now.UTC().Format("20060102T150405.000000000")),
		EnvironmentID: env.ID, EnvironmentName: env.Name, At: now}
	ops := map[string]*AdapterOp{}
	for _, op := range plan.Adapters {
		ops[guidKey(op.GUID)] = op
	}
	for _, entry := range env.Adapters {
		key := guidKey(entry.GUID)
		sa := SnapshotAdapter{GUID: entry.GUID, Name: entry.Name, Role: entry.Role}
		if ad, ok := findByGUID(live.Adapters, key); ok {
			sa.Name = ad.Name
			sa.Before = StateOf(ad)
		}
		if op := ops[key]; op != nil {
			sa.Scope = op.Scope
			sa.Target = RestrictState(op.Applied, op.Scope)
			sa.Name = op.Name
		}
		sn.Adapters = append(sn.Adapters, sa)
	}
	for _, e := range live.Table {
		if e.Persistent {
			continue
		}
		sn.RoutesBefore = append(sn.RoutesBefore, RouteChange{Dest: e.Dest, Mask: e.Mask, Gateway: e.Gateway, Interface: e.Interface})
	}
	if plan.Routes != nil && plan.Routes.Kind == RouteApply {
		sn.RoutesTargets = append([]RouteTarget(nil), plan.Routes.Spec.Targets...)
		sn.RoutesGateway = strings.TrimSpace(plan.Routes.Spec.Gateway)
	}
	if plan.Proxy != nil {
		before := plan.Proxy.Before
		target := plan.Proxy.Target
		sn.ProxyBefore, sn.ProxyTarget = &before, &target
	}
	_ = live
	return sn
}

// mergeExitRecord builds the exit record of this apply on top of the earlier
// active one: the original values (原值) captured the first time the
// environment touched a field are kept, newly touched fields are captured
// from the live sample, and the applied values follow the new target.
func mergeExitRecord(env *Environment, plan *Plan, active *ExitRecord, now time.Time) (*ExitRecord, []string) {
	var rec *ExitRecord
	if active != nil {
		rec = active.Clone()
	} else {
		rec = &ExitRecord{EnvironmentID: env.ID, EnvironmentName: env.Name, At: now}
	}
	if rec.At.IsZero() {
		rec.At = now
	}
	rec.EnvironmentName = env.Name
	rec.Pending = nil
	var notes []string
	for _, op := range plan.Adapters {
		if op.NothingToDo {
			continue
		}
		orig := rec.Adapter(op.GUID)
		if orig == nil {
			orig = &AdapterOriginal{GUID: op.GUID}
			rec.Adapters = append(rec.Adapters, orig)
		}
		orig.Name = op.Name
		captured := CaptureScope(op.Live) & op.Scope
		if lost := op.Scope &^ captured; lost != 0 {
			for _, f := range scopeFieldNames(lost) {
				notes = append(notes, adapterLabel(op)+" 的 "+f+" 读取不可用，退出时无法恢复原值")
			}
		}
		newFields := captured &^ orig.Scope
		if newFields != 0 {
			applyFields(&orig.Before, op.Before, newFields)
		}
		orig.Scope |= captured
		applyFields(&orig.Applied, op.Applied, op.Scope)
	}
	if plan.Proxy != nil {
		switch plan.Proxy.Kind {
		case ActionApply:
			if rec.Proxy == nil {
				rec.Proxy = &ProxyExit{Before: plan.Proxy.Before}
			}
			rec.Proxy.Applied = plan.Proxy.Target
		case ActionRestore:
			if rec.Proxy != nil {
				rec.Proxy.Applied = plan.Proxy.Target
			}
		}
	}
	return rec, notes
}

// completeSnapshot records the verdict and the read-back samples on the
// combined snapshot, once the execution is done.
func (ex Executor) completeSnapshot(snap *Snapshot, plan *Plan, result string, _ string) []string {
	if ex.SaveSnapshot == nil {
		return nil
	}
	done := snap.Clone()
	done.Result = result
	done.DoneAt = ex.now()
	if done.ProxyTarget != nil && ex.ReadProxy != nil {
		if p, err := ex.ReadProxy(); err == nil {
			after := p
			done.ProxyAfter = &after
		}
	}
	for i := range done.Adapters {
		for _, op := range plan.Adapters {
			if guidKey(op.GUID) != guidKey(done.Adapters[i].GUID) {
				continue
			}
			if ads, err := ex.ReadAdapters(); err == nil {
				if ad, ok := findByGUID(ads, guidKey(op.GUID)); ok {
					after := StateOf(ad)
					done.Adapters[i].After = &after
				}
			}
		}
	}
	if err := ex.SaveSnapshot(*done); err != nil {
		return []string{"组合快照回写失败：" + err.Error()}
	}
	return nil
}
