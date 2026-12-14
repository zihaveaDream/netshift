package ui

import "time"

// dhcpLeaseDetails is what the read-only system reader knows about the DHCP
// lease of one adapter beyond the address list: the DHCP server and when the
// lease expires. Zero values mean unknown and are shown as 未知.
type dhcpLeaseDetails struct {
	Server    string
	ExpiresAt time.Time
}

// dhcpLeaseDetailsFor reads the lease details of the adapter GUID. It is a
// variable so tests stand in their own constructed values and never touch
// the registry; the default is the isolated read-only Windows reader (and
// nothing on other systems).
var dhcpLeaseDetailsFor = readDHCPLeaseDetails
