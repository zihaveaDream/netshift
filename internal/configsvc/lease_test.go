package configsvc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"netshift/internal/netcfg"
)

// leaseSample is adapterName in DHCP mode holding ips (and up).
func leaseSample(name string, up, dhcp bool, ips ...string) netcfg.Adapter {
	ad := liveAdapter(name, dhcp, ips, nil, nil, nil)
	ad.Up = up
	if len(ips) > 0 {
		ad.Masks = []string{"255.255.255.0"}
	}
	return ad
}

func TestWaitLeaseClassifiesTheOutcome(t *testing.T) {
	// A lease different from the released static address on the second sample.
	rb := &scriptedReadback{samples: []netcfg.Adapter{
		leaseSample("以太网", true, true, "192.168.1.10"), // the old static address, DHCP already on
		leaseSample("以太网", true, true, "192.168.1.33"),
	}}
	updates := 0
	res := WaitLease(context.Background(), "以太网", "192.168.1.10", rb.read,
		LeaseOptions{Interval: 5 * time.Millisecond, SameAfter: time.Hour, OnUpdate: func([]netcfg.Adapter) { updates++ }})
	if res.Status != LeaseVerified || !res.Switched || !res.Success() || !res.LeaseGood() || res.IP != "192.168.1.33" || res.Samples != 2 {
		t.Errorf("verified = %+v", res)
	}
	if updates != 1 {
		t.Errorf("updates = %d, want 1 (the old address with DHCP on)", updates)
	}
	if s := res.Summary(); s != "已切换为自动获取（已验证），已获取 IP：192.168.1.33" {
		t.Errorf("summary = %q", s)
	}

	// The same address handed back: seen released first (an empty sample),
	// then the same address again.
	rb = &scriptedReadback{samples: []netcfg.Adapter{
		leaseSample("以太网", true, true),
		leaseSample("以太网", true, true, "192.168.1.10"),
	}}
	res = WaitLease(context.Background(), "以太网", "192.168.1.10", rb.read, LeaseOptions{Interval: 5 * time.Millisecond, SameAfter: time.Hour})
	if res.Status != LeaseSameAddress || !res.Switched || !res.Success() || !res.LeaseGood() || res.IP != "192.168.1.10" {
		t.Errorf("same address after release = %+v", res)
	}
	if s := res.Summary(); s != "已切换为自动获取（已验证），重新取得与原静态地址相同的 IP：192.168.1.10" {
		t.Errorf("summary = %q", s)
	}
	// Without a release in between, the same address counts as a lease only
	// once SameAfter has passed: before that the wait keeps going.
	rb = &scriptedReadback{samples: []netcfg.Adapter{leaseSample("以太网", true, true, "192.168.1.10")}}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	res = WaitLease(ctx, "以太网", "192.168.1.10", rb.read, LeaseOptions{Interval: 5 * time.Millisecond, SameAfter: time.Hour})
	if res.Status != LeaseWaiting || !res.Switched || res.Samples < 2 {
		t.Errorf("same address, never released = %+v", res)
	}
	rb = &scriptedReadback{samples: []netcfg.Adapter{leaseSample("以太网", true, true, "192.168.1.10")}}
	res = WaitLease(context.Background(), "以太网", "192.168.1.10", rb.read, LeaseOptions{Interval: 5 * time.Millisecond, SameAfter: 20 * time.Millisecond})
	if res.Status != LeaseSameAddress || res.Samples < 3 || res.Elapsed < 20*time.Millisecond {
		t.Errorf("same address after SameAfter = %+v", res)
	}

	// Already automatic before the switch: any usable lease is a new one,
	// and the same address would be too.
	rb = &scriptedReadback{samples: []netcfg.Adapter{leaseSample("以太网", true, true, "192.168.1.10")}}
	res = WaitLease(context.Background(), "以太网", "", rb.read, LeaseOptions{Interval: 5 * time.Millisecond})
	if res.Status != LeaseVerified || res.IP != "192.168.1.10" {
		t.Errorf("already automatic = %+v", res)
	}

	// Only an APIPA address when the wait ends.
	rb = &scriptedReadback{samples: []netcfg.Adapter{leaseSample("以太网", true, true, "169.254.3.3")}}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel2()
	res = WaitLease(ctx2, "以太网", "", rb.read, LeaseOptions{Interval: 5 * time.Millisecond})
	if res.Status != LeaseAPIPA || !res.Switched || !res.Success() || res.LeaseGood() || res.IP != "" { // switched counts; the lease is reported apart
		t.Errorf("apipa = %+v", res)
	}
	if s := res.Summary(); !strings.HasPrefix(s, "已切换为自动获取（已验证），仅获取到自动专用地址（169.254.x.x）") {
		t.Errorf("summary = %q", s)
	}

	// No address at all when the wait ends: waiting.
	rb = &scriptedReadback{samples: []netcfg.Adapter{leaseSample("以太网", true, true)}}
	ctx3, cancel3 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel3()
	res = WaitLease(ctx3, "以太网", "", rb.read, LeaseOptions{Interval: 5 * time.Millisecond})
	if res.Status != LeaseWaiting || !res.Switched || !res.Success() || res.LeaseGood() || !strings.Contains(res.Summary(), "暂未获取到 IP（等待") {
		t.Errorf("waiting = %+v", res)
	}

	// The adapter goes down while waiting, DHCP on: switched, no lease possible.
	down := leaseSample("以太网", false, true)
	rb = &scriptedReadback{samples: []netcfg.Adapter{leaseSample("以太网", true, true), down}}
	res = WaitLease(context.Background(), "以太网", "", rb.read, LeaseOptions{Interval: 5 * time.Millisecond})
	if res.Status != LeaseDisconnected || !res.Switched || !res.Success() || res.LeaseGood() || res.Samples != 2 {
		t.Errorf("disconnected = %+v", res)
	}
	if s := res.Summary(); s != "已切换为自动获取（已验证），当前网卡未连接" {
		t.Errorf("summary = %q", s)
	}

	// Down and still static: not switched.
	staticDown := leaseSample("以太网", false, false, "192.168.1.10")
	rb = &scriptedReadback{samples: []netcfg.Adapter{staticDown}}
	res = WaitLease(context.Background(), "以太网", "", rb.read, LeaseOptions{Interval: 5 * time.Millisecond})
	if res.Status != LeaseNotSwitched || res.Switched || res.Success() {
		t.Errorf("static and down = %+v", res)
	}

	// Still static, up, when the wait ends: the write did not take.
	rb = &scriptedReadback{samples: []netcfg.Adapter{leaseSample("以太网", true, false, "192.168.1.10")}}
	ctx4, cancel4 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel4()
	res = WaitLease(ctx4, "以太网", "192.168.1.10", rb.read, LeaseOptions{Interval: 5 * time.Millisecond})
	if res.Status != LeaseNotSwitched || res.Switched || res.Success() || res.LeaseGood() {
		t.Errorf("not switched = %+v", res)
	}
	if s := res.Summary(); s != "未切换为自动获取：网卡仍报告为静态配置（192.168.1.10）" {
		t.Errorf("summary = %q", s)
	}

	// The adapter is missing from every sample: unknown.
	rb = &scriptedReadback{samples: []netcfg.Adapter{leaseSample("WLAN", true, true, "10.0.0.2")}}
	ctx5, cancel5 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel5()
	res = WaitLease(ctx5, "以太网", "", rb.read, LeaseOptions{Interval: 5 * time.Millisecond})
	if res.Status != LeaseUnknown || res.Switched || res.Success() || res.Seen {
		t.Errorf("missing = %+v", res)
	}
	if s := res.Summary(); s != "回读未知：网卡 [以太网] 未出现在网卡列表中" {
		t.Errorf("summary = %q", s)
	}
	// Every read failing: unknown, with the error.
	rb = &scriptedReadback{samples: []netcfg.Adapter{{Name: "x"}}, errs: []error{errors.New("down")}}
	ctx6, cancel6 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel6()
	res = WaitLease(ctx6, "以太网", "", rb.read, LeaseOptions{Interval: 5 * time.Millisecond})
	if res.Status != LeaseUnknown || res.Switched || res.Sampled || !strings.Contains(res.Summary(), "down") {
		t.Errorf("all failed = %+v", res)
	}

	// Status names.
	if LeaseVerified.String() != "已获取 IP" || LeaseSameAddress.String() != "重新取得相同地址" || LeaseAPIPA.String() != "仅自动专用地址" ||
		LeaseWaiting.String() != "暂未获取到 IP" || LeaseDisconnected.String() != "网卡未连接" || LeaseNotSwitched.String() != "未切换为自动获取" ||
		LeaseUnknown.String() != "回读未知" || LeaseCanceled.String() != "已取消" || LeaseNone.String() != "" {
		t.Error("lease status names changed")
	}
}

