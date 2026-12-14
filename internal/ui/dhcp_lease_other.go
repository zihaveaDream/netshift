//go:build !windows

package ui

// readDHCPLeaseDetails has no system lease source outside Windows: the DHCP
// server and expiry stay unknown.
func readDHCPLeaseDetails(guid string) dhcpLeaseDetails {
	return dhcpLeaseDetails{}
}
