package ui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"netshift/internal/configsvc"
	"netshift/internal/ipv6"
	"netshift/internal/netcfg"
	"netshift/internal/store"
	"netshift/internal/tasks"
)

// DNS choice labels of the IPv6 page; the zero value means 保持不变.
const (
	ipv6DNSKeepChoice   = "保持不变"
	ipv6DNSAutoChoice   = "自动（DHCP / 路由器通告）"
	ipv6DNSManualChoice = "手动"
)

var ipv6DNSChoices = []string{ipv6DNSKeepChoice, ipv6DNSAutoChoice, ipv6DNSManualChoice}

// IPv6State is the IPv6 window's state (ipv6_state.go): the selected
// adapter's last read, the draft edits, the preview awaiting confirmation
// and the result of the last apply including its restore record.
type IPv6State struct {
	// The selected adapter the window is bound to. GUID is the adapter's
	// normalized GUID; AdapterName is the name last read for it.
	GUID        string
	AdapterName string
	Loaded      bool
	ReadErr     string
	State       ipv6.State

	// Draft edits: addresses typed to add, existing manual addresses marked
	// for removal (keyed by Address.Key), and the DNS choice with its
	// manual server text.
	NewIP      string
	NewPrefix  string
	DraftAdds  []ipv6.Address
	Remove     map[string]bool
	DNSChoice  string
	DNSServers string
	DraftErr   string

	// Preview awaiting confirmation, with the draft fingerprint it was
	// built from so a later draft edit can never be applied under it.
	Preview            *ipv6.Plan
	PreviewFingerprint string
	Confirm            bool

	// Last apply result.
	LastErr    string
	LastNotice string
	Report     []string
	RecordPath string
	Applied    bool
	Restored   bool

	// Injectable seams; nil means the real system and store. Tests replace
	// the reader and the step runner so no test touches the network stack
	// or starts a process.
	read    func(guid string) (ipv6.State, error)
	runStep func(ctx context.Context, target ipv6.Target, step ipv6.Step) error
	saveRec func(rec store.IPv6RestoreRecord) (string, error)
	loadRec func(path string) (store.IPv6RestoreRecord, error)
	now     func() time.Time
}

// openIPv6 shows the IPv6 page for the main window's selected adapter.
func (a *App) openIPv6() {
	a.ipv6BindSelection()
	a.loadIPv6()
	if a.IPv6.ReadErr != "" {
		a.setStatus("✗ " + a.IPv6.ReadErr)
	}
	a.openWindow("ipv6", "IPv6 地址与 DNS - NetShift", 900, 720, 760, 540, a.IPv6View)
}

// ipv6BindSelection binds the page to the main window's selected adapter,
// by GUID. Selecting another adapter clears the draft, preview and last
// result: nothing typed for one adapter is ever applied to another.
func (a *App) ipv6BindSelection() bool {
	ad := a.currentAdapter()
	guid := ipv6.NormalizeGUID(ad.GUID)
	if guid == "" {
		a.IPv6.GUID = ""
		a.IPv6.AdapterName = ""
		a.ipv6ResetDraft()
		a.ipv6ResetResult()
		return false
	}
	if a.IPv6.GUID != guid {
		a.IPv6.GUID = guid
		a.IPv6.State = ipv6.State{}
		a.IPv6.Loaded = false
		a.IPv6.ReadErr = ""
		a.ipv6ResetDraft()
		a.ipv6ResetResult()
	}
	a.IPv6.AdapterName = strings.TrimSpace(ad.Name)
	return true
}

func (a *App) ipv6ResetDraft() {
	a.IPv6.NewIP = ""
	a.IPv6.NewPrefix = "64"
	a.IPv6.DraftAdds = nil
	a.IPv6.Remove = map[string]bool{}
	a.IPv6.DNSChoice = ipv6DNSKeepChoice
	a.IPv6.DNSServers = ""
	a.IPv6.DraftErr = ""
	a.IPv6.Preview = nil
	a.IPv6.PreviewFingerprint = ""
	a.IPv6.Confirm = false
}

