package ipv6

import (
	"strings"
	"testing"
)

func sampleBefore() State {
	return State{
		Target: Target{GUID: "0A1B2C3D-0000-0000-0000-000000000001", Index: 12, Name: "以太网"},
		Up:     true,
		Addresses: []Address{
			{IP: "fe80::1234", Prefix: 64, Origin: OriginLinkLayer},
			{IP: "2001:db8::5", Prefix: 64, Origin: OriginManual},
			{IP: "2001:db8::9", Prefix: 64, Origin: OriginManual},
			{IP: "2001:db8::77", Prefix: 64, Origin: OriginRouterAdvertisement},
		},
		Gateways: []string{"fe80::1"},
		DNS:      DNSState{Mode: DNSManual, Servers: []string{"2001:db8::53"}},
	}
}

func TestBuildPlanAddRemoveAndDNS(t *testing.T) {
	before := sampleBefore()
	req := Request{
		Add: []Address{
			{IP: "2001:0DB8::20", Prefix: 64, Origin: OriginManual},
			{IP: "fd00::20", Prefix: 128, Origin: OriginManual},
		},
		Remove: []Address{{IP: "2001:db8::9", Prefix: 64}},
		DNS:    DNSRequest{Mode: DNSManual, Servers: []string{"2001:0DB8::54", "2001:db8::55", "2001:db8::54"}},
	}
	plan, err := BuildPlan(before, req)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if plan.Empty || len(plan.Steps) != 4 {
		t.Fatalf("steps = %v", plan.Steps)
	}
	wantKinds := []StepKind{StepAddAddress, StepAddAddress, StepRemoveAddress, StepSetDNSManual}
	for i, k := range wantKinds {
		if plan.Steps[i].Kind != k {
			t.Fatalf("step %d kind = %s, want %s", i, plan.Steps[i].Kind, k)
		}
	}
	if plan.Steps[0].Address.IP != "2001:db8::20" || plan.Steps[0].Address.Prefix != 64 {
		t.Errorf("first add not canonical: %+v", plan.Steps[0].Address)
	}
	if plan.Steps[1].Address.IP != "fd00::20" || plan.Steps[1].Address.Prefix != 128 {
		t.Errorf("second add = %+v", plan.Steps[1].Address)
	}
	if got := plan.Steps[3].Servers; len(got) != 2 || got[0] != "2001:db8::54" || got[1] != "2001:db8::55" {
		t.Errorf("manual DNS servers = %v", got)
	}
	if plan.Target != before.Target {
		t.Errorf("plan target = %+v", plan.Target)
	}
	if len(plan.Before.Addresses) != len(before.Addresses) {
		t.Errorf("plan must carry the frozen before state")
	}
	// The frozen copy must not alias the caller's slice.
	before.Addresses[0].IP = "fe80::ffff"
	if plan.Before.Addresses[0].IP != "fe80::1234" {
		t.Error("plan before state aliases the caller's slice")
	}
	summary := plan.Summary()
	for _, part := range []string{"添加手动地址 2001:db8::20/64", "删除手动地址 2001:db8::9/64", "IPv6 DNS 设为手动"} {
		if !strings.Contains(summary, part) {
			t.Errorf("summary %q missing %q", summary, part)
		}
	}
	for _, s := range plan.Steps {
		if err := s.Validate(); err != nil {
			t.Errorf("planned step %s invalid: %v", s, err)
		}
	}
}

