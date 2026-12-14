package netcfg

import "testing"

func BenchmarkAdapterClassification(b *testing.B) {
	ad := Adapter{Name: "以太网", Description: "PCIe Gigabit Ethernet", IfType: 6}
	driver := AdapterClassInfo{HasCharacteristics: true, Characteristics: ncfPhysical, ComponentID: "PCI"}
	b.ReportAllocs()
	for b.Loop() {
		if ClassifyAdapter(ad, driver) != CategoryEthernet {
			b.Fatal("以太网分类错误")
		}
	}
}

func BenchmarkAdapterFiltering(b *testing.B) {
	list := make([]Adapter, 32)
	for i := range list {
		list[i] = Adapter{Index: i + 1, VirtualOrVPN: i >= 8}
	}
	b.ReportAllocs()
	for b.Loop() {
		visible, hidden := FilterAdapters(list, false)
		if len(visible) != 8 || hidden != 24 {
			b.Fatal("可见网卡或隐藏网卡数量错误")
		}
	}
}
