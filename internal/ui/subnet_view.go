package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/subnet"
)

// SubnetView draws the local IPv4 subnet calculator: linked IP/CIDR/mask/
// prefix calculation, same-subnet and ownership checks, two-subnet relation
// and merge, bounded split, range-to-CIDR conversion and recent records. It
// is pure local math and never queries or probes the network.
func (a *App) SubnetView(c *ui.Context) {
	useTheme(c)
	a.localeEnsureLoaded()
	a.ensureSubnetRecent()
	setPrefix := func(p int) {
		if p < 0 {
			p = 0
		}
		if p > 32 {
			p = 32
		}
		a.Sub.Prefix = float64(p)
		a.Sub.PrefixText = strconv.Itoa(p)
		a.Sub.MaskText = model.PrefixMask(p)
		a.Sub.MaskEditing = false
		a.recalcSubnet()
	}
	ui.Column(c).Fill().Background(colBackground).FontWeight(weightRegular).Children(func() {
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).Padding(windowPad).Gap(colGap).Children(func() {
				a.subnetMainPanel(c, setPrefix)
				a.subnetRelationPanel(c)
				a.subnetSplitPanel(c)
				a.subnetRangePanel(c)
				a.subnetRecentPanel(c)
			})
		})
		footerBar(c, func() {
			button(c, tr("subnet.fill_main"), 140, func() {
				if a.Sub.Info.Mask == "" {
					a.setActionStatus("subnet", nsLabel("子网计算", "Subnet calculator"), "✗ 当前没有有效子网掩码")
					return
				}
				// 只更新掩码字段，保留主窗当前地址模式与其他草稿字段。
				a.Form.Mask = a.Sub.Info.Mask
				a.showNetworkPage()
				a.setActionStatus("subnet", nsLabel("子网计算", "Subnet calculator"), "✓ 已将掩码 "+a.Sub.Info.Mask+" 填入主界面（保留当前地址模式与草稿）")
			})
			button(c, tr("subnet.copy_hosts"), 126, func() {
				text := a.Sub.Info.Range()
				if text == "" {
					a.setActionStatus("subnet", nsLabel("子网计算", "Subnet calculator"), "✗ 没有可复制的主机范围")
					return
				}
				copyWithNotice(c, text, nsLabel("主机范围", "Host range"))
				a.setStatus("✓ 已复制主机范围 " + text)
			})
			ui.Spacer(c).Grow(1)
			button(c, tr("subnet.exit_main"), 126, func() { a.closeWindow("subnet") })
		})
		statusBar(c, a.statusText(), a.Version(), a.busyNow())
	})
}

