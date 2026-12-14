//go:build windows

package netcfg

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"netshift/internal/ipv6"
)

// Injectable seams of the IPv6 system boundary. Tests replace both with a
// fake reader and a fake argument runner, so no test calls the real API or
// starts a real process.
var (
	readIPv6StatePlatform = readIPv6StateNative
	runIPv6ArgsPlatform   = runFixedArgsPlatform
)

// ReadIPv6State reads one interface's IPv6 addresses, gateways and DNS
// servers in process through GetAdaptersAddresses(AF_INET6), then asks the
// read-only `netsh interface ipv6 show dnsservers` for the DNS source. It
// never writes. A DNS source that cannot be read stays unknown rather than
// guessed; the servers read natively are kept for display either way.
func ReadIPv6State(guid string) (ipv6.State, error) {
	st, err := readIPv6StateNative(guid)
	if err != nil {
		return ipv6.State{}, err
	}
	if args, aerr := IPv6DNSQueryArgs(st.Name); aerr == nil {
		if exe, eerr := ipv6NetshPath(); eerr == nil {
			if out, rerr := runIPv6ArgsPlatform(context.Background(), exe, args); rerr == nil {
				if dns := parseShowDNSv6(out); dns.Known() {
					st.DNS = dns
					return st, nil
				}
			}
		}
	}
	st.DNS.Mode = ipv6.DNSUnknown
	return st, nil
}

// v6Address returns the canonical text of a native IPv6 address, or "" for
// an IPv4 or nil address. An address that does not canonicalize is kept as
// Windows spelled it, so the pure layer can report the field as unknown
// instead of dropping the row.
func v6Address(a net.IP) string {
	if a == nil || a.To4() != nil {
		return ""
	}
	if c, err := ipv6.CanonicalIP(a.String()); err == nil {
		return c
	}
	return a.String()
}

