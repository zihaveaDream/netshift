package ui

import (
	"fmt"
	"strings"
	"time"

	"netshift/internal/routing"
	"netshift/internal/store"
)

// routeRunner is what runs the route commands: the screen's stand-in when a
// test installed one, else the real command runner.
func (a *App) routeRunner() routing.Runner {
	if a.Route.run != nil {
		return a.Route.run
	}
	return routing.LiveRunner()
}

// routeReader is what reads `route print -4`: the screen's stand-in when a
// test installed one, else the real table.
func (a *App) routeReader() func() (string, error) {
	if a.Route.readTable != nil {
		return a.Route.readTable
	}
	return routing.Table
}

// routeLocalAddresses lists every IPv4 address the machine holds, with its
// mask, interface index and adapter name: what tells a direct network from
// one that needs a route, and a table's interface from an adapter.
func (a *App) routeLocalAddresses() []routing.LocalAddress {
	if a.Route.local != nil {
		return a.Route.local()
	}
	var out []routing.LocalAddress
	for _, ad := range a.allAdapters {
		out = append(out, routing.LocalAddressesOf(ad.IPv4, ad.Masks, ad.Index, ad.Name)...)
	}
	return out
}

// routeExecutor is the split-routing executor wired to the real system, or
// to whatever a test installed.
func (a *App) routeExecutor() routing.Executor {
	return routing.Executor{Run: a.routeRunner(), ReadTable: a.routeReader(), Local: a.routeLocalAddresses}
}

// applyRouteTable installs a freshly read table: the manager tab shows it
// and the preview is checked against it.
func (a *App) applyRouteTable(text string) {
	a.Route.Output = text
	a.Route.Entries = routing.ParseTable(text)
	a.Route.TableAt = time.Now()
	a.computeRoute()
}

// refreshRoutePreview reads the routing table and checks the preview against
// it. Without a window (tests) it reads synchronously; with one, the read
// runs off the UI thread and the preview is updated when it completes. 执行
// later re-reads the table and compares the plan with the one shown, so a
// change in between is caught before any command runs.
func (a *App) refreshRoutePreview() {
	if a.main == nil {
		text, err := a.routeReader()()
		if err != nil {
			a.setStatus("✗ " + err.Error())
			return
		}
		a.applyRouteTable(text)
		a.setStatus(fmt.Sprintf("✓ 预览已刷新（已核对 %d 条路由）", len(a.Route.Entries)))
		return
	}
	a.async("正在读取 IPv4 路由表…", func() (string, error) {
		text, err := a.routeReader()()
		if err != nil {
			return "", err
		}
		a.post(func() { a.applyRouteTable(text) })
		return fmt.Sprintf("预览已刷新（已核对 %d 条路由）", len(routing.ParseTable(text))), nil
	})
}

// applyRoute runs the plan the user last saw (app.go); confirmRouteApply
// runs the plan shown after the table changed.
func (a *App) confirmRouteApply() { a.applyRouteWith(true) }

// cancelRouteConfirm drops the plan shown after the table changed and goes
// back to the preview.
func (a *App) cancelRouteConfirm() {
	a.Route.Pending = nil
	a.computeRoute()
	a.setStatus("已放弃本次变更，请刷新预览后重新确认")
}

func (a *App) applyRouteWith(confirmed bool) {
	ad := a.currentAdapter()
	if ad.Name == "" {
		a.setStatus("✗ 没有可用的网卡")
		return
	}
	plan, targets := a.buildRoutePlan(ad)
	if err := plan.Validate(); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	stamp := a.Route.PlanStamp
	if confirmed {
		if a.Route.Pending == nil {
			a.setStatus("✗ 没有待确认的路由变更")
			return
		}
		stamp = a.Route.Pending.Fingerprint()
	}
	site, sysName := a.profileLocation(), a.Form.Computer
	note := routeApplyNote(targets)
	if a.main == nil {
		a.applyRouteRun(a.runRoutePlan(plan, targets, stamp, site, sysName, note))
		return
	}
	a.async("正在配置内网分流路由…", func() (string, error) {
		run := a.runRoutePlan(plan, targets, stamp, site, sysName, note)
		a.post(func() { a.applyRouteRun(run) })
		return "", nil
	})
}

// runRoutePlan executes the plan against the table and writes the log line
// of a run that changed, or tried to change, the table.
func (a *App) runRoutePlan(plan routing.Plan, targets []routing.Target, stamp, site, sysName, note string) *routing.Run {
	run := a.routeExecutor().Execute(plan, stamp)
	switch run.Status {
	case routing.StatusVerified, routing.StatusCompensated, routing.StatusPartial:
		logTargets := make([]store.RouteLogTarget, len(targets))
		for i, t := range targets {
			logTargets[i] = store.RouteLogTarget{Net: t.Net, Mask: t.Mask, Direct: t.Direct}
		}
		_ = a.store.AppendLog(store.LogRoutes(time.Now(), site, sysName, plan.Adapter, logTargets, plan.Gateway, note+routeRunNote(run)))
	}
	return run
}

