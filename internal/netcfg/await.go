package netcfg

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// AwaitStatus is how an adapter wait ended.
type AwaitStatus int

const (
	AwaitMet      AwaitStatus = iota // pred accepted the adapter of the latest sample
	AwaitTimeout                     // the context hit its deadline first
	AwaitCanceled                    // the context was canceled before its deadline
)

// String names the status for logs.
func (s AwaitStatus) String() string {
	switch s {
	case AwaitMet:
		return "met"
	case AwaitCanceled:
		return "canceled"
	default:
		return "timeout"
	}
}

// AwaitResult is what awaitAdapterResult learned while waiting. List and
// Target are the freshest successful sample, for callers that show the
// state on a timeout; whether that sample is also the latest read, and
// whether it lists the adapter, is what Found and LatestOK say.
type AwaitResult struct {
	Status   AwaitStatus
	Met      bool      // Status == AwaitMet: a fresh sample satisfied pred
	List     []Adapter // the latest successful sample; nil when every read failed
	Target   Adapter   // the adapter as it was last seen in a successful sample
	Seen     bool      // Target was listed by some successful sample
	Found    bool      // the latest read succeeded and listed the adapter
	LatestOK bool      // the latest read succeeded
	Sampled  bool      // at least one read succeeded
	Late     bool      // the latest read came back after ctx ended: kept for diagnosis, not judged, not reported
	LastErr  error     // the latest read's error; nil when the latest read succeeded
	Samples  int       // reads taken
	Failed   int       // reads that failed
}

// awaitAdapterWith polls listFn until pred accepts the adapter named name, and
// calls onUpdate every time that adapter's state changes.
//
// Switching an adapter to DHCP or enabling it takes effect immediately, but the
// old address is released and the new one assigned a few seconds later, so the
// first sample is taken right away and then every interval. A missing adapter or
// a failing listFn does not abort the wait: the next sample retries. It returns
// the last successful sample and whether pred was met, so callers can report a
// timeout with the freshest state instead of nothing.
//
// pred is only ever shown the adapter as the latest successful sample lists
// it: a failed read or a list without the adapter says nothing about the state
// now, so an earlier sample is never judged again in their place. Callers that
// need to tell a stale sample from a fresh one use AwaitAdapterResult, which
// also says when the context ended before or during a read.
func awaitAdapterWith(ctx context.Context, name string, interval time.Duration, listFn func() ([]Adapter, error), pred func(Adapter) bool, onUpdate func([]Adapter, Adapter)) ([]Adapter, Adapter, bool) {
	res := AwaitAdapterResult(ctx, name, interval, listFn, pred, onUpdate)
	return res.List, res.Target, res.Met
}

// AwaitAdapterResult is awaitAdapterWith with everything the wait learned.
// It takes the list function as a parameter, so a caller can supply its own
// read (a scripted one in tests) and needs no platform entry of its own.
//
// The context is checked before and after every read: a context that is
// already done takes no sample at all, and one that ends while a read is in
// flight keeps that read for diagnosis (Late) without judging it or passing
// it to onUpdate, so a cancelled or expired wait never reports success nor
// sends a callback the caller has moved on from.
func AwaitAdapterResult(ctx context.Context, name string, interval time.Duration, listFn func() ([]Adapter, error), pred func(Adapter) bool, onUpdate func([]Adapter, Adapter)) AwaitResult {
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	var (
		res       AwaitResult
		lastPrint string
	)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			res.Status = awaitStatusOf(err)
			return res
		}
		list, err := listFn()
		res.Samples++
		res.LatestOK = err == nil
		res.LastErr = err
		res.Found = false
		if err == nil {
			res.Sampled = true
			res.List = list
			for _, ad := range list {
				if ad.Name != name {
					continue
				}
				res.Target, res.Seen, res.Found = ad, true, true
				break
			}
		} else {
			res.Failed++
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			// The read outlived the wait: keep the sample, judge nothing,
			// tell no one.
			res.Late = true
			res.Status = awaitStatusOf(ctxErr)
			return res
		}
		if res.Found {
			if pred != nil && pred(res.Target) {
				res.Status, res.Met = AwaitMet, true
				return res
			}
			if fp := adapterFingerprint(res.Target); fp != lastPrint {
				lastPrint = fp
				if onUpdate != nil {
					onUpdate(list, res.Target)
				}
			}
		}
		select {
		case <-ctx.Done():
			res.Status = awaitStatusOf(ctx.Err())
			return res
		case <-ticker.C:
			// 刷新周期和截止计时器同时到期时，select 可能先选中 ticker。
			// 首次读取始终执行；后续轮询临近截止时保留最后一个有效样本，
			// 避免在剩余时间不足以读取网卡时再启动一次系统查询。
			if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= min(interval/2, 20*time.Millisecond) {
				<-ctx.Done()
				res.Status = awaitStatusOf(ctx.Err())
				return res
			}
		}
	}
}

// awaitStatusOf names how a context ended.
func awaitStatusOf(err error) AwaitStatus {
	if err == context.DeadlineExceeded {
		return AwaitTimeout
	}
	return AwaitCanceled
}

// adapterFingerprint is the state a caller showing an adapter cares about; a
// change means the UI has something new to draw.
func adapterFingerprint(a Adapter) string {
	return fmt.Sprintf("%v|%v|%s|%s|%s|%s|%s", a.Up, a.DHCP, a.MAC,
		strings.Join(a.IPv4, ","), strings.Join(a.Masks, ","),
		strings.Join(a.Gateways, ","), strings.Join(a.DNS, ","))
}
