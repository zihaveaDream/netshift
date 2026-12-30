package firewall

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func qaSourceRequest(exclusive bool) Request {
	r := qaPolicyDraft("VMnet8 TCP 20128 IPv4", Inbound, Allow, TCP, "20128", "192.168.2.196", []string{qaPolicyVmGUID})
	r.Program, r.LocalAddr = `C:\QA\runtime\node.exe`, "192.168.2.1"
	f := qaPolicyFlow(Inbound, TCP, "0.0.0.0", "0.0.0.0", 20128, 0, "", "", r.Program, "")
	f.Process.PID, f.Process.Started, f.Process.unpackaged = 85756, time.Unix(1000, 0), true
	group := "traffic-add-" + qaPolicyVmGUID
	if exclusive {
		group = "traffic-if-" + qaPolicyVmGUID
	}
	return Request{Kind: Change, Title: "VMnet8 TCP 20128", Origin: []Flow{f},
		Steps: []Step{{Kind: Create, After: &r, Group: group, Exclusive: exclusive}}}
}

func qaEndpointPolicy() Policy {
	p := qaPolicyPolicy()
	p.Adapters[1].Profiles = nil
	p.Profiles = nil
	for _, name := range []string{Domain, Private, Public} {
		pr := qaPolicyProfile()
		pr.Name, pr.Active, pr.Interfaces = name, name == Public, nil
		if pr.Active {
			pr.Interfaces = []string{qaPolicyWifiGUID}
		}
		p.Profiles = append(p.Profiles, pr)
	}
	p.listenerNetworks = map[string]listenerNetwork{
		normGUID(qaPolicyVmGUID): {names: []string{Domain, Private, Public}, compare: true},
	}
	return p
}

func qaSourcePlan(p Policy, req Request, choice string) ChangePlan {
	build := func(choices map[string]string) ChangePlan {
		return BuildChangePlan(context.Background(), req, p, qaPolicyTags(), nil, nil, choices, false, "NetShift-QA")
	}
	plan := build(nil)
	if c := qaPolicyConflict(plan, "exclusive"); c != nil && choice != "" {
		plan = build(map[string]string{c.ID: choice})
	}
	return plan
}

func TestFWAcceptSourceEndpointScope(t *testing.T) {
	p := qaEndpointPolicy()
	frozen := p.FreezeForChange()
	stored, err := Clone(frozen)
	if err != nil || len(stored.listenerNetworks) != 0 || stored.ActiveRules == nil {
		t.Fatalf("普通快照应隔离网络证据并保留有效空活动集：%v", err)
	}
	if (Policy{}).FreezeForChange().ActiveRules != nil {
		t.Fatal("未知活动集被误当作已确认的空集")
	}
	p.listenerNetworks[normGUID(qaPolicyVmGUID)].names[0] = Private
	req := qaSourceRequest(false)
	plan := qaSourcePlan(frozen, req, "")
	if len(plan.Steps) != 1 || len(plan.Blockers) != 0 || len(plan.Warnings) != 1 {
		t.Fatalf("端点网络对照信息丢失：%v %v", plan.Blockers, plan.Warnings)
	}
	step := plan.Steps[0]
	if why := verifyBeforeOnPolicy(frozen, step); why != "" {
		t.Fatal(why)
	}
	p = qaPolicySimPolicy(frozen, plan.Steps)
	if ok, active, na, _, _, _, _ := evalTargetState(p, step, -1); !ok || !active || na {
		t.Fatal("三类设置均接受且活动规则一致，不能因为网卡未分配类别回退")
	}
	p.ActiveRules = []Rule{}
	if _, active, _, _, _, _, _ := evalTargetState(p, step, -1); active {
		t.Fatal("仅有持久规则应等待核对活动实例")
	}
	for name, damage := range map[string]func(*Policy){
		"证据缺失":  func(p *Policy) { p.listenerNetworks = nil },
		"接口排除":  func(p *Policy) { p.Adapters[1].Problem = listenerExcludedInterface },
		"禁止合并":  func(p *Policy) { p.Profiles[0].MergeLocal = false },
		"关闭防护":  func(p *Policy) { p.Profiles[1].Enabled = false },
		"禁止例外":  func(p *Policy) { p.Profiles[2].BlockAll = true },
		"网络不完整": func(p *Policy) { p.Profiles[1].Missing = []string{"Enabled"} },
	} {
		t.Run(name, func(t *testing.T) {
			p := qaEndpointPolicy()
			damage(&p)
			if len(qaSourcePlan(p, req, "").Blockers) == 0 || verifyBeforeOnPolicy(p, step) == "" {
				t.Fatal("缺少适用证据时预览和写前都应拦截")
			}
			if ok, _ := ChangeExpectedActive(p, *step.After); ok {
				t.Fatal("写后核对未采用相同证据")
			}
		})
	}
}

