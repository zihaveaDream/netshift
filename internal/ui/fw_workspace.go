package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

const (
	fwPorts = iota
	fwRules
	fwConnections
	fwAccess
	fwHistory
	fwTabCount
)

var fwTabNames = []string{
	fwPorts: "端口管理", fwRules: "规则管理", fwConnections: "实时连接",
	fwAccess: "访问日志", fwHistory: "备份恢复",
}

// 关联页使用自己的视图，普通页的搜索、选中和滚动状态留在原对象中。
type fwOrigin struct {
	Summary string
	Flows   []fw.Flow
	Rule    *fw.Rule
}

type fwViewState struct {
	Query, Sort, Current string
	Filters              map[string]string
	Selected, Expanded   map[string]bool
	Scroll               ui.ScrollState
	Source               *fwOrigin
	More                 bool
	Shown, Total         int
	Page, PageSize       int
	Descending           bool
	portHold             *fwPortHold
	anchor               fwScrollAnchor
	flow                 connFlowView
	At                   time.Time
	Notice               string
}

func fwNewView() *fwViewState {
	return &fwViewState{
		PageSize: 50, Filters: make(map[string]string), Selected: make(map[string]bool),
		Expanded: make(map[string]bool),
	}
}

func (v *fwViewState) ResetScroll() {
	v.releasePortHold()
	v.anchor = fwScrollAnchor{}
	v.Page = 0
	v.Scroll.X, v.Scroll.Y = 0, 0
	v.flow.scroll.X, v.flow.scroll.Y = 0, 0
	v.Notice = ""
}

func (v *fwViewState) ClearFilters() {
	v.Query = ""
	clear(v.Filters)
	v.ResetScroll()
}

// 只在完整读取后调用。过滤隐藏不算作删除，视图位置保持不变。
func (v *fwViewState) CheckCurrent(present map[string]bool) {
	if v.Current != "" && !present[v.Current] {
		delete(v.Selected, v.Current)
		delete(v.Expanded, v.Current)
		v.Current = ""
		v.Notice = "原记录已结束或已移除"
	}
}

type fwLocation struct {
	tab  int
	view *fwViewState
}

type firewallWorkspace struct {
	tab                      int
	views                    [fwTabCount]*fwViewState
	view                     *fwViewState
	trail                    []fwLocation
	dialogs                  []*fwDialog
	focusSearch, elevateHere bool
	writing, exitPrompt      bool

	ctx, viewCtx                context.Context
	stop, stopView              context.CancelFunc
	policy                      fw.Policy
	tags                        fw.TagIndex
	policyErr, tagErr, watchErr string
	reading, readAgain          bool
	readSerial                  uint64
	policySerial                uint64
	stopPolicy                  context.CancelFunc
	stopWatch                   context.CancelFunc
	showReading                 bool

	traffic fwTrafficState
	rules   fwRuleState
	change  fwChangeState
	history fwHistoryState
}

func (a *App) fwView() *fwViewState {
	s := &a.fw
	if s.view == nil {
		if s.views[s.tab] == nil {
			s.views[s.tab] = fwNewView()
		}
		s.view = s.views[s.tab]
	}
	return s.view
}

func (a *App) fwNotice(msg string) {
	if dlg := a.fwTop(); dlg != nil {
		dlg.Error = msg
		a.invalidateWindows("main")
		return
	}
	a.fwView().Notice = msg
	a.invalidateWindows("main")
}

// 主动操作的结果与后台刷新分开，复用主窗口的短时提示和状态栏。
func (a *App) fwFeedback(msg string) {
	if strings.TrimSpace(msg) != "" {
		a.setActionStatus("main", "防火墙", msg)
	}
}

func (a *App) fwCounts(shown, total int, at time.Time) {
	v := a.fwView()
	v.Shown, v.Total, v.At = shown, total, at
}

func (a *App) fwSelectTab(tab int) {
	if tab < 0 || tab >= fwTabCount || len(a.fw.dialogs) > 0 {
		return
	}
	a.fw.trail = nil
	a.fwEnter(tab, nil)
}

