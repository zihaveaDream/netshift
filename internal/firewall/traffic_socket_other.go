//go:build !windows

package firewall

import (
	"context"
	"errors"
)

func collectListenerSockets(ctx context.Context, _ []Adapter, _ error) ([]TrafficSocketObservation, error) {
	return collectTrafficSockets(ctx, false)
}

func collectTrafficSockets(ctx context.Context, _ bool) ([]TrafficSocketObservation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("端口与连接采集仅支持 Windows")
}

func listTrafficAdaptersImpl(ctx context.Context) ([]Adapter, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("网卡采集仅支持 Windows")
}

func recheckFlowImpl(ctx context.Context, f Flow) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.New("进程与端点复核仅支持 Windows")
}
