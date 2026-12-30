# Changelog

All notable changes to **NetShift** will be documented in this file.

## [v0.2.2] - 2026-12-30

### 防火墙 / Firewall

- 快捷配置区分「添加允许的 IP/网段」和「仅允许指定 IP/网段」。追加来源时保留其他来源的权限，仅允许指定来源时检查原有的独立放行规则。
- 修正虚拟网卡缺少网络类型时的适用性判断，排除监听占位地址和明确不匹配的应用包规则。
- 精简变更预览，显示执行阶段和耗时。回退后保留原始失败原因及可继续修改的快捷配置草稿。
- 减少重复读取，按原生标识核对规则和筛选器，证据不完整时使用完整策略复核。
- 只改规则名称时，预览显示完整的新旧名称，访问权限保持不变。
- 规则加载期间可填写端口配置或新增规则。预览按钮上方显示加载状态，加载失败可在原表单重试并保留草稿。

### 配置历史 / Configuration history

- 点击「对比」后在只读弹窗中查看当前配置和恢复目标。按 Esc 或点击「关闭对比」回到原来的筛选结果和列表位置。

## [v0.2.1] - 2026-12-24

[中文使用说明](README.md#防火墙) | [English guide](README_en.md#firewall) | [界面预览](README.md#防火墙工作区)

本节从 2026-12-24 的版本记录起，包含截至 2026-12-28 的工作区更新。公开下载版本以 [GitHub Releases](https://github.com/zihaveaDream/netshift/releases) 为准。

### 新增 / Added

- **防火墙工作区**：主窗口新增独立入口，包含端口管理、规则管理、实时连接、访问日志、备份恢复。可以从端口、连接或事件查看相关规则，再返回原筛选和位置。
- **端口管理**：按程序、协议和本地端口汇总监听与绑定，逐网卡、逐地址判断入站权限。支持快捷配置、指定来源 IP 或网段、切换高级编辑和按范围恢复默认。
- **规则与网络防护**：查看规则来源、条件和只读原因，支持新增、编辑、启停、删除、批量操作和本地标签。可分别查看或调整域、专用、公用网络的防护开关与默认动作。
- **实时连接**：默认以流向图展示每个进程的入站来源和出站目标，支持按 PID 选择进程、查看对端明细、暂停显示和切换列表。程序图标在后台读取。
- **访问日志**：手动检测并选择 Windows 安全日志、防火墙文本日志或 TCP 连接观测。区分允许、阻止与已建立。支持中断提示、保留记录重连和查看记录统计。
- **变更与恢复**：按执行顺序预览前后差异，处理冲突和依赖项。写入前自动保存并校验快照，写入后回读。支持手动备份、选择性恢复、撤销、仅恢复标签和独立记录实际访问结果。

### 调整 / Changed

- **网络配置**：点击「预览变更」时并行读取网卡配置和执行已启用的 IP 冲突检测。读取完成即可核对差异，预检结束后可确认写入。验证成功后，上下两行对照原地址与生效地址，相同地址只显示一次。
- **读取和刷新**：端口和生效规则并行读取，后台补全持久策略、规则条件及标签。首次等待达到 500 毫秒时，显示已知数据和一条读取提示。局部错误只影响相关权限。
- **虚拟网卡判定**：网络类型缺失时，核对网卡身份和策略适用范围，按三类网络分别比较动作和完整来源范围。一致时显示共同结果；有差异或依据不足时显示「外部访问权限不明」，读取失败时显示「权限未知」。
- **界面与键盘**：五页列表共用排序和分页，常用操作保持可见。复杂编辑使用右侧面板，关闭弹窗后恢复原控件焦点。防火墙页支持 `F5` 刷新、`Ctrl+F` 定位搜索和 `Esc` 分层返回。主窗口和工具箱统一了长提示的分行方式。

### 修复与保护 / Fixed

- 修复从 DHCP 切回静态 IP 时误报「配置在预览后已变化」的问题。写入前按预览时的分配方式、地址和掩码核对网卡状态。
- 修复防火墙原生规则列表的释放方式。缺少所需的 COM 或规则释放入口时，程序返回读取错误。
- 关联来源、搜索与筛选共同决定批量范围。隐藏项与身份缺失项排除在操作范围外，同名规则和网卡按各自标识区分。
- 快捷配置与高级编辑往返时保留程序、协议、端口、网卡及标签草稿。扩大范围时重新确认；关闭未保存的编辑时可以继续编辑或放弃更改。
- 进程退出、网卡变化、规则或备份被移除时保留原详情，停用失效操作。策略或标签变化后旧预览停止接受确认。重试未完成项会重新读取并生成预览。
- 多地址权限按完整来源区间比较。已结束连接、方向未知的事件和缺失的协议或进程标识分别处理。手动访问记录默认未验证，成功时要求应用响应或客户端回执。

### 升级与数据 / Upgrade and data

- 升级便携版前，从托盘退出旧实例并备份[当前数据目录](README.md#数据与升级)。写入 Windows 防火墙策略需要管理员权限，主动重启后重新预览和确认操作。
- 本机目录迁移包含 `firewall-tags.json`、`firewall-snapshots/` 和 `firewall-access-records.json`。工具箱的方案导入只更新方案库。访问事件最多在内存中保留 2,000 条，停止记录或退出后清空。

### English summary

- **Network configuration:** fixed a false configuration-change warning when switching from DHCP to a static IP. The optional conflict check now starts alongside the adapter read. A compact notification compares the previous and verified addresses.
- **Firewall stability:** release native rule lists with their original policy store handle and report missing COM or cleanup functions as read errors.
- **Inspect services:** compare inbound access per adapter and address. When Windows omits a network category, NetShift checks the adapter and compares profile decisions and allowed source ranges. The UI distinguishes inconclusive results from read failures.
- **Manage policy:** follow related rules, filter and tag them, or review network protection settings. Batch actions exclude hidden selections. Quick and advanced editing preserve the original scope and drafts.
- **Trace connections:** switch between a process flow graph and a list. Opt into event logging or TCP observation separately. Reconnecting retains events; an observed TCP session is distinct from an allow or block decision.
- **Review and recover:** resolve conflicts before applying changes, verify the affected items by read-back, and retry unfinished changes through a new preview. Restore selected items or tags from a snapshot and record client tests separately.
- **Upgrade:** exit the previous instance and back up the [active data folder](README_en.md#data-and-upgrades). Migration includes firewall tags, snapshots and manual access records. The live log holds up to 2,000 events in memory.

## [v0.2.0] - 2026-12-15

[下载 v0.2.0](https://github.com/zihaveaDream/netshift/releases/tag/v0.2.0) | [对比 v0.1.3 与 v0.2.0](https://github.com/zihaveaDream/netshift/compare/v0.1.3...v0.2.0)

[中文使用说明](README.md) | [English guide](README_en.md)

### 新增 / Added

- **多网卡环境**：组合多张网卡的地址、DNS、跃点、分流路由和代理配置，保存与应用分开操作。切换前逐项预览差异，退出时选择恢复原值或保留现状。
- **配置历史**：变更前按网卡保存快照。支持字段对比、锁定、备注、另存方案、定时恢复和退出时恢复。重启后提示处理遗留恢复任务。
- **网卡总览与分流向导**：显示系统默认出口、跃点组成及缺失项，可并排对比两张网卡。向导按 ① 选择网卡与网段、② 核对精确计划、③ 查看执行结果组织，支持保存命名组合。
- **IPv6 管理**：查看地址来源、作用域、网关和 DNS，预览手动地址及 DNS 变更，写入前保存恢复记录，写入后回读核对。
- **备份与导入**：选择方案或地点导出 JSON，可附带偏好、DHCP 历史和命名环境。支持校验、同名冲突处理、跨机网卡映射和写入前备份。导入范围为方案库。
- **界面与启动**：新增简体中文和英文切换、主题、强调色、字重、字体、布局密度、多显示器窗口位置记忆、关闭到托盘和当前账户登录启动选项。

### 调整 / Changed

- **网络配置**：IPv4、DNS 和接口跃点独立选择保持、自动或手动。支持 DHCP 搭配手动 DNS。按网卡保留会话草稿，支持智能粘贴、掩码与 DNS 快填、撤销和逐项还原。
- **主窗口与工具箱**：四个主页签共享一个窗口。工具箱按连接与诊断、配置与切换、系统与维护分组。重复打开编辑窗口时保留相关草稿，`Esc` 先处理当前弹层或搜索内容，再关闭子窗口。地址输入尊重所选字体。
- **预设方案**：保留附加地址、网关跃点和 DNS 顺序。支持按网卡类型筛选、收藏、置顶、颜色标签、批量改地点及本地推荐。可选的 DNS 后缀和 Wi-Fi 名称匹配按需读取，新建规则保存摘要。
- **DHCP 历史**：两行摘要突出 IPv4，点击行首箭头展开获取次数、租约和网卡标识。新增分页、合并同配置、收藏、备注、按筛选范围复制与导出。导出使用选择目标文件前已确定的记录。
- **分流与诊断**：默认保留现有出口。多网段选择、网关、路由选项分开排列，长清单独立滚动。诊断区分所选网卡和系统实际出口。群 Ping 无应答时显示未知。子网计算增加归属、关系、相邻合并、分页拆分和范围转换。
- **代理与 Hosts**：分开处理用户 WinINet 和本机 WinHTTP，支持本地方案和按账户恢复原值。Hosts 支持项目分组、重复域名筛选、差异预览和版本备份。文件提交和 DNS 刷新分别显示结果。
- **日志与性能**：启动时并行加载本地数据，结合 Windows 通知和轮询刷新网卡。日志从末尾分块读取，支持加载更早记录、筛选、取消导出和按会话开启轮换。

### 修复与保护 / Fixed

- 保存、改名、删除和旧版导入时核对源文件及备份，失败时保留原始数据。串行提交 DHCP 历史，防止较早的异步结果覆盖新记录。
- 应用前重新核对网卡身份和变更计划，回读时按目标字段比对。回退时优先展示差异，保护操作期间发生的外部修改。
- 分流跳过已有与直连条目，核对新增项后再处理指定默认路由。失败或撤销时只处理本次确认修改的条目。
- 修复逐键输入 CIDR 时前缀被提前转换、快填缩短 DNS 列表后旧值残留，以及重复域名较多时 Hosts 列表被挤出窗口的问题。
- 更换备份路径、导入身份选项或 IPv6 草稿后，失效的预览停止接受确认。连续复制时更新同一条反馈，空值和占位符保留剪贴板原值。

### 升级与构建 / Upgrade and build

- 默认以普通用户身份启动，修改系统配置前按需请求 UAC 重启。先保存草稿，重启后重新确认操作。重复启动会唤起相同数据目录的现有实例。
- 便携版默认使用程序目录，新安装通常使用 `%LOCALAPPDATA%\NetShift`。应用可在下次启动时迁移数据并校验副本。升级前备份旧目录，降级时配合原版本的数据使用。
- 构建使用 Go 1.27.3 和 mygo v0.7.4。[本地发布脚本](scripts/release.ps1)负责筛选测试、静态检查、打包、PE 校验和 SHA-256 清单。

### English summary

- **Configure and recover:** edit IPv4, DNS and interface metrics independently. Compare snapshots, schedule restores, configure manual IPv6 addresses and switch multi-adapter environments.
- **Inspect and troubleshoot:** compare adapters, review the default route, use the guided split-routing workflow and inspect expandable DHCP leases. The proxy and Hosts editors now show changes and recovery options.
- **Use the workspace:** switch between four tabs, keep per-adapter drafts, preview pasted data and use custom quick fills. Press `Esc` to dismiss an overlay or close the active child window.
- **Upgrade:** back up the existing data folder before switching versions. NetShift starts without requesting elevation. Save drafts before an administrator restart. JSON import updates only profiles; preferences, leases and environments are archive-only sections.
- **Build:** the Windows x64 packaging script checks committed sources and produces a portable executable, an installer and checksums. See [Build and run](README_en.md#build-and-run) for prerequisites and commands.

## [v0.1.3] - 2026-12-02

### Features / 新功能
- **DHCP 历史记录（默认 50 次，支持调大或无限制）**：
  - 自动采集各网卡通过 DHCP 获取的有效 IPv4 租约（时间、网卡名与类型、MAC、IPv4、子网掩码、默认网关、DNS 及触发来源），自动过滤 `169.254.x.x` APIPA 无效地址与虚拟/VPN 网卡噪音（全机无物理网卡时自动兜底）；按网卡分别去重防刷屏，并在「恢复自动获取」「应用 DHCP 方案」「快照回退」「更新 IP」与「立即采集当前」时精确记录。
  - 持久化至同级目录 `dhcp_history.json`（带 UTF-8 BOM 防旧版记事本乱码，原子写入，损坏自动备份隔离），程序重启不丢失历史记录与上限配置。
  - 在主界面 IPv4 属性区与工具箱新增「DHCP 历史记录」入口，提供独立管理窗口：默认保留最新 **50 条**，支持设为任意正整数（不设人为上限）或勾选「无限制」永不裁剪；内置关键词搜索、按网卡筛选、一键「填入静态」复用至主界面、单条/全部复制、单条删除与二次确认清空。
- **内网分流路由支持多网段同时选择与批量添加**：
  - 分流路由配置界面升级为双列候选网段多选勾选区，可一次性同时勾选多个内网网段（例如同时访问 `10.0.0.0/8` 与 `172.16.0.0/12`），并支持继续手动追加任意自定义网段（同时兼容「网段 + 掩码下拉」与直接输入 CIDR 如 `172.16.0.0/12`、`10.20.30.40/24`，自动归算网络地址防止主机位错误）。
  - 删除默认路由 `0.0.0.0/0` 仅执行一次（未勾选保留默认路由时），随后自动去重并为每个非直连网段依次生成并执行 `route add <net> mask <mask> <gw> [if <idx>] [-p]`；与当前网卡同网段的条目自动标记「直连，跳过添加」。命令预览区实时展示全部待执行命令，执行后完整写入 `network_config.log` 并刷新 IPv4 路由表。

---

## [v0.1.2] - 2026-12-02

### Features / 新功能
- **虚拟/VPN 网卡一键屏蔽开关与智能排序**：
  - 结合注册表网卡类 `Characteristics`（`NCF_PHYSICAL`/`NCF_VIRTUAL`）、`IfType` 与驱动名称/组件 ID，精准识别物理 Wi-Fi、物理有线、VPN/隧道（WireGuard、Wintun、OpenVPN、Tailscale、Clash/Mihomo、Sing-box、EasyConnect、Cisco AnyConnect、Fortinet、ZeroTier 等）及虚拟网卡（VMware VMnet、VirtualBox、Hyper-V vEthernet、WSL、Docker、Wi-Fi Direct Virtual、蓝牙 PAN 等），同时不误杀虚拟机内 PCI 主网卡。
  - **优先排序**：默认按「物理网卡优先于虚拟/VPN 网卡 → 已连接且有可用 IPv4 优先于已连接无 IP 与已断开 → 物理层 Wi-Fi 优先于有线以太网 → 名称稳定序」排列；并在硬件信息栏准确显示「Wi-Fi / 以太网 / VPN / 隧道 / 虚拟网卡」。
  - **一键屏蔽与按需获取开关**：启动默认屏蔽虚拟/VPN 网卡（若机器无物理网卡则自动兜底展示）；在主界面「选择硬件」面板新增开关按钮（`显示虚拟/VPN (N)` / `屏蔽虚拟/VPN`），点击显示时弹窗询问是否将虚拟/VPN 网卡加入列表，开启后可随时一键重新屏蔽；ARP 冲突预检始终保留全部本机 MAC（含已隐藏虚拟网卡）以防误报。

### Compatibility / Windows 10 兼容性优化
- **明确最低支持基线与启动预检**：完成 PE 导入表、Go 1.27 运行时与 `mygo v0.7.4` 底层 Win32/D3D11/DirectWrite 审计，确认最低支持 **Windows 10 版本 1607 (Build 14393) / Windows Server 2016 及以上 64 位系统**（含 Win10 LTSC / Win11，免 WebView2/.NET/VC++，无独立显卡自动回退 WARP 软件渲染）。新增基于 `ntdll!RtlGetVersion` 与核心图形 DLL 探测的启动预检，不满足条件时弹出中文诊断说明（支持 `NETSHIFT_SKIP_COMPAT=1` 调试跳过）。
- **DPI 三级降级与工作组原生 Win32 化**：`EnableDPIAwareness` 补充 `shcore.dll!SetProcessDpiAwareness`（适配 Win10 1607 LTSB）；`WorkAreaDIPs` 补充 `GetDeviceCaps(LOGPIXELSX)` 降级；`JoinWorkgroup` 优先调用原生 `netapi32.dll!NetJoinDomain` 摆脱 PowerShell 强依赖（失败时再回退 `Add-Computer`）；全项目 `iphlpapi.dll` 等改为 `windows.NewLazySystemDLL` 并补齐 `.Find()` 守卫。

### Bug Fixes / 问题修复
- **根治方案列表及全链路文件中文乱码**：新增统一文本解码器 `netcfg.DecodeText`，完整支持 UTF-8（带/不带 BOM）、UTF-16LE/BE（带 BOM）、系统 ANSI/GBK（CP936/GB18030）以及 GBK + UTF-8 混合编码行；统一覆盖 `ip.dat`（方案加载）、`ip_history.txt`（历史导入）、`network_config.log`（操作日志）与系统 `hosts`，并让 `DecodeConsole` 同步兼容 UTF-16 BOM。
- **防止旧版记事本破坏 `ip.dat` 与旧版混淆文件隔离**：`ip.dat` 保存时自动写入 UTF-8 BOM（兼容 Win10 1607–1809 旧版记事本编辑）；对仅含未知混淆键的旧版不兼容 `ip.dat` 自动备份为 `ip.dat.bak-<时间戳>` 并提示，避免产生空白乱码方案；兼容常见手写别名键（`IP`/`Mask`/`Gateway`/`DNS1`/`DNS2`）；方案列表超长中文名增加省略号防裁切。

---

## [v0.1.1] - 2026-11-26

### Bug Fixes / 问题修复
- **DHCP 切换与网卡状态自动同步**：修复在 Windows 10/11 上由手动静态 IP 切换为自动获取（DHCP）后，因租约获取延迟导致网络适配器下拉框与状态徽章停留在「无 IP」、必须手动点击「刷新数据」的问题。现改为非阻塞后台轮询（不占用 `busy` 锁定按钮，最长 12 秒，受世代号与窗口关闭自动取消保护），获取有效非 APIPA IPv4 后即时同步下拉框、徽章、表单、高级页与系统托盘；同步覆盖预设切换、高级配置应用、快照回退、启用/禁用网卡及修改/还原 MAC 等场景。
- **IPv4 路由表管理与系统命令输出乱码**：修复打包版可执行文件因内嵌 `<activeCodePage>UTF-8</activeCodePage>` 清单导致进程内 `CP_OEMCP` 被覆写为 `65001`，进而把中文 Windows 子进程（`route print -4`、`netsh`、`ipconfig` 等）输出的 CP936/GBK 字节误按 UTF-8 解码的问题（例如路由表直连网关 `在链路上` 显示为乱码）。新增多候选代码页控制台解码器 `netcfg.DecodeConsole`，优先从注册表 `HKLM\SYSTEM\CurrentControlSet\Control\Nls\CodePage` 读取不受清单覆写的真实 `OEMCP`/`ACP` 并进行严格/宽松两阶段转换。
- **Hosts 文件 ANSI/GBK 注释兼容**：读取系统 `hosts` 文件时若检测到非 UTF-8 编码，自动按系统控制台代码页解码，避免中文注释乱码。

### Docs & Chore / 文档与仓库
- 新增 MIT 许可证（`LICENSE`），在中英文 README 中补充 License 与 Awesome MyGo 徽章。
- 新增 `CHANGELOG.md` 并将版本号升级至 `v0.1.1`。

---

## [v0.1.0] - 2026-11-25

### Initial Release / 首次发布
- 基于 Go 1.27 + `mygo` 原生 GPU 渲染发布首个正式版本。
- 支持网卡启停与信息复制、IPv4 静态/DHCP 与多 IP/多网关/多 DNS/跃点数管理、ARP + ICMP IP 冲突预检与修改前快照一键回退。
- 支持按项目地点管理预设方案与同地点配置继承、内网分流路由与可视化 IPv4 路由表管理、连通性诊断与 TCP 端口探测、254 主机并发 ICMP 群 Ping、CIDR 子网计算器、系统代理与 Hosts 快捷管理、系统托盘快捷切换及操作审计日志。
- 修复 `netsh` `set/add address` 非法 `validate=no` 参数并增强 `netsh` 输出错误检测与 DHCP 幂等切换。
