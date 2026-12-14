package environment

import (
	"context"
	"fmt"
	"strings"

	"netshift/internal/routing"
	"netshift/internal/sysnet"
)

// RestoreExit puts back the original values recorded in rec — what an
// applied environment owes back when it is exited. Every item is guarded:
// a field whose live value is no longer what the environment set is an
// external change and is kept; a field already at its original value is
// skipped. What cannot be restored stays in the record, which is saved with
// what is still owed (or dropped once nothing is). Nothing is read or
// written outside the injected boundaries.
func (ex Executor) RestoreExit(ctx context.Context, rec *ExitRecord) Result {
	res := Result{Items: []ItemResult{}}
	if rec != nil {
		res.EnvName = rec.EnvironmentName
	}
	if rec == nil || rec.Empty() {
		res.Status = StatusExitNothing
		res.Exit = rec
		return res
	}
	if err := ctx.Err(); err != nil {
		res.Status, res.Err = StatusExitPartial, fmt.Errorf("已取消：%w", err)
		res.Exit = rec
		return res
	}
	work := rec.Clone()
	res.Exit = work
	restored, failed := 0, 0

	// Split routes first: undoing them needs the adapter identity as it was
	// when they were added, so it runs before the adapter's addresses are
	// put back. routing.Executor.Undo does its own external-change checks.
	if work.Routes != nil && !work.Routes.Unset() {
		oc, detail, left := ex.undoExitRoutes(ctx, work.Routes)
		res.Items = append(res.Items, ItemResult{Label: "分流路由", Field: FieldRoutes, Action: ActionRestore.String(), Outcome: oc, Detail: detail})
		switch oc {
		case OutCompensated:
			restored++
			work.Routes = nil
		case OutNoChange, OutExternal:
			work.Routes = nil
		default:
			failed++
			work.Routes = left
		}
	}

	// Adapters, in the record's order.
	for _, orig := range work.Adapters {
		if orig.Scope == 0 {
			continue
		}
		label := strings.TrimSpace(orig.Name)
		if label == "" {
			label = orig.GUID
		}
		scope := orig.Scope
		if !work.Routes.Unset() && guidKey(work.Routes.AdapterGUID) == guidKey(orig.GUID) {
			scope &^= modelScopeOfField(FieldAddress)
		}
		results, left := ex.restoreAdapter(ctx, orig.GUID, orig, scope)
		if scope != orig.Scope {
			left |= orig.Scope &^ scope
			results[FieldAddress] = fieldOutcome{OutUndoFailed, "待分流路由撤销后再恢复接口地址"}
		}
		for _, f := range scopeFieldNames(orig.Scope) {
			r, ok := results[f]
			if !ok {
				continue
			}
			res.Items = append(res.Items, ItemResult{Label: label, Field: f, Action: ActionRestore.String(), Outcome: r.outcome, Detail: r.detail})
			switch r.outcome {
			case OutCompensated:
				restored++
			case OutNoChange, OutExternal:
				// nothing owed for this field any more
			default:
				failed++
			}
		}
		orig.Scope = left
	}
	kept := work.Adapters[:0]
	for _, a := range work.Adapters {
		if a.Scope != 0 {
			kept = append(kept, a)
		}
	}
	work.Adapters = kept

	// System proxy.
	if work.Proxy != nil {
		oc, detail := ex.restoreExitProxy(work.Proxy)
		res.Items = append(res.Items, ItemResult{Label: "系统代理", Field: FieldProxy, Action: ActionRestore.String(), Outcome: oc, Detail: detail})
		switch oc {
		case OutCompensated:
			restored++
			work.Proxy = nil
		case OutNoChange, OutExternal:
			work.Proxy = nil
		default:
			failed++
		}
	}

	if failed > 0 {
		res.Status = StatusExitPartial
		res.Err = fmt.Errorf("%d 项未能恢复，已保留在退出恢复记录中", failed)
		work.Pending = exitPending(res)
		if err := ex.saveExit(*work); err != nil {
			res.Warnings = append(res.Warnings, "退出恢复记录未能保存："+err.Error())
		}
		return res
	}
	if restored > 0 {
		res.Status = StatusExitVerified
	} else {
		res.Status = StatusExitNothing
	}
	if work.Empty() {
		if err := ex.dropExit(rec.EnvironmentID); err != nil {
			res.Warnings = append(res.Warnings, "退出恢复记录未能删除："+err.Error())
		} else {
			res.Exit = nil
		}
	} else {
		if err := ex.saveExit(*work); err != nil {
			res.Warnings = append(res.Warnings, "退出恢复记录未能保存："+err.Error())
		}
	}
	return res
}

func exitPending(res Result) []string {
	var out []string
	for _, it := range res.Items {
		if it.Outcome == OutUndoFailed || it.Outcome == OutFailed || it.Outcome == OutNotApplied {
			out = append(out, it.Label+" "+it.Field+"："+it.Outcome)
		}
	}
	return out
}