// routeRunNote is the log note of a run's outcome, after the targets' note.
func routeRunNote(run *routing.Run) string {
	var b strings.Builder
	if run.Plan.KeepDefault {
		b.WriteString("；默认路由保留")
	} else {
		for _, s := range run.Steps {
			if s.Step.Kind == routing.StepDeleteDefault {
				b.WriteString("；默认路由：" + s.State.String())
			}
		}
	}
	added := 0
	for _, s := range run.Steps {
		if s.Step.Kind == routing.StepAdd && s.State == routing.StepDone {
			added++
		}
	}
	fmt.Fprintf(&b, "；新增路由 %d 条；结果：%s", added, run.Status.String())
	if run.Err != nil {
		b.WriteString("（" + run.Err.Error() + "）")
	}
	return b.String()
}

// applyRouteRun shows a run's outcome: the table it read, the result panel,
// the undo record of what it left, or the plan to confirm again after the
// table changed. The status bar gets the summary.
func (a *App) applyRouteRun(run *routing.Run) {
	a.Route.Last = run
	if run.Table != "" {
		a.Route.Output = runView(run)
		a.Route.Entries = routing.ParseTable(run.Table)
		a.Route.TableAt = time.Now()
	}
	switch run.Status {
	case routing.StatusDrift:
		asm := run.Assessment
		a.Route.Pending = &asm
		a.Route.Steps = asm.Steps
		a.Route.Preview = nil
		a.Route.Err = ""
		if err := asm.Blocking(); err != nil {
			a.Route.Err = err.Error()
		} else {
			a.Route.Preview = asm.Commands()
		}
	case routing.StatusBlocked, routing.StatusReadFailed:
		a.Route.Err = run.Err.Error()
		if run.Status == routing.StatusBlocked {
			a.Route.Steps = run.Assessment.Steps
			a.Route.Preview = nil
		}
	default:
		a.Route.Pending = nil
		a.Route.Err = ""
		a.Route.Done = true
		if run.Status.Changed() {
			a.Route.Undo = run.Record()
		}
		if run.Table != "" {
			// The preview now reflects the table as it is after the run.
			asm := routing.Assess(run.Plan, a.Route.Entries, a.routeLocalAddresses())
			a.Route.Steps = asm.Steps
			a.Route.PlanStamp = asm.Fingerprint()
			a.Route.Preview = asm.Commands()
		}
	}
	a.setStatus(run.Summary())
}

// runView is the raw view of a run: every command with what it printed,
// then the table it ended with.
func runView(run *routing.Run) string {
	var b strings.Builder
	if len(run.Log) > 0 {
		b.WriteString(strings.Join(run.Log, "\n") + "\n")
	}
	b.WriteString(run.Table)
	return b.String()
}

// commandsOf lists the commands of the steps that run.
func commandsOf(steps []routing.Step) []string {
	var out []string
	for _, s := range steps {
		if s.Kind.Runs() {
			out = append(out, s.Command)
		}
	}
	return out
}

// undoLastRoute asks before undoing the last split route.
func (a *App) undoLastRoute() {
	if a.Route.Undo == nil || a.Route.Undo.Empty() {
		a.setStatus("✗ 没有可撤销的分流变更")
		return
	}
	a.Route.ConfirmUndo = true
	a.invalidateAll()
}

// cancelUndoRoute closes the undo confirmation.
func (a *App) cancelUndoRoute() {
	a.Route.ConfirmUndo = false
	a.invalidateAll()
}

// undoRouteConfirmed undoes what the last run left: the routes it added
// are removed, the default route it removed is added back, each read back.
func (a *App) undoRouteConfirmed() {
	a.Route.ConfirmUndo = false
	rec := a.Route.Undo
	if rec == nil || rec.Empty() {
		a.setStatus("✗ 没有可撤销的分流变更")
		return
	}
	if a.main == nil {
		a.applyUndoRun(a.runRouteUndo(rec))
		return
	}
	a.async("正在撤销上次分流…", func() (string, error) {
		run := a.runRouteUndo(rec)
		a.post(func() { a.applyUndoRun(run) })
		return "", nil
	})
}

