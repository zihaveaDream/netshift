package netcfg

import (
	"net"
	"strings"

	"netshift/internal/model"
)

// parseShowDNS reads `netsh interface ipv4 show dns name=...` for one
// adapter: a line saying the servers come from DHCP ("DNS servers configured
// through DHCP" / 通过 DHCP 配置的 DNS 服务器) or are static ("Statically
// Configured DNS Servers" / 静态配置的 DNS 服务器), with the servers on that
// line and on the indented lines under it. The labels are matched by the
// words netsh uses in either language; a line matching neither, or output
// without a label, leaves the mode unknown. Only IPv4 addresses count as
// servers, so "None" and "无" read as none.
func parseShowDNS(out string) DNSConfig {
	var cfg DNSConfig
	labelIndent := -1
	for _, raw := range lines(out) {
		trimmed := strings.TrimSpace(raw)
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
		lower := strings.ToLower(trimmed)
		switch {
		case trimmed == "":
			continue
		case strings.Contains(lower, "dhcp") && strings.Contains(lower, "dns"):
			cfg.Mode = model.ModeAuto
			cfg.Servers = serverTokens(afterLabel(trimmed))
			labelIndent = indent
		case strings.Contains(lower, "statically") || strings.Contains(trimmed, "静态"):
			cfg.Mode = model.ModeManual
			cfg.Servers = serverTokens(afterLabel(trimmed))
			labelIndent = indent
		case cfg.Known() && labelIndent >= 0 && indent > labelIndent && !hasLabel(trimmed):
			cfg.Servers = append(cfg.Servers, serverTokens(trimmed)...)
		}
	}
	return cfg
}

// afterLabel returns what follows a line's label: the text after the last
// ASCII or full-width colon, or the whole line when there is none.
func afterLabel(line string) string {
	cut := -1
	for _, colon := range []string{":", "："} {
		if i := strings.LastIndex(line, colon); i >= 0 && i+len(colon) > cut {
			cut = i + len(colon)
		}
	}
	if cut >= 0 {
		return line[cut:]
	}
	return line
}

// hasLabel reports whether the line carries a label ending in a colon.
func hasLabel(line string) bool {
	return strings.ContainsAny(line, ":：")
}

// serverTokens returns the IPv4 addresses among the comma- or space-separated
// tokens of s.
func serverTokens(s string) []string {
	var out []string
	for _, tok := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ',' || r == '，' || r == ';'
	}) {
		if ip := net.ParseIP(tok); ip != nil && ip.To4() != nil {
			out = append(out, tok)
		}
	}
	return out
}
