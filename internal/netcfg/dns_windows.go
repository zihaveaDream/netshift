//go:build windows

package netcfg

// runDNSQuery runs a command line and returns its output; a variable so
// tests can feed what Windows printed.
var runDNSQuery = Run

// ReadAdapterDNS reads how the adapter named name gets its DNS servers right
// now — automatic from DHCP, or a static list (possibly empty) — from
// `netsh interface ipv4 show dns`, which labels the servers one way or the
// other where GetAdaptersAddresses only lists them. A name netsh cannot quote,
// a command that fails, or output without a recognisable label leaves the mode
// unknown rather than guessed. It never writes.
func ReadAdapterDNS(name string) DNSConfig {
	quoted, err := QuoteName(name)
	if err != nil {
		return DNSConfig{}
	}
	out, err := runDNSQuery(`netsh interface ipv4 show dns name=` + quoted)
	if err != nil {
		return DNSConfig{}
	}
	return parseShowDNS(out)
}
