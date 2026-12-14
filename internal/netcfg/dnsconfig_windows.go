//go:build windows

package netcfg

import "golang.org/x/sys/windows/registry"

// tcpipInterfacesKey is where Windows keeps each interface's IPv4 settings:
// EnableDHCP, the servers set by hand (NameServer) and those DHCP delivered
// (DhcpNameServer), next to the address values. dhcpEnabled reads the same key.
const tcpipInterfacesKey = `SYSTEM\CurrentControlSet\Services\Tcpip\Parameters\Interfaces\{`

// readInterfaceDNSRegistry reads an adapter's DNS source from its TCP/IP key,
// in process: NameServer, DhcpNameServer and EnableDHCP go through
// dnsConfigFromValues with the servers the adapter lists. A GUID that is
// empty, a key that cannot be opened or values that cannot be read leave the
// source unknown; nothing is read from a process.
func readInterfaceDNSRegistry(guid string, effective []string) DNSConfig {
	if guid == "" {
		return DNSConfig{}
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, tcpipInterfacesKey+guid+`}`, registry.QUERY_VALUE)
	if err != nil {
		return DNSConfig{}
	}
	defer key.Close()
	nameServer, _, err := key.GetStringValue("NameServer")
	if err != nil && err != registry.ErrNotExist {
		return DNSConfig{}
	}
	dhcpNameServer, _, err := key.GetStringValue("DhcpNameServer")
	if err != nil && err != registry.ErrNotExist && nameServer == "" {
		return DNSConfig{}
	}
	enableDHCP := int64(-1)
	if v, _, err := key.GetIntegerValue("EnableDHCP"); err == nil {
		enableDHCP = int64(v)
	}
	return dnsConfigFromValues(enableDHCP, nameServer, dhcpNameServer, effective)
}

// readInterfaceDNS reads an adapter's DNS source for its GUID and the servers
// it is using; a variable so tests can feed configurations per adapter.
var readInterfaceDNS = readInterfaceDNSRegistry

// fillDNSModes gives every adapter its DNS source, read in process from its
// registry key; an adapter without a GUID stays unknown without asking.
func fillDNSModes(list []Adapter) {
	for i := range list {
		if list[i].GUID == "" {
			list[i].DNSMode = DNSConfig{}
			continue
		}
		list[i].DNSMode = readInterfaceDNS(list[i].GUID, list[i].DNS)
	}
}