func (a *App) ipv6ResetResult() {
	a.IPv6.LastErr = ""
	a.IPv6.LastNotice = ""
	a.IPv6.Report = nil
	a.IPv6.RecordPath = ""
	a.IPv6.Applied = false
	a.IPv6.Restored = false
}

func (a *App) ipv6Read(guid string) (ipv6.State, error) {
	if a.IPv6.read != nil {
		return a.IPv6.read(guid)
	}
	return netcfg.ReadIPv6State(guid)
}

func (a *App) ipv6RunStep(ctx context.Context, target ipv6.Target, step ipv6.Step) error {
	if a.IPv6.runStep != nil {
		return a.IPv6.runStep(ctx, target, step)
	}
	return netcfg.ApplyIPv6Step(ctx, target, step)
}

func (a *App) ipv6SaveRecord(rec store.IPv6RestoreRecord) (string, error) {
	if a.IPv6.saveRec != nil {
		return a.IPv6.saveRec(rec)
	}
	if a.store == nil {
		return "", fmt.Errorf("存储未初始化，无法保存 IPv6 恢复记录")
	}
	return a.store.SaveIPv6RestoreRecord(rec)
}

func (a *App) ipv6LoadRecord(path string) (store.IPv6RestoreRecord, error) {
	if a.IPv6.loadRec != nil {
		return a.IPv6.loadRec(path)
	}
	if a.store == nil {
		return store.IPv6RestoreRecord{}, fmt.Errorf("存储未初始化，无法读取 IPv6 恢复记录")
	}
	return a.store.LoadIPv6RestoreRecord(path)
}

func (a *App) ipv6Now() time.Time {
	if a.IPv6.now != nil {
		return a.IPv6.now()
	}
	return time.Now()
}

// loadIPv6 reads the bound interface's IPv6 state. A failed read clears the
// displayed state and reports why: nothing is planned or applied against a
// reading that did not succeed.
func (a *App) loadIPv6() bool {
	if a.isClosed() {
		return false
	}
	if !a.ipv6BindSelection() {
		a.IPv6.Loaded = false
		a.IPv6.State = ipv6.State{}
		a.IPv6.ReadErr = "请先在主界面选择一张网卡"
		return false
	}
	st, err := a.ipv6Read(a.IPv6.GUID)
	if err == nil && ipv6.NormalizeGUID(st.GUID) != a.IPv6.GUID {
		err = errors.New("读取结果与所选网卡 GUID 不一致")
	}
	if err != nil {
		a.IPv6.Loaded = false
		a.IPv6.State = ipv6.State{}
		a.IPv6.ReadErr = "读取 IPv6 信息失败：" + err.Error()
		return false
	}
	a.IPv6.ReadErr = ""
	a.IPv6.State = ipv6.CloneState(st)
	a.IPv6.Loaded = true
	if st.Name != "" {
		a.IPv6.AdapterName = st.Name
	}
	return true
}

// ipv6Refresh is the 重新读取 action: it re-reads the interface and, when
// the reading differs from the preview's frozen state, drops the stale
// preview so it must be made again.
func (a *App) ipv6Refresh() {
	if a.busyNow() {
		return
	}
	prev := ipv6.CloneState(a.IPv6.State)
	hadPreview := a.IPv6.Preview != nil
	if !a.loadIPv6() {
		a.IPv6.Preview = nil
		a.IPv6.PreviewFingerprint = ""
		a.setStatus("✗ " + a.IPv6.ReadErr)
		return
	}
	if hadPreview && !ipv6.SameConfig(prev, a.IPv6.State) {
		a.IPv6.Preview = nil
		a.IPv6.PreviewFingerprint = ""
		a.setStatus("✓ 已重新读取 IPv6 信息；接口状态已变化，请重新预览变更")
		return
	}
	if a.IPv6.ReadErr == "" && !a.IPv6.State.DNS.Known() {
		a.setStatus("✓ 已重新读取 IPv6 信息（IPv6 DNS 来源未知，仍可增删手动地址）")
		return
	}
	a.setStatus("✓ 已重新读取 IPv6 信息")
}

