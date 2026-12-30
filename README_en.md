<div align="center">

<img src="internal/assets/icon.png" alt="NetShift Icon" width="88" height="88" />

# NetShift

**A native Windows toolbox for managing network settings across sites**

[简体中文](README.md) | English

[![Version](https://img.shields.io/badge/version-v0.2.2-0052a8?style=flat-square)](mygo.json)
[![Go](https://img.shields.io/badge/Go-1.27.3-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![UI](https://img.shields.io/badge/UI-mygo%20v0.7.4-1f2937?style=flat-square)](https://github.com/egoist/mygo)
[![Platform](https://img.shields.io/badge/Platform-Windows%2010%201607%2B%20%2F%2011%20x64-0078D6?style=flat-square)](#build-and-run)
[![License: MIT](https://img.shields.io/badge/License-MIT-green?style=flat-square)](LICENSE)

[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/netshift)

[Quick start](#quick-start) | [Firewall](#firewall) | [Screenshots](#screenshots) | [Feature overview](#feature-overview) | [Data and upgrades](#data-and-upgrades) | [Build and run](#build-and-run) | [Changelog](CHANGELOG.md)

</div>

**NetShift** helps you switch Windows network settings, investigate connections and manage the firewall. Keep Wi-Fi as your internet connection while using Ethernet for equipment on a customer's network. Save profiles by site or combine adapters, split routes and proxies into an environment, then check which services each adapter exposes.

**Current source version: v0.2.2.** [Firewall](#firewall) quick configuration now distinguishes adding allowed sources from allowing only specified sources. This version improves policy checks for virtual adapters, change previews and rollback messages.

[Published Windows x64 downloads](https://github.com/zihaveaDream/netshift/releases) | [Changelog](CHANGELOG.md) | [Build the current source](#portable-build-only)

Check the version on the release page. Choose the portable executable or installer and verify it against the accompanying `SHA256SUMS.txt`.

[![NetShift v0.2.1: live adapter settings and profiles on the left, IPv4 and DNS draft on the right](docs/images/network-en-v0.2.1.png)](docs/images/network-en-v0.2.1.png)

## Quick start

Target platforms: **Windows 10 version 1607 (build 14393), Windows 11 and Windows Server 2016 or later, x64**. The native [mygo](https://github.com/egoist/mygo) interface runs without WebView2. Windows installations need the Direct3D, DirectComposition and DirectWrite components.

1. **Start the app.** For the portable build, choose a writable folder. To inspect ports and connections, go straight to [Firewall](#firewall). See [Data and upgrades](#data-and-upgrades) before installing or replacing an older version.
2. **Select an adapter.** Click the [adapter name](docs/images/picker-ui6-v0.2.0.png) at the top left. Check its current IP, gateway and DNS. Physical adapters appear first. You can also show virtual and VPN adapters in the picker.
3. **Prepare the draft.** Choose automatic, manual or unchanged settings independently for IPv4 and DNS. For instance, let the router assign your IP and set DNS manually. Smart paste previews clipboard values before filling the form.
4. **Save or apply.** To reuse the configuration, open the profile editor, enter a name and site, then choose **Save as new**. To change the adapter, first restart as administrator as described below. Select **Preview changes**, check the adapter and differences, then confirm.
5. **Check the result.** NetShift reads the settings back after applying them. In **History**, select **Compare** next to a record to see the current and recorded values in a dialog. Press Esc or select **Close comparison** to return to your place in the list. To revert to the recorded settings, select **Restore** separately and confirm.

> **Permissions and connectivity**
>
> NetShift normally starts as a standard user. Changing adapters, routes, the system Hosts file, WinHTTP or Windows Firewall policy requires administrator privileges. Save your work, then request an administrator restart from [Appearance → Startup, privileges and closing](docs/images/startup-v0.2.0.png) or the Firewall page.
>
> Unsubmitted drafts do not carry over. After restarting, check the data folder, adapter and scope, then preview and confirm the change. Arrange local recovery first if a remote session depends on these settings.

## Key Features

- **Profiles for one adapter, environments for several.** A profile stores multiple addresses, gateways and DNS servers. An environment can also coordinate routes and proxies. When leaving the environment, you can keep the current settings or restore the originals.
- **Live settings and drafts stay separate.** Switch between the five tabs without losing in-session drafts, profile edits or history filters. Copy actual readings from the left or pending input from the right.
- **Verify the fields that changed.** NetShift checks the adapter identity and saves a snapshot before applying a change. It reports read-back results separately from internet connectivity.
- **Check access by adapter.** A service can have different inbound permissions on Wi-Fi and a virtual adapter. Inspect the evidence or jump to related rules from a port, connection or event.
- **Choose the right history.** Look up addresses in **DHCP history**, restore adapter settings from **History**, restore rules from **Firewall → Backup and restore**, or review app operations in the **Operation log**.

## Screenshots

The main window, Profiles, Toolbox and Firewall images are native v0.2.1 renders with sample data. The firewall screenshots use the Simplified Chinese interface; some controls also remain in Chinese when English is selected. Other examples with v0.2.0 in their filenames are from that version. Click an image to view it at full size.

### Firewall workspace

[Ports](docs/images/firewall-ports-v0.2.1.png) | [Rules](docs/images/firewall-rules-v0.2.1.png) | [Live connections](docs/images/firewall-flow-v0.2.1.png) | [Access log](docs/images/firewall-access-v0.2.1.png) | [Backup and restore](docs/images/firewall-backups-v0.2.1.png)

[![Connection flow: 47 inbound and 81 outbound connections grouped by peer for the selected process](docs/images/firewall-flow-v0.2.1.png)](docs/images/firewall-flow-v0.2.1.png)

This sample process has **128 connections**: 47 inbound and 81 outbound. Select the center card to inspect individual connections. To check which devices the firewall lets through to a service, see the [ports example](#ports).

### Main window

| Profiles | Toolbox |
| :---: | :---: |
| [![Profile list and editor](docs/images/profiles-en-v0.2.1.png)](docs/images/profiles-en-v0.2.1.png) | [![Toolbox organized by task](docs/images/toolbox-en-v0.2.1.png)](docs/images/toolbox-en-v0.2.1.png) |

The left pane shows live readings. The right pane holds the IPv4 and DNS draft. Click the pending change count to revert individual fields. The author credit and version open [About NetShift](docs/images/about-v0.2.0.png).

**Copy a value:** [live reading](docs/images/copy-live-ui7-v0.2.0.png) / [draft field label](docs/images/copy-input-ui7-v0.2.0.png) / [copy confirmation](docs/images/copy-toast-ui7-v0.2.0.png). Empty fields and placeholders leave the clipboard unchanged.

**Check an address:** [no conflict detected](docs/images/check-free-ui9-v0.2.0.png) / [conflict detected](docs/images/check-conflict-ui9-v0.2.0.png) / [check failed](docs/images/check-error-ui9-v0.2.0.png). With the pre-apply check enabled, selecting **Preview changes** or pressing `Ctrl+Enter` starts the adapter read and the ARP and ICMP check of the first manual IPv4 address together. Review or cancel as soon as the adapter settings appear. Confirmation becomes available when the check result appears. Devices can be offline or silent, so check allocation records before assigning an address.

After verification, the notification shows the previous assignment mode and IP address above the current values in bold. If the address stays the same, only the current values appear. Hover over the status bar for the adapter name and full result.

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
| [Firewall](#firewall) | Check ports, inspect connections by process, manage rules and network protection settings, opt into logging and restore firewall snapshots. |
| [History](docs/images/history-compare-v0.2.0.png) | Compare, restore, lock, annotate or save a snapshot as a profile. Each adapter keeps 30 ordinary records by default, plus locked records and pending restores. Schedule restoration for a deadline or for exit. Timers run only while the app is open. Unfinished restores appear at the next start. |
| System tray | Click the icon to bring the main window forward. Right-click to switch adapters, find profiles by pin, match, recency, frequency or site, preview an environment or restore DHCP. Close to tray and launch at sign-in are off by default. |

[Rollback](docs/images/rollback-v0.2.0.png) marks the old value with a minus sign and the target with a plus sign. Filter to changed fields before confirming. When restoring DHCP, the recorded IP is a historical reading. The DHCP server assigns the new address.

### Keyboard shortcuts

| Scope | Action |
|---|---|
| Main window | `Ctrl+O` opens Profiles. `Ctrl+H` opens History. |
| Network tab | `F5` refreshes data. `Ctrl+F` searches common profiles. `Ctrl+1` through `Ctrl+9` fill the draft in list order. `Ctrl+Z` undoes an edit. |
| Network tab | `Ctrl+S` loads the draft into the profile editor for review. `Ctrl+Enter` opens the change preview. `Ctrl+D` opens DHCP history. `Ctrl+L` opens the log. |
| Firewall | `F5` refreshes data. `Ctrl+F` focuses the page search field. Use Left and Right when the tab strip has focus. `Esc` handles the active overlay or search first, then returns from a linked view to its source. |
| `Esc` | Dismiss a tooltip, list or dialog, or clear a focused search field first. Press again to close a NetShift child window. History opened from Toolbox returns to Toolbox. Other secondary tabs return to Network. |

### Advanced options

The first three tabs offer a separate action to apply just that tab. **Apply** handles the full configuration.

- [IP addresses](docs/images/advanced-ip-v0.2.0.png): add, remove and reorder IPv4 address and mask pairs. The first pair is shared with the main form.
- [Gateways](docs/images/advanced-gateway-v0.2.0.png): configure multiple default gateways and their metrics.
- [DNS servers](docs/images/advanced-dns-v0.2.0.png): shares the main DNS mode. When applying only this tab, Keep skips DNS, Auto uses system assignment, and Manual writes the ordered list. **An empty manual list clears static DNS servers.**
- [Other settings](docs/images/advanced-other-v0.2.0.png): read the interface metric, keep it, use automatic selection or enter a value from 1 to 9999. Release or renew an address, flush the DNS cache or open Windows Network Connections.

### Profiles

The [profile editor](docs/images/profiles-en-v0.2.1.png) preserves additional addresses, gateway metrics and DNS order. Group profiles by site, inherit the mask, gateway and DNS from the most-used profile at that site, and enter the host’s address.

- Search adapters, addresses, gateways, DNS, notes and labels. Filter by adapter type or site. Pin, favorite or duplicate a profile, change sites in bulk and check for duplicate configurations.
- Review the reasons behind a recommendation, then bind, ignore or remove a match. Matching by DNS suffix or connected Wi-Fi name is off by default. Readings are requested for the selected adapter and expire after two minutes. New rules store digests of those two values.
- [Empty profile list](docs/images/presets-empty-ui7-v0.2.0.png) / [filter help](docs/images/presets-help-ui6-v0.2.0.png) / [empty main window](docs/images/main-empty-ui6-v0.2.0.png).

### Firewall

Open **Firewall** in the main window. It starts on **Ports**. NetShift reads local bindings and effective inbound rules in parallel, showing confirmed results while the full policy loads. To troubleshoot a service, check what it listens on, then read the inbound policy for the adapter the client uses. For a specific attempt, compare current connections, events recorded at the time and the client's own test results.

[Ports](#ports) | [Rules](#rules) | [Live connections](#live-connections) | [Access log](#access-log) | [Backup and restore](#backup-and-restore)

#### Ports

Search for a program or port and check the protocol and local address. For example, the same program's `TCP 20128` listener and `UDP 20128` binding appear separately. UDP usage alone tells you that a program has bound the port. Connected adapters with non-loopback addresses appear as columns, with active Windows network profiles first. Short identifiers distinguish duplicate adapter names.

[![Ports: compare inbound policy on Wi-Fi and VMnet8](docs/images/firewall-ports-v0.2.1.png)](docs/images/firewall-ports-v0.2.1.png)

**Read the adapter column.** An explicit allow or block means a rule matched. A block takes precedence. A *default* allow or block comes from the network profile. A source restriction identifies which IP addresses can connect. *Local only* means the program is bound to loopback. *Not listening on this adapter* means no binding matches that interface.

- **External access unclear (外部访问权限不明):** in the example, Wi-Fi allows `TCP 20132`, but Windows returned no network category for VMnet8. After checking the adapter identity and profile exclusions, NetShift compares Domain, Private and Public policies. It shows a common result when the decisions and allowed sources agree. Select the [VMnet8 cell](docs/images/firewall-networks-v0.2.1.png) to see why only the Public profile would allow this example.
- **Access may be restricted (访问可能受限):** an allow rule has other conditions, or addresses on one adapter have different permissions or source restrictions. Select the status for per-address results and expand the evidence for complete ranges.
- **Different IPv4 and IPv6 permissions (IPv4 和 IPv6 权限不同):** inspect the result for each family separately. With only an IPv6 wildcard binding and no confirmed dual-stack capability, the IPv4 result remains unclear.
- **Dash vs. unknown (权限未知):** a dash indicates a pending result. If the first read takes 500 ms or longer, the page shows available data and one progress message in the footer. A read failure marks only affected permissions as unknown. Inspect the cause and retry from the footer.

See the [status guide](docs/images/firewall-guide-v0.2.1.png) for all labels. Expanding a row holds the page in place while sampling continues. Collapse it to see the latest readings. If a process exits or its bindings change, the open detail view retains the last sample and disables actions on the stale object.

**Configure by adapter.** In this separate UDP example, keep Wi-Fi unchanged and block inbound access to `node.exe` on `UDP 20128` over VMnet8:

1. Open **Configure** on the port row. Check the executable path, PID and local addresses under program information. Program-specific changes are paused when the process identity is unverified.
2. With these two adapters, enable **Block access from unchecked adapters** and check only Wi-Fi. Leave its action at **Keep unchanged**. The block applies to every unchecked adapter. To change only VMnet8, you can instead select **Block external access** directly on its row.
3. Open **Preview changes**. This example adds one inbound block on VMnet8. Check the program, protocol, port and adapter before confirming. Return to the form to revise the draft.

[Select the adapters](docs/images/firewall-quick-v0.2.1.png) → [Check the resulting plan](docs/images/firewall-preview-v0.2.1.png)

Choose **Add allowed IPs/subnets** to allow additional sources while keeping existing permissions. For example, enter `192.168.2.196` on VMnet8 for TCP 20128. Check the program, adapter and local address in the preview. Review any existing blocks affecting the new source.

Choose **Allow only specified IPs/subnets** to restrict other sources. Enter IPs, address ranges or CIDR blocks separated by commas. Review the proposed blocks or changes to existing rules, including IPv6 restrictions for dual-stack listeners. Advanced editing keeps the protocol, port, program, address family and adapter scope. Return to quick configuration to continue the draft. **Restore defaults** removes only exceptions entirely within the selected scope, keeping rules that also cover other addresses or adapters or whose scope is uncertain.

#### Rules

Renaming a rule shows the full old and new names in the preview and keeps access permissions unchanged. When changing source addresses, use **View rules** to review other rules that may still grant access. Protected rules are retained.

Select **Rules** on a port, connection or event to inspect related rules. The source, search and manual filters apply together. **All rules** clears the source and current filters. Going back restores the original filters and position. Open rule details to look up related local ports.

You can start configuring a port or drafting a new rule while firewall rules load. A status message appears above the preview button. Preview becomes available automatically once the rules and tags have loaded and the form is valid. If loading fails, retry from the form without losing your draft.

Existing rules are read-only while loading. Once ready, you can edit, enable, disable or delete writable rules. Detailed forms open in a side panel. Closing an unsaved edit offers the choice to keep editing or discard changes.

- **Filter and select:** filter by tag, target program and additional conditions. Select all covers every page of the filtered results and skips rows without a reliable identity. The toolbar counts writable, read-only and hidden selections. Hidden rows remain checked but are excluded from batch operations. When processing only executable items, dependent steps stay together.
- **Local tags:** even read-only rules can have local tags when their identity is known. Names contain 1–14 characters. Bulk edits can keep, add or remove assignments. A color change affects all uses of that tag. The temporary-rule tag persists across restarts; delete the rule manually when finished.
- **Protection settings:** use the shield at the top right to review Domain, Private and Public profiles. Adjust protection and default inbound or outbound actions where writable. Managed settings are read-only. Disabling protection, allowing inbound traffic by default or blocking outbound traffic by default requires additional confirmation.

**Preview and verify.** The editor flags a wider program, port or address scope. The preview lists before and after values in execution order. Open a row for the full conditions or the operation notes for backup and recovery information. Resolving a conflict updates the plan. A policy or tag version change invalidates the preview; review the draft and preview it again.

Before system changes, NetShift saves and verifies a snapshot of affected items. Failed backup or pre-write checks stop the operation. Use **Reverify** to check the result again, **Retry tags only** if saving tags failed, or **Retry unfinished items** to read the current policy and open a new preview. Tag-only edits leave Windows rules and access permissions unchanged.

#### Live connections

The [flow view](docs/images/firewall-flow-v0.2.1.png) opens by default. Select a process by name and PID. Inbound sources appear on the left and outbound destinations on the right. Connections to the same peer IP are grouped by direction. Line width represents connection count; arrows and moving dots indicate the initiator. Select an address, the remaining addresses or the central card for details. Switch to the list for individual endpoints, ports, states and related rules. Both views share filters and pause state.

- The page samples every two seconds. TCP direction uses handshake evidence when available. Loopback and unknown direction have separate labels. You can show closed sessions awaiting cleanup. UDP peers come from access events with a known direction in the last 30 seconds; check **Ports** for local bindings.
- Icons load from local executables in the background and are cached in memory, with a generic icon as fallback. When a selected process loses all connections, the graph keeps its last sample until you select another instance. Details flag adapters inferred from addresses. An outbound rule draft uses the remote service port.
- **Connection activity** compares consecutive complete samples and keeps up to 240 changes in memory. The first sample, resuming after a pause and recovery from interrupted collection establish a new baseline. Short connections between samples can be missed.

#### Access log

Logging starts off. Select **Check log sources** to see availability, permissions and coverage for allow and block events. Open the setup guide for requirements by source. Reopening the page, refreshing or changing networks keeps the previous check. Check again manually, including from the recording options while logging.

1. **Choose a source.** Select an available Windows Security or firewall text log and confirm. If no readable decision events are available, TCP observation samples newly established sessions every two seconds. It reports *Established* rather than a firewall decision and can miss short sessions.
2. **Inspect an event.** Details show the recorded event. **Rules** searches the current policy. Choose inbound or outbound if the direction is unknown. Reconnecting to the same source retains existing events. Recording statistics show gaps and reconnections.
3. **Manage records.** Recording continues across tabs. NetShift keeps up to 2,000 recent events in memory, including times, programs and endpoints. It does not collect message bodies. Confirming a source switch, stopping recording or exiting clears the session cache. Windows logs and audit settings remain unchanged.

#### Backup and restore

- **Back up current rules:** reread local rules, protection settings and tags regardless of filters or selection. Missing sources produce a partial backup. Snapshots exclude adapter IP settings, live sessions, access events and manual access records.
- **Restore or undo:** restore compares the snapshot with the current policy. Undo targets a specific verified change. Check duplicate rule names, replaced adapters and conflicts. Protection settings are excluded by default. Rules outside the backup are kept unless each deletion is confirmed. You can restore local tags only. If a backup is removed, replaced or fails validation, open details stay visible with affected actions disabled.
- **Actual access records:** policy read-back checks configuration. Use an independent client to test connectivity. Open the record action on a backup or the page-level records button to enter source, destination, protocol, port and outcome. Distinguish a new connection from an existing session. The default is *Unverified*. A successful result requires an application response or client receipt.

#### Lists and refresh

Sortable headers cycle through ascending, descending and original order. Sorting applies before pagination. Choose 50, 100, 200 or 500 rows per page, or all results. Each tab keeps its own sort and page settings. With a healthy policy watcher, switching tabs reuses a complete snapshot less than 30 seconds old. Manual refreshes share an in-progress query.

Ports, rules and live connections share a process filter. Hiding system processes keeps unclassified items and generic rules. Showing only third-party processes requires an identified non-system executable path. Rule classification follows the target program; policy origin is a separate filter.

### Toolbox

The [Toolbox](docs/images/toolbox-en-v0.2.1.png) has 14 entries in three groups. **Open** marks an existing child window. Select Proxy & Hosts, Network environments, Appearance & windows or Subnet calculator again to resume editing in that window.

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

- **Portable:** the default is the folder containing the EXE. Before upgrading, exit from the system tray, back up the active data folder and put the new executable in the original program folder. If close-to-tray is enabled, closing the main window leaves the old instance running.
- **Fresh installation:** the usual location is `%LOCALAPPDATA%\NetShift`. Existing `ip.dat` or `ip_history.txt` files in the program folder take precedence.
- **Legacy import:** only when `ip.dat` is absent, NetShift verifies a backup of `ip_history.txt`, saves and reads back the imported profiles, then archives the original. It reports skipped records with line numbers and reasons.

| File or folder | Contents |
|---|---|
| `ip.dat` | Profile library in INI format, written as UTF-8 with a BOM. |
| `settings.json` | Appearance, language, window positions, profile preferences, quick fills, recommendations, proxy settings and startup preferences. |
| `dhcp_history.json` | DHCP leases, notes, favorites and retention limit. |
| `environments.json` | Named environments, active state and information used to restore previous settings. |
| `snapshots/` and `ipv6_restore/` | Per-adapter configuration history and IPv6 recovery records. |
| `firewall-tags.json` | Local tag catalog, colors and assignments to rule instances. |
| `firewall-snapshots/` | Manual firewall backups, automatic pre-change snapshots, execution results and undo records. |
| `firewall-access-records.json` | Manually entered client outcomes and response summaries. Access log events stay in memory. |
| `network_config.log` | Operation log. When enabled, rotation creates a backup at 5 MiB and stops once ten backups exist. Existing backups are kept. |

### Migration and backup

**Move data on this PC:** choose **Move to this account**. You can cancel before restarting. An existing destination blocks scheduling. On the next start, NetShift copies the data listed above and the legacy history, verifies the copy, then switches directories. Migration includes firewall tags, snapshots and manual client records. Original files remain in place. A migration copy is kept in `backups/before-migration/` under the new folder.

**Transfer profiles to another PC:** use **Backup & import** to choose profiles or a site and export JSON. On the destination PC, preview the import, resolve name conflicts by skipping, overwriting or renaming, and map source adapter GUIDs to local adapters. NetShift rechecks the source and local profile library and backs up the existing `ip.dat` before committing.

- Toolbox profile export and firewall backup are separate. Profile JSON excludes Windows firewall policy, rule snapshots, firewall tags and access records. Choose an export location outside the protected data files and snapshot folders.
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

Output: `build/windows-amd64/netshift.exe`. This uses the current working tree, including uncommitted sources. To keep an earlier build, back up any existing executable with the same name first. The `-skip-installer` flag skips the installer and NSIS download. The release script expects its output directory to be absent, so use separate working trees for the two workflows.

### Offline build and release checks

The [release script](scripts/release.ps1) requires a clean Git working tree, cached Go dependencies and a local NSIS compiler. It extracts the current commit, runs a filtered test suite, `go vet` and `mygo vet`, builds both packages, checks the PE headers, application architecture and version, and generates SHA-256 checksums.

```powershell
# In a separate PowerShell 7 session, disable local diagnostics and screenshots.
$env:NETSHIFT_FW_READONLY = $env:NETSHIFT_FW_RENDER = ''

# Choose one command below. Verify and stage under .tmp/release-*/windows-amd64/
pwsh -NoProfile -File scripts/release.ps1 -StageOnly

# Generate local artifacts when build/windows-amd64 does not exist
pwsh -NoProfile -File scripts/release.ps1
```

Output directory: `build/windows-amd64/`. The script creates local files. The maintainer publishes them to GitHub Releases separately.

| File | Purpose |
|---|---|
| `netshift-v0.2.2.exe` | Portable executable |
| `netshift-setup-v0.2.2-amd64.exe` | Windows x64 installer |
| `SHA256SUMS.txt` | SHA-256 hashes for both files |

In the download folder, compare each file hash with the checksum list from the same release:

```powershell
Get-FileHash -Algorithm SHA256 -LiteralPath .\netshift-v0.2.2.exe, .\netshift-setup-v0.2.2-amd64.exe
Get-Content -LiteralPath .\SHA256SUMS.txt
```

### Debug and verification flags

- `NETSHIFT_NO_ELEVATE=1` disables requests to restart as administrator from the app.
- `NETSHIFT_LIVE=1` enables read-only tests using local adapters. Output may include actual addresses and hardware identifiers.
- `NETSHIFT_FW_RENDER` points to a new, empty folder by absolute path for [offline firewall screenshots](internal/ui/fw_polish_test.go) rendered with synthetic data.
- `NETSHIFT_FW_READONLY=1` enables the separate Windows x64 `TestFirewallReadOnlyCounts` diagnostic for local log sources, sockets and policy reads. Leave it unset for ordinary offline tests.
- `NETSHIFT_SHOTS` sets the output folder for `TestCaptureFrames`. Use an absolute path because Go runs tests from the package directory. This general fixture uses a fixed v0.2.0 version label.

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
- [internal/firewall](internal/firewall): listeners, connection samples, policy decisions, changes, tags, snapshots and manual client records. See [fw_workspace.go](internal/ui/fw_workspace.go) for the UI entry point.
- [internal/netdiag](internal/netdiag), [internal/pingfan](internal/pingfan), [internal/subnet](internal/subnet): connectivity checks, group ping and subnet calculations.
- [internal/launch](internal/launch), [internal/hostsys](internal/hostsys), [internal/macaddr](internal/macaddr): single instance, privileges, computer settings and MAC management.
- [Build instructions](#build-and-run), [release script](scripts/release.ps1) and [screenshots](docs/images): local builds, offline checks and images by version.

---

## Comparison with the Original

NetShift takes inspiration from kn007’s *IP Address Modifier 5.0 Remastered*. It is an independent Windows x64 implementation in Go and mygo. It retains adapter selection and grouped editing, adding site-based profiles, multi-adapter environments, guided split routing, per-adapter history and a firewall workspace.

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
  Crafted By <strong>OAyy</strong><br>
  Original Inspiration By <strong>kn007</strong>
</div>
