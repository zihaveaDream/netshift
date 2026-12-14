package subnet

import (
	"net/netip"
	"testing"
)

func TestSiblingMergeAlignment(t *testing.T) {
	for prefix := 1; prefix <= 32; prefix++ {
		width := uint64(1) << (32 - prefix)
		for index := uint64(0); index < 4 && index+1 < uint64(1)<<prefix; index++ {
			a, err := ComputePrefix(FormatIPv4(uint32(index*width)), prefix)
			if err != nil {
				t.Fatal(err)
			}
			b, err := ComputePrefix(FormatIPv4(uint32((index+1)*width)), prefix)
			if err != nil {
				t.Fatal(err)
			}
			for _, pair := range [][2]Info{{a, b}, {b, a}} {
				r := Compare(pair[0], pair[1])
				m, err := MergeAdjacent(pair[0], pair[1])
				want := index%2 == 0
				if !r.Adjacent || r.CanMerge != want || (err == nil) != want || (want && (m.Network != a.Network || m.Broadcast != b.Broadcast || m.Prefix != prefix-1)) {
					t.Fatalf("%s/%d 和 %s/%d: %+v, 合并结果 %+v, err=%v", a.Network, prefix, b.Network, prefix, r, m, err)
				}
			}
		}
	}
}

func TestSubnetRejectsAmbiguousSuffix(t *testing.T) {
	for _, s := range []string{"192.0.2.5//24", "192.0.2.5/+24", "192.0.2.5/-0", "192.0.2.5//255.255.255.0"} {
		if _, _, err := ParseCalcInput(s, 24); err == nil {
			t.Errorf("计算器接受 %q", s)
		}
		if _, err := ParseTarget(s); err == nil {
			t.Errorf("网段比较接受 %q", s)
		}
	}
}

func TestSubnetRangeExactCoverage(t *testing.T) {
	for _, p := range [][2]uint32{{0, ^uint32(0)}, {1, ^uint32(0) - 1}, {0, 0}, {0xfffffffe, 0xffffffff}, {0xffffffff, 0xffffffff}, {0x7ffffffe, 0x80000001}} {
		list, err := RangeToCIDR(FormatIPv4(p[0]), FormatIPv4(p[1]), 64)
		if err != nil {
			t.Fatal(err)
		}
		cursor := uint64(p[0])
		for _, s := range list {
			prefix, err := netip.ParsePrefix(s)
			if err != nil || prefix != prefix.Masked() || prefix.Addr().String() != FormatIPv4(uint32(cursor)) {
				t.Fatalf("有重叠或遗漏：%v", list)
			}
			cursor += uint64(1) << (32 - prefix.Bits())
		}
		if cursor != uint64(p[1])+1 {
			t.Fatalf("范围结束位置错误：%v", list)
		}
	}
}
