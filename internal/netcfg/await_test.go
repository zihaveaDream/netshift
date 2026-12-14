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

	// Cancelled before the deadline: Canceled, not Timeout.
	ctx4, cancel4 := context.WithCancel(context.Background())
	cancel4()
	res = AwaitAdapterResult(ctx4, "以太网", 5*time.Millisecond,
		func() ([]Adapter, error) { return []Adapter{eth}, nil }, nil, nil)
	if res.Status != AwaitCanceled || res.Met || res.Samples != 1 || res.Status.String() != "canceled" {
		t.Errorf("canceled result = %+v", res)
	}
}
