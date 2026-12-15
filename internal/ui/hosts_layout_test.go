package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"netshift/internal/sysnet"
)

// hostsLayoutSample 合成 46 个不同的长 .test 域名、每个 4 条映射，共 184 条，
// 同属一个项目并混合启用/停用；只做内存解析，不读取真实 hosts 文件。
func hostsLayoutSample() string {
	var b strings.Builder
	for d := 0; d < 46; d++ {
		domain := fmt.Sprintf("service-%02d.regional-platform.layout-check.test", d)
		for k := 0; k < 4; k++ {
			line := fmt.Sprintf("10.%d.%d.%d %s # 项目：回归项目", d/10, d%10, k+1, domain)
			if (d+k)%2 == 1 {
				line = "# " + line
			}
			b.WriteString(line + "\r\n")
		}
	}
	return b.String()
}

func TestHostsDuplicateDetailLocatesMappings(t *testing.T) {
	app := newHostsUIApp()
	hf := sysnet.ParseHosts("hosts", hostsLayoutSample())
	app.SysNet = SysNetState{Tab: 1, Hosts: hf}
	tt := ui.NewTester(app.SysNetView, 660, 480)
	if tt.HasText("重复域名提示：") || !tt.HasText("重复域名 46 组") {
		t.Fatal("主界面应该只显示重复域名数量")
	}
	if err := tt.Click("重复域名提示"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(hf.Entries[0].Host) || !tt.HasText("4 条映射，启用 2") {
		t.Fatal("明细缺少域名或启用数量")
	}
	panel := bounds(t, tt, "Hosts 明细列表")
	before := bounds(t, tt, hf.Entries[0].Host)
	tt.Scroll(panel.X+30, centerY(panel), 0, 300)
	tt.Frame()
	if r, ok := tt.Find(hf.Entries[0].Host); ok && r.H > 0 && r.Y >= before.Y {
		t.Fatal("重复域名明细无法滚动")
	}
	tt.Scroll(panel.X+30, centerY(panel), 0, -600)
	tt.Frame()
	if err := tt.Click("筛选"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.SysNet.hostsDetailsOpen || app.SysNet.HostsQuery != hf.Entries[0].Host || !tt.HasText("项目分组：回归项目（4 条）") || hf.Dirty() {
		t.Fatal("筛选应返回列表，只展示匹配的映射并保留草稿")
	}
}

// TestHostsLayoutCompactWindowKeepsMappingTableUsable 验证 760x580 与 660x480 下
// 184 条映射及重复域名提示不会把映射列表挤没：差异前后列表高度、首行删除、
// 添加、保存并刷新 DNS 都在窗口内且不互相遮挡；真实点击停用本组、首行删除、
// 添加生效，滚轮能滚到后续条目。保存与刷新按钮只检查可达，不点击也不读文件。
func TestHostsLayoutCompactWindowKeepsMappingTableUsable(t *testing.T) {
	for _, tc := range []struct {
		name string
		w, h int
	}{
		{"760x580", 760, 580},
		{"660x480", 660, 480},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hf := sysnet.ParseHosts("hosts", hostsLayoutSample())
			if len(hf.Entries) != 184 || len(hf.Duplicates()) != 46 {
				t.Fatalf("合成数据条目=%d 重复域名组=%d，期望 184/46", len(hf.Entries), len(hf.Duplicates()))
			}
			enabled, disabled := 0, 0
			for _, e := range hf.Entries {
				if e.Enabled {
					enabled++
				} else {
					disabled++
				}
			}
			if enabled == 0 || disabled == 0 {
				t.Fatalf("初始映射应混合启用/停用：启用 %d 停用 %d", enabled, disabled)
			}
			app := newHostsUIApp()
			app.SysNet.Hosts = hf
			app.SysNet.Tab = 1
			tt := ui.NewTester(app.SysNetView, tc.w, tc.h)
			if !tt.HasText("重复域名提示") {
				t.Fatalf("未显示重复域名提示：%v", tt.Texts()[:min(12, len(tt.Texts()))])
			}

			inside := func(phase, label string, r ui.Rect) {
				t.Helper()
				if r.W <= 0 || r.H <= 0 || r.X < -0.5 || r.Y < -0.5 ||
					r.X+r.W > float32(tc.w)+0.5 || r.Y+r.H > float32(tc.h)+0.5 {
					t.Errorf("%s：%q 在 %dx%d 窗口内不可完整看到：%+v", phase, label, tc.w, tc.h, r)
				}
			}
			check := func(phase string) {
				t.Helper()
				list := bounds(t, tt, "Hosts 映射列表")
				if list.H < 90 {
					t.Errorf("%s：映射列表高度 %.1f 小于 90：%+v", phase, list.H, list)
				}
				inside(phase, "Hosts 映射列表", list)
				del := bounds(t, tt, "删除")
				inside(phase, "删除", del)
				if del.X < list.X-0.5 || del.X+del.W > list.X+list.W+0.5 ||
					del.Y < list.Y-0.5 || del.Y+del.H > list.Y+list.H+0.5 {
					t.Errorf("%s：首行删除不在映射列表可见区内：删除 %+v，列表 %+v", phase, del, list)
				}
				add := bounds(t, tt, "添加")
				save := bounds(t, tt, "保存并刷新 DNS")
				inside(phase, "添加", add)
				inside(phase, "保存并刷新 DNS", save)
				if add.Y < list.Y+list.H-0.5 {
					t.Errorf("%s：添加按钮跑到列表上方或被列表遮挡：添加 %+v，列表 %+v", phase, add, list)
				}
				if save.Y < add.Y+add.H-0.5 {
					t.Errorf("%s：保存按钮被添加行遮挡：保存 %+v，添加 %+v", phase, save, add)
				}
				if del.X+del.W > list.X+list.W-12 {
					t.Errorf("%s：滚动条轨道遮挡删除按钮：%v %v", phase, list, del)
				}
				t.Logf("%s：列表宽高 %.1f × %.1f", phase, list.W, list.H)
			}

			check("初始")
			if tt.HasText("差异预览") || hf.Dirty() {
				t.Fatalf("初始草稿不应有差异预览：dirty=%v diff=%d", hf.Dirty(), len(hf.Diff()))
			}

			if err := tt.Click("停用本组"); err != nil {
				t.Fatalf("差异前点击停用本组失败：%v", err)
			}
			tt.Frame()
			if !hf.Dirty() || len(hf.Diff()) == 0 || !tt.HasText("差异预览") {
				t.Fatalf("停用本组后未进入差异状态：dirty=%v diff=%d texts=%v", hf.Dirty(), len(hf.Diff()), tt.Texts()[:min(12, len(tt.Texts()))])
			}
			check("差异状态")
			if len(hf.Diff()) != 92 {
				t.Fatalf("差异数量错误：%d", len(hf.Diff()))
			}
			checkHostsDetails(t, tt, "差异预览", "差异预览（92 处", "[停用]", hf.Entries[0].Host, hf.Entries[183].Host)
			if len(hf.Diff()) != 92 {
				t.Fatal("关闭差异预览后应保留未保存修改")
			}

			beforeLen := len(hf.Entries)
			first := hf.Entries[0]
			if err := tt.Click("删除"); err != nil {
				t.Fatalf("差异状态点击首行删除失败：%v", err)
			}
			tt.Frame()
			if len(hf.Entries) != beforeLen-1 {
				t.Errorf("首行删除后条目=%d，期望 %d", len(hf.Entries), beforeLen-1)
			}
			for _, e := range hf.Entries {
				if e.IP == first.IP && e.Host == first.Host {
					t.Errorf("首行映射未被删除：%+v 仍在列表中", first)
					break
				}
			}

			app.SysNet.NewHostIP = "10.250.0.8"
			app.SysNet.NewHostDomain = "added-entry.layout-check.test"
			app.SysNet.NewHostNote = "项目：回归项目"
			if err := tt.Click("添加"); err != nil {
				t.Fatalf("差异状态点击添加失败：%v", err)
			}
			tt.Frame()
			found := false
			for _, e := range hf.Entries {
				if e.IP == "10.250.0.8" && e.Host == "added-entry.layout-check.test" {
					found = true
					break
				}
			}
			if !found || len(hf.Entries) != beforeLen {
				t.Errorf("添加后条目=%d（期望 %d），新增记录存在=%v", len(hf.Entries), beforeLen, found)
			}
			check("差异状态点击后")

			list := bounds(t, tt, "Hosts 映射列表")
			anchor := "项目分组：回归项目（184 条）"
			beforeHeader, headerOK := tt.Find(anchor)
			if !headerOK {
				t.Fatalf("映射列表顶部缺少分组标题 %q：%v", anchor, tt.Texts()[:min(12, len(tt.Texts()))])
			}
			firstDel := bounds(t, tt, "删除")
			tt.Scroll(list.X+list.W/2, list.Y+list.H/2, 0, 1200)
			tt.Frame()
			if after := bounds(t, tt, "Hosts 映射列表"); after.H < 90 {
				t.Errorf("滚轮滚动后映射列表高度 %.1f 小于 90：%+v", after.H, after)
			}
			afterHeader, headerOK := tt.Find(anchor)
			afterDel, delOK := tt.Find("删除")
			headerMoved := !headerOK || afterHeader.Y < beforeHeader.Y-0.5 || afterHeader.H < beforeHeader.H-0.5
			delMoved := !delOK || afterDel.Y < firstDel.Y-0.5 || afterDel.H < firstDel.H-0.5
			if !headerMoved && !delMoved {
				t.Errorf("滚轮未滚动映射列表：分组标题 %+v -> %+v，首行删除 %+v -> %+v", beforeHeader, afterHeader, firstDel, afterDel)
			}
		})
	}
}
