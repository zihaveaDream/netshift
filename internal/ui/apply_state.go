package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"netshift/internal/configsvc"
	"netshift/internal/model"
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
	// post replaces the delivery to the UI thread (a delayed queue in
	// tests); nil means the window's queue, or inline without a window.
	post func(func())
}

// applyJob is a plan with the UI's own additions: whether the refreshes
// reload the form, the DHCP history's reason word, the verified status
// line's head when the entry has a more specific one than the default, and
// what to do on the UI thread once the plan is confirmed and on its way
// (the form showing the profile it applies).
type applyJob struct {
	plan          configsvc.Plan
	overwriteForm bool
	history       string
	done          string // "" = applyDoneWords
	onConfirmed   func()
	// rollback 是回退操作发起时绑定的快照副本，预览与确认只读这份副本，
	// 不受之后切换当前选中网卡影响；普通应用为 nil。
	rollback *AdapterSnapshot
}

// pendingApply is the plan the preview dialog shows.
type pendingApply struct {
	Job      applyJob
	Conflict *netdiag.ConflictResult // the pre-check's result, when one ran
	Checking bool                    // the pre-check is running
	Open     bool                    // the dialog is up
	reading  bool                    // 实时网卡尚未核验，预检先完成时只保存结果
	// preview 是模态框的临时对比状态（跨帧保留“只看变更”与二次确认阶段）。
	preview *restorePreviewState
}

// submitPlan is the one entry every apply goes through (form, profile,
// tray, advanced page, each page, DHCP restore, rollback). The adapter read
// and optional pre-check start together. The plan uses what the machine holds
// now (never the UI's cache, which may say "nothing to do" about a state
// that has moved on), an already satisfied target is reported without a
// write, and the plan is shown in the preview dialog (with a window) or
// run (without one). The optional conflict check gates confirmation, not
// the live diff. Nothing here writes.
func (a *App) submitPlan(job applyJob) {
	if !a.permitWrite(true) {
		return
	}
	// Refuse before any work starts: while the first load runs or after
	// Shutdown nothing may read, preview, write or leave a task behind.
	if a.isClosed() {
		return
	}
	title := nsLabel("配置预览", "Configuration preview")
	if a.isLoading() {
		a.setActionStatus("main", title, "⚠ 数据尚未加载完成，暂不能执行：读取网卡当前配置…")
		return
	}
	plan := job.plan
	if err := plan.Validate(); err != nil {
		a.setActionStatus("main", title, "✗ "+err.Error())
		return
	}
	if plan.Empty {
		a.setActionStatus("main", title, "✓ "+plan.Summary())
		return
	}
	live := a.Apply.live
	if live == nil {
		live = readbackList
	}
	// 点击预览时就用已校验并冻结的目标 IP 预检。两个回调只认同一次提交。
	pending := &pendingApply{Job: job, reading: true}
	a.Apply.Pending = pending
	ip := strings.TrimSpace(firstOr(plan.Request.IPv4))
	label := "正在读取网卡当前配置…"
	if plan.Intent.ConflictCheck && ip != "" && a.Conflict.Enabled && a.launchWindow() != nil {
		pending.Checking = true
		label = conflictCheckLabel(ip)
		a.runConflictCheck(pending, ip)
		if a.Apply.Pending != pending {
			return
		}
	}
	started := a.asyncAction("main", title, label, func() (string, error) {
		list, err := live()
		decide := func() {
			if a.Apply.Pending != pending {
				return
			}
			// 读取失败、身份变化或无需写入时，迟到的预检结果直接失效。
			a.Apply.Pending = nil
			pending.reading = false
			if err != nil {
				a.setActionStatus("main", title, "✗ 读取网卡信息失败，未执行任何写入："+err.Error())
				return
			}
			ad, found := plan.Identity.Find(list)
			if !found {
				if _, sameName := adapterByName(list, plan.Identity.Name); sameName {
					a.setActionStatus("main", title, fmt.Sprintf("✗ 网卡 [%s] 身份已变化（名称相同但 GUID 不同），未执行任何写入", plan.Identity.Name))
					return
				}
				a.setActionStatus("main", title, fmt.Sprintf("✗ 网卡 [%s] 未出现在列表中，未执行任何写入", plan.Identity.Name))
				return
			}
			if why := plan.Identity.Check(ad); why != "" {
				a.setActionStatus("main", title, fmt.Sprintf("✗ 网卡 [%s] 身份已变化（%s），未执行任何写入", plan.Identity.Name, why))
				return
			}
			pending.Job.plan = configsvc.NewPlan(plan.Intent, ad)
			if pending.Job.plan.Empty || pending.Job.plan.NothingToDo {
				a.setActionStatus("main", title, "✓ "+pending.Job.plan.Summary())
				return
			}
			if pending.Checking {
				pending.Open = a.Apply.confirm == nil
				a.Apply.Pending = pending
				return
			}
			if pending.Conflict != nil && a.statusText() == label {
				a.setStatus("")
			}
			a.decidePlan(pending)
		}
		a.deliver(decide, nil)
		return "", nil
	})
	if !started {
		a.Apply.Pending = nil
	}
}

