//go:build windows

package ui

import (
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

// readDHCPLeaseDetails reads the DHCP server and lease expiry of one adapter
// from its TCP/IP interface key. It is strictly read-only: the key is opened
// with QUERY_VALUE and nothing is written. Anything missing or unreadable is
// left unknown (empty server, zero time), never guessed.
func readDHCPLeaseDetails(guid string) dhcpLeaseDetails {
	g := strings.Trim(strings.TrimSpace(guid), "{}")
	if g == "" {
		return dhcpLeaseDetails{}
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`SYSTEM\CurrentControlSet\Services\Tcpip\Parameters\Interfaces\{`+g+`}`, registry.QUERY_VALUE)
	if err != nil {
		return dhcpLeaseDetails{}
	}
	defer key.Close()
	var d dhcpLeaseDetails
	if server, _, err := key.GetStringValue("DhcpServer"); err == nil {
		d.Server = strings.TrimSpace(server)
	}
	if v, _, err := key.GetIntegerValue("LeaseTerminatesTime"); err == nil && v > 0 {
		d.ExpiresAt = time.Unix(int64(v), 0)
	} else if s, _, err := key.GetStringValue("LeaseTerminatesTime"); err == nil {
		if n, perr := strconv.ParseInt(strings.TrimSpace(s), 10, 64); perr == nil && n > 0 {
			d.ExpiresAt = time.Unix(n, 0)
		}
	}
	return d
}
