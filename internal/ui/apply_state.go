package ui

import (
	"fmt"
	"strings"
	"time"

	"netshift/internal/configsvc"
	"netshift/internal/netcfg"
	"netshift/internal/netdiag"
	"netshift/internal/store"
	"netshift/internal/tasks"
)

// applyTaskTimeout bounds a whole apply: the netsh commands run under
// netcfg's own timeout, the read-backs under theirs; this is the backstop
// that ends a task whose steps or reads hang.
const applyTaskTimeout = 90 * time.Second

// ApplyState is the unified apply path's state: the write scheduler (one
// write per adapter at a time), the plan awaiting confirmation in the
// preview dialog, and the seams a test or a later batch can replace.
type ApplyState struct {
	tasks tasks.Scheduler

	// Pending is the plan shown in the preview dialog, with the IP
	// conflict pre-check's result once it ran.
	Pending *pendingApply

	// live reads the adapters for the preview's diff; nil means the
	// read-back seam (readbackList).
	live func() ([]netcfg.Adapter, error)
	// exec replaces the system boundary wholesale in tests.
	exec *configsvc.Executor
	// snapshot is the persistent-snapshot hook 2E plugs in; nil means only
	// the in-memory rollback snapshot is taken, which cannot fail.
	snapshot func(configsvc.Plan, netcfg.Adapter) (string, error)
	// confirm, when set, decides a plan in place of the default policy
	// (dialog with a window, go-ahead without one).
	confirm func(applyJob)
	// checkConflict is the IP conflict pre-check; nil means netdiag's.
	checkConflict func(ip string, localMACs map[string]bool, timeout time.Duration) netdiag.ConflictResult
}

// applyJob is a plan with the UI's own additions: whether the refreshes
// reload the form, the DHCP history's reason word, and the verified status
// line's head when the entry has a more specific one than the default.
type applyJob struct {
	plan          configsvc.Plan
	overwriteForm bool
	history       string
	done          string // "" = applyDoneWords
}

// pendingApply is the plan the preview dialog shows.
type pendingApply struct {
	Job      applyJob
	Conflict *netdiag.ConflictResult // the pre-check's result, when one ran
	Checking bool                    // the pre-check is running
	Open     bool                    // the dialog is up
}

// submitPlan is the one entry every apply goes through (form, profile,
// tray, advanced page, each page, DHCP restore, rollback): the plan is
// frozen against the adapter as the UI holds it, an already satisfied
// target is reported without a write, the IP conflict pre-check runs when
// the entry's policy asks for it, and the plan is then either shown in the
// preview dialog (with a window) or run (without one). Nothing here writes.
func (a *App) submitPlan(job applyJob) {
	plan := job.plan
	if err := plan.Validate(); err != nil {
		a.setStatus("✗ " + err.Error())
		return
	}
	if plan.NothingToDo {
		a.setStatus("✓ " + plan.Summary())
		return
	}
	ip := ""
	if plan.Intent.ConflictCheck && plan.Request.Adapter != "" && len(plan.Request.IPv4) > 0 {
		ip = strings.TrimSpace(plan.Request.IPv4[0])
	}
	if ip != "" && a.Conflict.Enabled && a.main != nil {
		// The form's static apply: the pre-check comes first, then the
		// preview shows its result.
		a.runConflictCheck(&pendingApply{Job: job, Checking: true}, ip)
		return
	}
	a.decidePlan(&pendingApply{Job: job})
}

// runConflictCheck runs the IP conflict pre-check for pending off the UI
// thread and then decides the plan with the result attached; a pending that
// was replaced or cancelled meanwhile is left alone.
func (a *App) runConflictCheck(pending *pendingApply, ip string) {
	a.Apply.Pending = pending
	localMACs := a.localMACSet()
	check := a.Apply.checkConflict
	if check == nil {
		check = netdiag.CheckConflict
	}
	a.async("正在预检 "+ip+" 是否存在 IP 冲突…", func() (string, error) {
		res := check(ip, localMACs, 1000*time.Millisecond)
		decide := func() {
			if a.Apply.Pending != pending {
				return // superseded by another plan or a cancel
			}
			pending.Checking = false
			pending.Conflict = &res
			a.decidePlan(pending)
		}
		if a.main == nil {
			decide()
		} else {
			a.post(decide)
		}
		return "", nil
	})
}

// decidePlan either hands the plan to the policy override, shows it in the
// preview dialog, or runs it straight away when there is no window to ask.
func (a *App) decidePlan(pending *pendingApply) {
	if a.Apply.confirm != nil {
		a.Apply.Pending = nil
		a.Apply.confirm(pending.Job)
		return
	}
	if a.main == nil {
		a.Apply.Pending = nil
		a.runPlan(pending.Job)
		return
	}
	pending.Open = true
	a.Apply.Pending = pending
	a.invalidateAll()
}

