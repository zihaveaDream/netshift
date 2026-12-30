package firewall

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	execWriteTimeout = 30 * time.Second
	execExactBudget  = 6 * time.Second
	execVerifyBudget = 10 * time.Second
	execPollInterval = 350 * time.Millisecond
	execReadTimeout  = 40 * time.Second
)

var errWriteAccessDenied = errors.New("系统拒绝修改防火墙规则")

type ChangeExecHooks struct {
	Progress      func(done, total int, label string)
	Result        func(res Result, all []Result)
	SnapshotSaved func(snapID string)
	Cancelled     func() bool
	Access        func(admin bool) error
}

type ChangeExecOutcome struct {
	Snapshot    Snapshot
	Results     []Result
	Started     bool
	Cancelled   bool
	PreWriteErr string
	SnapError   string
	TagNote     string
	UndoMarkErr string
}

func randomHexSuffix(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return fmt.Sprintf("%x", b)
}

// NewChangeIDSeed 生成一次预览会话共用的原生内部标识前缀（NetShift- 加随机 ID）。
func NewChangeIDSeed() string { return "NetShift-" + randomHexSuffix(16) }

func allStepsPureTag(steps []Step) bool {
	if len(steps) == 0 {
		return false
	}
	for _, s := range steps {
		if !stepIsPureTag(s) {
			return false
		}
	}
	return true
}

func stepWantsTags(s Step) bool {
	if stepIsPureTag(s) {
		return s.ChangeTags
	}
	return s.ChangeTags || (s.Kind == Create && len(s.TagsAfter) > 0)
}

func wantTagsOf(s Step, fallback []Tag) []Tag {
	if s.TagsAfter != nil {
		return slices.Clone(s.TagsAfter)
	}
	return slices.Clone(fallback)
}

// 离线用例按执行上下文隔离系统边界，不替换进程级全局变量。
type changeBackend struct {
	read        func(context.Context) (Policy, error)
	created     func(context.Context, Policy, Rule) (Policy, error)
	checkSingle func(context.Context, Policy, Step) bool
	readSingle  func(context.Context, Policy, Step) (*Rule, error)
	write       func(context.Context, Step) error
	recheck     func(context.Context, Flow) error
}

type changeBackendKey struct{}

func changeSystem(ctx context.Context) changeBackend {
	if backend, ok := ctx.Value(changeBackendKey{}).(changeBackend); ok {
		return backend
	}
	return changeBackend{read: ReadPolicy, created: readCreatedPolicy, write: WriteStep, recheck: RecheckFlow,
		checkSingle: checkSinglePolicy, readSingle: readSingleResult}
}

// 仅限单个本地实例的名称/说明修改，或端口页追加一组确定来源。
// 多步骤、恢复、标签、修改访问范围等仍走原有完整事务。
func singleChangeEligible(req Request, steps []Step, p Policy) bool {
	if len(steps) != 1 || len(req.Steps) != 1 || req.ParentID != "" || req.WholeProgram ||
		(req.Kind != Edit && req.Kind != Change) || p.singleGuard == "" || p.Version == "" ||
		p.Version != req.PolicyVersion || p.ActiveRules == nil || len(p.Missing) != 0 ||
		p.rulePaths.persistent == "" || p.rulePaths.active == "" {
		return false
	}
	st := steps[0]
	r := st.After
	if r == nil || !r.ID.Valid() || r.ID.Device != p.Device || r.ID.Source != OriginNetShift ||
		r.ID.Store != "PersistentStore" || !strings.HasPrefix(r.ID.Name, "NetShift-") ||
		!r.Enabled || r.Direction != Inbound || r.Action != Allow || r.Protocol != TCP && r.Protocol != UDP ||
		len(r.Interfaces) != 1 || listHasAny(r.Interfaces) || anyValue(r.Program) || !anyValue(r.Service) ||
		anyValue(r.LocalAddr) || anyValue(r.RemoteAddr) || anyValue(r.LocalPort) || !anyValue(r.RemotePort) ||
		!listHasAny(r.Profiles) || len(r.Missing) != 0 || r.Extra["UnsupportedConditions"] != "" ||
		stepWantsTags(st) || st.Exclusive || st.ResetDefault || req.Steps[0].Exclusive || req.Steps[0].ResetDefault {
		return false
	}
	if st.Kind == Edit {
		return req.Kind == Edit && metadataEdit(st) && st.Before.Persistent && st.Before.Active &&
			st.Before.Writable && st.Before.Version != "" && len(req.Origin) == 0
	}
	if st.Kind != Create || st.Before != nil || req.Kind != Change || !strings.HasPrefix(st.Group, "traffic-add-") {
		return false
	}
	return slices.ContainsFunc(req.Origin, func(f Flow) bool {
		return f.Process.Identified() && samePath(f.Process.Path, r.Program) && f.Direction == Inbound &&
			f.Protocol == r.Protocol && f.LocalPort != 0 && fmt.Sprint(f.LocalPort) == r.LocalPort && f.RemotePort == 0
	})
}

func readChangeBoundary(ctx context.Context, base Policy, st Step, fast *bool) (Policy, error) {
	if *fast {
		check := changeSystem(ctx).checkSingle
		c, stop := context.WithTimeout(ctx, 2*time.Second)
		ok := check != nil && check(c, base, st) && c.Err() == nil
		stop()
		if ok {
			return base, nil
		}
		// 一旦无法证明原完整策略仍有效，本次操作后续不再走快速路径。
		*fast = false
	}
	return readPolicyFresh(ctx, execReadTimeout)
}

func readPolicyFresh(ctx context.Context, timeout time.Duration) (Policy, error) {
	c, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	p, err := changeSystem(c).read(c)
	if err == nil {
		err = c.Err()
	}
	return p, err
}

func readTagsFresh(ctx context.Context, dir string, p Policy, timeout time.Duration) (TagIndex, error) {
	c, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type ans struct {
		t   TagIndex
		err error
	}
	ch := make(chan ans, 1)
	go func() {
		t, err := ReadTags(dir, p)
		ch <- ans{t, err}
	}()
	select {
	case r := <-ch:
		return r.t, r.err
	case <-c.Done():
		return TagIndex{}, c.Err()
	}
}

func commitTagsTimeout(ctx context.Context, dir string, p Policy, expected string, steps []Step) (TagIndex, error) {
	c, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if c.Err() != nil {
		return TagIndex{}, c.Err()
	}
	// 文件提交启动后保持串行锁，避免超时重试与前一次原子发布并行。
	t, err := CommitTags(dir, p, expected, steps)
	if err == nil {
		err = c.Err()
	}
	return t, err
}

func recheckFlowTimeout(ctx context.Context, f Flow) error {
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	type ans struct{ err error }
	ch := make(chan ans, 1)
	go func() { ch <- ans{changeSystem(c).recheck(c, f)} }()
	select {
	case r := <-ch:
		return r.err
	case <-c.Done():
		return c.Err()
	}
}

func writeStepTimeout(parent context.Context, s Step) error {
	c, cancel := context.WithTimeout(parent, execWriteTimeout)
	defer cancel()
	err := changeSystem(c).write(c, s)
	if err == nil {
		err = c.Err()
	}
	return err
}

