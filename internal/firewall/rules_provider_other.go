//go:build !windows

package firewall

import (
	"context"
	"errors"
)

var errRulesWindowsOnly = errors.New("Windows 防火墙原生策略提供器仅在 Windows 平台可用")

func checkSinglePolicy(context.Context, Policy, Step) bool          { return false }
func readSingleResult(context.Context, Policy, Step) (*Rule, error) { return nil, errRulesWindowsOnly }

func ReadPolicy(ctx context.Context) (Policy, error) {
	return Policy{}, errRulesWindowsOnly
}

func readCreatedPolicy(context.Context, Policy, Rule) (Policy, error) {
	return Policy{}, errRulesWindowsOnly
}

func ReadPolicyProgress(ctx context.Context, _ func(Policy)) (Policy, error) {
	return ReadPolicy(ctx)
}

func WatchPolicy(ctx context.Context, changed func()) error {
	<-ctx.Done()
	return ctx.Err()
}

func WriteStep(ctx context.Context, s Step) error {
	return errRulesWindowsOnly
}

func validateRulesProgramServiceNative(program, service string) error {
	return errRulesWindowsOnly
}

func serviceSummaryNative(service string) string {
	return "非 Windows 平台无法读取服务配置"
}
