package netcfg

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestAwaitAdapterWithNeverJudgesStaleSample is the regression for the wait
// reusing its last successful sample: once the predicate becomes true, a
// failed read or a list without the adapter must not be answered with the
// earlier sample. Only a fresh sample that lists the adapter may satisfy
// the predicate; otherwise the wait ends by timeout.
func TestAwaitAdapterWithNeverJudgesStaleSample(t *testing.T) {
	cases := []struct {
		name  string
		listN func(n int) ([]Adapter, error)
	}{
		{"read fails after the first sample", func(n int) ([]Adapter, error) {
			if n == 1 {
				return []Adapter{{Name: "以太网", Up: true, DHCP: true}}, nil
			}
			return nil, errors.New("GetAdaptersAddresses failed")
		}},
		{"adapter missing from the fresh list", func(n int) ([]Adapter, error) {
			if n == 1 {
				return []Adapter{{Name: "以太网", Up: true, DHCP: true}}, nil
			}
			return []Adapter{{Name: "WLAN", Up: true, DHCP: true}}, nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			accept := false
			calls := 0
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
			defer cancel()
			list, ad, ok := awaitAdapterWith(ctx, "以太网", 5*time.Millisecond,
				func() ([]Adapter, error) {
					calls++
					out, err := tc.listN(calls)
					// From the second read on the predicate would be
					// satisfied, but no sample lists the adapter any more.
					if calls >= 2 {
						accept = true
					}
					return out, err
				},
				func(Adapter) bool { return accept }, nil)
			if ok {
				t.Errorf("the wait reported success on the stale sample %+v", ad)
			}
			if len(list) != 1 || ad.Name != "以太网" {
				t.Errorf("the freshest successful sample should still be returned, got %+v / %+v", list, ad)
			}
			if calls < 2 {
				t.Errorf("polled %d times, want at least 2", calls)
			}
		})
	}
}

func TestAwaitAvoidsPollOnDeadlineBoundary(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Millisecond)
	defer cancel()
	calls := 0
	result := AwaitAdapterResult(ctx, "eth", 45*time.Millisecond, func() ([]Adapter, error) {
		calls++
		return []Adapter{{Name: "eth", DHCP: true}}, nil
	}, func(Adapter) bool { return false }, nil)
	if calls != 1 || result.Status != AwaitTimeout || result.Late || !result.Found || !result.Target.DHCP {
		t.Fatalf("unexpected final read: calls=%d result=%+v", calls, result)
	}
}

// TestAwaitAdapterResultReportsSampleState checks the fields that tell a
// caller whether the sample it got back is the latest read, whether that
// read listed the adapter, and how the wait ended.
func TestAwaitAdapterResultReportsSampleState(t *testing.T) {
	eth := Adapter{Name: "以太网", Up: true, DHCP: true, IPv4: []string{"192.168.1.10"}, Masks: []string{"255.255.255.0"}}

	// Met on the first sample: everything fresh, one read.
	res := AwaitAdapterResult(context.Background(), "以太网", 5*time.Millisecond,
		func() ([]Adapter, error) { return []Adapter{eth}, nil },
		func(ad Adapter) bool { return ad.HasUsableIPv4() }, nil)
	if res.Status != AwaitMet || !res.Met || !res.Found || !res.LatestOK || !res.Sampled || !res.Seen {
		t.Errorf("met result = %+v", res)
	}
	if res.Samples != 1 || res.Failed != 0 || res.LastErr != nil || res.Target.CurrentIP() != "192.168.1.10" {
		t.Errorf("met result details = %+v", res)
	}
	if res.Status.String() != "met" {
		t.Errorf("Status.String() = %q", res.Status.String())
	}

	// Deadline with the adapter in every sample: fresh, not met.
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	res = AwaitAdapterResult(ctx, "以太网", 5*time.Millisecond,
		func() ([]Adapter, error) { return []Adapter{eth}, nil },
		func(ad Adapter) bool { return ad.UsableIPv4() == "10.0.0.1" }, nil)
	if res.Status != AwaitTimeout || res.Met || !res.Found || !res.LatestOK || res.LastErr != nil || res.Samples < 2 {
		t.Errorf("timeout result = %+v", res)
	}
	if res.Status.String() != "timeout" {
		t.Errorf("Status.String() = %q", res.Status.String())
	}

	// Deadline after the last read failed: the earlier sample is still
	// returned for display, but it is neither the latest read nor a find.
	reads := 0
	ctx2, cancel2 := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel2()
	res = AwaitAdapterResult(ctx2, "以太网", 5*time.Millisecond,
		func() ([]Adapter, error) {
			reads++
			if reads == 1 {
				return []Adapter{eth}, nil
			}
			return nil, errors.New("boom")
		}, nil, nil)
	if res.Status != AwaitTimeout || res.Found || res.LatestOK || !res.Sampled || !res.Seen || res.Failed < 1 {
		t.Errorf("stale result = %+v", res)
	}
	if res.LastErr == nil || res.LastErr.Error() != "boom" || len(res.List) != 1 || res.Target.Name != "以太网" {
		t.Errorf("stale result details = %+v", res)
	}

	// Every read failed: nothing to show, the error is there.
	ctx3, cancel3 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel3()
	res = AwaitAdapterResult(ctx3, "以太网", 5*time.Millisecond,
		func() ([]Adapter, error) { return nil, errors.New("down") }, nil, nil)
	if res.Status != AwaitTimeout || res.Sampled || res.Seen || res.Found || res.List != nil || res.Failed != res.Samples {
		t.Errorf("all-failed result = %+v", res)
	}

	// Cancelled before the wait starts: Canceled, not Timeout, and no read at
	// all (the wait was over before it began).
	ctx4, cancel4 := context.WithCancel(context.Background())
	cancel4()
	reads = 0
	res = AwaitAdapterResult(ctx4, "以太网", 5*time.Millisecond,
		func() ([]Adapter, error) { reads++; return []Adapter{eth}, nil }, nil, nil)
	if res.Status != AwaitCanceled || res.Met || res.Samples != 0 || reads != 0 || res.List != nil || res.Status.String() != "canceled" {
		t.Errorf("pre-cancelled result = %+v reads=%d", res, reads)
	}
	// Expired before the wait starts: Timeout, likewise without a read.
	ctx5, cancel5 := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel5()
	res = AwaitAdapterResult(ctx5, "以太网", 5*time.Millisecond,
		func() ([]Adapter, error) { reads++; return []Adapter{eth}, nil }, nil, nil)
	if res.Status != AwaitTimeout || res.Samples != 0 || reads != 0 || res.Status.String() != "timeout" {
		t.Errorf("pre-expired result = %+v reads=%d", res, reads)
	}
}