// ExecuteChange 执行已经用户确认的原子变更计划。调用方须已在 UI 线程完成
// a.fwBeginWrite(admin)，并在本函数返回后的 UI 回调中调用 a.fwEndWrite()。
func ExecuteChange(ctx context.Context, dir string, req Request, steps []Step, basePolicy Policy, baseTags TagIndex, admin bool, hooks ChangeExecHooks) ChangeExecOutcome {
	out := ChangeExecOutcome{}
	execSteps := cloneStepList(steps)
	out.Snapshot = Snapshot{
		Schema:   SnapshotSchema,
		ID:       NewSnapshotID("chg"),
		Device:   basePolicy.Device,
		Name:     nonEmptyStr(req.Title, "防火墙变更"),
		Kind:     nonEmptyStr(req.Kind, Change),
		ParentID: req.ParentID,
		At:       time.Now(),
		Steps:    cloneStepList(execSteps),
	}
	results := make([]Result, len(execSteps))
	for i, s := range execSteps {
		results[i] = Result{StepID: s.ID, Status: ChangeNotRun, Problem: "尚未开始"}
	}
	out.Results = slices.Clone(results)

	cancelRequested := func() bool {
		return ctx.Err() != nil || (hooks.Cancelled != nil && hooks.Cancelled())
	}
	checkAccess := func(adminFlag bool) error {
		if hooks.Access != nil {
			return hooks.Access(adminFlag)
		}
		return nil
	}
	persistProgress := func(label string, finished bool, status string) {
		snapCopy := out.Snapshot
		snapCopy.Results = slices.Clone(results)
		snapCopy.Finished = finished
		snapCopy.Status = status
		out.Snapshot = snapCopy
		if err := SaveSnapshot(dir, snapCopy); err != nil {
			note := label + "快照结果更新失败：" + err.Error()
			if !strings.Contains(out.SnapError, err.Error()) {
				out.SnapError = joinNotes(out.SnapError, note)
			}
		}
	}
	notifyResult := func(res Result) {
		out.Results = slices.Clone(results)
		if hooks.Result != nil {
			hooks.Result(res, slices.Clone(results))
		}
	}
	notifyProgress := func(label string) {
		if hooks.Progress != nil {
			if len(execSteps) == 1 && !stepIsPureTag(execSteps[0]) {
				switch {
				case strings.HasPrefix(label, "写入："):
					label = "正在保存更改"
				case label == "核对写入结果" || label == "保存处理结果":
					label = "正在确认结果"
				default:
					label = "正在检查规则"
				}
			}
			hooks.Progress(completedResultCount(results), len(results), label)
		}
	}

	if len(execSteps) == 0 {
		out.PreWriteErr = "没有可执行的项目"
		return out
	}
	pureTagPlan := allStepsPureTag(execSteps)
	needAdmin := !pureTagPlan
	if hooks.Access == nil || (needAdmin && !admin) {
		out.PreWriteErr = "权限或实例写入权未确认，未执行写入"
		return out
	}

	// 1) 写前权限复核（纯标签只需本地权限）。
	if err := checkAccess(needAdmin); err != nil {
		out.PreWriteErr = "写前权限检查未通过：" + err.Error()
		return out
	}

	// 2) 核对完整策略的有效性，以及标签、网卡、进程和目标实例。
	fast := singleChangeEligible(req, execSteps, basePolicy)
	notifyProgress("读取防火墙策略")
	p1, err := readChangeBoundary(ctx, basePolicy, execSteps[0], &fast)
	if err != nil {
		out.PreWriteErr = "写前第一次策略读取失败：" + err.Error()
		return out
	}
	t1, err := readTagsFresh(ctx, dir, p1, 30*time.Second)
	if err != nil {
		out.PreWriteErr = "写前标签读取失败，无法保存可靠标签快照：" + err.Error()
		return out
	}
	if errMsg := preflightVerifyPlan(ctx, basePolicy, p1, t1, req, execSteps); errMsg != "" {
		out.PreWriteErr = errMsg
		return out
	}
	if cancelRequested() {
		out.Cancelled = true
		out.PreWriteErr = "用户在写入前取消"
		return out
	}

	// 3) 自动快照先行：保存并回读校验，失败零写入停止。
	notifyProgress("保存并核对恢复快照")
	snap := buildPreChangeSnapshot(out.Snapshot, req, p1, t1, execSteps)
	snap.Results = slices.Clone(results)
	out.Snapshot = snap
	if err := SaveSnapshot(dir, snap); err != nil {
		out.PreWriteErr = "自动快照保存失败，已在第一项写入前停止：" + err.Error()
		return out
	}
	loaded, err := LoadSnapshot(dir, snap.ID)
	if err != nil {
		out.PreWriteErr = "自动快照回读校验失败，已在第一项写入前停止：" + err.Error()
		return out
	}
	if loaded.ID != snap.ID || len(loaded.Steps) != len(execSteps) || loaded.Device != snap.Device {
		out.PreWriteErr = "自动快照回读内容不一致，已在第一项写入前停止"
		return out
	}
	if hooks.SnapshotSaved != nil {
		hooks.SnapshotSaved(snap.ID)
	}
	// 4) 实际写入前第二遍新读数复核（捕获快照保存窗口内的外部改动或重叠规则新增）。
	if cancelRequested() {
		out.Cancelled = true
		for i := range results {
			results[i] = Result{StepID: execSteps[i].ID, Status: ChangeUnchanged, Problem: "用户在写入前取消，零系统写入", At: time.Now()}
		}
		out.Results = slices.Clone(results)
		persistProgress("写前取消", true, "未执行（写前取消）")
		return out
	}
	notifyProgress("核对快照保存期间的策略变化")
	p2, err := readChangeBoundary(ctx, basePolicy, execSteps[0], &fast)
	reviewedAt := time.Now()
	if err != nil {
		out.PreWriteErr = "快照已保存，但写前第二次策略读取失败，未执行任何写入：" + err.Error()
		persistProgress("二次复核失败", true, "未执行（复核读取失败）")
		return out
	}
	if p1.Version == "" || p2.Version != p1.Version {
		diff := describePlanChangesSince(p1, p2)
		msg := "保存快照后检测到策略新变化，已暂停未执行步骤且未写入任何项，请重新预览。"
		if diff != "" {
			msg += " 具体变化：" + diff
		} else {
			msg += fmt.Sprintf("（策略版本 %s → %s）", p1.Version, p2.Version)
		}
		out.PreWriteErr = msg
		for i := range results {
			results[i] = Result{StepID: execSteps[i].ID, Status: ChangeUnchanged, Problem: "写前策略变化，未执行", At: time.Now()}
		}
		persistProgress("二次复核变化", true, "未执行（策略已变化）")
		return out
	}

	t2, err := readTagsFresh(ctx, dir, p2, 15*time.Second)
	if err != nil || t1.Version != t2.Version {
		out.PreWriteErr = "保存快照后标签读取失败或标签版本已变化，请重新预览"
		if err != nil {
			out.PreWriteErr += "：" + err.Error()
		}
		persistProgress("标签复核", true, "未执行（标签复核失败）")
		return out
	}
	if msg := preflightVerifyPlan(ctx, basePolicy, p2, t2, req, execSteps); msg != "" {
		out.PreWriteErr = msg
		persistProgress("写前复核", true, "未执行（目标变化）")
		return out
	}
	out.Started = true
	currentTagVer := t1.Version
	origTagsByStep := map[string][]Tag{}

	stopKind := ""
	partialGroup := false
	var failedGroup []int
	groupSpans := groupIndexSpans(execSteps)
	for _, span := range groupSpans {
		if cancelRequested() {
			stopKind = "cancel"
			break
		}
		for pos, idx := range span {
			if cancelRequested() {
				stopKind = "cancel"
				break
			}
			s := execSteps[idx]
			if out.SnapError != "" {
				stopKind = "fail"
				break
			}
			if err := checkAccess(needAdmin && !stepIsPureTag(s)); err != nil {
				results[idx] = Result{StepID: s.ID, Status: ChangeApplyFail, Problem: "写前权限/实例写入权复核未通过：" + err.Error(), At: time.Now()}
				stopKind = "fail"
				persistProgress("权限中止", false, "执行中")
				notifyResult(results[idx])
				break
			}

			// 纯标签步骤：核对实例与标签版本，本地权限 CommitTags + ReadTags 验证。
			if stepIsPureTag(s) {
				notifyProgress("保存并核对标签")
				res, newVer := executePureTagStep(ctx, dir, s, currentTagVer)
				results[idx] = res
				if newVer != "" {
					currentTagVer = newVer
				}
				persistProgress("标签步骤", false, "执行中")
				notifyResult(results[idx])
				// 同一组内标签步骤失败不拆组执行后续（若同组含系统步骤）。
				if !res.TagsVerified && len(span) > 1 {
					stopKind = "fail"
					break
				}
				continue
			}

			// 第一项直接沿用刚完成二次复核的完整读数。其余项始终重新取数，
			// 包括核对上一项精确回读推导的预期版本，绝不沿用局部视图写下一项。
			preP := p2
			var rerr error
			if idx != 0 || time.Since(reviewedAt) > time.Second {
				fast = false
				notifyProgress("核对下一项的策略和网卡")
				preP, rerr = readPolicyFresh(ctx, 25*time.Second)
			}
			if rerr != nil {
				results[idx] = Result{StepID: s.ID, Status: ChangeApplyFail, Problem: "逐项写前策略读取失败，未写入该项：" + rerr.Error(), At: time.Now()}
				stopKind = "fail"
				persistProgress("写前复核读取失败", false, "执行中")
				notifyResult(results[idx])
				break
			}
			if len(preP.Missing) != 0 || preP.ActiveRules == nil || preP.Device != p2.Device || preP.Version == "" || preP.Version != p2.Version {
				results[idx] = Result{StepID: s.ID, Status: ChangeApplyFail, Problem: "逐项写前环境或策略已变化：" + describePlanChangesSince(p2, preP), At: time.Now()}
				stopKind = "fail"
				persistProgress("写前变更", false, "执行中")
				notifyResult(results[idx])
				break
			}
			if msg := verifyBeforeOnPolicy(preP, s); msg != "" {
				results[idx] = Result{StepID: s.ID, Status: ChangeApplyFail, Problem: "逐项写前复核发现目标已变化，未写入：" + msg, At: time.Now()}
				stopKind = "fail"
				persistProgress("写前复核变化", false, "执行中")
				notifyResult(results[idx])
				break
			}
			if cancelRequested() {
				stopKind = "cancel"
				break
			}
			if err := checkAccess(true); err != nil {
				results[idx] = Result{StepID: s.ID, Status: ChangeApplyFail, Problem: err.Error(), At: time.Now()}
				stopKind = "fail"
				break
			}

			notifyProgress("写入：" + stepShortLabel(s))
			if cancelRequested() {
				stopKind = "cancel"
				break
			}
			writeCtx := context.WithValue(ctx, ruleReadKey{}, preP.rulePaths)
			if fast {
				writeCtx = context.WithValue(writeCtx, guardedChangeKey{}, s.After.ID.Name)
			}
			werr := writeStepTimeout(writeCtx, s)
			last := pos == len(span)-1
			notifyProgress("核对写入结果")
			res, _, postP := verifyWrittenStep(ctx, s, werr, preP, !last && !stepIsPureTag(execSteps[span[pos+1]]), fast)
			res.StepID = s.ID

			// 记录该步骤关联规则的标签原值（供标签补偿恢复原关联）。
			if postP != nil {
				p2 = *postP
				if stepWantsTags(s) && res.Rule != nil {
					if curT, terr := readTagsFresh(ctx, dir, *postP, 15*time.Second); terr == nil {
						origTagsByStep[s.ID] = slices.Clone(curT.ByInstance[res.Rule.Key()])
					}
				}
			}

			if (res.Verified || res.Status == ChangeWrittenNA) && stepWantsTags(s) {
				if postP == nil {
					if fp, ferr := readPolicyFresh(ctx, 15*time.Second); ferr == nil {
						postP = &fp
					}
				}
				if postP != nil {
					if gateErr := checkAccess(false); gateErr != nil {
						res.Problem = joinNotes(res.Problem, "本地标签保存失败："+gateErr.Error())
					} else {
						applyResultTags(ctx, dir, *postP, s, res.Rule, &res, &currentTagVer)
					}
				}
			}
			results[idx] = res
			persistProgress("逐步结果", false, "执行中")
			notifyResult(results[idx])
			notifyProgress("保存处理结果")

			if isStepFailure(res) || (res.Status == ChangeWrittenNA && len(span) > 1 && s.After != nil && s.After.Enabled && (s.After.Action == Block || strings.HasPrefix(s.Group, "traffic-"))) {
				stopKind = "fail"
				break
			}
			if last && len(span) > 1 && postP != nil && verifyCreatedGroup(*postP, execSteps, results, span) {
				stopKind = "fail"
				persistProgress("整组复核失败", false, "执行中")
				break
			}
		}
		if stopKind != "" {
			failedGroup = span
			// 判断当前组是否只执行了一部分。
			spanStarted := 0
			for _, idx := range span {
				if results[idx].Problem != "尚未开始" {
					spanStarted++
				}
			}
			if spanStarted > 0 && spanStarted < len(span) {
				partialGroup = true
			}
			break
		}
	}

	// 标记未开始项为未执行。
	for i := range results {
		if results[i].Status == ChangeNotRun && results[i].Problem == "尚未开始" {
			why := "前置步骤失败，停止后续未执行步骤"
			if out.Cancelled || stopKind == "cancel" {
				out.Cancelled = true
				why = "用户取消，停止后续未执行步骤"
			}
			results[i].Status = ChangeNotRun
			results[i].Problem = why
			results[i].At = time.Now()
		}
	}

	// 仅补偿发生中断的依赖组；独立项目保持成功结果。接口返回值不是归属证据。
	ownWritten := make([]bool, len(results))
	for i, res := range results {
		ownWritten[i] = res.Written && execSteps[i].CanUndo(res)
	}

	if len(failedGroup) > 1 && (stopKind == "fail" || (stopKind == "cancel" && partialGroup)) {
		notifyProgress("核对并撤销本组已写入的修改")
		onlyIdx := map[int]bool{}
		for _, i := range failedGroup {
			onlyIdx[i] = true
		}
		compensateCompleted(ctx, dir, needAdmin, execSteps, results, ownWritten, onlyIdx, origTagsByStep, hooks, &snap, &out, persistProgress, notifyResult)
	}
	if out.Cancelled || stopKind != "" {
		// 已完成项核查：对写后未验证且未补偿项做一次只读复核。
		verifyOutstandingCompleted(ctx, dir, execSteps, results, origTagsByStep, &currentTagVer)
	}

	out.Results = slices.Clone(results)
	snap.Results = slices.Clone(results)
	snap.Finished = true
	snap.Status = summarizeSnapshotStatus(results, out.Cancelled)
	persistProgress("完成记录", true, snap.Status)
	if req.Kind == Undo && req.ParentID != "" && out.SnapError == "" && undoAllSucceeded(steps, results) {
		orig, lerr := LoadSnapshot(dir, req.ParentID)
		if lerr != nil {
			out.UndoMarkErr = "读取原记录以标记撤销失败：" + lerr.Error()
		} else {
			orig.UndoneBy = snap.ID
			if serr := SaveSnapshot(dir, orig); serr != nil {
				out.UndoMarkErr = "保存原记录撤销标记失败：" + serr.Error()
			}
		}
	}
	return out
}

