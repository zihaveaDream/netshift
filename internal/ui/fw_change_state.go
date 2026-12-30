package ui

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// fwChangeState 挂接在工作区 fw.change 字段上；active 指向最近一次打开的会话。
// 所有会话字段只在 UI 线程读写；后台任务通过 postAffecting 回到 UI 线程并检查 closed。
type fwChangeState struct {
	serial uint64
	active *fwChangeSession
}

type fwChangeSession struct {
	dlg          *fwDialog
	req          fw.Request    // 已冻结的请求（PolicyVersion/TagVersion 固定）
	currentIssue func() string // 仅在界面线程核对已冻结的预览与当前工作区
	dir          string        // 预览打开时的数据目录；执行与标签重试均固定此目录

	frozenPolicy fw.Policy
	frozenTags   fw.TagIndex
	idSeed       string
	serial       uint64

	preloading   bool
	preloadErr   string
	analysisStop context.CancelFunc
	retryStop    context.CancelFunc
	listeners    []fw.Flow
	listenerErr  string
	origSnap     *fw.Snapshot
	origSnapErr  string

	choices     map[string]string
	onlyExec    bool
	showSkipped bool
	plan        fw.ChangePlan

	running         bool
	done            bool
	closed          bool
	cancelRequested bool
	cancelFlag      *atomic.Bool

	progressDone, progressTotal int
	resultPage                  int
	progressLabel               string
	timings                     []string
	firstIssue                  string
	results                     []fw.Result
	execSnap                    fw.Snapshot
	execSteps                   []fw.Step
	snapshotID                  string
	started                     bool
	cancelled                   bool
	preWriteErr                 string
	snapErr                     string
	tagNote                     string
	undoMarkErr                 string

	auxRunning, retrying bool
	auxErr               string
	finalSummary         string
}

func (s *fwChangeSession) rebuild() {
	// 纯内存计算（ExpandRule 只做规范化与校验，不做系统写入）。
	s.plan = fw.BuildChangePlan(context.Background(), s.req, s.frozenPolicy, s.frozenTags, s.listeners, s.origSnap, s.choices, s.onlyExec, s.idSeed)
	if s.listenerErr != "" && (s.req.WholeProgram || len(s.req.Origin) != 0) {
		s.plan.Blockers = append(s.plan.Blockers, "无法完整核对同程序的其他监听实例，请重新读取后预览")
	}
	if s.req.ParentID != "" && s.origSnapErr != "" {
		found := false
		for _, b := range s.plan.Blockers {
			if strings.Contains(b, "来源快照读取失败") {
				found = true
			}
		}
		if !found {
			s.plan.Blockers = append(s.plan.Blockers, "来源快照读取失败，不能仅凭部分信息执行恢复/撤销："+s.origSnapErr)
		}
	}
	s.syncStage()
}

// 仅更新界面状态，执行和完成时不重新生成已经确认的计划。
func (s *fwChangeSession) syncStage() {
	if s.dlg == nil {
		return
	}
	previous := s.dlg.Title
	s.dlg.hideCancel = s.running && s.progressTotal == 1
	switch s.stage() {
	case 0:
		s.dlg.Title, s.dlg.Cancel = s.previewDialogTitle(), "取消"
	case 1:
		s.dlg.Title, s.dlg.Cancel = "正在应用变更", "正在处理"
	default:
		s.dlg.Title, s.dlg.Cancel = "变更结果", "关闭"
	}
	if previous != s.dlg.Title {
		s.dlg.scroll.Y = 0
		s.dlg.Error = ""
		s.dlg.entered = false
	}
}

// stage: 0 预览与选择方案；1 正在写入/核查；2 已结束展示结果。
func (s *fwChangeSession) stage() int {
	if s.running {
		return 1
	}
	if s.done {
		return 2
	}
	return 0
}

func (s *fwChangeSession) previewDialogTitle() string {
	base := "变更预览"
	switch s.req.Kind {
	case fw.Restore:
		base = "恢复预览"
	case fw.Undo:
		base = "撤销预览"
	}
	if s.plan.PureTags && !s.plan.NoDiff {
		base = "标签变更预览"
	}
	t := strings.TrimSpace(s.req.Title)
	if t != "" && len([]rune(t)) <= 24 && !strings.Contains(t, base) {
		return base + "：" + t
	}
	return base
}

func (s *fwChangeSession) confirmLabel() string {
	if s.plan.PureTags {
		return "确认保存标签"
	}
	switch s.req.Kind {
	case fw.Restore:
		return "确认恢复"
	case fw.Undo:
		return "确认撤销"
	}
	if s.plan.DeleteCount > 0 && s.plan.AddCount == 0 && s.plan.EditCount == 0 && s.plan.EnableCount == 0 && s.plan.SettingCount == 0 {
		return "确认删除"
	}
	return "确认应用"
}

