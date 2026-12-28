//go:build windows

package netdiag

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"netshift/internal/pingfan"
)

func TestCheckConflictRejectsBadIP(t *testing.T) {
	r := CheckConflict("not-an-ip", nil, 300*time.Millisecond)
	if r.Err == nil {
		t.Error("expected error for invalid IP")
	}
}

func TestConflictProbeTiming(t *testing.T) {
	mac := net.HardwareAddr{0x02, 0xab, 0, 1, 2, 3}
	for _, tc := range []struct {
		name          string
		arpWait       time.Duration
		addr          net.HardwareAddr
		local, online bool
		method        string
		pings         int32
		wantTime      time.Duration
	}{
		{"slow-negative", 3 * time.Second, nil, false, false, "", 1, 3 * time.Second},
		{"quick-remote", 0, mac, false, false, "ARP", 0, 0},
		{"quick-self", 0, mac, true, true, "", 0, 0},
		{"slow-self", 2 * time.Second, mac, true, true, "", 1, 2 * time.Second},
		{"late-remote", 200 * time.Millisecond, mac, false, false, "ARP", 1, 200 * time.Millisecond},
		{"icmp-only", 0, nil, false, true, "ICMP", 1, time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls atomic.Int32
				arp := func(net.IP) net.HardwareAddr {
					time.Sleep(tc.arpWait)
					return tc.addr
				}
				ping := func(_ string, timeout time.Duration) pingfan.Result {
					calls.Add(1)
					time.Sleep(timeout)
					return pingfan.Result{Online: tc.online, RTT: 5 * time.Millisecond}
				}
				start := time.Now()
				r := checkConflict("192.0.2.99", map[string]bool{"02AB00010203": tc.local}, time.Second, arp, ping)
				elapsed := time.Since(start)
				// ARP 已判定后，推进虚拟时钟让在途 ICMP 结束，并检查没有重复探测。
				time.Sleep(2 * time.Second)
				synctest.Wait()
				t.Logf("虚拟耗时=%s ICMP次数=%d", elapsed, calls.Load())
				if elapsed != tc.wantTime || calls.Load() != tc.pings || r.Err != nil ||
					r.Occupied != (tc.method != "") || r.Method != tc.method ||
					(r.Method == "ARP" && r.MAC != "02-AB-00-01-02-03") ||
					(r.Method == "ICMP" && r.RTT != 5*time.Millisecond) {
					t.Errorf("result=%+v want method=%q elapsed=%s pings=%d", r, tc.method, tc.wantTime, tc.pings)
				}
			})
		})
	}
}

func TestProbeTCPDirectListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			_ = conn.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	res := ProbeTCP(context.Background(), "127.0.0.1", port, time.Second)
	if !res.OK {
		t.Fatalf("expected open port %d, got %+v", port, res)
	}
	bad := ProbeTCP(context.Background(), "127.0.0.1", 0, time.Second)
	if bad.OK {
		t.Error("port 0 should fail")
	}
}
