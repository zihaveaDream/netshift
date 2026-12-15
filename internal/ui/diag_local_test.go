package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/netdiag"
	"netshift/internal/routing"
	"netshift/internal/store"
)

func TestLocalAddressSummary(t *testing.T) {
	ad := netcfg.Adapter{DHCP: true, IPv4: []string{"0.0.0.0", "127.0.0.1", "224.0.0.1", "169.254.51.2", "bad", "::1"}}
	s := localAddressSummary(ad)
	if !strings.Contains(s, "APIPA") || !strings.Contains(s, "尚未看到") || strings.Contains(s, "127.0.0.1") {
		t.Fatal(s)
	}
	ad.IPv4 = append(ad.IPv4, "192.0.2.55")
	s = localAddressSummary(ad)
	if !strings.Contains(s, "192.0.2.55") || !strings.Contains(s, "169.254.51.2") || strings.Contains(s, "尚未看到") {
		t.Fatal(s)
	}
}

func TestLocalDiagnosisSeparatesAdapterAndSystem(t *testing.T) {
	a := headlessApp(t)
	ad, exit := wizardEth(), wizardWLAN()
	ad.Gateways = nil
	ad.DNS = []string{"192.0.2.53"}
	ad.DNSMode = netcfg.DNSConfig{Mode: model.ModeManual, Servers: ad.DNS}
	a.adapters = []netcfg.Adapter{ad}
	a.allAdapters = []netcfg.Adapter{ad, exit}
	a.adapter, a.adapterGUID = ad.Name, ad.GUID
	a.Form.Gateway = "192.0.2.133"
	now := time.Date(2026, 12, 1, 9, 10, 11, 0, time.Local)
	a.Overview.TableRead = true
	a.Overview.TableAt = now
	a.Overview.TableEntries = []routing.RouteEntry{ovDefault(exit.Gateways[0], exit.IPv4[0], "41")}
	a.Route.readTable = func() (string, error) { t.Fatal("绘制时读取路由表"); return "", nil }
	h := model.NewAdapterHistory(model.AdapterIdentity{GUID: ad.GUID, Name: ad.Name})
	h.Add(&model.Snapshot{ID: "sample", Adapter: h.Adapter, Source: "应用办公方案", At: now, Result: "已验证"})
	a.Snap.entries = map[string]*historyEntry{store.SnapshotKey(ad.GUID): {h: h}}
	a.Diag.Report = netdiag.Report{At: now, Items: []netdiag.CheckItem{{Name: "默认网关", Detail: "无应答"}}}
	a.Diag.reportAdapter, a.Diag.elapsed = "原网卡", 225*time.Millisecond
	frame := ui.NewTester(a.DiagView, 680, 600)
	text := strings.Join(frame.Texts(), " ")
	for _, want := range []string{"本机网络状态", ad.Name, "192.0.2.53", "应用办公方案", "WLAN", "与所选网卡不同", "09:10:11", "原网卡", "225 ms", "未知"} {
		if !strings.Contains(text, want) {
			t.Errorf("未显示 %q: %s", want, text)
		}
	}
	if strings.Contains(text, "192.0.2.133") {
		t.Error("草稿网关被当作实值")
	}
	a.adapters[0].GUID = "NEW"
	frame.Frame()
	if frame.HasText("应用办公方案") {
		t.Error("同名新网卡沿用了旧网卡历史")
	}
}

func TestPresetFiltersFitLeftPanel(t *testing.T) {
	resetAppearanceForTest(t)
	for _, scale := range []string{"", model.AppearanceFontScaleLarge} {
		applyAppearanceTokens(model.AppearanceSettings{FontScale: scale}, false, false)
		tt := ui.NewTester(newLayoutApp(t).PresetsView, 960, 640)
		for _, label := range []string{"只看收藏", "只看置顶", "按地点分组", "按本地网卡关联说明"} {
			rect := bounds(t, tt, label)
			m := workspaceMetricsFor(960)
			if rect.W <= 0 || rect.H <= 0 || rect.X < m.padX || rect.X+rect.W > 960-m.padX-m.gap-m.rightWidth {
				t.Errorf("字号 %q，%s 越过列表右边缘: %+v", scale, label, rect)
			}
		}
	}
}
