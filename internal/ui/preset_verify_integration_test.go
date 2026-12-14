package ui

import (
	"os"
	"slices"
	"testing"

	"netshift/internal/netcfg"
	"netshift/internal/store"
)

// 验证预设编辑、磁盘往返、写入参数、系统回读与使用计数在同一次操作中的一致性。
// 系统写入与读取使用 D1 的测试替身，预设和日志使用隔离目录中的实际文件。
func TestPresetApplyReadbackRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name    string
		swapDNS bool
	}{
		{"verified", false},
		{"reordered-dns", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			app := &App{store: store.New(dir)}
			useAdapters(app, []netcfg.Adapter{appliedEth()})
			p := fullProfile("跨模块往返")
			// 仅验证可读字段，接口之外的网关跃点另有独立验证用例。
			for i := range p.Gateways {
				p.Gateways[i].Metric = 0
			}
			app.loadIntoEditor(p)
			app.Pre.Edit.IP = "192.168.1.78"
			app.saveEditor(true)
			saved := loadDisk(t, app)
			if len(saved) != 1 || saved[0].PrimaryIP() != "192.168.1.78" {
				t.Fatalf("保存方案失败：%s，回读 %+v", app.statusText(), saved)
			}
			p.IPv4[0] = "192.168.1.78"
			before := saved[0].Usage
			app.profiles = saved
			app.loadIntoEditor(saved[0])
			app.loadEditorIntoMain()
			req, err := app.request()
			if err != nil {
				t.Fatal(err)
			}
			check := func(r netcfg.Request) {
				t.Helper()
				if r.Adapter != p.Adapter || r.DHCP || !slices.Equal(r.IPv4, p.IPv4) ||
					!slices.Equal(r.Masks, p.Masks) || !slices.Equal(r.Gateways, p.Gateways) || !slices.Equal(r.DNS, p.DNS) {
					t.Fatalf("预设回填或应用丢失字段：%+v", r)
				}
			}
			check(req)
			dns := slices.Clone(p.DNS)
			if tc.swapDNS {
				dns[2], dns[3] = dns[3], dns[2]
			}
			// Windows 回读网关时允许重排，DNS 则必须按目标顺序。回读脚本先两次给出写入前的状态
			// （计划的实时读取与执行前的核对），再给出写入后的样本。
			ad := staticEth(p.IPv4, p.Masks, []string{p.Gateways[1].Addr, p.Gateways[0].Addr}, dns)
			f := &fakeSystem{}
			f.installWrite(t, app, appliedEth(), ad)
			app.applyEditor()
			waitIdle(t, app)
			if len(f.writes) != 1 {
				t.Fatalf("写入次数 %d，状态 %s", len(f.writes), app.statusText())
			}
			check(f.writes[0])
			want := before
			if !tc.swapDNS {
				want++
			}
			disk := loadDisk(t, app)
			if len(disk) != 1 || disk[0].Usage != want || len(app.profiles) != 1 || app.profiles[0].Usage != want {
				t.Fatalf("使用次数不一致：目标 %d，文件 %+v，内存 %+v", want, disk, app.profiles)
			}
			if !slices.Equal(disk[0].DNS, p.DNS) || !slices.Equal(disk[0].Gateways, p.Gateways) {
				t.Fatalf("回读结果覆盖预设：%+v", disk[0])
			}
			info, err := os.Stat(app.store.LogPath())
			if tc.swapDNS {
				if !os.IsNotExist(err) {
					t.Fatalf("错误配置被计入成功日志：%v", err)
				}
			} else if err != nil || info.Size() == 0 {
				t.Fatalf("未写入成功日志：%v，状态 %s", err, app.statusText())
			}
		})
	}
}
