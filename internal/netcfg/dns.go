package netcfg

import (
	"net"
	"strings"

	"netshift/internal/model"
)

// dnsSourceLabels are the labels netsh prints before the colon on the DNS
// line of `netsh interface ipv4 show dns`, in English and in Chinese, as
// dnsSourceLabel normalises them: lower case, runs of spaces collapsed. The
// label is all that counts — nothing else on the line, and no other line, so
// an interface name containing 静态 or DHCP cannot be taken for a source.
var dnsSourceLabels = map[model.Mode][]string{
	model.ModeAuto:   {"dns servers configured through dhcp", "通过 dhcp 配置的 dns 服务器"},
	model.ModeManual: {"statically configured dns servers", "静态配置的 dns 服务器"},
}

// parseShowDNS reads `netsh interface ipv4 show dns name=...` for one
// adapter: a line whose label says the servers come from DHCP or are
// configured statically, with the servers on that line and on the indented
// lines under it. A line with no label, or one whose label is neither,
// leaves the mode unknown. Only IPv4 addresses count as servers, so "None"
// and "无" read as none.
func parseShowDNS(out string) DNSConfig {
	var cfg DNSConfig
	labelIndent := -1
	for _, raw := range lines(out) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
		if mode, ok := dnsSourceLabel(trimmed); ok {
			cfg.Mode = mode
			cfg.Servers = serverTokens(afterLabel(trimmed))
			labelIndent = indent
			continue
		}
		if cfg.Known() && labelIndent >= 0 && indent > labelIndent && !hasLabel(trimmed) {
			cfg.Servers = append(cfg.Servers, serverTokens(trimmed)...)
		}
	}
	return cfg
}

// dnsSourceLabel matches the text before the line's colon, normalised,
// against the known labels; a line without a colon or with another label is
// no source line.
func dnsSourceLabel(line string) (model.Mode, bool) {
	i := strings.IndexAny(line, ":：")
	if i < 0 {
		return model.ModeLegacy, false
	}
	label := collapseSpaces(strings.ToLower(strings.TrimSpace(line[:i])))
	for mode, labels := range dnsSourceLabels {
		for _, known := range labels {
			if label == known {
				return mode, true
			}
		}
	}
	return model.ModeLegacy, false
}

// collapseSpaces lowercases nothing but turns runs of whitespace into one
// space, so a label padded to a column still matches.
func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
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