func (s *fwChangeSession) confirmDisabledReason() string {
	if s.currentIssue != nil && s.stage() == 0 {
		if problem := s.currentIssue(); problem != "" {
			return problem
		}
	}
	switch {
	case s.running:
		return "操作正在执行，不能重复提交"
	case s.done:
		return "本次计划已执行结束"
	case s.preloading:
		return "正在补充监听进程上下文，完成后才能确认"
	case len(s.plan.Blockers) > 0:
		return "仍有阻断项未解决，请查看原因。"
	case len(s.plan.Steps) == 0 && s.plan.NoDiff:
		return "已符合目标，无需要写入的差异"
	case len(s.plan.Steps) == 0:
		return "没有可执行的变更步骤"
	}
	return ""
}

func nonEmptyUIString(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

func fwChangeTagsColor(col string) (ui.Color, bool) {
	t := strings.TrimSpace(col)
	if len(t) != 7 || t[0] != '#' {
		return ui.Color{}, false
	}
	for i := 1; i < 7; i++ {
		c := t[i]
		ok := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !ok {
			return ui.Color{}, false
		}
	}
	return ui.Hex(t), true
}

func fwChangeTagsText(tags []fw.Tag) string {
	if len(tags) == 0 {
		return "未标记"
	}
	names := make([]string, 0, len(tags))
	for _, t := range tags {
		names = append(names, t.Name)
	}
	return strings.Join(names, "、")
}

func (s *fwChangeSession) findStepByID(id string) *fw.Step {
	for i := range s.execSteps {
		if s.execSteps[i].ID == id {
			return &s.execSteps[i]
		}
	}
	return nil
}

// resultStats 汇总结果计数，严格区分已验证、当前未适用、未验证、失败、未执行、已补偿与待恢复。
type fwChangeResultStats struct {
	Verified, WrittenNA, Unverified, Failed, NotRun, Compensated, PendingRecover, TagFailed, Skipped int
}

func (s *fwChangeSession) stats() fwChangeResultStats {
	var st fwChangeResultStats
	for i, r := range s.results {
		if r.Compensated {
			st.Compensated++
			continue
		}
		switch r.Status {
		case fw.ChangePendingRec:
			st.PendingRecover++
		case fw.ChangeVerifTO:
			st.Unverified++
		case fw.ChangeWrittenNA:
			st.WrittenNA++
		case fw.ChangeApplyFail:
			st.Failed++
		case fw.ChangeTagFail:
			// 单独写标签失败只记一次，不重复计入规则失败或待验证。
			st.TagFailed++
		case fw.ChangeNotRun:
			st.NotRun++
		case fw.ChangeUnchanged:
			st.Skipped++
		case fw.ChangeTagOK:
			if r.TagsVerified {
				st.Verified++
			} else {
				st.TagFailed++
			}
		case fw.ChangeVerifOK:
			if r.Verified {
				st.Verified++
			} else {
				st.Unverified++
			}
		default:
			if r.Verified && r.Written {
				st.Verified++
			} else if r.Written {
				st.Unverified++
			} else {
				st.Failed++
			}
		}
		if i < len(s.execSteps) {
			es := s.execSteps[i]
			// 系统规则和随附标签各自回读，前者成功时仍要指出后者的失败。
			if es.Kind != fw.Labels && es.ChangeTags && !r.TagsVerified && (r.Status == fw.ChangeVerifOK || r.Status == fw.ChangeWrittenNA) {
				st.TagFailed++
			}
		}
	}
	return st
}

func (s *fwChangeSession) hasTagFailures() bool {
	for i, r := range s.results {
		if r.Compensated || r.TagsVerified {
			continue
		}
		if r.Status == fw.ChangeTagFail {
			return true
		}
		if i < len(s.execSteps) {
			es := s.execSteps[i]
			if es.Kind != fw.Labels && es.ChangeTags && (r.Verified || r.Status == fw.ChangeWrittenNA) {
				return true
			}
		}
	}
	return false
}

// 来源表单位于预览下层。取消或返回时只移除预览，保留全部编辑状态和滚动位置。
func (a *App) fwPresentChange(sess *fwChangeSession) {
	s := &a.fw
	s.change.serial++
	sess.serial = s.change.serial
	s.change.active = sess
	sess.currentIssue = func() string {
		switch {
		case sess.closed || s.change.active != sess || sess.serial != s.change.serial:
			return "预览已失效，请重新预览。"
		case a.store == nil || a.store.Dir != sess.dir:
			return "数据目录已切换，请在当前目录重新预览。"
		case s.policy.Device != sess.frozenPolicy.Device || s.policy.Version != sess.req.PolicyVersion ||
			s.tags.Version != sess.req.TagVersion:
			return "策略或标签已更新，本次预览已失效。请返回核对后重新预览。"
		case s.writing:
			return "请等待当前操作结束。"
		}
		if problem := s.draftReadProblem(); problem != "" {
			return problem
		}
		if problem := a.fwQuickOriginProblem(); problem != "" {
			return problem
		}
		if problem := a.fwHistoryOriginProblem(sess); problem != "" {
			return problem
		}
		if s.tab == fwConnections && len(sess.req.Origin) != 0 {
			return a.fwConnOriginProblem(sess.req.Origin[0])
		}
		return ""
	}
	sess.rebuild()
	sess.dlg = a.fwPush(fwDialog{
		Title: sess.previewDialogTitle(), Cancel: "取消",
		Locked: func() bool { return sess.running || sess.auxRunning },
		Body:   func(c *ui.Context) { a.fwChangeBody(c, sess) },
		Confirm: func(c *ui.Context) {
			if sess.stage() == 0 && sess.currentIssue != nil && sess.currentIssue() == fwPolicyChecking {
				a.fwDraftReadBanner(c, fwPolicyChecking)
			}
		},
		Actions: func(c *ui.Context) { a.fwChangeActions(c, sess) },
		OnClose: func() {
			sess.closed = true
			if sess.analysisStop != nil {
				sess.analysisStop()
			}
			if sess.retryStop != nil {
				sess.retryStop()
			}
			if s.change.active == sess {
				s.change.active = nil
			}
		},
	})
}

func (a *App) fwShowPreview(req fw.Request) {
	if a.fw.writing {
		a.fwDetails("操作进行中", "当前已有防火墙写入正在执行，请等待完成后再打开新的变更预览。")
		return
	}
	cloned, err := fw.Clone(req)
	if err != nil {
		a.fwDetails("预览请求无效", "无法复制变更意图："+err.Error())
		return
	}
	policyCopy := a.fw.policy.FreezeForChange()
	tagsCopy, err := fw.Clone(a.fw.tags)
	if err != nil {
		a.fwDetails("预览冻结失败", "复制当前策略或标签快照失败，请重新读取策略后再试。")
		return
	}
	if cloned.Kind == "" {
		cloned.Kind = fw.Change
	}
	if cloned.PolicyVersion == "" {
		cloned.PolicyVersion = policyCopy.Version
	}
	if cloned.TagVersion == "" {
		cloned.TagVersion = tagsCopy.Version
	}
	sess := &fwChangeSession{
		req:          cloned,
		frozenPolicy: policyCopy,
		frozenTags:   tagsCopy,
		idSeed:       fw.NewChangeIDSeed(),
		choices:      make(map[string]string),
		preloading:   true,
	}
	if a.store != nil {
		sess.dir = a.store.Dir
	}

	a.fwPresentChange(sess)
	// 只有需要核对同程序其他端口时才补充监听清单。固定端口的独立
	// 新建与编辑已具备全部预览条件，来源进程仍按原流程复核。
	rename := len(sess.plan.Steps) == 1 && fwRenameOnly(sess.plan.Steps[0])
	fixedPort := len(cloned.Origin) == 0 && len(cloned.Steps) > 0 && !slices.ContainsFunc(cloned.Steps, func(st fw.Step) bool {
		return st.Kind != fw.Create && st.Kind != fw.Edit || st.After == nil || st.After.LocalPort == "" || st.After.LocalPort == fw.Any
	})
	if cloned.ParentID == "" && !cloned.WholeProgram && (rename || fixedPort || len(cloned.Origin) > 0 &&
		a.fwQuickDraft() != nil) && !slices.ContainsFunc(sess.plan.Conflicts, func(c fw.ChangeConflict) bool {
		return c.Kind == "shared_process"
	}) {
		sess.preloading = false
		return
	}

	// 异步补充监听上下文（共享进程、端口占用核对）；策略与版本始终保持冻结值。
	dir := sess.dir
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	sess.analysisStop = cancel
	go func() {
		defer cancel()
		listeners, lerr := fw.ListListeners(ctx)
		var original *fw.Snapshot
		var snapshotErr error
		if cloned.ParentID != "" {
			snapshot, err := fw.LoadSnapshot(dir, cloned.ParentID)
			snapshotErr = err
			if err == nil {
				original = &snapshot
			}
		}
		a.postAffectingIf([]string{"main"}, func() bool {
			if sess.closed || sess != a.fw.change.active || a.store == nil || a.store.Dir != dir {
				return false
			}
			sess.origSnap = original
			if snapshotErr != nil {
				sess.origSnapErr = snapshotErr.Error()
			}
			sess.preloading = false
			if lerr != nil {
				sess.listenerErr = "监听器补充读取失败：" + lerr.Error()
			} else {
				sess.listeners = slices.Clone(listeners)
			}
			sess.rebuild()
			return true
		})
	}()
}