func TestBuildPlanRefusals(t *testing.T) {
	cases := []struct {
		name string
		req  Request
		want string
	}{
		{"add link-local", Request{Add: []Address{{IP: "fe80::2", Prefix: 64}}}, "仅支持全局单播或唯一本地"},
		{"add loopback", Request{Add: []Address{{IP: "::1", Prefix: 128}}}, "仅支持全局单播或唯一本地"},
		{"add existing manual", Request{Add: []Address{{IP: "2001:db8::5", Prefix: 64}}}, "已是手动地址"},
		{"add existing automatic", Request{Add: []Address{{IP: "2001:db8::77", Prefix: 64}}}, "已由系统配置"},
		{"add link-local existing", Request{Add: []Address{{IP: "fe80::1234", Prefix: 64}}}, "仅支持全局单播"},
		{"add existing other prefix", Request{Add: []Address{{IP: "2001:db8::5", Prefix: 56}}}, "当前前缀 /64"},
		{"add duplicate", Request{Add: []Address{{IP: "2001:db8::20", Prefix: 64}, {IP: "2001:0db8::20", Prefix: 64}}}, "新增地址重复"},
		{"add bad prefix", Request{Add: []Address{{IP: "2001:db8::20", Prefix: 129}}}, "前缀长度"},
		{"remove missing", Request{Remove: []Address{{IP: "2001:db8::99", Prefix: 64}}}, "当前不存在"},
		{"remove prefix mismatch", Request{Remove: []Address{{IP: "2001:db8::9", Prefix: 56}}}, "不一致"},
		{"remove automatic", Request{Remove: []Address{{IP: "2001:db8::77", Prefix: 64}}}, "保留地址"},
		{"remove link-local", Request{Remove: []Address{{IP: "fe80::1234", Prefix: 64}}}, "保留地址"},
		{"remove duplicate", Request{Remove: []Address{{IP: "2001:db8::9", Prefix: 64}, {IP: "2001:0DB8::9", Prefix: 64}}}, "重复"},
		{"dns unknown mode", Request{DNS: DNSRequest{Mode: DNSUnknown}}, "未知的 IPv6 DNS 模式"},
		{"dns manual empty", Request{DNS: DNSRequest{Mode: DNSManual}}, "至少需要一个"},
		{"dns manual bad server", Request{DNS: DNSRequest{Mode: DNSManual, Servers: []string{"8.8.8.8"}}}, "仅支持原生 IPv6"},
		{"dns manual link-local server", Request{DNS: DNSRequest{Mode: DNSManual, Servers: []string{"fe80::53"}}}, "链路本地"},
	}
	for _, c := range cases {
		_, err := BuildPlan(sampleBefore(), c.req)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error = %v, want containing %q", c.name, err, c.want)
		}
	}
}

func TestBuildPlanRefusesUnknownFields(t *testing.T) {
	base := sampleBefore()
	for _, mutate := range []func(*State){
		func(s *State) { s.GUID = "" },
		func(s *State) { s.Name = "" },
		func(s *State) { s.Index = 0 },
	} {
		st := CloneState(base)
		mutate(&st)
		if _, err := BuildPlan(st, Request{Add: []Address{{IP: "2001:db8::20", Prefix: 64}}}); err == nil || !strings.Contains(err.Error(), "身份字段不完整") {
			t.Errorf("unknown identity not refused: %v", err)
		}
	}

	// Unknown origin: the address is kept and cannot be removed.
	unknownOrigin := CloneState(base)
	unknownOrigin.Addresses = append(unknownOrigin.Addresses, Address{IP: "2001:db8::aa", Prefix: 64, Origin: OriginUnknown})
	if _, err := BuildPlan(unknownOrigin, Request{Remove: []Address{{IP: "2001:db8::aa", Prefix: 64}}}); err == nil || !strings.Contains(err.Error(), "来源未知") {
		t.Errorf("unknown origin removal not refused: %v", err)
	}
	// But an add with DNS kept still plans around it; the unknown address
	// stays untouched and is verified as preserved.
	if _, err := BuildPlan(unknownOrigin, Request{Add: []Address{{IP: "2001:db8::20", Prefix: 64}}, DNS: DNSRequest{Mode: DNSKeep}}); err != nil {
		t.Errorf("add with untouched unknown address failed: %v", err)
	}

	// Unknown DNS source: any DNS change is refused, an address-only change
	// with DNS kept is allowed.
	unknownDNS := CloneState(base)
	unknownDNS.DNS = DNSState{Mode: DNSUnknown, Servers: []string{"2001:db8::53"}}
	if _, err := BuildPlan(unknownDNS, Request{DNS: DNSRequest{Mode: DNSAuto}}); err == nil || !strings.Contains(err.Error(), "DNS 来源未知") {
		t.Errorf("DNS change with unknown source not refused: %v", err)
	}
	if _, err := BuildPlan(unknownDNS, Request{DNS: DNSRequest{Mode: DNSManual, Servers: []string{"2001:db8::54"}}}); err == nil || !strings.Contains(err.Error(), "DNS 来源未知") {
		t.Errorf("manual DNS with unknown source not refused: %v", err)
	}
	if plan, err := BuildPlan(unknownDNS, Request{Add: []Address{{IP: "2001:db8::20", Prefix: 64}}, DNS: DNSRequest{Mode: DNSKeep}}); err != nil || plan.Empty {
		t.Errorf("address-only change with unknown DNS: %v %+v", err, plan)
	}

	// Manual DNS with an empty list cannot be saved into a restore record.
	emptyManual := CloneState(base)
	emptyManual.DNS = DNSState{Mode: DNSManual}
	if _, err := BuildPlan(emptyManual, Request{DNS: DNSRequest{Mode: DNSAuto}}); err == nil || !strings.Contains(err.Error(), "手动 DNS 列表为空") {
		t.Errorf("DNS change over empty manual list not refused: %v", err)
	}

	// An unparseable address in the reading is an unknown field: no plan.
	broken := CloneState(base)
	broken.Addresses = append(broken.Addresses, Address{IP: "not-an-ip", Prefix: 64, Origin: OriginManual})
	if _, err := BuildPlan(broken, Request{DNS: DNSRequest{Mode: DNSKeep}}); err == nil || !strings.Contains(err.Error(), "字段未知") {
		t.Errorf("unparseable address not refused: %v", err)
	}
}

