//go:build !windows

package sysnet

import (
	"fmt"
	"os"
)

func publishHostsTemp(tmp, path string, existed bool, perm os.FileMode) error {
	if err := os.Chmod(tmp, perm); err != nil {
		return fmt.Errorf("设置 hosts 文件权限失败：%w", err)
	}
	if existed {
		return os.Rename(tmp, path)
	}
	if err := os.Link(tmp, path); err != nil {
		return fmt.Errorf("独占创建 hosts 文件失败：%w", err)
	}
	_ = os.Remove(tmp)
	return nil
}