func (a *App) fwEnter(tab int, v *fwViewState) {
	a.fwStopView()
	a.fw.tab, a.fw.view = tab, v
	a.fw.focusSearch = false
	a.fwResume()
	a.invalidateWindows("main")
}

func (a *App) fwLink(tab int, source fwOrigin) {
	s := &a.fw
	if s.writing || len(s.dialogs) > 0 {
		return
	}
	frozen, err := fw.Clone(source)
	if err != nil {
		a.fwNotice("保存来源条件失败：" + err.Error())
		return
	}
	if len(s.trail) >= 32 {
		a.fwNotice("关联层级已达上限，请先返回来源或切换普通页签")
		return
	}
	s.trail = append(s.trail, fwLocation{tab: s.tab, view: a.fwView()})
	v := fwNewView()
	v.Source = &frozen
	a.fwEnter(tab, v)
}

func (a *App) fwRelatedRules(flows []fw.Flow, summary string) {
	a.fwLink(fwRules, fwOrigin{Summary: summary, Flows: flows})
}

func (a *App) fwRelatedPorts(rule fw.Rule) {
	a.fwLink(fwPorts, fwOrigin{Summary: rule.Name, Rule: &rule})
}

func (a *App) fwBack() {
	s := &a.fw
	if n := len(s.trail); n > 0 {
		prev := s.trail[n-1]
		s.trail = s.trail[:n-1]
		a.fwEnter(prev.tab, prev.view)
		return
	}
	a.showNetworkPage()
}

// 日志订阅属于整个应用会话；视图上下文仅控制可见页的采样、详情和刷新。
func (a *App) fwSuspend() {
	a.fwStopView()
	a.fwStopPolicy()
	if a.fw.stopWatch != nil {
		a.fw.stopWatch()
		a.fw.stopWatch = nil
	}
}

func (a *App) fwStopPolicy() {
	s := &a.fw
	if s.stopPolicy != nil {
		s.stopPolicy()
		s.stopPolicy = nil
	}
	s.policySerial++
	s.reading, s.readAgain, s.showReading = false, false, false
	s.resetPortPolicy()
}

// 只读目录与原生入站快照均没有编辑版本，切换阶段时主动丢弃旧判定。
func (s *firewallWorkspace) resetPortPolicy() {
	if s.policy.Version == "" {
		s.traffic.listeners, s.traffic.nicCache = nil, nil
		s.policy.Profiles, s.policy.Adapters = nil, nil
	}
}

func (a *App) fwStopView() {
	s := &a.fw
	a.cancelPortQuickCheck()
	if s.history.readingPlan {
		s.history.planSerial++
		s.history.readingPlan = false
	}
	s.traffic.portDeadline = time.Time{}
	if s.stopView != nil {
		s.stopView()
		s.traffic.icons.loading = nil
		s.stopView, s.viewCtx = nil, nil
		s.readSerial++
	}
}

func (a *App) fwResume() {
	s := &a.fw
	if a.work.page != pageFirewall || a.isClosed() || s.viewCtx != nil {
		return
	}
	if s.ctx == nil {
		s.ctx, s.stop = context.WithCancel(context.Background())
	}
	a.fwView()
	s.viewCtx, s.stopView = context.WithCancel(s.ctx)
	ctx, tab := s.viewCtx, s.tab
	// 策略监听覆盖整个防火墙工作区。页面切换只重启各自的流量采样。
	now := time.Now()
	read := s.needsPolicyOnEnter(now)
	tagsOnly := s.canRetryTags(now)
	if s.stopWatch == nil || s.watchErr != "" {
		a.fwWatchPolicy()
	}
	if read {
		a.fwLoadPolicy(tagsOnly)
	}
	a.fwRefreshPage()
	if tab != fwPorts && tab != fwConnections {
		return
	}
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				a.postAffectingIf([]string{"main"}, func() bool {
					if ctx.Err() == nil {
						a.fwRefreshTraffic(ctx, tab)
					}
					return false
				})
			}
		}
	}()
}

