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
- **修改前防错与一键回退**：应用静态 IP 前自动执行 **ARP + ICMP 双重冲突预检**（自动过滤本机全部网卡 MAC，避免误报）；写入配置前自动捕获当前网卡快照，切换失败或误操作时可点击「回退上次」一键恢复。
- **面向多现场的方案、DHCP 历史与多网段分流**：预设方案按「项目地点」管理并支持一键继承同地点的掩码/网关/DNS；新增 **DHCP 历史记录**自动留存各网卡获取的 IP/掩码/网关/DNS（默认保留 50 条，支持调大任意数量或无限制，一键填入静态 IP）；内置「内网分流路由」支持**同时多选多个网段**（如 `10.0.0.0/8` + `172.16.0.0/12`）与 CIDR 自定义追加，专治有线内网 + Wi-Fi 上网双网卡冲突，支持直连判定、命令实时预览以及结构化 IPv4 路由表筛选与一键删除。
- **一站式排障工具箱**：内置 254 主机并发 ICMP 群 Ping（选中空闲主机可一键填入主界面静态 IP）、网关/DNS/外网/自定义 TCP 端口并发诊断、CIDR 子网掩码计算器、WinINet 系统代理一键开关与 Hosts 可视化管理（自动保留原注释并首次备份）。
- **系统托盘**：右键查看当前网卡，按置顶、匹配、最近、高频和地点选择预设，也可打开环境切换预览或恢复 DHCP。
- **高对比度排版与全窗口自适应**：采用深曜石极简图标、思源宋体 `500/700` 加粗高对比度 Fluent 网格规范，统一单行输入框与搜索框垂直居中对齐，开启 Per-Monitor-v2 DPI 感知；主窗口与全部子窗口按屏幕工作区与网卡名长度自动适配，125%–200% 缩放下文字清晰不费眼、窗口不溢出。
- **平滑迁移与全编码防乱码**：内置统一多编码文本解码器（UTF-8 / UTF-8 BOM / UTF-16LE/BE / GBK / 混合编码），`ip.dat`（保存自带 UTF-8 BOM 防旧版记事本破坏）、`ip_history.txt`、`network_config.log` 与系统 `hosts` 均彻底告别中文乱码；首次启动自动检测并导入历史 `ip_history.txt` 配置并备份原文件。

---

## 实测截图

> 以下截图均在 Windows 11 x64（Go 1.27.3）环境下通过实测编译与全量测试生成（版本 `v0.1.3`）。

### 主窗口

集成网卡管理、计算机名/工作组修改、MAC 地址管理、IPv4 静态/DHCP 配置、掩码与常用 DNS 快填、IP 冲突预检及一键回退快照。

<div align="center">
  <img src="docs/images/main.png" alt="主窗口实测截图" width="880" />
</div>

### 预设方案与高级选项

| 预设配置方案（地点分组与同地点继承） | 高级选项（多 IP / 多网关 / 多 DNS / 跃点数） |
| :---: | :---: |
| <img src="docs/images/presets.png" alt="预设配置方案" width="430" /> | <img src="docs/images/advanced-ip.png" alt="高级选项" width="430" /> |

### 内网分流路由、路由表管理与 DHCP 历史记录

| 多网段内网分流配置与命令实时预览 | 结构化 IPv4 路由表筛选与一键删除 |
| :---: | :---: |
| <img src="docs/images/route.png" alt="内网分流路由配置" width="430" /> | <img src="docs/images/route-table.png" alt="IPv4 路由表管理" width="430" /> |

<div align="center">
  <img src="docs/images/dhcp-history.png" alt="DHCP 历史记录" width="820" />
</div>

### 网络诊断、C 网群 Ping 与子网计算

| 网络连通性诊断（网关 / DNS / 外网 / TCP 端口） | C 网群 Ping 器（空闲 IP 一键填入主界面） |
| :---: | :---: |
| <img src="docs/images/diag.png" alt="网络连通性诊断" width="430" /> | <img src="docs/images/ping.png" alt="C网群Ping器" width="430" /> |

| 工具箱总览 | 子网掩码计算器（CIDR 实时换算） |
| :---: | :---: |
| <img src="docs/images/toolbox.png" alt="工具箱" width="430" /> | <img src="docs/images/subnet.png" alt="子网掩码计算器" width="430" /> |

### Windows 系统代理与 Hosts 快捷管理

