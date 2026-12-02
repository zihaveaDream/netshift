package netcfg

import "testing"

// physicalNIC is the registry entry of a real PCI/USB network card: NCF_PHYSICAL
// plus NCF_HAS_UI (0x80), the 0x84 a Chinese Windows reports for Intel, Realtek
// and ASIX adapters alike.
var physicalNIC = AdapterClassInfo{HasCharacteristics: true, Characteristics: 0x84, ComponentID: `PCI\VEN_8086&DEV_43F0`}

func TestClassifyAdapter(t *testing.T) {
	cases := []struct {
		name string
		a    Adapter
		info AdapterClassInfo
		want AdapterCategory
	}{
		// Physical hardware.
		{"Wi-Fi", Adapter{Name: "WLAN", Description: "Intel(R) Wi-Fi 6 AX201 160MHz", IfType: 71}, physicalNIC, CategoryWiFi},
		{"Ethernet", Adapter{Name: "以太网", Description: "Realtek PCIe GbE Family Controller", IfType: 6}, physicalNIC, CategoryEthernet},
		{"USB Ethernet with NCF_PHYSICAL only", Adapter{Name: "以太网 2", Description: "ASIX AX88179 USB 3.0 to Gigabit Ethernet Adapter", IfType: 6},
			AdapterClassInfo{HasCharacteristics: true, Characteristics: 0x4, ComponentID: `USB\VID_0B95&PID_1790`}, CategoryEthernet},

		// A VM's own NIC is hardware to its guest: nothing virtual about it.
		{"VM Intel PRO/1000", Adapter{Name: "以太网", Description: "Intel(R) PRO/1000 MT Network Connection", IfType: 6}, physicalNIC, CategoryEthernet},
		{"vmxnet3", Adapter{Name: "以太网", Description: "vmxnet3 Ethernet Adapter", IfType: 6}, physicalNIC, CategoryEthernet},
		{"Red Hat VirtIO", Adapter{Name: "以太网", Description: "Red Hat VirtIO Ethernet Adapter", IfType: 6}, physicalNIC, CategoryEthernet},
		{"Hyper-V guest adapter", Adapter{Name: "以太网", Description: "Microsoft Hyper-V Network Adapter", IfType: 6}, physicalNIC, CategoryEthernet},

		// Hypervisor host adapters.
		{"VMware VMnet1", Adapter{Name: "VMware Network Adapter VMnet1", Description: "VMware Virtual Ethernet Adapter for VMnet1", IfType: 6},
			AdapterClassInfo{HasCharacteristics: true, Characteristics: 0x81, ComponentID: "*VMnetAdapter1"}, CategoryVirtual},
		{"VMware VMnet8", Adapter{Name: "VMware Network Adapter VMnet8", Description: "VMware Virtual Ethernet Adapter for VMnet8", IfType: 6},
			AdapterClassInfo{HasCharacteristics: true, Characteristics: 0x81, ComponentID: "*VMnetAdapter8"}, CategoryVirtual},
		{"VirtualBox Host-Only", Adapter{Name: "VirtualBox Host-Only Network", Description: "VirtualBox Host-Only Ethernet Adapter", IfType: 6}, physicalNIC, CategoryVirtual},
		{"Hyper-V vEthernet", Adapter{Name: "vEthernet (Default Switch)", Description: "Hyper-V Virtual Ethernet Adapter", IfType: 6}, physicalNIC, CategoryVirtual},
		{"WSL", Adapter{Name: "vEthernet (WSL (Hyper-V firewall))", Description: "Hyper-V Virtual Ethernet Adapter #2", IfType: 6}, physicalNIC, CategoryVirtual},
		{"Docker", Adapter{Name: "vEthernet (DockerNAT)", Description: "Hyper-V Virtual Ethernet Adapter #3", IfType: 6}, physicalNIC, CategoryVirtual},
		{"IF_TYPE_PROP_VIRTUAL", Adapter{Name: "odd", Description: "odd", IfType: 53}, AdapterClassInfo{}, CategoryVirtual},

		// VPN drivers that report IfType 6: the name wins over the registry.
		{"WireGuard", Adapter{Name: "WireGuard", Description: "WireGuard Tunnel", IfType: 6}, physicalNIC, CategoryVPN},
		{"Wintun by component id", Adapter{Name: "Mihomo", Description: "Meta Tunnel", IfType: 6},
			AdapterClassInfo{HasCharacteristics: true, Characteristics: 0x84, ComponentID: "wintun"}, CategoryVPN},
		{"OpenVPN TAP", Adapter{Name: "OpenVPN TAP-Windows6", Description: "TAP-Windows Adapter V9", IfType: 6}, physicalNIC, CategoryVPN},
		{"sing-box", Adapter{Name: "sing-box", Description: "Wintun Userspace Tunnel", IfType: 6}, physicalNIC, CategoryVPN},
		{"EasyConnect", Adapter{Name: "EasyConnect", Description: "Sangfor SSL VPN CS Support System VNIC", IfType: 6}, physicalNIC, CategoryVPN},
		{"Tailscale", Adapter{Name: "Tailscale", Description: "Tailscale Tunnel", IfType: 6}, physicalNIC, CategoryVPN},
		{"WAN Miniport (SSTP)", Adapter{Name: "WAN Miniport (SSTP)", Description: "WAN Miniport (SSTP)", IfType: 131},
			AdapterClassInfo{HasCharacteristics: true, Characteristics: 0x29, ComponentID: "ms_sstpminiport"}, CategoryVPN},
		{"tunnel IfType", Adapter{Name: "Tunnel", Description: "Microsoft Tunnel", IfType: 131}, AdapterClassInfo{}, CategoryVPN},
		{"PPP IfType", Adapter{Name: "宽带连接", Description: "WAN Miniport (PPPOE)", IfType: 23}, AdapterClassInfo{}, CategoryVPN},

		// Virtual by name or by the registry alone.
		{"Wi-Fi Direct Virtual", Adapter{Name: "本地连接* 3", Description: "Microsoft Wi-Fi Direct Virtual Adapter #3", IfType: 71},
			AdapterClassInfo{HasCharacteristics: true, Characteristics: 0x9, ComponentID: `{5d624f94-8850-40c3-a3fa-a4fd2080baf3}\vwifimp_wfd`}, CategoryVirtual},
		{"Bluetooth PAN", Adapter{Name: "蓝牙网络连接", Description: "Bluetooth Device (Personal Area Network)", IfType: 6},
			AdapterClassInfo{HasCharacteristics: true, Characteristics: 0x1, ComponentID: `BTH\MS_BTHPAN`}, CategoryVirtual},
		{"Kernel Debug", Adapter{Name: "kdnic", Description: "Microsoft Kernel Debug Network Adapter", IfType: 6},
			AdapterClassInfo{HasCharacteristics: true, Characteristics: 0x9, ComponentID: `root\kdnic`}, CategoryVirtual},
		{"NCF_VIRTUAL next to NCF_PHYSICAL", Adapter{Name: "以太网 4", Description: "Some Filter Adapter", IfType: 6},
			AdapterClassInfo{HasCharacteristics: true, Characteristics: 0x85, ComponentID: "ms_ndiscap"}, CategoryVirtual},
		{"no NCF_PHYSICAL", Adapter{Name: "以太网 3", Description: "Some Odd Adapter", IfType: 6},
			AdapterClassInfo{HasCharacteristics: true, Characteristics: 0x28, ComponentID: ""}, CategoryVirtual},
		{"Chinese Bluetooth name", Adapter{Name: "蓝牙网络连接 2", Description: "Anything", IfType: 6}, AdapterClassInfo{}, CategoryVirtual},
		{"npcap loopback", Adapter{Name: "Npcap Loopback Adapter", Description: "Npcap Loopback Adapter", IfType: 6}, AdapterClassInfo{}, CategoryVirtual},

		// TAP as a word or a word prefix counts, "tap" inside a word does not.
		{"tap token", Adapter{Name: "本地连接 4", Description: "TAP Adapter", IfType: 6}, AdapterClassInfo{}, CategoryVirtual},
		{"tap0 token", Adapter{Name: "tap0", Description: "Ethernet Adapter", IfType: 6}, AdapterClassInfo{}, CategoryVirtual},
		{"no tap inside a word", Adapter{Name: "以太网 5", Description: "NetTAP Adapter", IfType: 6}, physicalNIC, CategoryEthernet},
		{"staples is not a tap", Adapter{Name: "以太网 6", Description: "Staples Adapter", IfType: 6}, physicalNIC, CategoryEthernet},

		// Without a registry entry the IfType decides.
		{"no registry, IfType 71", Adapter{Name: "WLAN", Description: "Intel Wi-Fi", IfType: 71}, AdapterClassInfo{}, CategoryWiFi},
		{"no registry, IfType 6", Adapter{Name: "以太网", Description: "Intel Ethernet", IfType: 6}, AdapterClassInfo{}, CategoryEthernet},
	}
	for _, tc := range cases {
		if got := ClassifyAdapter(tc.a, tc.info); got != tc.want {
			t.Errorf("%s: ClassifyAdapter = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestApplyClassificationSetsBothFields(t *testing.T) {
	a := Adapter{Name: "VMware Network Adapter VMnet8", Description: "VMware Virtual Ethernet Adapter for VMnet8", IfType: 6}
	a.ApplyClassification(AdapterClassInfo{HasCharacteristics: true, Characteristics: 0x81, ComponentID: "*VMnetAdapter8"})
	if a.Category != CategoryVirtual || !a.VirtualOrVPN || !a.IsVirtualOrVPN() || a.IsPhysical() || a.IsWiFi() {
		t.Errorf("virtual adapter = %+v", a)
	}
	a = Adapter{Name: "WLAN", IfType: 71}
	a.ApplyClassification(physicalNIC)
	if a.Category != CategoryWiFi || a.VirtualOrVPN || !a.IsPhysical() || !a.IsWiFi() {
		t.Errorf("Wi-Fi adapter = %+v", a)
	}
	a = Adapter{Name: "WireGuard", IfType: 6}
	a.ApplyClassification(physicalNIC)
	if a.Category != CategoryVPN || !a.VirtualOrVPN || !a.IsVirtualOrVPN() {
		t.Errorf("VPN adapter = %+v", a)
	}
}

func TestAdapterTypeLabel(t *testing.T) {
	cases := []struct {
		a    Adapter
		want string
	}{
		{Adapter{Category: CategoryWiFi}, "Wi-Fi"},
		{Adapter{Category: CategoryEthernet, IfType: 6}, "以太网"},
		{Adapter{Category: CategoryVPN}, "VPN / 隧道"},
		{Adapter{Category: CategoryVirtual, IfType: 6}, "虚拟网卡"},
		// Adapters built without ClassifyAdapter (zero category) still read right.
		{Adapter{IfType: 71}, "Wi-Fi"},
		{Adapter{IfType: 6}, "以太网"},
		{Adapter{IfType: 24}, "网络适配器"},
	}
	for _, tc := range cases {
		if got := tc.a.TypeLabel(); got != tc.want {
			t.Errorf("TypeLabel(%+v) = %q, want %q", tc.a, got, tc.want)
		}
	}
	if s := CategoryVirtual.String(); s != "Virtual" {
		t.Errorf("CategoryVirtual.String() = %q", s)
	}
}

func TestSortAdapters(t *testing.T) {
	physical := func(name string, up bool, ips ...string) Adapter {
		return Adapter{Name: name, Up: up, IPv4: ips, IfType: 6, Category: CategoryEthernet}
	}
	wifi := func(name string, up bool, ips ...string) Adapter {
		return Adapter{Name: name, Up: up, IPv4: ips, IfType: 71, Category: CategoryWiFi}
	}
	virtual := func(name string, up bool, ips ...string) Adapter {
		return Adapter{Name: name, Up: up, IPv4: ips, IfType: 6, Category: CategoryVirtual, VirtualOrVPN: true}
	}
	vpn := func(name string, up bool, ips ...string) Adapter {
		return Adapter{Name: name, Up: up, IPv4: ips, IfType: 6, Category: CategoryVPN, VirtualOrVPN: true}
	}
	list := []Adapter{
		virtual("VMnet1", false),
		physical("以太网 3", false, "10.0.0.9"),
		vpn("OpenVPN", true),                      // up, no usable IP
		physical("B-eth", true, "192.168.2.20"),  // same tier and state as 以太网: name decides
		wifi("WLAN 2", false),                     // disconnected Wi-Fi
		virtual("VMnet8", true, "192.168.2.1"),   // up with IP: before a VPN up without one
		vpn("WireGuard", true, "10.9.0.2"),
		physical("以太网", true, "192.168.1.10"),
		physical("A-eth", true, "192.168.3.20"),
		physical("以太网 2", true, "169.254.5.5"), // up, APIPA only: no usable IPv4
		wifi("WLAN", true, "10.191.97.123"),
	}
	SortAdapters(list)
	want := []string{"WLAN", "A-eth", "B-eth", "以太网", "以太网 2", "WLAN 2", "以太网 3", "WireGuard", "VMnet8", "OpenVPN", "VMnet1"}
	if len(list) != len(want) {
		t.Fatalf("sorted %d adapters, want %d", len(list), len(want))
	}
	for i, name := range want {
		if list[i].Name != name {
			t.Errorf("position %d = %s, want %s (full order: %s)", i, list[i].Name, name, namesOf(list))
		}
	}

	// Sorting is stable: adapters with equal keys keep their input order.
	again := []Adapter{physical("x", true, "1.1.1.1"), physical("x", true, "1.1.1.2")}
	SortAdapters(again)
	if again[0].IPv4[0] != "1.1.1.1" {
		t.Error("equal adapters were reordered")
	}
}

func namesOf(list []Adapter) string {
	out := ""
	for i, a := range list {
		if i > 0 {
			out += " > "
		}
		out += a.Name
	}
	return out
}

func TestFilterAdapters(t *testing.T) {
	list := []Adapter{
		{Name: "WLAN", Category: CategoryWiFi},
		{Name: "以太网", Category: CategoryEthernet},
		{Name: "VMnet8", Category: CategoryVirtual, VirtualOrVPN: true},
		{Name: "WireGuard", Category: CategoryVPN, VirtualOrVPN: true},
	}
	visible, hidden := FilterAdapters(list, true)
	if len(visible) != 4 || hidden != 0 {
		t.Errorf("include = %d visible, %d hidden; want 4, 0", len(visible), hidden)
	}
	visible, hidden = FilterAdapters(list, false)
	if len(visible) != 2 || hidden != 2 || visible[0].Name != "WLAN" || visible[1].Name != "以太网" {
		t.Errorf("hide = %s, %d hidden; want WLAN, 以太网 and 2 hidden", namesOf(visible), hidden)
	}
	// The returned slices are copies: hiding must not let the caller truncate
	// the full list.
	if len(list) != 4 {
		t.Errorf("input list changed: %d", len(list))
	}

	// Only virtual adapters: the list stays usable and says so through the count.
	allVirtual := []Adapter{
		{Name: "VMnet8", Category: CategoryVirtual, VirtualOrVPN: true},
		{Name: "WireGuard", Category: CategoryVPN, VirtualOrVPN: true},
	}
	visible, hidden = FilterAdapters(allVirtual, false)
	if len(visible) != 2 || hidden != 2 || visible[0].Name != "VMnet8" {
		t.Errorf("all-virtual fallback = %s, %d hidden; want both kept and 2 hidden", namesOf(visible), hidden)
	}

	visible, hidden = FilterAdapters(nil, false)
	if len(visible) != 0 || hidden != 0 {
		t.Errorf("empty list = %d visible, %d hidden", len(visible), hidden)
	}
}
