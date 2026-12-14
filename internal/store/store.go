// Package store reads and writes the app's files: ip.dat holds the saved
// profiles as INI sections, network_config.log the apply log, and
// ip_history.txt is the batch script's history file the app imports once.
package store

import (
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

// Store is the directory the app keeps its files in. It also remembers what
// its last log read found (LastLogTail) and which history it last wrote, so a
// view that keeps only the text can still say where the text sits in the
// file, and saving an unchanged history costs nothing.
type Store struct {
	Dir string

	lastTail      *LogTail         // the last ReadLogTail result
	countLogReads func(n int)      // counts the bytes of log reads; set by tests
	now           func() time.Time // the clock the backup file names come from; nil is time.Now
	damaged       bool             // dhcp_history.json did not parse and could not be backed up: do not overwrite it until its backup succeeds
	unreadable    bool             // dhcp_history.json could not be read: do not overwrite it until a load has read it
	saved         *savedHistory    // the history last written, with the file's size and time
	writes        int              // how many times a history was written; for the tests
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
// looks at the file and saves it. It writes a temporary file and renames it
// over the old one, so an interrupted save leaves the previous file whole.
func (s *Store) Save(profiles []model.Profile) error {
	var b strings.Builder
	b.WriteString("\ufeff")
	b.WriteString("; NetShift 配置文件\n")
	b.WriteString("; 每个 [方案名] 是一份可应用的配置，日期格式为 RFC3339\n")
	for i, p := range profiles {
		p = p.Clone()
		if p.UpdatedAt.IsZero() {
			p.UpdatedAt = time.Now()
		}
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
	if err := os.Rename(tmp, s.profilePath()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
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

// ImportLegacy turns ip_history.txt into profiles. The file's lines hold
// 地点,系统名,网卡,IP,掩码,网关,首选DNS,备用DNS with 未填写 for empty values;
// older 7-field lines have no 系统名. The batch script wrote it in the ANSI
// code page (GBK on a Chinese Windows), which DecodeText reads.
func (s *Store) ImportLegacy() ([]model.Profile, error) {
	raw, err := os.ReadFile(s.legacyPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	text := netcfg.DecodeText(raw)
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
		if gw != "" {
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
	return out, nil
}

// BackupLegacy renames ip_history.txt so the import happens only once.
func (s *Store) BackupLegacy(t time.Time) error {
	src := s.legacyPath()
	if _, err := os.Stat(src); err != nil {
		return nil
	}
	dst := filepath.Join(s.Dir, fmt.Sprintf("ip_history.%s.txt", t.Format("20060102-150405")))
	return os.Rename(src, dst)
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

// ReadRecentLog returns up to the last maxLines lines of network_config.log,
// read from the end of the file; see ReadLogTail for the encoding rules,
// the budget and the line length limit. Missing file returns "", nil.
func (s *Store) ReadRecentLog(maxLines int) (string, error) {
	tail, err := s.ReadLogTail(maxLines)
	return tail.Text, err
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
