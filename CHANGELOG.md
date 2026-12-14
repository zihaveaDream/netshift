# Changelog

All notable changes to **NetShift** will be documented in this file.

## [v0.2.0] - Unreleased

- 开发版本、打包元数据与离线截图版本统一为 `v0.2.0`。各模块的实施范围和验收要求见 [v0.2.0 实施规划](docs/v0.2.0-implementation-plan.md)。
- 预设编辑器保留附加地址、掩码、网关跃点和 DNS 顺序，提交前逐字段校验临时文件。
- 迁移旧版历史时先校验备份，写入失败保留源文件和备份。异常记录按行号提示，重试复用内容一致的备份。
- 分流默认保留现有出口，执行前核对目标与预览。异常时只撤销本次确认新增或移除的条目。
- 静态配置增加按范围回读；迟到、过期和取消的结果不再覆盖界面。仅完整验证成功的静态应用计入方案使用次数。
- DHCP 历史增加分页、筛选复制与保存失败回滚。预设及历史保存时保护已存在的同名临时文件。操作日志改为分块尾读，支持按需加载和区分复制范围。
- IP、DNS 和接口跃点分别选择保持、自动或手动模式。统一预览和执行路径，按网卡身份核对实际值，保留其他网卡和未提交的 DNS 草稿。
- 网卡设置变更前保存持久快照，支持对比、恢复、锁定、备注和临时配置计时。恢复未通过验证时保留待恢复记录。
- 启动阶段并行加载，网卡状态通过 Windows 通知与轮询更新，驱动分类按 GUID 缓存。
- 增加多网卡环境、网卡总览、两卡对比和分流向导。环境切换保留原始配置，退出时可恢复或保留当前环境。
- DHCP 历史支持按网卡身份关联、收藏、备注、租约时间、合并查看和筛选导出。导出以点击时的记录为准。
- 主窗口按宽度切换布局，按网卡保留草稿，支持差异恢复、智能粘贴和快捷键。修正逐键输入 CIDR 时提前转换前缀的问题。
- 新增方案偏好、匹配依据、托盘分组、主题、字体与多显示器位置记忆。不同模块按最新设置分别提交，避免旧缓存覆盖其他偏好。
- DHCP 历史按版本串行写入，拒绝迟到的旧版本。操作日志支持筛选、完整导出和按会话启用轮换。

## [v0.1.3] - 2026-12-02

### Features / 新功能
- **DHCP 历史记录（默认 50 次，支持调大或无限制）**：
  - 自动采集各网卡通过 DHCP 获取的有效 IPv4 租约（时间、网卡名与类型、MAC、IPv4、子网掩码、默认网关、DNS 及触发来源），自动过滤 `169.254.x.x` APIPA 无效地址与虚拟/VPN 网卡噪音（全机无物理网卡时自动兜底）；按网卡分别去重防刷屏，并在「恢复自动获取」「应用 DHCP 方案」「快照回退」「更新 IP」与「立即采集当前」时精确记录。
  - 持久化至同级目录 `dhcp_history.json`（带 UTF-8 BOM 防旧版记事本乱码，原子写入，损坏自动备份隔离），程序重启不丢失历史记录与上限配置。
  - 在主界面 IPv4 属性区与工具箱新增「DHCP 历史记录」入口，提供独立管理窗口：默认保留最新 **50 条**，支持设为任意正整数（不设人为上限）或勾选「无限制」永不裁剪；内置关键词搜索、按网卡筛选、一键「填入静态」复用至主界面、单条/全部复制、单条删除与二次确认清空。
- **内网分流路由支持多网段同时选择与批量添加**：
  - 分流路由配置界面升级为双列候选网段多选勾选区，可一次性同时勾选多个内网网段（例如同时访问 `10.0.0.0/8` 与 `172.16.0.0/12`），并支持继续手动追加任意自定义网段（同时兼容「网段 + 掩码下拉」与直接输入 CIDR 如 `172.16.0.0/12`、`10.20.30.40/24`，自动归算网络地址防止主机位错误）。
  - 删除默认路由 `0.0.0.0/0` 仅执行一次（未勾选保留默认路由时），随后自动去重并为每个非直连网段依次生成并执行 `route add <net> mask <mask> <gw> [if <idx>] [-p]`；与当前网卡同网段的条目自动标记「直连 · 跳过添加」。命令预览区实时展示全部待执行命令，执行后完整写入 `network_config.log` 并刷新 IPv4 路由表。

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
- **IPv4 路由表管理与系统命令输出乱码**：修复打包版可执行文件因内嵌 `<activeCodePage>UTF-8</activeCodePage>` 清单导致进程内 `CP_OEMCP` 被覆写为 `65001`，进而把中文 Windows 子进程（`route print -4`、`netsh`、`ipconfig` 等）输出的 CP936/GBK 字节误按 UTF-8 解码的问题（例如路由表直连网关 `在链路上` 显示为 `▯▯▯▯·▯▯`）。新增多候选代码页控制台解码器 `netcfg.DecodeConsole`，优先从注册表 `HKLM\SYSTEM\CurrentControlSet\Control\Nls\CodePage` 读取不受清单覆写的真实 `OEMCP`/`ACP` 并进行严格/宽松两阶段转换。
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
