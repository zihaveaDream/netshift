//go:build !windows

package sysnet

import "fmt"

// encodeANSIText is not available away from Windows; legacy ANSI/GBK hosts
// files cannot be written back losslessly there.
func encodeANSIText(s string) ([]byte, error) {
	for _, r := range s {
		if r > 0x7F {
			return nil, fmt.Errorf("当前平台不支持按原 ANSI/GBK 编码保存 hosts 修改")
		}
	}
	return []byte(s), nil
}
