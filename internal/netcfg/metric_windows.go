//go:build windows

package netcfg

import (
	"encoding/base64"
	"unicode/utf16"

	"netshift/internal/model"
)

// netIPInterfaceScript is the PowerShell that reads every IPv4 interface's
// metric and whether Windows computes it, one "index,metric,Enabled|Disabled"
// line per interface, through Get-NetIPInterface. It is the only source of
// the automatic flag: netsh's `show interfaces` prints the effective metric
// but not whether it is set. Progress output is switched off so nothing but
// the lines reaches the caller.
const netIPInterfaceScript = "$ProgressPreference = 'SilentlyContinue'; " +
	"Get-NetIPInterface -AddressFamily IPv4 | ForEach-Object { '{0},{1},{2}' -f $_.InterfaceIndex, $_.InterfaceMetric, $_.AutomaticMetric }"

// netIPInterfaceQuery is that script as a command line for Run: handed to
// PowerShell encoded (base64 of UTF-16LE, -EncodedCommand), so the quotes,
// the pipe and the $_ never meet cmd.exe's and PowerShell's command-line
// quoting — a plain -Command "..." comes through Run with its quotes made
// literal, and PowerShell prints the text instead of running it.
var netIPInterfaceQuery = "powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand " +
	base64.StdEncoding.EncodeToString(encodeUTF16LE(netIPInterfaceScript))

// encodeUTF16LE encodes s the way -EncodedCommand reads it: little-endian UTF-16
// units without a byte order mark.
func encodeUTF16LE(s string) []byte {
	units := utf16.Encode([]rune(s))
	out := make([]byte, 2*len(units))
	for i, u := range units {
		out[2*i], out[2*i+1] = byte(u), byte(u>>8)
	}
	return out
}

// showInterfacesQuery lists the IPv4 interfaces with their effective metric.
const showInterfacesQuery = `netsh interface ipv4 show interfaces`

// runMetricQuery runs a command line and returns its output; a variable so
// tests can feed what Windows printed.
var runMetricQuery = Run

// ReadInterfaceMetric reads the IPv4 interface metric of the interface with
// the given index as Windows holds it now: the effective value and whether
// Windows computes it, from Get-NetIPInterface (PowerShell, on every Windows
// since 8); when that is not available or does not list the interface, the
// value alone from netsh, with the automatic flag unknown; when neither
// reads, nothing is known. It never writes.
func ReadInterfaceMetric(index int) InterfaceMetric {
	if index <= 0 {
		return InterfaceMetric{}
	}
	if out, err := runMetricQuery(netIPInterfaceQuery); err == nil {
		if m, ok := parseNetIPInterfaceMetrics(out)[index]; ok {
			return m
		}
	}
	if out, err := runMetricQuery(showInterfacesQuery); err == nil {
		if v, ok := parseShowInterfacesMetric(out)[index]; ok {
			return InterfaceMetric{Value: v, Automatic: Unknown, Read: true}
		}
	}
	return InterfaceMetric{}
}

// SetInterfaceMetricAutomatic hands an adapter's interface metric back to
// Windows (netsh metric=automatic); SetAdapterMetric sets it to a value.
func SetInterfaceMetricAutomatic(adapter string) error {
	line, err := SetMetricAutomatic(adapter)
	if err != nil {
		return err
	}
	_, err = Run(line)
	return err
}

// ApplyInterfaceMetric applies a metric setting the way a request would —
// the value for manual, automatic for automatic, nothing for keep or legacy
// — and returns the commands it ran.
func ApplyInterfaceMetric(adapter string, setting model.MetricSetting) ([]string, error) {
	cmds, err := MetricCommands(setting, adapter)
	if err != nil {
		return nil, err
	}
	return runAll(func() ([]string, error) { return cmds, nil })
}
