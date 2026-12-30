package firewall

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestFWAcceptSinglePolicyBranches(t *testing.T) {
	for _, tc := range []struct {
		name string
		want []string
	}{
		{"add", []string{"check", "snapshot", "check", "write", "target"}},
		{"rename", []string{"check", "snapshot", "check", "write", "target"}},
		{"stale", []string{"check", "full"}},
		{"changedAfterBackup", []string{"check", "snapshot", "check", "full"}},
		{"readMismatch", []string{"check", "snapshot", "check", "write", "target", "full"}},
		{"missingProof", []string{"full", "snapshot", "full", "write", "full"}},
		{"writeFailure", []string{"check", "snapshot", "check", "write", "full"}},
		{"uncertainWrite", []string{"check", "snapshot", "check", "write", "full"}},
		{"cancel", []string{"check", "snapshot"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := qaSourceRequest(false)
			base := qaEndpointPolicy()
			base.At = time.Now()
			base.singleGuard = "stable"
			base.rulePaths = rulePathPrefixes{persistent: "local", active: "active"}
			if tc.name == "missingProof" {
				base.singleGuard = ""
			}
			if tc.name == "rename" {
				old := CloneRule(*req.Steps[0].After)
				old.ID.Name = "NetShift-test"
				old.Active = true
				old.Version = "old"
				old.Instance = "same"
				old.Writable = true
				base.Rules = []Rule{old}
				base.ActiveRules = []Rule{old}
				next := CloneRule(old)
				next.Name = "新名称"
				req = Request{Kind: Edit, Title: "编辑规则", Steps: []Step{{Kind: Edit, Before: &old, After: &next}}}
			}
			dir := qaPolicyLocalDir(t, "single")
			tags, err := ReadTags(dir, base)
			if err != nil {
				t.Fatal(err)
			}
			req, err = req.Freeze(base, tags)
			if err != nil {
				t.Fatal(err)
			}
			plan := BuildChangePlan(context.Background(), req, base, tags, nil, nil, nil, false, "NetShift-QA")
			if len(plan.Steps) != 1 || len(plan.Blockers) != 0 {
				t.Fatalf("计划异常 %v", plan.Blockers)
			}
			var trace, progress []string
			live := base
			canceled := false
			if tc.name == "stale" {
				live.Version = "changed"
			}
			backend := changeBackend{
				recheck: func(context.Context, Flow) error { return nil },
				read:    func(context.Context) (Policy, error) { trace = append(trace, "full"); return live, nil },
				checkSingle: func(_ context.Context, p Policy, s Step) bool {
					trace = append(trace, "check")
					return live.Version == p.Version
				},
				write: func(_ context.Context, step Step) error {
					trace = append(trace, "write")
					if tc.name == "writeFailure" {
						return errWriteAccessDenied
					}
					r := CloneRule(*step.After)
					r.Persistent, r.Active, r.Writable = true, true, true
					r.Version = "written"
					if r.Instance == "" {
						r.Instance = "created"
					}
					live.Rules = []Rule{r}
					live.ActiveRules = []Rule{r}
					live.Version = "new"
					if tc.name == "uncertainWrite" {
						return errors.New("模拟写入后接口超时")
					}
					return nil
				},
				readSingle: func(context.Context, Policy, Step) (*Rule, error) {
					trace = append(trace, "target")
					got := CloneRule(live.Rules[0])
					if tc.name == "readMismatch" {
						got.RemoteAddr = "192.168.2.200"
					}
					return &got, nil
				},
			}
			ctx := context.WithValue(context.Background(), changeBackendKey{}, backend)
			out := ExecuteChange(ctx, dir, req, plan.Steps, base, tags, true, ChangeExecHooks{
				Access:    func(bool) error { return nil },
				Progress:  func(_, _ int, label string) { progress = append(progress, label) },
				Cancelled: func() bool { return canceled },
				SnapshotSaved: func(id string) {
					trace = append(trace, "snapshot")
					if _, err := LoadSnapshot(dir, id); err != nil {
						t.Fatal(err)
					}
					if tc.name == "changedAfterBackup" {
						live.Version = "changed"
					}
					if tc.name == "cancel" {
						canceled = true
					}
				},
			})
			if !slices.Equal(trace, tc.want) {
				t.Fatalf("调用顺序 %v 期望 %v 原因 %s", trace, tc.want, out.PreWriteErr)
			}
			switch tc.name {
			case "changedAfterBackup", "stale", "cancel":
				if out.Started || out.Results[0].Written || (tc.name == "cancel") != out.Cancelled {
					t.Fatal("过期或取消仍执行写入")
				}
			case "writeFailure":
				if out.Results[0].Verified || out.Results[0].Status != ChangeApplyFail {
					t.Fatal("未写入却误报成功")
				}
			default:
				if !out.Results[0].Verified || out.SnapError != "" {
					t.Fatalf("未确认结果 %+v", out.Results[0])
				}
				if !slices.Equal(slices.Compact(progress), []string{"正在检查规则", "正在保存更改", "正在确认结果"}) {
					t.Errorf("单项阶段文案 %v", progress)
				}
			}
			t.Logf("调用顺序 %v", trace)
		})
	}
}

func TestFWAcceptSingleGuards(t *testing.T) {
	req := qaSourceRequest(false)
	p := qaEndpointPolicy()
	req.PolicyVersion = p.Version
	p.singleGuard = "stable"
	p.rulePaths = rulePathPrefixes{"p", "a"}
	plan := qaSourcePlan(p, req, "")
	if !singleChangeEligible(req, plan.Steps, p) {
		t.Fatal("正常追加未命中")
	}
	for _, change := range []func(*Step){
		func(s *Step) { s.ChangeTags = true },
		func(s *Step) { s.Exclusive = true },
		func(s *Step) { s.After.Interfaces = []string{Any} },
		func(s *Step) { s.After.Protocol = Any },
		func(s *Step) { s.After.Program = Any },
		func(s *Step) { s.After.RemoteAddr = Any },
		func(s *Step) { s.After.ID.Source = OriginGPO },
	} {
		steps := cloneStepList(plan.Steps)
		change(&steps[0])
		if singleChangeEligible(req, steps, p) {
			t.Fatal("未限制快速路径的适用范围")
		}
	}
	if singleChangeEligible(req, append(plan.Steps, plan.Steps[0]), p) {
		t.Fatal("多步骤不能跳过完整核对")
	}
	req.Steps[0].Exclusive = true
	if singleChangeEligible(req, plan.Steps, p) {
		t.Fatal("仅允许指定来源仍需完整核对")
	}
}
