package routing

import (
	"strconv"
	"strings"
)

// AdapterIdentity is what a plan's adapter must still be when the plan runs
// or is undone: the GUID (or, without one, the name), the interface index,
// and the addresses with their masks. A re-plugged adapter gets a new index,
// another adapter may take the old one, and a DHCP lease may move the
// address the routing table names the interface by; none of these may be
// written through as if nothing happened.
type AdapterIdentity struct {
	Name    string
	GUID    string
	IfIndex int
	IPs     []string
	Masks   []string
}

// InterfaceMask is the mask configured with ip on this adapter, or "".
func (id AdapterIdentity) InterfaceMask(ip string) string {
	ip = strings.TrimSpace(ip)
	for i, a := range id.IPs {
		if strings.TrimSpace(a) == ip && i < len(id.Masks) {
			return strings.TrimSpace(id.Masks[i])
		}
	}
	return ""
}

// Check reports why the live adapters no longer hold this identity — the
// adapter is gone, its interface index changed, or the address a plan names
// it by is no longer its — or "" when everything matches. The address is
// only checked when addr is not empty.
func (id AdapterIdentity) Check(live []AdapterIdentity, addr string) string {
	if id.GUID == "" && strings.TrimSpace(id.Name) == "" {
		return ""
	}
	var found *AdapterIdentity
	if id.GUID != "" {
		for i := range live {
			if live[i].GUID == id.GUID {
				found = &live[i]
				break
			}
		}
		if found == nil {
			return "网卡 " + id.Name + "（" + id.GUID + "）已不存在"
		}
	} else {
		for i := range live {
			if live[i].Name == id.Name {
				found = &live[i]
				break
			}
		}
		if found == nil {
			return "网卡 " + id.Name + " 已不存在"
		}
	}
	if id.IfIndex > 0 && found.IfIndex > 0 && found.IfIndex != id.IfIndex {
		return "接口索引已由 " + strconv.Itoa(id.IfIndex) + " 变为 " + strconv.Itoa(found.IfIndex)
	}
	if addr != "" {
		if m := found.InterfaceMask(addr); m == "" {
			return "地址 " + addr + " 已不在该网卡上"
		} else if om := id.InterfaceMask(addr); om != "" && om != m {
			return "地址 " + addr + " 的掩码已由 " + om + " 变为 " + m
		}
	}
	return ""
}