// confirmPendingPlan runs the plan the preview dialog showed.
func (a *App) confirmPendingPlan() {
	pending := a.Apply.Pending
	a.Apply.Pending = nil
	if pending == nil || pending.Checking {
		return
	}
	a.runPlan(pending.Job)
}

// cancelPendingPlan drops the plan the preview dialog showed.
func (a *App) cancelPendingPlan() {
	a.Apply.Pending = nil
	a.setStatus("已取消，未写入任何配置")
}

// runPlan executes a confirmed plan: one write per adapter at a time, the
// in-memory rollback snapshot first, the read-back's callbacks tied to the
// sync generation, and the result posted back only while both still hold.
func (a *App) runPlan(job applyJob) {
	plan := job.plan
	name := plan.Identity.Name
	if name == "" {
		name = plan.Request.Adapter
	}
	task, err := a.Apply.tasks.Begin(tasks.Key(plan.Identity.Key()), applyTaskTimeout)
	if err != nil {
		a.setStatus(fmt.Sprintf("✗ [%s] 正在应用其他配置，请稍候再试", name))
		return
	}
	a.captureSnapshot(name)
	ctx, _, gen := a.armSync(task.Context(), applyTaskTimeout)
	if plan.Target.DHCP {
		// While the lease is pending the passive recorder must leave the
		// adapter to this wait (see syncAdapterDHCP).
		a.markDHCPWait(name, gen)
	}
	in := plan.Intent
	report := applyReport{
		done:    job.done,
		log:     logEntryOf(in),
		history: job.history,
	}
	if report.done == "" {
		report.done = applyDoneWords(in)
	}
	if in.CountProfile != "" {
		report.onVerified = func() error { return a.countProfileUse(in.CountProfile) }
	}
	ex, opts := a.applyExecutor(), a.applyOptions(gen, job.overwriteForm)
	a.async(applyLabel(in), func() (string, error) {
		defer a.Apply.tasks.End(task)
		out := configsvc.Execute(ctx, plan, ex, opts)
		if list := finalShowableList(out); len(list) > 0 {
			a.postAdapterRefreshIf(gen, list, job.overwriteForm)
		}
		if a.main == nil {
			a.applyOutcome(out, job, report, gen, task)
			return "", nil
		}
		a.post(func() { a.applyOutcome(out, job, report, gen, task) })
		return "", nil
	})
}

// applyOutcome shows an execution's result on the UI thread: log and count
// only a verified configuration, each failure on its own, and nothing at
// all once a newer sync or task has taken over.
func (a *App) applyOutcome(out configsvc.Outcome, job applyJob, r applyReport, gen uint64, task *tasks.Task) {
	if !a.Apply.tasks.IsCurrent(task) || !a.syncValid(gen) {
		return
	}
	if job.plan.Target.DHCP {
		a.endDHCPWait(gen)
	}
	if !out.Written {
		switch {
		case out.NothingToDo:
			a.setStatus("✓ " + out.Summary())
		case out.Err != nil:
			a.setStatus("✗ " + out.Err.Error())
		default:
			a.setStatus("✗ 未写入任何配置")
		}
		return
	}
	show := func() {
		var logErr, countErr error
		histErr := ""
		if out.Success() {
			if r.log != "" {
				logErr = a.store.AppendLog(r.log)
			}
			if r.onVerified != nil {
				countErr = r.onVerified()
			}
			if job.plan.Target.DHCP && r.history != "" && out.Lease.HasLease() {
				// The DHCP history is the recorder's own record (1C): its
				// save failure is reported beside the configuration's success,
				// never folded into it.
				before := a.dhcpHistoryErr
				a.recordDHCPFromAdapters(out.Lease.List, r.history, job.plan.Identity.Name)
				if a.dhcpHistoryErr != "" && a.dhcpHistoryErr != before {
					histErr = a.dhcpHistoryErr
				}
			}
		}
		a.RefreshTrayMenu()
		line := outcomeStatusLine(out, job.plan, r, logErr, countErr)
		if histErr != "" {
			line += "；" + histErr
		}
		a.setStatus(line)
	}
	if a.main == nil {
		show()
		return
	}
	a.post(func() {
		if !a.Apply.tasks.IsCurrent(task) || !a.syncValid(gen) {
			return
		}
		show()
	})
}

// finalShowableList is the final sample of the outcome when it is a timely,
// valid picture of the adapter (see Result.Showable / LeaseResult.Showable).
func finalShowableList(out configsvc.Outcome) []netcfg.Adapter {
	if out.Lease.Status != configsvc.LeaseNone {
		if out.Lease.Showable() {
			return out.Lease.List
		}
		return nil
	}
	if out.Result.Showable() {
		return out.Result.List
	}
	return nil
}

// applyExecutor builds the system boundary of an execution from the seams
// (tests) or the package's write and read functions (production).
func (a *App) applyExecutor() configsvc.Executor {
	if a.Apply.exec != nil {
		return *a.Apply.exec
	}
	return configsvc.Executor{
		Write:         writeRequest,
		WriteAddr:     writeAddress,
		WriteGateways: writeGateway,
		WriteDNS:      writeDNS,
		SetMetric:     netcfg.SetAdapterMetric,
		Read:          readbackList,
		SaveSnapshot:  a.Apply.snapshot,
	}
}