// TestAwaitAdapterResultChecksContextAroundReads is the regression for a
// wait that could still accept a sample, or pass one to onUpdate, after its
// context ended: a read that straddles a cancel or a deadline is kept for
// diagnosis (Late) and judged by nobody.
func TestAwaitAdapterResultChecksContextAroundReads(t *testing.T) {
	eth := Adapter{Name: "以太网", Up: true, DHCP: true, IPv4: []string{"192.168.1.10"}}
	met := func(ad Adapter) bool { return ad.HasUsableIPv4() }

	// Cancelled while the read is in flight: the sample is recorded (List,
	// Target, Found), Late is set, pred is not consulted and onUpdate is not
	// called.
	ctx, cancel := context.WithCancel(context.Background())
	entered, release := make(chan struct{}), make(chan struct{})
	predCalls, updates := 0, 0
	Done := make(chan AwaitResult, 1)
	go func() {
		Done <- AwaitAdapterResult(ctx, "以太网", 5*time.Millisecond, func() ([]Adapter, error) {
			close(entered)
			<-release
			return []Adapter{eth}, nil
		}, func(ad Adapter) bool { predCalls++; return met(ad) }, func([]Adapter, Adapter) { updates++ })
	}()
	<-entered
	cancel()
	close(release)
	select {
	case res := <-Done:
		if res.Status != AwaitCanceled || res.Met || !res.Late || res.Samples != 1 || !res.Found || !res.LatestOK ||
			res.Target.Name != "以太网" || len(res.List) != 1 || predCalls != 0 || updates != 0 {
			t.Errorf("cancelled during read = %+v pred=%d updates=%d", res, predCalls, updates)
		}
	case <-time.After(time.Second):
		t.Fatal("the wait did not return once the read was released")
	}

	// The deadline passes during the read: the same, as Timeout.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel2()
	entered2, release2 := make(chan struct{}), make(chan struct{})
	Done2 := make(chan AwaitResult, 1)
	go func() {
		Done2 <- AwaitAdapterResult(ctx2, "以太网", 5*time.Millisecond, func() ([]Adapter, error) {
			close(entered2)
			<-release2
			return []Adapter{eth}, nil
		}, func(ad Adapter) bool { predCalls++; return met(ad) }, func([]Adapter, Adapter) { updates++ })
	}()
	<-entered2
	time.Sleep(30 * time.Millisecond)
	close(release2)
	select {
	case res := <-Done2:
		if res.Status != AwaitTimeout || res.Met || !res.Late || res.Samples != 1 || !res.Found || predCalls != 0 || updates != 0 {
			t.Errorf("deadline during read = %+v pred=%d updates=%d", res, predCalls, updates)
		}
	case <-time.After(time.Second):
		t.Fatal("the wait did not return once the read was released")
	}

	// A read that finishes in time is judged and reported as before.
	ctx3, cancel3 := context.WithTimeout(context.Background(), time.Second)
	defer cancel3()
	res := AwaitAdapterResult(ctx3, "以太网", 5*time.Millisecond,
		func() ([]Adapter, error) { return []Adapter{eth}, nil }, func(ad Adapter) bool { predCalls++; return met(ad) }, func([]Adapter, Adapter) { updates++ })
	if res.Status != AwaitMet || !res.Met || res.Late || predCalls != 1 || updates != 0 {
		t.Errorf("in-time read = %+v pred=%d updates=%d", res, predCalls, updates)
	}
}
