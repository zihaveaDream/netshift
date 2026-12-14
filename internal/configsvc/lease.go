package configsvc

import (
	"context"
	"fmt"
	"time"

	"netshift/internal/netcfg"
)

// LeaseStatus is the outcome of waiting for a DHCP lease after a switch to
// automatic addressing. The switch itself is read back separately: Switched
// says whether a fresh, in-time sample showed the adapter in DHCP mode, and
// is what counts as the configuration's success; the lease depends on the
// network and is reported on its own.
type LeaseStatus int

const (
	LeaseNone         LeaseStatus = iota // not a DHCP target
	LeaseVerified                        // a usable address other than the released static one
	LeaseSameAddress                     // DHCP handed back the address the adapter had as static
	LeaseAPIPA                           // only an automatic private address (169.254.x.x): no server answered
	LeaseWaiting                         // no usable address when the wait ended
	LeaseDisconnected                    // the adapter went down while waiting
	LeaseNotSwitched                     // the adapter still reports static addressing: the write did not take
	LeaseUnknown                         // no fresh, in-time sample of the adapter
	LeaseCanceled                        // the wait was cancelled
)

// String names the status the way the status bar shows it.
func (s LeaseStatus) String() string {
	switch s {
	case LeaseVerified:
		return "已获取 IP"
	case LeaseSameAddress:
		return "重新取得相同地址"
	case LeaseAPIPA:
		return "仅自动专用地址"
	case LeaseWaiting:
		return "暂未获取到 IP"
	case LeaseDisconnected:
		return "网卡未连接"
	case LeaseNotSwitched:
		return "未切换为自动获取"
	case LeaseUnknown:
		return "回读未知"
	case LeaseCanceled:
		return "已取消"
	default:
		return ""
	}
}

// LeaseResult is what WaitLease learned. Adapter and List are the latest
// successful sample; Found, LatestOK and Late say whether it is also a
// fresh, in-time picture of the adapter.
type LeaseResult struct {
	Status      LeaseStatus
	Switched    bool             // a fresh, in-time sample showed DHCP on: the configuration took
	AdapterName string           // the adapter the wait followed
	Adapter     netcfg.Adapter   // zero when no sample ever listed it
	List        []netcfg.Adapter // the latest successful sample, for a refresh
	IP          string           // the lease address, when there is a usable one
	PrevStatic  string           // the address the switch released, "" when the adapter was already automatic
	Seen        bool             // some sample listed the adapter
	Found       bool             // the latest read succeeded and listed the adapter
	LatestOK    bool             // the latest read succeeded
	Sampled     bool             // at least one read succeeded
	Late        bool             // the latest read came back after ctx ended
	ReadErr     error            // the latest read's error
	Samples     int
	Elapsed     time.Duration
	Replaced    bool // a read listed an adapter with the target's name but not its identity: never a verdict
	Superseded  bool // set by the caller: a newer operation owns the status bar and the log
}

// Success reports whether the configuration counts as applied: the switch
// to automatic addressing was read back on a fresh, in-time sample. The
// lease is reported beside it, not folded into it.
func (r LeaseResult) Success() bool { return r.Switched }

// LeaseGood reports whether a usable lease is in hand.
func (r LeaseResult) LeaseGood() bool {
	return r.Status == LeaseVerified || r.Status == LeaseSameAddress
}

// HasLease reports whether the final sample shows the adapter in DHCP mode
// holding a usable address: what the DHCP history records.
func (r LeaseResult) HasLease() bool { return r.Switched && r.Adapter.HasUsableIPv4() }

// Showable reports whether the final sample is a timely, valid picture of
// the adapter the UI may show (see Result.Showable).
func (r LeaseResult) Showable() bool {
	return r.Found && !r.Late && r.Status != LeaseCanceled
}

// Summary renders the outcome in one line, for the status bar.
func (r LeaseResult) Summary() string {
	switch r.Status {
	case LeaseCanceled:
		if r.ReadErr != nil {
			return "已取消；读取失败：" + errText(r.ReadErr)
		}
		return "已取消"
	case LeaseUnknown:
		if r.Replaced {
			return "回读未知：网卡 [" + r.AdapterName + "] 身份已变化（名称相同但 GUID 不同），未采用其结果"
		}
		return "回读未知：" + r.unknownWhy()
	case LeaseNotSwitched:
		return "未切换为自动获取：网卡仍报告为静态配置" + r.currentIP()
	}
	s := "已切换为自动获取（已验证）"
	switch r.Status {
	case LeaseVerified:
		s += "，已获取 IP：" + r.IP
	case LeaseSameAddress:
		s += "，重新取得与原静态地址相同的 IP：" + r.IP
	case LeaseAPIPA:
		s += "，仅获取到自动专用地址（169.254.x.x），请检查 DHCP 服务或稍后点击「刷新数据」"
	case LeaseWaiting:
		s += fmt.Sprintf("，暂未获取到 IP（等待 %.1f 秒），请检查网络或稍后点击「刷新数据」", r.Elapsed.Seconds())
	case LeaseDisconnected:
		s += "，当前网卡未连接"
	}
	return s
}