func completedResultCount(results []Result) int {
	n := 0
	for _, r := range results {
		if r.Status != ChangeNotRun && r.Problem != "尚未开始" {
			n++
		}
	}
	return n
}

func sanitizeSnapName(name string) string {
	name = strings.TrimSpace(name)
	var b strings.Builder
	for _, r := range name {
		if r < 32 || r == 127 {
			continue
		}
		b.WriteRune(r)
	}
	runes := []rune(b.String())
	if len(runes) > 200 {
		runes = runes[:200]
	}
	if len(runes) == 0 {
		return time.Now().Local().Format("2006-01-02 15:04:05") + " 防火墙变更"
	}
	return string(runes)
}

func ptrOrZeroRule(r *Rule) Rule {
	if r == nil {
		return Rule{}
	}
	return *r
}

func isStepFailure(r Result) bool {
	return r.Status == ChangeApplyFail || r.Status == ChangeVerifTO || r.Status == ChangeTagFail
}

func groupHasNonTagStep(steps []Step, span []int) bool {
	for _, idx := range span {
		if !stepIsPureTag(steps[idx]) {
			return true
		}
	}
	return false
}

func groupIndexSpans(steps []Step) [][]int {
	var spans [][]int
	i := 0
	for i < len(steps) {
		g := steps[i].Group
		j := i + 1
		if g != "" {
			for j < len(steps) && steps[j].Group == g {
				j++
			}
		}
		span := make([]int, j-i)
		for k := i; k < j; k++ {
			span[k-i] = k
		}
		spans = append(spans, span)
		i = j
	}
	return spans
}

func stepShortLabel(s Step) string {
	switch {
	case s.Kind == Settings && s.ProfileAfter != nil:
		return "配置文件 " + s.ProfileAfter.Name
	case s.After != nil:
		if strings.HasPrefix(s.Group, "traffic-") {
			r := s.After
			return actionLabel(r.Action) + " " + r.Protocol + " " + r.LocalPort
		}
		return "「" + s.After.Name + "」"
	case s.Before != nil:
		return "「" + s.Before.Name + "」"
	default:
		return s.Kind
	}
}

func preflightVerifyPlan(ctx context.Context, basePolicy, p1 Policy, t1 TagIndex, req Request, steps []Step) string {
	if p1.Device == "" || p1.Device != basePolicy.Device || p1.Version == "" {
		return "设备或策略版本不可核实，请重新读取"
	}
	if !allStepsPureTag(steps) && (p1.ActiveRules == nil || len(p1.Missing) > 0) {
		return "系统策略来源不完整：" + strings.Join(p1.Missing, "、")
	}
	if req.PolicyVersion != "" && p1.Version != "" && req.PolicyVersion != p1.Version {
		return "策略已发生变化（预览冻结版本 " + req.PolicyVersion + "，当前版本 " + p1.Version + "），旧计划失效，请重新预览。具体变化：" + describePlanChangesSince(basePolicy, p1)
	}
	if req.TagVersion == "" || t1.Version == "" || req.TagVersion != t1.Version {
		return "本地标签已发生变化（预览版本 " + req.TagVersion + "，当前版本 " + t1.Version + "），请重新预览后再确认，避免覆盖他人标签修改。"
	}

	// 网卡 GUID 与同名换卡/改名检查。
	for _, s := range steps {
		if stepIsPureTag(s) {
			continue
		}
		if s.Before != nil {
			if msg := adapterRefsCheck(s.Before.Interfaces, basePolicy, p1); msg != "" {
				return "网卡身份复核失败（" + s.Before.Name + "）：" + msg
			}
		}
		if s.After != nil {
			if msg := adapterRefsCheck(s.After.Interfaces, basePolicy, p1); msg != "" {
				return "目标网卡身份复核失败：" + msg
			}
		}
	}

	for _, s := range steps {
		if msg := verifyBeforeOnPolicy(p1, s); msg != "" {
			return "写前对象复核未通过（" + stepShortLabel(s) + "）：" + msg
		}
	}

	// 进程归属复核：计划使用具体程序路径且来源有观测进程时调用 RecheckFlow 防 PID 复用。
	if req.Origin != nil && len(req.Origin) > 0 {
		for _, f := range req.Origin {
			needed := false
			for _, s := range steps {
				if s.After != nil && !anyValue(s.After.Program) && samePath(s.After.Program, f.Process.Path) {
					needed = true
					break
				}
			}
			if !needed {
				continue
			}
			if !f.Process.Identified() {
				return fmt.Sprintf("来源进程实例信息不完整（PID/启动时间/完整路径缺失，%s），禁止沿用旧实例发起程序级配置", f.Process.Name)
			}
			if err := recheckFlowTimeout(ctx, f); err != nil {
				return fmt.Sprintf("进程归属复核失败（PID %d 对应 %s，可能已退出或 PID 复用）：%s", f.Process.PID, f.Process.Path, err.Error())
			}
		}
	}
	return ""
}

func adapterRefsCheck(ifaces []string, base, cur Policy) string {
	if len(ifaces) == 0 || isAnyInterfaces(ifaces) {
		return ""
	}
	for _, g := range ifaces {
		curFound := false
		for _, ad := range cur.Adapters {
			if normGUID(ad.GUID) == normGUID(g) {
				curFound = true
				// 同名换卡：base 中同 GUID 的名称与当前不同，或同名适配器对应不同 GUID。
				for _, bad := range base.Adapters {
					if normGUID(bad.GUID) == normGUID(g) && bad.Name != "" && ad.Name != "" && bad.Name != ad.Name {
						return fmt.Sprintf("接口 GUID %s 的名称由「%s」变为「%s」，请重新确认接口身份", g, bad.Name, ad.Name)
					}
				}
				break
			}
		}
		if !curFound {
			return "接口 GUID " + g + " 已不在当前网卡列表中（离线或被替换）"
		}
		for _, bad := range base.Adapters {
			if normGUID(bad.GUID) == normGUID(g) && bad.Name != "" {
				for _, cad := range cur.Adapters {
					if cad.Name == bad.Name && normGUID(cad.GUID) != normGUID(bad.GUID) {
						return fmt.Sprintf("网卡「%s」同名对应了不同 GUID（原 %s，现 %s），疑似同名换卡", bad.Name, bad.GUID, cad.GUID)
					}
				}
			}
		}
	}
	return ""
}

