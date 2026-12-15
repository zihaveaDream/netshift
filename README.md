<div align="center">

<img src="internal/assets/icon.png" alt="NetShift 图标" width="88" height="88" />

# NetShift

**轻量、原生、高对比度的 Windows 网络配置与现场运维工具箱**

简体中文 | [English](README_en.md)

[![Version](https://img.shields.io/badge/version-v0.2.0-0052a8?style=flat-square)](mygo.json)
[![Go](https://img.shields.io/badge/Go-1.27.3-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![UI](https://img.shields.io/badge/UI-mygo%20v0.7.4-1f2937?style=flat-square)](https://github.com/egoist/mygo)
[![Platform](https://img.shields.io/badge/Platform-Windows%2010%201607%2B%20%2F%2011%20x64-0078D6?style=flat-square)](#构建与运行)
[![License: MIT](https://img.shields.io/badge/License-MIT-green?style=flat-square)](LICENSE)

[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/netshift)

[核心特点](#核心特点) · [实测截图](#实测截图) · [功能清单](#功能清单) · [构建与运行](#构建与运行) · [目录结构](#目录结构) · [与原版差异](#与原版差异) · [致谢](#致谢)

</div>

---

**NetShift**（网络配置工具箱）灵感源于 **kn007《IP 地址修改器 5.0 重制版》**，采用 Go 1.27 + [mygo](https://github.com/egoist/mygo) 原生 GPU 渲染 UI 从零构建，融合了面向多网段场景的**项目地点继承、内网分流路由与操作审计日志**，并扩展了 **IP 冲突预检、修改前自动快照回退、网络连通性诊断、可视化路由表管理、Windows 系统代理与 Hosts 快捷管理、以及系统托盘极速切换**等能力。

- 开发版本：`v0.2.0`（[实施规划](docs/v0.2.0-implementation-plan.md) · [变更记录](CHANGELOG.md)）

---

## 核心特点

- **原生 GPU 渲染，轻量免运行时**：基于 Go + `mygo` 原生桌面框架，无 Electron / WebView 内存负担，直接调用 Win32 API（`GetAdaptersAddresses`、`SendARP`、`IcmpSendEcho`、`NetJoinDomain`、`WinINet`）与隐藏窗口系统命令，兼容 **Windows 10 1607 (Build 14393) / Windows Server 2016 及以上 64 位系统**（含 Win10 LTSC / Win11），免安装 WebView2 / .NET / VC++，无独立显卡自动回退 WARP 软件渲染。
- **物理网卡优先与虚拟/VPN 一键屏蔽**：结合注册表驱动 `Characteristics` 与多维特征自动区分物理 Wi-Fi、物理有线、VPN/隧道及虚拟网卡；默认屏蔽虚拟/VPN 网卡并按「已连接物理 Wi-Fi → 已连接物理有线 → 其余物理网卡」优先排序，支持点击开关弹窗按需获取显示或一键重新屏蔽。
- **修改前预检与快照回退**：应用静态 IPv4 前执行 ARP 和 ICMP 冲突预检，写入前保存网卡快照。点击「回退上次配置」，逐项对照当前值与回退目标，确认后再执行。
- **面向多现场的方案、DHCP 历史与多网段分流**：预设方案按「项目地点」管理并支持一键继承同地点的掩码/网关/DNS；新增 **DHCP 历史记录**自动留存各网卡获取的 IP/掩码/网关/DNS（默认保留 50 条，支持调大任意数量或无限制，一键填入静态 IP）；内置「内网分流路由」支持**同时多选多个网段**（如 `10.0.0.0/8` + `172.16.0.0/12`）与 CIDR 自定义追加，专治有线内网 + Wi-Fi 上网双网卡冲突，支持直连判定、命令实时预览以及结构化 IPv4 路由表筛选与一键删除。
- **一站式排障工具箱**：内置 254 主机并发 ICMP 群 Ping（可将选中地址填入主窗口草稿）、网关/DNS/外网/自定义 TCP 端口并发诊断、CIDR 子网掩码计算器、WinINet 系统代理一键开关与 Hosts 可视化管理（自动保留原注释并首次备份）。
- **系统托盘**：右键查看当前网卡，按置顶、匹配、最近、高频和地点选择预设，也可打开环境切换预览或恢复 DHCP。
- **界面与排版**：默认使用系统无衬线字体，地址输入使用等宽数字。支持浅色、深色、跟随系统和高对比度主题，可调整强调色、字重、字号和布局密度。
- **平滑迁移与全编码防乱码**：内置统一多编码文本解码器（UTF-8 / UTF-8 BOM / UTF-16LE/BE / GBK / 混合编码），`ip.dat`（保存自带 UTF-8 BOM 防旧版记事本破坏）、`ip_history.txt`、`network_config.log` 与系统 `hosts` 均彻底告别中文乱码；首次启动自动检测并导入历史 `ip_history.txt` 配置并备份原文件。

---

## 实测截图

> 主窗口四个页签、网卡总览、回退对比、快填、高级选项与 Hosts 管理截图由 `v0.2.0` 的 mygo 离线渲染测试生成，网卡和地址为构造数据。其余截图保留 `v0.1.3` 的样式。

### 主窗口

「网络配置」「预设方案」「配置历史」和「工具箱」在主窗口内切换。切换时保留网卡草稿、方案编辑内容和历史筛选条件。点击左上角的网卡名称[切换网卡](docs/images/picker-ui6-v0.2.0.png)。点击右下角的署名或版本号可打开「关于 NetShift」。

左栏显示当前生效值和常用方案，右栏编辑 IPv4 与 DNS 草稿。「智能粘贴」紧邻编辑区标题。点击待应用项数可逐项还原，点击「预览变更」核对写入内容。

<div align="center">
  <img src="docs/images/main-ui6-v0.2.0.png" alt="主窗口离线渲染" width="880" />
</div>

**操作结果**：单击「检测冲突」后，窗口中央会显示本次检测的 IP 地址和结果。示例：[未检测到冲突](docs/images/check-free-ui9-v0.2.0.png)、[检测到冲突](docs/images/check-conflict-ui9-v0.2.0.png)、[检测失败](docs/images/check-error-ui9-v0.2.0.png)。手动刷新、快填和保存方案也会显示短暂提示，详细结果保留在状态栏。

**复制单个值**：点击左侧的 IP 地址、子网掩码、默认网关、首选 DNS 或备用 DNS，可[复制当前生效值](docs/images/copy-live-ui7-v0.2.0.png)。点击右侧的[字段标签](docs/images/copy-input-ui7-v0.2.0.png)复制对应输入值。鼠标悬停时会显示复制图标，复制后窗口中央[短暂显示所复制的值](docs/images/copy-toast-ui7-v0.2.0.png)。连续复制时只显示最后一项，空值和占位符会保留原剪贴板内容。

「当前配置」的四项读数按两行两列居中排列。[查看全屏空列表](docs/images/main-empty-ui6-v0.2.0.png)。将鼠标移到圆圈问号上，或用 Tab 键聚焦，可查看[分行说明](docs/images/presets-help-ui6-v0.2.0.png)。按 Esc 键关闭提示。错误、风险和需要确认的变更直接显示在界面中。

| 配置历史与当前值对比 | 网卡总览与默认出口 |
| :---: | :---: |
| [![配置历史](docs/images/history-ui4-v0.2.0.png)](docs/images/history-ui4-v0.2.0.png) | [![网卡总览](docs/images/overview-ui4-v0.2.0.png)](docs/images/overview-help-ui6-v0.2.0.png) |

[查看默认出口的悬浮说明](docs/images/overview-help-ui6-v0.2.0.png)　[查看自定义快填名称](docs/images/quickfill-ui4-v0.2.0.png)

点击「回退上次配置」后，红色减号表示原值，绿色加号表示目标值。勾选「只看变更」可以隐藏相同项，下一步会再次确认网卡和草稿影响。自动获取时展示快照中的历史读数，实际地址由网络分配。

![回退上次配置](docs/images/rollback-v0.2.0.png)

### 预设方案与高级选项

[方案列表为空](docs/images/presets-empty-ui7-v0.2.0.png)时，居中显示新建提示。填好配置后，点击「另存为新方案」。

| 预设配置方案（地点分组与同地点继承） | 高级选项（多 IP / 多网关 / 多 DNS / 跃点数） |
| :---: | :---: |
| <img src="docs/images/presets-ui6-v0.2.0.png" alt="预设配置方案" width="430" /> | <img src="docs/images/advanced-ip-ui4-v0.2.0.png" alt="高级选项" width="430" /> |

### 内网分流路由、路由表管理与 DHCP 历史记录

| 多网段内网分流配置与命令实时预览 | 结构化 IPv4 路由表筛选与一键删除 |
| :---: | :---: |
| <img src="docs/images/route.png" alt="内网分流路由配置" width="430" /> | <img src="docs/images/route-table.png" alt="IPv4 路由表管理" width="430" /> |

<div align="center">
  <img src="docs/images/dhcp-history.png" alt="DHCP 历史记录" width="820" />
</div>

### 网络诊断、C 网群 Ping 与子网计算

| 网络连通性诊断（网关 / DNS / 外网 / TCP 端口） | C 网群 Ping 器（选中地址填入草稿） |
| :---: | :---: |
| <img src="docs/images/diag.png" alt="网络连通性诊断" width="430" /> | <img src="docs/images/ping.png" alt="C网群Ping器" width="430" /> |

| 工具箱总览 | 子网掩码计算器（CIDR 实时换算） |
| :---: | :---: |
| <img src="docs/images/toolbox-ui5-v0.2.0.png" alt="工具箱" width="430" /> | <img src="docs/images/subnet.png" alt="子网掩码计算器" width="430" /> |

### Windows 系统代理与 Hosts 快捷管理

点击 Hosts 管理顶部的[重复域名数量](docs/images/hosts-duplicates-ui10-v0.2.0.png)，可查看每个域名的映射数和启用数，点击「筛选」返回列表查找相关映射。点击待保存的差异数量可核对修改。两种明细独立滚动，关闭后保留草稿。

| 系统代理开关（WinINet 即时广播生效） | Hosts 快捷管理（勾选启停 / 搜索 / 自动备份） |
| :---: | :---: |
| <img src="docs/images/sysnet-proxy.png" alt="系统代理开关" width="430" /> | <img src="docs/images/hosts-many-ui10-v0.2.0.png" alt="Hosts 快捷管理" width="430" /> |

---

## 功能清单

### 主窗口与系统托盘

| 模块 | 功能说明 |
|---|---|
| **选择网卡** | 点击网卡名可切换网卡或显示虚拟和 VPN 网卡。首屏提供刷新、网卡开关、网卡总览及「计算机与网卡」。当前配置旁的复制按钮只复制生效值。Windows 的「打开网络连接」保留在工具箱和高级选项中 |
| **计算机信息** | 查看与修改计算机名、工作组，随机生成计算机名，提供带二次确认的「重启电脑」操作（修改后需重启生效） |
| **MAC 地址管理** | 显示当前 MAC、生成合法本地管理单播 MAC、修改与还原 MAC（写入注册表 `NetworkAddress` 后自动禁用并重启用网卡） |
| **IPv4 与 DNS** | IP 和 DNS 可分别选择自动、手动或保持原值；支持 DHCP 搭配手动 DNS、地址与掩码快填、冲突预检、变更预览、应用后回读和「回退上次配置」。通过「配置历史」查看持久化记录 |
| **真实配置与草稿** | 对照当前读数与待应用的修改。切换网卡时按 GUID 保存本次会话的草稿，可逐项恢复或放弃全部。智能粘贴先预览再填表 |
| **管理快填** | 掩码和 DNS 各可保存 8 组自定义值、保留最近使用的 6 组。每组 DNS 支持 1～4 个 IPv4 地址。自定义节点支持单独修改显示名称，掩码和 DNS 分行快填。选择快填只修改对应的手动配置草稿；「整组复制」可配合「智能粘贴」使用 |
| **系统托盘** | 单击图标唤起主窗口，右键切换网卡、查看匹配方案、预览网络环境、恢复 DHCP 或打开工具 |

按 `Ctrl+F` 搜索常用方案，`Ctrl+1`～`Ctrl+9` 按常用列表顺序填入草稿，`Ctrl+Z` 撤销表单编辑，`Ctrl+Enter` 进入应用预览。`Ctrl+O` 切换到预设方案，`Ctrl+H` 切换到配置历史，`Esc` 在未打开对话框时返回网络配置。在网络配置页，`Ctrl+S` 将当前配置载入方案编辑器，`Ctrl+D` 和 `Ctrl+L` 分别打开 DHCP 历史和操作日志。

### 高级选项（4 个标签页）

- **IP 地址**：为同一网卡配置多组 `IP + 子网掩码`，支持增删与上下排序，第 1 条自动同步主界面。
- **网关地址**：配置多组默认网关与跃点数（支持留空由系统自动决定），支持增删排序。
- **DNS 服务器**：与主窗口共享 DNS 模式。仅应用本页时，保持模式跳过写入，自动模式忽略草稿，手动模式按顺序写入；手动空列表表示清空静态服务器。
- **其他功能**：接口跃点可保持、自动或手动指定（1–9999）；可释放 IP、更新 IP、清除 DNS 缓存。

### 预设配置方案（`ip.dat`）

- 支持收藏、置顶、备注、颜色标签、复制、批量修改地点和重复配置识别，可搜索多条 IP、网关和 DNS。环境推荐列出匹配依据，可手动绑定、忽略或删除记录。方案偏好、推荐规则、窗口位置和外观保存在 `settings.json` 中。
- 可按本地关联网卡类型筛选，缺少关联的方案归入「未知类型」。匹配接口 DNS 后缀和当前 Wi-Fi 名称的选项默认关闭。勾选后点「读取本机信息」，结果仅用于当前网卡，2 分钟后失效。新建绑定或忽略记录时，这两项只保存摘要。
- **项目地点继承**：同一项目地点已有方案时，点击「继承同地点配置」自动复用该地点最高频方案的掩码/网关/DNS，仅需修改主机 IP。
- **历史兼容**：仅在 `ip.dat` 缺失时导入旧版 `ip_history.txt`。先逐字节校验备份，再保存并回读新方案，最后归档旧文件。写入失败时保留源文件和备份，源文件未变时重试复用已校验的备份。跳过或不完整的记录会显示数量、行号及原因摘要。

### 工具箱

工具名称下的「已打开」表示对应窗口仍在运行。再次点击「代理与 Hosts 管理」「网络环境」「外观与窗口」或「子网掩码计算器」，可回到原窗口继续编辑。

在 NetShift 的任意子窗口中按 `Esc` 关闭当前窗口，包括高级选项、快填管理和关于窗口。对话框、下拉列表、帮助提示或已聚焦且有内容的搜索框会优先处理 `Esc`。从工具箱打开「配置历史与恢复」时，按 `Esc` 返回工具箱。「打开网络连接」调用 Windows 系统窗口，沿用系统快捷键。

| 工具 | 核心能力 |
|---|---|
| **网卡总览** | 按网卡显示地址、网关、DNS、跃点和默认出口，可收藏、对比两张网卡或双击进入编辑。分流向导在「内网分流路由」窗口中打开 |
| **本机网络状态** | 在诊断窗口查看所选网卡的 IPv4、自动专用地址、DNS 来源和最近配置记录。系统默认出口单独显示，点「刷新默认出口」重新读取路由表 |
| **IPv6 地址与 DNS** | 读取所选网卡的地址、前缀、来源、作用域、网关与 DNS。单击 GUID、网关或 DNS 服务器可复制对应值。修改手动地址或 DNS 草稿后，重新预览并确认变更，写入前保存 `ipv6_restore/` 恢复记录，回读不一致时保留无法确认归属的外部修改 |
| **外观与窗口** | 预览并保存浅色、深色、跟随系统或高对比度主题，设置字体、字号、字重、强调色和布局密度。再次打开窗口时按当前显示器工作区调整保存的位置 |
| **网络环境** | 在「工具箱」里组合多张网卡、分流路由和代理。例如用有线网卡接入内网，用 Wi-Fi 上网。环境与单张网卡的预设方案分开保存，修改预设不会改动已保存的环境。关闭程序时可选择保留或恢复已加载的活动环境 |
| **配置历史与恢复** | 按网卡 GUID 保存至 `snapshots/`，查看变更前后数据、备注、锁定或另存预设。可将变更设为定时或本次会话有效，选择保留、延长或立即恢复。程序退出后计时停止，重新启动时提示处理遗留计划 |
| **C 网群 Ping 器** | 使用 Win32 `IcmpSendEcho` 并发探测 `x.x.x.1–254`（无外部进程），可调并发数与超时；绿/灰/白三态网格、悬停显示 RTT、点击主机号单点重测并可用「填入静态 IP」更新主窗口草稿，支持复制全部在线 IP。无应答时地址占用状态未知 |
| **网络连通性诊断** | 一键并发检测默认网关（ICMP）、DNS 域名解析、公网可达性（ICMP 优先，失败自动回退 TCP:53）；支持自定义主机与端口 TCP 连通探测，提供 `22/80/443/445/3306/3389` 快捷按钮 |
| **子网掩码计算器** | 联动 IP、CIDR 和掩码，单击计算结果可复制单项数值。判断地址归属、网段包含与相邻关系，合并同一父网段下的相邻子网，支持范围转 CIDR。一次最多拆分 256 个子网，每页 32 个，保留最近 12 条记录。填回主窗只更新掩码 |
| **内网分流路由** | 勾选常用网段或添加自定义 CIDR，悬停可查看掩码。已选网段超过 3 条时在清单内滚动。填写下一跳网关后，可勾选「重启后保留」。执行前核对网卡身份和路由表，跳过直连与已有条目。默认保留现有出口，取消「保留默认路由」后先添加并验证目标路由，再移除所选网卡的匹配默认路由。支持撤销上次分流、筛选和删除单条路由、查看及复制原始路由表 |
| **DHCP 历史记录** | 列表按时间显示网卡、IPv4、掩码、网关与 DNS。点击行首箭头查看首次和最近获取时间、次数、DHCP 服务器、租约到期时间和网卡标识。支持搜索、按网卡筛选、立即采集、填入静态、复制、收藏、备注和另存方案。记录保存在 `dhcp_history.json`，默认保留 50 条，可设置为任意正整数或无限制 |
| **代理与 Hosts 管理** | 代理页区分当前用户 WinINet 与本机 WinHTTP，支持方案、例外列表、用户 PAC、变更预览及按账户恢复原值。Hosts 页支持差异预览、项目分组和重复域名提示，保存或恢复前备份，分别报告文件提交与 DNS 缓存刷新结果。搜索后「启用本组」和「停用本组」仍作用于整个项目组，列表标明受影响的总条数 |
| **备份与导入** | 按方案或地点导出本地 JSON，可附带偏好、租约历史和命名环境。导入先校验摘要、预览同名冲突并选择跳过、覆盖或改名，可把源网卡 GUID 重新关联到本机网卡。确认后只更新方案库，附带分区仅归档。主机名、工作组与 MAC 默认排除 |
| **操作日志** | 首次读取 `network_config.log` 的最近 300 行，可按日期、网卡和操作筛选。「复制当前显示」复制已加载的可见记录。设置筛选后，「导出全部匹配记录」从文件开头查找并导出所有匹配项。清除筛选后可「导出完整日志」。复制全文上限为 64 MiB。日志轮换默认关闭，手动启用后在本次会话生效 |

---

## 界面与排版设计

标准布局使用浅色背景和白色卡片，主窗口宽度小于 780 DIP 时切换为单栏。大窗口按可用宽高调整字号、图标与控件尺寸，限制表单宽度和分组间距。缩放按 Windows 逻辑尺寸计算，1920 × 1080 DIP 下为 150%。

| 规范项 | 配置值 |
|---|---|
| **网格与对齐** | 1020 × 620 DIP 窗口的左右边距为 16 DIP，列间距为 12 DIP。标准卡片圆角为 14 DIP，控件圆角为 8 DIP |
| **字体与字重** | 默认使用系统 UI 字体，正文 14 DIP、标题 16 DIP、辅助文字 12 DIP。字重可选重点加粗或整体加粗，另可切换至微软雅黑、宋体和等宽字体 |
| **配色** | 默认背景 `#F2F5FA`、卡片 `#FFFFFF`、正文 `#132138`、主按钮 `#2565EC`。强调色可选钴蓝、青绿和紫罗兰 |
| **DPI 与自适应** | 启动时启用 Per-Monitor-v2 DPI 感知；所有窗口根据 `GetDpiForSystem` + `SPI_GETWORKAREA` 动态钳制在屏幕工作区内，防止高缩放屏截断 |

`settings.json` 中的 `quick_fill.mask_names` 和 `quick_fill.dns_names` 按规范化地址记录节点名称。`appearance.accent` 保存强调色，`appearance.weight` 保存字重。旧版地址列表继续使用，缺少新增字段时使用默认显示值。

---

## 构建与运行

### 环境要求

- 运行系统：**Windows 10 版本 1607 (Build 14393) / Windows Server 2016 及以上 64 位系统**（含 Win10 LTSC / Windows 11），无需安装 WebView2 / .NET / VC++ 运行库，无独立显卡自动回退 WARP 软件渲染
- 构建工具链：`Go 1.27.3` 或更高版本
- 权限要求：默认以普通账户启动。修改网卡、路由、系统 Hosts 或 WinHTTP 前，先保存草稿，在「外观与窗口 → 启动、权限与关闭行为」中点击「请求管理员模式（重启）」，确认标准 Windows UAC 提示。新实例不会自动重放操作。

### 离线构建与发布检查

在工作树干净的 Git 仓库中使用 PowerShell 7 和现有 Go、NSIS 工具缓存。脚本在隔离目录中检查已提交源码，执行筛选测试、Go 和 mygo 静态检查，构建两个文件并核对程序版本与 PE 文件头。输出目录已存在时停止并保留原产物。脚本不安装、启动或上传生成的程序。

```powershell
# 仅在 .tmp 独立子目录中验证和打包
pwsh -NoProfile -File scripts/release.ps1 -StageOnly

# 当 build/windows-amd64 尚不存在时生成本地交付物
pwsh -NoProfile -File scripts/release.ps1
```

交付产物位于 `build/windows-amd64/`：

```text
build/windows-amd64/netshift-v0.2.0.exe                  独立可执行文件
build/windows-amd64/netshift-setup-v0.2.0-amd64.exe      NSIS 安装包
build/windows-amd64/SHA256SUMS.txt                       两个文件的 SHA-256
```

### 调试与验证开关

```powershell
# 禁用界面中的管理员重启请求
$env:NETSHIFT_NO_ELEVATE = '1'; .\build\windows-amd64\netshift-v0.2.0.exe

# 只读实测本机真实网卡枚举（GetAdaptersAddresses）
$env:NETSHIFT_LIVE = '1'; go test -count=1 -run TestLiveAdapters -v ./internal/netcfg

# 离线渲染全窗口 UI 截图到指定目录（自动创建目录）
$env:NETSHIFT_SHOTS = '.tmp\shots'; go test -count=1 -run TestCaptureFrames -v ./internal/ui
```

### 运行时注意事项

- 同一会话中，重复启动会唤起已使用该数据目录的窗口。关闭到托盘和当前账户登录启动默认关闭，均可在「外观与窗口」设置。托盘不可用时关闭窗口走正常退出流程。
- 「外观与窗口 → 界面语言」支持简体中文与英文。主窗口、菜单和常用操作可切换语言；部分详细说明、业务状态和错误信息仍以中文显示。用户输入的名称保持原文。
- 所有系统命令行工具通过隐藏窗口执行，控制台输出按当前系统 OEM 代码页（中文 Windows 为 CP936/GBK）自动转换为 UTF-8。
- 便携版默认使用程序目录，新安装版使用 `%LOCALAPPDATA%\NetShift`。程序目录已有 `ip.dat` 或旧版 `ip_history.txt` 时优先沿用原目录。通过「外观与窗口 → 数据目录」查看或打开当前目录。
- 在原目录模式下可选择「迁移至当前账户」。下次启动时复制方案、设置、租约历史、命名环境、配置快照与当前日志，校验成功后切换，原文件保留。迁移备份位于新目录的 `backups/before-migration/`。目标目录已存在时停止迁移；重启前可取消计划。
- 备份文档上限为 32 MiB，最多包含 5,000 个方案、50,000 条 DHCP 记录及 500 个环境。导入前预览不会写盘，确认后会先备份已有的 `ip.dat`。预览后若文件或网卡映射发生变化，请重新预览。

---

## 目录结构

```text
netshift/
├── main.go                   程序入口：DPI 感知、单实例互斥、UAC 提权、主窗口与托盘初始化
├── mygo.json                 mygo 应用元数据与打包配置（v0.2.0）
├── go.mod / go.sum           Go 模块与依赖声明（module netshift）
├── README.md                 简体中文说明文档
├── README_en.md              English README
├── docs/
│   └── images/               README 界面截图
└── internal/
    ├── assets/               应用内嵌图标（深曜石极简蓝光节点图标 icon.png）
    ├── hostsys/              计算机名与工作组读写、随机主机名生成、重启控制
    ├── macaddr/              MAC 读取、随机单播生成、注册表 NetworkAddress 修改与还原
    ├── model/                配置方案 Profile、地址/掩码/跃点校验等纯逻辑模型
    ├── netcfg/               Win32 网卡枚举（GetAdaptersAddresses）、netsh 应用与 IP/DNS 维护
    ├── netdiag/              SendARP + ICMP 冲突预检、网关/DNS/外网并发诊断与 TCP 端口探测
    ├── pingfan/              基于 Win32 IcmpSendEcho 的无进程并发群 Ping
    ├── routing/              内网分流路由命令构建、直连判定、route print -4 解析与单条删除
    ├── store/                自研零依赖 INI 读写（ip.dat）、ip_history.txt 迁移与操作日志
    ├── subnet/               CIDR 与子网掩码计算
    ├── sysnet/               WinINet 系统代理注册表读写与广播、Hosts 结构化解析与备份保存
    └── ui/                   全部 mygo 原生视图、状态管理、托盘菜单与自动化布局/截图测试
```

---

## 与原版差异

| 对比项 | 原版（IP 地址修改器 5.0 重制版） | NetShift（v0.2.0） |
|---|---|---|
| **架构与位数** | AutoIt3 编译脚本（UPX 压缩，32 位） | 原生 Go 1.27 + mygo GPU 渲染（原生 x64） |
| **界面与图标** | 固定像素 Win32 表单（706×369）与旧版图标 | 响应式双栏、可调字重和配色、Per-Monitor-v2 DPI 自适应、全新深曜石极简图标 |
| **网卡与底层调用** | 依赖 WMI COM 与多处外部调用 | 纯 Win32 `GetAdaptersAddresses` / `SendARP` / `IcmpSendEcho` / `WinINet` + 规范化 `netsh` |
| **配置文件格式** | `ip.dat`（INI 结构，键名被混淆） | `ip.dat`（人类可读 INI 键名），新增 `Location` / `Adapter` / `DHCP` / `Usage` / `UpdatedAt`，兼容导入 `ip_history.txt` |
| **防错与回退** | 直接写入，无冲突预检与快照回退 | 应用前 ARP + ICMP 冲突预检 + 修改前自动保存快照、回退前对比与二次确认 |
| **运维扩展工具** | 子网计算器、C 网群 Ping | 新增内网分流路由与可视化路由表管理、连通性诊断与 TCP 端口探测、系统代理开关、Hosts 管理、操作日志、系统托盘快捷切换 |
| **提权方式** | PE 清单 `requireAdministrator` | 普通账户启动，用户主动确认后请求标准 UAC 重启；`NETSHIFT_NO_ELEVATE=1` 禁用此请求 |
| **高级选项局部生效** | 网关页提供 `AC` 快捷按钮 | 统一提供「仅应用本页设置」与「应用」两个明确操作 |

---

## 致谢

- **[kn007](https://kn007.net)**：原版《IP 地址修改器 5.0 重制版》的原作者。本项目在核心交互流程、多网卡与高级选项设计上均以原版为蓝本复刻并致敬。
- **[weaKnight](https://github.com/weaKnight/)**：感谢提供的工具优化灵感与设计思路，启发了贴近真实多网段场景的项目地点继承、历史配置管理、双网卡内网分流路由与操作日志规范。
- **[linuxdo](https://linux.do/) 社区**：感谢 [linuxdo](https://linux.do/) 社区的交流、分享与反馈，让项目的迭代更高效。
- **[mygo](https://github.com/egoist/mygo)**（egoist）：提供优雅、轻量的 Go 原生 GPU 渲染 UI 与 Windows 系统托盘框架。
- **Go 团队与开源生态**：感谢 Go 语言标准库及 `golang.org/x/sys`、`golang.org/x/text` 等基础库的支持。
- **思源宋体（Source Han Serif / Noto Serif SC）**：感谢 Adobe 与 Google 联合开源的高可读性中文字体家族。

---

<div align="center">
  Crafted By <strong>OAyy</strong> · Original Inspiration By <strong>kn007</strong>
</div>