// ipv6AddDraftAddress validates one typed manual address and puts it on the
// draft list. Nothing is written until preview, confirmation and read-back.
func (a *App) ipv6AddDraftAddress() bool {
	st := &a.IPv6
	st.DraftErr = ""
	prefixText := strings.TrimSpace(st.NewPrefix)
	if prefixText == "" {
		prefixText = "64"
	}
	n, err := strconv.Atoi(prefixText)
	if err != nil {
		st.DraftErr = "前缀长度应为 1~128 的数字：" + prefixText
		a.setStatus("✗ " + st.DraftErr)
		return false
	}
	addr, err := ipv6.NewManualAddress(st.NewIP, n)
	if err != nil {
		st.DraftErr = err.Error()
		a.setStatus("✗ " + st.DraftErr)
		return false
	}
	for _, d := range st.DraftAdds {
		if d.IP == addr.IP {
			st.DraftErr = "草稿中已有该地址：" + addr.IP
			a.setStatus("✗ " + st.DraftErr)
			return false
		}
	}
	if st.Loaded {
		for _, cur := range st.State.Addresses {
			if c, cerr := ipv6.CanonicalIP(cur.IP); cerr == nil && c == addr.IP {
				st.DraftErr = fmt.Sprintf("地址 %s 已存在（当前前缀 /%d，来源：%s）", addr.IP, cur.Prefix, cur.Origin.String())
				a.setStatus("✗ " + st.DraftErr)
				return false
			}
		}
	}
	st.DraftAdds = append(st.DraftAdds, addr)
	st.NewIP = ""
	st.Preview = nil
	st.PreviewFingerprint = ""
	a.setStatus("已加入草稿：" + addr.String() + "（尚未写入，预览并确认后才应用）")
	return true
}

// ipv6RemoveDraftAddress drops one typed address from the draft list.
func (a *App) ipv6RemoveDraftAddress(addr ipv6.Address) {
	var kept []ipv6.Address
	for _, d := range a.IPv6.DraftAdds {
		if d == addr {
			continue
		}
		kept = append(kept, d)
	}
	a.IPv6.DraftAdds = kept
	a.IPv6.Preview = nil
	a.IPv6.PreviewFingerprint = ""
}

// ipv6ToggleRemove marks or unmarks one manual address of the current
// reading for removal.
func (a *App) ipv6ToggleRemove(addr ipv6.Address) {
	if !addr.Manual() {
		a.setStatus("✗ 只有手动地址可以标记删除；链路本地和自动地址始终保留")
		return
	}
	if a.IPv6.Remove == nil {
		a.IPv6.Remove = map[string]bool{}
	}
	key := addr.Key()
	if a.IPv6.Remove[key] {
		delete(a.IPv6.Remove, key)
		a.setStatus("已取消删除：" + addr.String())
	} else {
		a.IPv6.Remove[key] = true
		a.setStatus("已标记删除：" + addr.String() + "（尚未写入，预览并确认后才应用）")
	}
	a.IPv6.Preview = nil
	a.IPv6.PreviewFingerprint = ""
}

// ipv6DraftFingerprint names the draft content the preview was built from.
func (a *App) ipv6DraftFingerprint() string {
	parts := make([]string, 0, len(a.IPv6.DraftAdds)+len(a.IPv6.Remove)+2)
	for _, d := range a.IPv6.DraftAdds {
		parts = append(parts, "add:"+d.String())
	}
	rm := make([]string, 0, len(a.IPv6.Remove))
	for key, on := range a.IPv6.Remove {
		if on {
			rm = append(rm, key)
		}
	}
	sort.Strings(rm)
	for _, key := range rm {
		parts = append(parts, "remove:"+key)
	}
	parts = append(parts, "dns:"+a.IPv6.DNSChoice, "servers:"+strings.TrimSpace(a.IPv6.DNSServers))
	return strings.Join(parts, "|")
}

