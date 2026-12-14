package netcfg

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"netshift/internal/ipv6"
	"netshift/internal/model"
)

// IPv6StepCommands returns the netsh argument vectors that apply one IPv6
// step to the interface the target names. Each vector is passed to the fixed
// netsh.exe under the Windows system directory as separate argv elements:
// nothing goes through cmd.exe or PowerShell and no argument is spliced into
// a command line. The interface is addressed by its connection name, which
// the caller has already matched against the frozen GUID, index and name;
// this function only checks that the name cannot alter the command and that
// the step itself is valid.
func IPv6StepCommands(target ipv6.Target, step ipv6.Step) ([][]string, error) {
	if err := target.Validate(); err != nil {
		return nil, err
	}
	if err := step.Validate(); err != nil {
		return nil, err
	}
	name, err := ipv6InterfaceNameArg(target.Name)
	if err != nil {
		return nil, err
	}
	switch step.Kind {
	case ipv6.StepAddAddress:
		return [][]string{{
			"interface", "ipv6", "add", "address",
			"interface=" + name,
			"address=" + step.Address.IP + "/" + strconv.Itoa(step.Address.Prefix),
			"type=manual",
			"store=persistent",
		}}, nil
	case ipv6.StepRemoveAddress:
		return [][]string{{
			"interface", "ipv6", "delete", "address",
			"interface=" + name,
			"address=" + step.Address.IP,
			"store=persistent",
		}}, nil
	case ipv6.StepSetDNSAuto:
		return [][]string{{
			"interface", "ipv6", "set", "dnsservers",
			"name=" + name,
			"source=dhcp",
		}}, nil
	case ipv6.StepSetDNSManual:
		servers, err := ipv6.ValidateDNSServers(step.Servers)
		if err != nil {
			return nil, err
		}
		if len(servers) == 0 {
			return nil, fmt.Errorf("手动 DNS 至少需要一个 IPv6 地址")
		}
		out := [][]string{{
			"interface", "ipv6", "set", "dnsservers",
			"name=" + name,
			"source=static",
			"address=" + servers[0],
			"register=primary",
			"validate=no",
		}}
		for i, s := range servers[1:] {
			out = append(out, []string{
				"interface", "ipv6", "add", "dnsservers",
				"name=" + name,
				"address=" + s,
				"index=" + strconv.Itoa(i+2),
				"validate=no",
			})
		}
		return out, nil
	}
	return nil, fmt.Errorf("未知的 IPv6 步骤类型：%d", int(step.Kind))
}

// IPv6DNSQueryArgs returns the read-only netsh argument vector that reports
// the IPv6 DNS source of the named interface.
func IPv6DNSQueryArgs(name string) ([]string, error) {
	n, err := ipv6InterfaceNameArg(name)
	if err != nil {
		return nil, err
	}
	return []string{"interface", "ipv6", "show", "dnsservers", "name=" + n}, nil
}

// ipv6InterfaceNameArg checks that a connection name can be passed to netsh
// as one argument without changing the command: no quotes, command
// separators, redirection, escape characters or control characters.
func ipv6InterfaceNameArg(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("网卡名不能为空")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("网卡名含有控制字符，不能用于 IPv6 配置命令")
		}
	}
	if strings.ContainsAny(name, "\"&|<>^%`';\r\n") {
		return "", fmt.Errorf("网卡名含有不支持的字符：%s", name)
	}
	return name, nil
}

// parseShowDNSv6 reads `netsh interface ipv6 show dnsservers name=...` for
// one interface: a line whose label says the servers come from DHCP or are
// configured statically gives the source and the IPv6 servers on that line
// and on the indented lines under it. A line with no recognisable label
// leaves the source unknown rather than guessed, and IPv4 servers printed on
// the same list are ignored. The labels are the same ones the IPv4 reader
// matches (dnsSourceLabels).
func parseShowDNSv6(out string) ipv6.DNSState {
	var state ipv6.DNSState
	labelIndent := -1
	for _, raw := range lines(out) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
		if mode, ok := dnsSourceLabel(trimmed); ok {
			switch mode {
			case model.ModeAuto:
				state.Mode = ipv6.DNSAuto
			case model.ModeManual:
				state.Mode = ipv6.DNSManual
			}
			state.Servers = ipv6ServerTokens(ipv6AfterLabel(trimmed))
			labelIndent = indent
			continue
		}
		// Continuation lines carry addresses (with colons of their own) or
		// option words; only tokens that parse as IPv6 addresses count.
		if state.Known() && labelIndent >= 0 && indent > labelIndent {
			state.Servers = append(state.Servers, ipv6ServerTokens(trimmed)...)
		}
	}
	return state
}

// ipv6AfterLabel returns the text after the label's first colon. Unlike
// afterLabel it cuts at the first colon, because an IPv6 server address on
// the same line contains colons of its own.
func ipv6AfterLabel(line string) string {
	for i, r := range line {
		if r == ':' || r == '：' {
			_, size := utf8.DecodeRuneInString(line[i:])
			return line[i+size:]
		}
	}
	return ""
}

// ipv6ServerTokens returns the canonical IPv6 addresses among the comma- or
// space-separated tokens of s; IPv4 servers, "None"/"无" and option lines
// are ignored.
func ipv6ServerTokens(s string) []string {
	var out []string
	for _, tok := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ',' || r == '，' || r == ';'
	}) {
		if c, err := ipv6.CanonicalIP(tok); err == nil {
			out = append(out, c)
		}
	}
	return out
}