// undoExitRoutes undoes the routes recorded in re, guarded by the adapter's
// identity.
func (ex Executor) undoExitRoutes(ctx context.Context, re *RouteExit) (outcome, detail string, left *RouteExit) {
	if err := ctx.Err(); err != nil {
		return OutUndoFailed, "已取消：" + err.Error(), re
	}
	ads, err := ex.ReadAdapters()
	if err != nil {
		return OutUndoFailed, "读取网卡信息失败：" + err.Error(), re
	}
	ids := make([]routing.AdapterIdentity, 0, len(ads))
	for _, ad := range ads {
		ids = append(ids, routeIdentityOf(ad))
	}
	if why := re.Identity().Check(ids, re.InterfaceIP); why != "" {
		return OutUndoFailed, "网卡身份已变化（" + why + "），未撤销分流路由", re
	}
	local := localOf(ads)
	rex := ex.Routes
	rex.Local = func() []routing.LocalAddress { return local }
	rec := re.UndoRecord(ex.now())
	run := rex.Undo(*rec)
	if run == nil {
		return OutNoChange, "", nil
	}
	switch run.Status {
	case routing.StatusVerified:
		return OutCompensated, run.Summary(), nil
	case routing.StatusNoChange:
		return OutNoChange, run.Summary(), nil
	default:
		var leftRec *routing.UndoRecord
		if run.Status == routing.StatusReadFailed || run.Status == routing.StatusBlocked {
			leftRec = rec
		} else {
			leftRec = remainingUndo(rec, run)
		}
		if leftRec == nil || leftRec.Empty() {
			return OutUndoFailed, run.Summary(), re
		}
		return OutUndoFailed, run.Summary(), RouteExitOf(leftRec, re.AdapterGUID)
	}
}

// restoreExitProxy puts the system proxy back per scope: a scope whose live
// value is still what the environment set is restored, one already at its
// original value is skipped, and an externally changed scope is kept and
// reported. The same validation, account guard and endpoint matching as the
// proxy page are used.
func (ex Executor) restoreExitProxy(pe *ProxyExit) (outcome, detail string) {
	if ex.ReadProxy == nil || ex.WriteProxy == nil {
		return OutUndoFailed, "系统代理读写未配置"
	}
	if err := sysnet.ValidateProxyConfig(pe.Before); err != nil {
		return OutUndoFailed, "系统代理原值无效：" + err.Error()
	}
	cur, err := ex.ReadProxy()
	if err != nil {
		return OutUndoFailed, "读取系统代理失败：" + err.Error()
	}
	scope := sysnet.NormalizeProxyScope(pe.Before.Scope)
	if cur.Account != nil {
		if err := cur.Account.CheckWrite(scope); err != nil {
			return OutUndoFailed, "系统代理操作账户检查未通过，未恢复：" + err.Error()
		}
		if pe.Before.Account != nil && !cur.Account.SameAccount(*pe.Before.Account) {
			return OutUndoFailed, "系统代理原值快照属于账户「" + pe.Before.Account.Display() + "」，当前操作账户「" + cur.Account.Display() + "」不一致，拒绝跨账户恢复"
		}
	}
	var toRestore, external []sysnet.ProxyScope
	for _, sc := range sysnet.SortedScopes(scope) {
		curEP := proxyScopeEndpoint(cur, sc)
		beforeEP := proxyScopeEndpoint(pe.Before, sc)
		appliedEP := proxyScopeEndpoint(pe.Applied, sc)
		switch {
		case sysnet.EndpointSame(curEP, beforeEP):
		case sysnet.EndpointSame(curEP, appliedEP):
			toRestore = append(toRestore, sc)
		default:
			external = append(external, sc)
		}
	}
	if len(toRestore) == 0 {
		if len(external) > 0 {
			return OutExternal, "系统代理已被外部修改（当前 " + cur.Text() + "），保留"
		}
		return OutNoChange, "已是原值"
	}
	var notifyParts []string
	for _, sc := range toRestore {
		desired := setProxyEndpoint(cur, sc, proxyScopeEndpoint(pe.Before, sc))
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
		if !sysnet.EndpointSame(proxyScopeEndpoint(after, sc), proxyScopeEndpoint(pe.Before, sc)) {
			return OutUndoFailed, "恢复系统代理后回读不一致（" + sc.Label() + "）"
		}
	}
	notifySuffix := ""
	if len(notifyParts) > 0 {
		notifySuffix = "；" + strings.Join(notifyParts, "；")
	}
	if len(external) > 0 {
		return OutCompensated, "已恢复部分作用域，外部修改保留（当前 " + after.Text() + "）" + notifySuffix
	}
	return OutCompensated, "已恢复为 " + pe.Before.Text() + notifySuffix
}

// ActiveRecords lists the environments whose original values are still owed
// back, in the order they were applied.
func (s *State) ActiveRecords() []*ExitRecord {
	if s == nil {
		return nil
	}
	return append([]*ExitRecord(nil), s.Active...)
}
