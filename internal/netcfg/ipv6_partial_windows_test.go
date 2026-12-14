//go:build windows

package netcfg

import (
	"context"
	"errors"
	"netshift/internal/ipv6"
	"testing"
)

func TestIPv6PartialAccessDeniedMayHaveWritten(t *testing.T) {
	target := ipv6TestTarget()
	calls := 0
	withIPv6Fake(t, func(string) (ipv6.State, error) { return liveStateFor(target), nil }, func(context.Context, string, []string) (string, error) {
		calls++
		if calls == 2 {
			return "", ipv6.ErrAccessDenied
		}
		return "", nil
	})
	err := ApplyIPv6Step(context.Background(), target, ipv6.Step{Kind: ipv6.StepSetDNSManual, Servers: []string{"2001:db8::53", "2001:db8::54"}})
	if calls != 2 || !errors.Is(err, ipv6.ErrAccessDenied) || errors.Is(err, ipv6.ErrNotApplied) {
		t.Fatalf("部分写入被错误归为无变更：%v", err)
	}
}