func (r LeaseResult) unknownWhy() string {
	switch {
	case r.Samples == 0:
		return "等待已结束，未读取网卡列表"
	case !r.Sampled:
		return "读取网卡列表失败（" + errText(r.ReadErr) + "）"
	case r.Late:
		return "读取在等待结束后才返回，不作判定"
	case !r.LatestOK:
		return "最新读取失败（" + errText(r.ReadErr) + "），仅有旧样本"
	case !r.Seen:
		return "网卡 [" + r.AdapterName + "] 未出现在网卡列表中"
	default:
		return "网卡 [" + r.AdapterName + "] 不在最新列表中"
	}
}

func (r LeaseResult) currentIP() string {
	if ip := r.Adapter.CurrentIP(); ip != "" {
		return "（" + ip + "）"
	}
	return ""
}

// LeaseOptions tunes WaitLease.
type LeaseOptions struct {
	Interval   time.Duration          // between reads; 0 means 250ms
	FirstDelay time.Duration          // before the first read: the switch takes a moment to show
	SameAfter  time.Duration          // how long into the wait the released static address counts as a fresh lease when it comes back
	Now        func() time.Time       // the clock Elapsed is measured with
	OnUpdate   func([]netcfg.Adapter) // called from the waiting goroutine on each in-time change of the adapter's state
}

// WaitLease follows adapterName after a switch to automatic addressing until
// a lease is in, the adapter goes down, ctx ends or the reads stop showing
// the adapter. prevStaticIP is the address the adapter had as a static one
// ("" when it was already automatic): the first samples may still list it
// with DHCP on, so it counts as a lease only once it was seen released, or
// after SameAfter. The switch itself (DHCP on) is read from the final
// in-time sample and is what Success means; the lease is classified apart.
func WaitLease(ctx context.Context, adapterName, prevStaticIP string, readback func() ([]netcfg.Adapter, error), opts LeaseOptions) LeaseResult {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	start := now()
	if opts.FirstDelay > 0 {
		select {
		case <-ctx.Done():
		case <-time.After(opts.FirstDelay):
		}
	}
	var (
		sawCleared bool
		waitStart  = now()
	)
	pred := func(ad netcfg.Adapter) bool {
		if !ad.Up {
			// The cable was pulled while waiting: stop instead of polling on.
			return true
		}
		if !ad.DHCP || !ad.HasUsableIPv4() {
			sawCleared = true
			return false
		}
		if ip := ad.UsableIPv4(); prevStaticIP == "" || ip != prevStaticIP {
			return true
		}
		// Still the address the adapter had as a static one: a lease once it
		// was released at some point, or once it is clear DHCP handed the same
		// one back.
		return sawCleared || now().Sub(waitStart) >= opts.SameAfter
	}
	onUpdate := func(list []netcfg.Adapter, _ netcfg.Adapter) {
		if opts.OnUpdate != nil {
			opts.OnUpdate(list)
		}
	}
	aw := netcfg.AwaitAdapterResult(ctx, adapterName, opts.Interval, readback, pred, onUpdate)
	res := LeaseResult{
		AdapterName: adapterName,
		PrevStatic:  prevStaticIP,
		List:        aw.List,
		Seen:        aw.Seen,
		Found:       aw.Found,
		LatestOK:    aw.LatestOK,
		Sampled:     aw.Sampled,
		Late:        aw.Late,
		ReadErr:     aw.LastErr,
		Samples:     aw.Samples,
		Elapsed:     now().Sub(start),
	}
	if aw.Seen {
		res.Adapter = aw.Target
	}
	res.Status, res.Switched = leaseStatusOf(aw, prevStaticIP)
	if res.Switched && res.Adapter.HasUsableIPv4() {
		res.IP = res.Adapter.UsableIPv4()
	}
	return res
}

// leaseStatusOf classifies how the wait ended and what the final in-time
// sample shows. A late sample is diagnosis only: it never makes a switch
// verified or a lease in.
func leaseStatusOf(aw netcfg.AwaitResult, prevStatic string) (LeaseStatus, bool) {
	if aw.Status == netcfg.AwaitCanceled {
		return LeaseCanceled, false
	}
	if aw.Late {
		// Came back after the deadline: nothing is verified.
		return LeaseUnknown, false
	}
	if !aw.Found {
		return LeaseUnknown, false
	}
	ad := aw.Target
	if !ad.DHCP {
		return LeaseNotSwitched, false
	}
	switched := true
	switch {
	case !ad.Up:
		return LeaseDisconnected, switched
	case aw.Status == netcfg.AwaitMet && ad.HasUsableIPv4():
		if prevStatic != "" && ad.UsableIPv4() == prevStatic {
			return LeaseSameAddress, switched
		}
		return LeaseVerified, switched
	case netcfg.IsAPIPA(ad.CurrentIP()):
		return LeaseAPIPA, switched
	default:
		return LeaseWaiting, switched
	}
}
