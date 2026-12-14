package ui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// 使用相同的构造数据比较预设文件读取与已加载列表的筛选耗时。
func benchmarkProfiles(n int) []model.Profile {
	ps := make([]model.Profile, n)
	for i := range ps {
		ps[i] = model.Profile{
			Name: fmt.Sprintf("办公室-%05d", i), Location: fmt.Sprintf("现场-%02d", i%100),
			Adapter: "以太网", IPv4: []string{fmt.Sprintf("10.1.%d.%d", i/250, i%250+1)},
			Masks: []string{"255.255.0.0"}, Gateways: []model.Gateway{{Addr: "10.1.0.254", Metric: 10}},
			DNS: []string{"10.1.0.253", "10.1.0.252"}, Usage: i % 7,
		}
	}
	return ps
}

func BenchmarkProfileLoad1000(b *testing.B) {
	s := store.New(b.TempDir())
	if err := s.Save(benchmarkProfiles(1000)); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		ps, err := s.Load()
		if err != nil || len(ps) != 1000 {
			b.Fatalf("方案回读：%d，错误：%v", len(ps), err)
		}
	}
}

func benchmarkProfileFilter(b *testing.B, n int) {
	app := &App{profiles: benchmarkProfiles(n)}
	queries := [...]string{"现场-32", "现场-78"}
	i := 0
	b.ReportAllocs()
	for b.Loop() {
		app.Pre.Query = queries[i%len(queries)]
		i++
		if got := len(app.filteredProfiles()); got != n/100 {
			b.Fatalf("匹配数量 %d，预期 %d", got, n/100)
		}
	}
}

func BenchmarkProfileSearch1000(b *testing.B)  { benchmarkProfileFilter(b, 1000) }
func BenchmarkProfileSearch10000(b *testing.B) { benchmarkProfileFilter(b, 10000) }

// 只测离线视图构建，排除真实网卡查询、窗口创建和 GPU 显示时间。
func BenchmarkMainViewBuild(b *testing.B) {
	ad := netcfg.Adapter{Name: "以太网", Index: 12, Up: true, IPv4: []string{"192.0.2.3"}, Masks: []string{"255.255.255.0"}}
	app := &App{store: store.New(b.TempDir()), loaded: true, adapter: ad.Name, adapters: []netcfg.Adapter{ad}}
	app.Form.LoadFromAdapter(ad, app.host)
	app.adapterLabel = app.adapterChoice()
	if !ui.NewTester(app.MainView, 1020, 620).HasText("应用配置") {
		b.Fatal("主界面缺少配置操作")
	}
	b.ReportAllocs()
	for b.Loop() {
		ui.NewTester(app.MainView, 1020, 620)
	}
}