func TestBuildPlanNoOpAndModes(t *testing.T) {
	before := sampleBefore()
	// Nothing selected.
	plan, err := BuildPlan(before, Request{DNS: DNSRequest{Mode: DNSKeep}})
	if err != nil || !plan.Empty || len(plan.Steps) != 0 || !strings.Contains(plan.Summary(), "无需写入") {
		t.Fatalf("empty request should plan nothing: %v %+v", err, plan)
	}
	// DNS keep never touches DNS.
	beforeAuto := CloneState(before)
	beforeAuto.DNS = DNSState{Mode: DNSAuto}
	for _, mode := range []DNSRequest{{Mode: DNSKeep}, {Mode: DNSAuto}} {
		plan, err := BuildPlan(beforeAuto, Request{DNS: mode})
		if err != nil || !plan.Empty {
			t.Errorf("DNS %s on auto interface should plan nothing: %v %+v", mode.Mode, err, plan)
		}
	}
	// Auto on a manual interface plans one automatic DNS step.
	plan, err = BuildPlan(before, Request{DNS: DNSRequest{Mode: DNSAuto}})
	if err != nil || plan.Empty || len(plan.Steps) != 1 || plan.Steps[0].Kind != StepSetDNSAuto {
		t.Fatalf("auto DNS plan = %+v, err %v", plan, err)
	}
	// Same manual list in the same order is already satisfied.
	plan, err = BuildPlan(before, Request{DNS: DNSRequest{Mode: DNSManual, Servers: []string{"2001:0db8::53"}}})
	if err != nil || !plan.Empty {
		t.Errorf("same manual DNS should plan nothing: %v %+v", err, plan)
	}
	// Same servers in another order is a real change.
	beforeTwo := CloneState(before)
	beforeTwo.DNS = DNSState{Mode: DNSManual, Servers: []string{"2001:db8::53", "2001:db8::54"}}
	plan, err = BuildPlan(beforeTwo, Request{DNS: DNSRequest{Mode: DNSManual, Servers: []string{"2001:db8::54", "2001:db8::53"}}})
	if err != nil || plan.Empty || len(plan.Steps) != 1 || plan.Steps[0].Kind != StepSetDNSManual {
		t.Errorf("reordered manual DNS should plan one step: %v %+v", err, plan)
	}
	// Auto interface to manual DNS plans one manual step and is restorable.
	plan, err = BuildPlan(beforeAuto, Request{DNS: DNSRequest{Mode: DNSManual, Servers: []string{"2001:db8::54"}}})
	if err != nil || plan.Empty || plan.Steps[0].Kind != StepSetDNSManual {
		t.Errorf("auto to manual DNS plan = %+v, err %v", plan, err)
	}
}