// ipv6Request builds the pure request from the draft against the current
// reading. A removal mark that no longer matches a manual address is an
// error, never silently dropped.
func (a *App) ipv6Request() (ipv6.Request, error) {
	req := ipv6.Request{Add: append([]ipv6.Address(nil), a.IPv6.DraftAdds...)}
	matched := 0
	for _, cur := range a.IPv6.State.Addresses {
		if !a.IPv6.Remove[cur.Key()] {
			continue
		}
		matched++
		req.Remove = append(req.Remove, cur)
	}
	selected := 0
	for _, on := range a.IPv6.Remove {
		if on {
			selected++
		}
	}
	if selected != matched {
		return ipv6.Request{}, fmt.Errorf("所选删除地址已不在当前读取结果中（可能已被外部修改），请重新读取并预览")
	}
	switch a.IPv6.DNSChoice {
	case "", ipv6DNSKeepChoice:
		req.DNS = ipv6.DNSRequest{Mode: ipv6.DNSKeep}
	case ipv6DNSAutoChoice:
		req.DNS = ipv6.DNSRequest{Mode: ipv6.DNSAuto}
	case ipv6DNSManualChoice:
		req.DNS = ipv6.DNSRequest{Mode: ipv6.DNSManual, Servers: ipv6.SplitDNSServers(a.IPv6.DNSServers)}
	default:
		return ipv6.Request{}, fmt.Errorf("未知的 IPv6 DNS 选项：%s", a.IPv6.DNSChoice)
	}
	return req, nil
}

// ipv6Preview reads the interface fresh, validates the draft against that
// reading and freezes the plan awaiting confirmation. It never writes.
func (a *App) ipv6Preview() bool {
	if a.isClosed() {
		return false
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能执行：读取网卡当前配置…")
		return false
	}
	if a.busyNow() {
		return false
	}
	a.IPv6.Confirm = false
	if !a.loadIPv6() {
		a.IPv6.Preview = nil
		a.IPv6.PreviewFingerprint = ""
		a.setStatus("✗ " + a.IPv6.ReadErr)
		return false
	}
	req, err := a.ipv6Request()
	if err != nil {
		a.IPv6.DraftErr = err.Error()
		a.IPv6.Preview = nil
		a.IPv6.PreviewFingerprint = ""
		a.setStatus("✗ " + err.Error())
		return false
	}
	plan, err := ipv6.BuildPlan(a.IPv6.State, req)
	if err != nil {
		a.IPv6.DraftErr = err.Error()
		a.IPv6.Preview = nil
		a.IPv6.PreviewFingerprint = ""
		a.setStatus("✗ " + err.Error() + "（未写入任何配置）")
		return false
	}
	a.IPv6.DraftErr = ""
	if plan.Empty {
		a.IPv6.Preview = nil
		a.IPv6.PreviewFingerprint = ""
		a.setStatus("✓ " + plan.Summary())
		return true
	}
	frozen := plan.Clone()
	a.IPv6.Preview = &frozen
	a.IPv6.PreviewFingerprint = a.ipv6DraftFingerprint()
	a.IPv6.LastErr = ""
	a.IPv6.LastNotice = ""
	a.IPv6.Report = nil
	a.setStatus(fmt.Sprintf("已预览 %d 项 IPv6 变更，确认后才会写入", len(frozen.Steps)))
	return true
}

// ipv6RequestConfirm opens the confirmation dialog for the preview. Without
// a preview nothing is confirmed and nothing will be written.
func (a *App) ipv6RequestConfirm() {
	if a.busyNow() {
		return
	}
	if a.IPv6.Preview == nil {
		a.setStatus("✗ 请先预览变更；未预览和确认前不会写入任何配置")
		return
	}
	a.IPv6.Confirm = true
	a.setStatus("请确认 IPv6 变更预览；确认后才会保存恢复记录并写入")
}

