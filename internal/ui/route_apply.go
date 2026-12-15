package ui

import (
	"fmt"
	"strings"
	"time"

	"netshift/internal/netcfg"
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

// routeLiveAdapters reads the machine's adapters right before a write: the
// stand-in when a test installed one, else the real list.
func (a *App) routeLiveAdapters() func() ([]netcfg.Adapter, error) {
	if a.Route.liveAdapters != nil {
		return a.Route.liveAdapters
	}
	return netcfg.List
}

// routeLocalAddresses lists every IPv4 address the machine holds, with its
// mask, interface index and adapter name: what tells a direct network from
// one that needs a route, and a table's interface from an adapter. Called on
// the UI thread; the result is frozen before any background work.
func (a *App) routeLocalAddresses() []routing.LocalAddress {
	if a.Route.local != nil {
		return a.Route.local()
	}
	return localAddressesOf(a.allAdapters)
}

// localAddressesOf is the local address list of an adapter list.
func localAddressesOf(list []netcfg.Adapter) []routing.LocalAddress {
	var out []routing.LocalAddress
	for _, ad := range list {
		out = append(out, routing.LocalAddressesOf(ad.IPv4, ad.Masks, ad.Index, ad.Name)...)
	}
	return out
}

// routeIdentityOf is what ad must still be when a plan made for it runs.
func routeIdentityOf(ad netcfg.Adapter) routing.AdapterIdentity {
	return routing.AdapterIdentity{Name: ad.Name, GUID: ad.GUID, IfIndex: ad.Index,
		IPs: append([]string(nil), ad.IPv4...), Masks: append([]string(nil), ad.Masks...)}
}

// routeExecutor is the split-routing executor over frozen inputs: the command
// runner, the table reader and the address list are all captured here, on
// the UI thread, so nothing in the background reads the app's state.
func (a *App) routeExecutor(local []routing.LocalAddress) routing.Executor {
	frozen := append([]routing.LocalAddress(nil), local...)
	return routing.Executor{Run: a.routeRunner(), ReadTable: a.routeReader(), Local: func() []routing.LocalAddress { return frozen }}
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
	a.refreshRoutePreviewFor("")
}

func (a *App) refreshRoutePreviewFor(window string) {
	title := tr("route.refresh_preview")
	if a.main == nil {
		text, err := a.routeReader()()
		if err != nil {
			a.setActionStatus(window, title, "✗ "+err.Error())
			return
		}
		a.applyRouteTable(text)
		a.setActionStatus(window, title, fmt.Sprintf("✓ 预览已刷新（已核对 %d 条路由）", len(a.Route.Entries)))
		return
	}
	a.asyncAction(window, title, "正在读取 IPv4 路由表…", func() (string, error) {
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

// routeJob is everything a background run needs, frozen on the UI thread:
// the executor, the plan with its targets, the confirmed stamp, the adapter
// identity, the log line's context and the preview generation the result may
// update.
type routeJob struct {
	exe     routing.Executor
	live    func() ([]netcfg.Adapter, error)
	plan    routing.Plan
	targets []routing.Target
	stamp   string
	site    string
	sysName string
	note    string
	gen     uint64
}

// applyRouteWith freezes the plan the user saw and runs it in the
// background: the adapters are read live first and the plan's adapter must
// still be the same (same GUID, index and address) or nothing is written;
// then the executor checks the table against the confirmed plan. The result
// comes back to the UI thread, where it only refreshes the preview if the
// user has not changed it meanwhile.
func (a *App) applyRouteWith(confirmed bool) {
	if !a.permitWrite(true) {
		return
	}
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
	job := routeJob{
		exe:  a.routeExecutor(a.routeLocalAddresses()),
		live: a.routeLiveAdapters(),
		plan: plan, targets: targets, stamp: stamp,
		site: a.profileLocation(), sysName: a.Form.Computer, note: routeApplyNote(targets),
		gen: a.Route.previewGen,
	}
	if a.main == nil {
		run, logErr := a.runRoutePlan(job)
		a.applyRouteResult(run, logErr, job.gen)
		return
	}
	a.async("正在配置内网分流路由…", func() (string, error) {
		run, logErr := a.runRoutePlan(job)
		a.post(func() { a.applyRouteResult(run, logErr, job.gen) })
		return "", nil
	})
}

// checkRouteIdentity reads the adapters live and reports why the plan's
// adapter is no longer the one the plan was made for, with the live
// addresses when it is.
func checkRouteIdentity(live func() ([]netcfg.Adapter, error), ident routing.AdapterIdentity, addr string) ([]routing.LocalAddress, *routing.Run) {
	list, err := live()
	if err != nil {
		return nil, &routing.Run{Status: routing.StatusReadFailed, Err: fmt.Errorf("读取网卡信息失败，未执行任何命令：%w", err)}
	}
	ids := make([]routing.AdapterIdentity, 0, len(list))
	for _, ad := range list {
		ids = append(ids, routeIdentityOf(ad))
	}
	if why := ident.Check(ids, addr); why != "" {
		return nil, &routing.Run{Status: routing.StatusBlocked, Err: fmt.Errorf("网卡 [%s] 身份已变化：%s", ident.Name, why)}
	}
	return localAddressesOf(list), nil
}

// runRoutePlan verifies the adapter, executes the plan against the table and
// writes the log line of a run that changed, or tried to change, the table.
// The log's failure comes back on its own: it never hides the run's outcome.
func (a *App) runRoutePlan(job routeJob) (*routing.Run, error) {
	local, stopped := checkRouteIdentity(job.live, job.plan.Identity, job.plan.InterfaceIP)
	if stopped != nil {
		stopped.Plan = job.plan
		return stopped, nil
	}
	exe := job.exe
	exe.Local = func() []routing.LocalAddress { return local }
	run := exe.Execute(job.plan, job.stamp)
	var logErr error
	switch run.Status {
	case routing.StatusVerified, routing.StatusCompensated, routing.StatusPartial, routing.StatusUndetermined:
		logTargets := make([]store.RouteLogTarget, len(job.targets))
		for i, t := range job.targets {
			logTargets[i] = store.RouteLogTarget{Net: t.Net, Mask: t.Mask, Direct: t.Direct}
		}
		logErr = a.store.AppendLog(store.LogRoutes(time.Now(), job.site, job.sysName, job.plan.Adapter, logTargets, job.plan.Gateway, job.note+routeRunNote(run)))
	}
	return run, logErr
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
		if s.Step.Kind == routing.StepAdd && s.State == routing.StepDone && s.Owned {
			added++
		}
	}
	fmt.Fprintf(&b, "；新增路由 %d 条；结果：%s", added, run.Status.String())
	if run.Err != nil {
		b.WriteString("（" + run.Err.Error() + "）")
	}
	return b.String()
}

// applyRouteResult shows a run's outcome on the UI thread: the table it
// read, the result panel, the undo record of what it left, or the plan to
// confirm again after the table changed. The preview is refreshed from the
// run's plan only while that plan is still what the user sees (gen); the
// status bar gets the summary, with a log failure reported apart.
func (a *App) applyRouteResult(run *routing.Run, logErr error, gen uint64) {
	a.Route.Last = run
	a.Route.LogErr = logErr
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
		if run.Status == routing.StatusBlocked && run.Assessment.Steps != nil {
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
		if run.Table != "" && gen == a.Route.previewGen {
			// The preview now reflects the table as it is after the run.
			asm := routing.Assess(run.Plan, a.Route.Entries, a.routeLocalAddresses())
			a.Route.Steps = asm.Steps
			a.Route.PlanStamp = asm.Fingerprint()
			a.Route.Preview = asm.Commands()
		}
	}
	a.setStatus(routeStatus(run.Summary(), logErr))
}

// routeStatus is the status bar line: the summary, then a log failure apart.
func routeStatus(summary string, logErr error) string {
	if logErr == nil {
		return summary
	}
	return summary + "；操作日志写入失败：" + logErr.Error()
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
// The adapters are read live first and the record's adapter must still be
// the same, or nothing is written.
func (a *App) undoRouteConfirmed() {
	if !a.permitWrite(true) {
		return
	}
	a.Route.ConfirmUndo = false
	rec := a.Route.Undo
	if rec == nil || rec.Empty() {
		a.setStatus("✗ 没有可撤销的分流变更")
		return
	}
	frozen := *rec
	job := routeJob{exe: a.routeExecutor(a.routeLocalAddresses()), live: a.routeLiveAdapters(), site: a.profileLocation(), sysName: a.Form.Computer, gen: a.Route.previewGen}
	if a.main == nil {
		run, logErr := a.runRouteUndo(job, &frozen)
		a.applyUndoResult(run, logErr, job.gen)
		return
	}
	a.async("正在撤销上次分流…", func() (string, error) {
		run, logErr := a.runRouteUndo(job, &frozen)
		a.post(func() { a.applyUndoResult(run, logErr, job.gen) })
		return "", nil
	})
}

func (a *App) runRouteUndo(job routeJob, rec *routing.UndoRecord) (*routing.Run, error) {
	local, stopped := checkRouteIdentity(job.live, rec.Identity, rec.InterfaceIP)
	if stopped != nil {
		return stopped, nil
	}
	exe := job.exe
	exe.Local = func() []routing.LocalAddress { return local }
	run := exe.Undo(*rec)
	var logErr error
	if run.Status != routing.StatusReadFailed {
		logErr = a.store.AppendLog(store.LogRoutes(time.Now(), job.site, job.sysName, rec.Adapter, nil, "", "撤销上次分流；结果："+run.Status.String()+undoDetail(run)))
	}
	return run, logErr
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

// applyUndoResult shows the undo's outcome on the UI thread and keeps only
// what is still left to undo.
func (a *App) applyUndoResult(run *routing.Run, logErr error, gen uint64) {
	if run.Table != "" {
		a.Route.Output = runView(run)
		a.Route.Entries = routing.ParseTable(run.Table)
		a.Route.TableAt = time.Now()
	}
	a.Route.LastUndo = run
	a.Route.LogErr = logErr
	switch run.Status {
	case routing.StatusVerified, routing.StatusNoChange:
		a.Route.Undo = nil
	case routing.StatusPartial, routing.StatusUndetermined:
		a.Route.Undo = remainingUndo(a.Route.Undo, run)
	}
	if run.Status != routing.StatusReadFailed && run.Table != "" && a.Route.Last != nil && a.Route.Last.Plan.Adapter != "" && gen == a.Route.previewGen {
		asm := routing.Assess(a.Route.Last.Plan, a.Route.Entries, a.routeLocalAddresses())
		a.Route.Steps = asm.Steps
		a.Route.PlanStamp = asm.Fingerprint()
		a.Route.Preview = asm.Commands()
	}
	a.setStatus(routeStatus(run.Summary(), logErr))
}

// remainingUndo is the part of rec that an undo run did not reverse. The
// run's steps are rec.Added in reverse order, then the default route; a step
// that failed or whose outcome is unknown stays in.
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
func (a *App) applyDeleteRun(run *routing.Run, logErr error) {
	if run.Table != "" {
		a.Route.Output = runView(run)
		a.Route.Entries = routing.ParseTable(run.Table)
		a.Route.TableAt = time.Now()
	}
	a.Route.Last = run
	a.Route.LogErr = logErr
	a.setStatus(routeStatus(run.Summary(), logErr))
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