// afterPlan applies the plan to a copy of its before state, simulating the
// system having accepted every step.
func afterPlan(plan Plan) State {
	after := CloneState(plan.Before)
	for _, s := range plan.Steps {
		switch s.Kind {
		case StepAddAddress:
			after.Addresses = append(after.Addresses, Address{IP: s.Address.IP, Prefix: s.Address.Prefix, Origin: OriginManual})
		case StepRemoveAddress:
			var kept []Address
			for _, a := range after.Addresses {
				if a.IP == s.Address.IP {
					continue
				}
				kept = append(kept, a)
			}
			after.Addresses = kept
		case StepSetDNSAuto:
			after.DNS = DNSState{Mode: DNSAuto, Servers: []string{"2001:db8::53"}}
		case StepSetDNSManual:
			after.DNS = DNSState{Mode: DNSManual, Servers: append([]string(nil), s.Servers...)}
		}
	}
	return after
}

func TestVerify(t *testing.T) {
	before := sampleBefore()
	plan, err := BuildPlan(before, Request{
		Add:    []Address{{IP: "2001:db8::20", Prefix: 64}, {IP: "fd00::20", Prefix: 128}},
		Remove: []Address{{IP: "2001:db8::9", Prefix: 64}},
		DNS:    DNSRequest{Mode: DNSAuto},
	})
	if err != nil {
		t.Fatal(err)
	}
	good := afterPlan(plan)
	if diffs := Verify(plan, good); len(diffs) != 0 {
		t.Fatalf("verified read-back reported differences: %v", diffs)
	}

	// Added address missing.
	missing := CloneState(good)
	missing.Addresses = missing.Addresses[:len(missing.Addresses)-1]
	if diffs := Verify(plan, missing); len(diffs) == 0 || !strings.Contains(strings.Join(diffs, "|"), "未出现在回读结果中") {
		t.Errorf("missing added address not reported: %v", diffs)
	}
	// Added address with the wrong prefix.
	wrongPrefix := CloneState(good)
	for i := range wrongPrefix.Addresses {
		if wrongPrefix.Addresses[i].IP == "2001:db8::20" {
			wrongPrefix.Addresses[i].Prefix = 56
		}
	}
	if diffs := Verify(plan, wrongPrefix); !strings.Contains(strings.Join(diffs, "|"), "前缀回读为 /56") {
		t.Errorf("wrong added prefix not reported: %v", diffs)
	}
	// Added address whose origin is not manual.
	notManual := CloneState(good)
	for i := range notManual.Addresses {
		if notManual.Addresses[i].IP == "2001:db8::20" {
			notManual.Addresses[i].Origin = OriginRandom
		}
	}
	if diffs := Verify(plan, notManual); !strings.Contains(strings.Join(diffs, "|"), "预期为手动") {
		t.Errorf("non-manual added address not reported: %v", diffs)
	}
	// Removed address still there.
	stillThere := CloneState(good)
	stillThere.Addresses = append(stillThere.Addresses, Address{IP: "2001:db8::9", Prefix: 64, Origin: OriginManual})
	if diffs := Verify(plan, stillThere); !strings.Contains(strings.Join(diffs, "|"), "仍存在") {
		t.Errorf("removal not reported: %v", diffs)
	}
	// Link-local address dropped.
	noLinkLocal := CloneState(good)
	var kept []Address
	for _, a := range noLinkLocal.Addresses {
		if a.IP != "fe80::1234" {
			kept = append(kept, a)
		}
	}
	noLinkLocal.Addresses = kept
	if diffs := Verify(plan, noLinkLocal); !strings.Contains(strings.Join(diffs, "|"), "原有地址 fe80::1234/64 在回读结果中缺失") {
		t.Errorf("missing protected address not reported: %v", diffs)
	}
	// Router-advertised address turned manual.
	turnedManual := CloneState(good)
	for i := range turnedManual.Addresses {
		if turnedManual.Addresses[i].IP == "2001:db8::77" {
			turnedManual.Addresses[i].Origin = OriginManual
		}
	}
	if diffs := Verify(plan, turnedManual); !strings.Contains(strings.Join(diffs, "|"), "预期保持路由器通告") {
		t.Errorf("changed protected origin not reported: %v", diffs)
	}
	// Untouched manual address prefix changed.
	untouchedChanged := CloneState(good)
	for i := range untouchedChanged.Addresses {
		if untouchedChanged.Addresses[i].IP == "2001:db8::5" {
			untouchedChanged.Addresses[i].Prefix = 56
		}
	}
	if diffs := Verify(plan, untouchedChanged); !strings.Contains(strings.Join(diffs, "|"), "预期保持 /64") {
		t.Errorf("changed untouched prefix not reported: %v", diffs)
	}
	// DNS read back as unknown.
	unknownDNS := CloneState(good)
	unknownDNS.DNS = DNSState{Mode: DNSUnknown}
	if diffs := Verify(plan, unknownDNS); !strings.Contains(strings.Join(diffs, "|"), "预期为自动") {
		t.Errorf("unknown DNS read-back not reported: %v", diffs)
	}
	// Identity renamed after the write.
	renamed := CloneState(good)
	renamed.Name = "以太网 2"
	if diffs := Verify(plan, renamed); len(diffs) != 1 || !strings.Contains(diffs[0], "身份不一致") {
		t.Errorf("identity change not reported: %v", diffs)
	}

	// Manual DNS order matters.
	planManual, err := BuildPlan(before, Request{DNS: DNSRequest{Mode: DNSManual, Servers: []string{"2001:db8::54", "fd00::53"}}})
	if err != nil {
		t.Fatal(err)
	}
	manualGood := afterPlan(planManual)
	if diffs := Verify(planManual, manualGood); len(diffs) != 0 {
		t.Fatalf("manual DNS read-back rejected: %v", diffs)
	}
	swapped := CloneState(manualGood)
	swapped.DNS.Servers = []string{"fd00::53", "2001:db8::54"}
	if diffs := Verify(planManual, swapped); !strings.Contains(strings.Join(diffs, "|"), "顺序") {
		t.Errorf("DNS order mismatch not reported: %v", diffs)
	}
	manualAsAuto := CloneState(manualGood)
	manualAsAuto.DNS = DNSState{Mode: DNSAuto}
	if diffs := Verify(planManual, manualAsAuto); !strings.Contains(strings.Join(diffs, "|"), "预期为手动") {
		t.Errorf("manual DNS as auto not reported: %v", diffs)
	}
}

