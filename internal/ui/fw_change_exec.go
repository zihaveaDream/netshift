package ui

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	fw "netshift/internal/firewall"
)

// fwChangeStartExecution 必须在 UI 线程调用：先 fwBeginWrite，再启动后台事务，
// 完成后回到 UI 线程 fwEndWrite 释放并刷新。
func (a *App) fwChangeStartExecution(sess *fwChangeSession) {
	if sess.running || sess.done || sess.closed {
		return
	}
	if reason := sess.confirmDisabledReason(); reason != "" {
		sess.auxErr = reason
		return
	}
	if !a.fwChangeCurrent(sess) || a.fwTop() != sess.dlg {
		return
	}
	execReq, reqErr := fw.Clone(sess.req)
	execSteps, stepsErr := fw.Clone(sess.plan.Steps)
	basePolicy := sess.frozenPolicy.FreezeForChange()
	baseTags, tagsErr := fw.Clone(sess.frozenTags)
	if err := errors.Join(reqErr, stepsErr, tagsErr); err != nil {
		sess.auxErr = "复制变更计划失败：" + err.Error()
		return
	}
	admin := sess.plan.Admin
	if err := a.fwBeginWrite(admin); err != nil {
		sess.auxErr = "未能开始变更：" + err.Error()
		return
	}

	sess.running = true
	sess.done = false
	sess.auxErr = ""
	sess.preWriteErr = ""
	sess.snapErr = ""
	sess.undoMarkErr = ""
	sess.execSteps = execSteps
	sess.results = make([]fw.Result, len(execSteps))
	for i, st := range execSteps {
		sess.results[i] = fw.Result{StepID: st.ID, Status: fw.ChangeNotRun, Problem: "排队等待执行"}
	}
	sess.progressDone = 0
	sess.progressTotal = len(execSteps)
	sess.progressLabel = "正在检查规则"
	flag := &atomic.Bool{}
	sess.cancelFlag = flag
	sess.cancelRequested = false
	sess.syncStage()

	ctx, cancel := context.WithCancel(context.Background())
	dir := sess.dir

	// 执行线程按阶段计时，结束后一次性交给结果页，避免界面排队时间污染读数。
	stage, since := "准备变更", time.Now()
	var timings []string
	var firstIssue string
	nextStage := func(label string) {
		if label == stage {
			return
		}
		now := time.Now()
		if len(timings) < 128 {
			timings = append(timings, stage+"："+now.Sub(since).Round(time.Millisecond).String())
		}
		stage, since = label, now
	}
	hooks := fw.ChangeExecHooks{
		Progress: func(done, total int, label string) {
			nextStage(label)
			a.postAffecting([]string{"main"}, func() {
				if !a.fwChangeCurrent(sess) || !sess.running || sess.cancelRequested {
					return
				}
				sess.progressDone, sess.progressTotal, sess.progressLabel = done, total, label
			})
		},
		Result: func(event fw.Result, all []fw.Result) {
			if firstIssue == "" && (event.Status == fw.ChangeWrittenNA || event.Status == fw.ChangeApplyFail ||
				event.Status == fw.ChangeVerifTO || event.Status == fw.ChangeTagFail) {
				firstIssue = event.Problem
			}
			copied, err := fw.Clone(all)
			a.postAffecting([]string{"main"}, func() {
				if !a.fwChangeCurrent(sess) || !sess.running {
					return
				}
				if err != nil {
					sess.auxErr = "中间结果显示失败，执行仍在继续：" + err.Error()
					return
				}
				sess.results = copied
			})
		},
		SnapshotSaved: func(id string) {
			a.postAffecting([]string{"main"}, func() {
				if !a.fwChangeCurrent(sess) || !sess.running {
					return
				}
				sess.snapshotID = id
			})
		},
		Cancelled: func() bool {
			return flag.Load()
		},
		Access: func(adminWrite bool) error {
			return a.writeAccess(adminWrite)
		},
	}

	go func() {
		defer cancel()
		out := fw.ExecuteChange(ctx, dir, execReq, execSteps, basePolicy, baseTags, admin, hooks)
		nextStage("")
		// 执行器已返回，结果交由界面独占，避免重复序列化整份策略快照。
		a.postAffecting([]string{"main"}, func() {
			a.fwEndWrite()
			if a.fwChangeCurrent(sess) {
				sess.timings, sess.firstIssue = timings, firstIssue
				a.fwFinishChange(sess, out)
			}
		})
	}()
	a.invalidateWindows("main")
}

func (a *App) fwChangeCurrent(sess *fwChangeSession) bool {
	return sess != nil && !sess.closed && a.fw.change.active == sess && a.fw.change.serial == sess.serial &&
		sess.dlg != nil && a.store != nil && a.store.Dir == sess.dir
}