// 只更新发起预检的那份预览，取消或替换后不再弹窗。
func (a *App) runConflictCheck(pending *pendingApply, ip string) {
	a.Apply.Pending = pending
	localMACs := a.localMACSet()
	check := a.Apply.checkConflict
	if check == nil {
		check = netdiag.CheckConflict
	}
	label := conflictCheckLabel(ip)
	started := a.async(label, func() (string, error) {
		res := check(ip, localMACs, 1000*time.Millisecond)
		decide := func() {
			if a.Apply.Pending != pending {
				return // superseded by another plan or a cancel
			}
			pending.Checking = false
			pending.Conflict = &res
			if pending.reading {
				return
			}
			if !pending.Open {
				a.decidePlan(pending)
				return
			}
			if a.statusText() == label {
				a.setStatus("")
			}
		}
		a.deliver(decide, nil)
		return "", nil
	})
	if !started {
		a.Apply.Pending = nil
	}
}

// decidePlan either hands the plan to the policy override, shows it in the
// preview dialog (bringing the main window forward, as the request may
// have come from the tray or a child window), or runs it straight away
// when there is no window to ask.
func (a *App) decidePlan(pending *pendingApply) {
	if a.Apply.confirm != nil {
		a.Apply.Pending = nil
		a.Apply.confirm(pending.Job)
		return
	}
	if a.launchWindow() == nil {
		a.Apply.Pending = nil
		a.runPlan(pending.Job)
		return
	}
	a.showMainWindow()
	pending.Open = true
	a.Apply.Pending = pending
	a.invalidateAll()
}

// confirmPendingPlan runs the plan the preview dialog showed.
func (a *App) confirmPendingPlan() {
	pending := a.Apply.Pending
	if pending == nil || !pending.Open || pending.reading || pending.Checking {
		return
	}
	a.Apply.Pending = nil
	a.runPlan(pending.Job)
}

// cancelPendingPlan drops the plan the preview dialog showed.
func (a *App) cancelPendingPlan() {
	a.Apply.Pending = nil
	a.setStatus("已取消，未写入任何配置")
}

// ApplyBusy reports whether a write is running on any adapter: what 2F's
// Loading/Shutdown asks before disabling controls or closing.
func (a *App) ApplyBusy() bool { return a.Apply.tasks.Count() > 0 }

// CancelApply ends the context of every running write (the read-back stops
// at once, nothing further is claimed; the commands already sent to netsh
// finish under their own timeout) and reports how many there were. The
// finish path then releases each task, so a later Shutdown finds none.
func (a *App) CancelApply() int { return a.Apply.tasks.CancelAll() }

// applyReleaseGrace is how long a finished execution's callback may wait
// in the UI queue before the task is released anyway (the queue is gone:
// the application is shutting down). A variable so tests can shorten it.
var applyReleaseGrace = 2 * time.Second