func (a *App) runRouteUndo(rec *routing.UndoRecord) *routing.Run {
	run := a.routeExecutor().Undo(*rec)
	if run.Status != routing.StatusReadFailed {
		_ = a.store.AppendLog(store.LogRoutes(time.Now(), a.profileLocation(), a.Form.Computer, rec.Adapter, nil, "", "撤销上次分流；结果："+run.Status.String()+undoDetail(run)))
	}
	return run
}

func undoDetail(run *routing.Run) string {
	var parts []string
	for _, s := range run.Steps {
		switch s.State {
		case routing.StepDone:
			parts = append(parts, s.Step.Kind.String()+" "+s.Step.Command)
		case routing.StepFailed:
			parts = append(parts, s.Step.Kind.String()+"失败："+s.Err.Error())
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "（" + strings.Join(parts, "；") + "）"
}

// applyUndoRun shows the undo's outcome and keeps only what is still left
// to undo.
func (a *App) applyUndoRun(run *routing.Run) {
	if run.Table != "" {
		a.Route.Output = runView(run)
		a.Route.Entries = routing.ParseTable(run.Table)
		a.Route.TableAt = time.Now()
	}
	switch run.Status {
	case routing.StatusVerified, routing.StatusNoChange:
		a.Route.Undo = nil
	case routing.StatusPartial:
		a.Route.Undo = remainingUndo(a.Route.Undo, run)
	}
	if run.Status != routing.StatusReadFailed && a.Route.Last != nil && a.Route.Last.Plan.Adapter != "" && len(a.Route.Entries) > 0 {
		asm := routing.Assess(a.Route.Last.Plan, a.Route.Entries, a.routeLocalAddresses())
		a.Route.Steps = asm.Steps
		a.Route.PlanStamp = asm.Fingerprint()
		a.Route.Preview = asm.Commands()
	}
	a.setStatus(undoSummary(run, a.Route.Undo))
}

// remainingUndo is the part of rec that an undo run did not reverse. The
// run's steps are rec.Added in reverse order, then the default route.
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

// undoSummary is the status bar line of an undo run.
func undoSummary(run *routing.Run, left *routing.UndoRecord) string {
	switch run.Status {
	case routing.StatusReadFailed:
		return "✗ " + run.Err.Error()
	case routing.StatusVerified, routing.StatusNoChange:
		if len(run.Commands()) == 0 {
			return "✓ 上次分流的变更已不存在，无需撤销"
		}
		return "✓ 已撤销上次分流并回读确认：" + strings.Join(run.Commands(), "；")
	case routing.StatusPartial:
		return "✗ 撤销中断：" + run.Err.Error() + "；剩余可再次撤销：" + strings.Join(leftNotes(left), "；")
	}
	return run.Summary()
}

func leftNotes(rec *routing.UndoRecord) []string {
	if rec == nil {
		return nil
	}
	var out []string
	for _, e := range rec.Added {
		out = append(out, "新增 "+e.Dest+"/"+e.Mask+" 经 "+e.Gateway)
	}
	if rec.RemovedDefault != nil {
		out = append(out, "删除默认路由 经 "+rec.RemovedDefault.Gateway)
	}
	return out
}

// undoRecordSummary is the confirmation text of 撤销上次分流.
func undoRecordSummary(rec *routing.UndoRecord) string {
	if rec == nil {
		return ""
	}
	var parts []string
	if n := len(rec.Added); n > 0 {
		parts = append(parts, fmt.Sprintf("删除本次添加的 %d 条路由（%s）", n, strings.Join(addedNames(rec.Added), "、")))
	}
	if rec.RemovedDefault != nil {
		parts = append(parts, "恢复经 "+rec.RemovedDefault.Gateway+" 的默认路由")
	}
	if len(parts) == 0 {
		return ""
	}
	if rec.Adapter != "" {
		return "网卡 [" + rec.Adapter + "]：" + strings.Join(parts, "；")
	}
	return strings.Join(parts, "；")
}

func addedNames(entries []routing.RouteEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Dest+"/"+e.Mask)
	}
	return out
}

// applyDeleteRun shows a single delete's outcome.
func (a *App) applyDeleteRun(run *routing.Run) {
	if run.Table != "" {
		a.Route.Output = runView(run)
		a.Route.Entries = routing.ParseTable(run.Table)
		a.Route.TableAt = time.Now()
	}
	a.Route.Last = run
	a.setStatus(run.Summary())
}

// routeAdapterFor names the adapter holding an interface address the table
// shows, or "" when no adapter has it.
func (a *App) routeAdapterFor(iface string) string {
	iface = strings.TrimSpace(iface)
	if iface == "" {
		return ""
	}
	for _, ad := range a.allAdapters {
		for _, ip := range ad.IPv4 {
			if strings.TrimSpace(ip) == iface {
				return ad.Name
			}
		}
	}
	return ""
}