func (a *App) fwFinishChange(sess *fwChangeSession, out fw.ChangeExecOutcome) {
	sess.running, sess.done = false, true
	sess.auxErr = ""
	sess.started, sess.cancelled = out.Started, out.Cancelled
	sess.preWriteErr, sess.snapErr, sess.tagNote, sess.undoMarkErr = out.PreWriteErr, out.SnapError, out.TagNote, out.UndoMarkErr
	sess.results = out.Results
	// 执行器在写前检查开始时即分配编号。只有通过保存与回读的快照可用于后续操作。
	if out.Snapshot.ID != "" && (out.Started || sess.snapshotID == out.Snapshot.ID) {
		sess.snapshotID = out.Snapshot.ID
		sess.execSnap = out.Snapshot
		if len(sess.execSnap.Steps) == 0 {
			sess.execSnap.Steps = sess.execSteps
		}
	}
	sess.syncStage()
	// 已完全回退的快捷配置只保留输入，返回时按当前策略重新生成预览。
	if draft := a.fwQuickDraft(); draft != nil && sess.restoredQuickChange() && a.fwTop() == sess.dlg {
		draft.policyVersion, draft.tagVersion = "", ""
	} else if out.Started && a.fwTop() == sess.dlg {
		stack := a.fw.dialogs
		for i := len(stack) - 2; i >= 0; i-- {
			if closeDraft := stack[i].OnClose; closeDraft != nil {
				closeDraft()
			}
		}
		a.fw.dialogs = []*fwDialog{sess.dlg}
	}
	sess.finalSummary = sess.outcomeNotice()
	// 结果窗口已经显示本次结论，不再用居中通知遮挡规则行。
}

func (s *fwChangeSession) outcomeNotice() string {
	if s.preWriteErr != "" {
		return "未修改：" + s.preWriteErr
	}
	if s.snapErr != "" {
		return "快照更新失败，请查看变更结果"
	}
	if s.undoMarkErr != "" {
		return "撤销记录更新失败，请查看变更结果"
	}
	return strings.Join(s.stats().labels(), "，")
}

func itoaUI(n int) string { return strconv.Itoa(n) }

func (a *App) fwChangeRequestStop(sess *fwChangeSession) {
	if sess.cancelFlag == nil || sess.cancelRequested || !sess.running {
		return
	}
	sess.cancelRequested = true
	sess.cancelFlag.Store(true)
	if sess.progressTotal == 1 {
		sess.progressLabel = "正在确认取消结果"
		a.invalidateWindows("main")
		return
	}
	sess.progressLabel = "正在停止后续步骤，核对已写入的修改…"
	a.fwFeedback("已请求停止后续步骤")
	a.invalidateWindows("main")
}

func (a *App) fwChangeReverify(sess *fwChangeSession) {
	a.fwChangeCheckResult(sess, false)
}

func (a *App) fwChangeRetryTags(sess *fwChangeSession) {
	a.fwChangeCheckResult(sess, true)
}

// 核实与补标签共用同一个结果区。两种操作均更新本地历史，只有补标签会写标签。
func (a *App) fwChangeCheckResult(sess *fwChangeSession, tagsOnly bool) {
	if !a.fwChangeCurrent(sess) || a.fwTop() != sess.dlg || !sess.done || sess.busy() {
		return
	}
	if sess.execSnap.ID == "" {
		sess.auxErr = "本次未保存快照，无法重新验证。"
		return
	}
	snap, err := fw.Clone(sess.execSnap)
	if err != nil {
		sess.auxErr = "复制回读信息失败：" + err.Error()
		return
	}
	if err = a.fwBeginWrite(false); err != nil {
		sess.auxErr = err.Error()
		return
	}
	sess.auxRunning, sess.auxErr = true, ""
	dir := sess.dir
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var updated fw.Snapshot
		var msg string
		if tagsOnly {
			updated, msg = fw.RetryChangeTags(ctx, dir, snap, a.writeAccess)
		} else {
			updated, msg = fw.ReverifyChangeResults(ctx, dir, snap)
		}
		a.postAffecting([]string{"main"}, func() {
			a.fwEndWrite()
			sess.auxRunning = false
			if !a.fwChangeCurrent(sess) {
				return
			}
			if updated.ID != snap.ID {
				sess.auxErr = nonEmptyUIString(msg, "结果记录已变化，请查看历史。")
				return
			}
			sess.execSnap, sess.results, sess.auxErr = updated, updated.Results, msg
			if msg == "" {
				sess.finalSummary = sess.outcomeNotice()
			}
		})
	}()
}