| 系统代理开关（WinINet 即时广播生效） | Hosts 快捷管理（勾选启停 / 搜索 / 自动备份） |
| :---: | :---: |
| <img src="docs/images/sysnet-proxy.png" alt="系统代理开关" width="430" /> | <img src="docs/images/sysnet-hosts.png" alt="Hosts 快捷管理" width="430" /> |

---

## 功能清单

### 主窗口与系统托盘

| 模块 | 功能说明 |
|---|---|
| **选择硬件** | 网卡下拉（名称 + 当前 IP，按已连接 Wi-Fi / 物理有线优先排序）、默认一键屏蔽虚拟/VPN 网卡并支持弹窗按需获取显示、连接状态/DHCP/链路速率徽章、启用/禁用网卡、刷新数据、打开网络连接；显示 MAC/类型/接口索引/DHCP，并支持一键「复制信息」 |
| **计算机信息** | 查看与修改计算机名、工作组，随机生成计算机名，提供带二次确认的「重启电脑」操作（修改后需重启生效） |
| **MAC 地址管理** | 显示当前 MAC、生成合法本地管理单播 MAC、修改与还原 MAC（写入注册表 `NetworkAddress` 后自动禁用并重启用网卡） |
| **IPv4 与 DNS** | IP 和 DNS 可分别选择自动、手动或保持原值；支持 DHCP 搭配手动 DNS、地址与掩码快填、冲突预检、变更预览、应用后回读和「回退上次」。通过「配置历史」查看持久化记录 |
| **真实配置与草稿** | 对照当前读数与待应用的修改。切换网卡时按 GUID 保存本次会话的草稿，可逐项恢复或放弃全部。智能粘贴先预览再填表 |
| **管理快填** | 掩码和 DNS 各可保存 8 组自定义值、保留最近使用的 6 组。每组 DNS 支持 1～4 个 IPv4 地址。选择快填只修改对应的手动配置草稿；「整组复制」可配合「智能粘贴」使用 |
| **系统托盘** | 单击图标唤起主窗口，右键切换网卡、查看匹配方案、预览网络环境、恢复 DHCP 或打开工具 |

按 `Ctrl+F` 搜索常用方案，`Ctrl+1`～`Ctrl+9` 按常用列表顺序填入草稿，`Ctrl+Z` 撤销表单编辑，`Ctrl+Enter` 进入应用预览。`Ctrl+O` 打开方案管理，`Ctrl+S` 保存当前配置，`Ctrl+H`、`Ctrl+D`、`Ctrl+L` 分别打开配置历史、DHCP 历史和操作日志。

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

