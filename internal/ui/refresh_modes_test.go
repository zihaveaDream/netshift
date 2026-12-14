package ui

import (
	"slices"
	"testing"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

func TestRefreshModesKeepManualDNSDuringDHCP(t *testing.T) {
	app := headlessApp(t)
	ad := appliedEth()
	ad.DHCP = true
	app.adoptAdapter(ad)
	app.Form.DNSMode = model.ModeManual
	app.Form.DNS1, app.Form.DNS2 = "192.0.2.53", "192.0.2.54"
	app.Adv.DNS = []AddressRow{{Value: app.Form.DNS1}, {Value: app.Form.DNS2}, {Value: "192.0.2.55"}}
	ad.IPv4 = []string{"192.0.2.6"}
	app.applyRefreshedData([]netcfg.Adapter{ad}, app.host, false)
	req, err := app.request()
	if err != nil || app.Form.IP != ad.CurrentIP() || req.ResolveDNS() != model.ModeManual ||
		!slices.Equal(req.DNS, []string{"192.0.2.53", "192.0.2.54", "192.0.2.55"}) {
		t.Fatalf("地址刷新影响独立 DNS 草稿：地址 %s，DNS %v，错误 %v", app.Form.IP, req.DNS, err)
	}
}

func TestRefreshModesIsolateMetricOnAdapterChange(t *testing.T) {
	app := headlessApp(t)
	app.setAdvancedMetric(model.MetricSetting{Mode: model.ModeManual, Value: 56})
	ad := appliedEth()
	ad.Name, ad.GUID, ad.Index = "另一网卡", "nic-b", 15
	app.applyRefreshedData([]netcfg.Adapter{ad}, app.host, false)
	req, err := app.request()
	if err != nil || req.ResolveMetric() != model.ModeKeep {
		t.Fatalf("新网卡继承了上一网卡的跃点：%+v，错误 %v", req.InterfaceMetric, err)
	}
}

func TestRefreshModesMetricChangeDoesNotReplaceDraft(t *testing.T) {
	app := headlessApp(t)
	ad := appliedEth()
	ad.InterfaceMetric = netcfg.InterfaceMetric{Read: true, Value: 25, Automatic: netcfg.Yes}
	app.adoptAdapter(ad)
	app.lastAdapterFP = adapterFingerprint([]netcfg.Adapter{ad})
	draft := model.MetricSetting{Mode: model.ModeManual, Value: 56}
	app.setAdvancedMetric(draft)
	ad.InterfaceMetric.Value = 45
	app.postRefresh(app.beginRefresh(), []netcfg.Adapter{ad}, hostResult{}, false, false)
	if app.Adv.MetricRead != ad.InterfaceMetric || app.MetricSetting() != draft {
		t.Fatalf("实值与草稿应独立：读数 %+v，草稿 %+v", app.Adv.MetricRead, app.MetricSetting())
	}
}

func TestRefreshModesGatewayMetricOnlyChange(t *testing.T) {
	ad := appliedEth()
	list := []netcfg.Adapter{ad}
	before := adapterFingerprint(list)
	list[0].GatewayMetrics = map[string]int{ad.Gateways[0]: 0}
	zero := adapterFingerprint(list)
	list[0].GatewayMetrics[ad.Gateways[0]] = 20
	if zero == before || zero == adapterFingerprint(list) {
		t.Error("网关跃点未知、零值和非零值应触发不同的刷新结果")
	}
}