func TestRestorePlan(t *testing.T) {
	before := sampleBefore()
	steps := []Step{
		{Kind: StepAddAddress, Address: Address{IP: "2001:db8::20", Prefix: 64, Origin: OriginManual}},
		{Kind: StepRemoveAddress, Address: Address{IP: "2001:db8::9", Prefix: 64, Origin: OriginManual}},
		{Kind: StepSetDNSManual, Servers: []string{"2001:db8::54"}},
	}
	rp, err := RestorePlan(before, steps)
	if err != nil {
		t.Fatalf("RestorePlan: %v", err)
	}
	if len(rp.Steps) != 3 {
		t.Fatalf("restore steps = %v", rp.Steps)
	}
	if rp.Steps[0].Kind != StepSetDNSManual || rp.Steps[0].Servers[0] != "2001:db8::53" {
		t.Errorf("DNS restore step = %+v", rp.Steps[0])
	}
	if rp.Steps[1].Kind != StepAddAddress || rp.Steps[1].Address.IP != "2001:db8::9" {
		t.Errorf("re-add step = %+v", rp.Steps[1])
	}
	if rp.Steps[2].Kind != StepRemoveAddress || rp.Steps[2].Address.IP != "2001:db8::20" {
		t.Errorf("remove step = %+v", rp.Steps[2])
	}
	for _, s := range rp.Steps {
		if err := s.Validate(); err != nil {
			t.Errorf("restore step %s invalid: %v", s, err)
		}
	}
	// Restoring to a before state with automatic DNS uses the auto step.
	beforeAuto := CloneState(before)
	beforeAuto.DNS = DNSState{Mode: DNSAuto}
	rp, err = RestorePlan(beforeAuto, []Step{{Kind: StepSetDNSManual, Servers: []string{"2001:db8::54"}}})
	if err != nil || len(rp.Steps) != 1 || rp.Steps[0].Kind != StepSetDNSAuto {
		t.Fatalf("auto DNS restore = %+v, err %v", rp, err)
	}
	// A before state with unknown DNS cannot restore a DNS change.
	beforeUnknown := CloneState(before)
	beforeUnknown.DNS = DNSState{Mode: DNSUnknown}
	if _, err := RestorePlan(beforeUnknown, []Step{{Kind: StepSetDNSAuto}}); err == nil || !strings.Contains(err.Error(), "DNS 来源未知") {
		t.Errorf("unknown DNS restore not refused: %v", err)
	}
	// An invalid recorded step is refused.
	if _, err := RestorePlan(before, []Step{{Kind: StepAddAddress, Address: Address{IP: "fe80::9", Prefix: 64}}}); err == nil {
		t.Error("invalid recorded step accepted")
	}
	if _, err := RestorePlan(before, []Step{{Kind: StepKind(99)}}); err == nil {
		t.Error("unknown recorded step accepted")
	}
	if !ChangedDNS(steps) || ChangedDNS(steps[:2]) {
		t.Error("ChangedDNS disagrees with the step list")
	}
}

