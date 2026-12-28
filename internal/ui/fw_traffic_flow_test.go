//go:build windows

package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

// 模拟同一实例的大量会话：47 条入站、81 条出站，包含多端口、回环和 IPv6。
func flowFixture(t *testing.T) *App {
	t.Helper()
	a := polishFixture(t, fwConnections)
	a.fwStopView() // 构造样本的继续按钮只解冻，不启动宿主机采集。
	ts := &a.fw.traffic
	ts.logEnabled = false
	ts.conns = nil
	ts.connsAt = a.fw.policy.At
	for i, count := range []int{28, 11, 6, 2, 27, 17, 12, 9, 6, 4, 3, 2, 1, 30, 17, 11, 8, 7, 5} {
		ip := []string{"127.0.0.1", "192.168.31.26", "192.168.31.67", "192.168.31.105", "203.0.113.18", "198.51.100.42", "192.0.2.86", "203.0.113.56", "198.51.100.9", "192.0.2.115", "203.0.113.74", "198.51.100.70", "2001:db8::12"}[i%13]
		app := max(0, i-12)
		name := []string{"sing-box.exe", "chrome.exe", "Code.exe", "WeChat.exe", "OneDrive.exe", "svchost.exe", "node.exe"}[app]
		proc := fw.Process{PID: uint32(8460 + app), Started: ts.connsAt.Add(-time.Hour), Name: name, Path: "C:\\Apps\\" + name}
		for j := 0; j < count; j++ {
			port := uint16(49000 + len(ts.conns))
			f := fw.Flow{Process: proc, Protocol: fw.TCP, Family: fw.IPv4, Direction: fw.Outbound, At: ts.connsAt,
				LocalAddr: "192.168.31.10", LocalPort: port, RemoteAddr: ip, RemotePort: 443}
			if i < 4 {
				f.Direction, f.LocalPort, f.RemotePort = fw.Inbound, 7890, port
			}
			if i == 4 && j%2 == 1 {
				f.RemotePort = 8443
			}
			if i == 12 {
				f.LocalAddr, f.Family = "2001:db8::1", fw.IPv6
			}
			if ip == "127.0.0.1" {
				f.LocalAddr = ip
			}
			if i == 17 {
				f.Direction = ""
			}
			if i == 18 {
				f.Direction, f.LocalPort, f.RemotePort = fw.Inbound, 5173, port
			}
			ts.conns = append(ts.conns, trafficConnRow{Key: trafficFlowLocalKey(f), Flow: f, StateText: "已建立"})
		}
	}
	return a
}

func TestConnFlowGrouping(t *testing.T) {
	a := flowFixture(t)
	rows := a.fw.traffic.conns
	v := a.fwView()
	procs, p := v.flow.group(v.filteredConnections(rows))
	if v.flow.mode != connFlowMode || len(procs) != 7 || len(p.rows) != 128 || p.in != 47 || p.out != 81 || len(p.unknown) != 0 {
		t.Fatalf("默认选中或数量错误：%d 个进程，%s %d/%d/%d", len(procs), p.name, p.in, p.out, len(p.unknown))
	}
	peers := p.peers(fw.Outbound, 5)
	if len(peers) != 5 || len(peers[0].rows) != 27 || peers[0].subtitle() != "TCP 443, 8443" || peers[4].other != 5 || len(peers[4].rows) != 16 {
		t.Fatal("多端口分组或尾部分组丢失连接")
	}
	other := procs[5]
	if len(other.unknown) != 7 || len(other.peers(fw.Inbound, 3))+len(other.peers(fw.Outbound, 3)) != 0 {
		t.Fatal("未知方向被分配到入站或出站")
	}
	v.flow.selected = procs[1].id
	reused := rows[0]
	reused.Flow.Process.Started = reused.Flow.Process.Started.Add(time.Minute)
	procs, p = v.flow.group(v.filteredConnections(append(rows, reused)))
	if len(procs) != 8 || p.name != "chrome.exe" {
		t.Fatal("合并了复用 PID 的不同实例，或刷新时切换了选中进程")
	}
	v.flow.selected = procs[0].id
	_, p = v.flow.group(v.filteredConnections(rows[128:]))
	if p != nil || v.flow.selected != procs[0].id {
		t.Fatal("原进程退出后自动切换到了另一实例")
	}
}