func (a *App) subnetMainPanel(c *ui.Context, setPrefix func(int)) {
	nsSection(c, "calc", tr("subnet.main.title"), nsLabel("输入 IP 或 CIDR、掩码或前缀长度即可联动计算网段信息；支持 CIDR（如 10.0.0.1/22）与点分掩码输入。", "Enter an IP or CIDR, mask or prefix to calculate subnet details; supports CIDR (e.g. 10.0.0.1/22) and dotted masks."), nil, func() {
		formRow(c, "IP / CIDR:", func() {
			in := monoField(c, &a.Sub.IP, 0).Grow(1).Placeholder("如 192.168.1.10 或 192.168.1.10/24")
			if in.Changed() {
				a.Sub.MaskEditing = false
				raw := a.Sub.IP
				a.recalcSubnet()
				// 计算结果实时联动，但输入 /2 时仍可能继续输入 /24 或 /255…。
				if in.Focused() && !in.Submitted() {
					a.Sub.IP = raw
				}
			}
			if (!in.Focused() || in.Submitted()) && a.Sub.Info.IP != "" {
				a.Sub.IP = a.Sub.Info.IP
			}
		})
		formRow(c, "子网掩码:", func() {
			in := monoField(c, &a.Sub.MaskText, 0).Grow(1).Placeholder("如 255.255.255.0 或 /24")
			if in.Changed() {
				a.Sub.MaskEditing = true
				a.Sub.clearSplit()
				a.Sub.Info = subnet.Info{}
				a.Sub.Err, a.Sub.Note = "", ""
			}
			if a.Sub.MaskEditing && (!in.Focused() || in.Submitted() || subnetMaskInputReady(a.Sub.MaskText)) {
				a.applySubnetMaskText()
			}
		})
		formRow(c, "前缀长度:", func() {
			button(c, "-", 30, func() { setPrefix(int(a.Sub.Prefix) - 1) })
			in := monoField(c, &a.Sub.PrefixText, 54).Placeholder("0~32")
			if in.Changed() {
				a.Sub.clearSplit()
				if n, err := strconv.ParseUint(strings.TrimSpace(a.Sub.PrefixText), 10, 8); err == nil && n <= 32 {
					setPrefix(int(n))
				} else {
					a.Sub.Err = "前缀长度应为 0~32 的数字"
					a.Sub.Info = subnet.Info{}
					a.Sub.Note = ""
				}
			}
			button(c, "+", 30, func() { setPrefix(int(a.Sub.Prefix) + 1) })
			pill(c, fmt.Sprintf("/%d", int(a.Sub.Prefix)), colInfo, colInfoBg, colInfoBorder)
			ui.Spacer(c).Grow(1)
			ui.Text(c, a.Sub.Info.Mask).FontSize(bodySize).TextColor(colText).SingleLine()
		})
		ui.Slider(c, &a.Sub.Prefix, 0, 32).Grow(1).OnChange(func() {
			setPrefix(int(a.Sub.Prefix + 0.5))
		})
		ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "常用前缀:").FontSize(hintSize).TextColor(colLabel).SingleLine()
			for _, p := range []int{0, 8, 16, 20, 24, 25, 26, 30, 31, 32} {
				p := p
				quickChip(c, fmt.Sprintf("/%d", p), false, func() { setPrefix(p) })
			}
		})
		note(c, a.Sub.Err)
		if a.Sub.Note != "" {
			hint(c, a.Sub.Note)
		}
	})
	nsSection(c, "layers", tr("subnet.result.title"), nsLabel("网段、掩码、地址范围与主机数；/31 计 2 个可用地址，/32 计 1 个。", "Network, mask, address range and host count; /31 has 2 usable addresses and /32 has 1."), nil, func() {
		result := func(label, value string) {
			ui.Row(c).Height(24).Gap(rowGap).AlignItems(ui.Center).Children(func() {
				ui.Text(c, label).Width(labelW).FontSize(bodySize).TextColor(colLabel).SingleLine()
				ui.Text(c, emptyDash(value)).TextColor(colText).Grow(1).FontSize(bodySize).SingleLine()
			})
		}
		result("网段 CIDR:", subnetInfoCIDR(a.Sub.Info))
		result("子网掩码:", a.Sub.Info.Mask)
		result("网络地址:", a.Sub.Info.Network)
		result("广播地址:", a.Sub.Info.Broadcast)
		result("起始地址:", a.Sub.Info.First)
		result("结束地址:", a.Sub.Info.Last)
		result("可用主机数:", fmt.Sprintf("%d", a.Sub.Info.Hosts))
		result("地址总数:", fmt.Sprintf("%d", a.Sub.Info.Total))
	})
}