// 短时间内在五个子页间往返复用已验证读数。重新进入工作区、通知失败、
// 读数缺失或过期时重新取数，手动刷新和系统变更不受此限制。
func (s *firewallWorkspace) needsPolicyOnEnter(now time.Time) bool {
	return !s.reading && (!s.recentPolicy(now) || s.tagErr != "" || s.tags.Version == "")
}

func (s *firewallWorkspace) recentPolicy(now time.Time) bool {
	return s.stopWatch != nil && s.watchErr == "" && s.policyErr == "" && s.policy.Device != "" &&
		s.policy.Version != "" && s.policy.ActiveRules != nil && len(s.policy.Missing) == 0 && s.hasFullProfiles() &&
		!now.Before(s.policy.At) && now.Sub(s.policy.At) < 30*time.Second
}

func (s *firewallWorkspace) hasFullProfiles() bool {
	for _, profile := range s.policy.Profiles {
		if len(profile.Missing) != 0 {
			return false
		}
	}
	return len(s.policy.Profiles) != 0
}

func (s *firewallWorkspace) canRetryTags(now time.Time) bool {
	return !s.writing && s.draftReadProblem() == fwTagLoadFailed && s.recentPolicy(now)
}

func (a *App) fwWatchPolicy() {
	s := &a.fw
	if s.stopWatch != nil {
		s.stopWatch()
	}
	ctx, stop := context.WithCancel(s.ctx)
	s.stopWatch, s.watchErr = stop, ""
	go func() {
		err := fw.WatchPolicy(ctx, func() {
			a.postAffectingIf([]string{"main"}, func() bool {
				if ctx.Err() != nil {
					return false
				}
				a.fwReadPolicy()
				return true
			})
		})
		if err != nil && ctx.Err() == nil {
			a.postAffectingIf([]string{"main"}, func() bool {
				if ctx.Err() != nil {
					return false
				}
				s.watchErr = "策略变更通知中断：" + err.Error()
				return true
			})
		}
	}()
}

func (a *App) fwShutdown() {
	s := &a.fw
	if s.stop != nil {
		a.fwSuspend()
		s.stop()
		s.stop = nil
		a.fwStopTraffic()
	}
}

func (a *App) fwRefresh() {
	s := &a.fw
	if s.viewCtx == nil {
		return
	}
	if s.watchErr != "" {
		s.watchErr = ""
		a.fwSuspend()
		a.fwResume()
		return
	}
	// 手动刷新可以复用正在进行的查询，不能像策略变更一样清空快速目录。
	if !s.reading {
		a.fwReadPolicy()
	}
	a.fwRefreshPage()
}

func (a *App) fwRefreshPage() {
	s := &a.fw
	switch s.tab {
	case fwPorts, fwConnections:
		a.fwRefreshTraffic(s.viewCtx, s.tab)
	case fwHistory:
		a.fwRefreshHistory(s.viewCtx)
	}
}

// 同时只允许一份策略读取；视图换代、写入及变更通知使迟到结果失效。
// 读取针对全量来源，界面的筛选与排序不传给系统。
func (a *App) fwReadPolicy() {
	a.fwLoadPolicy(false)
}

// 用户主动重试时，若只有本地标签失败，用仍在监听的完整策略重新关联标签。
// 真实系统变更、手动刷新和首次进入始终保留原有的全量读取路径。
func (a *App) fwRetryDraftRead() {
	s := &a.fw
	if s.reading || s.readAgain || s.writing {
		return
	}
	if s.watchErr != "" {
		a.fwRefresh()
		return
	}
	a.fwLoadPolicy(s.canRetryTags(time.Now()))
}