// readIPv6StateNative reads the interface with the given GUID through
// GetAdaptersAddresses(AF_INET6): identity (GUID, IPv6 index, name), link
// state, every unicast address with its on-link prefix and Windows' prefix
// and suffix origin, the IPv6 gateways and the IPv6 DNS servers. It only
// reads; nothing is started.
func readIPv6StateNative(guid string) (ipv6.State, error) {
	want := ipv6.NormalizeGUID(guid)
	if want == "" {
		return ipv6.State{}, fmt.Errorf("网卡缺少 GUID，无法读取 IPv6 信息")
	}
	size := uint32(32 * 1024)
	for attempt := 0; attempt < 5; attempt++ {
		raw := make([]byte, size)
		buf := (*windows.IpAdapterAddresses)(unsafe.Pointer(&raw[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET6,
			gaaSkipAnycast|gaaSkipMulticast|gaaIncludeGateways, 0, buf, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return ipv6.State{}, fmt.Errorf("GetAdaptersAddresses(AF_INET6)：%w", err)
		}
		for p := buf; p != nil; p = p.Next {
			if ipv6.NormalizeGUID(guidOf(p)) != want {
				continue
			}
			st := ipv6.State{
				Target: ipv6.Target{
					GUID:  want,
					Index: int(p.Ipv6IfIndex),
					Name:  windows.UTF16PtrToString(p.FriendlyName),
				},
				Up: p.OperStatus == windows.IfOperStatusUp,
			}
			for u := p.FirstUnicastAddress; u != nil; u = u.Next {
				ip := v6Address(u.Address.IP())
				if ip == "" {
					continue
				}
				st.Addresses = append(st.Addresses, ipv6.Address{
					IP:     ip,
					Prefix: int(u.OnLinkPrefixLength),
					Origin: ipv6.OriginFromWindows(uint32(u.PrefixOrigin), uint32(u.SuffixOrigin)),
				})
			}
			for g := p.FirstGatewayAddress; g != nil; g = g.Next {
				if ip := v6Address(g.Address.IP()); ip != "" {
					st.Gateways = append(st.Gateways, ip)
				}
			}
			for d := p.FirstDnsServerAddress; d != nil; d = d.Next {
				if ip := v6Address(d.Address.IP()); ip != "" {
					st.DNS.Servers = append(st.DNS.Servers, ip)
				}
			}
			st.DNS.Mode = ipv6.DNSUnknown
			return st, nil
		}
		return ipv6.State{}, fmt.Errorf("未找到 GUID 为 %s 的 IPv6 接口（网卡可能已移除或已禁用）", want)
	}
	return ipv6.State{}, fmt.Errorf("GetAdaptersAddresses(AF_INET6) 缓冲区不足")
}

// ipv6NetshPath returns the fixed netsh.exe under the Windows system
// directory; the program is never looked up through PATH.
func ipv6NetshPath() (string, error) {
	root := strings.TrimSpace(os.Getenv("SystemRoot"))
	if root == "" {
		root = strings.TrimSpace(os.Getenv("windir"))
	}
	if root == "" {
		return "", fmt.Errorf("无法确定系统目录（SystemRoot 为空），未执行 netsh")
	}
	return filepath.Join(root, "System32", "netsh.exe"), nil
}

// ApplyIPv6Step applies one validated step to the interface the target
// names. Before running any command it re-reads the live interface and
// refuses when the GUID is gone, the name changed (renamed) or the IPv6
// index changed, so a stale preview never writes to another interface. The
// commands are netsh run as a fixed system program with an argument vector,
// never a shell. A validation error, a failed identity check or a permission
// refusal is returned wrapping ipv6.ErrNotApplied: nothing was changed by
// that step. Once any command ran, a later failure is returned without that
// marker so the caller rolls the step back.
func ApplyIPv6Step(ctx context.Context, target ipv6.Target, step ipv6.Step) error {
	cmds, err := IPv6StepCommands(target, step)
	if err != nil {
		return fmt.Errorf("%w：%v", ipv6.ErrNotApplied, err)
	}
	live, err := readIPv6StatePlatform(target.GUID)
	if err != nil {
		return fmt.Errorf("%w：无法核对接口身份，未执行写入：%v", ipv6.ErrNotApplied, err)
	}
	if why := ipv6.CheckIdentity(target, live); why != "" {
		return fmt.Errorf("%w：%s", ipv6.ErrNotApplied, why)
	}
	exe, err := ipv6NetshPath()
	if err != nil {
		return fmt.Errorf("%w：%v", ipv6.ErrNotApplied, err)
	}
	ran := 0
	for _, args := range cmds {
		if err := ctx.Err(); err != nil {
			if ran == 0 {
				return fmt.Errorf("%w：%w", ipv6.ErrNotApplied, err)
			}
			return err
		}
		out, rerr := runIPv6ArgsPlatform(ctx, exe, args)
		if rerr != nil {
			if ipv6CommandAccessDenied(out, rerr) {
				if ran > 0 {
					return fmt.Errorf("第 %d 条命令失败：%w：%v", ran+1, ipv6.ErrAccessDenied, rerr)
				}
				return fmt.Errorf("%w：%w：%v", ipv6.ErrNotApplied, ipv6.ErrAccessDenied, rerr)
			}
			msg := fmt.Errorf("netsh %s 失败：%w", strings.Join(args, " "), rerr)
			if ran > 0 {
				return fmt.Errorf("第 %d 条命令失败：%w", ran+1, msg)
			}
			return msg
		}
		ran++
	}
	return nil
}

// ipv6CommandAccessDenied reports whether a netsh failure is the system
// refusing the operation for lack of rights (in English or Chinese output).
// The app only reports such a refusal; it never tries to bypass it.
func ipv6CommandAccessDenied(out string, err error) bool {
	if errors.Is(err, ipv6.ErrAccessDenied) {
		return true
	}
	text := strings.ToLower(out + " " + err.Error())
	for _, marker := range []string{
		"requires elevation", "run as administrator", "access is denied",
		"需要提升", "以管理员身份", "拒绝访问",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

// runFixedArgsPlatform runs a fixed system program with an argument vector,
// hidden and under the package's command timeout, decoding its console
// output the way the IPv4 commands do. No shell is involved.
func runFixedArgsPlatform(ctx context.Context, exe string, args []string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, defaultCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(DecodeConsole(out))
	line := "netsh " + strings.Join(args, " ")
	if err != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			return text, fmt.Errorf("命令执行超时（%v）", defaultCmdTimeout)
		}
		var runErr error = err
		if text != "" {
			runErr = fmt.Errorf("%v：%s", err, text)
		}
		return text, checkNetshResult(line, text, runErr)
	}
	if err := checkNetshResult(line, text, nil); err != nil {
		return text, err
	}
	return text, nil
}
