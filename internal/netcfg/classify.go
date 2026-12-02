package netcfg

import (
	"sort"
	"strings"
)

// AdapterClassInfo is what the driver class key of an adapter says about it,
// read from HKLM\SYSTEM\CurrentControlSet\Control\Class\{4d36e972-...}.
type AdapterClassInfo struct {
	HasCharacteristics bool
	Characteristics    uint32 // NCF_VIRTUAL=0x01, NCF_SOFTWARE_ENUMERATED=0x02, NCF_PHYSICAL=0x04
	ComponentID        string // e.g. PCI\VEN_8086&DEV_..., *VMnetAdapter8, root\kdnic
}

// Driver characteristics bits (netcfgx.h): a physical NIC has NCF_PHYSICAL,
// a virtual one NCF_VIRTUAL and never NCF_PHYSICAL.
const (
	ncfVirtual            = 0x01
	ncfSoftwareEnumerated = 0x02
	ncfPhysical           = 0x04
)

// IF_TYPE_* values the classification looks at.
const (
	ifTypePPP         = 23
	ifTypePropVirtual = 53
	ifTypeIEEE80211   = 71
	ifTypeTunnel      = 131
)

// vpnKeywords mark an adapter as a VPN or tunnel. They are matched as
// substrings, ignoring case, against the connection name, the driver
// description and the component id.
var vpnKeywords = []string{
	"wireguard", "wintun", "openvpn", "tap-windows", "tap-win",
	"tailscale", "clash", "mihomo", "sing-box", "singbox", "nekoray", "v2ray",
	"surge", "flclash", "easyconnect", "sangfor", "anyconnect",
	"fortinet", "fortissl", "globalprotect", "palo alto", "pulse secure",
	"juniper", "zerotier", "radmin vpn", "hamachi", "softether", "wireguard tunnel",
	"vpn", "wan miniport", "sstp", "ikev2", "l2tp", "pptp", "teredo", "isatap",
	"ip-https", "6to4",
}

// virtualKeywords mark an adapter as some other virtual NIC: hypervisor
// host adapters, containers, Bluetooth PAN, Wi-Fi Direct, debug loops.
var virtualKeywords = []string{
	"vmnet", "vmware virtual ethernet", "virtualbox host-only", "vboxnet",
	"vethernet", "hyper-v virtual ethernet", "wsl", "docker",
	"wi-fi direct virtual", "microsoft wi-fi direct", "microsoft hosted network",
	"npcap", "km-test", "loopback", "bluetooth", "蓝牙", "kernel debug", "kdnic",
	"multiplexor", "bridge miniport",
}

// ClassifyAdapter decides what an adapter is, from its IfType, its names and
// its driver's registry entry, in that order of trust:
//
//  1. a tunnel/PPP interface or a VPN driver name is a VPN, even when the
//     driver reports IfType 6 like Wintun does;
//  2. a virtual driver name or IF_TYPE_PROP_VIRTUAL is a virtual adapter;
//  3. the driver's Characteristics decide: without NCF_PHYSICAL, or with
//     NCF_VIRTUAL, the adapter is virtual;
//  4. what remains is hardware: Wi-Fi for IF_TYPE_IEEE80211, Ethernet else.
//
// A VM's own PCI NIC (Intel PRO/1000, vmxnet3, Red Hat VirtIO, the Hyper-V
// guest adapter) has NCF_PHYSICAL and none of the host's virtual names, so it
// stays a physical adapter.
func ClassifyAdapter(a Adapter, info AdapterClassInfo) AdapterCategory {
	names := []string{a.Name, a.Description, info.ComponentID}
	if a.IfType == ifTypeTunnel || a.IfType == ifTypePPP || matchesAny(names, vpnKeywords) {
		return CategoryVPN
	}
	if a.IfType == ifTypePropVirtual || matchesAny(names, virtualKeywords) || hasTapToken(names) {
		return CategoryVirtual
	}
	if info.HasCharacteristics {
		if info.Characteristics&ncfPhysical == 0 || info.Characteristics&ncfVirtual != 0 {
			return CategoryVirtual
		}
	}
	if a.IfType == ifTypeIEEE80211 {
		return CategoryWiFi
	}
	return CategoryEthernet
}