func TestVerifyRestored(t *testing.T) {
	before := sampleBefore()
	if diffs := VerifyRestored(before, CloneState(before), false); len(diffs) != 0 {
		t.Fatalf("identical state reported: %v", diffs)
	}
	// Reordered addresses are still the same set.
	reordered := CloneState(before)
	reordered.Addresses = []Address{before.Addresses[3], before.Addresses[2], before.Addresses[1], before.Addresses[0]}
	if diffs := VerifyRestored(before, reordered, false); len(diffs) != 0 {
		t.Errorf("address order must not matter: %v", diffs)
	}
	// A leftover added address is reported.
	leftover := CloneState(before)
	leftover.Addresses = append(leftover.Addresses, Address{IP: "2001:db8::20", Prefix: 64, Origin: OriginManual})
	if diffs := VerifyRestored(before, leftover, false); !strings.Contains(strings.Join(diffs, "|"), "仍存在本次变更的地址 2001:db8::20/64") {
		t.Errorf("leftover address not reported: %v", diffs)
	}
	// A missing address is reported.
	missing := CloneState(before)
	missing.Addresses = missing.Addresses[:2]
	if diffs := VerifyRestored(before, missing, false); !strings.Contains(strings.Join(diffs, "|"), "缺少原有地址") {
		t.Errorf("missing address not reported: %v", diffs)
	}
	// DNS is compared only when the change touched it.
	dnsChanged := CloneState(before)
	dnsChanged.DNS = DNSState{Mode: DNSAuto}
	if diffs := VerifyRestored(before, dnsChanged, false); len(diffs) != 0 {
		t.Errorf("DNS must be ignored when the change did not touch it: %v", diffs)
	}
	if diffs := VerifyRestored(before, dnsChanged, true); !strings.Contains(strings.Join(diffs, "|"), "DNS 来源") {
		t.Errorf("DNS restore mismatch not reported: %v", diffs)
	}
	serversChanged := CloneState(before)
	serversChanged.DNS.Servers = []string{"2001:db8::54"}
	if diffs := VerifyRestored(before, serversChanged, true); !strings.Contains(strings.Join(diffs, "|"), "DNS 服务器") {
		t.Errorf("DNS server restore mismatch not reported: %v", diffs)
	}
	renamed := CloneState(before)
	renamed.Name = "新名字"
	if diffs := VerifyRestored(before, renamed, false); len(diffs) != 1 || !strings.Contains(diffs[0], "身份不一致") {
		t.Errorf("identity mismatch after rollback not reported: %v", diffs)
	}
}

func TestSameSteps(t *testing.T) {
	a := []Step{
		{Kind: StepAddAddress, Address: Address{IP: "2001:db8::20", Prefix: 64, Origin: OriginManual}},
		{Kind: StepSetDNSManual, Servers: []string{"2001:db8::54", "2001:db8::55"}},
	}
	b := []Step{
		{Kind: StepAddAddress, Address: Address{IP: "2001:db8::20", Prefix: 64, Origin: OriginManual}},
		{Kind: StepSetDNSManual, Servers: []string{"2001:0DB8::54", "2001:db8::55"}},
	}
	if !SameSteps(a, b) {
		t.Error("canonical DNS spelling should compare equal")
	}
	b[1].Servers = []string{"2001:db8::55", "2001:db8::54"}
	if SameSteps(a, b) {
		t.Error("reordered servers must differ")
	}
	if SameSteps(a, a[:1]) {
		t.Error("different lengths must differ")
	}
	if SameSteps(nil, nil) != true {
		t.Error("two empty step lists must compare equal")
	}
	if SameSteps(nil, a) {
		t.Error("empty and non-empty must differ")
	}
}