// verifyBeforeOnPolicy 校验执行前目标对象仍是冻结时的原实例与原值。
func verifyBeforeOnPolicy(p Policy, s Step) string {
	if s.After != nil && !stepIsPureTag(s) {
		if _, _, problem := ruleNetworkScope(p, *s.After); problem != "" {
			return problem
		}
	}
	if stepIsPureTag(s) {
		if s.Kind == Labels && s.Before == nil && s.After == nil && !s.ChangeTags && s.TagsAfter != nil {
			return ""
		}
		if s.Before == nil {
			return "标签步骤缺少关联实例"
		}
		if _, ok := findRuleExact(p, s.Before); !ok {
			return "标签关联的原规则实例已不存在（实例 " + s.Before.Instance + "）"
		}
		return ""
	}
	if s.Kind == Settings || s.ProfileBefore != nil {
		if s.ProfileBefore == nil || s.ProfileAfter == nil {
			return "配置文件步骤缺少 ProfileBefore/ProfileAfter"
		}
		prof := profileByName(p, s.ProfileBefore.Name)
		if prof == nil {
			return "配置文件 " + s.ProfileBefore.Name + " 已不存在"
		}
		if !profileSameTarget(*prof, *s.ProfileBefore) {
			return "配置文件 " + s.ProfileBefore.Name + " 当前开关/默认动作与预览前不一致"
		}
		if !prof.Writable {
			return "配置文件已变为只读/不可写"
		}
		return ""
	}

	switch s.Kind {
	case Create:
		if s.After == nil {
			return "新增目标为空"
		}
		if s.After.ID.Name == "" {
			return "新增项缺少写前确定的唯一内部标识"
		}
		if existing, ok := findRuleByID(p, s.After.ID); ok && existing.ID.Name == s.After.ID.Name {
			return "内部标识 " + s.After.ID.Name + " 已被其他规则占用（外部新增或标识复用）"
		}
		return ""
	case Edit, Enable, Disable, Delete:
		if s.Before == nil {
			return "缺少 Before 原值"
		}
		cur, ok := findRuleExact(p, s.Before)
		if !ok {
			// Delete 的 Already-at-target 只会在计划期跳过；执行期发现消失说明外部改动，停止复核。
			return "原规则实例已消失或实例代次变化（期望实例 " + s.Before.Instance + "）"
		}
		if !ChangeSameConditions(cur, *s.Before) || cur.Name != s.Before.Name {
			return "规则持久条件与预览时原值不一致（已被外部修改）"
		}
		if s.Before.Version != "" && cur.Version != "" && cur.Version != s.Before.Version {
			return "规则内容版本号已变化（原 " + s.Before.Version + "，现 " + cur.Version + "）"
		}
		if !cur.Writable {
			return "规则当前不可写（" + nonEmptyStr(cur.ReadOnlyReason, "权限或来源限制") + "）"
		}
		if s.Kind == Delete {
			sameName, sameID := countRuleNameAndID(p, cur)
			if cur.ID.Name == "" || (sameName > 1 && sameID != 1) || (cur.ID.Name == cur.Name && sameName > 1) {
				return fmt.Sprintf("全量策略中存在 %d 条同名项、%d 条同内部标识项，接口只能按显示名称操作时停止删除", sameName, sameID)
			}
		}
		return ""
	}
	return "未识别的步骤类型 " + s.Kind
}

func buildPreChangeSnapshot(base Snapshot, req Request, p1 Policy, t1 TagIndex, steps []Step) Snapshot {
	s := base
	if allStepsPureTag(steps) && (s.Kind == Change || s.Kind == "") {
		s.Kind = Labels
	}
	switch s.Kind {
	case Manual, Change, Restore, Undo, Labels:
	default:
		s.Kind = Change
	}
	s.Name = sanitizeSnapName(s.Name)
	s.PolicyVersion = p1.Version
	s.TagVersion = t1.Version
	s.Device = p1.Device
	s.InterfaceNames = map[string]string{}
	for _, ad := range p1.Adapters {
		if ad.GUID != "" {
			s.InterfaceNames[ad.GUID] = ad.Name
		}
	}
	includedRules := map[string]bool{}
	includedProf := map[string]bool{}
	byInst := map[string][]Tag{}
	s.Tags = TagIndex{Version: t1.Version, Tags: slices.Clone(t1.Tags), ByInstance: byInst, Warnings: slices.Clone(t1.Warnings)}
	if allStepsPureTag(steps) {
		for k, v := range t1.ByInstance {
			byInst[k] = slices.Clone(v)
		}
	}

	for _, st := range steps {
		if st.Before != nil && (st.Kind == Edit || st.Kind == Enable || st.Kind == Disable || st.Kind == Delete) {
			if cur, ok := findRuleExact(p1, st.Before); ok && !includedRules[cur.Key()] {
				s.Rules = append(s.Rules, cur)
				includedRules[cur.Key()] = true
			}
		}
		if st.ProfileBefore != nil && !includedProf[strings.ToLower(st.ProfileBefore.Name)] {
			prof := *st.ProfileBefore
			if cur := profileByName(p1, st.ProfileBefore.Name); cur != nil {
				prof = *cur
			}
			s.Profiles = append(s.Profiles, prof)
			includedProf[strings.ToLower(st.ProfileBefore.Name)] = true
		}
		for _, r := range []*Rule{st.Before, st.After} {
			if r == nil {
				continue
			}
			// 标签索引按快照中的规则实例键记录。
			key := r.Key()
			for _, existing := range p1.Rules {
				if existing.Key() == key {
					byInst[existing.Key()] = slices.Clone(t1.ByInstance[existing.Key()])
					break
				}
			}
			if _, ok := byInst[key]; !ok {
				byInst[key] = slices.Clone(t1.ByInstance[key])
			}
		}
	}
	// 快照包含自动记录相关规则的原标签与完整原值；Complete 表示写前原值完整可恢复。
	s.Complete = len(steps) > 0
	s.Finished = false
	s.Status = "执行中"
	s.Missing = slices.Clone(p1.Missing)
	return s
}

func describePlanChangesSince(oldP, newP Policy) string {
	keyOf := func(r Rule) string {
		if r.ID.Name != "" {
			return "id:" + strings.ToLower(r.ID.Name)
		}
		return "key:" + r.Key()
	}
	oldMap := map[string]Rule{}
	for _, r := range oldP.Rules {
		oldMap[keyOf(r)] = r
	}
	newMap := map[string]Rule{}
	for _, r := range newP.Rules {
		newMap[keyOf(r)] = r
	}
	var diffs []string
	added, removed, modified := 0, 0, 0
	for k, nr := range newMap {
		or, ok := oldMap[k]
		if !ok {
			added++
			if len(diffs) < 8 {
				diffs = append(diffs, "外部新增规则「"+nr.Name+"」（端口 "+nonEmptyRuleText(nr.LocalPort)+"）")
			}
			continue
		}
		if !ChangeSameConditions(or, nr) || or.Name != nr.Name || or.Instance != nr.Instance {
			modified++
			if len(diffs) < 8 {
				diffs = append(diffs, "外部修改/重建规则「"+or.Name+"」")
			}
		}
	}
	for k, or := range oldMap {
		if _, ok := newMap[k]; !ok {
			removed++
			if len(diffs) < 8 {
				diffs = append(diffs, "外部删除规则「"+or.Name+"」")
			}
		}
	}
	_ = added
	_ = removed
	_ = modified
	// 配置文件中默认值/开关变化。
	for _, op := range oldP.Profiles {
		if np := profileByName(newP, op.Name); np != nil && !profileSameTarget(op, *np) {
			diffs = append(diffs, "配置文件 "+op.Name+" 开关或默认动作已改变")
		}
	}
	if len(diffs) == 0 && len(oldP.Rules) != len(newP.Rules) {
		diffs = append(diffs, fmt.Sprintf("规则总数由 %d 变为 %d", len(oldP.Rules), len(newP.Rules)))
	}
	return strings.Join(diffs, "；")
}

// evalTargetState 读取当前策略核对目标持久值与活动状态。返回值语义：
// ruleOK=持久值一致；activeOK=活动状态也符合；notApp=持久一致但因接口/配置文件/合并策略当前不适用。
func evalTargetState(p Policy, s Step, sameNameBase int) (ruleOK, activeOK, notApp bool, gotRule *Rule, gotProfile *Profile, detail, naReason string) {
	if len(p.Missing) > 0 || p.ActiveRules == nil || p.Device == "" {
		return false, false, false, nil, nil, "策略来源不完整，无法确认实际状态：" + strings.Join(p.Missing, "、"), ""
	}
	keys := activeRuleKeySet(p)
	if s.Kind == Settings && s.ProfileAfter != nil {
		prof := profileByName(p, s.ProfileAfter.Name)
		if prof == nil {
			return false, false, false, nil, nil, "配置文件中未找到目标配置文件", ""
		}
		pc := *prof
		gotProfile = &pc
		if !profileSameTarget(pc, *s.ProfileAfter) {
			return false, false, false, nil, gotProfile, "配置文件回读值与目标不一致（当前：" + profileSummary(pc) + "）", ""
		}
		return true, true, false, nil, gotProfile, "配置文件持久与活动参数一致", ""
	}

	if s.Kind == Delete || (s.After == nil && s.Before != nil) {
		found := false
		var fp Rule
		for _, r := range p.Rules {
			if r.ID == s.Before.ID {
				found = true
				fp = r
				break
			}
		}
		if found {
			fc := fp
			return false, false, false, &fc, nil, "原规则仍在持久策略中（内部标识 " + fp.ID.Name + "）", ""
		}
		if sameNameBase > 0 {
			curSame, _ := countRuleNameAndID(p, *s.Before)
			if curSame != sameNameBase-1 {
				return false, false, false, nil, nil, fmt.Sprintf("同名其他规则数量异常（预期剩余 %d 条，实际 %d 条）", sameNameBase-1, curSame), ""
			}
		}
		inAc := false
		for _, ar := range p.ActiveRules {
			if ar.ID == s.Before.ID {
				inAc = true
				break
			}
		}
		if inAc {
			return true, false, false, nil, nil, "持久存储已删除，但规则仍在活动策略集中", ""
		}
		_ = keys
		return true, true, false, nil, nil, "原实例已从持久与活动策略中移除，同名其他项未受影响", ""
	}

	// Create / Edit / Enable / Disable
	var cand *Rule
	want := s.After
	for i := range p.Rules {
		r := &p.Rules[i]
		if !r.Persistent || r.Instance == "" || !r.ID.Valid() || r.ID.Device != p.Device {
			continue
		}
		if s.Kind == Create {
			if want == nil || want.ID.Name == "" || r.ID.Name != want.ID.Name || r.ID.Store != want.ID.Store {
				continue
			}
		} else if s.Before == nil || r.Key() != s.Before.Key() {
			continue
		}
		if cand != nil {
			return false, false, false, nil, nil, "回读出现多个相同原生标识的实例", ""
		}
		rc := *r
		cand = &rc
	}
	if cand == nil {
		d := "目标规则尚未出现在持久策略回读中"
		if s.Kind != Create && s.Before != nil {
			d = "未找到原规则实例（内部标识 " + s.Before.ID.Name + "）"
		}
		return false, false, false, nil, nil, d, ""
	}
	gotRule = cand
	if want == nil {
		return false, false, false, gotRule, nil, "目标为空但找到规则", ""
	}
	if !ChangeRuleMatchesTarget(*cand, *want) {
		return false, false, false, gotRule, nil, "持久条件与目标存在差异（当前：" + ChangeDescribeRule(*cand) + "）", ""
	}
	ruleOK = true
	inAc, _ := inActiveSet(p, keys, *cand)
	if !want.Enabled {
		// 停用/新增为停用：规则仍在持久存储且已退出活动匹配即为符合预期。
		if inAc {
			return true, false, false, gotRule, nil, "持久 Enabled 已为停用，但仍在活动策略集中", ""
		}
		return true, true, false, gotRule, nil, "规则存在且已退出活动匹配", ""
	}
	expect, reason := ruleExpectedActive(p, *cand)
	if !expect {
		return true, false, true, gotRule, nil, "持久规则已写入一致，但当前不进入活动判定", reason
	}
	if inAc {
		count := 0
		for _, active := range p.ActiveRules {
			if active.Key() == cand.Key() {
				count++
				if !ChangeRuleMatchesTarget(active, *want) {
					return true, false, false, gotRule, nil, "活动实例条件与持久目标不一致", ""
				}
			}
		}
		if count == 1 {
			return true, true, false, gotRule, nil, "持久值与唯一活动实例条件均符合预览", ""
		}
	}
	return true, false, false, gotRule, nil, "持久值一致，但尚未进入 ActiveStore 活动策略集（等待活动生效）", ""
}

