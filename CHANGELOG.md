# Changelog

All notable changes to **NetShift** will be documented in this file.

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
