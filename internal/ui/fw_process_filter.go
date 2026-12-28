package ui

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	fw "netshift/internal/firewall"
)

const (
	fwAllProcesses = "全部进程"
	fwHideSystem   = "隐藏系统进程"
	fwOnlyApps     = "仅第三方进程"
)

func fwProcessSelect(c *ui.Context, v *fwViewState) {
	cur := firstNonEmptyUI(v.Filters["process"], fwAllProcesses)
	sel := nsTooltip(c, ui.Select(c, &cur, []string{fwAllProcesses, fwHideSystem, fwOnlyApps}).
		Width(max(140, 6*bodySize+54)).PaddingX(8).Height(rowH-2).FontSize(bodySize).Shrink(0).
		Label("进程筛选"), "按程序路径区分 Windows 组件与其他应用。隐藏系统时保留归属不明项；仅第三方时排除它们和通用规则。")
	if sel.Changed() {
		if cur == fwAllProcesses {
			delete(v.Filters, "process")
		} else {
			v.Filters["process"] = cur
		}
		v.ResetScroll()
	}
}

type fwProgramKind int

const (
	fwUnclassified fwProgramKind = iota
	fwSystemProgram
	fwApplication
)

var fwWindowsRoot = strings.ToLower(filepath.Clean(firstNonEmptyUI(os.Getenv("SystemRoot"), os.Getenv("WINDIR"), `C:\Windows`)))

// 规则来源是管理者，不是目标程序。仅用内核 PID 和程序路径分类，
// 对通用规则、已释放端点及没有映像路径的进程保留“未分类”。
func fwProgramClass(p fw.Process) fwProgramKind {
	path := strings.ToLower(strings.ReplaceAll(strings.Trim(strings.TrimSpace(p.Path), "\""), "/", `\`))
	if p.PID == 4 || path == "system" || (path == "" && strings.EqualFold(p.Name, "System")) {
		return fwSystemProgram
	}
	path = strings.TrimPrefix(strings.TrimPrefix(path, `\\?\`), `\??\`)
	for _, root := range []string{`%systemroot%\`, `%windir%\`, `\systemroot\`} {
		if suffix, ok := strings.CutPrefix(path, root); ok {
			path = fwWindowsRoot + `\` + suffix
			break
		}
	}
	if suffix, ok := strings.CutPrefix(path, `%systemdrive%\`); ok {
		path = filepath.VolumeName(fwWindowsRoot) + `\` + suffix
	}
	if strings.ContainsAny(path, "*?,;") {
		return fwUnclassified
	}
	path = filepath.Clean(path)
	if strings.HasPrefix(path, fwWindowsRoot+`\`) {
		return fwSystemProgram
	}
	for _, prefix := range []string{`%programfiles%\`, `%programfiles(x86)%\`, `%localappdata%\`, `%appdata%\`, `%userprofile%\`} {
		if strings.HasPrefix(path, prefix) {
			return fwApplication
		}
	}
	if !filepath.IsAbs(path) || strings.Contains(path, "%") {
		return fwUnclassified
	}
	return fwApplication
}

func (v *fwViewState) matchesProcess(p fw.Process) bool {
	switch v.Filters["process"] {
	case fwHideSystem:
		return fwProgramClass(p) != fwSystemProgram
	case fwOnlyApps:
		return fwProgramClass(p) == fwApplication
	default:
		return true
	}
}
