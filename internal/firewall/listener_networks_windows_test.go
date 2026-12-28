//go:build windows

package firewall

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func listenerNetworkFixture() (Policy, rulesConnectionProfiles, map[string][]string, Flow) {
	p := qaPolicyPolicy()
	for i := range p.Adapters {
		p.Adapters[i].Profiles = nil
	}
	p.Profiles = nil
	for _, name := range []string{Domain, Private, Public} {
		prof := qaPolicyProfile()
		prof.Name, prof.Active, prof.Interfaces = name, name == Public, []string{Any}
		p.Profiles = append(p.Profiles, prof)
	}
	wmi := rulesConnectionProfiles{categories: map[int]map[string]bool{11: {Public: true}}, invalid: make(map[int]bool)}
	nlm := map[string][]string{rulesNormalizeGUID(qaPolicyWifiGUID): {Public}}
	f := qaPolicyFlow(Inbound, TCP, "192.168.2.1", "", 8080, 0, qaPolicyVmGUID, "", "demo.exe", "")
	return p, wmi, nlm, f
}

func TestFWAcceptEndpointNetworkIsolation(t *testing.T) {
	p, wmi, nlm, f := listenerNetworkFixture()
	p.Adapters[1].Name = "任意名称"
	r := qaPolicyRule("仅专用", "PrivateOnly", Inbound, Allow, TCP, "8080", "192.0.2.0/24", []string{qaPolicyVmGUID})
	r.Profiles = []string{Private}
	p.ActiveRules = []Rule{r}
	p.Rules = []Rule{qaPolicyRule("仅在持久目录", "Ignored", Inbound, Allow, TCP, "8080", Any, nil)}
	checked := 0
	rulesAttachAdapterProfiles(&p, wmi, nlm, nil, func(ad Adapter) (bool, error) {
		if ad.GUID != qaPolicyVmGUID {
			t.Fatal("已确定网络类别的网卡被重复核对")
		}
		checked++
		return true, nil
	})
	if checked != 1 || !slices.Equal(p.Adapters[0].Profiles, []string{Public}) || len(p.Adapters[1].Profiles) != 0 {
		t.Fatalf("错误分配网络类型：%+v", p.Adapters)
	}
	ad := p.Adapters[1]
	version := rulesPolicyVersion(p)
	index := NewListenerIndex(p)
	rows, note := index.CompareNetworks(ad, f)
	if !strings.Contains(note, "标为端点") || len(rows) != 3 || rows[0].Name != Domain || rows[0].Verdict.Summary != VerdictDefBlock ||
		rows[1].Name != Private || rows[1].Verdict.Summary != VerdictOnlyIP || !slices.Equal(rows[1].Sources, []string{r.RemoteAddr}) ||
		rows[2].Name != Public || rows[2].Verdict.Summary != VerdictDefBlock {
		t.Fatalf("未核对所有网络：%q %+v", note, rows)
	}
	if version != rulesPolicyVersion(p) || p.Profiles[1].Active || len(ad.Profiles) != 0 ||
		!index.Analyze(f).Unknown || !Analyze(p, f).Unknown || !AnalyzeListener(p, f).Unknown {
		t.Fatal("条件对照污染了当前策略或一般流量判定")
	}
	copy, err := Clone(p)
	if err != nil || len(copy.listenerNetworks) != 0 {
		t.Fatalf("端口核对信息写入快照：%v", err)
	}
	if got, _ := NewListenerIndex(copy).CompareNetworks(ad, f); len(got) != 0 {
		t.Fatal("缺少适用范围证据的快照参与了对照")
	}
	for _, change := range []func(*Adapter, *Flow){
		func(a *Adapter, _ *Flow) { a.Index++ },
		func(a *Adapter, _ *Flow) { a.GUID = qaPolicyWifiGUID },
		func(a *Adapter, f *Flow) { f.LocalAddr = "192.168.2.2"; a.Addresses = []string{f.LocalAddr} },
		func(_ *Adapter, f *Flow) { f.Direction = Outbound },
		func(_ *Adapter, f *Flow) { f.RemoteAddr = "203.0.113.1" },
	} {
		other, flow := ad, f
		change(&other, &flow)
		if got, _ := index.CompareNetworks(other, flow); len(got) != 0 {
			t.Fatalf("错误复用了网卡证据：%+v %+v", other, flow)
		}
	}
}

func TestFWAcceptNetworkCoverage(t *testing.T) {
	for _, tc := range []struct {
		name     string
		wantRows int
		reason   string
	}{
		{"GUID补全", 1, "网卡标识"},
		{"类别冲突", 0, "不一致"},
		{"接口排除", 0, "排除"},
		{"范围读取失败", 0, "读取失败"},
		{"配置缺失", 0, "读取失败"},
		{"类别读取失败", 0, "读取失败"},
		{"网卡已变", 0, "网卡标识失败"},
		{"本地规则合并受限", 0, "规则合并"},
		{"未能读取拦截设置", 0, "缺少配置"},
		{"没有活动类型", 0, "没有活动网络"},
		{"网络列表读取失败", 0, "网络类型失败"},
		{"非端点网卡", 3, "未返回"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, wmi, nlm, f := listenerNetworkFixture()
			var networkErr error
			switch tc.name {
			case "GUID补全":
				nlm[rulesNormalizeGUID(qaPolicyVmGUID)] = []string{Public, Public}
			case "类别冲突":
				wmi.categories[22] = map[string]bool{Private: true}
				nlm[rulesNormalizeGUID(qaPolicyVmGUID)] = []string{Public}
			case "接口排除":
				p.Profiles[1].Interfaces = []string{qaPolicyWifiGUID}
			case "范围读取失败":
				p.Profiles[0].Missing = []string{"ExcludedInterfaces"}
			case "配置缺失":
				p.Profiles = p.Profiles[1:]
			case "类别读取失败":
				wmi.invalid[12] = true
			case "本地规则合并受限":
				p.Profiles[1].MergeLocal = false
			case "未能读取拦截设置":
				p.Profiles[1].Missing = []string{"BlockAll"}
			case "没有活动类型":
				p.Profiles[2].Active = false
			case "网络列表读取失败":
				nlm = nil
				networkErr = errors.New("本轮网络目录不可用")
			}
			rulesAttachAdapterProfiles(&p, wmi, nlm, networkErr, func(ad Adapter) (bool, error) {
				if tc.name == "网卡已变" {
					return false, errors.New("标识已变化")
				}
				return tc.name != "非端点网卡", nil
			})
			ad := p.Adapters[1]
			got, note := NewListenerIndex(p).CompareNetworks(ad, f)
			if len(got) != tc.wantRows || !strings.Contains(note+ad.Problem, tc.reason) || len(ad.Profiles) != 0 {
				t.Fatalf("结果=%d 说明=%s 问题=%s 实际类别=%v", len(got), note, ad.Problem, ad.Profiles)
			}
			if len(got) == 1 && got[0].Name != Public {
				t.Fatal("网卡标识匹配失败")
			}
			if tc.name != "没有活动类型" && (!slices.Equal(p.Adapters[0].Profiles, []string{Public}) || p.Adapters[0].Problem != "") {
				t.Fatal("另一张网卡受到影响")
			}
			if tc.name == "类别读取失败" && len(p.Missing) != 1 {
				t.Fatal("丢失了编辑端的完整性检查")
			}
		})
	}
	if _, err := rulesVarStringsFromAny(rulesVariant{vt: rulesVTUI4}); err == nil {
		t.Fatal("未知格式的排除表被当成了空列表")
	}
}