func TestFWAcceptSourcePackageAndListener(t *testing.T) {
	var rules []Rule
	for i := range 42 {
		r := qaPolicyRule("@{package?ms-resource://name}", fmt.Sprintf("pkg-%d", i), Inbound, Allow, TCP, Any, Any, []string{Any})
		r.Extra["Package"] = "S-1-15-2-12345"
		r.Extra["UnsupportedConditions"] = "需保留的原生附加条件：Package"
		rules = append(rules, r)
	}
	p := qaPolicyPolicy(rules...)
	req, err := qaSourceRequest(true).Freeze(p, qaPolicyTags())
	if err != nil {
		t.Fatal(err)
	}
	for _, peer := range []string{"", "0.0.0.0", "::", "::ffff:0.0.0.0"} {
		req.Origin[0].RemoteAddr = peer
		plan := qaSourcePlan(p, req, "")
		c := qaPolicyConflict(plan, "exclusive")
		if c == nil || len(c.Rules) != 0 || len(plan.Conflicts) != 1 || len(plan.Warnings) != 0 {
			t.Fatalf("监听占位 %q 或包规则被误判：%d 个冲突", peer, len(plan.Conflicts))
		}
		if _, enabled := qaPolicyOptEnabled(*c, "keep"); enabled {
			t.Fatal("独占模式不应提供仅追加选项")
		}
	}
	req.Origin[0].Process.unpackaged = false
	c := qaPolicyConflict(qaSourcePlan(p, req, ""), "exclusive")
	if c == nil || len(c.Rules) != 42 || strings.Contains(c.Detail, "ms-resource") {
		t.Fatal("身份未知时应保留候选供详情查看，正文不列原生名称")
	}
	req.Origin[0].RemoteAddr, req.Origin[0].RemotePort = "192.168.2.200", 51000
	if qaPolicyConflict(qaSourcePlan(p, req, ""), "guest_address") == nil {
		t.Fatal("实际来访 IP 不一致时仍应提醒")
	}
}

func TestFWAcceptSourceOtherClients(t *testing.T) {
	old := qaPolicyRule("原有设备", "old", Inbound, Allow, TCP, "20128", "192.168.2.195", []string{qaPolicyVmGUID})
	old.Program, old.LocalAddr = `C:\QA\runtime\node.exe`, "192.168.2.1"
	p := qaPolicyPolicy(old)
	for _, mode := range []string{"add", "block_complement", "narrow_wide"} {
		t.Run(mode, func(t *testing.T) {
			plan := qaSourcePlan(p, qaSourceRequest(mode != "add"), mode)
			if len(plan.Blockers) != 0 || len(plan.Steps) == 0 {
				t.Fatalf("计划受阻：%v", plan.Blockers)
			}
			switch mode {
			case "add":
				if len(plan.Steps) != 1 || plan.Steps[0].After.Action != Allow || plan.Steps[0].Kind != Create {
					t.Fatal("追加只允许新建一条规则")
				}
			case "block_complement":
				if len(plan.Steps) != 2 || plan.Steps[0].After.Action != Block || plan.Steps[0].After.LocalAddr != old.LocalAddr ||
					plan.Steps[0].After.Name == plan.Steps[1].After.Name {
					t.Fatal("单栈阻止规则应保留本机绑定、顺序和独立名称")
				}
			case "narrow_wide":
				if len(plan.Steps) != 2 || plan.Steps[0].Kind != Disable || plan.Steps[0].Before.Key() != old.Key() {
					t.Fatal("独立放行其他 IP 的旧规则未纳入预览")
				}
			}
			sim := qaPolicySimPolicy(p, plan.Steps)
			for _, ip := range []string{"192.168.2.195", "192.168.2.196", "192.168.2.197"} {
				f := qaPolicyFlow(Inbound, TCP, old.LocalAddr, ip, 20128, 54000, qaPolicyVmGUID, Private, old.Program, "")
				got := Analyze(sim, f).Summary
				allow := ip == "192.168.2.196" || mode == "add" && ip == old.RemoteAddr
				if allow && got != VerdictAllow || !allow && got != VerdictBlock && got != VerdictDefBlock {
					t.Errorf("%s：%s", ip, got)
				}
			}
		})
	}
	old.Writable = false
	if len(qaSourcePlan(qaPolicyPolicy(old), qaSourceRequest(true), "narrow_wide").Blockers) == 0 {
		t.Fatal("只读例外不能通过旧选项收窄")
	}
	old.Action, old.RemoteAddr = Block, "192.168.2.196"
	if len(qaSourcePlan(qaPolicyPolicy(old), qaSourceRequest(false), "").Blockers) == 0 {
		t.Fatal("追加放行不得静默移除已有阻止")
	}
}