// 最后一项的完整读数还须覆盖本组已确认的新实例。外部修改或替换的对象
// 不再归属本次事务，保留现场并提示用户核对。
func verifyCreatedGroup(p Policy, steps []Step, results []Result, span []int) bool {
	failed := false
	for _, idx := range span {
		s, res := steps[idx], &results[idx]
		if s.Kind != Create || !res.Verified || res.Rule == nil {
			continue
		}
		ok, active, _, got, _, _, _ := evalTargetState(p, s, -1)
		if !ok || !active || got == nil || got.Key() != res.Rule.Key() || got.Version != res.Rule.Version {
			res.Status, res.Verified = ChangePendingRec, false
			res.Problem = joinNotes(res.Problem, "整组核对时规则已改变或不再适用，已保留现场。")
			failed = true
		}
	}
	return failed
}

type guardedChangeKey struct{}

func verifyWrittenStep(ctx context.Context, s Step, werr error, before Policy, intermediate, single bool) (Result, bool, *Policy) {
	sameNameBase, _ := countRuleNameAndID(before, ptrOrZeroRule(s.Before))
	var lastRule *Rule
	var lastProfile *Profile
	lastDetail := ""
	var lastP *Policy
	everPersistentOK := false
	everReadOK := false
	// 最后一项只返回已核实的目标，不把定向读数当作完整策略或用于后续写入。
	if read := changeSystem(ctx).readSingle; single && werr == nil && read != nil {
		c, stop := context.WithTimeout(ctx, execExactBudget)
		got, err := read(c, before, s)
		ok := err == nil && c.Err() == nil && got != nil && got.Active && got.Persistent && got.Writable &&
			got.Instance != "" && got.Version != "" && got.ID == s.After.ID && ChangeRuleMatchesTarget(*got, *s.After) &&
			(s.Before == nil || got.Key() == s.Before.Key())
		stop()
		if ok {
			return Result{Written: true, Verified: true, Rule: got, Status: ChangeVerifOK, At: time.Now()}, true, nil
		}
	}
	// 只在下一项必定全量复核时走精确路径。标签、异常返回、组末和
	// 证据不完整的对象统一使用完整策略，不以写接口返回值判成功。
	if intermediate && werr == nil && s.Kind == Create && s.After != nil && s.After.Enabled && !stepWantsTags(s) {
		c, stop := context.WithTimeout(ctx, execExactBudget)
		p, err := changeSystem(c).created(c, before, *s.After)
		ready := err == nil && c.Err() == nil && p.Device == before.Device && p.Version != "" && len(p.Missing) == 0
		stop()
		if ready {
			if ok, active, _, got, _, _, _ := evalTargetState(p, s, sameNameBase); ok && active {
				return Result{Written: true, Verified: true, Rule: got, Status: ChangeVerifOK, At: time.Now()}, true, &p
			}
		}
	}

	// 不让按键查询占用全量回读的时间预算。
	ctx, cancel := context.WithTimeout(ctx, execVerifyBudget)
	defer cancel()
	deadline := time.Now().Add(execVerifyBudget)
	for {
		remain := time.Until(deadline)
		if remain <= 0 {
			break
		}
		// 一次完整策略读取可使用剩余预算；避免在同一 10 秒窗口内
		// 提前取消较大的规则集，再从头枚举同一批数据。
		p, rerr := readPolicyFresh(ctx, remain)
		if rerr == nil && (p.Device != before.Device || p.Version == "" || len(p.Missing) != 0 || p.ActiveRules == nil) {
			rerr = fmt.Errorf("设备身份变化或完整策略缺失")
		}
		if rerr != nil {
			lastDetail = "回读策略失败：" + rerr.Error()
			if !sleepPoll(ctx, execPollInterval) {
				break
			}
			continue
		}
		everReadOK = true
		lastP = &p
		ruleOK, activeOK, notApp, gr, gp, detail, naReason := evalTargetState(p, s, sameNameBase)
		if ruleOK && s.Kind == Delete && s.Before != nil {
			for _, peer := range before.Rules {
				if peer.Key() == s.Before.Key() || !strings.EqualFold(peer.Name, s.Before.Name) {
					continue
				}
				current, ok := findRuleExact(p, &peer)
				if !ok || current.Version != peer.Version {
					ruleOK, activeOK = false, false
					detail = "同名非目标实例发生变化或缺失：" + peer.ID.Name
					break
				}
			}
		}
		if gr != nil {
			c := *gr
			lastRule = &c
		}
		if gp != nil {
			c := *gp
			lastProfile = &c
		}
		lastDetail = detail
		if ruleOK {
			everPersistentOK = true
		}
		if ruleOK && activeOK {
			problem := ""
			if werr != nil {
				problem = "写入接口曾返回超时/错误，但回读确认实际已生效：" + werr.Error()
			}
			return Result{Written: true, Verified: true, Rule: lastRule, Profile: lastProfile, Status: ChangeVerifOK, Problem: problem, At: time.Now()}, true, lastP
		}
		if ruleOK && notApp {
			return Result{Written: true, Verified: false, Rule: lastRule, Profile: lastProfile, Status: ChangeWrittenNA, Problem: naReason + "（持久值已与目标一致）", At: time.Now()}, true, lastP
		}
		// 明确拒绝且完整读数确认原版本未变，无需为未接受的写入轮询。
		// 超时、状态不明或已部分写入仍走原有验证流程。
		if single && !ruleOK && !everPersistentOK && errors.Is(werr, errWriteAccessDenied) && p.Version == before.Version {
			break
		}
		if !sleepPoll(ctx, execPollInterval) {
			break
		}
	}

	// 超过 10 秒预算：严格区分回读失败与持久未生效。
	written := werr == nil || everPersistentOK
	if werr != nil && !everPersistentOK && everReadOK && lastDetail != "" && !strings.Contains(lastDetail, "回读策略失败") {
		return Result{Written: false, Verified: false, Rule: lastRule, Profile: lastProfile, Status: ChangeApplyFail, Problem: "写入未成功：" + werr.Error() + "；回读确认未写入目标（" + lastDetail + "）", At: time.Now()}, false, lastP
	}
	prob := lastDetail + "；超过每项 10 秒回读时限，验证超时，实际状态未验证（可点「重新读取」只读核实，不会重复新增）"
	if werr != nil {
		prob = "写入接口返回：" + werr.Error() + "；" + prob
	}
	return Result{Written: written, Verified: false, Rule: lastRule, Profile: lastProfile, Status: ChangeVerifTO, Problem: prob, At: time.Now()}, everPersistentOK || werr == nil, lastP
}

