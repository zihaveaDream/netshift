//go:build windows

package firewall

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

// 变更标记只用于否决复用。只读策略键的修改时间与数量，不读取键值、
// 不解析注册表规则，也不以注册表内容代替原生规则身份或活动判定。
func policyKeyRevision(ctx context.Context) string {
	const local = `SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy`
	const managed = `SOFTWARE\Policies\Microsoft\WindowsFirewall`
	var parts []string
	var walk func(string, int) bool
	walk = func(path string, depth int) bool {
		if ctx.Err() != nil || depth > 8 || len(parts) >= 512 {
			return false
		}
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.READ)
		if err != nil {
			return path == managed && os.IsNotExist(err)
		}
		defer k.Close()
		st, err := k.Stat()
		if err != nil || st.SubKeyCount > 512 {
			return false
		}
		parts = append(parts, fmt.Sprintf("%s:%d:%d:%d", path, st.ModTime().UnixNano(), st.SubKeyCount, st.ValueCount))
		if st.SubKeyCount == 0 {
			return true
		}
		names, err := k.ReadSubKeyNames(int(st.SubKeyCount))
		if err != nil || len(names) != int(st.SubKeyCount) {
			return false
		}
		for _, name := range names {
			if !walk(path+`\`+name, depth+1) {
				return false
			}
		}
		return true
	}
	if !walk(local, 0) || !walk(managed, 0) {
		return ""
	}
	slices.Sort(parts)
	return rulesHashHex(strings.Join(parts, "\x00"))
}

// 写前仍以完整 WMI 策略为依据。有效入站条件与键版本是额外的失效信号。
// 采样期间有变化、读取不完整或平台不支持时不生成标记。
func rulesChangeGuard(ctx context.Context) (string, []Rule) {
	rev := policyKeyRevision(ctx)
	active, err := nativeListenerRules(ctx)
	if err != nil || len(active) == 0 {
		return "", nil
	}
	if rev == "" || rev != policyKeyRevision(ctx) {
		return "", active
	}
	return rulesGuardDigest(rev, active), active
}

func rulesGuardDigest(rev string, active []Rule) string {
	versions := make([]string, len(active))
	for i, r := range active {
		versions[i] = rulesRuleVersion(r)
	}
	slices.Sort(versions)
	return rulesHashHex(rev + strings.Join(versions, ","))
}

// 单项也要现场核实设备、网络类型、排除接口、合并设置与网卡地址。
func sameRuleEnvironment(ctx context.Context, base Policy, target Rule) bool {
	if ctx.Err() != nil || base.Device == "" || rulesDeviceID() != base.Device {
		return false
	}
	// 解析排除列表只需原网卡名称和 GUID。与现场枚举并行，
	// 最终比较全部网卡身份与地址，有任何变化即放弃复用。
	profiles := rulesProfileBatch(ctx, base.Adapters)
	ads, err := rulesReadAdapters()
	if err != nil {
		return false
	}
	nlm, err := rulesNetworkList(ctx)
	if err != nil {
		return false
	}
	var got rulesProfileResult
	select {
	case <-ctx.Done():
		return false
	case got = <-profiles:
	}
	if got.err != nil || len(got.gaps) != 0 {
		return false
	}
	p := Policy{Device: base.Device, Version: base.Version, Adapters: ads, Profiles: got.profiles}
	rulesAttachAdapterProfiles(&p, got.networks, nlm, nil, rulesEndpointInterface)
	if len(p.Missing) != 0 || ctx.Err() != nil {
		return false
	}
	if ok, _ := ruleExpectedActive(p, target); !ok {
		return false
	}
	prev := base
	prev.Rules, prev.ActiveRules = nil, nil
	if rulesPolicyVersion(p) != rulesPolicyVersion(prev) {
		return false
	}
	for _, ad := range p.Adapters {
		if listHasFold(target.Interfaces, ad.GUID, true) {
			old, cur := base.listenerScope(ad), p.listenerScope(ad)
			return ad.Up && ad.Problem == "" && cur.problem == "" && old.compare == cur.compare &&
				slices.Equal(old.names, cur.names) && len(cur.names) > 0
		}
	}
	return false
}

func matchesActiveTarget(active []Rule, want Rule) bool {
	matches := 0
	for _, r := range active {
		if !strings.EqualFold(r.ID.Name, want.ID.Name) {
			continue
		}
		if r.ID.Name != want.ID.Name || !r.Enabled || !r.Active || r.Name != want.Name ||
			len(r.Missing) != 0 || r.Extra["UnsupportedConditions"] != "" || !ChangeSameConditions(r, want) {
			return false
		}
		matches++
	}
	return matches == 1
}

func checkSinglePolicy(ctx context.Context, base Policy, st Step) bool {
	age := time.Since(base.At)
	if base.singleGuard == "" || age < 0 || age > 2*time.Minute || st.After == nil {
		return false
	}
	rev := policyKeyRevision(ctx)
	if rev == "" {
		return false
	}
	type evidence struct {
		digest string
		active []Rule
	}
	ready := make(chan evidence, 1)
	go func() {
		rows, err := nativeListenerRules(ctx)
		if err != nil || len(rows) == 0 {
			ready <- evidence{}
			return
		}
		ready <- evidence{rulesGuardDigest(rev, rows), rows}
	}()
	envOK := sameRuleEnvironment(ctx, base, *st.After)
	var ev evidence
	select {
	case <-ctx.Done():
		return false
	case ev = <-ready:
	}
	if !envOK || rev != policyKeyRevision(ctx) {
		return false
	}
	active := ev.active
	if ev.digest != base.singleGuard || ctx.Err() != nil {
		return false
	}
	if st.Before != nil {
		return matchesActiveTarget(active, *st.Before) && matchesActiveTarget(base.ActiveRules, *st.Before)
	}
	for _, rules := range [][]Rule{base.Rules, base.ActiveRules, active} {
		for _, r := range rules {
			if strings.EqualFold(r.ID.Name, st.After.ID.Name) {
				return false
			}
		}
	}
	return true
}

// 只核实单条规则的最终结果，不拼造可供后续写入的完整版本。
// 必须同时满足持久与活动唯一身份、十四份筛选器、网络适用性及动态生效条件。
func readSingleResult(ctx context.Context, before Policy, st Step) (*Rule, error) {
	target := st.After
	if target == nil || before.singleGuard == "" {
		return nil, errors.New("缺少完整的变更依据")
	}
	revision := policyKeyRevision(ctx)
	if revision == "" {
		return nil, errors.New("策略版本不可核对")
	}
	ctx = context.WithValue(ctx, ruleReadKey{}, before.rulePaths)
	type result struct {
		snap rulesStoreSnapshot
		err  error
	}
	read := func(store string) <-chan result {
		ch := make(chan result, 1)
		go func() {
			var x result
			x.err = withRulesCOM(ctx, func() error {
				s, e := rulesOpenWmiSession()
				if e != nil {
					return e
				}
				defer s.close()
				x.snap, _, e = rulesReadTarget(ctx, s, store, target.ID.Name, true)
				return e
			})
			ch <- x
		}()
		return ch
	}
	pers, act := read(rulesStorePersistent), read(rulesStoreActive)
	envOK := sameRuleEnvironment(ctx, before, *target)
	pr, ar := <-pers, <-act
	if pr.err != nil || ar.err != nil {
		return nil, errors.Join(pr.err, ar.err)
	}
	if !envOK || ctx.Err() != nil {
		return nil, errors.New("网络环境发生变化")
	}
	rules, active := rulesMergeStores(before.Device, pr.snap, ar.snap, before.Adapters)
	if len(rules) != 1 || len(active) != 1 || rules[0].Key() != active[0].Key() || !rules[0].Active ||
		!rules[0].Writable || !rules[0].Persistent || !active[0].Enabled || !ChangeRuleMatchesTarget(rules[0], *target) ||
		!ChangeRuleMatchesTarget(active[0], *target) || rules[0].ID != target.ID || rules[0].Instance == "" ||
		st.Before != nil && rules[0].Key() != st.Before.Key() {
		return nil, errors.New("规则身份或条件不一致")
	}
	live, err := nativeListenerRules(ctx)
	if err != nil || !matchesActiveTarget(live, *target) || revision != policyKeyRevision(ctx) {
		return nil, errors.New("尚未确认规则已生效")
	}
	return &rules[0], nil
}
