<div align="center">

<img src="internal/assets/icon.png" alt="NetShift 图标" width="88" height="88" />

# NetShift

**Windows 网络配置与现场运维工具箱**

简体中文 | [English](README_en.md)

[![Version](https://img.shields.io/badge/version-v0.2.2-0052a8?style=flat-square)](mygo.json)
[![Go](https://img.shields.io/badge/Go-1.27.3-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![UI](https://img.shields.io/badge/UI-mygo%20v0.7.4-1f2937?style=flat-square)](https://github.com/egoist/mygo)
[![Platform](https://img.shields.io/badge/Platform-Windows%2010%201607%2B%20%2F%2011%20x64-0078D6?style=flat-square)](#构建与运行)
[![License: MIT](https://img.shields.io/badge/License-MIT-green?style=flat-square)](LICENSE)

[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/netshift)

[快速上手](#快速上手) | [防火墙](#防火墙) | [界面预览](#界面预览) | [功能清单](#功能清单) | [数据与升级](#数据与升级) | [构建与运行](#构建与运行) | [更新日志](CHANGELOG.md)

</div>

**NetShift** 帮你在 Windows 上切换网络配置、排查连接并管理防火墙。比如，用 Wi-Fi 上网，同时通过有线网卡访问现场设备。你可以按地点保存方案，把多张网卡、分流路由和代理组合成一个网络环境，再按网卡核对服务的访问权限。

**当前源码版本：v0.2.2。** [防火墙](#防火墙)快捷配置支持追加允许来源或仅允许指定来源，改进了虚拟网卡的策略核对、变更预览和回退提示。

[下载已发布的 Windows x64 版本](https://github.com/zihaveaDream/netshift/releases) | [查看版本变化](CHANGELOG.md) | [从当前源码构建](#仅构建便携版)

下载时按发布页标明的版本选择便携版或安装包，使用同页的 `SHA256SUMS.txt` 校验文件。

[![NetShift v0.2.1 主窗口：左侧为生效配置，右侧为 IPv4 与 DNS 草稿](docs/images/network-v0.2.1.png)](docs/images/network-v0.2.1.png)

## 快速上手

适用于 **Windows 10 版本 1607（Build 14393）、Windows 11、Windows Server 2016 及以上 x64 系统**。界面由 [mygo](https://github.com/egoist/mygo) 原生绘制，无需 WebView2。精简版系统需要保留 Direct3D、DirectComposition 和 DirectWrite 组件。

1. **打开程序。** 便携版放在可写目录中运行。首次安装或升级时，先了解[数据目录的选择规则](#数据与升级)。只想排查连接时，直接打开[防火墙](#防火墙)即可。
2. **选对网卡。** 点击左上角的[网卡名称](docs/images/picker-ui6-v0.2.0.png)，核对当前 IP、网关和 DNS。默认优先展示物理网卡，虚拟网卡和 VPN 可在选择窗口中显示。
3. **准备草稿。** 地址和 DNS 分别选择「自动获取」「手动设置」或「保持不变」。例如，路由器分配 IP、手动指定 DNS 时，将地址设为自动、DNS 设为手动。也可使用「智能粘贴」预览并填入剪贴板内容。
4. **保存或应用。** 「存为方案」把草稿带到方案编辑器，确认名称和地点后点「另存为新方案」。要写入网卡，先按下方说明进入管理员模式，再点「预览变更」，核对网卡与差异后确认。
5. **核对结果。** 应用完成后查看回读结果。要恢复旧设置，在「配置历史」中选中记录，先[对比当前值与恢复目标](docs/images/history-compare-v0.2.0.png)，再确认恢复。

> **权限与连接中断**
>
> 默认以普通用户身份启动。修改网卡、路由、系统 Hosts、WinHTTP 或 Windows 防火墙策略需要管理员权限。先保存当前工作，再从[外观与窗口 → 启动、权限与关闭行为](docs/images/startup-v0.2.0.png)或防火墙页选择「请求管理员模式（重启）」。
>
> 未提交的草稿不会带入新实例。重启后核对数据目录、目标网卡和变更范围，再预览并确认。若当前远程会话依赖这些设置，请预先准备本地恢复方式。

## 核心特点

- **一张网卡用预设，多张网卡用环境。** 预设保存同一网卡的多个地址、网关和 DNS。网络环境还能配置跨网卡分流和代理，退出时可保留当前设置或恢复原值。
- **生效值与草稿分开。** 五个主窗口页签共享工作区。切换时保留当前会话的网卡草稿、方案编辑内容和历史筛选条件。左侧复制实际读数，右侧复制尚未提交的输入。
- **按变更范围回读。** 写入前重新识别网卡，保存变更前的配置。写入后核对相应字段，结果与外网连通性分开显示。
- **按网卡检查端口。** 同一程序在 Wi-Fi 和虚拟网卡上可能有不同的入站权限。点击状态查看依据，从端口、连接或事件直接进入关联规则。
- **按任务选择历史。** 查找曾经获取的 IP 用「DHCP 历史记录」，回退网卡设置用「配置历史」，恢复规则用「防火墙 → 备份恢复」，查看程序操作过程用「操作日志」。

## 界面预览

主窗口、预设方案、工具箱及防火墙截图来自 v0.2.1 原生界面的离线渲染。其他功能沿用文件名标注 v0.2.0 的示例。网卡、进程、地址和日志均为构造数据。点击图片可查看原图。

### 防火墙工作区

[端口管理](docs/images/firewall-ports-v0.2.1.png) | [规则管理](docs/images/firewall-rules-v0.2.1.png) | [实时连接](docs/images/firewall-flow-v0.2.1.png) | [访问日志](docs/images/firewall-access-v0.2.1.png) | [备份恢复](docs/images/firewall-backups-v0.2.1.png)

[![实时连接流向图：选中的进程有 47 条入站和 81 条出站连接，左右按对端地址分组](docs/images/firewall-flow-v0.2.1.png)](docs/images/firewall-flow-v0.2.1.png)

本例选中的进程有 **128 条连接**，其中 47 条入站、81 条出站。点击中间的进程卡片可以逐条查看。要检查某个服务允许哪些设备访问，请看[端口管理示例](#端口管理)。

### 主窗口

| 预设方案 | 工具箱 |
| :---: | :---: |
| [![管理和编辑预设方案](docs/images/profiles-v0.2.1.png)](docs/images/profiles-v0.2.1.png) | [![按用途分组的工具箱](docs/images/toolbox-v0.2.1.png)](docs/images/toolbox-v0.2.1.png) |

左侧「当前配置」展示网卡的生效配置，右侧「IPv4 与 DNS」编辑草稿。点击待应用项数可以逐项还原。点击右下角的署名或版本号可打开[关于 NetShift](docs/images/about-v0.2.0.png)。

**单项复制**：[复制生效值](docs/images/copy-live-ui7-v0.2.0.png) / [复制输入值](docs/images/copy-input-ui7-v0.2.0.png) / [复制结果提示](docs/images/copy-toast-ui7-v0.2.0.png)。空值和占位符保留原剪贴板内容。

**地址检查**：[未检测到冲突](docs/images/check-free-ui9-v0.2.0.png) / [检测到冲突](docs/images/check-conflict-ui9-v0.2.0.png) / [检测失败](docs/images/check-error-ui9-v0.2.0.png)。启用「应用前检测 IP 冲突」后，点击「预览变更」或按 `Ctrl+Enter`，程序同时读取网卡配置并用 ARP 和 ICMP 检测首个手动 IPv4 地址。读完网卡即可核对差异或取消，检测结果显示后才能确认写入。设备可能暂时离线或不响应，分配地址前请核对地址分配记录。

地址变更通过回读验证后，提示框上行显示原分配方式和 IP，下行加粗显示生效的分配方式和 IP。地址相同时只显示生效值。将鼠标悬停在底部状态栏可查看网卡名称和完整结果。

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
| [防火墙](#防火墙) | 查看本机端口、按程序追踪连接、管理规则与网络防护设置。按需开启访问日志，保存和恢复防火墙快照。 |
| [配置历史](docs/images/history-compare-v0.2.0.png) | 按网卡保存快照，可对比、恢复、锁定、备注或另存为预设。默认每张网卡保留 30 条普通记录，锁定和待恢复的记录另行保留。支持定时恢复和退出时恢复；定时恢复由运行中的程序执行。退出后遗留的待恢复项会在下次启动时提示处理。 |
| 系统托盘 | 单击图标唤起主窗口。右键可切换网卡，按置顶、匹配、最近、高频和地点查找方案，预览环境切换或恢复 DHCP。关闭到托盘、登录启动默认关闭。 |

[回退上次配置](docs/images/rollback-v0.2.0.png)时，减号标出原值，加号标出目标值。勾选「只看变更」可隐藏相同项。恢复到 DHCP 时，历史 IP 用于对照，最终地址由 DHCP 服务器分配。

### 快捷键

| 作用范围 | 操作 |
|---|---|
| 主窗口 | `Ctrl+O` 打开预设方案，`Ctrl+H` 打开配置历史。 |
| 网络配置页 | `F5` 刷新；`Ctrl+F` 搜索常用方案；`Ctrl+1`～`Ctrl+9` 按列表顺序填入草稿；`Ctrl+Z` 撤销编辑。 |
| 网络配置页 | `Ctrl+S` 将当前草稿带入方案编辑器；`Ctrl+Enter` 打开变更预览；`Ctrl+D` 打开 DHCP 历史；`Ctrl+L` 打开日志。 |
| 防火墙页 | `F5` 刷新；`Ctrl+F` 聚焦当前页的搜索框。焦点在页签栏时，用左右方向键切换子页。`Esc` 优先处理当前弹层和搜索内容，从关联页返回上一级来源。 |
| `Esc` | 优先关闭提示、下拉列表或对话框，或清空聚焦搜索框的内容。再次按下可关闭当前 NetShift 子窗口。从工具箱进入配置历史时返回工具箱，其他主窗口子页返回网络配置。 |

### 高级选项

「仅应用本页设置」只处理当前页的项目，前三个页签提供此操作。「应用」按完整配置处理。

- [IP 地址](docs/images/advanced-ip-v0.2.0.png)：添加、删除和排序多组 IPv4 与掩码。第一组与主窗口同步。
- [网关地址](docs/images/advanced-gateway-v0.2.0.png)：配置多个默认网关和各自的跃点数。
- [DNS 服务器](docs/images/advanced-dns-v0.2.0.png)：与主窗口共用 DNS 模式。仅应用 DNS 页时，保持模式跳过 DNS，自动模式使用系统分配，手动模式按列表顺序写入。**手动列表为空时清除静态 DNS 服务器。**
- [其他功能](docs/images/advanced-other-v0.2.0.png)：读取接口跃点，选择保持、自动或手动（1～9999）；释放或更新 IP 地址、清除 DNS 缓存、打开 Windows 网络连接。

### 预设方案

[方案编辑器](docs/images/profiles-v0.2.1.png)保留附加地址、网关跃点和 DNS 顺序。使用项目地点组织方案，可继承同地点高频方案的掩码、网关与 DNS，再填写本机地址。

- 搜索网卡、地址、网关、DNS、备注或标签，按网卡类型或地点筛选。可收藏、置顶、复制、批量修改地点和识别重复配置。
- 「环境推荐」显示匹配依据，可绑定、忽略或删除规则。接口 DNS 后缀和当前 Wi-Fi 名称默认不参与匹配。按需读取所选网卡后，结果有效期为 2 分钟；新建规则为这两项保存摘要。
- [空方案列表](docs/images/presets-empty-ui7-v0.2.0.png) / [筛选说明](docs/images/presets-help-ui6-v0.2.0.png) / [主窗口空列表](docs/images/main-empty-ui6-v0.2.0.png)。

### 防火墙

首次打开「防火墙」会进入「端口管理」。页面并行读取监听端口和生效入站规则，已有明确依据的结果会先显示，后台继续核对完整策略。排查服务时，先查监听地址，再看目标网卡的入站权限。追查一次具体访问时，可以分别查看当前连接、当时的访问事件和客户端实测记录。

[端口管理](#端口管理) | [规则管理](#规则管理) | [实时连接](#实时连接) | [访问日志](#访问日志) | [备份恢复](#备份恢复)

#### 端口管理

搜索程序或端口，核对协议和本地地址。例如，同一程序的 `TCP 20128` 和 `UDP 20128` 分开显示。TCP 行展示监听，UDP 行展示本地绑定。网卡列展示已连接且有非回环地址的接口，优先显示已关联活动网络的网卡。重名网卡带有区分标识。

[![端口管理：同一端口在 Wi-Fi 与 VMnet8 上的入站权限](docs/images/firewall-ports-v0.2.1.png)](docs/images/firewall-ports-v0.2.1.png)

**读懂网卡列。** 「允许外部访问」「禁止外部访问」对应明确匹配的规则，阻止规则优先。「默认允许访问」「默认禁止访问」来自网络默认动作。「仅特定 IP 访问」限定了来源地址。「仅本机访问」表示只监听回环地址，「此网卡未监听」表示该网卡上没有匹配的绑定。

- **外部访问权限不明**：例如上图的 `TCP 20132`，Wi-Fi 允许访问，但 Windows 未返回 VMnet8 的网络类型。NetShift 核对网卡身份和策略适用范围后，分别按域、专用、公用网络判定。结果和允许来源一致时显示共同结果。示例中只有公用网络放行，点击 [VMnet8 的状态](docs/images/firewall-networks-v0.2.1.png)可逐项对照。
- **访问可能受限**：允许规则另有限制，或同一网卡上多个地址的权限、来源范围不同。点击状态查看各地址的结果，点「查看判定依据」核对完整来源。
- **IPv4 和 IPv6 权限不同**：两种地址族的结果分开展示。仅有 IPv6 通配绑定、双栈能力未明确时，详情显示「IPv4 访问权限不明」。
- **「—」与「权限未知」**：前者表示仍在读取。首次等待达到 500 毫秒时显示已知结果，底部提示「正在读取防火墙策略…」。读取失败时，只有受影响的权限显示「权限未知」。可从底部「查看原因」或「重新读取」。

点击「状态说明」查看[完整状态表](docs/images/firewall-guide-v0.2.1.png)。行内「详情」会固定当前页的位置，后台继续采样，收起后显示最新读数。程序退出或绑定变化时，原详情保留最后一次读数，相关操作停用。

**按网卡配置。** 下面换一个 UDP 绑定示例：保留 Wi-Fi 现状，阻止其他设备通过 VMnet8 访问 `node.exe` 的 `UDP 20128`。

1. 点击该行「配置」，在「程序信息」中核对路径、进程 ID 和绑定地址。进程身份未核实时，程序级配置暂停。
2. 在这个只有两张可用网卡的例子中，勾选「拦截来自未勾选网卡的访问」，只勾选 Wi-Fi，并将它的「调整为」留在「保持不变」。其他未勾选的网卡都会被拦截。若只想修改 VMnet8，也可直接在该行选择「禁止外部访问」。
3. 点击「预览变更」。本例只新增一条针对 VMnet8 的入站阻止规则。核对协议、端口、程序和网卡后再确认；要调整时点「返回修改」。

[查看网卡选择](docs/images/firewall-quick-v0.2.1.png) → [核对本例的变更清单](docs/images/firewall-preview-v0.2.1.png)

要让一台新设备访问服务，在对应网卡选择「添加允许的 IP/网段」，填写来源 IP、地址段或 CIDR，多个条件用英文逗号分隔。例如在 VMnet8 上为 TCP 20128 添加 `192.168.2.196`，预览会列出对应程序、网卡和本机地址。其他来源保留现有权限。已有阻止规则可能拦截该来源时，先查看相关规则。

要限制其他设备访问，选择「仅允许指定 IP/网段」。预览列出新增的阻止规则或需要调整的原有允许规则。对双栈监听只填写 IPv4 来源时，核对清单中的 IPv6 限制。「高级编辑」保留原协议、端口、程序、地址族和网卡范围，可返回快捷配置继续原草稿。「恢复默认」只撤销完全落在所选范围内的例外，覆盖其他地址、共用多张网卡或条件未核实的规则会保留。

#### 规则管理

从端口、连接或日志行点击「规则」，会按来源条件、搜索和手动筛选的交集显示相关规则。点击「全部规则」解除来源并清空当前筛选，返回来源时恢复原筛选和位置。规则详情里的「关联端口」可反查本机端口。

后台核对完整策略期间，规则目录只供浏览。读数就绪后，可新增、编辑、启停或删除可写规则。复杂表单在右侧面板中打开，关闭未保存的编辑时可选择「继续编辑」或「放弃更改」。

只修改规则名称时，预览显示完整的原名称和新名称，访问权限保持不变。调整来源地址时，其他规则也可能允许访问。点「查看规则」可核对相关规则，受保护的规则会保留。

- **筛选与批量操作**：按标签、目标程序或「更多筛选」缩小范围。全选覆盖当前筛选结果的所有页，跳过身份缺失的行。选择栏分别统计可写、只读和隐藏项。隐藏的勾选保留，但不参加本次操作。选择「仅处理可执行项」时，同组依赖步骤一起保留或跳过。
- **本地标签**：可给身份明确的只读规则加标签。名称为 1～14 个字符，批量编辑可保留、添加或移除关联。改色影响全部同名标签。「临时规则」是本地标记，重启后仍保留，需要时手动删除规则。
- **防护设置**：点击右上角的防护状态，查看域、专用和公用网络。点「调整」可修改防护开关及默认入站、出站动作。受管理的项目只供查看。关闭防护、改为默认允许入站或默认阻止出站时会要求再次确认。

**确认和回读。** 扩大程序、端口或地址范围时，先确认影响。预览按执行顺序列出变更前后差异，点击「详情」查看完整条件，在「操作说明」中查看备份与恢复方式。处理冲突后清单更新。策略或标签版本变化时，旧预览失效，请返回核对并重新预览。

写入系统前会保存并校验受影响项目的快照。备份或写前检查失败时停止。结果页的「操作说明」列出各阶段耗时。遇到失败时，先查看原因和已撤销的项目。执行后可用「重新验证」核对回读，标签保存失败可「仅重试标签」；「重试未完成项」重新读取策略并生成新预览。只改本地标签时保留 Windows 规则和访问权限。

#### 实时连接

默认打开[流向图](docs/images/firewall-flow-v0.2.1.png)。按进程名和 PID 选中实例，左侧是入站来源，右侧是出站目标。同方向的相同对端 IP 合并显示，线宽表示连接数，箭头和光点表示发起方向。点击地址、剩余地址或中心卡片查看明细。切到「列表」逐条核对端点、端口、状态和关联规则，两种视图共用筛选和暂停状态。

- 页面每 2 秒采样一次。TCP 优先使用握手信息判断方向，回环和方向未知的连接分别标明。「显示回收中」可查看等待回收的会话。UDP 对端来自最近 30 秒内有方向依据的访问事件，单纯的本地绑定在「端口管理」中查看。
- 同名进程按 PID 区分。程序图标从本地可执行文件异步读取并缓存在内存中，缺少资源时显示通用图标。所选实例失去全部连接后，图中保留最后一次采样，选择其他进程后才切换。由地址推断的网卡在详情中标明，出站规则草稿使用远端服务端口。
- 「连接动态」比较相邻的完整采样，在内存中保留最近 240 条变化。首次采样、恢复显示或采集中断后重新建立基准。采样间隔内开始又结束的短连接可能遗漏。

#### 访问日志

访问日志默认关闭。点击「检测日志来源」查看可用来源、权限以及允许和阻止事件的覆盖情况。「查看设置说明」按来源解释所需条件。重新进入页面、刷新或网络变化会保留上次检测结果。需要更新时点「重新检测」，记录期间可用「记录选项 → 只读重新检测来源」。

1. **选择来源。** Windows 安全日志或防火墙文本日志可用时，选择来源并确认开启。没有可读的防火墙事件时，可用「开启连接观测」每 2 秒采样新建立的 TCP 会话。观测只显示「已建立」，短连接可能遗漏。
2. **核对事件。** 「详情」保留事发时的记录，「规则」按当前策略查找相关规则。方向未知时先选择入站或出站。来源中断时，「重新连接」保留已有记录，可在「记录统计」查看中断和重连情况。
3. **管理记录。** 切换页面时继续记录。内存最多保留最近 2,000 条，包含时间、程序和通信端点等信息，不采集通信正文。确认切换数据源、停止记录或退出程序会清空本次缓存。Windows 的原始日志及审计设置保持原样。

#### 备份恢复

- **备份当前规则**：重新读取本机规则、防护设置和本地标签，范围独立于列表筛选和勾选。缺少来源时会标明「部分备份」。快照不包含网卡 IP 配置、实时会话、访问事件或手动访问记录。
- **恢复与撤销**：「恢复」按快照与当前策略的差异选择目标；「撤销」针对一次已核实的变更。先核对同名规则、替换的网卡和冲突。防护设置默认不恢复，备份范围外的规则默认保留，删除须逐条确认。可选择「仅恢复本地标签」。备份已移除、替换或校验失败时，面板保留原内容并停用相关操作。
- **实际访问记录**：系统回读核对策略，端到端连通性由独立客户端验证。点击备份行的「访问记录」或页首「实际访问记录」，按提示选择记录对象，填写来源、目标、协议、端口和实测结果，区分「新连接」与「既有会话（单独参考）」。默认「未验证」，选择「成功」时填写应用响应或客户端回执。

#### 列表操作与刷新

带箭头的表头按升序、降序、默认顺序循环。先对全部筛选结果排序，再按每页 50、100、200、500 条或「显示全部」展示。切换页签保留各自的排序和分页。策略监听正常时，切页可复用 30 秒内的完整策略，手动刷新会合并正在进行的查询。

端口、规则和实时连接页支持进程筛选。「隐藏系统进程」保留归属不明的记录与通用规则；「仅第三方进程」只显示已识别出非系统路径的程序或规则。规则按目标程序分类，规则来源单独筛选。

### 工具箱

[工具箱](docs/images/toolbox-v0.2.1.png)按用途分为三组，共 14 个入口。名称下的「已打开」表示对应子窗口仍在运行。再次选择代理与 Hosts、网络环境、外观或子网计算器可回到原窗口继续编辑。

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

- **便携版**默认使用 EXE 所在目录。升级前从系统托盘退出旧实例，备份当前数据目录，再将新版本放入原目录。启用「关闭到托盘」时，关闭主窗口后程序仍在运行。
- **新安装**通常使用 `%LOCALAPPDATA%\NetShift`。程序目录内已有 `ip.dat` 或 `ip_history.txt` 时优先沿用原目录。
- **旧版历史**：仅在 `ip.dat` 缺失时导入 `ip_history.txt`。程序先校验源文件备份，保存并回读方案后再归档原文件。跳过的记录会列出数量、行号及原因。

| 文件或目录 | 用途 |
|---|---|
| `ip.dat` | 预设方案库，INI 格式，保存时使用带 BOM 的 UTF-8。 |
| `settings.json` | 外观、语言、窗口位置、方案偏好、快填、推荐记录、代理配置和启动设置等。 |
| `dhcp_history.json` | DHCP 租约、备注、收藏及保留上限。 |
| `environments.json` | 命名环境、活动环境及恢复所需的状态。 |
| `snapshots/`、`ipv6_restore/` | 按网卡存放的配置历史，以及 IPv6 变更前的恢复记录。 |
| `firewall-tags.json` | 本地标签目录、颜色及与规则实例的关联。 |
| `firewall-snapshots/` | 防火墙手动备份、变更前自动快照、执行及撤销记录。 |
| `firewall-access-records.json` | 手动录入的实际访问结果和客户端回执摘要。防火墙访问事件只保留在内存中。 |
| `network_config.log` | 操作日志。轮换开启后，文件达到 5 MiB 时创建备份；已有 10 份备份时停止轮换，原备份保留。 |

### 迁移与备份

**在本机切换数据目录**：选择「迁移至当前账户」，可在重启前取消。目标目录已存在时，程序拒绝覆盖。下次启动时，程序复制上表中的数据及旧版历史，校验后切换目录。防火墙标签、快照和手动访问记录随目录迁移。源文件保留，迁移副本位于新目录的 `backups/before-migration/`。

**将方案带到另一台电脑**：从「备份与导入」选择方案或地点，导出 JSON。目标电脑先预览，再处理重名冲突（跳过、覆盖或改名）和网卡 GUID 映射。确认写入前，程序重新检查源文件与本地方案库，并备份已有的 `ip.dat`。

- 工具箱的方案导出与防火墙备份分开。方案 JSON 不含 Windows 防火墙策略、规则快照、标签或访问记录。导出时请避开上表中的数据文件和快照目录。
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

生成 `build/windows-amd64/netshift.exe`。此命令使用当前工作区，包含未提交的源码。如需保留旧版，请先备份同名 EXE。`-skip-installer` 跳过安装包及 NSIS 下载。正式打包脚本要求输出目录尚未创建，建议两种构建方式使用不同的工作树。

### 离线构建与发布检查

[发布脚本](scripts/release.ps1)需要干净的 Git 工作树、已缓存的 Go 依赖和可用的 NSIS 编译器。脚本从当前提交提取源码，运行筛选后的测试、`go vet` 和 `mygo vet`，构建便携版与安装包，检查 PE 文件头、主程序架构和版本，生成 SHA-256 清单。

```powershell
# 在独立的 PowerShell 7 会话中运行，关闭本机诊断和截图开关
$env:NETSHIFT_FW_READONLY = $env:NETSHIFT_FW_RENDER = ''

# 下列命令二选一。仅验证和暂存，输出位于 .tmp/release-*/windows-amd64/
pwsh -NoProfile -File scripts/release.ps1 -StageOnly

# 正式生成本地产物，要求 build/windows-amd64 目录尚不存在
pwsh -NoProfile -File scripts/release.ps1
```

正式输出位于 `build/windows-amd64/`。脚本只生成本地文件，上传至 GitHub Releases 由维护者单独执行。

| 文件 | 用途 |
|---|---|
| `netshift-v0.2.2.exe` | 独立运行的便携版 |
| `netshift-setup-v0.2.2-amd64.exe` | Windows x64 安装包 |
| `SHA256SUMS.txt` | 上述两个文件的 SHA-256 |

在下载目录中计算文件哈希，逐项比对同一版本的校验清单：

```powershell
Get-FileHash -Algorithm SHA256 -LiteralPath .\netshift-v0.2.2.exe, .\netshift-setup-v0.2.2-amd64.exe
Get-Content -LiteralPath .\SHA256SUMS.txt
```

### 调试与验证开关

- `NETSHIFT_NO_ELEVATE=1`：禁用应用内请求管理员重启的入口。
- `NETSHIFT_LIVE=1`：启用本机网卡等只读测试，输出可能包含实际地址和硬件标识。
- `NETSHIFT_FW_RENDER`：指定新的空目录绝对路径，由[防火墙离线测试](internal/ui/fw_polish_test.go)把构造数据渲染为原生界面截图。
- `NETSHIFT_FW_READONLY=1`：单独启用 Windows x64 的 `TestFirewallReadOnlyCounts`，汇总本机日志来源、套接字及策略读取情况。常规离线测试保持此变量未设置。
- `NETSHIFT_SHOTS`：指定 `TestCaptureFrames` 的截图目录。使用绝对路径可避免 Go 测试工作目录影响输出位置。这个通用夹具的版本文字固定为 v0.2.0。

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
- [internal/firewall](internal/firewall)：监听与连接采样、策略判定、规则变更、标签、快照及实际访问记录。界面入口见 [fw_workspace.go](internal/ui/fw_workspace.go)。
- [internal/netdiag](internal/netdiag)、[internal/pingfan](internal/pingfan)、[internal/subnet](internal/subnet)：连通性诊断、群 Ping 和子网计算。
- [internal/launch](internal/launch)、[internal/hostsys](internal/hostsys)、[internal/macaddr](internal/macaddr)：单实例、权限、计算机设置与 MAC 管理。
- [打包说明](#构建与运行)、[发布脚本](scripts/release.ps1)、[界面图片](docs/images)：本地构建、离线核验和不同版本的截图。

---

## 与原版差异

NetShift 的交互灵感来自 kn007 的《IP 地址修改器 5.0 重制版》。本项目使用 Go 和 mygo 独立实现 Windows x64 应用，沿用多网卡选择和分组编辑方式，并增加按地点管理的方案库、多网卡环境、分流向导、按网卡保存的配置历史和防火墙工作区。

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
  Crafted By <strong>OAyy</strong><br>
  Original Inspiration By <strong>kn007</strong>
</div>