| 工具 | 核心能力 |
|---|---|
| **网卡总览** | 按网卡显示地址、网关、DNS、跃点和默认出口，可收藏、对比两张网卡或双击进入编辑。分流向导在「内网分流路由」窗口中打开 |
| **本机网络状态** | 在诊断窗口查看所选网卡的 IPv4、自动专用地址、DNS 来源和最近配置记录。系统默认出口单独显示，点「刷新默认出口」重新读取路由表 |
| **IPv6 地址与 DNS** | 读取所选网卡的地址、前缀、来源、作用域、网关与 DNS。预览并确认手动地址及 DNS 变更，写入前保存 `ipv6_restore/` 恢复记录，回读不一致时保留无法确认归属的外部修改 |
| **外观与窗口** | 预览并保存浅色、深色、跟随系统或高对比度主题，设置字体、字号和布局密度。再次打开窗口时按当前显示器工作区调整保存的位置 |
| **网络环境** | 将多张网卡、分流和代理组合为命名环境。确认差异后按顺序应用，保留原值用于退出恢复。关闭程序时可选择保留或恢复已加载的活动环境 |
| **配置历史与恢复** | 按网卡 GUID 保存至 `snapshots/`，查看变更前后数据、备注、锁定或另存预设。可将变更设为定时或本次会话有效，选择保留、延长或立即恢复。程序退出后计时停止，重新启动时提示处理遗留计划 |
| **C 网群 Ping 器** | 使用 Win32 `IcmpSendEcho` 并发探测 `x.x.x.1–254`（无外部进程），可调并发数与超时；绿/灰/白三态网格、悬停显示 RTT、点击主机号单点重测并可一键「设为静态 IP」填入主界面，支持复制全部在线 IP |
| **网络连通性诊断** | 一键并发检测默认网关（ICMP）、DNS 域名解析、公网可达性（ICMP 优先，失败自动回退 TCP:53）；支持自定义主机与端口 TCP 连通探测，提供 `22/80/443/445/3306/3389` 快捷按钮 |
| **子网掩码计算器** | 联动 IP、CIDR 和掩码，判断地址归属、网段包含与相邻关系，合并同一父网段下的相邻子网，支持范围转 CIDR。一次最多拆分 256 个子网，每页 32 个，保留最近 12 条记录。填回主窗只更新掩码 |
| **内网分流路由** | 默认保留现有出口。支持多个目标网段及自定义 CIDR，可选持久化。执行前核对网卡身份和路由表，跳过直连与已有条目；取消「保留默认路由」后先添加并验证目标路由，再移除所选网卡的匹配默认路由。支持撤销上次分流、筛选和删除单条路由、查看及复制原始路由表 |
| **DHCP 历史记录** | 自动记录各网卡通过 DHCP 获取的有效 IP/掩码/网关/DNS（持久化至 `dhcp_history.json`，默认保留 50 条，可配置调大为任意正整数或设为无限制）；支持搜索、按网卡筛选、立即采集、一键「填入静态」回填主界面、复制单条/全部与清空确认 |
| **代理与 Hosts 管理** | 代理页区分当前用户 WinINet 与本机 WinHTTP，支持方案、例外列表、用户 PAC、变更预览及按账户恢复原值。Hosts 页支持差异预览、项目分组和重复域名提示，保存或恢复前备份，分别报告文件提交与 DNS 缓存刷新结果 |
| **备份与导入** | 按方案或地点导出本地 JSON，可附带偏好、租约历史和命名环境。导入先校验摘要、预览同名冲突并选择跳过、覆盖或改名，可把源网卡 GUID 重新关联到本机网卡。确认后只更新方案库，附带分区仅归档。主机名、工作组与 MAC 默认排除 |
| **操作日志** | 首次读取 `network_config.log` 的最近 300 行，可按日期、网卡和操作筛选。「导出完整日志」从文件开头按当前筛选条件分块导出，清空筛选可导出全部记录。复制全文上限为 64 MiB。日志轮换默认关闭，手动启用后在本次会话生效 |

---

## 界面与排版设计

视觉定位为 **高对比度 Windows 11 Fluent 实用工具**，所有文本配色均满足 WCAG AA/AAA 对比度标准：

| 规范项 | 配置值 |
|---|---|
| **网格与对齐** | 基准单位 `4 DIP`；窗口边距 `14`、列间距 `14`、行间距 `9`、卡片内边距 `13`；表单行高/按钮高 `30`、状态栏高 `30`；卡片圆角 `6`、控件圆角 `4`；输入框与搜索框统一零纵向内边距，文字精确垂直居中 |
| **字体与字重** | 界面字体 `Noto Serif SC, Source Han Serif SC, 思源宋体, SimSun, Microsoft YaHei UI, serif`（正文 `13.5` / 标题 `14` / 辅助 `12`，统一 `500` Medium 与 `700` Bold 两级高对比字重）；命令行与日志使用 `Consolas, Courier New, monospace` |
| **色彩令牌** | 画布 `#E8EDF3`、卡片 `#FFFFFF`、边框 `#94A3B8`、主文字 `#05080D`、标签 `#111827`、弱化文字 `#334155`、主题强调色 `#0052A8` |
| **DPI 与自适应** | 启动时启用 Per-Monitor-v2 DPI 感知；所有窗口根据 `GetDpiForSystem` + `SPI_GETWORKAREA` 动态钳制在屏幕工作区内，防止高缩放屏截断 |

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
| **界面与图标** | 固定像素 Win32 表单（706×369）与旧版图标 | 响应式 Fluent 网格、思源宋体高对比度排版、Per-Monitor-v2 DPI 自适应、全新深曜石极简图标 |
| **网卡与底层调用** | 依赖 WMI COM 与多处外部调用 | 纯 Win32 `GetAdaptersAddresses` / `SendARP` / `IcmpSendEcho` / `WinINet` + 规范化 `netsh` |
| **配置文件格式** | `ip.dat`（INI 结构，键名被混淆） | `ip.dat`（人类可读 INI 键名），新增 `Location` / `Adapter` / `DHCP` / `Usage` / `UpdatedAt`，兼容导入 `ip_history.txt` |
| **防错与回退** | 直接写入，无冲突预检与快照回退 | 应用前 ARP + ICMP 冲突预检 + 修改前自动快照一键回退 |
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
