// Package store reads and writes the app's files: ip.dat holds the saved
// profiles as INI sections, network_config.log the apply log, and
// ip_history.txt is the batch script's history file the app imports once.
package store

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"netshift/internal/model"
	"netshift/internal/netcfg"
)

// File names, next to the executable as the original tool keeps them.
const (
	ProfileFile = "ip.dat"
	LogFile     = "network_config.log"
	LegacyFile  = "ip_history.txt"
)

// Store is the directory the app keeps its files in.
type Store struct {
	Dir string
}

// New returns a store for dir.
func New(dir string) *Store { return &Store{Dir: dir} }

func (s *Store) profilePath() string { return filepath.Join(s.Dir, ProfileFile) }
func (s *Store) legacyPath() string  { return filepath.Join(s.Dir, LegacyFile) }

// LogPath returns the full path of network_config.log.
func (s *Store) LogPath() string { return filepath.Join(s.Dir, LogFile) }

func (s *Store) backupPath(t time.Time) string {
	return filepath.Join(s.Dir, fmt.Sprintf("ip.dat.bak-%s", t.Format("20060102-150405")))
}

// Load reads the profiles from ip.dat, whatever encoding an editor left it
// in (see netcfg.DecodeText). A missing file is not an error and yields no
// profiles. A file that does not parse is backed up and ignored, so a stale
// file never stops the app.
func (s *Store) Load() ([]model.Profile, error) {
	raw, err := os.ReadFile(s.profilePath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	profiles, perr := parseINI(netcfg.DecodeText(raw))
	if perr != nil {
		_ = os.WriteFile(s.backupPath(time.Now()), raw, 0o644)
		return nil, fmt.Errorf("%s 无法解析（原文件已备份为 ip.dat.bak-时间戳）：%w", ProfileFile, perr)
	}
	model.SortProfiles(profiles)
	return profiles, nil
}

// Save writes the profiles to ip.dat as UTF-8 with a byte order mark: the
// Notepad of Windows 10 1607 to 1809 reads a BOM-less UTF-8 file as ANSI and
// would turn every Chinese profile name into mojibake the moment the user
// looks at the file and saves it.
//
// It writes a temporary file in the same directory, closes it, reads it back
// and checks that the parser recovers every profile whole — every address
// with its mask, every gateway with its metric, the DNS order, the identity
// fields, the usage count and the update time — and only then renames it
// over the old one. A write that fails, or a file that would not read back as
// what was given, is an error that leaves ip.dat exactly as it was: a
// profile the INI cannot carry (a gateway the parser would skip, an address
// a "|" would split, a value a newline would break) is refused here instead
// of silently losing that part on the next load. A profile with no update
// time is stamped now, as before.
func (s *Store) Save(profiles []model.Profile) error {
	stamped := make([]model.Profile, 0, len(profiles))
	for _, p := range profiles {
		p = p.Clone()
		if p.UpdatedAt.IsZero() {
			p.UpdatedAt = time.Now()
		}
		stamped = append(stamped, p)
	}
	var b strings.Builder
	b.WriteString("\ufeff")
	b.WriteString("; NetShift 配置文件\n")
	b.WriteString("; 每个 [方案名] 是一份可应用的配置，日期格式为 RFC3339\n")
	for i, p := range stamped {
		if i > 0 {
			b.WriteString("\n")
		}
		writeSection(&b, p)
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	tmp := s.profilePath() + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := s.verifyWritten(tmp, stamped); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.profilePath()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// verifyWritten reads the temporary file back the way Load reads ip.dat and
// checks the parser recovers exactly want, profile by profile and field by
// field. The values are compared as the INI keeps them: trimmed, blank
// entries left out, a nil list and an empty one the same, the update time to
// the second RFC3339 writes. A field that comes back different names the
// profile and the field in the error.
func (s *Store) verifyWritten(path string, want []model.Profile) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	got, err := parseINI(netcfg.DecodeText(raw))
	if err != nil {
		return fmt.Errorf("%s 写入后无法回读，原文件未改动：%w", ProfileFile, err)
	}
	if len(got) != len(want) {
		return fmt.Errorf("%s 写入后回读不一致：写入 %d 个方案，回读 %d 个，原文件未改动", ProfileFile, len(want), len(got))
	}
	for i := range want {
		if field := persistedFieldDiff(want[i], got[i]); field != "" {
			return fmt.Errorf("方案「%s」的%s写入后回读不一致，原文件未改动", want[i].Name, field)
		}
	}
	return nil
}

// persistedFieldDiff returns the Chinese name of the first field the parser
// recovered differently from p, or "" when the two hold the same
// configuration.
func persistedFieldDiff(want, got model.Profile) string {
	switch {
	case iniText(want.Name) != got.Name:
		return "名称"
	case iniText(want.Location) != got.Location:
		return "地点"
	case iniText(want.Adapter) != got.Adapter:
		return "网卡"
	case want.DHCP != got.DHCP:
		return "获取方式"
	case !sameText(iniList(want.IPv4), got.IPv4):
		return "IP 地址"
	case !sameText(iniList(want.Masks), got.Masks):
		return "子网掩码"
	case !sameGateways(want.Gateways, got.Gateways):
		return "网关"
	case !sameText(iniList(want.DNS), got.DNS):
		return "DNS"
	case iniText(want.Computer) != got.Computer:
		return "计算机名"
	case iniText(want.Workgroup) != got.Workgroup:
		return "工作组"
	case iniText(want.MAC) != got.MAC:
		return "MAC 地址"
	case want.Usage != got.Usage:
		return "使用次数"
	case !want.UpdatedAt.Truncate(time.Second).Equal(got.UpdatedAt):
		return "更新时间"
	}
	return ""
}

// iniText is a value as parseINI reads it back: invalid UTF-8 replaced the
// way writeSection replaces it, and trimmed the way every value is.
func iniText(v string) string {
	return strings.TrimSpace(strings.ToValidUTF8(v, "\uFFFD"))
}

// iniList is a list as the file is asked to keep it: each entry trimmed,
// blank entries left out (they are written as nothing), invalid UTF-8
// replaced the way writeSection replaces it. An entry that carries a list
// separator is kept whole here, so a parseINI that splits it shows up as the
// difference it is.
func iniList(list []string) []string {
	var out []string
	for _, v := range list {
		if v = iniText(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// sameText compares two string lists; nil and empty are the same.
func sameText(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// sameGateways compares gateways as the file keeps them: the address trimmed,
// the metric as it is. A gateway parseINI skips leaves got shorter, which is
// the difference.
func sameGateways(want, got []model.Gateway) bool {
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if strings.TrimSpace(want[i].Addr) != got[i].Addr || want[i].Metric != got[i].Metric {
			return false
		}
	}
	return true
}

func writeSection(b *strings.Builder, p model.Profile) {
	fmt.Fprintf(b, "[%s]\n", strings.ToValidUTF8(p.Name, "\uFFFD"))
	kv := func(k, v string) {
		if v == "" {
			return
		}
		fmt.Fprintf(b, "%s=%s\n", k, strings.ToValidUTF8(v, "\uFFFD"))
	}
	kv("Location", p.Location)
	kv("Adapter", p.Adapter)
	if p.DHCP {
		kv("DHCP", "1")
	} else {
		kv("DHCP", "0")
	}
	kv("IPv4", strings.Join(p.IPv4, "|"))
	kv("Masks", strings.Join(p.Masks, "|"))
	var gws []string
	for _, g := range p.Gateways {
		gws = append(gws, g.String())
	}
	kv("Gateways", strings.Join(gws, ";"))
	kv("DNS", strings.Join(p.DNS, ";"))
	kv("Computer", p.Computer)
	kv("Workgroup", p.Workgroup)
	kv("MAC", p.MAC)
	kv("Usage", fmt.Sprint(p.Usage))
	kv("UpdatedAt", p.UpdatedAt.Format(time.RFC3339))
}

// parseINI reads the section-per-profile INI the app writes. Unknown keys are
// ignored so a newer file still loads, and a few hand-written aliases (ip,
// mask, gateway, dns1, dns2) are accepted next to NetShift's own keys. A
// section whose keys are none of these is the original tool's obfuscated
// ip.dat: loading it would only produce blank profiles, so it is an error,
// and Load backs the file up instead.
func parseINI(raw string) ([]model.Profile, error) {
	raw = strings.TrimPrefix(raw, "\ufeff")
	var (
		out        []model.Profile
		cur        *model.Profile
		sectionNo  int      // 1-based number of the section being read
		curKeys    int      // key=value lines it holds
		curKnown   int      // of which NetShift recognizes
		curUnknown []string // the others, for the error message
	)
	lineNo := 0
	closeSection := func() error {
		if cur == nil {
			return nil
		}
		if curKeys > 0 && curKnown == 0 {
			return fmt.Errorf("第 %d 个方案 [%s] 的 %d 个键（%s）均不是 NetShift 配置键，疑似原版工具的 ip.dat",
				sectionNo, cur.Name, curKeys, strings.Join(curUnknown, "、"))
		}
		out = append(out, *cur)
		return nil
	}
	for _, line := range strings.Split(raw, "\n") {
		lineNo++
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") {
				return nil, fmt.Errorf("第 %d 行缺少 ]", lineNo)
			}
			if err := closeSection(); err != nil {
				return nil, err
			}
			sectionNo++
			cur = &model.Profile{Name: strings.TrimSpace(line[1 : len(line)-1])}
			curKeys, curKnown, curUnknown = 0, 0, nil
			continue
		}
		if cur == nil {
			return nil, fmt.Errorf("第 %d 行键值出现在任何 [方案] 之前", lineNo)
		}
		i := strings.IndexByte(line, '=')
		if i < 0 {
			return nil, fmt.Errorf("第 %d 行缺少 =", lineNo)
		}
		key := strings.ToLower(strings.TrimSpace(line[:i]))
		val := strings.TrimSpace(line[i+1:])
		known := true
		switch key {
		case "location":
			cur.Location = val
		case "adapter":
			cur.Adapter = val
		case "dhcp":
			cur.DHCP = val == "1" || strings.EqualFold(val, "true")
		case "ipv4":
			cur.IPv4 = splitList(val, "|")
		case "masks":
			cur.Masks = splitList(val, "|")
		case "gateways":
			for _, s := range splitList(val, ";") {
				if g, err := model.ParseGateway(s); err == nil {
					cur.Gateways = append(cur.Gateways, g)
				}
			}
		case "dns":
			cur.DNS = splitList(val, ";")
		case "computer":
			cur.Computer = val
		case "workgroup":
			cur.Workgroup = val
		case "mac":
			cur.MAC = val
		case "usage":
			fmt.Sscanf(val, "%d", &cur.Usage)
		case "updatedat":
			if t, err := time.Parse(time.RFC3339, val); err == nil {
				cur.UpdatedAt = t
			}
		// Hand-written or older aliases, honoured only where NetShift's own
		// key did not already fill the field.
		case "ip":
			if len(cur.IPv4) == 0 {
				cur.IPv4 = splitList(val, "|")
			}
		case "mask":
			if len(cur.Masks) == 0 {
				cur.Masks = splitList(val, "|")
			}
		case "gateway":
			if len(cur.Gateways) == 0 {
				for _, s := range splitList(val, ";") {
					if g, err := model.ParseGateway(s); err == nil {
						cur.Gateways = append(cur.Gateways, g)
					}
				}
			}
		case "dns1", "dns2":
			if val != "" && !containsString(cur.DNS, val) {
				cur.DNS = append(cur.DNS, val)
			}
		default:
			known = false
			curUnknown = append(curUnknown, key)
		}
		curKeys++
		if known {
			curKnown++
		}
	}
	if err := closeSection(); err != nil {
		return nil, err
	}
	return out, nil
}

// containsString reports whether list holds s exactly.
func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func splitList(s, sep string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	parts := strings.Split(s, sep)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// LegacyExists reports whether the batch script's history file is present.
func (s *Store) LegacyExists() bool {
	_, err := os.Stat(s.legacyPath())
	return err == nil
}

// ProfileFileMissing reports whether ip.dat does not exist at all, as
// opposed to existing and holding no profiles: only a machine without the
// file is one the batch script's history is to be imported into.
func (s *Store) ProfileFileMissing() bool {
	_, err := os.Stat(s.profilePath())
	return os.IsNotExist(err)
}

// ImportLegacy turns ip_history.txt into profiles. The file's lines hold
// 地点,系统名,网卡,IP,掩码,网关,首选DNS,备用DNS with 未填写 for empty values;
// older 7-field lines have no 系统名. The batch script wrote it in the ANSI
// code page (GBK on a Chinese Windows), which DecodeText reads. A missing
// file is not an error and yields no profiles.
func (s *Store) ImportLegacy() ([]model.Profile, error) {
	raw, err := os.ReadFile(s.legacyPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return parseLegacy(netcfg.DecodeText(raw)), nil
}

// LegacyMigration is what MigrateLegacy did.
type LegacyMigration struct {
	Imported   []model.Profile // the profiles now in ip.dat
	Backup     string          // the verified copy of ip_history.txt taken before anything was written
	Archived   string          // where ip_history.txt was moved once ip.dat held the import; "" if that failed
	ArchiveErr error           // why the move failed, when it did
}

// MigrateLegacy imports the batch script's ip_history.txt into a new ip.dat
// in steps that each leave the user's files whole when they fail:
//
//  1. the old file is copied to ip_history.bak-<time>.txt and the copy read
//     back; when that fails nothing else happens;
//  2. ip.dat is written from the import, which Save verifies by reading it
//     back; when that fails the copy is removed and ip.dat is left as it
//     was, absent;
//  3. only then is the old file renamed to ip_history.<time>.txt, under a
//     name no existing file has. A rename that fails does not undo the
//     import — ip.dat is in place, so the next start does not import again —
//     and ArchiveErr says what to tell the user.
//
// It refuses when ip.dat already exists or ip_history.txt is missing, and
// does nothing when the old file holds no importable line.
func (s *Store) MigrateLegacy(now time.Time) (LegacyMigration, error) {
	var m LegacyMigration
	if !s.ProfileFileMissing() {
		return m, fmt.Errorf("%s 已存在，不导入 %s", ProfileFile, LegacyFile)
	}
	raw, err := os.ReadFile(s.legacyPath())
	if err != nil {
		return m, err
	}
	m.Imported = parseLegacy(netcfg.DecodeText(raw))
	if len(m.Imported) == 0 {
		return m, nil
	}
	m.Backup, err = s.backupLegacy(raw, now)
	if err != nil {
		return LegacyMigration{}, fmt.Errorf("备份 %s 失败，未迁移：%w", LegacyFile, err)
	}
	if err := s.Save(m.Imported); err != nil {
		_ = os.Remove(m.Backup)
		return LegacyMigration{}, fmt.Errorf("写入 %s 失败，未迁移：%w", ProfileFile, err)
	}
	m.Archived, m.ArchiveErr = s.archiveLegacy(now)
	return m, nil
}

// backupLegacy copies the old file's bytes to ip_history.bak-<time>.txt under
// the first free name of that shape, never over a file that exists, and
// checks the copy by reading it back. A copy that cannot be written or does
// not read back is removed and reported.
func (s *Store) backupLegacy(raw []byte, now time.Time) (string, error) {
	path, err := s.freePath("ip_history.bak-%s", "txt", now)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	_, werr := f.Write(raw)
	cerr := f.Close()
	if werr != nil {
		_ = os.Remove(path)
		return "", werr
	}
	if cerr != nil {
		_ = os.Remove(path)
		return "", cerr
	}
	back, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(back, raw) {
		_ = os.Remove(path)
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("副本回读与原文件不一致")
	}
	return path, nil
}

// archiveLegacy moves the old file to ip_history.<time>.txt under the first
// free name of that shape, so no earlier archive or backup is overwritten.
func (s *Store) archiveLegacy(now time.Time) (string, error) {
	path, err := s.freePath("ip_history.%s", "txt", now)
	if err != nil {
		return "", err
	}
	if err := os.Rename(s.legacyPath(), path); err != nil {
		return "", err
	}
	return path, nil
}

// freeNameTries is how many suffixed variants of a backup or archive name
// are tried before giving up: a collision means a file of the same second,
// so a handful covers any run of retries.
const freeNameTries = 9

// freePath returns a path in the store's directory shaped fmt with the time
// stamped into it — "<stem>-2.<ext>" when that exists, then -3, and so on up
// to freeNameTries — that no file or directory has. The backup then takes
// its name with O_EXCL, so a file appearing in between makes the open fail
// instead of being overwritten; the archive renames onto a name checked
// free in the same call, and nothing else writes names of that shape.
func (s *Store) freePath(shape, ext string, now time.Time) (string, error) {
	base := fmt.Sprintf(shape, now.Format("20060102-150405"))
	for n := 1; n <= freeNameTries; n++ {
		name := base
		if n > 1 {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		path := filepath.Join(s.Dir, name+"."+ext)
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			return path, nil
		}
	}
	return "", fmt.Errorf("%s*.%s 的文件名均已占用", base, ext)
}

// parseLegacy turns the text of ip_history.txt into profiles, one per line
// that holds an address: the fields are trimmed, 未填写 is empty, a name
// that is taken gets " (2)" and so on, and a gateway that is not an address
// is left out — the file cannot keep one, and Save would refuse the whole
// import for it.
func parseLegacy(text string) []model.Profile {
	var out []model.Profile
	used := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" {
			continue
		}
		f := strings.Split(line, ",")
		for i := range f {
			v := strings.TrimSpace(f[i])
			if v == "未填写" {
				v = ""
			}
			f[i] = v
		}
		var site, sys, adapter, ip, mask, gw, dns1, dns2 string
		switch len(f) {
		case 7: // 7-field: 地点,网卡,IP,掩码,网关,首选DNS,备用DNS
			site, adapter, ip, mask, gw, dns1, dns2 = f[0], f[1], f[2], f[3], f[4], f[5], f[6]
		default:
			if len(f) < 8 {
				continue
			}
			site, sys, adapter, ip, mask, gw, dns1, dns2 = f[0], f[1], f[2], f[3], f[4], f[5], f[6], f[7]
		}
		if ip == "" {
			continue
		}
		name := site
		if sys != "" {
			name = site + " " + sys
		}
		if name == "" {
			name = ip
		}
		base := name
		for n := 2; used[name]; n++ {
			name = fmt.Sprintf("%s (%d)", base, n)
		}
		used[name] = true
		p := model.Profile{
			Name:     name,
			Location: site,
			Adapter:  adapter,
			IPv4:     []string{ip},
			Masks:    []string{mask},
			DNS:      nil,
			Computer: sys,
			Usage:    1,
		}
		if gw != "" && model.ValidateIPv4(gw) == nil {
			p.Gateways = []model.Gateway{{Addr: gw}}
		}
		if dns1 != "" {
			p.DNS = append(p.DNS, dns1)
		}
		if dns2 != "" {
			p.DNS = append(p.DNS, dns2)
		}
		out = append(out, p)
	}
	return out
}

// LogFormat renders one applied configuration the way the batch script writes
// it, so existing logs stay consistent.
func LogFormat(now time.Time, site, sys, adapter string, p model.Profile) string {
	var b strings.Builder
	b.WriteString("===============================\n")
	fmt.Fprintf(&b, "时间：%s\n", now.Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "项目地点：%s\n", site)
	fmt.Fprintf(&b, "系统名称：%s\n", sys)
	fmt.Fprintf(&b, "网卡：%s\n", adapter)
	if p.DHCP {
		b.WriteString("获取方式：自动获取 IP 和 DNS\n")
		fmt.Fprintf(&b, "IP地址：%s\n", "DHCP")
		fmt.Fprintf(&b, "子网掩码：%s\n", "DHCP")
		fmt.Fprintf(&b, "网关：%s\n", "DHCP")
		fmt.Fprintf(&b, "首选 DNS：%s\n", "DHCP")
		fmt.Fprintf(&b, "备用 DNS：%s\n", "DHCP")
	} else {
		fmt.Fprintf(&b, "IP地址：%s\n", strings.Join(p.IPv4, " "))
		fmt.Fprintf(&b, "子网掩码：%s\n", strings.Join(p.Masks, " "))
		fmt.Fprintf(&b, "网关：%s\n", orUnset(p.PrimaryGateway()))
		fmt.Fprintf(&b, "首选 DNS：%s\n", orUnset(p.PrimaryDNS()))
		fmt.Fprintf(&b, "备用 DNS：%s\n", orUnset(p.SecondaryDNS()))
	}
	b.WriteString("===============================\n")
	return b.String()
}

// LogRoute renders one applied static route the way the batch script does.
func LogRoute(now time.Time, site, sys, adapter, net, mask, gw, note string) string {
	var b strings.Builder
	writeRouteLogHeader(&b, now, site, sys, adapter)
	fmt.Fprintf(&b, "目标网段：%s\n", net)
	fmt.Fprintf(&b, "子网掩码：%s\n", mask)
	fmt.Fprintf(&b, "下一跳网关：%s\n", gw)
	writeRouteLogTail(&b, note)
	return b.String()
}

// RouteLogTarget is one destination network of an applied split route, for
// LogRoutes.
type RouteLogTarget struct {
	Net    string
	Mask   string
	Direct bool // the network is the adapter's own: reached directly, no route added
}

// LogRoutes renders an applied split route with any number of destination
// networks, the way the batch script does. One network reads exactly like
// LogRoute; several are listed one per line, each marked （直连，未添加） when
// it was reached directly, under the one gateway they share.
func LogRoutes(now time.Time, site, sys, adapter string, targets []RouteLogTarget, gw, note string) string {
	if len(targets) <= 1 {
		var t RouteLogTarget
		if len(targets) == 1 {
			t = targets[0]
		}
		return LogRoute(now, site, sys, adapter, t.Net, t.Mask, gw, note)
	}
	var b strings.Builder
	writeRouteLogHeader(&b, now, site, sys, adapter)
	fmt.Fprintf(&b, "目标网段（共 %d 个）：\n", len(targets))
	for _, t := range targets {
		fmt.Fprintf(&b, "  %s %s", t.Net, t.Mask)
		if t.Direct {
			b.WriteString("（直连，未添加）")
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "下一跳网关：%s\n", gw)
	writeRouteLogTail(&b, note)
	return b.String()
}

// writeRouteLogHeader writes the lines every route log entry starts with.
func writeRouteLogHeader(b *strings.Builder, now time.Time, site, sys, adapter string) {
	b.WriteString("===============================\n")
	fmt.Fprintf(b, "时间：%s\n", now.Format("2006-01-02 15:04:05"))
	b.WriteString("操作：内网分流路由\n")
	fmt.Fprintf(b, "项目地点：%s\n", site)
	if sys != "" {
		fmt.Fprintf(b, "系统名称：%s\n", sys)
	}
	fmt.Fprintf(b, "网卡：%s\n", adapter)
}

// writeRouteLogTail writes the optional note and the closing rule.
func writeRouteLogTail(b *strings.Builder, note string) {
	if note != "" {
		fmt.Fprintf(b, "备注：%s\n", note)
	}
	b.WriteString("===============================\n")
}

func orUnset(s string) string {
	if s == "" {
		return "未填写"
	}
	return s
}

// AppendLog appends text to the log file.
func (s *Store) AppendLog(text string) error {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(s.LogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(text)
	return err
}

// ReadRecentLog returns up to the last maxLines lines of network_config.log.
// Missing file returns "", nil. The log may hold GBK entries from the batch
// script above UTF-8 entries from this app; DecodeText sorts that out.
func (s *Store) ReadRecentLog(maxLines int) (string, error) {
	raw, err := os.ReadFile(s.LogPath())
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	text := netcfg.DecodeText(raw)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n"), nil
}

// Names returns the profile names, sorted.
func Names(profiles []model.Profile) []string {
	out := make([]string, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, p.Name)
	}
	sort.Strings(out)
	return out
}