// runPlan executes a confirmed plan: one write per adapter at a time, the
// read-back's callbacks tied to the sync generation, and the outcome
// handed to exactly one guarded UI-thread callback, which releases the
// task once it has consumed it. The task stays valid until then; the
// callback running, being cancelled, finding the window closed, or never
// being run (the UI queue is gone) each release the task and the sync.
func (a *App) runPlan(job applyJob) {
	if !a.permitWrite(true) {
		return
	}
	if a.isClosed() {
		return
	}
	plan := job.plan
	name := plan.Identity.Name
	if name == "" {
		name = plan.Request.Adapter
	}
	if a.isLoading() {
		a.setActionStatus("main", nsLabel("应用配置", "Apply configuration"), "⚠ 数据尚未加载完成，暂不能执行："+strings.TrimPrefix(applyLabel(plan.Intent), "正在"))
		return
	}
	if err := plan.Validate(); err != nil {
		a.setActionStatus("main", nsLabel("应用配置", "Apply configuration"), "✗ 计划无效，未执行任何写入："+err.Error())
		return
	}
	if plan.Empty {
		if name != "" {
			a.setStatus("✓ " + plan.Summary())
		}
		return
	}
	task, err := a.Apply.tasks.Begin(tasks.Key(plan.Identity.Key()), applyTaskTimeout)
	if err != nil {
		a.setActionStatus("main", nsLabel("应用配置", "Apply configuration"), fmt.Sprintf("✗ [%s] 正在应用其他配置，请稍候再试", name))
		return
	}
	if job.onConfirmed != nil {
		job.onConfirmed()
	}
	ctx, cancelSync, gen := a.armSync(task.Context(), applyTaskTimeout)
	dhcp := plan.Target.AddressMode == model.ModeAuto
	if dhcp {
		// While the lease is pending the passive recorder must leave the
		// adapter to this wait.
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
	var released int32
	release := func() bool { return atomic.CompareAndSwapInt32(&released, 0, 1) }
	// drop: the callback will never run (the window is gone or the app is
	// closed); release without showing anything.
	drop := func() {
		if release() {
			if dhcp {
				a.endDHCPWait(gen)
			}
			cancelSync()
			a.Apply.tasks.End(task)
		}
	}
	started := a.async(applyLabel(in), func() (string, error) {
		if a.isClosed() || a.isLoading() {
			drop()
			return "", nil
		}
		out := configsvc.Execute(ctx, plan, ex, opts)
		// 结果持久化先于界面投递，窗口关闭或任务过期也有完整的执行记录。
		snapshotErr := a.finishApplySnapshot(out)
		// finish: the one UI-thread consumer of the outcome.
		finish := func() {
			if !release() {
				return // already released (watchdog): nothing more is claimed
			}
			defer a.Apply.tasks.End(task)
			defer cancelSync()
			if dhcp {
				a.endDHCPWait(gen)
			}
			if a.isClosed() || a.isLoading() {
				return // Shutdown/loading won the race: consume nothing, release all
			}
			if !a.syncValid(gen) {
				return // a newer sync owns the UI; the task is still released
			}
			// The outcome first (it records the lease under the switch's
			// reason), then the refresh with the final sample: the passive
			// recorder then sees the lease as the adapter's latest and adds
			// no twin.
			a.applyOutcome(out, job, report)
			if snapshotErr != nil {
				line := a.statusText() + "；配置历史保存失败：" + snapshotErr.Error()
				if strings.HasPrefix(line, "✓ ") {
					line = "⚠ " + strings.TrimPrefix(line, "✓ ")
				}
				a.setActionStatus("main", nsLabel("应用配置", "Apply configuration"), line)
			}
			if list := finalShowableList(out); len(list) > 0 {
				a.postAdapterRefreshIf(gen, list, job.overwriteForm)
			}
		}
		a.deliver(finish, drop)
		// Watchdog: a task context that ends (cancel, timeout) while the
		// callback still waits releases the task after the grace period, so
		// a gone UI queue never leaves it held. The timeout's error is in
		// out.Err either way, never swallowed.
		go func() {
			<-task.Done()
			deadline := time.Now().Add(applyReleaseGrace)
			for time.Now().Before(deadline) {
				if atomic.LoadInt32(&released) == 1 {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			drop()
		}()
		return "", nil
	})
	if !started {
		drop()
	}
}

// deliver hands fn to the UI thread exactly once: the test seam's queue
// when installed, inline without a window, nothing (and onDrop) when the
// window is gone, the window's queue otherwise.
func (a *App) deliver(fn, onDrop func()) {
	if a.isClosed() || a.isLoading() {
		if onDrop != nil {
			onDrop()
		}
		return
	}
	switch {
	case a.Apply.post != nil:
		a.Apply.post(fn)
	case a.main == nil:
		fn()
	case a.main.IsDestroyed():
		if onDrop != nil {
			onDrop()
		}
	default:
		a.post(fn)
	}
}

// applyOutcome shows an execution's result on the UI thread: log and count
// only a verified configuration, each failure on its own, the rollback
// snapshot only once the write changed something. The caller has already
// checked that the task and the sync generation are still current.
func (a *App) applyOutcome(out configsvc.Outcome, job applyJob, r applyReport) {
	if a.isClosed() || a.isLoading() {
		return
	}
	title := nsLabel("应用配置", "Apply configuration")
	if !out.Written {
		switch {
		case out.Empty:
			a.setActionStatus("main", title, "✓ "+out.Summary())
		case out.NothingToDo:
			a.setActionStatus("main", title, "✓ "+out.Summary())
		case out.Err != nil:
			a.setActionStatus("main", title, "✗ "+out.Err.Error())
		default:
			a.setActionStatus("main", title, "✗ 未写入任何配置")
		}
		return
	}
	// The rollback snapshot follows a write that changed something, from
	// the live pre-write state; a refused, failed-before-write, drifted or
	// skipped plan leaves the previous recoverable snapshot as it was.
	if out.Changed && out.PreWrite.Name != "" {
		a.snapshotAdapterRecord(out.PreWrite, out.SnapshotID)
	}
	var logErr, countErr error
	histErr := ""
	if out.Success() {
		if r.log != "" {
			logErr = a.store.AppendLog(r.log)
		}
		if r.onVerified != nil {
			countErr = r.onVerified()
		}
		if job.plan.Target.AddressMode == model.ModeAuto && r.history != "" && out.Lease.HasLease() {
			// The DHCP history is the recorder's own record (1C): its save
			// failure is reported beside the configuration's success, never
			// folded into it, and as often as it happens.
			a.recordDHCPFromAdapters(finalShowableList(out), r.history, job.plan.Identity.Name)
			histErr = a.dhcpHistoryErr
		}
	}
	a.RefreshTrayMenu()
	line := outcomeStatusLine(out, job.plan, r, logErr, countErr)
	if histErr != "" {
		line += "；" + histErr
	}
	if logErr == nil && countErr == nil && histErr == "" {
		if change, ok := verifiedChange(out, job.plan.Target); ok {
			a.setActionNotice("main", title, line, change)
			return
		}
	}
	a.setActionStatus("main", title, line)
}

// finalShowableList is the final sample of the outcome when it is a timely,
// valid picture of the adapter (see Result.Showable / LeaseResult.Showable).
func finalShowableList(out configsvc.Outcome) []netcfg.Adapter {
	if out.Result.Replaced || out.Lease.Replaced {
		return nil
	}
	if out.Lease.Status != configsvc.LeaseNone && out.Result.AdapterName == "" {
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
// (tests) or the package's write and read functions (production). A
// simulated executor installed through Apply.exec is returned untouched and
// never reaches the persistent snapshot or a real write. Production uses
// the configured hook when a test replaced it, else persists the snapshot
// from the live sample the executor just read.
func (a *App) applyExecutor() configsvc.Executor {
	if a.Apply.exec != nil {
		return *a.Apply.exec
	}
	save := a.Apply.snapshot
	if save == nil {
		save = a.saveSnapshotBeforeApply
	}
	return configsvc.Executor{
		Write:           writeRequest,
		WriteAddr:       writeAddress,
		WriteGateways:   writeGateway,
		WriteDNSRequest: writeDNSRequest,
		Read:            readbackList,
		SaveSnapshot:    save,
	}
}

// saveSnapshotBeforeApply is the persistent snapshot hook of the unified
// apply path: it records the live pre-write sample with the plan's scope,
// source, location and target. A failure blocks the write in Execute.
func (a *App) saveSnapshotBeforeApply(plan configsvc.Plan, live netcfg.Adapter) (string, error) {
	source := strings.TrimSpace(plan.Source)
	if source == "" {
		source = snapshotSourceChange
	}
	location := strings.TrimSpace(plan.Site)
	if location == "" {
		location = strings.TrimSpace(plan.Profile.Location)
	}
	return a.saveSnapshotBefore(live, snapshotScopeOfPlan(plan), source, location, snapshotTargetOfPlan(plan), false)
}

// Switching to DHCP also replaces the previous static addresses and gateways.
func snapshotScopeOfPlan(plan configsvc.Plan) model.Scope {
	scope := model.Scope(plan.Target.Scope) & model.ScopeEverything
	if scope&model.ScopeMode != 0 && plan.Target.AddressMode == model.ModeAuto {
		scope |= model.ScopeAddresses | model.ScopeGateways
	}
	return scope
}

// snapshotTargetOfPlan records what the plan asked for, field by field.
func snapshotTargetOfPlan(plan configsvc.Plan) *model.ConfigState {
	t := plan.Target
	cs := model.ConfigState{}
	if t.Scope&configsvc.ScopeMode != 0 {
		cs.DHCP = t.DHCP
	}
	if t.Scope&configsvc.ScopeAddresses != 0 {
		cs.IPv4 = append([]string(nil), t.IPv4...)
		cs.Masks = append([]string(nil), t.Masks...)
	}
	if t.Scope&configsvc.ScopeGateways != 0 {
		cs.Gateways = append([]model.Gateway(nil), t.Gateways...)
	}
	if t.Scope&configsvc.ScopeDNS != 0 {
		cs.DNS = append([]string(nil), t.DNS...)
		if t.DNSAuto {
			cs.DNSSource = model.DNSSourceAuto
		} else {
			cs.DNSSource = model.DNSSourceManual
		}
	}
	if t.Scope&configsvc.ScopeMetric != 0 {
		switch t.Metric.Effective() {
		case model.ModeAuto:
			cs.Metric = model.MetricRecord{Mode: model.MetricModeAuto}
		case model.ModeManual:
			cs.Metric = model.MetricRecord{Mode: model.MetricModeManual, Value: t.Metric.Value}
		}
	}
	return &cs
}

// finishApplySnapshot records the execution's verdict and its own read-back
// sample in the persistent record once, from the worker goroutine, so a
// dropped UI callback cannot lose it. Only a sample that still names the
// record's adapter by GUID is recorded as After; nothing is guessed from
// the request or the pre-write sample.
func (a *App) finishApplySnapshot(out configsvc.Outcome) error {
	if out.SnapshotID == "" {
		return nil
	}
	after, exists, timely, why := snapshotOutcomeSample(out)
	result := snapshotResultText(out)
	key, _, idOK := splitSnapshotID(out.SnapshotID)
	trusted := false
	if exists && timely && idOK && store.SnapshotKey(after.GUID) != "" && store.SnapshotKey(after.GUID) == key {
		trusted = true
	}
	if exists && timely && !trusted {
		switch {
		case !idOK || store.SnapshotKey(after.GUID) == "":
			result = "未验证：回读网卡身份无法确认（缺少 GUID）"
		default:
			result = "未验证：回读网卡身份不符（GUID 不同）"
		}
	} else if exists && !timely {
		if snapshotResultIsSuccess(result) {
			result = "未验证：回读样本" + why + "，不可作为完成依据"
		}
	} else if !exists && snapshotResultIsSuccess(result) {
		result = "未验证：没有可确认的回读样本"
	}
	if out.Result.Replaced || out.Lease.Replaced {
		if snapshotResultIsSuccess(result) || result == "回读未知" {
			result = "未验证：回读网卡身份已变化（名称相同但 GUID 不同）"
		}
	}
	if !trusted {
		after = netcfg.Adapter{}
	}
	return a.FinishSnapshot(out.SnapshotID, after, result)
}

// snapshotOutcomeSample returns the execution's final read-back sample, whether
// a sample exists at all, whether it is timely and not a cancelled/replaced
// read, and why it is not usable as the record's After when it is not.
func snapshotOutcomeSample(out configsvc.Outcome) (netcfg.Adapter, bool, bool, string) {
	// 带 DNS 或跃点的 DHCP 计划还有第二次回读，不能用早先租约替代。
	if out.Lease.Status != configsvc.LeaseNone && out.Result.AdapterName == "" {
		ad := out.Lease.Adapter
		exists := strings.TrimSpace(ad.Name) != "" || out.Lease.Found || out.Lease.Seen
		if out.Lease.Status == configsvc.LeaseCanceled {
			return ad, exists, false, "已取消"
		}
		if out.Lease.Late {
			return ad, exists, false, "迟到"
		}
		if out.Lease.Replaced {
			return ad, exists, false, "网卡身份已变化"
		}
		timely := out.Lease.Found && strings.TrimSpace(ad.Name) != ""
		return ad, exists, timely, ""
	}
	ad := out.Result.Adapter
	exists := strings.TrimSpace(ad.Name) != "" || out.Result.Found || out.Result.Seen
	if out.Result.Status == configsvc.StatusCanceled {
		return ad, exists, false, "已取消"
	}
	if out.Result.Late {
		return ad, exists, false, "迟到"
	}
	if out.Result.Replaced {
		return ad, exists, false, "网卡身份已变化"
	}
	timely := out.Result.Found && strings.TrimSpace(ad.Name) != ""
	return ad, exists, timely, ""
}

func snapshotResultIsSuccess(result string) bool {
	return strings.HasPrefix(result, "已验证")
}

// snapshotResultText is the record's verdict for an execution's outcome.
func snapshotResultText(out configsvc.Outcome) string {
	if out.Result.Status == configsvc.StatusCanceled || out.Lease.Status == configsvc.LeaseCanceled || errors.Is(out.Err, context.Canceled) {
		return "已取消"
	}
	if errors.Is(out.Err, context.DeadlineExceeded) || out.Result.Status == configsvc.StatusTimeout || (out.Lease.Status == configsvc.LeaseUnknown && out.Lease.Late) {
		return "验证超时"
	}
	if out.Err != nil {
		return "失败：" + out.Err.Error()
	}
	if out.Blocked {
		return "未执行"
	}
	if out.NothingToDo {
		return "未修改"
	}
	if out.Lease.Status != configsvc.LeaseNone && out.Result.AdapterName != "" && !out.Success() {
		return out.Summary()
	}
	if out.Lease.Status != configsvc.LeaseNone {
		switch out.Lease.Status {
		case configsvc.LeaseVerified, configsvc.LeaseSameAddress:
			return "已验证"
		case configsvc.LeaseAPIPA, configsvc.LeaseWaiting, configsvc.LeaseDisconnected:
			if out.Lease.Success() {
				return "已验证"
			}
		case configsvc.LeaseNotSwitched:
			return "未生效"
		case configsvc.LeaseUnknown:
			return "回读未知"
		}
		return out.Lease.Summary()
	}
	if out.Result.AdapterName != "" || out.Result.Samples > 0 || out.Result.Status != configsvc.StatusVerified {
		return out.Result.Status.String()
	}
	return "未记录回读"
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
		if in.Request.ResolveMetric() == model.ModeManual {
			return fmt.Sprintf("跃点数已设为 %d，配置已应用到 [%s]", in.Request.InterfaceMetric.Value, in.Request.Adapter)
		}
	case "IP 地址页":
		return "已应用 IP 地址页（DNS 未改动）"
	case "网关页":
		return fmt.Sprintf("已应用 %d 个网关", len(in.Request.Gateways))
	case "DNS 页":
		switch in.Request.ResolveDNS() {
		case model.ModeAuto:
			return "已恢复自动获取 DNS"
		case model.ModeKeep:
			return "DNS 保持不变"
		case model.ModeManual:
			if len(in.Request.DNS) == 0 {
				return "已应用手动 DNS（无服务器）"
			}
			return fmt.Sprintf("已应用 %d 个 DNS 服务器", len(in.Request.DNS))
		}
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
		return leaseStatusLine(out, r, logErr, countErr)
	default:
		return staticStatusLine(out.Result, r, logErr, countErr)
	}
}

// leaseStatusLine is the status bar text of a switch to automatic
// addressing: the switch's own verdict sets the mark, the lease follows,
// and so does the verification of what the plan set beside it (the DNS
// servers or their source, the interface metric), which must agree for
// the outcome to count as applied.
func leaseStatusLine(out configsvc.Outcome, r applyReport, logErr, countErr error) string {
	lease := out.Lease
	mark, head := "✗ ", "已写入 ["+lease.AdapterName+"]"
	summary := out.Summary()
	if !lease.Switched {
		return mark + head + "，" + summary + unloggedPart(r)
	}
	suffix := logPart(r, logErr)
	if !out.Success() {
		// Switched, but the DNS or metric set beside it is not verified:
		// the outcome is a warning and no log entry was written.
		suffix = unloggedPart(r)
	}
	switch {
	case !lease.LeaseGood():
		mark, head = "⚠ ", r.done
	case out.Success():
		mark, head = "✓ ", r.done
	default:
		mark, head = "⚠ ", r.done
	}
	return mark + head + "，" + summary + suffix + errPart(countErr)
}

func errPart(err error) string {
	if err == nil {
		return ""
	}
	return "；" + err.Error()
}
