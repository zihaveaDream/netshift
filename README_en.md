<div align="center">

<img src="internal/assets/icon.png" alt="NetShift Icon" width="88" height="88" />

# NetShift

**A Lightweight, Native, High-Contrast Windows Network Configuration & Field Operations Toolbox**

[简体中文](README.md) | English

[![Version](https://img.shields.io/badge/version-v0.2.0-0052a8?style=flat-square)](mygo.json)
[![Go](https://img.shields.io/badge/Go-1.27.3-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![UI](https://img.shields.io/badge/UI-mygo%20v0.7.4-1f2937?style=flat-square)](https://github.com/egoist/mygo)
[![Platform](https://img.shields.io/badge/Platform-Windows%2010%201607%2B%20%2F%2011%20x64-0078D6?style=flat-square)](#build-and-run)
[![License: MIT](https://img.shields.io/badge/License-MIT-green?style=flat-square)](LICENSE)

[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/netshift)

[Key Features](#key-features) · [Screenshots](#screenshots) · [Feature Overview](#feature-overview) · [Build and Run](#build-and-run) · [Project Structure](#project-structure) · [Comparison](#comparison-with-the-original) · [Acknowledgements](#acknowledgements)

</div>

---

**NetShift** is inspired by **kn007's IP Address Modifier 5.0 Remastered**, rebuilt from scratch in Go 1.27 with [mygo](https://github.com/egoist/mygo) native GPU-rendered UI. It integrates multi-subnet engineering workflows (**site-based profile inheritance, intranet split routing, and audit logging**) and extends them with **IP conflict pre-checks, automatic pre-change snapshot rollback, connectivity diagnostics, structured IPv4 route management, Windows system proxy & Hosts editing, and quick system-tray switching**.

- Development version: `v0.2.0` ([implementation plan](docs/v0.2.0-implementation-plan.md) · [changelog](CHANGELOG.md))

---

## Key Features

- **Native GPU Rendering, Zero Runtime Overhead**: Built with Go and `mygo` (no Electron or WebView). Calls native Win32 APIs (`GetAdaptersAddresses`, `SendARP`, `IcmpSendEcho`, `NetJoinDomain`, `WinINet`) and hidden system commands directly. Supports **Windows 10 1607 (Build 14393) / Windows Server 2016 and later (x64)**, including Win10 LTSC and Windows 11, with zero WebView2/.NET/VC++ runtime dependency and automatic WARP software rendering fallback.
- **Physical-First Sorting & One-Click Virtual/VPN Filter**: Combines registry driver `Characteristics` (`NCF_PHYSICAL`/`NCF_VIRTUAL`), `IfType`, and driver/name rules to accurately classify physical Wi-Fi, physical Ethernet, VPN/tunnel, and virtual adapters. Hides virtual/VPN adapters by default and prioritizes connected Wi-Fi and physical Ethernet first, with a one-click toggle and confirmation dialog to include or re-hide virtual/VPN adapters on demand.
- **Preflight and rollback**: Check for static IP conflicts using ARP and ICMP. NetShift snapshots the adapter before writing. Compare the current and proposed values before confirming a rollback.
- **Multi-Site Presets, DHCP History & Multi-Subnet Split Routing**: Organizes saved profiles by **Site / Location** with one-click inheritance of mask, gateway, and DNS; automatically tracks **DHCP Lease History** per NIC (defaults to 50 entries, configurable to any higher limit or unlimited, with one-click fill to static IP); built-in **Split Routing** supports selecting **multiple target subnets at once** (e.g. `10.0.0.0/8` + `172.16.0.0/12`) plus custom CIDR additions, direct-subnet detection, live command preview, and structured IPv4 route filtering & deletion.
- **All-in-One Diagnostics & Operations Toolbox**: Includes a 254-host concurrent ICMP C-class ping scanner (fill the selected address into the main draft), concurrent Gateway/DNS/Internet/TCP-port diagnostics, CIDR subnet mask calculator, WinINet system proxy toggle, and visual `hosts` editor (preserves original comments and creates an automatic backup on first save).
- **System tray**: View the active adapter, choose a pinned, matching, recent or frequently used preset, preview an environment switch, or restore DHCP.
- **Appearance**: The default is a system sans-serif font with monospaced address fields. Choose a theme, accent color, weight, font size and layout density.
- **Legacy Migration & Mojibake-Free Encoding**: Built-in unified text decoder (`UTF-8`, `UTF-8 BOM`, `UTF-16LE/BE BOM`, `GBK/CP936`, and mixed-encoding lines) keeps Chinese text clean across `ip.dat` (saved with UTF-8 BOM for older Win10 Notepad safety), `ip_history.txt`, `network_config.log`, and system `hosts`.

---

## Screenshots

> The four main tabs, adapter overview, rollback comparison, quick fill, advanced options and Hosts manager are native `v0.2.0` offline renders with synthetic adapter data. The other screenshots show the `v0.1.3` design.

### Main Window

Network, Profiles, History and Toolbox are tabs in the same window. Switching tabs preserves the adapter draft, profile edits and history filters. Use Ctrl+O for Profiles, Ctrl+H for History and Esc to return to Network. Click the author credit or version at the bottom right to open About NetShift.

Click the adapter name to [switch adapters](docs/images/picker-ui6-v0.2.0.png). Live readings and profiles are on the left, and the IPv4 and DNS editor is on the right. Smart paste previews values before filling the draft.

<div align="center">
  <img src="docs/images/main-ui6-v0.2.0.png" alt="Main Window Screenshot" width="880" />
</div>

**Action feedback**: Click Check to see the IP address and result in the center of the window: [no conflict detected](docs/images/check-free-ui9-v0.2.0.png), [conflict detected](docs/images/check-conflict-ui9-v0.2.0.png) or [check failed](docs/images/check-error-ui9-v0.2.0.png). Manual refreshes, quick fills and profile saves also show a brief notification. The status bar retains the result.

**Copy one value**: click an IP address, subnet mask, gateway or DNS reading on the left to [copy its live value](docs/images/copy-live-ui7-v0.2.0.png). Click a [field label on the right](docs/images/copy-input-ui7-v0.2.0.png) to copy the input value. Hover to reveal the copy icon. The [centered confirmation](docs/images/copy-toast-ui7-v0.2.0.png) briefly shows the latest copied value. Empty fields and placeholders leave the clipboard unchanged.

Live readings are centered in a two-by-two grid. [See the full-screen empty state](docs/images/main-empty-ui6-v0.2.0.png). Hover over a circled question mark or focus it with Tab for [details grouped by topic](docs/images/presets-help-ui6-v0.2.0.png). Press Esc to dismiss it. Errors, risks and changes that require confirmation remain visible.

| History and comparison | Adapter overview and default route |
| :---: | :---: |
| [![History](docs/images/history-ui4-v0.2.0.png)](docs/images/history-ui4-v0.2.0.png) | [![Adapter overview](docs/images/overview-ui4-v0.2.0.png)](docs/images/overview-help-ui6-v0.2.0.png) |

[Default route tooltip](docs/images/overview-help-ui6-v0.2.0.png) / [Quick fill names](docs/images/quickfill-ui4-v0.2.0.png)

Rollback compares live values with the target, highlights changed fields and requests a second confirmation. Addresses shown for DHCP are historical examples.

![Rollback comparison](docs/images/rollback-v0.2.0.png)

### Presets Manager & Advanced Options

The [empty profile list](docs/images/presets-empty-ui7-v0.2.0.png) shows a centered hint. Fill in the editor and click Save as new.

| Presets Manager (Location Grouping & Site Inheritance) | Advanced Options (Multi-IP / Gateway / DNS / Metric) |
| :---: | :---: |
| <img src="docs/images/presets-ui6-v0.2.0.png" alt="Presets Manager" width="430" /> | <img src="docs/images/advanced-ip-ui4-v0.2.0.png" alt="Advanced Options" width="430" /> |

### Split Routing, IPv4 Route Table & DHCP Lease History

| Multi-Subnet Split Routing & Command Preview | Structured IPv4 Route Filtering & One-Click Delete |
| :---: | :---: |
| <img src="docs/images/route.png" alt="Split Routing" width="430" /> | <img src="docs/images/route-table.png" alt="IPv4 Route Table" width="430" /> |

<div align="center">
  <img src="docs/images/dhcp-history.png" alt="DHCP Lease History" width="820" />
</div>

### Network Diagnostics, C-Class Ping & Subnet Calculator

| Connectivity Diagnostics (Gateway / DNS / Internet / TCP) | C-Class Ping Scanner (Fill Selected Address into Draft) |
| :---: | :---: |
| <img src="docs/images/diag.png" alt="Connectivity Diagnostics" width="430" /> | <img src="docs/images/ping.png" alt="C-Class Ping Scanner" width="430" /> |

| Toolbox Overview | Subnet Mask Calculator (Real-Time CIDR) |
| :---: | :---: |
| <img src="docs/images/toolbox-ui5-v0.2.0.png" alt="Toolbox" width="430" /> | <img src="docs/images/subnet.png" alt="Subnet Calculator" width="430" /> |

### Windows System Proxy & Hosts Manager

Click the [duplicate domain count](docs/images/hosts-duplicates-ui10-v0.2.0.png) to see how many mappings are enabled per domain and filter the list. Click the pending change count to review edits. Both detail views scroll separately and preserve the draft when closed.

| System Proxy Toggle (Immediate WinINet Broadcast) | Visual Hosts Manager (Toggle / Search / Auto Backup) |
| :---: | :---: |
| <img src="docs/images/sysnet-proxy.png" alt="System Proxy Toggle" width="430" /> | <img src="docs/images/hosts-many-ui10-v0.2.0.png" alt="Hosts Manager" width="430" /> |

---

## Feature Overview

### Main Window & System Tray

| Section | Capabilities |
|---|---|
| **Adapter Selection** | Click the adapter name to switch or include virtual and VPN adapters. Use the toolbar to refresh, enable or disable the adapter, view the overview or open PC and adapter settings. The copy button copies live settings only. Windows Network Connections remains available in Toolbox and Advanced. |
| **Computer Info** | View and update Computer Name and Workgroup, generate random hostnames, and reboot computer with confirmation dialog (takes effect after restart) |
| **MAC Address Manager** | Inspect current MAC, generate valid locally administered unicast MACs, apply or restore MAC (writes registry `NetworkAddress` and cycles the adapter automatically) |
| **IPv4 & DNS** | Select automatic, manual, or unchanged settings independently for IP and DNS. Supports DHCP with manual DNS, quick fills, conflict checks, change previews, read-back verification, and rollback. |
| **Live settings and drafts** | Compare changes with current readings. Keep separate drafts by adapter GUID for this session, revert individual changes or discard them all. Preview pasted settings before filling the form. |
| **Quick fills** | Save up to eight custom entries and six recent entries each for masks and DNS. Custom entries can be renamed without changing their addresses. A DNS group holds one to four IPv4 addresses. A quick fill changes the manual draft only. Copy the full group to reuse it through the paste preview. |
| **System Tray** | Click to restore the main window. Right-click to select an adapter, browse matching profiles, preview an environment switch, restore DHCP or open tools. |

Use `Ctrl+F` to search profiles, `Ctrl+1` through `Ctrl+9` to fill the draft in common-profile order, `Ctrl+Z` to undo a form edit and `Ctrl+Enter` to preview changes. `Ctrl+O` opens presets and `Ctrl+S` saves the current configuration. `Ctrl+H`, `Ctrl+D` and `Ctrl+L` open configuration history, DHCP history and the operation log respectively.

### Advanced Options (4 Tabs)

- **IP Addresses**: Multiple `IP + Subnet Mask` pairs per adapter with add, delete, and reorder controls (entry #1 syncs with the main window).
- **Gateways**: Multiple default gateways with optional custom metrics and ordering.
- **DNS Servers**: Shares the main form's DNS mode. Applying this tab alone respects Keep and Auto. Manual applies the ordered list; an empty manual list clears static servers.
- **Other**: Keep the current interface metric, use Auto, or set a manual value (1–9999). Release or renew an IP address and flush the DNS cache.

### Presets Manager (`ip.dat`)

- Pin, favorite, annotate, label or duplicate profiles, change sites in bulk and identify duplicate settings. Search across all addresses, gateways and DNS servers. Review the reasons for recommendations and bind, ignore or remove matches. Profile preferences, recommendation rules, window positions and appearance share `settings.json`.
- Filter profiles by associated adapter type. Profiles without a local match appear under Unknown. DNS suffix and connected Wi-Fi name matching are off by default. Opt in and explicitly request a reading for the selected adapter. Results expire after two minutes. New bindings and ignore rules store digests of these two values.
- **Site Inheritance**: Click **Inherit Same-Site Settings** to reuse the mask, gateway, and DNS from the most-used profile at the same site while keeping or editing your host IP.
- **Legacy Import**: When `ip.dat` is absent, NetShift verifies a byte-for-byte backup of `ip_history.txt`, saves and reads back the profiles, then archives the original. A failed write leaves the original and backup intact. Retries reuse identical backups. Skipped or incomplete records are reported with counts, sample line numbers and reasons.

### Toolbox

An **Open** label marks a tool with an existing window. Select Proxy & Hosts, Network environments, Appearance & windows or Subnet calculator again to resume editing in that window.

Press `Esc` to close any NetShift child window, including Advanced, Quick Fill and About. Dialogs, drop-downs, tooltips and focused search fields with text handle `Esc` first. If you opened Configuration history from Toolbox, `Esc` returns to Toolbox. Windows Network Connections uses the system’s own shortcuts.

| Utility | Highlights |
|---|---|
| **Adapter overview** | Inspect addresses, gateways, DNS, metrics and the default route. Favorite, compare, or double-click to edit an adapter. The split-routing wizard is available in the routing window. |
| **Network environments** | Open Toolbox to coordinate adapters, split routes and proxy settings. Environments are saved independently of single-adapter profiles. On quit, keep a loaded active environment or restore the original values. |
| **Configuration history and recovery** | Snapshots in `snapshots/` are grouped by adapter GUID. Compare changes, annotate or lock records, save a preset, and set timed or session-only changes. Keep, extend or restore while the app is running. After a restart, unfinished plans await your decision. |
| **C-Class Ping Scanner** | In-process concurrent `IcmpSendEcho` scan across `x.x.x.1–254` with tunable workers and timeout; 3-state grid (online / no response / pending), hover RTT tooltip, single-host retest and copying online addresses. **Fill static IP** updates the main draft. No response leaves address occupancy unknown. |
| **Connectivity Diagnostics** | Concurrent checks for Default Gateway (ICMP), DNS resolution, and Public Internet (ICMP with automatic TCP:53 fallback); custom host + TCP port tester with quick chips for `22 / 80 / 443 / 445 / 3306 / 3389` |
| **Subnet Mask Calculator** | Link IP, CIDR and mask inputs, check address membership and subnet relationships, merge adjacent siblings or convert a range to CIDRs. Split into up to 256 subnets, 32 per page. Keep 12 recent entries. Click a result to copy its value. Filling the main form changes only its mask. |
| **Intranet Split Routing** | Select networks or add a custom CIDR. Hover to see the mask. Scroll within the selection list when it contains more than three networks. Enter the next hop and choose whether to keep routes after restarting. NetShift keeps the default route unless you clear that option, checks the adapter and routing table, skips existing and directly connected routes, and verifies additions before removing the matching default route. Undo the last split, filter and remove individual routes, or view and copy the raw table. |
| **DHCP Lease History** | Review the adapter, IPv4 address, mask, gateway and DNS for each lease. Expand a row to see acquisition times and count, DHCP server, expiration and adapter identity. Search, filter, capture, fill, copy, favorite, annotate or save as a profile. Records are stored in `dhcp_history.json` with a default limit of 50, adjustable to any positive integer or unlimited. |
| **Proxy & Hosts Manager** | Review per-user WinINet and machine-wide WinHTTP separately. Manage schemes, exceptions, user PAC and account-bound restore points. Preview Hosts edits, toggle project groups and identify duplicates. Group actions include mappings hidden by the search filter. File changes and DNS cache refresh are reported separately. |
| **Backup and import** | Export profiles or sites to local JSON, optionally archiving preferences, DHCP history and named environments. Verify the checksum, preview conflicts, choose skip, overwrite or rename, and rebind source GUIDs to local adapters. Only the profile library is imported. Hostname, workgroup and MAC are excluded by default. |
| **Appearance and windows** | Preview and save light, dark, system or high-contrast themes, accent colors, weights, fonts, text size and layout density. Saved positions adapt to the available displays. |
| **Local network status** | The diagnostics window separates the selected adapter’s IPv4 addresses, APIPA, DNS source and last configuration record from the system default route. Refresh the route reading on demand. |
| **IPv6 addresses and DNS** | Read the selected adapter’s addresses, prefixes, origins, scopes, gateways and DNS. Preview manual address and DNS changes, save a recovery record in `ipv6_restore/` and verify changes. Recovery leaves unrelated changes intact. |
| **Operation Log** | Starts with the last 300 lines of `network_config.log`. Copy shown uses the loaded results. Export all matches searches the entire log. Clear filters to export all entries. Copying the whole log to the clipboard has a 64 MiB limit. Optional rotation applies to the current session and is off by default. |

---

## UI & Typography Design

The main window switches to a single column below 780 DIP. Large windows scale text and controls together, based on logical window dimensions rather than physical pixel counts. At 1920 × 1080 DIP, content scales to 150%.

| Token | Specification |
|---|---|
| **Grid & Alignment** | At 1020 × 620 DIP the side margins are 16 DIP and the column gap is 12 DIP. Standard card and control radii are 14 and 8 DIP. |
| **Typography** | System UI by default, with 14 DIP body, 16 DIP heading and 12 DIP hint text. Select bold emphasis or heavier text throughout. |
| **Color Palette** | Canvas `#F2F5FA`, cards `#FFFFFF`, text `#132138`, primary button `#2565EC`. Select blue, teal or violet accents. |
| **DPI & Sizing** | Enables Per-Monitor-v2 DPI awareness at startup; all windows dynamically clamp to `GetDpiForSystem` + `SPI_GETWORKAREA` so dialogs never clip on high-DPI displays |

In `settings.json`, `quick_fill.mask_names` and `quick_fill.dns_names` map normalized addresses to display names. `appearance.accent` and `appearance.weight` store visual preferences. Existing address lists remain compatible and missing fields use defaults.

---

## Build and Run

### Requirements

- Runtime OS: **Windows 10 Version 1607 (Build 14393) / Windows Server 2016 or later (`x64`)**, including Win10 LTSC and Windows 11 (no WebView2 / .NET / VC++ required; automatic WARP software fallback without a GPU)
- Build Toolchain: `Go 1.27.3` or newer
- Privileges: NetShift opens as a standard user. For changes to adapters, routing, system Hosts or WinHTTP, save your drafts, open Appearance → Startup, privileges and closing, then request a restart as administrator. The new instance does not replay actions.

### Offline build and release checks

Run in a clean Git checkout using PowerShell 7 and the existing Go and NSIS tool caches. The script checks the committed source in a staging directory, runs the filtered tests, Go and mygo checks, builds both packages and verifies the application version and PE headers. Existing output directories are preserved. The script does not install, launch or upload the packages.

```powershell
# Verify and package in a unique .tmp subdirectory
pwsh -NoProfile -File scripts/release.ps1 -StageOnly

# Produce the local deliverables when build/windows-amd64 does not exist
pwsh -NoProfile -File scripts/release.ps1
```

Release artifacts in `build/windows-amd64/`:

```text
build/windows-amd64/netshift-v0.2.0.exe                  Standalone executable
build/windows-amd64/netshift-setup-v0.2.0-amd64.exe      NSIS installer
build/windows-amd64/SHA256SUMS.txt                       SHA-256 for both files
```

### Debug & Verification Flags

```powershell
# Disable explicit requests to restart as administrator
$env:NETSHIFT_NO_ELEVATE = '1'; .\build\windows-amd64\netshift-v0.2.0.exe

# Read-only verification of live local NIC enumeration (GetAdaptersAddresses)
$env:NETSHIFT_LIVE = '1'; go test -count=1 -run TestLiveAdapters -v ./internal/netcfg

# Render all UI window frames offline into a target directory
$env:NETSHIFT_SHOTS = '.tmp\shots'; go test -count=1 -run TestCaptureFrames -v ./internal/ui
```

### Runtime Notes

- A second launch in the same session brings forward the window using that data directory. Close to tray and start at sign-in are off by default. Configure them in Appearance. If no tray icon is available, closing the window follows the usual quit flow.
- Select Simplified Chinese or English in Appearance → Language. Main navigation, menus and common actions are localized. Some detailed descriptions, state labels and errors remain in Chinese. User-supplied names are preserved.
- All external system utilities run with hidden console windows and convert output from the system OEM code page (e.g., CP936 on Chinese Windows) to UTF-8.
- Portable builds default to the executable directory and new installations use `%LOCALAPPDATA%\NetShift`. Existing `ip.dat` or legacy `ip_history.txt` files take precedence in the program directory. The appearance settings page shows the active directory.
- Schedule migration to the current account from the original directory. The next start copies profiles, settings, DHCP history, environments, snapshots and the current log. NetShift keeps the source, verifies a copy under `backups/before-migration/` and switches only after verification. An existing destination blocks migration. Cancel before restarting if needed.
- Backup documents are limited to 32 MiB, 5,000 profiles, 50,000 DHCP records and 500 environments. Import preview is read-only. Confirmation backs up an existing `ip.dat` before committing. Changes to files or adapter mappings require a fresh preview.

---

## Project Structure

```text
netshift/
├── main.go                   Entry point: DPI awareness, single-instance mutex, UAC elevation, main window & tray
├── mygo.json                 mygo app metadata and packaging config (v0.2.0)
├── go.mod / go.sum           Go module definition (module netshift)
├── README.md                 Simplified Chinese README
├── README_en.md              English README
├── docs/
│   └── images/               README UI screenshots
└── internal/
    ├── assets/               Embedded app icon (obsidian node icon.png)
    ├── hostsys/              Computer name & workgroup management, random hostname, reboot trigger
    ├── macaddr/              MAC reading, random unicast generation, NetworkAddress registry update & restore
    ├── model/                Pure domain models and IP/mask/metric validation
    ├── netcfg/               Win32 adapter enumeration (GetAdaptersAddresses), netsh apply & IP/DNS maintenance
    ├── netdiag/              SendARP + ICMP conflict check, concurrent gateway/DNS/internet diagnostics & TCP probe
    ├── pingfan/              In-process concurrent Win32 IcmpSendEcho scanner
    ├── routing/              Split-routing command builder, direct-subnet detection, route print -4 parser & delete
    ├── store/                Zero-dependency INI persistence (ip.dat), ip_history.txt importer & audit logger
    ├── subnet/               CIDR & subnet mask calculator
    ├── sysnet/               WinINet system proxy registry & broadcast, structured Hosts parser & backup writer
    └── ui/                   All mygo native views, app state, tray menu, layout & screenshot tests
```

---

## Comparison with the Original

| Aspect | Original (IP Address Modifier 5.0 Remastered) | NetShift (`v0.2.0`) |
|---|---|---|
| **Architecture** | Compiled AutoIt3 script (UPX-packed, 32-bit) | Native Go 1.27 + mygo GPU rendering (native x64) |
| **UI & Icon** | Fixed-pixel Win32 forms (`706x369`) & legacy icon | Responsive workspace, adjustable colors and font weights, Per-Monitor-v2 DPI, obsidian node icon |
| **System Calls** | Relies on WMI COM and external utilities | Pure Win32 (`GetAdaptersAddresses`, `SendARP`, `IcmpSendEcho`, `WinINet`) + standardized `netsh` |
| **Config Format** | `ip.dat` (INI with obfuscated keys) | Human-readable INI `ip.dat` with `Location` / `Adapter` / `DHCP` / `Usage` / `UpdatedAt`; imports `ip_history.txt` |
| **Safety & Recovery** | Direct write, no conflict check or rollback | Pre-apply ARP + ICMP conflict pre-check + snapshot comparison and two-step rollback confirmation |
| **Operations Suite** | Subnet calculator, C-class ping | Adds Split Routing & IPv4 Route Manager, Connectivity Diagnostics & TCP Probe, System Proxy, Hosts Manager, Audit Log, Tray Quick Switch |
| **Elevation** | PE manifest `requireAdministrator` | Standard startup, explicit Windows UAC restart on request. Set `NETSHIFT_NO_ELEVATE=1` to disable this request. |
| **Per-Tab Apply** | `AC` shortcut button on Gateway tab | Explicit **Apply This Tab Only** and **Apply All** actions |

---

## Acknowledgements

- **[kn007](https://kn007.net)**: Author of the original *IP Address Modifier 5.0 Remastered*, whose clean workflow and multi-NIC design inspired NetShift.
- **[weaKnight](https://github.com/weaKnight/)**: Thanks for the valuable optimization ideas and design inspiration behind multi-site profile inheritance, configuration history management, dual-NIC intranet split routing, and audit logging.
- **[linuxdo](https://linux.do/) Community**: Thanks to the [linuxdo](https://linux.do/) community for the discussions, sharing, and feedback that made iteration faster and better.
- **[mygo](https://github.com/egoist/mygo)** (egoist): Lightweight Go native GPU UI and Windows system tray framework.
- **Go Team & Ecosystem**: Go standard library, `golang.org/x/sys`, and `golang.org/x/text`.
- **Source Han Serif / Noto Serif SC**: Open-source high-legibility CJK serif typeface by Adobe and Google.

---

<div align="center">
  Crafted By <strong>OAyy</strong> · Original Inspiration By <strong>kn007</strong>
</div>
