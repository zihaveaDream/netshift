//go:build !windows

package netcfg

import (
	"context"
	"fmt"

	"netshift/internal/ipv6"
)

// ReadIPv6State is only available on Windows.
func ReadIPv6State(guid string) (ipv6.State, error) {
	return ipv6.State{}, fmt.Errorf("仅 Windows 支持读取 IPv6 配置")
}

// ApplyIPv6Step is only available on Windows.
func ApplyIPv6Step(ctx context.Context, target ipv6.Target, step ipv6.Step) error {
	return fmt.Errorf("%w：仅 Windows 支持修改 IPv6 配置", ipv6.ErrNotApplied)
}
