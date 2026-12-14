package netcfg

import (
	"strconv"
	"strings"
)

// automaticFromFlag reads MIB_IPINTERFACE_ROW's UseAutomaticMetric boolean:
// 1 Windows computes the metric, 0 it was set, anything else is not known.
func automaticFromFlag(flag uint8) Known {
	switch flag {
	case 1:
		return Yes
	case 0:
		return No
	}
	return Unknown
}

// parseShowInterfacesMetric reads `netsh interface ipv4 show interfaces`: a
// header, a rule, then rows "Idx Met MTU State Name" with the name taking the
// rest of the line. It gives the effective metric by interface index, and
// says nothing about whether it is automatic — which is why it is only the
// value-only fallback.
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