func (a *App) subnetRelationPanel(c *ui.Context) {
	nsSection(c, "layers", tr("subnet.relation.title"), nsLabel("填写归属 IP 判断它是否属于当前网段及地址角色；填写对比 IP/CIDR 判断是否同网段；输入网段 A/B 查看包含、重叠、相邻与合并关系。", "Enter a member IP to classify it inside the current subnet, a compare IP/CIDR to test the same network, or networks A/B to see containment, overlap, adjacency and merge relations."), func() {
		quickChip(c, "当前网段→A", a.Sub.Info.Network == "", func() {
			a.Sub.PairA = subnetInfoCIDR(a.Sub.Info)
		}).Tooltip("把当前计算结果的网段填入下方网段 A")
		quickChip(c, "当前网段→B", a.Sub.Info.Network == "", func() {
			a.Sub.PairB = subnetInfoCIDR(a.Sub.Info)
		}).Tooltip("把当前计算结果的网段填入下方网段 B")
	}, func() {
		formRowW(c, "归属 IP:", labelWNarrow, func() {
			monoField(c, &a.Sub.MemberIP, 0).Grow(1).Placeholder("如 192.168.1.200")
		})
		if strings.TrimSpace(a.Sub.MemberIP) != "" {
			if a.Sub.Info.Network == "" {
				hint(c, "归属检查：请先完成上方有效的子网计算。")
			} else if role, inside, err := subnet.ClassifyIP(a.Sub.Info, a.Sub.MemberIP); err != nil {
				note(c, "归属检查："+err.Error())
			} else if inside {
				hint(c, "归属结果：属于当前网段（"+role+"）")
			} else {
				hint(c, "归属结果：不属于当前网段（"+role+"）")
			}
		}
		formRowW(c, "对比 IP/CIDR:", labelWNarrow, func() {
			monoField(c, &a.Sub.CompareIP, 0).Grow(1).Placeholder("如 192.168.1.200 或 10.0.0.0/24")
		})
		raw := strings.TrimSpace(a.Sub.CompareIP)
		if raw != "" {
			if a.Sub.Info.Network == "" {
				hint(c, "同网段判断：请先完成上方有效的子网计算。")
			} else {
				ip, prefix, err := subnet.ParseCalcInput(raw, a.Sub.Info.Prefix)
				if err != nil {
					note(c, "对比地址："+err.Error())
				} else if other, err := subnet.ComputePrefix(ip, prefix); err != nil {
					note(c, "对比地址："+err.Error())
				} else if subnet.SameNetwork(a.Sub.Info, other) {
					hint(c, "同网段判断：同网段（"+subnetInfoCIDR(other)+"）")
				} else {
					hint(c, "同网段判断：不同网段（当前 "+subnetInfoCIDR(a.Sub.Info)+"，对比 "+subnetInfoCIDR(other)+"）")
				}
			}
		}
		ui.Divider(c)
		formRowW(c, "网段 A:", labelWNarrow, func() {
			monoField(c, &a.Sub.PairA, 0).Grow(1).Placeholder("如 192.168.1.0/25")
		})
		formRowW(c, "网段 B:", labelWNarrow, func() {
			monoField(c, &a.Sub.PairB, 0).Grow(1).Placeholder("如 192.168.1.128/25")
		})
		var infoA, infoB subnet.Info
		pairErr := error(nil)
		canMerge := false
		if strings.TrimSpace(a.Sub.PairA) != "" || strings.TrimSpace(a.Sub.PairB) != "" {
			infoA, infoB, pairErr = parseSubnetPair(a.Sub.PairA, a.Sub.PairB)
			if pairErr != nil {
				note(c, pairErr.Error())
			} else {
				hint(c, "网段关系："+subnetRelationDescription(infoA, infoB))
				canMerge = subnet.Compare(infoA, infoB).CanMerge
			}
		}
		actionRow(c, func() {
			button(c, "记录关系", 100, func() { a.subnetRecordRelation() }).Disabled(pairErr != nil)
			button(c, "合并结果填入 A", 132, func() { a.subnetApplyMerged() }).Disabled(!canMerge)
		})
	})
}

func (a *App) subnetSplitPanel(c *ui.Context) {
	nsSection(c, "split", tr("subnet.split.title"), nsLabel("按目标前缀把当前网段均匀拆分，结果分页显示并自动记录到最近记录。", "Splits the current network evenly by target prefix, paginates the results and records them in recent history."), nil, func() {
		ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "目标前缀:").Width(labelWNarrow).FontSize(bodySize).TextColor(colLabel).SingleLine()
			if monoField(c, &a.Sub.SplitPrefixText, 72).Placeholder("如 26").Changed() {
				a.Sub.clearSplit()
			}
			primaryButton(c, tr("subnet.split.run"), 104, func() { a.subnetSplit() }).Disabled(a.Sub.Info.Network == "")
			ui.Spacer(c).Grow(1)
			if a.Sub.Info.Network != "" {
				hint(c, "当前 /"+strconv.Itoa(a.Sub.Info.Prefix))
			}
		})
		note(c, a.Sub.SplitErr)
		if a.Sub.SplitNote != "" {
			hint(c, a.Sub.SplitNote)
		}
		if len(a.Sub.SplitResults) > 0 {
			count := len(a.Sub.SplitResults)
			lastPage := (count - 1) / subnetViewSplitDisplayMax
			if lastPage > 0 {
				ui.Row(c).Gap(rowGap).AlignItems(ui.Center).Children(func() {
					quickChip(c, "上一页", a.Sub.SplitPage == 0, func() { a.Sub.SplitPage-- })
					hint(c, fmt.Sprintf("第 %d / %d 页", a.Sub.SplitPage+1, lastPage+1))
					quickChip(c, "下一页", a.Sub.SplitPage == lastPage, func() { a.Sub.SplitPage++ })
				})
			}
			start := a.Sub.SplitPage * subnetViewSplitDisplayMax
			limit := min(start+subnetViewSplitDisplayMax, count)
			ui.Column(c).Gap(2).Children(func() {
				for i := start; i < limit; i++ {
					part := a.Sub.SplitResults[i]
					ui.Row(c).Height(22).Gap(rowGap).AlignItems(ui.Center).Children(func() {
						longNameText(c, subnetInfoCIDR(part), monoFont, hintSize, colText).Width(160)
						longNameText(c, part.Range(), "", hintSize, colTextMuted).Grow(1)
						ui.Text(c, fmt.Sprintf("%d 可用", part.Hosts)).FontSize(hintSize).TextColor(colTextMuted).SingleLine()
					})
				}
			})
		}
	})
}

