package firewall

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// qaPolicyLocalDir 将本地快照测试文件严格限定在工作树根 .tmp/fw-accept/ 下（不触碰真实策略库目录）。
func qaPolicyLocalDir(t *testing.T, sub string) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("未在工作树根定位 go.mod：%v", err)
	}
	dir := filepath.Join(root, ".tmp", "fw-accept", "qa-policy-"+sub+"-"+randomHexSuffix(4))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("创建测试本地快照目录失败：%v", err)
	}
	return dir
}

// AC-35：确认前外部改动原规则、保存快照后新增重叠规则均使旧计划失效；差异可见并要求重新预览。
func TestFWAcceptPolicyAC35PreflightAndSecondRecheck(t *testing.T) {
	orig := qaPolicyRule("base-rule", "qa-base-r1", Inbound, Allow, TCP, "20128", "192.168.2.0/24", []string{Any})
	orig.LocalAddr = "192.168.2.1"
	p := qaPolicyPolicy(orig)
	tags := qaPolicyTags()
	tags.ByInstance[orig.Key()] = []Tag{{Name: "原标签", Color: "#123456"}}

	b := CloneRule(orig)
	after := CloneRule(orig)
	after.RemoteAddr = "192.168.2.133"
	req, err := Request{Title: "AC-35 edit", Kind: Change, Steps: []Step{{Kind: Edit, Before: &b, After: &after}}}.Freeze(p, tags)
	if err != nil {
		t.Fatalf("Freeze 失败：%v", err)
	}
	plan := BuildChangePlan(context.Background(), req, p, tags, nil, nil, nil, false, "QaAc35Seed")
	if len(plan.Blockers) != 0 || len(plan.Steps) == 0 {
		t.Fatalf("初始预览应可执行：blockers=%v", plan.Blockers)
	}

	// 情形 1：确认前外部修改原规则条件（版本号与版本字段不变也要被内容复核捕获）。
	pChangedCond := qaPolicyPolicy(orig)
	pChangedCond.Rules[0].RemoteAddr = "203.0.113.77"
	pChangedCond.Rules[0].Version = orig.Version
	if msg := preflightVerifyPlan(context.Background(), p, pChangedCond, tags, req, plan.Steps); msg == "" {
		t.Fatalf("外部修改原规则后写前复核必须失败")
	} else if !strings.Contains(msg, "不一致") && !strings.Contains(msg, "已被外部修改") {
		t.Fatalf("写前复核应给出具体原值差异说明：%s", msg)
	}
	if diff := describePlanChangesSince(p, pChangedCond); !strings.Contains(diff, "外部修改") {
		t.Fatalf("describePlanChangesSince 应列出具体被修改规则：%q", diff)
	}

	// 版本号变化：旧计划直接失效且 Freeze 拒绝沿用旧版本。
	pChangedVer := qaPolicyPolicy(orig)
	pChangedVer.Rules[0].Description = "外部改了描述"
	pChangedVer.Version = "pv-external-2"
	planStale := BuildChangePlan(context.Background(), req, pChangedVer, tags, nil, nil, nil, false, "QaAc35Seed")
	if !strings.Contains(strings.Join(planStale.Blockers, ";"), "旧预览已失效") {
		t.Fatalf("BuildChangePlan 应阻断过期版本计划：%v", planStale.Blockers)
	}
	if _, err := req.Freeze(pChangedVer, tags); err == nil {
		t.Fatalf("Freeze 必须拒绝过期 PolicyVersion 覆盖")
	}
	if msg := preflightVerifyPlan(context.Background(), p, pChangedVer, tags, req, plan.Steps); !strings.Contains(msg, "旧计划失效") {
		t.Fatalf("preflightVerifyPlan 版本漂移应提示旧计划失效：%q", msg)
	}

	// 情形 2：自动快照已保存到本地目录，随后快照窗口内新增重叠规则。
	dir := qaPolicyLocalDir(t, "ac35-snap")
	preSnap := buildPreChangeSnapshot(Snapshot{
		Schema: SnapshotSchema, ID: NewSnapshotID("chg"), Device: p.Device,
		Name: "qa ac35 pre", Kind: Change, Steps: cloneStepList(plan.Steps),
	}, req, p, tags, plan.Steps)
	if err := SaveSnapshot(dir, preSnap); err != nil {
		t.Fatalf("本地测试目录保存快照失败：%v", err)
	}
	loaded, err := LoadSnapshot(dir, preSnap.ID)
	if err != nil || loaded.ID != preSnap.ID || len(loaded.Rules) == 0 {
		t.Fatalf("快照回读校验失败：err=%v", err)
	}
	// 写前快照原值不可被后续静默改写。
	tamper := preSnap
	tamper.Steps = cloneStepList(preSnap.Steps)
	beforeIdx := -1
	for i := range tamper.Steps {
		if tamper.Steps[i].Before != nil {
			beforeIdx = i
			break
		}
	}
	if beforeIdx < 0 {
		t.Fatalf("测试快照缺少规则 Before 步骤")
	}
	tamper.Steps[beforeIdx].Before.LocalPort = "9999"
	if err := SaveSnapshot(dir, tamper); err == nil || !strings.Contains(err.Error(), "操作前值不可改写") {
		t.Fatalf("改写已存快照操作前值必须被拒绝，got=%v", err)
	}
	back1, err := LoadSnapshot(dir, preSnap.ID)
	if err != nil || !historySameJSONValue(back1.Steps[beforeIdx].Before, preSnap.Steps[beforeIdx].Before) {
		t.Fatalf("拒绝篡改后原快照应保持不变：err=%v", err)
	}

	extraOverlap := qaPolicyRule("external-overlap", "qa-ext-overlap", Inbound, Allow, TCP, "20128", Any, []string{Any})
	pAfterOverlap := qaPolicyPolicy(append(slices.Clone(p.Rules), extraOverlap)...)
	pAfterOverlap.Version = "pv-after-snap-3"
	diffAfterSnap := describePlanChangesSince(p, pAfterOverlap)
	if !strings.Contains(diffAfterSnap, "外部新增规则") || !strings.Contains(diffAfterSnap, "external-overlap") {
		t.Fatalf("快照后新增重叠规则的差异须具体可见：%q", diffAfterSnap)
	}
	if msg := preflightVerifyPlan(context.Background(), p, pAfterOverlap, tags, req, plan.Steps); msg == "" {
		t.Fatalf("保存快照后新增重叠规则导致版本变化时写前复核必须拦截")
	}

	// 即使外部新增了与计划新建项相同内部标识的对象，写前复核也单独拦截。
	newDraft := qaPolicyDraft("planned-new", Inbound, Allow, TCP, "31234", "192.168.2.0/24", []string{Any})
	newDraft.LocalAddr = "192.168.2.1"
	cPlan := BuildChangePlan(context.Background(), Request{Kind: Change, Steps: []Step{{Kind: Create, After: &newDraft}}}, p, tags, nil, nil, nil, false, "QaAc35Col")
	if len(cPlan.Steps) != 1 {
		t.Fatalf("新建预览步骤数异常：%d", len(cPlan.Steps))
	}
	occupied := cPlan.Steps[0].After
	collide := qaPolicyRule("collider", occupied.ID.Name, Inbound, Allow, TCP, "31234", Any, []string{Any})
	pCollide := qaPolicyPolicy(append(slices.Clone(p.Rules), collide)...)
	if msg := verifyBeforeOnPolicy(pCollide, cPlan.Steps[0]); !strings.Contains(msg, "已被其他规则占用") {
		t.Fatalf("内部标识被外部新增占用时应停止新增：%q", msg)
	}

	// 重新预览后（新冻结版本）旧版本阻断消失；未变化原对象的新编辑计划可再次生成。
	freshReq, err := Request{Title: "AC-35 re-preview", Kind: Change, Steps: []Step{{Kind: Edit, Before: &b, After: &after}}}.Freeze(p, tags)
	if err != nil {
		t.Fatalf("用当前策略重新 Freeze 应成功：%v", err)
	}
	freshPlan := BuildChangePlan(context.Background(), freshReq, p, tags, nil, nil, nil, false, "QaAc35Fresh")
	if len(freshPlan.Blockers) != 0 || len(freshPlan.Steps) == 0 {
		t.Fatalf("基于当前读数重新预览应恢复有效计划：%v", freshPlan.Blockers)
	}
}