// ipv6ApplyOutcome is what the apply core reports back to the UI thread.
type ipv6ApplyOutcome struct {
	Status     string // verified, refused, failed, restored, restore-failed
	Err        string
	Report     []string
	RecordPath string
	After      ipv6.State
	HaveAfter  bool
}

func cloneIPv6Steps(steps []ipv6.Step) []ipv6.Step {
	out := make([]ipv6.Step, len(steps))
	for i, s := range steps {
		out[i] = ipv6.Step{Kind: s.Kind, Address: s.Address, Servers: append([]string(nil), s.Servers...)}
	}
	return out
}

// ipv6RunWork runs work off the UI thread (inline without a window, so
// headless tests stay deterministic); done runs on the UI thread afterwards.
func (a *App) ipv6RunWork(label string, work func() (string, error), done func()) bool {
	if a.isClosed() {
		return false
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能执行：" + strings.TrimPrefix(label, "正在"))
		return false
	}
	if a.main == nil {
		msg, err := work()
		if err != nil {
			a.setStatus("✗ " + err.Error())
		} else if msg != "" {
			a.setStatus("✓ " + msg)
		}
		if done != nil {
			done()
		}
		return true
	}
	return a.async(label, func() (string, error) {
		msg, err := work()
		if done != nil {
			a.post(done)
		}
		return msg, err
	})
}

// applyIPv6Preview executes the confirmed preview under the shared write
// scheduler's adapter key (the same key the IPv4 apply, environment and
// snapshot restore hold, so two writers never touch one adapter at once).
func (a *App) applyIPv6Preview() {
	st := &a.IPv6
	st.Confirm = false
	if !a.permitWrite(true) {
		return
	}
	plan := st.Preview
	if plan == nil {
		a.setStatus("✗ 没有待确认的 IPv6 变更，未写入任何配置")
		return
	}
	if a.isClosed() {
		st.Preview = nil
		return
	}
	if a.isLoading() {
		a.setStatus("⚠ 数据尚未加载完成，暂不能执行：读取网卡当前配置…")
		return
	}
	if a.ipv6DraftFingerprint() != st.PreviewFingerprint {
		st.Preview = nil
		st.PreviewFingerprint = ""
		st.LastErr = "草稿在预览之后已修改，未写入任何配置，请重新预览"
		a.setStatus("✗ " + st.LastErr)
		return
	}
	selected, ok := a.currentAdapterOK()
	if !ok || ipv6.NormalizeGUID(selected.GUID) != ipv6.NormalizeGUID(plan.Target.GUID) || selected.Name != plan.Target.Name {
		st.Preview = nil
		st.LastErr = "所选网卡已变化，请重新读取并预览"
		a.setStatus("✗ " + st.LastErr)
		return
	}
	task, err := a.Apply.tasks.Begin(tasks.Key(configsvc.IdentityOf(selected).Key()), applyTaskTimeout)
	if err != nil {
		st.LastErr = "网卡正在执行其他任务（" + err.Error() + "），未写入任何 IPv6 配置"
		a.setStatus("✗ " + st.LastErr)
		return
	}
	confirmed := plan.Clone()
	st.Preview = nil
	st.PreviewFingerprint = ""
	var out ipv6ApplyOutcome
	work := func() (string, error) {
		defer a.Apply.tasks.End(task)
		out = a.ipv6ApplyCore(task.Context(), confirmed)
		return "", nil
	}
	done := func() {
		if a.isClosed() {
			return
		}
		if a.IPv6.GUID != ipv6.NormalizeGUID(confirmed.Target.GUID) || ipv6.NormalizeGUID(a.currentAdapter().GUID) != a.IPv6.GUID {
			a.setStatus("IPv6 操作对应的网卡已切换，未更新当前草稿：" + confirmed.Target.Name + " " + out.Err)
			return
		}
		a.ipv6ApplyResult(out)
	}
	if !a.ipv6RunWork("正在应用 IPv6 变更…", work, done) {
		a.Apply.tasks.End(task)
	}
}