func (a *App) subnetRangePanel(c *ui.Context) {
	nsSection(c, "arrow", tr("subnet.range.title"), nsLabel("把连续 IPv4 地址范围合并为最少 CIDR 块。", "Converts a contiguous IPv4 address range into the minimum number of CIDR blocks."), nil, func() {
		formRowW(c, "起始 IP:", labelWNarrow, func() {
			if monoField(c, &a.Sub.RangeStart, 0).Grow(1).Placeholder("如 10.0.0.1").Changed() {
				a.Sub.clearRange()
			}
		})
		formRowW(c, "结束 IP:", labelWNarrow, func() {
			if monoField(c, &a.Sub.RangeEnd, 0).Grow(1).Placeholder("如 10.0.0.6").Changed() {
				a.Sub.clearRange()
			}
		})
		actionRow(c, func() {
			primaryButton(c, tr("subnet.range.run"), 124, func() { a.subnetConvertRange() })
			if len(a.Sub.RangeCIDRs) > 0 && a.Sub.RangeNote != "" {
				hint(c, a.Sub.RangeNote)
			}
		})
		note(c, a.Sub.RangeErr)
		if len(a.Sub.RangeCIDRs) > 0 {
			ui.Column(c).Gap(1).Children(func() {
				for _, cidr := range a.Sub.RangeCIDRs {
					ui.Text(c, cidr).Font(monoFont).FontSize(hintSize).TextColor(colText).SingleLine()
				}
			})
		}
		hint(c, fmt.Sprintf("单次最多输出 %d 个 CIDR 块，超出会报错而不截断。", subnet.DefaultRangeCIDRLimit))
	})
}

func (a *App) subnetRecentPanel(c *ui.Context) {
	nsSection(c, "history", tr("subnet.recent.title"), fmt.Sprintf(nsLabel("拆分和范围转换会自动记录；网段对比请用「记录关系」。最多保留 %d 条。", "Splits and range conversions are recorded automatically; use Record relation for network comparisons. Keeps up to %d entries."), subnetRecentDisplayMax), func() {
		pill(c, fmt.Sprintf("%d/%d", len(a.Sub.Recent), subnetRecentDisplayMax), colTextMuted, colSurfaceSubtle, colBorderSoft)
		quickChip(c, tr("subnet.clear_recent"), len(a.Sub.Recent) == 0 || a.busyNow(), func() { a.clearSubnetRecent() })
	}, func() {
		ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			button(c, tr("subnet.record_current"), 124, func() { a.subnetRecordCalc() }).Disabled(a.Sub.Info.Network == "")
		})
		if a.Sub.RecentErr != "" {
			note(c, "最近记录读取/保存异常："+a.Sub.RecentErr)
		}
		if len(a.Sub.Recent) == 0 {
			hint(c, "暂无最近记录。")
			return
		}
		for _, rec := range a.Sub.Recent {
			r := rec
			ui.Row(c).Height(rowH).Gap(rowGap).AlignItems(ui.Center).Children(func() {
				longNameText(c, subnetRecentText(r), "", hintSize, colText).Grow(1)
				quickChip(c, "使用", a.busyNow(), func() { a.subnetUseRecent(r) })
				quickChip(c, "删除", a.busyNow(), func() { a.removeSubnetRecent(r) })
			})
		}
	})
}