// fwChangeRetryItems 读取全量新策略与标签生成新的差异预览，保留已成功独立项，
// 跳过已恢复/已符合项；打开全新预览供用户再次确认，绝不直接重放写入。
func (a *App) fwChangeRetryItems(sess *fwChangeSession) {
	if !a.fwChangeCurrent(sess) || a.fwTop() != sess.dlg || !sess.done || sess.busy() {
		return
	}
	dir := sess.dir
	steps, stepsErr := fw.Clone(sess.execSteps)
	results, resultsErr := fw.Clone(sess.results)
	origReq, reqErr := fw.Clone(sess.req)
	if err := errors.Join(stepsErr, resultsErr, reqErr); err != nil {
		sess.auxErr = "读取重试项目失败：" + err.Error()
		return
	}
	if len(steps) == 0 {
		steps = origReq.Steps
		results = nil
	}
	// 整组已撤销时，从原始权限目标重新分析，不把自动生成的阻止项当成用户输入。
	if sess.restoredQuickChange() {
		steps, results = origReq.Steps, nil
	}
	var retrySteps []fw.Step
	for i, st := range steps {
		var r fw.Result
		if i < len(results) {
			r = results[i]
		}
		succeeded := !r.Compensated && (r.Verified || r.Status == fw.ChangeWrittenNA || (st.Kind == fw.Labels && r.TagsVerified))
		if succeeded {
			// 规则已验证成功但标签失败时，仅转换出补标签步骤。
			if st.Kind != fw.Labels && r.Verified && (st.ChangeTags || len(st.TagsAfter) > 0) && !r.TagsVerified && r.Rule != nil {
				anchor := *r.Rule
				tagOnly := fw.Step{
					Kind: fw.Labels, Before: &anchor, After: &anchor, ChangeTags: true,
					TagsBefore: r.Tags, TagsAfter: st.TagsAfter, Reason: "重试系统已验证规则的标签关联",
				}
				retrySteps = append(retrySteps, tagOnly)
			}
			continue
		}
		// 已补偿项回到操作前状态，纳入后由新读数重新生成差异时只补仍未达到目标的部分。
		// 新建步骤重新分配内部标识由预览阶段完成，清理写后实际身份避免误当编辑。
		cp := st
		if cp.Kind == fw.Create {
			cp.Before = nil
		}
		retrySteps = append(retrySteps, cp)
	}
	if len(retrySteps) == 0 {
		sess.auxErr = "当前没有需要重试的失败或未完成项目"
		return
	}

	sess.retrying, sess.auxErr = true, ""
	view, serial, version := a.fw.viewCtx, a.fw.policySerial, a.fw.tags.Version
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	sess.retryStop = cancel
	go func() {
		defer cancel()
		p, err := fw.ReadPolicy(ctx)
		var tags fw.TagIndex
		if err == nil {
			tags, err = fw.ReadTags(dir, p)
		}
		a.postAffecting([]string{"main"}, func() {
			sess.retrying, sess.retryStop = false, nil
			if !a.fwChangeCurrent(sess) || a.fwTop() != sess.dlg {
				return
			}
			if err != nil {
				sess.auxErr = "重试前读取策略或标签失败：" + err.Error()
				return
			}
			if a.fw.viewCtx != view || a.fw.policySerial != serial || a.fw.tags.Version != version || a.fw.writing || a.fw.reading || a.fw.readAgain {
				sess.auxErr = "策略或页面已变化，请再次选择重试。"
				return
			}
			if p.Device != sess.frozenPolicy.Device || p.Version == "" || p.ActiveRules == nil || len(p.Missing) != 0 || tags.Version == "" {
				sess.auxErr = "设备信息已变化或新读数不完整，请刷新后再重试。"
				return
			}
			// 用刚读到的全量新读数更新工作区缓存，再经统一 Freeze 入口创建新草稿。
			a.fw.policy, a.fw.policyErr = p, ""
			a.fw.tags, a.fw.tagErr = tags, ""
			newReq := fw.Request{
				Title: "重试：" + nonEmptyUIString(origReq.Title, "防火墙变更"), Kind: origReq.Kind, ParentID: origReq.ParentID,
				Steps: retrySteps, Origin: origReq.Origin, WholeProgram: origReq.WholeProgram,
				Warnings: append(append([]string{}, origReq.Warnings...), "本次为重试计划：已用新读数重算差异，已符合或已成功项目会自动跳过"),
			}
			if newReq.Kind == "" {
				newReq.Kind = fw.Change
			}
			a.fwPop()
			a.fwPreview(newReq)
		})
	}()
}

func (a *App) fwChangeBackToEditor(sess *fwChangeSession) {
	if sess.stage() != 0 || sess.closed || a.fwTop() != sess.dlg {
		return
	}
	// 返回原始草稿或列表，不把已拆分的操作、删除和配置文件反推成一条规则。
	a.fwPop()
}