func TestConnFlowChanges(t *testing.T) {
	a := flowFixture(t)
	ts := &a.fw.traffic
	original := ts.conns[:3]
	ts.conns = original[:2]
	next := []trafficConnRow{original[0], original[2]}
	next[0].StateText = "关闭中"
	now := ts.connsAt.Add(2 * time.Second)
	ts.recordConnChanges(next, map[string]trafficConnRow{next[0].Key: next[0], next[1].Key: next[1]}, now)
	events := ts.connChanges
	if len(events) != 3 || events[0].state() != "关闭中" || events[1].state() != "已建立" || events[2].state() != "已结束" || !events[2].at.Equal(now) {
		t.Fatal("未正确识别状态变化、新出现与结束的会话")
	}
	ts.conns = next
	a.openFlowDetail(events[2])
	if a.fwTop().Title != "连接快照" || a.fwTop().Actions != nil {
		t.Fatal("结束事件仍能更改配置")
	}
	a.fwPop()
	a.openFlowDetail(events[1])
	if a.fwTop().Title != "连接详情" || a.fwTop().Actions == nil {
		t.Fatal("存活会话无法打开原详情")
	}
	a.fwPop()
	for i := 0; i < maxConnChanges; i++ {
		ts.recordConnChanges(nil, nil, now.Add(time.Duration(i)*time.Second))
	}
	if len(ts.connChanges) != maxConnChanges || ts.logEnabled {
		t.Fatal("变化记录未限制数量或开启了访问日志")
	}
}

func TestConnFlowNative(t *testing.T) {
	for _, size := range [][2]int{{680, 540}, {1020, 620}, {1560, 900}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			a := flowFixture(t)
			v := a.fwView()
			tt := ui.NewTester(a.MainView, w, h)
			tt.Frame()
			tt.Frame()
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			captureFWDialog(t, tt, fmt.Sprintf("flow-%d", w))
			if w >= 1020 {
				sort := bounds(t, tt, "连接数 ↓")
				if sort.Y < bounds(t, tt, "连接视图").Y+rowH {
					t.Fatal("进程栏表头被工具栏遮挡")
				}
			}
			if v.Shown != 206 || !tt.HasText("入站来源") || !tt.HasText("出站目标") || !tt.HasText("128") || tt.HasText("每页数量") {
				t.Fatalf("默认视图未呈现全部匹配：%d/%d", v.Shown, v.Total)
			}
			in := bounds(t, tt, "入站：127.0.0.1")
			hub := bounds(t, tt, "进程连接明细")
			out := bounds(t, tt, "出站：203.0.113.18")
			if in.X+in.W >= hub.X || out.X <= hub.X+hub.W || in.H < 25 || out.H < 25 || hub.Y+hub.H >= bounds(t, tt, "连接动态").Y {
				t.Fatalf("节点或动态区域重叠：%v %v %v", in, hub, out)
			}
			click("出站：203.0.113.18")
			if a.fwTop() == nil || !tt.HasText("203.0.113.18:443") || !tt.HasText("203.0.113.18:8443") || !tt.HasText("27 条") {
				t.Fatal("地址明细缺少会话或服务端口")
			}
			captureFWDialog(t, tt, fmt.Sprintf("peers-%d", w))
			click("关闭")
			click("进程连接明细")
			click("下页")
			if !tt.HasText("2 / 3") {
				t.Fatal("进程详情未分页")
			}
			click("关闭")
			click("更多筛选")
			click("暂停显示")
			captureFWDialog(t, tt, fmt.Sprintf("filters-%d", w))
			click("收起筛选")
			click("继续显示")
			click("chrome.exe（PID 8461）")
			if v.flow.selected.pid != 8461 {
				t.Fatal("切换进程失败")
			}
			click("流向动画")
			click("暂停显示")
			click("列表")
			if v.flow.mode != connListMode || !tt.HasText("本地端口") || !a.fw.traffic.paused {
				t.Fatal("切换后未保留暂停或列表表头")
			}
			captureFWDialog(t, tt, fmt.Sprintf("list-%d", w))
			click("按本地端口排序")
			click("下页")
			click("流向图")
			if !v.flow.still || v.flow.selected.pid != 8461 || v.Page != 1 || v.Sort != "port" || !a.fw.traffic.paused {
				t.Fatal("切换视图丢失独立状态")
			}
			v.Query = "8443"
			v.ResetScroll()
			tt.Frame()
			if v.Shown != 13 || v.flow.selected.pid != 8460 {
				t.Fatal("图形视图未按端口筛选")
			}
			click("列表")
			if v.Shown != 13 || v.Query != "8443" || !tt.HasText("203.0.113.18:8443") {
				t.Fatal("列表未沿用筛选")
			}
		})
	}
}