// ApplyClassification sets a's Category and VirtualOrVPN in one go.
func (a *Adapter) ApplyClassification(info AdapterClassInfo) {
	a.Category = ClassifyAdapter(*a, info)
	a.VirtualOrVPN = a.IsVirtualOrVPN()
}

// matchesAny reports whether any of the lower-cased names contains any of
// the keywords.
func matchesAny(names, keywords []string) bool {
	for _, name := range names {
		if name == "" {
			continue
		}
		lower := strings.ToLower(name)
		for _, kw := range keywords {
			if strings.Contains(lower, kw) {
				return true
			}
		}
	}
	return false
}

// hasTapToken reports whether a name has TAP as a word or a word prefix
// followed by digits (tap0, TAP-Windows), the way OpenVPN and similar drivers
// name their adapters, without matching words that merely contain "tap".
func hasTapToken(names []string) bool {
	for _, name := range names {
		for _, field := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r >= 0x80)
		}) {
			if field == "tap" {
				return true
			}
			rest := strings.TrimPrefix(field, "tap")
			if rest != field && strings.Trim(rest, "0123456789") == "" {
				return true
			}
		}
	}
	return false
}

// SortAdapters orders adapters the way the list should show them, smallest
// key first and otherwise keeping the input order:
//
//  1. physical adapters before virtual and VPN ones;
//  2. connected with a usable IPv4, connected without one, disconnected;
//  3. within the physical tier Wi-Fi before Ethernet, within the virtual
//     tier VPN before other virtual adapters;
//  4. by name, so the order does not jump with the link speed.
func SortAdapters(list []Adapter) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.VirtualOrVPN != b.VirtualOrVPN {
			return !a.VirtualOrVPN
		}
		if sa, sb := adapterLinkState(a), adapterLinkState(b); sa != sb {
			return sa < sb
		}
		if ta, tb := adapterTypeRank(a), adapterTypeRank(b); ta != tb {
			return ta < tb
		}
		return a.Name < b.Name
	})
}

// adapterLinkState ranks how connected an adapter is: 0 up with a usable
// IPv4, 1 up without one, 2 down.
func adapterLinkState(a Adapter) int {
	switch {
	case !a.Up:
		return 2
	case a.HasUsableIPv4():
		return 0
	default:
		return 1
	}
}

// adapterTypeRank prefers Wi-Fi over Ethernet among physical adapters and
// VPN over other virtual adapters among virtual ones.
func adapterTypeRank(a Adapter) int {
	if a.VirtualOrVPN {
		if a.Category == CategoryVPN {
			return 0
		}
		return 1
	}
	if a.Category == CategoryWiFi {
		return 0
	}
	return 1
}

// FilterAdapters returns the adapters to show: all of them when
// includeVirtualVPN is set, otherwise only the physical ones, with the number
// hidden. Hiding everything leaves nothing to configure, so a machine whose
// adapters are all virtual keeps its full list; the caller sees that as the
// whole list coming back with a non-zero hiddenCount.
func FilterAdapters(list []Adapter, includeVirtualVPN bool) (visible []Adapter, hiddenCount int) {
	if includeVirtualVPN {
		return append([]Adapter(nil), list...), 0
	}
	visible = make([]Adapter, 0, len(list))
	for _, a := range list {
		if a.VirtualOrVPN {
			hiddenCount++
			continue
		}
		visible = append(visible, a)
	}
	if len(visible) == 0 && len(list) > 0 {
		return append([]Adapter(nil), list...), len(list)
	}
	return visible, hiddenCount
}