// ipv6ApplyCore is the whole confirmed change, off the UI thread:
//
//  1. re-read the interface and refuse a renamed, re-indexed, other-GUID or
//     otherwise externally changed interface before anything is written;
//  2. save the restore record (before state + steps) and read it back
//     checksum-verified; any failure stops before the first write;
//  3. run the steps in order, stopping at the first failure;
//  4. read back and verify; a failure or a mismatch rolls back from the
//     verified restore record (only steps that may have written) and
//     verifies the rollback by reading the interface again.
func (a *App) ipv6ApplyCore(ctx context.Context, plan ipv6.Plan) ipv6ApplyOutcome {
	var out ipv6ApplyOutcome
	if ctx.Err() != nil || a.isClosed() {
		return ipv6ApplyOutcome{Status: "refused", Err: "任务已取消或超时，未写入任何配置"}
	}
	live, err := a.ipv6Read(plan.Target.GUID)
	if err != nil {
		out.Status = "refused"
		out.Err = "确认前重新读取所选接口失败，未写入任何配置：" + err.Error()
		return out
	}
	if why := ipv6.CheckIdentity(plan.Target, live); why != "" {
		out.Status = "refused"
		out.Err = why + "；未写入任何配置，请重新读取并预览"
		return out
	}
	if !ipv6.SameConfig(plan.Before, live) {
		out.Status = "refused"
		out.Err = "确认时检测到外部修改（接口 IPv6 地址、DNS 或连接状态与预览时不同），未写入任何配置，请重新读取并预览"
		return out
	}
	if ctx.Err() != nil || a.isClosed() {
		return ipv6ApplyOutcome{Status: "refused", Err: "任务已取消或超时，未写入任何配置"}
	}
	rec := store.IPv6RestoreRecord{
		CreatedAt: a.ipv6Now(),
		Target:    plan.Target,
		Before:    ipv6.CloneState(plan.Before),
		Steps:     cloneIPv6Steps(plan.Steps),
	}
	path, err := a.ipv6SaveRecord(rec)
	if err != nil {
		out.Status = "refused"
		out.Err = "修改前保存 IPv6 恢复记录失败，未写入任何配置：" + err.Error()
		return out
	}
	out.RecordPath = path
	loaded, err := a.ipv6LoadRecord(path)
	if err != nil {
		out.Status = "refused"
		out.Err = "IPv6 恢复记录回读校验失败，未写入任何配置：" + err.Error()
		return out
	}
	if !ipv6.SameSteps(loaded.Steps, plan.Steps) || !ipv6.SameConfig(loaded.Before, plan.Before) ||
		ipv6.NormalizeGUID(loaded.Target.GUID) != ipv6.NormalizeGUID(plan.Target.GUID) ||
		loaded.Target.Name != plan.Target.Name || loaded.Target.Index != plan.Target.Index {
		out.Status = "refused"
		out.Err = "IPv6 恢复记录回读内容与预览不一致，未写入任何配置"
		return out
	}

	// Run the steps in order; stop at the first failure.
	failedIdx := -1
	var stepErr error
	for i, step := range plan.Steps {
		if ctx.Err() != nil || a.isClosed() {
			failedIdx = i
			stepErr = fmt.Errorf("任务已取消或超时：%w", ipv6.ErrNotApplied)
			break
		}
		if err := a.ipv6RunStep(ctx, plan.Target, step); err != nil {
			failedIdx = i
			stepErr = err
			break
		}
	}
	if failedIdx < 0 && (ctx.Err() != nil || a.isClosed()) {
		failedIdx = len(plan.Steps) - 1
		stepErr = errors.New("操作完成前任务已取消或超时")
	}
	if failedIdx >= 0 {
		maybeApplied := failedIdx
		if !errors.Is(stepErr, ipv6.ErrNotApplied) {
			maybeApplied = failedIdx + 1
		}
		out.Err = fmt.Sprintf("第 %d 步（%s）失败：%v", failedIdx+1, plan.Steps[failedIdx].String(), stepErr)
		if errors.Is(stepErr, ipv6.ErrAccessDenied) {
			out.Err = "权限不足，系统拒绝写入（不请求提权、不绕过权限）：" + out.Err
		}
		if maybeApplied == 0 {
			out.Status = "failed"
			out.Err += "；失败前未产生写入，无需回滚"
			return out
		}
		ok, msgs, after, haveAfter := a.ipv6Rollback(loaded, maybeApplied)
		out.Report = append([]string{out.Err}, msgs...)
		out.After, out.HaveAfter = after, haveAfter
		if ok {
			out.Status = "restored"
			out.Err += "；已按恢复记录回滚可能写入的步骤并回读验证"
		} else {
			out.Status = "restore-failed"
			out.Err += "；回滚未完全成功，请手动核对（恢复记录已保存）"
		}
		return out
	}

	// Read back and verify; an unreadable or mismatching read-back rolls
	// the whole change back from the verified restore record.
	after, err := a.ipv6Read(plan.Target.GUID)
	if err == nil && (ctx.Err() != nil || a.isClosed()) {
		err = errors.New("写入回读已超时或被取消")
	}
	if err == nil {
		if why := ipv6.CheckIdentity(plan.Target, after); why != "" {
			out.Status = "restore-failed"
			out.Err = "回读身份变化，已停止自动回滚：" + why
			return out
		}
	}
	if err != nil {
		ok, msgs, recAfter, haveRecAfter := a.ipv6Rollback(loaded, len(plan.Steps))
		out.Err = "写入后读取回读结果失败，无法验证：" + err.Error()
		out.Report = msgs
		out.After, out.HaveAfter = recAfter, haveRecAfter
		if ok {
			out.Status = "restored"
			out.Err += "；已按恢复记录回滚并回读验证"
		} else {
			out.Status = "restore-failed"
			out.Err += "；回滚未完全成功，请手动核对（恢复记录已保存）"
		}
		return out
	}
	if diffs := ipv6.Verify(plan, after); len(diffs) > 0 {
		ok, msgs, recAfter, haveRecAfter := a.ipv6Rollback(loaded, len(plan.Steps))
		out.Report = append(append([]string(nil), diffs...), msgs...)
		out.Err = "写入后回读验证不一致：" + strings.Join(diffs, "；")
		if haveRecAfter {
			out.After, out.HaveAfter = recAfter, true
		} else {
			out.After, out.HaveAfter = after, true
		}
		if ok {
			out.Status = "restored"
			out.Err += "；已按恢复记录回滚并回读验证"
		} else {
			out.Status = "restore-failed"
			out.Err += "；回滚未完全成功，请手动核对（恢复记录已保存）"
		}
		return out
	}
	out.Status = "verified"
	out.After, out.HaveAfter = after, true
	return out
}

