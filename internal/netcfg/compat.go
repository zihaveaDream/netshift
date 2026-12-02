package netcfg

import (
	"fmt"
	"strings"
)

// MinWin10Build is the oldest Windows 10 build the app runs on: 1607
// (14393), which is also Windows Server 2016. The UI toolkit calls
// user32!SystemParametersInfoForDpi unguarded, an API that build introduced.
const MinWin10Build = 14393

// MinRequirementText names the oldest supported system the way the start-up
// dialog does.
const MinRequirementText = "Windows 10 版本 1607 (Build 14393) / Windows Server 2016 及以上（64 位）"

// requiredSystemDLLs are the Direct3D, DirectComposition and DirectWrite
// libraries the window needs. Every Windows 10 ships them, but "Lite"
// editions and broken installs may not.
var requiredSystemDLLs = []string{"d3d11.dll", "dcomp.dll", "dwrite.dll", "d3dcompiler_47.dll"}

// checkOSVersion reports whether the system is at least Windows 10 1607 /
// Windows Server 2016. Windows 11 keeps reporting major version 10 with a
// build number above 20000, so the build number is what counts.
func checkOSVersion(major, minor, build uint32) error {
	if major > 10 || major == 10 && build >= MinWin10Build {
		return nil
	}
	return fmt.Errorf("当前系统版本 %d.%d (Build %d) 低于最低要求。\nNetShift 需要 %s。", major, minor, build, MinRequirementText)
}

// checkSystemDLLs loads each required system library through load and names
// the ones that failed.
func checkSystemDLLs(load func(name string) error) error {
	var missing []string
	for _, dll := range requiredSystemDLLs {
		if err := load(dll); err != nil {
			missing = append(missing, dll)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("缺少系统图形组件：%s。\n请在「设置 → 应用 → 可选功能」中添加「图形工具」，或以管理员身份运行 sfc /scannow 修复系统文件后重试。",
		strings.Join(missing, "、"))
}