// applyOptions carries the UI's poll timings into the execution's read-backs.
func (a *App) applyOptions(gen uint64, overwriteForm bool) configsvc.ExecuteOptions {
	return configsvc.ExecuteOptions{
		Interval:        staticPollEvery,
		StaticTimeout:   staticPollLimit,
		LeaseInterval:   syncPollEvery,
		LeaseFirstDelay: dhcpSampleDelay,
		LeaseTimeout:    syncPollTimeout,
		LeaseSameAfter:  staticPollLimit,
		OnUpdate:        func(list []netcfg.Adapter) { a.postAdapterRefreshIf(gen, list, overwriteForm) },
	}
}

// applyLabel is the status bar's word while the plan runs.
func applyLabel(in configsvc.Intent) string {
	switch in.Source {
	case "方案":
		return "正在应用方案 [" + in.Profile.Name + "]…"
	case "恢复自动获取":
		return "正在恢复 [" + in.Request.Adapter + "] 自动获取 IP 和 DNS…"
	case "回退快照":
		return "正在回退 [" + in.Request.Adapter + "]…"
	case "高级选项":
		return "正在应用高级选项配置到 [" + in.Request.Adapter + "]…"
	case "IP 地址页", "网关页", "DNS 页":
		return "正在仅应用" + in.Source + "…"
	default:
		return "正在应用配置到 [" + in.Request.Adapter + "]…"
	}
}

// applyDoneWords is what the verified status line starts with.
func applyDoneWords(in configsvc.Intent) string {
	switch in.Source {
	case "方案":
		return "已应用方案 " + in.Profile.Name
	case "恢复自动获取":
		return "已恢复 [" + in.Request.Adapter + "] 自动获取"
	case "回退快照":
		return "已回退 [" + in.Request.Adapter + "]"
	case "高级选项":
		if in.Metric != nil {
			return fmt.Sprintf("跃点数已设为 %d，配置已应用到 [%s]", *in.Metric, in.Request.Adapter)
		}
	case "IP 地址页":
		return "已应用 IP 地址页（DNS 未改动）"
	case "网关页":
		return fmt.Sprintf("已应用 %d 个网关", len(in.Request.Gateways))
	case "DNS 页":
		if len(in.Request.DNS) == 0 {
			return "已恢复自动获取 DNS"
		}
		return fmt.Sprintf("已应用 %d 个 DNS 服务器", len(in.Request.DNS))
	}
	return "已应用配置到 [" + in.Request.Adapter + "]"
}

// pageOnlySource reports whether the source is one of the advanced page's
// page-only writes, which never write a log entry.
func pageOnlySource(source string) bool {
	return source == "IP 地址页" || source == "网关页" || source == "DNS 页"
}

// logEntryOf renders the network_config.log entry of an intent ("" for a
// page-only write).
func logEntryOf(in configsvc.Intent) string {
	if pageOnlySource(in.Source) {
		return ""
	}
	return store.LogFormat(time.Now(), in.Site, in.Computer, in.Request.Adapter, in.Profile)
}

// outcomeStatusLine is the status bar text of an execution that wrote.
func outcomeStatusLine(out configsvc.Outcome, plan configsvc.Plan, r applyReport, logErr, countErr error) string {
	name := plan.Identity.Name
	unlogged := ""
	if r.log != "" {
		unlogged = "；未记录日志"
	}
	switch {
	case out.Err != nil && out.Result.Status != configsvc.StatusCanceled && out.Lease.Status != configsvc.LeaseCanceled:
		return "✗ " + out.Err.Error() + unlogged
	case out.Result.Status == configsvc.StatusCanceled || out.Lease.Status == configsvc.LeaseCanceled:
		return "已取消 [" + name + "] 的应用"
	case out.Lease.Status != configsvc.LeaseNone:
		return leaseStatusLine(out.Lease, r, logErr, countErr)
	default:
		return staticStatusLine(out.Result, r, logErr, countErr)
	}
}

// leaseStatusLine is the status bar text of a switch to automatic
// addressing: the switch's own verdict sets the mark, the lease follows.
func leaseStatusLine(lease configsvc.LeaseResult, r applyReport, logErr, countErr error) string {
	mark, head := "✗ ", "已写入 ["+lease.AdapterName+"]"
	switch {
	case !lease.Switched:
		return mark + head + "，" + lease.Summary() + unloggedPart(r)
	case lease.LeaseGood():
		mark, head = "✓ ", r.done
	default:
		mark, head = "⚠ ", r.done
	}
	s := mark + head + "，" + lease.Summary() + logPart(r, logErr)
	if countErr != nil {
		s += "；" + countErr.Error()
	}
	return s
}