// ipv6Rollback undoes the first n steps of a verified restore record: it
// builds the reverse steps from the recorded before state and runs them
// (under a fresh timeout, so a cancelled task can still roll back), then
// reads the interface and checks it is back to the recorded state.
func (a *App) ipv6Rollback(rec store.IPv6RestoreRecord, n int) (bool, []string, ipv6.State, bool) {
	if n <= 0 {
		return true, nil, ipv6.CloneState(rec.Before), true
	}
	if n > len(rec.Steps) {
		n = len(rec.Steps)
	}
	rp, err := ipv6.RestorePlan(rec.Before, rec.Steps[:n])
	if err != nil {
		return false, []string{"无法根据恢复记录生成回滚步骤：" + err.Error()}, ipv6.State{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), applyTaskTimeout)
	defer cancel()
	var msgs []string
	for i, step := range rp.Steps {
		if ctx.Err() != nil || a.isClosed() || a.LaunchWriteBlocked() != nil {
			return false, append(msgs, "回滚超时、程序已关闭或实例锁不可用，已停止写入"), ipv6.State{}, false
		}
		current, err := a.ipv6Read(rp.Target.GUID)
		if err != nil || ipv6.CheckIdentity(rp.Target, current) != "" {
			return false, append(msgs, "回滚前无法核对接口身份，已停止写入"), ipv6.State{}, false
		}
		needed, err := ipv6.CheckUndoStep(rec.Before, rec.Steps[n-i-1], current)
		if err != nil {
			msgs = append(msgs, err.Error())
			continue
		}
		if !needed {
			continue
		}
		if err := a.ipv6RunStep(ctx, rp.Target, step); err != nil {
			msgs = append(msgs, fmt.Sprintf("回滚第 %d 步（%s）失败：%v", i+1, step.String(), err))
		}
	}
	after, rerr := a.ipv6Read(rec.Before.Target.GUID)
	if rerr != nil {
		msgs = append(msgs, "回滚后读取接口状态失败："+rerr.Error())
		return false, msgs, ipv6.State{}, false
	}
	if ctx.Err() != nil || ipv6.CheckIdentity(rec.Target, after) != "" || a.isClosed() {
		return false, append(msgs, "回滚结果已过期或网卡身份变化"), ipv6.State{}, false
	}
	if diffs := ipv6.VerifyRestored(rec.Before, after, ipv6.ChangedDNS(rec.Steps[:n])); len(diffs) > 0 {
		msgs = append(msgs, diffs...)
		return false, msgs, after, true
	}
	return true, msgs, after, true
}

