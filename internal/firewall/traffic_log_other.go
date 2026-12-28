//go:build !windows

package firewall

import (
	"context"
	"errors"
)

// TrafficAccessMonitor 非 Windows 平台占位结构（仅返回不支持错误，不伪造事件）。
type TrafficAccessMonitor struct{}

func (m *TrafficAccessMonitor) Close() error { return nil }

func (m *TrafficAccessMonitor) ReadSince(since uint64) ([]TrafficAccessEvent, TrafficAccessStats) {
	return nil, TrafficAccessStats{Cursor: since, LastError: "访问日志仅支持 Windows"}
}

func ProbeTrafficAccessSources(ctx context.Context) []TrafficAccessSourceStatus {
	_ = ctx
	return nil
}

func StartTrafficAccessMonitor(ctx context.Context, kind, path string, allowOK, denyOK bool) (*TrafficAccessMonitor, error) {
	return nil, errors.New("访问日志仅支持 Windows")
}