func (a *App) fwLoadPolicy(tagsOnly bool) {
	s := &a.fw
	if s.viewCtx == nil || s.ctx == nil || a.store == nil || a.isClosed() {
		return
	}
	if s.reading || s.writing {
		// 首次读取时收到实际变更，立即结束过期查询。由完成回调启动
		// 一轮新查询，期间的多次通知合并，避免使用旧的入站快照。
		if !s.readAgain && s.reading && s.policy.Version == "" && s.stopPolicy != nil {
			s.stopPolicy()
		}
		s.readAgain = true
		s.resetPortPolicy()
		return
	}
	s.reading, s.readAgain, s.showReading = true, false, false
	s.policySerial++
	serial, dir := s.policySerial, a.store.Dir
	ctx, cancel := context.WithTimeout(s.ctx, 45*time.Second)
	s.stopPolicy = cancel
	current := func() bool {
		return serial == s.policySerial && s.reading && s.viewCtx != nil && a.store != nil && a.store.Dir == dir && !s.writing
	}
	timer := time.AfterFunc(300*time.Millisecond, func() {
		a.postAffectingIf([]string{"main"}, func() bool {
			if !current() {
				return false
			}
			s.showReading = true
			return true
		})
	})
	var publish func(fw.Policy)
	if s.policy.Version == "" {
		publish = func(index fw.Policy) {
			a.postAffectingIf([]string{"main"}, func() bool {
				if !current() || s.policy.Version != "" || s.readAgain {
					return false
				}
				s.resetPortPolicy()
				s.policy, s.policyErr = index, ""
				return true
			})
		}
	}
	var cached fw.Policy
	if tagsOnly {
		cached = s.policy.FreezeForChange()
	}
	go func() {
		defer cancel()
		defer timer.Stop()
		p := cached
		var err error
		if !tagsOnly {
			p, err = fw.ReadPolicyProgress(ctx, publish)
		}
		if err == nil {
			err = ctx.Err()
		}
		var tags fw.TagIndex
		var tagErr error
		if err == nil {
			tags, tagErr = fw.ReadTags(dir, p)
		}
		a.postAffectingIf([]string{"main"}, func() bool {
			if !current() {
				return false
			}
			s.reading, s.showReading, s.stopPolicy = false, false, nil
			if s.readAgain || tagsOnly && (!s.recentPolicy(time.Now()) || s.policy.Version != p.Version || s.policy.Device != p.Device) {
				s.resetPortPolicy()
				// 查询期间收到了真实变更通知。丢弃过期结果，新一轮仍会发布快速目录。
				a.fwReadPolicy()
				return true
			}
			if err != nil {
				s.policyErr = err.Error()
				if s.policy.Version == "" && !s.policy.HasListenerPolicy() {
					s.resetPortPolicy()
					s.policy.Missing = nil
					if len(s.policy.Rules) > 0 {
						s.policyErr = "当前显示只读目录，完整条件未读取。" + s.policyErr
					}
				}
				return true
			}
			if !tagsOnly {
				// 同一编辑版本的两次采样也可能有不同的端点网卡证据。
				s.traffic.listeners, s.traffic.nicCache = nil, nil
				s.policy, s.policyErr = p, ""
			}
			if tagErr != nil {
				s.tagErr = tagErr.Error()
			} else {
				s.tags, s.tagErr = tags, ""
			}
			return true
		})
	}()
}

const (
	fwPolicyChecking   = "正在加载防火墙规则，请稍候…"
	fwPolicyLoadFailed = "防火墙规则加载失败"
	fwTagLoadFailed    = "标签加载失败"
)

func fwDraftReadMessage(issue string) bool {
	return issue == fwPolicyChecking || issue == fwPolicyLoadFailed || issue == fwTagLoadFailed
}

// 只读目录、入站快照和缺少来源的策略可以浏览，不能用来提交草稿。
func (s *firewallWorkspace) draftReadProblem() string {
	switch {
	case s.reading || s.readAgain:
		return fwPolicyChecking
	case s.policyErr != "" || s.policy.Device == "" || s.policy.Version == "" || s.policy.ActiveRules == nil || len(s.policy.Missing) != 0:
		return fwPolicyLoadFailed
	case s.tagErr != "" || s.tags.Version == "":
		return fwTagLoadFailed
	}
	return ""
}