func TestWaitLeaseHonorsTheContext(t *testing.T) {
	// Cancelled before the first read (after the first delay): no sample.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rb := &scriptedReadback{samples: []netcfg.Adapter{leaseSample("以太网", true, true, "192.168.1.33")}}
	res := WaitLease(ctx, "以太网", "", rb.read, LeaseOptions{FirstDelay: 10 * time.Millisecond, Interval: 5 * time.Millisecond})
	if res.Status != LeaseCanceled || res.Switched || res.Samples != 0 || rb.calls != 0 || res.Summary() != "已取消" {
		t.Errorf("pre-cancelled = %+v calls=%d", res, rb.calls)
	}

	// The first delay is waited before the first read.
	t0 := time.Now()
	rb = &scriptedReadback{samples: []netcfg.Adapter{leaseSample("以太网", true, true, "192.168.1.33")}}
	res = WaitLease(context.Background(), "以太网", "", rb.read, LeaseOptions{FirstDelay: 30 * time.Millisecond, Interval: 5 * time.Millisecond})
	if res.Status != LeaseVerified || time.Since(t0) < 30*time.Millisecond || res.Elapsed < 30*time.Millisecond {
		t.Errorf("first delay = %+v", res)
	}

	// Cancelled while a read is in flight: the sample is kept for diagnosis,
	// never verified, and reaches no callback.
	entered, release := make(chan struct{}), make(chan struct{})
	ctx2, cancel2 := context.WithCancel(context.Background())
	updates := 0
	done := make(chan LeaseResult, 1)
	go func() {
		done <- WaitLease(ctx2, "以太网", "", func() ([]netcfg.Adapter, error) {
			close(entered)
			<-release
			return []netcfg.Adapter{leaseSample("以太网", true, true, "192.168.1.33")}, nil
		}, LeaseOptions{Interval: 5 * time.Millisecond, OnUpdate: func([]netcfg.Adapter) { updates++ }})
	}()
	<-entered
	cancel2()
	close(release)
	select {
	case res = <-done:
		if res.Status != LeaseCanceled || res.Switched || !res.Late || !res.Found || res.Success() || res.Showable() || updates != 0 {
			t.Errorf("cancelled during read = %+v updates=%d", res, updates)
		}
	case <-time.After(time.Second):
		t.Fatal("the wait did not return")
	}

	// A lease that comes back after the deadline: diagnosis, not verified.
	ctx3, cancel3 := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel3()
	entered2, release2 := make(chan struct{}), make(chan struct{})
	done2 := make(chan LeaseResult, 1)
	go func() {
		done2 <- WaitLease(ctx3, "以太网", "", func() ([]netcfg.Adapter, error) {
			close(entered2)
			<-release2
			return []netcfg.Adapter{leaseSample("以太网", true, true, "192.168.1.33")}, nil
		}, LeaseOptions{Interval: 5 * time.Millisecond})
	}()
	<-entered2
	time.Sleep(30 * time.Millisecond)
	close(release2)
	select {
	case res = <-done2:
		if res.Status != LeaseUnknown || res.Switched || !res.Late || res.Success() || res.Showable() || res.Summary() != "回读未知：读取在等待结束后才返回，不作判定" {
			t.Errorf("late lease = %+v", res)
		}
	case <-time.After(time.Second):
		t.Fatal("the wait did not return")
	}
	// A cancelled wait's good sample is not showable; a timed-out one's is.
	if (LeaseResult{Status: LeaseWaiting, Found: true}).Showable() != true || (LeaseResult{Status: LeaseDisconnected, Found: true}).Showable() != true {
		t.Error("an in-time final sample of a waiting or disconnected adapter is still the truth now")
	}
}