// ipv6ApplyResult shows the apply outcome on the UI thread: the state, the
// report lines, the restore record path and the status line. Only a
// verified read-back counts as applied; anything else is reported as it is.
func (a *App) ipv6ApplyResult(out ipv6ApplyOutcome) {
	st := &a.IPv6
	st.Report = append([]string(nil), out.Report...)
	st.LastErr = ""
	st.LastNotice = ""
	if out.RecordPath != "" {
		st.RecordPath = out.RecordPath
	}
	if out.HaveAfter {
		st.State = ipv6.CloneState(out.After)
		st.Loaded = true
		if out.After.Name != "" {
			st.AdapterName = out.After.Name
		}
	}
	switch out.Status {
	case "verified":
		st.Applied, st.Restored = true, false
		st.LastNotice = "已回读验证变更"
		// The draft was applied in full and verified; clear it so the page
		// shows the read-back state rather than a stale draft.
		st.DraftAdds = nil
		st.Remove = map[string]bool{}
		st.DNSChoice = ipv6DNSKeepChoice
		st.DNSServers = ""
		st.DraftErr = ""
		a.setStatus("✓ IPv6 变更已写入并回读验证；恢复记录：" + out.RecordPath)
	case "restored":
		st.Applied, st.Restored = false, true
		st.LastErr = out.Err
		st.LastNotice = "已按恢复记录回滚"
		a.setStatus("⚠ " + out.Err)
	case "restore-failed":
		st.Applied, st.Restored = false, false
		st.LastErr = out.Err
		st.LastNotice = "回滚未完全成功，请手动核对（恢复记录：" + out.RecordPath + "）"
		a.setStatus("✗ " + out.Err)
	default:
		st.Applied, st.Restored = false, false
		st.LastErr = out.Err
		a.setStatus("✗ " + out.Err)
	}
}

// ipv6PlanLines renders the frozen plan for the confirmation dialog.
func ipv6PlanLines(p *ipv6.Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "网卡：%s（IPv6 索引 %d，GUID %s）\n", p.Target.Name, p.Target.Index, p.Target.GUID)
	for i, s := range p.Steps {
		fmt.Fprintf(&b, "%d. %s\n", i+1, s.String())
	}
	return strings.TrimRight(b.String(), "\n")
}

// ipv6JoinOrDash renders a list or an em dash.
func ipv6JoinOrDash(list []string) string {
	if len(list) == 0 {
		return "—"
	}
	return strings.Join(list, "，")
}
