//go:build windows && amd64

package firewall

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// 仅在明确授权后启用。禁止输出原生对象、用户路径、端点或事件内容。
func TestFirewallReadOnlyCounts(t *testing.T) {
	if os.Getenv("NETSHIFT_FW_READONLY") != "1" {
		t.Skip("需单独启用本机只读诊断")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	start := time.Now()
	for _, src := range ProbeTrafficAccessSources(ctx) {
		t.Logf("SUMMARY: source=%s readable=%t allow=%t block=%t rights=%t auditKnown=%t", src.Kind, src.Readable, src.AllowAvailable, src.DenyAvailable, strings.Contains(src.Problem, "权限"), strings.Contains(src.AuditDetail, "成功="))
	}
	flows, err := ListSocketSnapshot(ctx)
	active, missingDirection, noOwner, noAdapter := 0, 0, 0, 0
	live, unknown, noName, noPath, noNIC, closed, loop, errs := 0, 0, 0, 0, 0, 0, 0, 0
	for _, o := range flows {
		if o.LocalOnly {
			continue
		}
		live++
		loopback := strings.HasPrefix(o.Flow.LocalAddr, "127.") || o.Flow.LocalAddr == "::1"
		if o.State != 1 && o.State != 11 && o.State != 12 {
			active++
			if o.Flow.Direction == "" {
				missingDirection++
			}
			if o.Flow.Process.Name == "" {
				noOwner++
			}
			if !loopback && o.Flow.InterfaceGUID == "" {
				noAdapter++
			}
		}
		if o.Flow.Direction == "" {
			unknown++
		}
		if o.Flow.Process.Name == "" {
			noName++
		}
		if o.Flow.Process.Path == "" {
			noPath++
		}
		if o.Flow.InterfaceGUID == "" {
			noNIC++
		}
		if o.State == 11 || o.Flow.Process.PID == 0 {
			closed++
		}
		if strings.HasPrefix(o.Flow.LocalAddr, "127.") || o.Flow.LocalAddr == "::1" {
			loop++
		}
		if o.Flow.Process.Problem != "" {
			errs++
		}
	}
	t.Logf("SUMMARY: tcp=%d directionMissing=%d missingName=%d missingPath=%d missingNIC=%d waitOrPID0=%d loopback=%d processLimited=%d readError=%t", live, unknown, noName, noPath, noNIC, closed, loop, errs, err != nil)
	t.Logf("SUMMARY: visibleTCP=%d directionMissing=%d nameMissing=%d adapterMissing=%d", active, missingDirection, noOwner, noAdapter)
	start = time.Now()
	pctx, stop := context.WithTimeout(ctx, 45*time.Second)
	defer stop()
	p, err := ReadPolicyProgress(pctx, func(index Policy) {
		if len(index.Rules) == 0 || index.Version != "" {
			t.Error("只读目录状态不正确")
		}
		for _, r := range index.Rules {
			if r.Writable {
				t.Error("目录不应允许编辑")
				break
			}
		}
		t.Logf("SUMMARY: index=%d elapsed=%v", len(index.Rules), time.Since(start))
	})
	stage := "ok"
	if err != nil {
		stage = "other"
		if errors.Is(err, context.DeadlineExceeded) {
			stage = "timeout"
		}
		for _, n := range []string{"CoInitialize", "CoCreateInstance", "本机唯一标识", "连接 WMI", "INetFwPolicy2", "读取规则字段", "枚举类", "设置上下文", "PersistentStore", "ActiveStore"} {
			if strings.Contains(err.Error(), n) {
				stage += "/" + n
			}
		}
		stage += strings.Join(regexp.MustCompile("0x[0-9a-fA-F]{8}").FindAllString(err.Error(), 4), ",")
	}
	complete, local := 0, 0
	for _, r := range p.Rules {
		if r.Persistent {
			local++
		}
		if len(r.Missing) == 0 {
			complete++
		}
	}
	t.Logf("SUMMARY: policy=%s rules=%d persistent=%d active=%d complete=%d profiles=%d gaps=%d elapsed=%v", stage, len(p.Rules), local, len(p.ActiveRules), complete, len(p.Profiles), len(p.Missing), time.Since(start))
	if err != nil || len(p.Rules) == 0 {
		t.Error("当前进程未获得系统规则，请检查上面的汇总")
	}
}
