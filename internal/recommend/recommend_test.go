package recommend

import (
	"strings"
	"testing"
	"time"

	"netshift/internal/model"
)

func testProfile(name, ip, mask, gw string) model.Profile {
	p := model.Profile{Name: name, Adapter: "以太网", IPv4: []string{ip}, Masks: []string{mask}}
	if gw != "" {
		p.Gateways = []model.Gateway{{Addr: gw}}
	}
	return p
}

func TestEnvironmentKeyAndNetwork(t *testing.T) {
	if got := Network("192.168.1.10", "255.255.255.0"); got != "192.168.1.0/24" {
		t.Errorf("network = %q", got)
	}
	if got := Network("192.168.1.10", "255.0.255.0"); got != "" {
		t.Errorf("invalid mask network = %q", got)
	}
	env := EnvironmentIdentity{GUID: "{aa}", SSID: " Office ", DNSSuffix: "Corp.Local",
		IPv4: []string{"192.168.10.20"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.10.1", "192.168.10.1"}}
	key := EnvironmentKey(env)
	for _, want := range []string{"guid={AA}", "ssid=Office", "dns=corp.local", "subnet=192.168.10.0/24", "gw=192.168.10.1"} {
		if !strings.Contains(key, want) {
			t.Errorf("key %q lacks %q", key, want)
		}
	}
	if EnvironmentKey(EnvironmentIdentity{GUID: "{aa}", SSID: "Other", IPv4: []string{"192.168.10.20"}, Masks: []string{"255.255.255.0"}}) == key {
		t.Error("different environments share a key")
	}
}

func TestComputeReasonsAndOrdering(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	env := EnvironmentIdentity{GUID: "{ETH-1}", SSID: "OfficeWiFi", DNSSuffix: "corp.local",
		IPv4: []string{"192.168.10.20"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"192.168.10.1"}}
	profiles := []model.Profile{
		testProfile("网段匹配", "192.168.10.50", "255.255.255.0", "192.168.10.1"),
		testProfile("仅网关", "172.16.0.10", "255.255.255.0", "192.168.10.1"),
		testProfile("GUID绑定", "10.9.9.10", "255.255.255.0", ""),
		testProfile("SSID绑定", "10.8.8.10", "255.255.255.0", ""),
		testProfile("后缀绑定", "10.7.7.10", "255.255.255.0", ""),
		testProfile("常用方案", "10.6.6.10", "255.255.255.0", ""),
		testProfile("无关方案", "172.31.1.10", "255.255.255.0", "172.31.1.1"),
	}
	profiles[5].Usage = 4
	prefs := model.ProfilePreferences{Profiles: map[string]model.ProfilePreference{
		"网段匹配": {Favorite: true, Pinned: true, LastUsedAt: now.Add(-2 * time.Hour)},
	}}
	state := model.RecommendationState{Bindings: []model.RecommendationBinding{
		{ProfileName: "GUID绑定", EnvironmentKey: EnvironmentKey(env), GUID: "{ETH-1}"},
		{ProfileName: "SSID绑定", EnvironmentKey: "guid={OTHER};ssid=OfficeWiFi", SSID: "OfficeWiFi"},
		{ProfileName: "后缀绑定", EnvironmentKey: "guid={OTHER};dns=corp.local", DNSSuffix: "corp.local"},
	}}
	res := Compute(env, profiles, prefs, state, now)
	byName := map[string]Candidate{}
	for _, c := range res.Candidates {
		byName[c.ProfileName] = c
	}
	if _, ok := byName["无关方案"]; ok {
		t.Error("unmatched profile was recommended")
	}
	for _, name := range []string{"网段匹配", "仅网关", "GUID绑定", "SSID绑定", "后缀绑定", "常用方案"} {
		if _, ok := byName[name]; !ok {
			t.Errorf("missing candidate %q: %+v", name, res.Candidates)
		}
	}
	if !byName["GUID绑定"].Bound || byName["GUID绑定"].Score <= byName["网段匹配"].Score {
		t.Errorf("GUID binding should rank first and be marked bound: %+v vs %+v", byName["GUID绑定"], byName["网段匹配"])
	}
	if reasons := strings.Join(byName["网段匹配"].Reasons, "|"); !strings.Contains(reasons, "地址网段匹配 192.168.10.0/24") || !strings.Contains(reasons, "网关匹配 192.168.10.1") || !strings.Contains(reasons, "最近使用") {
		t.Errorf("subnet reasons = %v", byName["网段匹配"].Reasons)
	}
	if reasons := strings.Join(byName["仅网关"].Reasons, "|"); !strings.Contains(reasons, "网关匹配") || strings.Contains(reasons, "地址网段匹配") {
		t.Errorf("gateway reasons = %v", byName["仅网关"].Reasons)
	}
	if reasons := strings.Join(byName["SSID绑定"].Reasons, "|"); !strings.Contains(reasons, "绑定 SSID OfficeWiFi") {
		t.Errorf("ssid reasons = %v", byName["SSID绑定"].Reasons)
	}
	if reasons := strings.Join(byName["后缀绑定"].Reasons, "|"); !strings.Contains(reasons, "绑定 DNS 后缀 corp.local") {
		t.Errorf("suffix reasons = %v", byName["后缀绑定"].Reasons)
	}
	if reasons := strings.Join(byName["常用方案"].Reasons, "|"); !strings.Contains(reasons, "成功使用 4 次") {
		t.Errorf("usage reasons = %v", byName["常用方案"].Reasons)
	}
	// Sorted by descending score.
	for i := 1; i < len(res.Candidates); i++ {
		if res.Candidates[i-1].Score < res.Candidates[i].Score {
			t.Errorf("candidates not sorted: %+v", res.Candidates)
		}
	}
}

func TestComputeIgnoreAndEmptyEnvironment(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	env := EnvironmentIdentity{GUID: "{ETH-1}", IPv4: []string{"192.168.10.20"}, Masks: []string{"255.255.255.0"}}
	key := EnvironmentKey(env)
	profiles := []model.Profile{testProfile("办公室", "192.168.10.50", "255.255.255.0", "")}
	state := model.RecommendationState{}
	if !state.Ignore("办公室", key, now) {
		t.Fatal("ignore did not change state")
	}
	if got := Compute(env, profiles, model.ProfilePreferences{}, state, now); len(got.Candidates) != 0 {
		t.Errorf("ignored profile still recommended: %+v", got.Candidates)
	}
	if !state.DeleteIgnore("办公室", key) {
		t.Fatal("delete ignore failed")
	}
	if got := Compute(env, profiles, model.ProfilePreferences{}, state, now); len(got.Candidates) != 1 {
		t.Errorf("candidate did not return after deleting ignore: %+v", got.Candidates)
	}
	empty := Compute(EnvironmentIdentity{}, profiles, model.ProfilePreferences{}, state, now)
	if len(empty.Candidates) != 0 || !empty.Environment.Empty() {
		t.Errorf("empty environment recommended: %+v", empty)
	}
	if b := BindingFor("办公室", env, now); b.ProfileName != "办公室" || b.EnvironmentKey != key || b.GUID != "{ETH-1}" || b.Subnet != "192.168.10.0/24" {
		t.Errorf("binding = %+v", b)
	}
}