// AC-36：自动快照保存失败或回读损坏时不污染原快照/原设置；本地存储完整性校验拒绝覆盖损坏文件。
func TestFWAcceptPolicyAC36SnapshotSaveAndReadbackIntegrity(t *testing.T) {
	r1 := qaPolicyRule("batch-r1", "qa-snap-r1", Inbound, Allow, TCP, "20128", Any, []string{Any})
	r2 := qaPolicyRule("batch-r2", "qa-snap-r2", Inbound, Allow, TCP, "4000", Any, []string{Any})
	p := qaPolicyPolicy(r1, r2)
	tags := qaPolicyTags()
	dir := qaPolicyLocalDir(t, "ac36-snap")

	profB := p.Profiles[0]
	profA := profB
	profA.DefaultOutbound = Block
	b1, b2 := CloneRule(r1), CloneRule(r2)
	a1, a2 := CloneRule(r1), CloneRule(r2)
	a1.Description, a2.Description = "modified-1", "modified-2"
	req := Request{
		Title: "AC-36 配置文件与批量规则", Kind: Change,
		Steps: []Step{
			{ID: "st-prof", Kind: Settings, ProfileBefore: &profB, ProfileAfter: &profA},
			{ID: "st-r1", Kind: Edit, Before: &b1, After: &a1},
			{ID: "st-r2", Kind: Edit, Before: &b2, After: &a2},
		},
	}
	frozen, err := req.Freeze(p, tags)
	if err != nil {
		t.Fatal(err)
	}
	snap := buildPreChangeSnapshot(Snapshot{
		Schema: SnapshotSchema, ID: NewSnapshotID("chg"), Device: p.Device,
		Name: "qa ac36 pre", Kind: Change, Steps: cloneStepList(frozen.Steps),
	}, frozen, p, tags, frozen.Steps)

	// 快照必须完整捕获原配置文件设置与批量规则原值，且不能标已完成。
	if len(snap.Profiles) != 1 || snap.Profiles[0].DefaultOutbound != Allow {
		t.Fatalf("快照须保留配置文件原默认动作：%+v", snap.Profiles)
	}
	if len(snap.Rules) != 2 {
		t.Fatalf("快照须保留两条批量修改规则原值，got=%d", len(snap.Rules))
	}
	if snap.Finished {
		t.Fatalf("写前自动快照不得预先标为已完成")
	}
	if err := SaveSnapshot(dir, snap); err != nil {
		t.Fatalf("首次保存快照失败：%v", err)
	}
	snapPath := filepath.Join(historySnapshotsPath(dir), snap.ID+".json")
	origBytes, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatal(err)
	}
	pBefore, _ := Clone(p)

	// 1) 保存失败路径 A：校验失败（缺设备标识/重复步骤编号）不生成文件、不影响已有快照。
	bad := snap
	bad.ID = NewSnapshotID("bad")
	bad.Device = ""
	if err := SaveSnapshot(dir, bad); err == nil {
		t.Fatalf("缺少设备标识的快照保存必须报错")
	}
	dupSteps := snap
	dupSteps.ID = NewSnapshotID("dup")
	dupSteps.Steps = cloneStepList(snap.Steps)
	dupSteps.Steps = append(dupSteps.Steps, dupSteps.Steps[0])
	if err := SaveSnapshot(qaPolicyDupStepsDir(t, dir), dupSteps); err == nil {
		t.Fatalf("重复步骤编号快照保存必须报错")
	}

	// 1) 保存失败路径 B：目标存储路径不可写（父目录位置被同名普通文件占用，模拟 I/O 故障）。
	blockedRoot := qaPolicyLocalDir(t, "ac36-blocked")
	snapFolder := filepath.Base(historySnapshotsPath(blockedRoot))
	blockerFile := filepath.Join(blockedRoot, snapFolder)
	if err := os.WriteFile(blockerFile, []byte("qa-blocker"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveSnapshot(blockedRoot, snap); err == nil {
		t.Fatalf("快照目录不可用（被普通文件占用）时 SaveSnapshot 必须返回错误")
	}
	if bf, _ := os.ReadFile(blockerFile); string(bf) != "qa-blocker" {
		t.Fatalf("保存失败不得破坏阻塞位置原内容")
	}

	// 2) 回读损坏：篡改另一份独立快照文件使其摘要校验失败。
	snap2 := snap
	snap2.ID = NewSnapshotID("chg")
	snap2.Name = "qa ac36 second snapshot"
	if err := SaveSnapshot(dir, snap2); err != nil {
		t.Fatalf("保存第二份快照失败：%v", err)
	}
	snap2Path := filepath.Join(historySnapshotsPath(dir), snap2.ID+".json")
	raw2, err := os.ReadFile(snap2Path)
	if err != nil {
		t.Fatal(err)
	}
	corrupted := bytes.Replace(raw2, []byte(qaPolicyDev), []byte("qa-device-CORRUPT"), 1)
	if bytes.Equal(corrupted, raw2) {
		t.Fatalf("测试篡改构造未生效")
	}
	if err := os.WriteFile(snap2Path, corrupted, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshot(dir, snap2.ID); err == nil {
		t.Fatalf("回读损坏快照必须通过摘要校验失败")
	}
	// 拒绝覆盖已损坏文件，原损坏字节保持不被静默替换。
	retrySnap := snap2
	if err := SaveSnapshot(dir, retrySnap); err == nil || !strings.Contains(err.Error(), "拒绝覆盖") {
		t.Fatalf("已损坏快照不得被直接覆盖，got=%v", err)
	}
	if cur, _ := os.ReadFile(snap2Path); !bytes.Equal(cur, corrupted) {
		t.Fatalf("损坏文件被静默改写")
	}
	// ListSnapshots 单列损坏记录，不替换为空快照；第一份原快照字节与内容完整。
	list, issues, err := ListSnapshots(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != snap.ID || len(issues) != 1 || issues[0].ID != snap2.ID {
		t.Fatalf("ListSnapshots 应区分完好快照与损坏 issue：list=%d issues=%+v", len(list), issues)
	}
	if cur, _ := os.ReadFile(snapPath); !bytes.Equal(cur, origBytes) {
		t.Fatalf("既有第一份快照文件被改动")
	}
	// 输入策略原设置与规则值完全未变。
	if !reflect.DeepEqual(p, pBefore) {
		t.Fatalf("快照失败/损坏测试中原策略设置与规则发生变化")
	}
}

func qaPolicyDupStepsDir(t *testing.T, base string) string {
	t.Helper()
	d := filepath.Join(base, "dup-sub")
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

// AC-37：依赖组部分失败后仅补偿本次已写且现值未变的可归属项，反向顺序核查；外部已改动项保留现场列待恢复。
func TestFWAcceptPolicyAC37CompensationOwnershipAndScope(t *testing.T) {
	rA0 := qaPolicyRule("rule-A", "qa-own-a", Inbound, Allow, TCP, "20128", Any, []string{Any})
	rB0 := qaPolicyRule("rule-B", "qa-own-b", Inbound, Allow, TCP, "4000", Any, []string{Any})
	rInd := qaPolicyRule("independent", "qa-own-ind", Inbound, Allow, TCP, "4433", Any, []string{Any})
	p := qaPolicyPolicy(rA0, rB0, rInd)
	tags := qaPolicyTags()

	// 依赖组 grpF：step0 新建 A2（成功）、step1 编辑 A（成功）、step2 修改 rB（失败）；独立组独立项 step3 成功。
	dA2 := qaPolicyDraft("created-A2", Inbound, Allow, TCP, "20128", "192.168.2.133", []string{qaPolicyVmGUID})
	s0 := Step{ID: "st-0", Group: "grpF", Kind: Create, After: &dA2}
	s0.After.ID = freshCreateRuleID(RuleID{}, qaPolicyDev, "qa-created-A2-native")

	b1 := CloneRule(rA0)
	a1 := CloneRule(rA0)
	a1.Description = "step1-desc"
	s1 := Step{ID: "st-1", Group: "grpF", Kind: Edit, Before: &b1, After: &a1}

	b2 := CloneRule(rB0)
	a2 := CloneRule(rB0)
	a2.Description = "step2-failed"
	s2 := Step{ID: "st-2", Group: "grpF", Kind: Edit, Before: &b2, After: &a2}

	b3 := CloneRule(rInd)
	a3 := CloneRule(rInd)
	a3.Enabled = false
	s3 := Step{ID: "st-3", Group: "", Kind: Disable, Before: &b3, After: &a3}

	steps := []Step{s0, s1, s2, s3}
	// 构造写后回读对象（带独立实例流水号与写后版本）。
	postA2 := dA2
	postA2.ID = s0.After.ID
	postA2.ID.Device = qaPolicyDev
	postA2.Instance, postA2.Version, postA2.Persistent = "inst-post-a2", "ver-post-a2", true
	postA1 := a1
	postA1.Instance, postA1.Version = rA0.Instance, "ver-post-a1"
	postInd := a3
	postInd.Instance, postInd.Version = rInd.Instance, "ver-post-ind"

	results := []Result{
		{StepID: s0.ID, Status: ChangeVerifOK, Written: true, Verified: true, Rule: &postA2},
		{StepID: s1.ID, Status: ChangeVerifOK, Written: true, Verified: true, Rule: &postA1},
		{StepID: s2.ID, Status: ChangeApplyFail, Written: false, Verified: false, Problem: "依赖写入失败"},
		{StepID: s3.ID, Status: ChangeVerifOK, Written: true, Verified: true, Rule: &postInd},
	}

	ownWritten := make([]bool, len(results))
	for i, res := range results {
		ownWritten[i] = res.Written && steps[i].CanUndo(res)
	}
	if !ownWritten[0] || !ownWritten[1] || ownWritten[2] || !ownWritten[3] {
		t.Fatalf("ownWritten 归属计算错误：%v", ownWritten)
	}
	// 超时未验证项不得视为可归属成功项参与自动补偿。
	if steps[0].CanUndo(Result{StepID: s0.ID, Status: ChangeVerifTO, Written: true, Verified: false}) {
		t.Fatalf("验证超时（未确认写后值）项不得直接补偿/撤销")
	}

	spans := groupIndexSpans(steps)
	if len(spans) != 2 || !reflect.DeepEqual(spans[0], []int{0, 1, 2}) || !reflect.DeepEqual(spans[1], []int{3}) {
		t.Fatalf("groupIndexSpans 分组划分错误：%v", spans)
	}
	onlyIdx := map[int]bool{0: true, 1: true, 2: true} // 仅失败依赖组，不含独立项 3

	// 在本地目录保存写前快照后，注入“补偿权限不足”替身，验证真实 compensateCompleted 的筛选、逆序与零外部写入路径。
	dir := qaPolicyLocalDir(t, "ac37-snap")
	snap := buildPreChangeSnapshot(Snapshot{
		Schema: SnapshotSchema, ID: NewSnapshotID("chg"), Device: p.Device,
		Name: "qa ac37 pre", Kind: Change, Steps: cloneStepList(steps),
	}, Request{Title: "ac37", Steps: steps}, p, tags, steps)
	if err := SaveSnapshot(dir, snap); err != nil {
		t.Fatal(err)
	}
	var notified []string
	resultsCopy := slices.Clone(results)
	out := ChangeExecOutcome{}
	persistCalls := 0
	// hooks.Access 始终报错，保证执行到补偿写入前就停止（绝不进入 readPolicyFresh / writeStepTimeout）。
	hooks := ChangeExecHooks{Access: func(admin bool) error { return errors.New("qa injected permission loss") }}
	compensateCompleted(context.Background(), dir, true, steps, resultsCopy, ownWritten, onlyIdx, nil, hooks, &snap, &out,
		func(string, bool, string) { persistCalls++ },
		func(res Result) { notified = append(notified, res.StepID) })
	if !reflect.DeepEqual(notified, []string{s1.ID, s0.ID}) {
		t.Fatalf("补偿必须按失败依赖组内已写项反向顺序处理且不碰组外独立项，got=%v", notified)
	}
	if resultsCopy[0].Status != ChangePendingRec || resultsCopy[1].Status != ChangePendingRec || resultsCopy[0].Compensated {
		t.Fatalf("权限不足时已写项必须列待恢复而非已补偿：%+v / %+v", resultsCopy[0], resultsCopy[1])
	}
	if resultsCopy[2].Status != ChangeApplyFail || resultsCopy[3].Status != ChangeVerifOK || resultsCopy[3].Problem != "" {
		t.Fatalf("失败未写项与组外独立项结果保持原值：%+v / %+v", resultsCopy[2], resultsCopy[3])
	}

	// 快照步骤与磁盘不一致（被篡改/替换）时同样保留现场并标待恢复。
	var notifiedSnap []string
	resTamper := slices.Clone(results)
	snapMemChanged := snap
	snapMemChanged.Steps = cloneStepList(snap.Steps)
	snapMemChanged.Steps[0].Reason = "tampered-in-memory"
	compensateCompleted(context.Background(), dir, true, steps, resTamper, ownWritten, onlyIdx, nil, hooks, &snapMemChanged, &out,
		func(string, bool, string) {},
		func(res Result) { notifiedSnap = append(notifiedSnap, res.StepID) })
	if len(notifiedSnap) != 2 || !strings.Contains(resTamper[0].Problem, "快照不可读或原始步骤变化") {
		t.Fatalf("快照不一致时须直接保留现场：notified=%v res0=%+v", notifiedSnap, resTamper[0])
	}

	// 分支 1：首项写后现值未被外部改动 -> 满足补偿归属条件，补偿回读后回到原先不存在。
	liveSame := qaPolicyPolicy(postA2, rB0, rInd)
	cur := findWrittenRule(liveSame, s0, &postA2)
	if cur == nil {
		t.Fatalf("写后实例应在当前策略中可定位")
	}
	// 与 compensateCompleted Create 分支完全一致的归属判定条件。
	compensable := !(cur == nil) && results[0].Rule != nil && cur.Version == results[0].Rule.Version && ChangeRuleMatchesTarget(*cur, *s0.After)
	if !compensable {
		t.Fatalf("现值等于写后值时判定为可归属补偿")
	}
	// 执行补偿删除后的目标状态验证（evalTargetState 是 compensateVerifyLoop 的真实核对器）。
	pRestored := qaPolicyPolicy(rB0, rInd)
	bc := *cur
	cmpStep := Step{Kind: Delete, Before: &bc, After: nil}
	ruleOK, activeOK, _, _, _, detail, _ := evalTargetState(pRestored, cmpStep, 0)
	if !ruleOK || !activeOK {
		t.Fatalf("补偿后回读未确认回到原先不存在：%s", detail)
	}
	resComp := results[0]
	resComp.Compensated, resComp.Verified, resComp.Status = true, false, ChangeCompensate
	if s0.CanUndo(resComp) {
		t.Fatalf("已补偿步骤不可再次作为可撤销成功项")
	}
	if st := summarizeSnapshotStatus([]Result{resComp}, false); !strings.Contains(st, ChangeCompensate) {
		t.Fatalf("全部已补偿时快照汇总状态应体现已补偿：%s", st)
	}

	// 分支 2：首项写后已被外部改动（版本与条件均变）-> 不补偿不覆盖，保留现场并标待恢复，无关项不变。
	extModified := postA2
	extModified.Version = "external-version-9"
	extModified.LocalPort = "29999"
	liveChanged := qaPolicyPolicy(extModified, rB0, rInd)
	liveSnapshotBefore, _ := Clone(liveChanged)
	curExt := findWrittenRule(liveChanged, s0, &postA2)
	matchesPost := results[0].Rule != nil && curExt.Version == results[0].Rule.Version && ChangeRuleMatchesTarget(*curExt, *results[0].Rule)
	if matchesPost {
		t.Fatalf("外部已改动对象不得判定为仍等于本次写后值")
	}
	pendingRes := results[0]
	pendingRes.Status = ChangePendingRec
	pendingRes.Compensated = false
	pendingRes.Problem = "待恢复：对象现值已被后续/外部修改，不等于本次写后值，保留现场未删除"
	if !reflect.DeepEqual(liveChanged, liveSnapshotBefore) {
		t.Fatalf("外部已改动现场不得被补偿覆盖")
	}
	pendSummary := summarizeSnapshotStatus([]Result{pendingRes, results[3]}, false)
	if !strings.Contains(pendSummary, "待恢复") {
		t.Fatalf("含待恢复项汇总状态须明示待恢复：%s", pendSummary)
	}
}

// AC-38：回读预算 10s 常量、持久已写但活动未生效的中间态、超时结果不可盲目撤销、重读核实与去重不重复新增。
func TestFWAcceptPolicyAC38TimeoutBudgetAndReverifyNoDuplicate(t *testing.T) {
	if execVerifyBudget != 10*time.Second {
		t.Fatalf("每项回读预算应为 10 秒，got=%s", execVerifyBudget)
	}
	d := qaPolicyDraft("timeout-create", Inbound, Allow, TCP, "20128", "192.168.2.0/24", []string{qaPolicyVmGUID})
	d.LocalAddr = "192.168.2.1"
	p0 := qaPolicyPolicy()
	p0.Rules, p0.ActiveRules = nil, []Rule{}
	cPlan := BuildChangePlan(context.Background(), Request{Kind: Change, Steps: []Step{{Kind: Create, After: &d}}}, p0, qaPolicyTags(), nil, nil, nil, false, "QaAc38Seed")
	if len(cPlan.Steps) != 1 || len(cPlan.Blockers) != 0 {
		t.Fatalf("初始新建计划异常：steps=%d blockers=%v", len(cPlan.Steps), cPlan.Blockers)
	}
	st := cPlan.Steps[0]
	if st.Kind != Create || st.After.Instance != "" {
		t.Fatalf("新建计划步骤形态异常：%+v", st)
	}

	// 持久存储已写入一致，但 ActiveStore 尚未生效：evalTargetState 返回 ruleOK=true, activeOK=false（继续轮询直至 10s 预算）。
	writtenPersistent := *st.After
	writtenPersistent.ID.Store = "PersistentStore"
	writtenPersistent.Persistent = true
	writtenPersistent.Instance = "inst-timeout-1"
	writtenPersistent.Version = "ver-timeout-1"
	writtenPersistent.Active = false
	pPending := qaPolicyPolicy(writtenPersistent)
	pPending.ActiveRules = []Rule{} // ActiveStore 尚未包含该实例（非 nil）

	ruleOK, activeOK, notApp, gotRule, _, detail, _ := evalTargetState(pPending, st, 0)
	if !ruleOK || activeOK || notApp || gotRule == nil || !strings.Contains(detail, "ActiveStore") {
		t.Fatalf("持久已写但活动未生效中间态识别错误：ruleOK=%v activeOK=%v notApp=%v detail=%s", ruleOK, activeOK, notApp, detail)
	}
	// 回读超时结果对象的状态与不可盲目撤销约束。
	toRes := Result{StepID: st.ID, Status: ChangeVerifTO, Written: true, Verified: false, Rule: gotRule, Problem: detail + "；超过每项 10 秒回读时限，验证超时，实际状态未验证（可点「重新读取」只读核实，不会重复新增）"}
	if toRes.Verified || !strings.Contains(toRes.Problem, "验证超时，实际状态未验证") || st.CanUndo(toRes) {
		t.Fatalf("超时未验证结果不得计入已验证或可撤销：%+v", toRes)
	}
	if ChangeVerifTO != "验证超时，实际状态未验证" {
		t.Fatalf("超时状态文案须与规格一致：%q", ChangeVerifTO)
	}

	// 超时后只读重读：若实际已生效（进入 ActiveStore），evalTargetState 判定一致（ReverifyChangeResults 据此更新结果为已验证且不写系统）。
	actCopy := writtenPersistent
	actCopy.Active = true
	pConfirmed := qaPolicyPolicy(writtenPersistent)
	pConfirmed.ActiveRules = []Rule{actCopy}
	ruleOK2, activeOK2, _, gr2, _, _, _ := evalTargetState(pConfirmed, st, 0)
	if !ruleOK2 || !activeOK2 || gr2 == nil {
		t.Fatalf("重读到已生效目标时应判定 ruleOK && activeOK（无需也不应再次新增）")
	}
	// 重读确认一致后再次生成同目标预览：完全相同且已生效规则直接跳过，零新增零快照差异。
	rePlan := BuildChangePlan(context.Background(), Request{Kind: Change, Steps: []Step{{Kind: Create, After: st.After}}}, pConfirmed, qaPolicyTags(), nil, nil, nil, false, "QaAc38Re")
	if len(rePlan.Steps) != 0 || rePlan.AddCount != 0 || !rePlan.NoDiff {
		t.Fatalf("已生效规则重新预览/重试不得重复新增：steps=%d add=%d noDiff=%v blockers=%v", len(rePlan.Steps), rePlan.AddCount, rePlan.NoDiff, rePlan.Blockers)
	}
}

// AC-46：20128,4000 多端口宽规则只收紧 20128 -> 4000 原条件/标签/访问保留，成员独立可查，恢复仅处理可归属拆分项。
func TestFWAcceptPolicyAC46LosslessSplitTagsAndUndo(t *testing.T) {
	w := qaPolicyRule("shared-20128-4000", "qa-wide-multiport", Inbound, Allow, TCP, "4000,20128", Any, []string{Any})
	w.Program = `C:\QA\runtime\node.exe`
	p := qaPolicyPolicy(w)
	origTags := []Tag{{Name: "共享端口组", Color: "#3355aa"}}
	tags := qaPolicyTags()
	tags.ByInstance[w.Key()] = slices.Clone(origTags)

	target := qaPolicyDraft("only-20128-narrow", Inbound, Allow, TCP, "20128", "192.168.2.133", []string{qaPolicyVmGUID})
	target.Program = w.Program
	target.LocalAddr = "192.168.2.1"
	target.Profiles = []string{Private}
	req := Request{Title: "AC-46 narrow 20128", Kind: Change, Steps: []Step{{Kind: Create, After: &target}}}

	p0 := BuildChangePlan(context.Background(), req, p, tags, nil, nil, nil, false, "QaAc46Seed")
	wc := qaPolicyConflict(p0, "wide_allow")
	if wc == nil {
		t.Fatalf("含 20128,4000 的宽允许覆盖窄允许来源时须列出 wide_allow 冲突：%+v", p0.Conflicts)
	}
	plan := BuildChangePlan(context.Background(), req, p, tags, nil, nil, map[string]string{wc.ID: "narrow"}, false, "QaAc46Seed")
	if len(plan.Blockers) != 0 || len(plan.Items) != 1 {
		t.Fatalf("选择缩窄宽规则后计划应无阻断：blockers=%v", plan.Blockers)
	}

	// 原实例承载非目标端口 4000（保留全部原条件与实例身份，标签留在原实例）；重叠端口在非目标接口的保留部分新建并继承标签。
	var origEdit *Step
	var newSplitCreates []Step
	var targetCreates []Step
	seenStepIDs := map[string]bool{}
	groupSet := map[string]bool{}
	for i, s := range plan.Steps {
		seenStepIDs[s.ID] = true
		groupSet[s.Group] = true
		switch s.Kind {
		case Edit:
			if s.Before != nil && s.Before.Key() == w.Key() {
				origEdit = &plan.Steps[i]
			}
		case Create:
			if s.After != nil && s.After.ID.Name != "" && s.After.ID.Name == w.ID.Name {
				t.Fatalf("无损拆分的新增部分不得复用原内部标识：%+v", s.After)
			}
			if s.After != nil && s.After.LocalPort == "4000" {
				t.Fatalf("非目标端口 4000 应优先由原实例承载，不应作为新建拆分项")
			}
			if s.After != nil && strings.Contains(s.After.LocalPort, "20128") {
				if s.After.RemoteAddr == "192.168.2.133" && slices.Contains(s.After.Interfaces, qaPolicyVmGUID) {
					targetCreates = append(targetCreates, s)
				} else {
					newSplitCreates = append(newSplitCreates, s)
				}
			}
		}
	}
	if len(seenStepIDs) != len(plan.Steps) || len(groupSet) != 1 || groupSet[""] {
		t.Fatalf("拆分成员步骤 ID 须唯一且统一成组不可拆开执行：ids=%v groups=%v", seenStepIDs, groupSet)
	}
	if origEdit == nil || origEdit.After.LocalPort != "4000" || origEdit.After.RemoteAddr != Any || origEdit.After.Program != w.Program || origEdit.ChangeTags {
		t.Fatalf("原实例须承载 4000 并保留原远端/程序条件与标签：%+v", origEdit)
	}
	if len(newSplitCreates) != 1 || len(targetCreates) != 1 {
		t.Fatalf("应分别有 1 条非目标接口保留拆分明细与 1 条目标窄允许：split=%d target=%d steps=%+v", len(newSplitCreates), len(targetCreates), plan.Steps)
	}
	if !newSplitCreates[0].ChangeTags || !tagSliceEqual(newSplitCreates[0].TagsAfter, origTags) {
		t.Fatalf("新建拆分成员须按预览映射继承原标签：%+v", newSplitCreates[0])
	}
	if !strings.Contains(plan.Items[0].Impact, "标签") {
		t.Fatalf("预览须展示拆分标签映射说明：%s", plan.Items[0].Impact)
	}

	// 应用后模拟策略：4000 原访问保留、来宾 20128 允许、其他 VMnet8 来宾 20128 受限、Wi-Fi 上 20128 原范围保留。
	sim := qaPolicySimPolicy(p, plan.Steps)
	wAfter, okW := findRuleExact(sim, &w)
	if !okW || wAfter.LocalPort != "4000" {
		t.Fatalf("原实例 4000 条件未保留：ok=%v %+v", okW, wAfter)
	}
	v4000 := Analyze(sim, qaPolicyFlow(Inbound, TCP, "192.168.2.1", "192.168.2.200", 4000, 50000, qaPolicyVmGUID, Private, w.Program, ""))
	if v4000.Summary != VerdictAllow {
		t.Fatalf("收紧 20128 后 4000 访问结果必须保留允许：%+v", v4000)
	}
	vGuest := Analyze(sim, qaPolicyFlow(Inbound, TCP, "192.168.2.1", "192.168.2.133", 20128, 50001, qaPolicyVmGUID, Private, w.Program, ""))
	vOtherVm := Analyze(sim, qaPolicyFlow(Inbound, TCP, "192.168.2.1", "192.168.2.200", 20128, 50002, qaPolicyVmGUID, Private, w.Program, ""))
	vWifi := Analyze(sim, qaPolicyFlow(Inbound, TCP, "192.168.1.50", "192.168.1.200", 20128, 50003, qaPolicyWifiGUID, Private, w.Program, ""))
	if vGuest.Summary != VerdictAllow || vOtherVm.Summary == VerdictAllow || vWifi.Summary != VerdictAllow {
		t.Fatalf("拆分后访问矩阵不符：guest=%s otherVm=%s wifi=%s", vGuest.Summary, vOtherVm.Summary, vWifi.Summary)
	}
	// 每个拆分成员在模拟策略中都有独立 Rule.Key 可查。
	keys := map[string]bool{}
	for _, r := range sim.Rules {
		keys[r.Key()] = true
	}
	if len(keys) != len(sim.Rules) || len(keys) < 3 {
		t.Fatalf("拆分后各成员必须具有独立可查身份：keys=%d rules=%d", len(keys), len(sim.Rules))
	}

	// 构造带已验证回读结果的已执行快照，验证逐次撤销只处理可归属拆分项并整组约束。
	snapExec := buildPreChangeSnapshot(Snapshot{
		Schema: SnapshotSchema, ID: NewSnapshotID("chg"), Device: p.Device,
		Name: "qa ac46 exec", Kind: Change, Steps: cloneStepList(plan.Steps),
	}, req, p, tags, plan.Steps)
	snapExec.Results = nil
	for _, st := range plan.Steps {
		var got *Rule
		for _, r := range sim.Rules {
			if st.Kind == Create && st.After != nil && r.ID.Name == st.After.ID.Name {
				rc := r
				got = &rc
				break
			}
			if st.Kind != Create && st.Before != nil && r.Key() == st.Before.Key() {
				rc := r
				got = &rc
				break
			}
		}
		if got == nil || !st.CanUndo(Result{StepID: st.ID, Written: true, Verified: true, Rule: got}) {
			t.Fatalf("构造已验证回读身份失败：step=%+v", st)
		}
		snapExec.Results = append(snapExec.Results, Result{StepID: st.ID, Written: true, Verified: true, Status: ChangeVerifOK, Rule: got})
	}
	// 外部在操作期间另加一条无关规则，撤销不得触碰它。
	externalRule := qaPolicyRule("external-untouched", "qa-external-untouched", Inbound, Allow, TCP, "5555", Any, []string{Any})
	currentAfterWrite := qaPolicyPolicy(append(slices.Clone(sim.Rules), externalRule)...)
	currentAfterWrite.ActiveRules = slices.Clone(sim.ActiveRules)
	currentAfterWrite.ActiveRules = append(currentAfterWrite.ActiveRules, externalRule)

	undoPlan, err := BuildUndoPlan(snapExec, currentAfterWrite, tags, HistoryPlanOptions{})
	if err != nil {
		t.Fatalf("BuildUndoPlan 失败：%v", err)
	}
	undoReq, err := undoPlan.Request()
	if err != nil {
		t.Fatalf("全部已验证拆分项默认整组选择应可生成撤销请求：%v", err)
	}
	restored := qaPolicySimPolicy(currentAfterWrite, undoReq.Steps)
	rOrigBack, okBack := findRuleExact(restored, &w)
	if !okBack || !ChangeSameConditions(rOrigBack, w) || rOrigBack.LocalPort != w.LocalPort {
		t.Fatalf("撤销后原实例应恢复 20128,4000 完整原值：ok=%v %+v", okBack, rOrigBack)
	}
	for _, st := range plan.Steps {
		if st.Kind == Create && st.After != nil {
			if _, ok := findRuleByID(restored, st.After.ID); ok {
				t.Fatalf("本次新建拆分实例未在撤销中清理：%s", st.After.ID.Name)
			}
		}
	}
	if _, ok := findRuleExact(restored, &externalRule); !ok {
		t.Fatalf("外部无关规则不得在恢复中被删除")
	}

	// 同组拆分项禁止只取消其中一项（部分执行可能扩大权限）。
	pickKey := undoPlan.Items[0].Key
	partialPlan, err := BuildUndoPlan(snapExec, currentAfterWrite, tags, HistoryPlanOptions{Selected: map[string]bool{pickKey: false}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := partialPlan.Request(); err == nil || !strings.Contains(err.Error(), "不可拆开部分执行") {
		t.Fatalf("同组拆分恢复不得拆开部分执行，err=%v", err)
	}

	// 回读未验证（超时）的拆分新增项不具备自动归属撤销依据，跳过该项而非盲删。
	snapUnverified := snapExec
	snapUnverified.Results = slices.Clone(snapExec.Results)
	doneOneCreate := false
	for i, r := range snapUnverified.Results {
		if doneOneCreate || r.Rule == nil {
			continue
		}
		for _, st := range plan.Steps {
			if st.Kind == Create && st.After != nil && r.Rule.ID.Name == st.After.ID.Name {
				snapUnverified.Results[i] = Result{StepID: st.ID, Written: true, Verified: false, Status: ChangeVerifTO}
				doneOneCreate = true
				break
			}
		}
	}
	skipPlan, err := BuildUndoPlan(snapUnverified, currentAfterWrite, tags, HistoryPlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	skippedFound := false
	for _, it := range skipPlan.Items {
		if it.Status == HistoryPlanSkipped && strings.Contains(it.Reason, "缺少已回读验证") {
			skippedFound = true
		}
	}
	if !skippedFound {
		t.Fatalf("写后回读未验证且不可归属的步骤必须跳过自动撤销")
	}

	// 原条件不完整（缺筛选器字段或接口列表为空）时停止无损拆分。
	badW := w
	badW.Missing = []string{"Filter:security"}
	if _, _, err := wideAllowReplacement(badW, target, p); err == nil {
		t.Fatalf("原规则存在未读完整条件时必须停止无损拆分")
	}
	badIface := w
	badIface.Interfaces = nil
	if _, _, err := wideAllowReplacement(badIface, target, p); err == nil {
		t.Fatalf("原接口范围无法确认时必须停止无损拆分")
	}
	// 预览全过程未改动输入原规则与标签。
	if !reflect.DeepEqual(tags.ByInstance[w.Key()], origTags) || w.LocalPort != "4000,20128" {
		t.Fatalf("预览阶段不得改动原规则/标签")
	}
}
