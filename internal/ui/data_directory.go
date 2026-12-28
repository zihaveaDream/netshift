package ui

import (
	"fmt"
	"os"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *App) dataDirectoryPanel(c *ui.Context) {
	if a.store == nil {
		return
	}
	loc := a.DataLocation
	if loc.Dir == "" {
		loc.Dir = a.store.Dir
	}
	mode := "便携版"
	if loc.Installed {
		mode = "安装版"
	}
	if strings.EqualFold(loc.UserDir, a.store.Dir) {
		mode += "（当前账户）"
	}
	help := nsLabel(
		"数据目录保存方案、设置、租约历史、环境、快照、防火墙标签和手动访问验证记录。迁移安排在下次启动前，校验通过后切换，原文件保留。",
		"The data directory stores profiles, settings, lease history, environments, snapshots, firewall tags and manual connectivity records. Migration copies on next launch and switches only after verification; original files are kept.")
	nsSection(c, "box", tr("data.title"), help, nil, func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			pill(c, mode, colInfo, colInfoBg, colInfoBorder).Shrink(0)
			longNameText(c, loc.Dir, monoFont, hintSize, colText).Grow(1)
		})
		if loc.Problem != "" {
			note(c, loc.Problem)
		}
		if loc.Migrated {
			hint(c, "迁移已完成，原目录文件已保留。")
		}
		if loc.Pending {
			hint(c, "下次启动时迁移至："+loc.UserDir)
		}
		ui.Row(c).Wrap().Gap(rowGap).Children(func() {
			button(c, tr("data.open"), localeWidth(166, 204), func() {
				st, err := os.Stat(a.store.Dir)
				if os.IsNotExist(err) {
					a.setStatus("数据目录将在首次保存时创建")
					return
				}
				if err != nil {
					a.setStatus("读取目录失败：" + err.Error())
					return
				}
				if !st.IsDir() {
					a.setStatus("数据路径不是目录")
					return
				}
				if err := mygo.Shell.OpenPath(a.store.Dir); err != nil {
					a.setStatus("打开目录失败：" + err.Error())
				}
			})
			if loc.UserDir != "" && strings.EqualFold(loc.Dir, a.store.Dir) && !strings.EqualFold(loc.UserDir, loc.Dir) {
				if loc.Pending {
					button(c, tr("data.cancel"), localeWidth(166, 204), func() { a.changeMigration(false) }).Disabled(a.busyNow())
				} else {
					button(c, tr("data.move"), localeWidth(166, 204), func() { a.confirmDataMove = true }).Disabled(a.busyNow())
				}
			}
		})
	})
}

func (a *App) dataDirectoryDialog(c *ui.Context) {
	if !a.confirmDataMove {
		return
	}
	message := fmt.Sprintf("源目录：%s\n目标：%s\n\n下次启动前复制方案、设置、租约历史、环境、配置快照和当前日志，同时复制防火墙标签、规则快照及手动访问验证记录。访问事件只在内存中保留。原文件保留，目标目录已存在时停止。只在全部备份与回读校验通过后切换。", a.DataLocation.Dir, a.DataLocation.UserDir)
	if ui.AlertDialog(c, &a.confirmDataMove, "确认数据迁移", message, "取消", "安排迁移") == 1 {
		a.changeMigration(true)
	}
}

func (a *App) changeMigration(enable bool) {
	if !a.permitWrite(false) {
		return
	}
	if a.isClosed() || a.busyNow() || a.store == nil || !strings.EqualFold(a.DataLocation.Dir, a.store.Dir) {
		a.setStatus("目录不可用或当前操作尚未完成，未更改迁移计划")
		return
	}
	if err := a.DataLocation.ScheduleMigration(enable); err != nil {
		a.DataLocation.Problem = err.Error()
		a.setStatus("迁移计划保存失败：" + err.Error())
		return
	}
	a.DataLocation.Problem = ""
	a.DataLocation.Pending = enable
	if enable {
		a.setStatus("已安排下次启动时迁移，本次仍使用原目录")
	} else {
		a.setStatus("已取消迁移计划")
	}
}
