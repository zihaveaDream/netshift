//go:build windows

package store

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// mygo v0.7.4 的 NSIS 脚本按 mygo.json 中的 identifier 注册当前账户的安装位置。
const installKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\com.oayy.netshift`

func StartupLocation(exeDir string) (DataLocation, error) {
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return DataLocation{}, fmt.Errorf("读取当前账户本地数据目录失败：%w", err)
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, installKey, registry.QUERY_VALUE)
	var installed string
	if err == nil {
		defer key.Close()
		installed, _, err = key.GetStringValue("InstallLocation")
	}
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return DataLocation{}, fmt.Errorf("读取安装位置失败：%w", err)
	}
	return ResolveLocation(exeDir, local, installed)
}
