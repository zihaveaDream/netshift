//go:build windows

package netcfg

import (
	"golang.org/x/sys/windows"

	"netshift/internal/model"
)

// showInterfacesQuery is the one netsh line that lists every IPv4 interface
// with its effective metric.
const showInterfacesQuery = `netsh interface ipv4 show interfaces`

// readIpInterfaceEntry reads one IPv4 interface row through the IP Helper
// API's GetIpInterfaceEntry: in process, read-only, no command started. A
// variable so tests can inject automatic, manual and failing readings.
var readIpInterfaceEntry = func(index uint32) (windows.MibIpInterfaceRow, error) {
	row := windows.MibIpInterfaceRow{Family: windows.AF_INET, InterfaceIndex: index}
	if err := windows.GetIpInterfaceEntry(&row); err != nil {
		return windows.MibIpInterfaceRow{}, err
	}
	return row, nil
}

// runShowInterfaces runs showInterfacesQuery; a variable so tests can feed
// what Windows printed.
var runShowInterfaces = func() (string, error) { return Run(showInterfacesQuery) }

// ReadInterfaceMetric reads the IPv4 interface metric of the interface with
// the given index as Windows holds it now — the effective value and whether
// Windows computes it — through GetIpInterfaceEntry, in process and without
// starting anything, so it is safe to call for every adapter of a scan. A
// read that fails (no such IPv4 interface, index gone) is unknown, not a
// guess: Read is false and Automatic is Unknown.
func ReadInterfaceMetric(index int) InterfaceMetric {
	if index <= 0 {
		return InterfaceMetric{}
	}
	row, err := readIpInterfaceEntry(uint32(index))
	if err != nil {
		return InterfaceMetric{}
	}
	return InterfaceMetric{Value: int(row.Metric), Automatic: automaticFromFlag(row.UseAutomaticMetric), Read: true}
}

// ReadInterfaceMetricsNetsh is the value-only fallback: one netsh call for
// the whole machine, giving each interface's effective metric with the
// automatic flag unknown. It starts a process, so it is for a single
// on-demand read, never once per adapter of a scan; a nil map means nothing
// was read.
func ReadInterfaceMetricsNetsh() map[int]InterfaceMetric {
	out, err := runShowInterfaces()
	if err != nil {
		return nil
	}
	m := map[int]InterfaceMetric{}
	for idx, value := range parseShowInterfacesMetric(out) {
		m[idx] = InterfaceMetric{Value: value, Automatic: Unknown, Read: true}
	}
	return m
}

// ReadInterfaceMetricWithFallback reads the metric natively and, when that
// is not available for the interface, the value alone through one netsh call
// with the automatic flag unknown; when neither reads, nothing is known.
func ReadInterfaceMetricWithFallback(index int) InterfaceMetric {
	if m := ReadInterfaceMetric(index); m.Read {
		return m
	}
	if m, ok := ReadInterfaceMetricsNetsh()[index]; ok {
		return m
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
