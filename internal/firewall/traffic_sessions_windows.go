//go:build windows

package firewall

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// 未开启系统审计时，用户可单独选择观测新 TCP 会话。首轮仅建立基线，
// 掉线重连后重建基线，不将漏采期间的旧连接误报成新事件。
type trafficSessionSet map[string]struct{}

func diffTrafficSessions(prev trafficSessionSet, rows []TrafficSocketObservation) (trafficSessionSet, []TrafficAccessEvent) {
	next := make(trafficSessionSet)
	var events []TrafficAccessEvent
	for _, row := range rows {
		f := row.Flow
		if row.LocalOnly || f.Protocol != TCP || row.State != 5 || f.LocalPort == 0 || f.RemotePort == 0 || f.LocalAddr == "" || f.RemoteAddr == "" {
			continue
		}
		key := stringKey(f.Family, f.LocalAddr, strconv.Itoa(int(f.LocalPort)), f.RemoteAddr, strconv.Itoa(int(f.RemotePort)), strconv.FormatUint(uint64(f.Process.PID), 10))
		if _, seen := next[key]; seen {
			continue
		}
		next[key] = struct{}{}
		if _, old := prev[key]; prev == nil || old {
			continue
		}
		event := TrafficAccessEvent{
			Flow: f, SourceKind: TrafficSourceSessions, SourceLabel: "TCP 连接观测", Result: TrafficEstablished,
			Precision: "本机采样时间（约 2 秒）", FieldNote: "已观测到新建立的 TCP 会话，未取得防火墙允许或阻止的判定。",
		}
		switch f.Direction {
		case Inbound:
			event.SrcAddr, event.SrcPort = f.RemoteAddr, f.RemotePort
			event.DstAddr, event.DstPort = f.LocalAddr, f.LocalPort
		case Outbound:
			event.SrcAddr, event.SrcPort = f.LocalAddr, f.LocalPort
			event.DstAddr, event.DstPort = f.RemoteAddr, f.RemotePort
		}
		events = append(events, event)
	}
	return next, events
}

func trafficSessionSample(ctx context.Context) ([]TrafficSocketObservation, error) {
	child, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	rows, err := ListSocketSnapshot(child)
	var partial *TrafficPartialError
	if errors.As(err, &partial) {
		for _, part := range partial.Missing {
			if part == "TCP IPv4 套接字表" || part == "TCP IPv6 套接字表" {
				return nil, err
			}
		}
		return rows, nil
	}
	return rows, err
}

func startTrafficSessionMonitor(parent context.Context) (*TrafficAccessMonitor, error) {
	ctx, cancel := context.WithCancel(parent)
	initial, err := trafficSessionSample(ctx)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("建立 TCP 会话基线：%w", err)
	}
	prev, _ := diffTrafficSessions(nil, initial)
	m := &TrafficAccessMonitor{cancel: cancel, doneCh: make(chan struct{}), nextSeq: 1, lastOK: time.Now()}
	go func() {
		defer close(m.doneCh)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			rows, err := trafficSessionSample(ctx)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				if prev != nil {
					m.addGap("TCP 表读取中断，本段观测不完整")
				}
				m.setError("读取 TCP 会话失败：" + err.Error())
				prev = nil
				continue
			}
			next, events := diffTrafficSessions(prev, rows)
			prev = next
			m.clearError()
			for _, ev := range events {
				m.pushEvent(ev)
			}
		}
	}()
	return m, nil
}