// 真实计划、快照和事务逻辑；系统边界只操作内存，不连接本机策略提供器。
func TestFWAcceptSourceTransaction(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		reads, creates, deletes int
	}{
		{"add", 3, 1, 0},
		{"exact", 4, 2, 0},
		{"fallback", 5, 2, 0},
		{"rollback", 5, 1, 1},
		{"snapshotChanged", 2, 0, 0},
		{"externalAfterExact", 5, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := qaPolicyLocalDir(t, "sources")
			p := qaEndpointPolicy()
			tags, err := ReadTags(dir, p)
			if err != nil {
				t.Fatal(err)
			}
			req, err := qaSourceRequest(tc.name != "add").Freeze(p, tags)
			if err != nil {
				t.Fatal(err)
			}
			plan := BuildChangePlan(context.Background(), req, p, tags, nil, nil, nil, false, "NetShift-tx")
			if c := qaPolicyConflict(plan, "exclusive"); c != nil {
				plan = BuildChangePlan(context.Background(), req, p, tags, nil, nil, map[string]string{c.ID: "block_complement"}, false, "NetShift-tx")
			}
			if len(plan.Blockers) != 0 || len(plan.Steps) == 0 {
				t.Fatal(plan.Blockers)
			}
			var reads, exact, creates, deletes int
			var events, trace []string
			live := p
			backend := changeBackend{
				recheck: func(context.Context, Flow) error { return nil },
				read: func(context.Context) (Policy, error) {
					trace = append(trace, "full")
					reads++
					if tc.name == "externalAfterExact" && reads == 3 {
						live.Version += "-external"
					}
					return live, nil
				},
				created: func(ctx context.Context, before Policy, target Rule) (Policy, error) {
					if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) < 5*time.Second || time.Until(deadline) > execExactBudget {
						t.Fatal("精确读取应覆盖已测耗时，且不能占用完整回读预算")
					}
					trace = append(trace, "exact")
					exact++
					if tc.name == "fallback" {
						return Policy{}, errors.New("模拟按键查询不受支持")
					}
					return live, nil
				},
				write: func(_ context.Context, s Step) error {
					trace = append(trace, s.Kind)
					switch s.Kind {
					case Create:
						creates++
						r := CloneRule(*s.After)
						r.Instance, r.Version, r.Persistent, r.Active, r.Writable = "inst-"+r.ID.Name, "v-"+r.ID.Name, true, true, true
						live.Rules = append(slices.Clone(live.Rules), r)
						live.ActiveRules = append(slices.Clone(live.ActiveRules), r)
						if tc.name == "rollback" {
							live.listenerNetworks = nil
						}
					case Delete:
						deletes++
						remove := func(r Rule) bool { return r.Key() == s.Before.Key() }
						live.Rules = slices.DeleteFunc(slices.Clone(live.Rules), remove)
						live.ActiveRules = slices.DeleteFunc(slices.Clone(live.ActiveRules), remove)
					default:
						t.Fatalf("意外写操作：%s", s.Kind)
					}
					live.Version += "."
					return nil
				},
			}
			ctx := context.WithValue(context.Background(), changeBackendKey{}, backend)
			out := ExecuteChange(ctx, dir, req, plan.Steps, p, tags, true, ChangeExecHooks{
				Access: func(bool) error { return nil },
				SnapshotSaved: func(string) {
					trace = append(trace, "snapshot")
					if tc.name == "snapshotChanged" {
						live.Version += "-external"
					}
				},
				Result: func(r Result, _ []Result) { events = append(events, r.Status) },
			})
			t.Logf("策略调用顺序：%v", trace)
			if tc.name == "rollback" && !slices.Equal(trace, []string{
				"full", "snapshot", "full", Create, "exact", "full", "full", Delete, "full",
			}) {
				t.Fatalf("回退必须包含快照前后、精确核验失败后的全量读取、撤销前后五次完整读取：%v", trace)
			}
			if reads != tc.reads || creates != tc.creates || deletes != tc.deletes || out.SnapError != "" {
				t.Fatalf("读取=%d 精确=%d 写入=%d 撤销=%d 结果=%+v 错误=%s %s", reads, exact, creates, deletes, out.Results, out.PreWriteErr, out.SnapError)
			}
			if tc.name == "snapshotChanged" {
				if out.Started || out.PreWriteErr == "" {
					t.Fatal("快照保存后外部修改未停止写入")
				}
				return
			}
			if (tc.name == "add" && exact != 0) || (tc.name != "add" && exact != 1) {
				t.Fatalf("精确回读次数=%d", exact)
			}
			saved, err := LoadSnapshot(dir, out.Snapshot.ID)
			if err != nil || !saved.Finished {
				t.Fatalf("结果快照未完成：%v", err)
			}
			if tc.deletes > 0 {
				if len(live.Rules) != 0 || !saved.Results[0].Compensated {
					t.Fatal("未撤销本次新增")
				}
				if tc.name == "rollback" && (!slices.Contains(events, ChangeWrittenNA) || saved.Results[1].Status != ChangeNotRun ||
					!strings.Contains(saved.Results[0].Problem, "无法确认规则是否适用") || !strings.Contains(saved.Results[0].Problem, "已撤销新增规则")) {
					t.Fatalf("回退原因丢失：%+v", saved.Results)
				}
				return
			}
			for _, res := range saved.Results {
				if !res.Verified || res.Status != ChangeVerifOK {
					t.Fatalf("未核实：%+v", res)
				}
			}
		})
	}
}
