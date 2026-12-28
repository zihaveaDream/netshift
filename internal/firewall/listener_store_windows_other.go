//go:build windows && !amd64

package firewall

import (
	"context"
	"errors"
)

func nativeListenerRules(context.Context) ([]Rule, error) {
	return nil, errors.New("当前架构使用 WMI 读取入站条件")
}
