<div align="center">

<img src="internal/assets/icon.png" alt="NetShift Icon" width="88" height="88" />

# NetShift

**A native Windows toolbox for managing network settings across sites**

[简体中文](README.md) | English

[![Version](https://img.shields.io/badge/version-v0.2.0-0052a8?style=flat-square)](mygo.json)
[![Go](https://img.shields.io/badge/Go-1.27.3-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![UI](https://img.shields.io/badge/UI-mygo%20v0.7.4-1f2937?style=flat-square)](https://github.com/egoist/mygo)
[![Platform](https://img.shields.io/badge/Platform-Windows%2010%201607%2B%20%2F%2011%20x64-0078D6?style=flat-square)](#build-and-run)
[![License: MIT](https://img.shields.io/badge/License-MIT-green?style=flat-square)](LICENSE)

[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/netshift)

[Quick start](#quick-start) | [Screenshots](#screenshots) | [Feature overview](#feature-overview) | [Data and upgrades](#data-and-upgrades) | [Build and run](#build-and-run) | [Changelog](CHANGELOG.md)

</div>

**NetShift** switches network settings on Windows. For example, you can keep Wi-Fi as your internet connection while using Ethernet to reach equipment on a customer’s network. Save a profile for each site, or combine adapters, split routes and proxy settings in one network environment.

**[Download NetShift v0.2.0 for Windows x64](https://github.com/zihaveaDream/netshift/releases/tag/v0.2.0)**. Choose the portable executable or installer and verify it against `SHA256SUMS.txt` on the release page. See the [changelog](CHANGELOG.md) or [all releases](https://github.com/zihaveaDream/netshift/releases).

[![NetShift: live adapter settings and profiles on the left, IPv4 and DNS draft on the right](docs/images/network-v0.2.0.png)](docs/images/network-v0.2.0.png)

## Quick start

Target platforms: **Windows 10 version 1607 (build 14393), Windows 11 and Windows Server 2016 or later, x64**. The native [mygo](https://github.com/egoist/mygo) interface runs without WebView2. Windows installations need the Direct3D, DirectComposition and DirectWrite components.

1. **Start the app.** For the portable build, choose a writable folder. See [Data and upgrades](#data-and-upgrades) before installing or replacing an older version.
2. **Select an adapter.** Click the [adapter name](docs/images/picker-ui6-v0.2.0.png) at the top left. Check its current IP, gateway and DNS. Physical adapters appear first. You can also show virtual and VPN adapters in the picker.
3. **Prepare the draft.** Choose automatic, manual or unchanged settings independently for IPv4 and DNS. For instance, let the router assign your IP and set DNS manually. Smart paste previews clipboard values before filling the form.
4. **Save or apply.** To reuse the configuration, open the profile editor, enter a name and site, then choose **Save as new**. To change the adapter, first restart as administrator as described below. Select **Preview changes**, check the adapter and differences, then confirm.
5. **Check the result.** NetShift reads the settings back after applying them. To restore a previous configuration, open **History**, select a record and [compare the live and recorded values](docs/images/history-compare-v0.2.0.png) before confirming.

> **Permissions and connectivity**
>
> NetShift normally starts as a standard user. Before changing adapters, routes, the system Hosts file or WinHTTP, save your draft and choose **Restart as administrator** under [Appearance → Startup, privileges and closing](docs/images/startup-v0.2.0.png). Reload the profile after restarting and confirm the changes. Changing the IP address, gateway or default route used by a remote session can disconnect it. Arrange local access first.

## Key Features

- **Profiles for one adapter, environments for several.** A profile stores multiple addresses, gateways and DNS servers. An environment can also coordinate routes and proxies. When leaving the environment, you can keep the current settings or restore the originals.
- **Live settings and drafts stay separate.** Switch between the four tabs without losing in-session drafts, profile edits or history filters. Copy actual readings from the left or pending input from the right.
- **Verify the fields that changed.** NetShift checks the adapter identity and saves a snapshot before applying a change. It reports read-back results separately from internet connectivity.
- **Choose the right history.** Look up old addresses in **DHCP history**, restore adapter settings from **History**, or check what happened in the **Operation log**.

## Screenshots

These offline renders use the native `v0.2.0` views and sample data. The screenshots show the Simplified Chinese interface. Diagnostic and routing results are simulated. Click an image for the original; the feature tables link to more screens.

### Main window

| Profiles | Toolbox |
| :---: | :---: |
| [![Profile list and editor](docs/images/profiles-v0.2.0.png)](docs/images/profiles-v0.2.0.png) | [![Toolbox organized by task](docs/images/toolbox-v0.2.0.png)](docs/images/toolbox-v0.2.0.png) |

The left pane shows live readings. The right pane holds the IPv4 and DNS draft. Click the pending change count to revert individual fields. The author credit and version open [About NetShift](docs/images/about-v0.2.0.png).

**Copy a value:** [live reading](docs/images/copy-live-ui7-v0.2.0.png) / [draft field label](docs/images/copy-input-ui7-v0.2.0.png) / [copy confirmation](docs/images/copy-toast-ui7-v0.2.0.png). Empty fields and placeholders leave the clipboard unchanged.

**Check an address:** [no conflict detected](docs/images/check-free-ui9-v0.2.0.png) / [conflict detected](docs/images/check-conflict-ui9-v0.2.0.png) / [check failed](docs/images/check-error-ui9-v0.2.0.png). When enabled, the main form’s pre-apply check uses ARP and ICMP to check the first manual IPv4 address. Devices can be offline or silent, so check allocation records before assigning an address.

### Split routing with two adapters

To use Wi-Fi for internet access and Ethernet for an internal network, open **Toolbox → Split routing → Split wizard**. Choose the adapters and destination networks, review the effect on your default route and confirm the plan. By default, the wizard keeps the existing default route.

[![Split wizard: internet and business adapters, next hop and destination networks](docs/images/wizard-choose-v0.2.0.png)](docs/images/wizard-choose-v0.2.0.png)

[① Select adapters and networks](docs/images/wizard-choose-v0.2.0.png) → [② Review the plan](docs/images/wizard-review-v0.2.0.png) → [③ Inspect a sample result](docs/images/wizard-result-v0.2.0.png)

### DHCP lease history

Each row shows the date and time, adapter, IPv4 address, mask, gateway and DNS servers. Expand a row to see first and last acquisition times, count, DHCP server, expiry and adapter identity. At normal window heights the header stays in place as the records scroll.

[![DHCP history with lease details expanded](docs/images/dhcp-details-v0.2.0.png)](docs/images/dhcp-details-v0.2.0.png)

[Default list](docs/images/dhcp-history-v0.2.0.png) / [Narrow window](docs/images/dhcp-compact-v0.2.0.png) / [Dark theme with large text](docs/images/dhcp-dark-v0.2.0.png)

---

## Feature Overview

### Main window and system tray

| Section | Capabilities |
|---|---|
| Network | Keep a separate draft for each adapter GUID during the session. Configure IPv4, DNS and the interface metric independently. **Restore DHCP** previews switching both IPv4 and DNS to automatic while keeping the interface metric. |
| Smart paste and [Quick fill](docs/images/quickfill-v0.2.0.png) | Paste IP/CIDR, gateway or DNS values, or common `ipconfig` output. Masks and DNS each have eight custom slots and six recent entries. A DNS group contains one to four IPv4 addresses. Name a group and copy its values together. |
| Computer and adapter | View or change the computer name, workgroup or MAC address. Generate a random hostname or a locally administered unicast MAC. Changing or restoring a MAC restarts the adapter. Computer name changes may require a Windows restart. |
| [History](docs/images/history-compare-v0.2.0.png) | Compare, restore, lock, annotate or save a snapshot as a profile. Each adapter keeps 30 ordinary records by default, plus locked records and pending restores. Schedule restoration for a deadline or for exit. Timers run only while the app is open. Unfinished restores appear at the next start. |
| System tray | Click the icon to bring the main window forward. Right-click to switch adapters, find profiles by pin, match, recency, frequency or site, preview an environment or restore DHCP. Close to tray and launch at sign-in are off by default. |

[Rollback](docs/images/rollback-v0.2.0.png) marks the old value with a minus sign and the target with a plus sign. Filter to changed fields before confirming. When restoring DHCP, the recorded IP is a historical reading. The DHCP server assigns the new address.

### Keyboard shortcuts

| Scope | Action |
|---|---|
| Main window | `Ctrl+O` opens Profiles. `Ctrl+H` opens History. |
| Network tab | `F5` refreshes data. `Ctrl+F` searches common profiles. `Ctrl+1` through `Ctrl+9` fill the draft in list order. `Ctrl+Z` undoes an edit. |
| Network tab | `Ctrl+S` loads the draft into the profile editor for review. `Ctrl+Enter` opens the change preview. `Ctrl+D` opens DHCP history. `Ctrl+L` opens the log. |
| `Esc` | Dismiss a tooltip, list or dialog, or clear a focused search field first. Press again to close a NetShift child window. History opened from Toolbox returns to Toolbox. Other secondary tabs return to Network. |

### Advanced options

The first three tabs offer a separate action to apply just that tab. **Apply** handles the full configuration.

- [IP addresses](docs/images/advanced-ip-v0.2.0.png): add, remove and reorder IPv4 address and mask pairs. The first pair is shared with the main form.
- [Gateways](docs/images/advanced-gateway-v0.2.0.png): configure multiple default gateways and their metrics.
- [DNS servers](docs/images/advanced-dns-v0.2.0.png): shares the main DNS mode. When applying only this tab, Keep skips DNS, Auto uses system assignment, and Manual writes the ordered list. **An empty manual list clears static DNS servers.**
- [Other settings](docs/images/advanced-other-v0.2.0.png): read the interface metric, keep it, use automatic selection or enter a value from 1 to 9999. Release or renew an address, flush the DNS cache or open Windows Network Connections.

### Profiles

The [profile editor](docs/images/profiles-v0.2.0.png) preserves additional addresses, gateway metrics and DNS order. Group profiles by site, inherit the mask, gateway and DNS from the most-used profile at that site, and enter the host’s address.

- Search adapters, addresses, gateways, DNS, notes and labels. Filter by adapter type or site. Pin, favorite or duplicate a profile, change sites in bulk and check for duplicate configurations.
- Review the reasons behind a recommendation, then bind, ignore or remove a match. Matching by DNS suffix or connected Wi-Fi name is off by default. Readings are requested for the selected adapter and expire after two minutes. New rules store digests of those two values.
- [Empty profile list](docs/images/presets-empty-ui7-v0.2.0.png) / [filter help](docs/images/presets-help-ui6-v0.2.0.png) / [empty main window](docs/images/main-empty-ui6-v0.2.0.png).

### Toolbox

The [Toolbox](docs/images/toolbox-v0.2.0.png) has 14 entries in three groups. **Open** marks an existing child window. Select Proxy & Hosts, Network environments, Appearance & windows or Subnet calculator again to resume editing in that window.

#### Diagnostics

| Utility | Highlights |
|---|---|
| [Class-C ping sweep](docs/images/ping-v0.2.0.png) | Shows hosts 1–254 as online, no response or not probed. Stop the task, view round-trip times, copy online addresses or fill the static IP draft. No response leaves address occupancy unknown. |
| [Connectivity diagnostics](docs/images/diagnostics-v0.2.0.png) | Shows the selected adapter’s addresses, DNS source and latest change separately from the system default route. Gateway, DNS, internet and specified TCP port checks use system routing and name resolution. |
| [Adapter overview](docs/images/adapter-overview-v0.2.0.png) | Compares total metrics for active default routes and flags ties or missing data. [Compare two adapters](docs/images/adapter-compare-v0.2.0.png), favorite, copy or double-click to edit. [How the default route is chosen](docs/images/overview-help-ui6-v0.2.0.png). |
| [Subnet calculator](docs/images/subnet-v0.2.0.png) | Check address membership, compare networks and merge adjacent siblings locally. Click a result to copy it. [Split or convert ranges](docs/images/subnet-split-v0.2.0.png): up to 256 subnets per split, 32 per page, 64 CIDR blocks per range conversion and 12 recent records. Filling the main form changes only the mask. |
| Network Connections | Opens the Windows control panel, which uses the system’s own shortcuts. |

#### Configuration

| Utility | Highlights |
|---|---|
| [Split routing](docs/images/route-v0.2.0.png) | Select networks or enter CIDR blocks. Review direct and existing routes, and choose whether to keep new routes after restart. NetShift verifies additions before any requested removal of the matching default route. Undo the last split, [filter the route table](docs/images/route-table-v0.2.0.png) or [view raw output](docs/images/route-raw-v0.2.0.png). |
| [DHCP history](docs/images/dhcp-history-v0.2.0.png) | [Expand a lease](docs/images/dhcp-details-v0.2.0.png), filter by adapter or keyword, merge matching configurations, favorite, annotate, save a profile or fill the draft. Keep 50 entries by default, any positive limit or unlimited entries. Favorites are retained separately. Export includes all matching original records across all pages, before grouping. |
| [Network environments](docs/images/environments-v0.2.0.png) | [Edit adapters, routing and proxy settings](docs/images/environment-edit-v0.2.0.png). Save the environment, then load it to [review the combined changes](docs/images/environment-preview-v0.2.0.png). Saving and applying are separate. Later profile edits leave saved environments intact. |
| [Configuration history](docs/images/history-compare-v0.2.0.png) | Opens History in the main window. Compare current and recorded values, then confirm which settings to restore. |
| [Backup & import](docs/images/backup-export-v0.2.0.png) | Export selected profiles, sites and optional archive sections to JSON. [Resolve name conflicts and map adapters](docs/images/backup-import-v0.2.0.png). Confirmation updates only the profile library. |

#### Maintenance

| Utility | Highlights |
|---|---|
| [Proxy & Hosts](docs/images/proxy-v0.2.0.png) | Review per-user WinINet and machine-wide WinHTTP separately. Manage profiles, exceptions, user PAC, previews and account-specific restore points. The [Hosts editor](docs/images/hosts-v0.2.0.png) supports groups, [duplicate filtering](docs/images/hosts-duplicates-v0.2.0.png), [diffs](docs/images/hosts-diff-v0.2.0.png) and backup recovery. Group actions affect every mapping in the group, including those hidden by search. File saves and DNS cache refreshes are reported separately. |
| [IPv6 addresses and DNS](docs/images/ipv6-v0.2.0.png) | Inspect address origin, scope, prefix, gateway and DNS. Copy the GUID, gateways or DNS servers. Preview and confirm edits to manual addresses or DNS. NetShift saves a recovery record first and reads settings back after writing. |
| [Appearance & windows](docs/images/appearance-v0.2.0.png) | Choose language, theme, font, weight and density. Manage [startup, privileges, closing and the data folder](docs/images/startup-v0.2.0.png). |
| [Operation log](docs/images/log-v0.2.0.png) | Starts with the last 300 lines. Load earlier lines as needed. Date, adapter and action filters apply to the loaded text. **Copy shown** uses those results. **Export all matches** starts at the beginning of the file. Full clipboard copies are limited to 64 MiB. Optional rotation applies only to the current session. |

---

## UI and typography

- Choose Simplified Chinese or English under **Appearance & windows**. Language changes take effect immediately. Some detailed descriptions, status messages and errors remain in Chinese. User-entered names and notes are preserved.
- Choose light, dark, system or high contrast, a blue, teal or violet accent, standard or compact spacing, and optional large text. **Apply and save** updates other windows.
- With the default system font, address inputs use monospaced text. Selecting a specific font such as Microsoft YaHei UI also changes letters and digits in those inputs. Read-only addresses, host numbers and command output use a monospaced font for alignment.
- Below 780 DIP the main window switches to a single column. On large displays the workspace scales with the logical window size. Hover or focus the question mark with `Tab` for instructions. Information icons describe data sources and scope.

## Data and upgrades

### Find your data

Check **Appearance & windows → Data folder** for the active location. Starting another instance in the same session brings forward the window using that data directory.

- **Portable:** the default is the folder containing the EXE. Before upgrading, exit the app, back up data files and subdirectories, then place the new executable in the same folder.
- **Fresh installation:** the usual location is `%LOCALAPPDATA%\NetShift`. Existing `ip.dat` or `ip_history.txt` files in the program folder take precedence.
- **Legacy import:** only when `ip.dat` is absent, NetShift verifies a backup of `ip_history.txt`, saves and reads back the imported profiles, then archives the original. It reports skipped records with line numbers and reasons.

| File or folder | Contents |
|---|---|
| `ip.dat` | Profile library in INI format, written as UTF-8 with a BOM. |
| `settings.json` | Appearance, language, window positions, profile preferences, quick fills, recommendations, proxy settings and startup preferences. |
| `dhcp_history.json` | DHCP leases, notes, favorites and retention limit. |
| `environments.json` | Named environments, active state and information used to restore previous settings. |
| `snapshots/` and `ipv6_restore/` | Per-adapter configuration history and IPv6 recovery records. |
| `network_config.log` | Operation log. When enabled, rotation creates a backup at 5 MiB and stops once ten backups exist. Existing backups are kept. |

### Migration and backup

**Move data on this PC:** choose **Move to this account**. You can cancel before restarting. An existing destination blocks scheduling. On the next start, NetShift copies the data listed above and the legacy history, verifies the copy, then switches directories. Original files remain in place. A migration copy is kept in `backups/before-migration/` under the new folder.

**Transfer profiles to another PC:** use **Backup & import** to choose profiles or a site and export JSON. On the destination PC, preview the import, resolve name conflicts by skipping, overwriting or renaming, and map source adapter GUIDs to local adapters. NetShift rechecks the source and local profile library and backs up the existing `ip.dat` before committing.

- Only profiles are imported. Preferences, DHCP history and named environments are optional archive sections. Selecting the full backup leaves the separate identity option unchanged. The computer name, workgroup and MAC address are excluded by default.
- Each backup is limited to 32 MiB, 5,000 profiles, 50,000 DHCP entries and 500 environments. SHA-256 checks integrity. The JSON is readable and may contain adapter identifiers, internal addresses, sites and notes. Redact examples before posting them in public issues.

## Build and Run

Use PowerShell 7 on Windows x64 in the repository root. Go 1.27.3 or later is required. `go.mod` pins `github.com/egoist/mygo v0.7.4`.

### Portable build only

```powershell
# Prepare dependencies on the first build. Skip if already cached.
go mod download
go tool mygo build -platform windows/amd64 -skip-installer -o build
```

Output: `build/windows-amd64/netshift.exe`. The `-skip-installer` flag skips the installer and NSIS download. The release script expects its output directory to be absent, so use separate working trees for the two workflows.

### Offline build and release checks

The [release script](scripts/release.ps1) requires a clean Git working tree, cached Go dependencies and a local NSIS compiler. It extracts the current commit, runs a filtered test suite, `go vet` and `mygo vet`, builds both packages, checks the PE headers, application architecture and version, and generates SHA-256 checksums.

```powershell
# Verify and stage under .tmp/release-*/windows-amd64/
pwsh -NoProfile -File scripts/release.ps1 -StageOnly

# Generate local artifacts when build/windows-amd64 does not exist
pwsh -NoProfile -File scripts/release.ps1
```

Output directory: `build/windows-amd64/`. The script creates local files. The maintainer publishes them to GitHub Releases separately.

| File | Purpose |
|---|---|
| `netshift-v0.2.0.exe` | Portable executable |
| `netshift-setup-v0.2.0-amd64.exe` | Windows x64 installer |
| `SHA256SUMS.txt` | SHA-256 hashes for both files |

In the download folder, compare each file hash with the checksum list from the same release:

```powershell
Get-FileHash -Algorithm SHA256 -LiteralPath .\netshift-v0.2.0.exe, .\netshift-setup-v0.2.0-amd64.exe
Get-Content -LiteralPath .\SHA256SUMS.txt
```

### Debug and verification flags

- `NETSHIFT_NO_ELEVATE=1` disables requests to restart as administrator from the app.
- `NETSHIFT_LIVE=1` enables `TestLiveAdapters`, a read-only enumeration of local adapters. Its output may include real addresses and hardware identifiers.
- `NETSHIFT_SHOTS` sets the output folder for `TestCaptureFrames`. Use an absolute path because Go runs tests from the package directory. This test generates development samples. The screenshots in this README also include separately prepared interaction states.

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

## Project Structure

- [main.go](main.go), [mygo.json](mygo.json), [go.mod](go.mod): startup, packaging metadata and dependency versions.
- [internal/ui](internal/ui), [internal/locale](internal/locale), [internal/assets](internal/assets): native windows, tray menus, translations and icons.
- [internal/model](internal/model), [internal/store](internal/store), [internal/recommend](internal/recommend): configuration models, persistence, backup, migration and recommendations.
- [internal/configsvc](internal/configsvc), [internal/environment](internal/environment), [internal/tasks](internal/tasks): change plans, verification, multi-adapter environments and scheduling.
- [internal/netcfg](internal/netcfg), [internal/ipv6](internal/ipv6), [internal/routing](internal/routing), [internal/sysnet](internal/sysnet): adapters, IPv6, routes, proxies and Hosts.
- [internal/netdiag](internal/netdiag), [internal/pingfan](internal/pingfan), [internal/subnet](internal/subnet): connectivity checks, group ping and subnet calculations.
- [internal/launch](internal/launch), [internal/hostsys](internal/hostsys), [internal/macaddr](internal/macaddr): single instance, privileges, computer settings and MAC management.
- [Release script](scripts/release.ps1), [implementation plan and verification notes](docs/v0.2.0-implementation-plan.md), [interactive prototype](docs/v0.2.0-ui-demo.html) and [images](docs/images). The HTML prototype simulates interactions. The native app defines current behavior.

---

## Comparison with the Original

NetShift takes inspiration from kn007’s *IP Address Modifier 5.0 Remastered*. It is an independent Windows x64 implementation in Go and mygo. It retains adapter selection and grouped editing, adding site-based profiles, multi-adapter environments, guided split routing, change previews and per-adapter history.

Back up the original folder before migrating. NetShift uses its own `ip.dat` fields. The legacy text importer reads `ip_history.txt`.

---

## Acknowledgements

- [kn007](https://kn007.net), author of *IP Address Modifier 5.0 Remastered*, for the original adapter workflow and advanced options.
- [weaKnight](https://github.com/weaKnight/) for ideas on multi-site configuration, site inheritance, history, dual-adapter routing and logging.
- [LINUX DO](https://linux.do/) for feedback and discussion.
- [mygo](https://github.com/egoist/mygo), the Go team and open-source contributors for the native UI, tray and Windows integrations.
- Adobe and Google for the Source Han Serif and Noto Serif SC font families.

Released under the [MIT License](LICENSE).

---

<div align="center">
  Crafted By <strong>OAyy</strong> · Original Inspiration By <strong>kn007</strong>
</div>