func sleepPoll(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func applyResultTags(ctx context.Context, dir string, p Policy, s Step, gotRule *Rule, res *Result, expected *string) {
	if gotRule == nil {
		res.TagsVerified = false
		res.Problem = joinNotes(res.Problem, "标签关联失败：缺少实际回读的规则身份（规则结果保持已核实状态）")
		return
	}
	want := wantTagsOf(s, nil)
	var lastErr string
	for attempt := 0; attempt < 2; attempt++ {
		curT, err := readTagsFresh(ctx, dir, p, 15*time.Second)
		if err != nil {
			lastErr = "读取当前标签失败：" + err.Error()
			continue
		}
		anchor := *gotRule
		if tagSliceEqual(curT.ByInstance[anchor.Key()], want) {
			res.Tags, res.TagsVerified = slices.Clone(want), true
			res.Problem = removeTagFailureNote(res.Problem)
			return
		}
		if expected == nil || *expected == "" || curT.Version != *expected {
			lastErr = "标签版本已改变，请核对关联后再处理"
			break
		}
		tagStep := Step{
			Kind: Labels, Before: &anchor, After: &anchor, ChangeTags: true,
			TagsBefore: slices.Clone(curT.ByInstance[anchor.Key()]), TagsAfter: slices.Clone(want),
			Reason: "系统写入回读身份后关联标签",
		}
		committed, err := commitTagsTimeout(ctx, dir, p, *expected, []Step{tagStep})
		if err != nil {
			lastErr = err.Error()
			continue
		}
		*expected = committed.Version
		afterT, err := readTagsFresh(ctx, dir, p, 15*time.Second)
		if err != nil {
			lastErr = "标签写入后回读失败：" + err.Error()
			continue
		}
		actual := afterT.ByInstance[anchor.Key()]
		if tagSliceEqual(actual, want) {
			res.Tags = slices.Clone(actual)
			res.TagsVerified = true
			res.Problem = removeTagFailureNote(res.Problem)
			return
		}
		lastErr = "回读标签与目标不一致（当前：" + tagsLabel(actual) + "，目标：" + tagsLabel(want) + "）"
	}
	res.TagsVerified = false
	res.Problem = joinNotes(res.Problem, "规则身份已保留，但标签保存失败："+lastErr+"（可点「仅重试标签」，不会重复写入规则）")
}

func removeTagFailureNote(s string) string {
	const marker = "；规则身份已保留，但标签保存失败："
	if idx := strings.Index(s, marker); idx >= 0 {
		return s[:idx]
	}
	return s
}

func executePureTagStep(ctx context.Context, dir string, s Step, expected string) (Result, string) {
	p, err := readPolicyFresh(ctx, 25*time.Second)
	if err != nil {
		return Result{StepID: s.ID, Status: ChangeTagFail, Problem: "标签写入前策略读取失败：" + err.Error(), At: time.Now()}, ""
	}
	if s.Kind == Labels && !s.ChangeTags && s.Before == nil && s.After == nil {
		curT, terr := readTagsFresh(ctx, dir, p, 15*time.Second)
		if terr != nil {
			return Result{StepID: s.ID, Status: ChangeTagFail, Problem: "标签目录读取失败：" + terr.Error(), At: time.Now()}, ""
		}
		if curT.Version != expected {
			return Result{StepID: s.ID, Status: ChangeTagFail, Problem: "标签颜色目录版本已变化，请重新预览", At: time.Now()}, ""
		}
		if _, cerr := commitTagsTimeout(ctx, dir, p, expected, []Step{s}); cerr != nil {
			return Result{StepID: s.ID, Status: ChangeTagFail, Problem: "标签颜色目录保存失败：" + cerr.Error(), At: time.Now()}, ""
		}
		afterT, rerr := readTagsFresh(ctx, dir, p, 15*time.Second)
		if rerr != nil {
			return Result{StepID: s.ID, Status: ChangeTagFail, Written: true, Problem: "颜色目录提交后回读失败：" + rerr.Error(), At: time.Now()}, curT.Version
		}
		okColors := true
		for _, wantTag := range s.TagsAfter {
			foundCol := false
			for _, gotTag := range afterT.Tags {
				if strings.EqualFold(gotTag.Name, wantTag.Name) && strings.EqualFold(gotTag.Color, wantTag.Color) {
					foundCol = true
				}
			}
			if !foundCol {
				okColors = false
			}
		}
		if okColors {
			return Result{StepID: s.ID, Status: ChangeTagOK, Written: true, Verified: true, TagsVerified: true, Tags: slices.Clone(s.TagsAfter), At: time.Now()}, afterT.Version
		}
		return Result{StepID: s.ID, Status: ChangeTagFail, Written: true, Problem: "颜色目录回读与目标不一致", At: time.Now()}, afterT.Version
	}
	if s.Before == nil {
		return Result{StepID: s.ID, Status: ChangeTagFail, Problem: "标签步骤缺少关联实例", At: time.Now()}, ""
	}
	cur, ok := findRuleExact(p, s.Before)
	if !ok {
		return Result{StepID: s.ID, Status: ChangeTagFail, Problem: "关联规则实例已消失，标签未写入（未按名称套用新实例）", At: time.Now()}, ""
	}
	want := wantTagsOf(s, nil)
	curT, err := readTagsFresh(ctx, dir, p, 15*time.Second)
	if err != nil {
		return Result{StepID: s.ID, Status: ChangeTagFail, Problem: "标签读取失败：" + err.Error(), At: time.Now()}, ""
	}
	if curT.Version != expected {
		return Result{StepID: s.ID, Status: ChangeTagFail, Problem: "标签关联版本已变化，请重新预览", At: time.Now()}, ""
	}
	beforeTags := slices.Clone(curT.ByInstance[cur.Key()])
	afterRule := cur
	beforeRule := cur
	if s.After != nil {
		// 映射目标若与 Before 不同实例，必须在同一当前策略中已核实存在（重建后的标签恢复）。
		if targetCur, ok := findRuleExact(p, s.After); ok {
			afterRule = targetCur
		} else if s.After.Key() != s.Before.Key() {
			return Result{StepID: s.ID, Status: ChangeTagFail, Problem: "目标规则实例不在当前策略中，禁止把标签写到未核实对象", At: time.Now()}, ""
		}
	}
	tagStep := Step{Kind: Labels, Before: &beforeRule, After: &afterRule, ChangeTags: true, TagsBefore: beforeTags, TagsAfter: slices.Clone(want), Reason: s.Reason}
	committed, cerr := commitTagsTimeout(ctx, dir, p, curT.Version, []Step{tagStep})
	if cerr != nil {
		return Result{StepID: s.ID, Status: ChangeTagFail, Tags: beforeTags, Problem: "本地标签保存失败（原标签保留）：" + cerr.Error(), At: time.Now()}, curT.Version
	}
	afterT, rerr := readTagsFresh(ctx, dir, p, 15*time.Second)
	if rerr != nil {
		return Result{StepID: s.ID, Status: ChangeTagFail, Written: true, TagsVerified: false, Problem: "标签已提交但回读失败，标签实际状态未验证：" + rerr.Error(), At: time.Now()}, committed.Version
	}
	actual := afterT.ByInstance[afterRule.Key()]
	if tagSliceEqual(actual, want) {
		return Result{StepID: s.ID, Status: ChangeTagOK, Written: true, Verified: true, TagsVerified: true, Tags: slices.Clone(actual), At: time.Now()}, afterT.Version
	}
	return Result{StepID: s.ID, Status: ChangeTagFail, Written: true, Verified: false, TagsVerified: false, Tags: slices.Clone(actual), Problem: "标签回读与目标不一致（当前：" + tagsLabel(actual) + "）", At: time.Now()}, afterT.Version
}

func findWrittenRule(p Policy, s Step, res RulePtr) *Rule {
	// 仅采用实际回读到的实例，内部标识复用时不改写新对象。
	if res != nil {
		if cur, ok := findRuleExact(p, res); ok {
			return &cur
		}
	}
	return nil
}

type RulePtr = *Rule

func compensateCompleted(ctx context.Context, dir string, admin bool, steps []Step, results []Result, ownWritten []bool, onlyIdx map[int]bool, origTagsByStep map[string][]Tag, hooks ChangeExecHooks, snap *Snapshot, out *ChangeExecOutcome, persist func(string, bool, string), notify func(Result)) {
	var idxList []int
	for i := range results {
		if !ownWritten[i] || results[i].Compensated {
			continue
		}
		if onlyIdx != nil && !onlyIdx[i] {
			continue
		}
		idxList = append(idxList, i)
	}
	// 按相反顺序核对并补偿本次已写步骤。
	slices.Reverse(idxList)
	for _, i := range idxList {
		s := steps[i]
		res := &results[i]
		if saved, err := LoadSnapshot(dir, snap.ID); err != nil || saved.Device != snap.Device || !historySameJSONValue(saved.Steps, snap.Steps) {
			res.Status = ChangePendingRec
			res.Problem = joinNotes(res.Problem, "待恢复：写前快照不可读或原始步骤变化，保留现场")
			notify(*res)
			continue
		}
		if err := writeAccessCheck(ctx, hooks, admin && !stepIsPureTag(s)); err != nil {
			res.Status = ChangePendingRec
			res.Compensated = false
			res.Problem = joinNotes(res.Problem, "待恢复：补偿前权限/实例写入权不足（"+err.Error()+"），保留现场")
			persist("补偿权限不足", false, "执行中")
			notify(*res)
			continue
		}

		// 纯标签步骤补偿：恢复操作前标签关联。
		if stepIsPureTag(s) {
			compensateTagStep(ctx, dir, s, origTagsByStep, res)
			persist("标签补偿", false, "执行中")
			notify(*res)
			continue
		}

		p, rerr := readPolicyFresh(ctx, 20*time.Second)
		if rerr == nil && (p.Device != snap.Device || len(p.Missing) != 0) {
			rerr = fmt.Errorf("设备身份不符或策略来源不完整")
		}
		if rerr != nil {
			res.Status = ChangePendingRec
			res.Compensated = false
			res.Problem = joinNotes(res.Problem, "待恢复：补偿前读取实际策略失败（"+rerr.Error()+"），保留现场")
			persist("补偿读取失败", false, "执行中")
			notify(*res)
			continue
		}

		switch s.Kind {
		case Settings:
			if s.ProfileBefore == nil || res.Profile == nil {
				res.Status, res.Problem = ChangePendingRec, joinNotes(res.Problem, "待恢复：缺少配置文件原值或写后读数")
			} else if live := profileByName(p, res.Profile.Name); live == nil || !live.Writable ||
				live.Version != res.Profile.Version || !profileSameTarget(*live, *res.Profile) {
				res.Status, res.Problem = ChangePendingRec, joinNotes(res.Problem, "待恢复：配置文件归属、权限或内容发生变化")
			} else {
				rev := Step{Kind: Settings, ProfileBefore: live, ProfileAfter: s.ProfileBefore}
				compensateVerifyLoop(ctx, dir, rev, writeStepTimeout(ctx, rev), res)
			}
			persist("配置文件补偿", false, "执行中")
			notify(*res)
		case Create:
			cur := findWrittenRule(p, s, res.Rule)
			if cur == nil {
				if _, reused := findRuleByID(p, s.After.ID); reused {
					res.Status = ChangePendingRec
					res.Problem = joinNotes(res.Problem, "待恢复：原生标识被复用，保留现有对象")
					notify(*res)
					continue
				}
				// 当前已不存在，视同已回到原先不存在（仍核对回读缺席）。
				res.Compensated = true
				res.Verified = false
				res.Status = ChangeCompensate
				res.Rule = nil
				res.Problem = joinNotes(res.Problem, "已补偿：回读确认本次新建对象当前已不存在")
				persist("缺席补偿确认", false, "执行中")
				notify(*res)
				continue
			}
			// 仅当现值仍等于本次写后值（目标）才允许删除本次实例，否则保留现场。
			if res.Rule == nil || cur.Version != res.Rule.Version || !ChangeRuleMatchesTarget(*cur, *s.After) {
				res.Status = ChangePendingRec
				res.Compensated = false
				res.Problem = joinNotes(res.Problem, "待恢复：对象现值已被后续/外部修改，不等于本次写后值，保留现场未删除")
				persist("归属变化保留现场", false, "执行中")
				notify(*res)
				continue
			}
			bc := *cur
			cmpStep := Step{ID: "cmp-" + randomHexSuffix(3), Kind: Delete, Before: &bc, After: nil, Reason: "失败补偿：删除本次新建实例"}
			werr := writeStepTimeout(context.WithValue(ctx, ruleReadKey{}, p.rulePaths), cmpStep)
			compensateVerifyLoop(ctx, dir, cmpStep, werr, res)
			if res.Compensated {
				res.Problem = joinNotes(res.Problem, "已撤销新增规则，回读确认已删除。")
			}
			persist("新建补偿结果", false, "执行中")
			notify(*res)

		case Edit, Enable, Disable:
			cur := findWrittenRule(p, s, res.Rule)
			origBefore := originalBeforeFromSnapshot(*snap, s.Before)
			if cur == nil || origBefore == nil {
				res.Status = ChangePendingRec
				res.Compensated = false
				res.Problem = joinNotes(res.Problem, "待恢复：找不到当前实例或快照原值，保留现场")
				persist("补偿缺对象", false, "执行中")
				notify(*res)
				continue
			}
			// 现值必须仍等于写后回读值或目标值。
			matchesPost := res.Rule != nil && cur.Version == res.Rule.Version && ChangeRuleMatchesTarget(*cur, *res.Rule)
			if !matchesPost {
				res.Status = ChangePendingRec
				res.Compensated = false
				res.Problem = joinNotes(res.Problem, "待恢复：对象现值已被外部改动（不等于写后值），保留现场不覆盖")
				persist("补偿外部改动保留", false, "执行中")
				notify(*res)
				continue
			}
			bc, ac := *cur, *origBefore
			ac.ID = bc.ID
			cmpStep := Step{ID: "cmp-" + randomHexSuffix(3), Kind: Edit, Before: &bc, After: &ac, Reason: "失败补偿：恢复原规则字段与启停"}
			werr := writeStepTimeout(ctx, cmpStep)
			compensateVerifyLoop(ctx, dir, cmpStep, werr, res)
			if res.Compensated {
				res.Problem = joinNotes(res.Problem, "已恢复原规则和启停状态，回读一致。")
			}
			persist("字段补偿结果", false, "执行中")
			notify(*res)

		case Delete:
			origBefore := originalBeforeFromSnapshot(*snap, s.Before)
			if origBefore == nil {
				res.Status = ChangePendingRec
				res.Compensated = false
				res.Problem = joinNotes(res.Problem, "待恢复：快照缺少被删规则完整原值，无法安全重建")
				persist("补偿缺快照原值", false, "执行中")
				notify(*res)
				continue
			}
			if existing, ok := findRuleByID(p, origBefore.ID); ok && existing.ID.Name == origBefore.ID.Name {
				res.Status = ChangePendingRec
				res.Compensated = false
				res.Problem = joinNotes(res.Problem, "待恢复：原内部标识位置已出现其他对象，保留现场未重建")
				persist("补偿标识占用", false, "执行中")
				notify(*res)
				continue
			}
			afterCopy := *origBefore
			cmpStep := Step{ID: "cmp-" + randomHexSuffix(3), Kind: Create, After: &afterCopy, Reason: "失败补偿：按快照原值重建本次删除的规则"}
			werr := writeStepTimeout(ctx, cmpStep)
			compensateVerifyLoop(ctx, dir, cmpStep, werr, res)
			if res.Compensated {
				res.Problem = joinNotes(res.Problem, "已按快照恢复原规则，回读一致。")
			}
			// 补偿重建成功后按新回读实例身份恢复原标签。
			if res.Compensated && res.Rule != nil {
				origT := t1TagsForRule(*snap, *origBefore)
				if len(origT) > 0 {
					p2, perr := readPolicyFresh(ctx, 15*time.Second)
					if perr == nil {
						if ct, terr := readTagsFresh(ctx, dir, p2, 15*time.Second); terr == nil {
							if _, nerr := commitTagsTimeout(ctx, dir, p2, ct.Version, []Step{{Kind: Labels, Before: res.Rule, After: res.Rule, ChangeTags: true, TagsAfter: origT, TagsBefore: ct.ByInstance[res.Rule.Key()]}}); nerr != nil {
								res.TagsVerified = false
								res.Problem = joinNotes(res.Problem, "补偿重建的标签重关联失败："+nerr.Error())
							} else if afterT, aerr := readTagsFresh(ctx, dir, p2, 15*time.Second); aerr == nil {
								res.Tags = slices.Clone(afterT.ByInstance[res.Rule.Key()])
								res.TagsVerified = tagSliceEqual(res.Tags, origT)
							}
						}
					}
				}
			}
			persist("删除补偿结果", false, "执行中")
			notify(*res)
		}
	}
}

func t1TagsForRule(snap Snapshot, r Rule) []Tag {
	return slices.Clone(snap.Tags.ByInstance[r.Key()])
}

func writeAccessCheck(ctx context.Context, hooks ChangeExecHooks, admin bool) error {
	if hooks.Access != nil {
		return hooks.Access(admin)
	}
	return nil
}

func originalBeforeFromSnapshot(snap Snapshot, before *Rule) *Rule {
	if before == nil {
		return nil
	}
	for _, r := range snap.Rules {
		if r.Key() == before.Key() {
			c := r
			return &c
		}
	}
	return nil
}

func compensateVerifyLoop(ctx context.Context, dir string, cmpStep Step, werr error, res *Result) {
	ctx, cancel := context.WithTimeout(ctx, execVerifyBudget)
	defer cancel()
	deadline := time.Now().Add(execVerifyBudget)
	sameName := -1
	for {
		remain := time.Until(deadline)
		if remain <= 0 {
			break
		}
		p, err := readPolicyFresh(ctx, remain)
		if err == nil && p.Version != "" && len(p.Missing) == 0 && p.ActiveRules != nil &&
			(cmpStep.Before == nil || cmpStep.Before.ID.Device == p.Device) &&
			(cmpStep.After == nil || cmpStep.After.ID.Device == p.Device) {
			ruleOK, activeOK, _, gr, gp, _, _ := evalTargetState(p, cmpStep, sameName)
			if ruleOK && activeOK {
				res.Compensated = true
				res.Verified = false
				res.Status = ChangeCompensate
				res.Written = true
				res.Rule = gr
				res.Profile = gp
				if werr != nil {
					res.Problem = joinNotes(res.Problem, "撤销时接口返回异常，回读已确认恢复。")
				}
				res.At = time.Now()
				return
			}
			if gr != nil {
				res.Rule = gr
			}
		}
		if !sleepPoll(ctx, execPollInterval) {
			break
		}
	}
	res.Compensated = false
	res.Status = ChangePendingRec
	res.Verified = false
	msg := "补偿后 10 秒内未回读到原状态，列为待恢复"
	if werr != nil {
		msg = "补偿接口返回 " + werr.Error() + "；" + msg
	}
	res.Problem = joinNotes(res.Problem, msg)
	res.At = time.Now()
}

func compensateTagStep(ctx context.Context, dir string, s Step, origTags map[string][]Tag, res *Result) {
	p, err := readPolicyFresh(ctx, 20*time.Second)
	if err != nil {
		res.Status = ChangePendingRec
		res.Compensated = false
		return
	}
	anchor := s.Before
	if res.Rule != nil {
		if cur, ok := findRuleExact(p, res.Rule); ok {
			anchor = &cur
		}
	}
	if anchor == nil {
		res.Status = ChangePendingRec
		return
	}
	cur, ok := findRuleExact(p, anchor)
	if !ok {
		res.Status = ChangePendingRec
		res.Problem = joinNotes(res.Problem, "待恢复：补偿标签时原实例已不存在")
		return
	}
	want, ok := origTags[s.ID]
	if !ok {
		want = slices.Clone(s.TagsBefore)
	}
	ct, err := readTagsFresh(ctx, dir, p, 15*time.Second)
	if err != nil {
		res.Status = ChangePendingRec
		return
	}
	c := cur
	_, err = commitTagsTimeout(ctx, dir, p, ct.Version, []Step{{Kind: Labels, Before: &c, After: &c, ChangeTags: true, TagsBefore: ct.ByInstance[c.Key()], TagsAfter: want}})
	if err != nil {
		res.Status = ChangePendingRec
		res.Compensated = false
		res.Problem = joinNotes(res.Problem, "标签补偿失败，待恢复："+err.Error())
		return
	}
	at, _ := readTagsFresh(ctx, dir, p, 15*time.Second)
	if tagSliceEqual(at.ByInstance[c.Key()], want) {
		res.Compensated = true
		res.Verified = false
		res.TagsVerified = true
		res.Tags = slices.Clone(at.ByInstance[c.Key()])
		res.Status = ChangeCompensate
	} else {
		res.Compensated = false
		res.Status = ChangePendingRec
	}
}

func verifyOutstandingCompleted(ctx context.Context, dir string, steps []Step, results []Result, origTags map[string][]Tag, tagVer *string) {
	_ = origTags
	for i, s := range steps {
		res := &results[i]
		if res.Compensated || res.Status == ChangeNotRun || res.Status == ChangeUnchanged || res.Status == ChangePendingRec {
			continue
		}
		if stepIsPureTag(s) {
			p, err := readPolicyFresh(ctx, 15*time.Second)
			if err != nil {
				continue
			}
			t, terr := readTagsFresh(ctx, dir, p, 10*time.Second)
			if terr != nil {
				continue
			}
			*tagVer = t.Version
			if res.Rule != nil {
				res.Tags = slices.Clone(t.ByInstance[res.Rule.Key()])
			} else if s.After != nil {
				res.Tags = slices.Clone(t.ByInstance[s.After.Key()])
			}
			if tagSliceEqual(res.Tags, wantTagsOf(s, nil)) {
				res.TagsVerified = true
				res.Verified = true
				res.Status = ChangeTagOK
			}
			continue
		}
		if !res.Written || res.Verified || res.Status == ChangeVerifTO {
			continue
		}
		p, err := readPolicyFresh(ctx, 15*time.Second)
		if err != nil {
			continue
		}
		ruleOK, activeOK, notApp, gr, gp, _, naReason := evalTargetState(p, s, -1)
		res.Rule = gr
		if gp != nil {
			res.Profile = gp
		}
		if ruleOK && activeOK {
			res.Verified = true
			res.Status = ChangeVerifOK
			res.Written = true
			if stepWantsTags(s) && s.After != nil && gr != nil {
				if t, terr := readTagsFresh(ctx, dir, p, 10*time.Second); terr == nil {
					res.Tags = slices.Clone(t.ByInstance[gr.Key()])
					res.TagsVerified = tagSliceEqual(res.Tags, wantTagsOf(s, nil))
				}
			}
		} else if ruleOK && notApp {
			res.Written = true
			res.Verified = false
			res.Status = ChangeWrittenNA
			res.Problem = joinNotes(res.Problem, naReason+"（完成后重新读取核实）")
		} else {
			res.Verified = false
		}
	}
}

func summarizeSnapshotStatus(results []Result, cancelled bool) string {
	verified, writtenNA, failed, unver, compensated, pendingRec, notRun, unchanged, tagOK := 0, 0, 0, 0, 0, 0, 0, 0, 0
	for _, r := range results {
		switch r.Status {
		case ChangeVerifOK:
			if r.Verified {
				verified++
			}
		case ChangeTagOK:
			if r.TagsVerified {
				tagOK++
			}
		case ChangeWrittenNA:
			writtenNA++
		case ChangeApplyFail:
			failed++
		case ChangeVerifTO:
			unver++
		case ChangeCompensate:
			compensated++
		case ChangePendingRec:
			pendingRec++
		case ChangeNotRun:
			notRun++
		case ChangeUnchanged:
			unchanged++
		}
	}
	total := len(results)
	if verified+tagOK == total && !cancelled {
		return "已完成（策略已验证）"
	}
	if compensated > 0 && failed == 0 && unver == 0 && pendingRec == 0 && verified == 0 && tagOK == 0 {
		return ChangeCompensate + "（已回读确认回到操作前）"
	}
	if pendingRec > 0 {
		return "部分完成（含待恢复项 " + fmt.Sprint(pendingRec) + "）"
	}
	if verified == 0 && tagOK == 0 && failed+unver > 0 && compensated == 0 {
		return ChangeApplyFail
	}
	if cancelled {
		return "部分完成（用户停止后续步骤）"
	}
	if writtenNA > 0 && failed == 0 && unver == 0 {
		return "已完成（部分已写入当前未适用）"
	}
	_ = notRun
	_ = unchanged
	return ChangePartial
}

func undoAllSucceeded(steps []Step, results []Result) bool {
	if len(results) != len(steps) || len(results) == 0 {
		return false
	}
	for i, r := range results {
		s := steps[i]
		if stepIsPureTag(s) {
			if !r.TagsVerified || r.Compensated {
				return false
			}
			continue
		}
		if !r.Verified || r.Compensated {
			return false
		}
		if stepWantsTags(s) && !r.TagsVerified {
			return false
		}
	}
	return true
}

// ReverifyChangeResults 对超时或已写入项做只读重新读取核实；绝不调用 WriteStep 或重复新建规则。
func ReverifyChangeResults(ctx context.Context, dir string, snap Snapshot) (Snapshot, string) {
	p, err := readPolicyFresh(ctx, execReadTimeout)
	if err != nil {
		return snap, "重新读取策略失败：" + err.Error()
	}
	t, terr := readTagsFresh(ctx, dir, p, 20*time.Second)
	results := slices.Clone(snap.Results)
	for i := range results {
		if i >= len(snap.Steps) {
			break
		}
		res := &results[i]
		s := snap.Steps[i]
		if res.Compensated || res.Status == ChangePendingRec || (res.Status != ChangeVerifTO && !res.Written) {
			continue
		}
		if stepIsPureTag(s) {
			if terr == nil && res.Tags != nil {
				// 以目标实例键重新读取标签。
				anchor := s.Before
				if anchor != nil {
					curT := t.ByInstance[anchor.Key()]
					res.Tags = slices.Clone(curT)
					res.TagsVerified = tagSliceEqual(curT, wantTagsOf(s, nil))
					res.Verified = res.TagsVerified
					if res.TagsVerified {
						res.Status = ChangeTagOK
					}
				}
			}
			continue
		}
		ruleOK, activeOK, notApp, gr, gp, detail, naReason := evalTargetState(p, s, -1)
		if gr != nil {
			res.Rule = gr
		}
		if gp != nil {
			res.Profile = gp
		}
		switch {
		case ruleOK && activeOK:
			res.Written = true
			res.Verified = true
			res.Status = ChangeVerifOK
			res.Problem = "重新读取已核实与目标一致"
			if stepWantsTags(s) && terr == nil && gr != nil {
				res.Tags = slices.Clone(t.ByInstance[gr.Key()])
				res.TagsVerified = tagSliceEqual(res.Tags, wantTagsOf(s, nil))
				if !res.TagsVerified {
					res.Problem = "规则已核实一致，但标签仍未验证/不一致"
				}
			}
		case ruleOK && notApp:
			res.Written = true
			res.Verified = false
			res.Status = ChangeWrittenNA
			res.Problem = naReason + "（重新读取核实持久一致）"
		case res.Written:
			res.Verified = false
			res.Status = ChangeVerifTO
			res.Problem = "重新读取后仍未确认目标状态：" + detail
		}
		res.At = time.Now()
	}
	return saveUpdatedSnapshotResults(dir, snap, results, "只读重读更新")
}

// RetryChangeTags 仅对「规则已写入核实、标签保存失败」的步骤重新执行 CommitTags，
// 绝不调用 WriteStep，不会重复创建规则。调用方用本地权限 fwBeginWrite(false) 包裹。
func RetryChangeTags(ctx context.Context, dir string, snap Snapshot, access func(bool) error) (Snapshot, string) {
	if access != nil {
		if err := access(false); err != nil {
			return snap, "本地标签写入权限检查失败：" + err.Error()
		}
	}
	p, err := readPolicyFresh(ctx, execReadTimeout)
	if err != nil {
		return snap, "读取策略失败：" + err.Error()
	}
	// 用最新标签关联快照中的步骤引用与目标原标签。
	if p.Device == "" || p.Device != snap.Device || len(p.Missing) != 0 {
		return snap, "设备身份或策略来源不完整，未重试标签"
	}
	tags, err := readTagsFresh(ctx, dir, p, 15*time.Second)
	if err != nil {
		return snap, "重新读取标签失败：" + err.Error()
	}
	expected := tags.Version
	steps := slices.Clone(snap.Steps)
	results := slices.Clone(snap.Results)
	changed := false
	for i := range results {
		if i >= len(steps) {
			break
		}
		s := steps[i]
		res := &results[i]
		if res.Compensated || res.TagsVerified || !stepWantsTags(s) {
			continue
		}
		// 定位已存在的真实规则实例（绝不 WriteStep 重建）。
		var target *Rule
		if res.Rule != nil {
			if cur, ok := findRuleExact(p, res.Rule); ok {
				target = &cur
			}
		}
		if target == nil && stepIsPureTag(s) && s.Before != nil {
			if cur, ok := findRuleExact(p, s.Before); ok {
				target = &cur
			}
		}
		if target == nil {
			res.Problem = joinNotes(removeTagFailureNote(res.Problem), "仅重试标签未执行：当前策略中找不到已核实规则实例")
			continue
		}
		if !stepIsPureTag(s) && (!s.CanUndo(*res) || res.Rule == nil || target.Version != res.Rule.Version) {
			res.Problem = joinNotes(res.Problem, "规则归属或写后内容已变化，未重试标签")
			continue
		}
		original := snap.Tags.ByInstance[target.Key()]
		if !tagSliceEqual(tags.ByInstance[target.Key()], original) && !tagSliceEqual(tags.ByInstance[target.Key()], s.TagsAfter) {
			res.Problem = joinNotes(res.Problem, "关联已被修改，未覆盖当前标签")
			continue
		}
		applyResultTags(ctx, dir, p, s, target, res, &expected)
		if res.TagsVerified {
			changed = true
			if stepIsPureTag(s) {
				res.Status = ChangeTagOK
				res.Verified = true
				res.Written = true
				res.Problem = "标签重试已保存并回读一致（未重复写入规则）"
			}
		}
		res.At = time.Now()
	}
	_ = changed
	return saveUpdatedSnapshotResults(dir, snap, results, "标签重试")
}

func saveUpdatedSnapshotResults(dir string, fallback Snapshot, results []Result, stage string) (Snapshot, string) {
	target := fallback
	if latest, err := LoadSnapshot(dir, fallback.ID); err == nil && latest.ID == fallback.ID {
		target = latest
	}
	target.Results = slices.Clone(results)
	target.Status = summarizeSnapshotStatus(results, false)
	target.Finished = true
	if err := SaveSnapshot(dir, target); err != nil {
		return target, stage + "结果持久化到快照失败：" + err.Error()
	}
	return target, ""
}
