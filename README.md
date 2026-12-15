<div align="center">

<img src="internal/assets/icon.png" alt="NetShift 图标" width="88" height="88" />

# NetShift

**Windows 网络配置与现场运维工具箱**

简体中文 | [English](README_en.md)

[![Version](https://img.shields.io/badge/version-v0.2.0-0052a8?style=flat-square)](mygo.json)
[![Go](https://img.shields.io/badge/Go-1.27.3-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![UI](https://img.shields.io/badge/UI-mygo%20v0.7.4-1f2937?style=flat-square)](https://github.com/egoist/mygo)
[![Platform](https://img.shields.io/badge/Platform-Windows%2010%201607%2B%20%2F%2011%20x64-0078D6?style=flat-square)](#构建与运行)
[![License: MIT](https://img.shields.io/badge/License-MIT-green?style=flat-square)](LICENSE)

[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/netshift)

[快速上手](#快速上手) | [界面预览](#界面预览) | [功能清单](#功能清单) | [数据与升级](#数据与升级) | [构建与运行](#构建与运行) | [更新日志](CHANGELOG.md)

</div>

**NetShift** 帮你在 Windows 上切换网络配置。例如，笔记本用 Wi-Fi 上网，同时用有线网卡访问现场设备。你可以为每个地点保存一份方案，也可以把多张网卡、分流路由和代理组合成一个网络环境。

**[下载 NetShift v0.2.0（Windows x64）](https://github.com/zihaveaDream/netshift/releases/tag/v0.2.0)**：选择便携版或安装包，使用同页的 `SHA256SUMS.txt` 核对文件。查看[更新日志](CHANGELOG.md)或[所有版本](https://github.com/zihaveaDream/netshift/releases)。

[![NetShift 主窗口：左侧是网卡的生效配置和常用方案，右侧是 IPv4 与 DNS 草稿](docs/images/network-v0.2.0.png)](docs/images/network-v0.2.0.png)

## 快速上手

适用于 **Windows 10 版本 1607（Build 14393）、Windows 11、Windows Server 2016 及以上 x64 系统**。界面由 [mygo](https://github.com/egoist/mygo) 原生绘制，无需 WebView2。精简版系统需要保留 Direct3D、DirectComposition 和 DirectWrite 组件。

1. **打开程序。** 便携版放在可写目录中运行。首次安装和从旧版升级时，先了解[数据目录的选择规则](#数据与升级)。
2. **选对网卡。** 点击左上角的[网卡名称](docs/images/picker-ui6-v0.2.0.png)，核对当前 IP、网关和 DNS。默认优先展示物理网卡，虚拟网卡和 VPN 可在选择窗口中显示。
3. **准备草稿。** 地址和 DNS 分别选择「自动获取」「手动设置」或「保持不变」。例如，路由器分配 IP、手动指定 DNS 时，将地址设为自动、DNS 设为手动。也可使用「智能粘贴」预览并填入剪贴板内容。
4. **保存或应用。** 「存为方案」把草稿带到方案编辑器，确认名称和地点后点「另存为新方案」。要写入网卡，先按下方说明进入管理员模式，再点「预览变更」，核对网卡与差异后确认。
5. **核对结果。** 应用完成后查看回读结果。要恢复旧设置，在「配置历史」中选中记录，先[对比当前值与恢复目标](docs/images/history-compare-v0.2.0.png)，再确认恢复。

> **权限与连接中断**
>
> 默认以普通用户身份启动。更改网卡、路由、系统 Hosts 或 WinHTTP 前，先保存草稿，在[外观与窗口 → 启动、权限与关闭行为](docs/images/startup-v0.2.0.png)中选择「请求管理员模式（重启）」。重启后重新载入方案并确认操作。更改当前远程会话依赖的 IP、网关或默认路由可能中断连接，请预先准备本地恢复方式。

## 核心特点

- **一张网卡用预设，多张网卡用环境。** 预设保存同一网卡的多个地址、网关和 DNS。网络环境还能配置跨网卡分流和代理，退出时可保留当前设置或恢复原值。
- **生效值与草稿分开。** 四个主窗口页签共享工作区。切换时保留当前会话的网卡草稿、方案编辑内容和历史筛选条件。左侧复制实际读数，右侧复制尚未提交的输入。
- **按变更范围回读。** 写入前重新识别网卡，保存变更前的配置。写入后核对相应字段，结果与外网连通性分开显示。
- **按任务选择历史。** 查找曾经获取的 IP 用「DHCP 历史记录」，回退网卡设置用「配置历史」，查看操作过程用「操作日志」。

## 界面预览

以下截图由 `v0.2.0` 的原生界面离线渲染，使用示例网卡、地址、账户和日志。分流结果与诊断状态为模拟数据。点击图片可查看原图，更多界面见下方各功能链接。

### 主窗口

| 预设方案 | 工具箱 |
| :---: | :---: |
| [![管理和编辑预设方案](docs/images/profiles-v0.2.0.png)](docs/images/profiles-v0.2.0.png) | [![按用途分组的工具箱](docs/images/toolbox-v0.2.0.png)](docs/images/toolbox-v0.2.0.png) |

左侧「当前配置」展示网卡的生效配置，右侧「IPv4 与 DNS」编辑草稿。点击待应用项数可以逐项还原。点击右下角的署名或版本号可打开[关于 NetShift](docs/images/about-v0.2.0.png)。

**单项复制**：[复制生效值](docs/images/copy-live-ui7-v0.2.0.png) / [复制输入值](docs/images/copy-input-ui7-v0.2.0.png) / [复制结果提示](docs/images/copy-toast-ui7-v0.2.0.png)。空值和占位符保留原剪贴板内容。

**地址检查**：[未检测到冲突](docs/images/check-free-ui9-v0.2.0.png) / [检测到冲突](docs/images/check-conflict-ui9-v0.2.0.png) / [检测失败](docs/images/check-error-ui9-v0.2.0.png)。启用「应用前检测 IP 冲突」后，主窗口会对手动配置中的首个 IPv4 地址执行 ARP 和 ICMP 冲突检查。设备可能暂时离线或不响应，分配地址前请核对地址分配记录。

### 双网卡分流

以 Wi-Fi 上网、有线网卡访问内网为例，打开「工具箱 → 内网分流路由 → 分流向导」。按顺序选择网卡和业务网段，核对默认出口与变更计划，再确认执行。默认保留现有出口。

[![分流向导：选择互联网卡、业务卡、下一跳网关和网段](docs/images/wizard-choose-v0.2.0.png)](docs/images/wizard-choose-v0.2.0.png)

[① 选择网卡与网段](docs/images/wizard-choose-v0.2.0.png) → [② 核对精确计划](docs/images/wizard-review-v0.2.0.png) → [③ 查看执行结果示例](docs/images/wizard-result-v0.2.0.png)

### DHCP 自动获取记录

按时间、网卡、IPv4 与掩码、网关和 DNS 查看租约。点击行首箭头展开首次与最近获取时间、获取次数、DHCP 服务器、到期时间及网卡标识。常规窗口固定表头，记录区单独滚动。

[![DHCP 自动获取记录：两行摘要和展开的租约详情](docs/images/dhcp-details-v0.2.0.png)](docs/images/dhcp-details-v0.2.0.png)

[默认列表](docs/images/dhcp-history-v0.2.0.png) / [窄窗口](docs/images/dhcp-compact-v0.2.0.png) / [深色大字体](docs/images/dhcp-dark-v0.2.0.png)

---

## 功能清单

### 主窗口与系统托盘

| 模块 | 功能说明 |
|---|---|
| 网络配置 | 按网卡 GUID 保留本次会话的草稿。可分别指定 IPv4、DNS 和接口跃点，选择保留现值、自动获取或手动输入。点击「恢复自动获取」会预览将 IPv4 和 DNS 一起设为自动的变更，接口跃点保持原值。 |
| 智能粘贴与[快填管理](docs/images/quickfill-v0.2.0.png) | 可粘贴 IP/CIDR、网关、DNS 列表或常见的 `ipconfig` 输出。掩码和 DNS 各支持 8 组自定义值、6 组最近使用记录；每组 DNS 可包含 1～4 个 IPv4 地址。支持自定义名称和整组复制。 |
| 计算机与网卡 | 查看或修改计算机名、工作组及 MAC 地址，生成随机名称和本地管理的单播 MAC 地址。修改或还原 MAC 会重启网卡，计算机名等变更可能需要重启 Windows。 |
| [配置历史](docs/images/history-compare-v0.2.0.png) | 按网卡保存快照，可对比、恢复、锁定、备注或另存为预设。默认每张网卡保留 30 条普通记录，锁定和待恢复的记录另行保留。支持定时恢复和退出时恢复；定时恢复由运行中的程序执行。退出后遗留的待恢复项会在下次启动时提示处理。 |
| 系统托盘 | 单击图标唤起主窗口。右键可切换网卡，按置顶、匹配、最近、高频和地点查找方案，预览环境切换或恢复 DHCP。关闭到托盘、登录启动默认关闭。 |

[回退上次配置](docs/images/rollback-v0.2.0.png)时，减号标出原值，加号标出目标值。勾选「只看变更」可隐藏相同项。恢复到 DHCP 时，历史 IP 用于对照，最终地址由 DHCP 服务器分配。

### 快捷键

| 作用范围 | 操作 |
|---|---|
| 主窗口 | `Ctrl+O` 打开预设方案，`Ctrl+H` 打开配置历史。 |
| 网络配置页 | `F5` 刷新；`Ctrl+F` 搜索常用方案；`Ctrl+1`～`Ctrl+9` 按列表顺序填入草稿；`Ctrl+Z` 撤销编辑。 |
| 网络配置页 | `Ctrl+S` 将当前草稿带入方案编辑器；`Ctrl+Enter` 打开变更预览；`Ctrl+D` 打开 DHCP 历史；`Ctrl+L` 打开日志。 |
| `Esc` | 优先关闭提示、下拉列表或对话框，或清空聚焦搜索框的内容。再次按下可关闭当前 NetShift 子窗口。从工具箱进入配置历史时返回工具箱，其他主窗口子页返回网络配置。 |

### 高级选项

「仅应用本页设置」只处理当前页的项目，前三个页签提供此操作。「应用」按完整配置处理。

- [IP 地址](docs/images/advanced-ip-v0.2.0.png)：添加、删除和排序多组 IPv4 与掩码。第一组与主窗口同步。
- [网关地址](docs/images/advanced-gateway-v0.2.0.png)：配置多个默认网关和各自的跃点数。
- [DNS 服务器](docs/images/advanced-dns-v0.2.0.png)：与主窗口共用 DNS 模式。仅应用 DNS 页时，保持模式跳过 DNS，自动模式使用系统分配，手动模式按列表顺序写入。**手动列表为空时清除静态 DNS 服务器。**
- [其他功能](docs/images/advanced-other-v0.2.0.png)：读取接口跃点，选择保持、自动或手动（1～9999）；释放或更新 IP 地址、清除 DNS 缓存、打开 Windows 网络连接。

### 预设方案

[方案编辑器](docs/images/profiles-v0.2.0.png)保留附加地址、网关跃点和 DNS 顺序。使用项目地点组织方案，可继承同地点高频方案的掩码、网关与 DNS，再填写本机地址。

- 搜索网卡、地址、网关、DNS、备注或标签，按网卡类型或地点筛选。可收藏、置顶、复制、批量修改地点和识别重复配置。
- 「环境推荐」显示匹配依据，可绑定、忽略或删除规则。接口 DNS 后缀和当前 Wi-Fi 名称默认不参与匹配。按需读取所选网卡后，结果有效期为 2 分钟；新建规则为这两项保存摘要。
- [空方案列表](docs/images/presets-empty-ui7-v0.2.0.png) / [筛选说明](docs/images/presets-help-ui6-v0.2.0.png) / [主窗口空列表](docs/images/main-empty-ui6-v0.2.0.png)。

### 工具箱

[工具箱](docs/images/toolbox-v0.2.0.png)按用途分为三组，共 14 个入口。名称下的「已打开」表示对应子窗口仍在运行。再次选择代理与 Hosts、网络环境、外观或子网计算器可回到原窗口继续编辑。

#### 连接与诊断

| 工具 | 核心能力 |
|---|---|
| [C 网群 Ping 器](docs/images/ping-v0.2.0.png) | 按网段显示 1～254 号主机的在线、无应答和未探测状态。可停止任务、查看往返时间、复制在线地址或填入静态 IP 草稿。无应答时地址占用状态未知。 |
| [网络连通性诊断](docs/images/diagnostics-v0.2.0.png) | 分开展示所选网卡的地址、DNS 来源、最近配置和系统默认出口。支持网关、域名解析、外网及指定 TCP 端口的连通性检查。结果使用系统路由和解析器。 |
| [网卡总览](docs/images/adapter-overview-v0.2.0.png) | 按活动默认路由的总跃点判断出口，单独标明并列或信息缺失。可[对比两张网卡](docs/images/adapter-compare-v0.2.0.png)、收藏、复制，双击进入编辑。[默认出口判定依据](docs/images/overview-help-ui6-v0.2.0.png)。 |
| [子网掩码计算器](docs/images/subnet-v0.2.0.png) | 本地计算地址归属、网段关系和相邻合并，单击结果可复制。支持[子网拆分与范围转 CIDR](docs/images/subnet-split-v0.2.0.png)，每次最多拆分 256 个子网，每页 32 个；范围转换最多输出 64 个 CIDR 块，最近记录保留 12 条。填回主窗口只更新掩码。 |
| 打开网络连接 | 打开 Windows 自带的网络连接窗口，使用系统快捷键。 |

#### 配置与切换

| 工具 | 核心能力 |
|---|---|
| [内网分流路由](docs/images/route-v0.2.0.png) | 选择常用网段或添加 CIDR，查看直连和已有条目，可选「重启后保留」。移除默认路由前先核对新增路由。支持撤销上次分流、[筛选路由表](docs/images/route-table-v0.2.0.png)和[查看原始输出](docs/images/route-raw-v0.2.0.png)。 |
| [DHCP 历史记录](docs/images/dhcp-history-v0.2.0.png) | [展开租约详情](docs/images/dhcp-details-v0.2.0.png)，按网卡或关键词筛选，可合并同配置、收藏、备注、存为方案或填入静态草稿。默认保留 50 条，可设任意正整数或无限制。收藏项单独保留。筛选导出覆盖所有匹配的原始记录，包含其他页和合并前的记录。 |
| [网络环境](docs/images/environments-v0.2.0.png) | [编辑多张网卡、分流和代理](docs/images/environment-edit-v0.2.0.png)，保存环境后点「载入」查看[组合差异](docs/images/environment-preview-v0.2.0.png)。保存和应用分开操作；后续编辑单卡预设不会改动已保存的环境。 |
| [配置历史与恢复](docs/images/history-compare-v0.2.0.png) | 转到主窗口的历史页，逐项对比当前设置和快照，确认恢复范围后写入。 |
| [备份与导入](docs/images/backup-export-v0.2.0.png) | 选择方案、地点和附加归档内容，导出本地 JSON。导入时[处理同名方案与网卡映射](docs/images/backup-import-v0.2.0.png)，确认后只更新方案库。 |

#### 系统与维护

| 工具 | 核心能力 |
|---|---|
| [代理与 Hosts 管理](docs/images/proxy-v0.2.0.png) | 分别显示当前用户 WinINet 和本机 WinHTTP，支持方案、例外、用户 PAC、变更预览及按账户恢复原值。[Hosts 编辑器](docs/images/hosts-v0.2.0.png)支持分组、[重复域名筛选](docs/images/hosts-duplicates-v0.2.0.png)、[差异预览](docs/images/hosts-diff-v0.2.0.png)和备份恢复。搜索后整组启停仍影响组内全部映射。文件保存与 DNS 刷新分别报告。 |
| [IPv6 地址与 DNS](docs/images/ipv6-v0.2.0.png) | 读取地址来源、作用域、前缀、网关和 DNS。可复制 GUID、网关及 DNS 服务器。增删手动地址或调整 DNS 后预览并确认，执行前保存恢复记录，写入后回读核对。 |
| [外观与窗口](docs/images/appearance-v0.2.0.png) | 选择语言、主题、字体、字重和密度，管理[启动、权限、关闭行为与数据目录](docs/images/startup-v0.2.0.png)。 |
| [操作日志](docs/images/log-v0.2.0.png) | 首次读取最近 300 行，按需加载更早记录。日期、网卡和操作筛选作用于已加载内容。「复制当前显示」复制当前筛选结果，「导出全部匹配记录」从文件开头筛选。复制完整日志上限为 64 MiB。日志轮换默认关闭，手动启用后仅本次运行生效。 |

---

## 界面与排版设计

- 在「外观与窗口」中切换简体中文或英文，语言选择立即生效。部分说明、状态和错误信息保留中文。方案名、备注和网卡名按原文显示。
- 主题可选浅色、深色、跟随系统或高对比度。支持钴蓝、青绿、紫罗兰三种强调色，标准或紧凑布局，以及大字体。点击「应用并保存」更新其他窗口。
- 默认使用系统 UI 字体，地址输入框使用等宽字体。选择「微软雅黑 UI」等指定字体后，地址输入框的数字和字母跟随选择。对齐用的只读地址、主机编号和命令输出保留等宽显示。
- 主窗口宽度小于 780 DIP 时改为单栏。大窗口按可用逻辑宽高缩放。悬停在问号上或用 `Tab` 聚焦可查看操作说明，信息图标用于解释数据来源与范围。

## 数据与升级

### 找到当前数据

在「外观与窗口 → 数据目录」查看程序实际使用的位置。同一会话中，再次启动程序会唤起正在使用该目录的实例。

- **便携版**默认使用 EXE 所在目录。升级前退出程序，备份数据文件及其子目录，再将新版本放入原目录。
- **新安装**通常使用 `%LOCALAPPDATA%\NetShift`。程序目录内已有 `ip.dat` 或 `ip_history.txt` 时优先沿用原目录。
- **旧版历史**：仅在 `ip.dat` 缺失时导入 `ip_history.txt`。程序先校验源文件备份，保存并回读方案后再归档原文件。跳过的记录会列出数量、行号及原因。

| 文件或目录 | 用途 |
|---|---|
| `ip.dat` | 预设方案库，INI 格式，保存时使用带 BOM 的 UTF-8。 |
| `settings.json` | 外观、语言、窗口位置、方案偏好、快填、推荐记录、代理配置和启动设置等。 |
| `dhcp_history.json` | DHCP 租约、备注、收藏及保留上限。 |
| `environments.json` | 命名环境、活动环境及恢复所需的状态。 |
| `snapshots/`、`ipv6_restore/` | 按网卡存放的配置历史，以及 IPv6 变更前的恢复记录。 |
| `network_config.log` | 操作日志。轮换开启后，文件达到 5 MiB 时创建备份；已有 10 份备份时停止轮换，原备份保留。 |

### 迁移与备份

**在本机切换数据目录**：选择「迁移至当前账户」，可在重启前取消。目标目录已存在时，程序拒绝覆盖。下次启动时，程序复制上表中的数据及旧版历史，校验后切换目录。源文件保留，迁移副本位于新目录的 `backups/before-migration/`。

**将方案带到另一台电脑**：从「备份与导入」选择方案或地点，导出 JSON。目标电脑先预览，再处理重名冲突（跳过、覆盖或改名）和网卡 GUID 映射。确认写入前，程序重新检查源文件与本地方案库，并备份已有的 `ip.dat`。

- 导入只写方案库。偏好、DHCP 历史和命名环境属于可选归档内容。整包选择仍保留身份字段的独立开关，计算机名、工作组和 MAC 默认排除。
- 单份备份上限 32 MiB，最多 5,000 个方案、50,000 条 DHCP 记录和 500 个环境。SHA-256 用于检查内容完整性。备份是可读的 JSON，可能包含网卡标识、内部地址、地点和备注。公开问题报告时请使用脱敏样例。

## 构建与运行

以下命令在 Windows x64 的 PowerShell 7 中运行，工作目录为仓库根目录。需要 Go 1.27.3 或更高版本；`go.mod` 固定 `github.com/egoist/mygo v0.7.4`。

### 仅构建便携版

```powershell
# 首次构建时准备 go.mod 中的依赖，已有完整缓存可跳过
go mod download
go tool mygo build -platform windows/amd64 -skip-installer -o build
```

生成 `build/windows-amd64/netshift.exe`。`-skip-installer` 跳过安装包及 NSIS 下载。正式打包脚本要求输出目录尚未创建，建议两种构建方式使用不同的工作树。

### 离线构建与发布检查

[发布脚本](scripts/release.ps1)需要干净的 Git 工作树、已缓存的 Go 依赖和可用的 NSIS 编译器。脚本从当前提交提取源码，运行筛选后的测试、`go vet` 和 `mygo vet`，构建便携版与安装包，检查 PE 文件头、主程序架构和版本，生成 SHA-256 清单。

```powershell
# 仅验证和暂存，输出位于 .tmp/release-*/windows-amd64/
pwsh -NoProfile -File scripts/release.ps1 -StageOnly

# 正式生成本地产物，要求 build/windows-amd64 目录尚不存在
pwsh -NoProfile -File scripts/release.ps1
```

正式输出位于 `build/windows-amd64/`。脚本只生成本地文件，上传至 GitHub Releases 由维护者单独执行。

| 文件 | 用途 |
|---|---|
| `netshift-v0.2.0.exe` | 独立运行的便携版 |
| `netshift-setup-v0.2.0-amd64.exe` | Windows x64 安装包 |
| `SHA256SUMS.txt` | 上述两个文件的 SHA-256 |

在下载目录中计算文件哈希，逐项比对同一版本的校验清单：

```powershell
Get-FileHash -Algorithm SHA256 -LiteralPath .\netshift-v0.2.0.exe, .\netshift-setup-v0.2.0-amd64.exe
Get-Content -LiteralPath .\SHA256SUMS.txt
```

### 调试与验证开关

- `NETSHIFT_NO_ELEVATE=1`：禁用应用内请求管理员重启的入口。
- `NETSHIFT_LIVE=1`：启用 `TestLiveAdapters`，只读枚举本机网卡。输出可能包含实际地址和硬件标识。
- `NETSHIFT_SHOTS`：指定 `TestCaptureFrames` 的截图目录。使用绝对路径可避免 Go 测试工作目录影响输出位置。该测试生成开发样例，本文插图另含为特定交互准备的示例状态。

```powershell
go test -mod=readonly -count=1 -run '^TestVersionMetadata$' .
$previousShots = $env:NETSHIFT_SHOTS
$env:NETSHIFT_SHOTS = Join-Path $PWD ('.tmp/shots-' + (Get-Date -Format 'yyyyMMdd-HHmmss-fff'))
try {
    go test -mod=readonly -count=1 -run '^TestCaptureFrames$' ./internal/ui
} finally {
    $env:NETSHIFT_SHOTS = $previousShots
}
```

## 目录结构

- [main.go](main.go)、[mygo.json](mygo.json)、[go.mod](go.mod)：Windows 启动入口、打包元数据和依赖版本。
- [internal/ui](internal/ui)、[internal/locale](internal/locale)、[internal/assets](internal/assets)：原生窗口、托盘、语言资源和图标。
- [internal/model](internal/model)、[internal/store](internal/store)、[internal/recommend](internal/recommend)：配置模型、本地存储、备份迁移和方案推荐。
- [internal/configsvc](internal/configsvc)、[internal/environment](internal/environment)、[internal/tasks](internal/tasks)：配置计划、回读验证、多网卡环境与任务调度。
- [internal/netcfg](internal/netcfg)、[internal/ipv6](internal/ipv6)、[internal/routing](internal/routing)、[internal/sysnet](internal/sysnet)：网卡、IPv6、路由、代理和 Hosts。
- [internal/netdiag](internal/netdiag)、[internal/pingfan](internal/pingfan)、[internal/subnet](internal/subnet)：连通性诊断、群 Ping 和子网计算。
- [internal/launch](internal/launch)、[internal/hostsys](internal/hostsys)、[internal/macaddr](internal/macaddr)：单实例、权限、计算机设置与 MAC 管理。
- [scripts/release.ps1](scripts/release.ps1)、[实施规划及验收记录](docs/v0.2.0-implementation-plan.md)、[交互原型](docs/v0.2.0-ui-demo.html)、[界面图片](docs/images)：构建入口和设计资料。HTML 原型展示模拟操作，当前功能以原生程序为准。

---

## 与原版差异

NetShift 的交互灵感来自 kn007 的《IP 地址修改器 5.0 重制版》。本项目使用 Go 和 mygo 独立实现 Windows x64 应用，沿用多网卡选择和分组编辑方式，并增加按地点管理的方案库、多网卡环境、分流向导、变更预览和按网卡保存的配置历史。

迁移旧资料时，请先备份原目录。NetShift 使用自己的 `ip.dat` 字段格式，旧版文本历史的导入入口是 `ip_history.txt`。

---

## 致谢

- [kn007](https://kn007.net)：《IP 地址修改器 5.0 重制版》的作者，为网卡选择和高级选项设计提供了灵感。
- [weaKnight](https://github.com/weaKnight/)：提出现场多网段切换、地点继承、配置历史、双网卡分流和日志方面的改进建议。
- [LINUX DO 社区](https://linux.do/)：提供使用反馈和讨论。
- [mygo](https://github.com/egoist/mygo)、Go 团队和开源贡献者：提供原生界面、窗口、托盘和 Windows 系统接口支持。
- Adobe 与 Google：提供开源的思源宋体和 Noto Serif SC 字体。

本项目采用 [MIT 许可证](LICENSE)。

---

<div align="center">
  Crafted By <strong>OAyy</strong> · Original Inspiration By <strong>kn007</strong>
</div>
