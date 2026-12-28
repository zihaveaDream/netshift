//go:build windows && amd64

package firewall

import (
	"testing"
	"time"
	"unsafe"
)

func TestFWAcceptPolishInstanceJoin(t *testing.T) {
	ids := map[string]string{"id1": "id1", "id2": "id2", "alias2": "id2"}
	a, b := rulesFilterItem{instanceID: "id1", key: "wrong", protocol: "TCP"}, rulesFilterItem{instanceID: "id2", key: "id1", protocol: "UDP"}
	out, ok := rulesJoinInstances([]rulesFilterItem{b, a}, ids)
	if !ok || out["id1"][0].protocol != "TCP" || out["id2"][0].protocol != "UDP" {
		t.Fatal("筛选条件未按原生标识匹配")
	}
	for _, bad := range [][]rulesFilterItem{{a}, {a, a}, {a, {key: "id2"}}, {a, {instanceID: "other"}}, {a, b, b}} {
		if _, ok := rulesJoinInstances(bad, ids); ok {
			t.Errorf("不完整或歧义数据不应走快速匹配：%+v", bad)
		}
	}
	index := rulesIndexPolicy("fixture", rulesStoreSnapshot{rules: []rulesRawRuleProps{{nativeID: "id1", instanceID: "id1", elementName: "本机规则", policyStoreType: 1}}}, rulesStoreSnapshot{}, nil)
	if len(index.Rules) != 1 || index.Rules[0].Name != "本机规则" || index.Rules[0].Writable || index.Version != "" || len(index.Missing) == 0 || index.ActiveRules != nil {
		t.Fatal("只读目录不应授权系统变更或形成已生效结论")
	}
}

func TestFWAcceptPolishHandshake(t *testing.T) {
	if unsafe.Sizeof(trafficSynInfo{}) != 12 || unsafe.Sizeof(trafficTCP6StatsRow{}) != 52 {
		t.Fatal("Windows TCP 结构尺寸有误")
	}
	for _, c := range []struct {
		code uint32
		bit  byte
		want string
	}{
		{0, 1, Outbound}, {0, 0, Inbound}, {5, 0, ""}, {87, 1, ""}, {0, 0xff, ""},
	} {
		got, why := trafficOpenDirection(c.code, c.bit)
		if got != c.want || why == "" {
			t.Errorf("code=%d bit=%d: %q (%s)", c.code, c.bit, got, why)
		}
	}
}

func TestFWAcceptPolishSessionDelta(t *testing.T) {
	row := TrafficSocketObservation{State: 5, Flow: Flow{LocalAddr: "127.0.0.1", RemoteAddr: "127.0.0.1", LocalPort: 8080, RemotePort: 58001, Process: Process{PID: 8}, Family: IPv4, Protocol: TCP, Direction: Inbound, At: time.Now()}}
	seen, ev := diffTrafficSessions(nil, []TrafficSocketObservation{row})
	if len(ev) != 0 || len(seen) != 1 {
		t.Fatal("首轮禁止补录旧连接")
	}
	next := row
	next.Flow.RemotePort++
	udp := next
	udp.Flow.Protocol = UDP
	old := next
	old.Flow.RemotePort += 100
	old.State = 11
	seen, ev = diffTrafficSessions(seen, []TrafficSocketObservation{row, next, udp, next, old})
	if len(ev) != 1 || ev[0].Result != TrafficEstablished || ev[0].SourceKind != TrafficSourceSessions || ev[0].SrcPort != 58002 || ev[0].DstPort != 8080 || ev[0].MatchedRule != nil {
		t.Fatalf("新增会话观测结果有误：%+v", ev)
	}
	seen, ev = diffTrafficSessions(seen, []TrafficSocketObservation{next})
	if len(ev) != 0 {
		t.Fatal("重复记录")
	}
	seen, _ = diffTrafficSessions(seen, nil)
	next.Flow.Direction = Outbound
	_, ev = diffTrafficSessions(seen, []TrafficSocketObservation{next})
	if len(ev) != 1 || ev[0].SrcPort != 8080 || ev[0].DstPort != 58002 {
		t.Fatal("重新建立的连接应记录实际方向")
	}
	_, ev = diffTrafficSessions(nil, []TrafficSocketObservation{next})
	if len(ev) != 0 {
		t.Fatal("中断后应重建基线")
	}
}
