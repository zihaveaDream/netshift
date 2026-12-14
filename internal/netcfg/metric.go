package netcfg

import (
	"strconv"
	"strings"
)

// parseNetIPInterfaceMetrics reads the output of the Get-NetIPInterface query
// (see metric_windows.go): one "index,metric,Enabled|Disabled" line per IPv4
// interface. A line that does not parse is skipped.
func parseNetIPInterfaceMetrics(out string) map[int]InterfaceMetric {
	m := map[int]InterfaceMetric{}
	for _, raw := range lines(out) {
		f := strings.Split(strings.TrimSpace(raw), ",")
		if len(f) != 3 {
			continue
		}
		idx, errIdx := strconv.Atoi(strings.TrimSpace(f[0]))
		metric, errMetric := strconv.Atoi(strings.TrimSpace(f[1]))
		if errIdx != nil || errMetric != nil {
			continue
		}
		m[idx] = InterfaceMetric{Value: metric, Automatic: automaticFromText(f[2]), Read: true}
	}
	return m
}

// automaticFromText reads Get-NetIPInterface's AutomaticMetric value.
func automaticFromText(s string) Known {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "enabled":
		return Yes
	case "disabled":
		return No
	}
	return Unknown
}

// parseShowInterfacesMetric reads `netsh interface ipv4 show interfaces`: a
// header, a rule, then rows "Idx Met MTU State Name" with the name taking the
// rest of the line. It gives the effective metric by interface index, and
// says nothing about whether it is automatic.
func parseShowInterfacesMetric(out string) map[int]int {
	m := map[int]int{}
	for _, raw := range lines(out) {
		f := strings.Fields(raw)
		if len(f) < 5 {
			continue
		}
		idx, errIdx := strconv.Atoi(f[0])
		metric, errMetric := strconv.Atoi(f[1])
		if errIdx != nil || errMetric != nil {
			continue
		}
		m[idx] = metric
	}
	return m
}

// lines splits command output into lines, CRLF or LF.
func lines(out string) []string {
	return strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
}