// 编辑器、快捷配置和恢复只能提交意图。冻结时不接受过期页面上的原始读数，
// 分析器和执行器分别用全量新读数复核，不以按钮是否可点击作为权限判断。
func (a *App) fwPreview(req fw.Request) {
	s := &a.fw
	switch {
	case s.writing:
		a.fwDetails("操作进行中", "请等待本次写入结束。")
		return
	case s.policyErr != "" || s.tagErr != "":
		a.fwDetails("请先重新读取", a.fwProblems())
		return
	}
	if reason := s.draftReadProblem(); reason != "" {
		a.fwDetails("策略尚未就绪", reason)
		return
	}
	frozen, err := req.Freeze(s.policy, s.tags)
	if err != nil {
		a.fwDetails("暂未生成预览", err.Error())
		return
	}
	a.fwShowPreview(frozen)
}

// 所有持久化动作共用此入口，系统写入还须逐步重核权限和原生身份。
func (a *App) fwBeginWrite(admin bool) error {
	s := &a.fw
	if s.writing || a.busyNow() || a.ApplyBusy() {
		return errors.New("已有操作正在执行，请稍后重试")
	}
	if err := a.writeAccess(admin); err != nil {
		return err
	}
	a.fwStopPolicy()
	s.writing = true
	s.readSerial++
	a.mu.Lock()
	a.busy++
	a.mu.Unlock()
	return nil
}

func (a *App) fwEndWrite() {
	if !a.fw.writing {
		return
	}
	a.fw.writing = false
	a.mu.Lock()
	a.busy--
	a.mu.Unlock()
	a.fwRefresh()
}

func (a *App) fwElevate() {
	if a.fw.writing {
		return
	}
	a.requestElevation()
	a.fw.elevateHere = a.Launch.ConfirmElevate
}

func (a *App) fwHoldExit(quit func()) bool {
	s := &a.fw
	if s.writing {
		a.showMainWindow()
		a.fwNotice("正在保存变更，请等待操作完成或在进度页取消后再退出")
		return true
	}
	if s.exitPrompt {
		return true
	}
	for _, d := range s.dialogs {
		if d.Dirty != nil && d.Dirty() {
			a.showMainWindow()
			s.exitPrompt = true
			a.fwPush(fwDialog{
				Title: "防火墙编辑尚未保存", Cancel: "继续编辑",
				Body:    func(c *ui.Context) { hint(c, "退出会放弃尚未提交的修改。") },
				OnClose: func() { s.exitPrompt = false },
				Actions: func(c *ui.Context) {
					dangerButton(c, "放弃更改", 0, func() {
						a.fwCloseAll()
						a.RequestQuit(quit)
					})
				},
			})
			return true
		}
	}
	return false
}

func (a *App) fwProblems() string {
	return a.fwSourceProblems(true)
}

func (a *App) fwSourceProblems(includePolicy bool) string {
	s := &a.fw
	var problems []string
	if includePolicy && s.policyErr != "" {
		note := "策略读取失败："
		if !s.policy.At.IsZero() {
			note = "策略已过期（" + s.policy.At.Local().Format("15:04:05") + "）："
		}
		problems = append(problems, note+s.policyErr)
	}
	if includePolicy && len(s.policy.Missing) > 0 && s.policy.Version != "" {
		problems = append(problems, "策略缺失："+strings.Join(s.policy.Missing, "、"))
	}
	if s.tagErr != "" {
		problems = append(problems, "标签读取失败："+s.tagErr)
	}
	if s.watchErr != "" {
		problems = append(problems, s.watchErr)
	}
	problems = append(problems, s.tags.Warnings...)
	return strings.Join(problems, "；")
}

func (v *fwViewState) feedback() string {
	if v.Notice != "" {
		return v.Notice
	}
	if v.At.IsZero() {
		return fmt.Sprintf("匹配 %d / %d", v.Shown, v.Total)
	}
	return fmt.Sprintf("匹配 %d / %d    最近读取 %s", v.Shown, v.Total, v.At.Local().Format("15:04:05"))
}
