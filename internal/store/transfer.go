package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"netshift/internal/environment"
	"netshift/internal/model"
	"netshift/internal/netcfg"
	"netshift/internal/sysnet"
)

// Versioned single-document backup format (I2). The payload is compact JSON
// whose SHA-256 is stored in the envelope; unknown fields in the envelope or
// payload are ignored when reading, so newer documents stay readable.
const (
	BackupFormat        = "netshift-backup"
	BackupVersion       = 1
	BackupChecksumAlgo  = "sha256:"
	BackupMaxBytes      = 32 << 20
	BackupMaxProfiles   = 5000
	BackupMaxDHCP       = 50000
	BackupMaxEnvs       = 500
	BackupMaxPrefsItems = 50000
)

// BackupProfile is one profile in a backup, with the source adapter GUID
// when it was known so another machine can map it to a local adapter.
type BackupProfile struct {
	Profile           model.Profile `json:"profile"`
	SourceAdapterGUID string        `json:"source_adapter_guid,omitempty"`
}

// BackupPayload is the backup document's content. Only profiles are ever
// imported; the other sections are archived for the user and never written
// into the current app's settings, environments or history.
type BackupPayload struct {
	Appearance         *model.AppearanceSettings  `json:"appearance,omitempty"`
	Profiles           []BackupProfile            `json:"profiles,omitempty"`
	ProfilePreferences *model.ProfilePreferences  `json:"profile_preferences,omitempty"`
	Recommendations    *model.RecommendationState `json:"recommendations,omitempty"`
	QuickFill          *QuickFillPrefs            `json:"quick_fill,omitempty"`
	SubnetTool         *SubnetPrefs               `json:"subnet_tool,omitempty"`
	DHCPHistory        *model.DHCPHistory         `json:"dhcp_history,omitempty"`
	Environments       []*environment.Environment `json:"environments,omitempty"`
	IncludesIdentity   bool                       `json:"includes_identity,omitempty"`
}

// BackupDocument is the versioned JSON envelope written to and read from a
// local backup file.
type BackupDocument struct {
	Format     string          `json:"format"`
	Version    int             `json:"version"`
	ExportedAt time.Time       `json:"exported_at"`
	Checksum   string          `json:"checksum"`
	Payload    json.RawMessage `json:"payload"`
}

// BackupExportOptions selects what a backup contains. Profiles are the
// already-selected profiles from the current library; the other sections
// are read from the Store directory when selected. Identity fields
// (computer, workgroup, MAC) are stripped unless IncludeIdentity is set.
type BackupExportOptions struct {
	Profiles            []model.Profile
	AdapterGUIDByName   map[string]string
	IncludePreferences  bool
	IncludeDHCPHistory  bool
	IncludeEnvironments bool
	IncludeIdentity     bool
	AppVersion          string
	Now                 time.Time
}

// BackupSummary describes a built backup without exposing its contents.
type BackupSummary struct {
	Profiles         int
	DHCPEntries      int
	Environments     int
	PreferenceParts  []string
	ArchivedSections []string
	IncludesIdentity bool
	Bytes            int
}

// ReadBackupFile reads and validates a backup file, bounding its size before
// reading the whole file.
func (s *Store) ReadBackupFile(path string) (BackupDocument, BackupPayload, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("请选择本地备份文件")
	}
	file, err := os.Open(path)
	if err != nil {
		return BackupDocument{}, BackupPayload{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return BackupDocument{}, BackupPayload{}, err
	}
	if info.IsDir() {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("备份路径是目录：%s", path)
	}
	if !info.Mode().IsRegular() {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("请选择常规备份文件")
	}
	if info.Size() > BackupMaxBytes {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("备份文件大小 %d 字节超过上限 %d 字节", info.Size(), BackupMaxBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(file, BackupMaxBytes+1))
	if err != nil {
		return BackupDocument{}, BackupPayload{}, err
	}
	return DecodeBackup(raw)
}

// DecodeBackup validates the envelope, version, size, payload JSON and
// SHA-256 checksum before parsing the payload; field and count validation is
// part of the same read so a damaged document is refused before any preview.
func DecodeBackup(raw []byte) (BackupDocument, BackupPayload, error) {
	if len(raw) > BackupMaxBytes {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("备份文件大小 %d 字节超过上限 %d 字节", len(raw), BackupMaxBytes)
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("备份文件为空")
	}
	var doc BackupDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("备份文件不是有效 JSON：%w", err)
	}
	if doc.Format != BackupFormat {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("不是 NetShift 备份文档（格式 %q）", doc.Format)
	}
	if doc.Version != BackupVersion {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("备份文档版本 %d 不受支持（当前支持 %d）", doc.Version, BackupVersion)
	}
	if !strings.HasPrefix(doc.Checksum, BackupChecksumAlgo) || len(doc.Checksum) != len(BackupChecksumAlgo)+64 {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("备份内容摘要格式无效")
	}
	trimmedPayload := bytes.TrimSpace(doc.Payload)
	if len(trimmedPayload) == 0 || trimmedPayload[0] != '{' {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("备份缺少 JSON 对象载荷")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, trimmedPayload); err != nil {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("备份载荷不是有效 JSON：%w", err)
	}
	sum := sha256.Sum256(compact.Bytes())
	want := BackupChecksumAlgo + hex.EncodeToString(sum[:])
	if !strings.EqualFold(doc.Checksum, want) {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("备份内容摘要校验失败：文件内容已改变或已损坏")
	}
	var payload BackupPayload
	if err := json.Unmarshal(compact.Bytes(), &payload); err != nil {
		return BackupDocument{}, BackupPayload{}, fmt.Errorf("备份载荷无法解析：%w", err)
	}
	if err := validateBackupPayload(&payload); err != nil {
		return BackupDocument{}, BackupPayload{}, err
	}
	doc.Payload = append(json.RawMessage(nil), compact.Bytes()...)
	return doc, payload, nil
}

// BuildBackup collects the selected sections from the current Store directory
// and selected profiles, validates and strips defaults, then encodes the
// versioned checksummed document. No file is written by this call.
func (s *Store) BuildBackup(opts BackupExportOptions) ([]byte, BackupSummary, error) {
	var payload BackupPayload
	payload.IncludesIdentity = opts.IncludeIdentity
	var summary BackupSummary
	summary.IncludesIdentity = opts.IncludeIdentity
	if len(opts.Profiles) > BackupMaxProfiles {
		return nil, BackupSummary{}, fmt.Errorf("方案数量 %d 超过备份上限 %d", len(opts.Profiles), BackupMaxProfiles)
	}
	names := map[string]bool{}
	for _, original := range opts.Profiles {
		p := original.Clone()
		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" {
			return nil, BackupSummary{}, fmt.Errorf("所选方案缺少名称")
		}
		key := strings.ToLower(p.Name)
		if names[key] {
			return nil, BackupSummary{}, fmt.Errorf("所选方案名称重复：%s", p.Name)
		}
		names[key] = true
		if !opts.IncludeIdentity {
			p.Computer = ""
			p.Workgroup = ""
			p.MAC = ""
		}
		if err := validateBackupProfile(p); err != nil {
			return nil, BackupSummary{}, fmt.Errorf("方案「%s」字段无效：%w", p.Name, err)
		}
		guid := ""
		if opts.AdapterGUIDByName != nil {
			guid = strings.TrimSpace(opts.AdapterGUIDByName[strings.ToLower(strings.TrimSpace(original.Adapter))])
			if guid == "" {
				guid = strings.TrimSpace(opts.AdapterGUIDByName[strings.TrimSpace(original.Adapter)])
			}
		}
		payload.Profiles = append(payload.Profiles, BackupProfile{Profile: p, SourceAdapterGUID: guid})
	}
	summary.Profiles = len(payload.Profiles)
	if opts.IncludePreferences {
		// 只归档可移植的设置；不复制 data_location、登录启动、窗口坐标等本机状态。
		var appearance model.AppearanceSettings
		if found, err := s.loadSettingsNamespace("appearance", &appearance); err != nil {
			return nil, BackupSummary{}, fmt.Errorf("读取外观设置失败：%w", err)
		} else if found {
			appearance = appearance.Normalize()
			payload.Appearance = &appearance
		}
		prefs, err := s.LoadProfilePreferences()
		if err != nil {
			return nil, BackupSummary{}, fmt.Errorf("读取方案偏好失败：%w", err)
		}
		recs, err := s.LoadRecommendations()
		if err != nil {
			return nil, BackupSummary{}, fmt.Errorf("读取推荐记录失败：%w", err)
		}
		qf, err := s.LoadQuickFill()
		if err != nil {
			return nil, BackupSummary{}, fmt.Errorf("读取快填偏好失败：%w", err)
		}
		sub, err := s.LoadSubnetPrefs()
		if err != nil {
			return nil, BackupSummary{}, fmt.Errorf("读取子网记录失败：%w", err)
		}
		if len(prefs.Profiles) > BackupMaxPrefsItems {
			return nil, BackupSummary{}, fmt.Errorf("方案偏好条目超过上限 %d", BackupMaxPrefsItems)
		}
		payload.ProfilePreferences = &prefs
		payload.Recommendations = &recs
		payload.QuickFill = &qf
		payload.SubnetTool = &sub
		summary.PreferenceParts = []string{"方案偏好", "推荐记录", "快填偏好", "子网最近记录"}
		if payload.Appearance != nil {
			summary.PreferenceParts = append(summary.PreferenceParts, "外观")
		}
	}
	if opts.IncludeDHCPHistory {
		history, err := s.LoadDHCPHistory()
		if err != nil {
			return nil, BackupSummary{}, fmt.Errorf("读取 DHCP 历史失败：%w", err)
		}
		h := history.NormalizedCopy()
		if !opts.IncludeIdentity {
			for i := range h.Entries {
				h.Entries[i].MAC = ""
			}
		}
		if len(h.Entries) > BackupMaxDHCP {
			return nil, BackupSummary{}, fmt.Errorf("DHCP 历史条目 %d 超过备份上限 %d", len(h.Entries), BackupMaxDHCP)
		}
		payload.DHCPHistory = &h
		summary.DHCPEntries = len(h.Entries)
	}
	if opts.IncludeEnvironments {
		state, err := environment.NewStore(s.Dir).Load()
		if err != nil {
			return nil, BackupSummary{}, fmt.Errorf("读取命名环境失败：%w", err)
		}
		if len(state.Environments) > BackupMaxEnvs {
			return nil, BackupSummary{}, fmt.Errorf("命名环境数量 %d 超过备份上限 %d", len(state.Environments), BackupMaxEnvs)
		}
		for _, env := range state.Environments {
			if env == nil {
				return nil, BackupSummary{}, fmt.Errorf("命名环境含有空记录")
			}
			copyEnv := env.Clone()
			// 保持和恢复不会使用编辑器残留地址，避免将这些内容带入归档。
			if proxy := copyEnv.Proxy; proxy != nil {
				if proxy.Action.Effective() != environment.ActionApply {
					proxy.Server, proxy.Override, proxy.PAC = "", "", ""
				} else if sysnet.ContainsProxyCredentials(proxy.Server) || sysnet.ContainsProxyCredentials(proxy.Override) || sysnet.ContainsProxyCredentials(proxy.PAC) {
					return nil, BackupSummary{}, fmt.Errorf("环境「%s」的代理设置含身份验证信息，未导出", env.Name)
				}
			}
			if err := copyEnv.Validate(); err != nil {
				return nil, BackupSummary{}, fmt.Errorf("命名环境「%s」无效：%w", env.Name, err)
			}
			payload.Environments = append(payload.Environments, copyEnv)
		}
		summary.Environments = len(payload.Environments)
	}
	if len(payload.Profiles) == 0 && payload.ProfilePreferences == nil && payload.DHCPHistory == nil && len(payload.Environments) == 0 {
		return nil, BackupSummary{}, fmt.Errorf("未选择任何备份内容")
	}
	payloadRaw, err := json.Marshal(payload)
	if err != nil {
		return nil, BackupSummary{}, err
	}
	if len(payloadRaw) > BackupMaxBytes {
		return nil, BackupSummary{}, fmt.Errorf("备份载荷 %d 字节超过上限 %d 字节", len(payloadRaw), BackupMaxBytes)
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	sum := sha256.Sum256(payloadRaw)
	doc := BackupDocument{
		Format:     BackupFormat,
		Version:    BackupVersion,
		ExportedAt: now,
		Checksum:   BackupChecksumAlgo + hex.EncodeToString(sum[:]),
		Payload:    payloadRaw,
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, BackupSummary{}, err
	}
	out = append(out, '\n')
	if len(out) > BackupMaxBytes {
		return nil, BackupSummary{}, fmt.Errorf("备份文件 %d 字节超过上限 %d 字节", len(out), BackupMaxBytes)
	}
	summary.ArchivedSections = archivedSectionsOf(payload)
	summary.Bytes = len(out)
	return out, summary, nil
}

// WriteBackupFile atomically publishes a validated backup document to a
// user-chosen local file. The temporary file is created exclusively in the
// target directory, read back and re-decoded before publishing. An existing
// file refuses unless confirmOverwrite is true; app data files are refused
// even with confirmation.
func (s *Store) WriteBackupFile(path string, data []byte, confirmOverwrite bool) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("请选择本地输出文件路径")
	}
	if len(data) == 0 || len(data) > BackupMaxBytes {
		return fmt.Errorf("备份文件大小无效或超过上限 %d 字节", BackupMaxBytes)
	}
	if _, _, err := DecodeBackup(data); err != nil {
		return fmt.Errorf("生成的备份未通过校验：%w", err)
	}
	target, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	target = filepath.Clean(target)
	if s.isProtectedBackupTarget(target) {
		return fmt.Errorf("不能覆盖应用自身数据文件：%s", target)
	}
	var original os.FileInfo
	if info, serr := os.Lstat(target); serr == nil {
		if info.IsDir() {
			return fmt.Errorf("输出路径是目录：%s", target)
		}
		if !confirmOverwrite {
			return fmt.Errorf("输出文件已存在：%s；请明确勾选允许覆盖后重试", target)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("输出目标不是常规文件")
		}
		original = info
	} else if !os.IsNotExist(serr) {
		return serr
	}
	dir := filepath.Dir(target)
	tmpFile, err := os.CreateTemp(dir, "."+filepath.Base(target)+".tmp-*")
	if err != nil {
		return fmt.Errorf("无法在目标目录创建独占临时文件：%w", err)
	}
	tmp := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	_ = tmpFile.Chmod(0o644)
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	back, err := os.ReadFile(tmp)
	if err != nil {
		return err
	}
	if !bytes.Equal(back, data) {
		return fmt.Errorf("备份临时文件回读不一致，未发布")
	}
	if _, _, err := DecodeBackup(back); err != nil {
		return fmt.Errorf("备份临时文件回读校验失败，未发布：%w", err)
	}
	if original != nil {
		now, statErr := os.Lstat(target)
		if statErr != nil || !os.SameFile(original, now) || original.Size() != now.Size() || !original.ModTime().Equal(now.ModTime()) || s.isProtectedBackupTarget(target) {
			return fmt.Errorf("导出期间目标发生变化，已保留目标文件")
		}
		err = renameOverwrite(tmp, target)
	} else {
		err = renameNoReplace(tmp, target)
	}
	if err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *Store) isProtectedBackupTarget(target string) bool {
	clean := func(p string) string {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if dir, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
			p = filepath.Join(dir, filepath.Base(p))
		}
		return strings.ToLower(filepath.Clean(p))
	}
	t := clean(target)
	protected := []string{
		s.profilePath(), s.SettingsPath(), s.DHCPHistoryPath(), s.LogPath(), s.legacyPath(),
		filepath.Join(s.Dir, environment.FileName),
		filepath.Join(s.Dir, "window-state.json"),
		filepath.Join(s.Dir, FirewallTagsFile),
		filepath.Join(s.Dir, FirewallEvidenceFile),
	}
	current, _ := os.Stat(target)
	for _, p := range protected {
		base := clean(p)
		if t == base || t == base+".tmp" || strings.HasPrefix(t, base+".bak") {
			return true
		}
		if current != nil {
			if st, err := os.Stat(p); err == nil && os.SameFile(st, current) {
				return true
			}
		}
	}
	for _, sub := range []string{SnapshotsDir, IPv6RestoreDir, FirewallSnapshotsDir, "logs", filepath.Join("backups", "before-migration")} {
		dir := clean(filepath.Join(s.Dir, sub))
		if strings.HasPrefix(t, dir+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func archivedSectionsOf(p BackupPayload) []string {
	var out []string
	if p.Appearance != nil {
		out = append(out, "appearance")
	}
	if p.ProfilePreferences != nil {
		out = append(out, "profile_preferences")
	}
	if p.Recommendations != nil {
		out = append(out, "recommendations")
	}
	if p.QuickFill != nil {
		out = append(out, "quick_fill")
	}
	if p.SubnetTool != nil {
		out = append(out, "subnet_tool")
	}
	if p.DHCPHistory != nil {
		out = append(out, "dhcp_history")
	}
	if len(p.Environments) > 0 {
		out = append(out, "environments")
	}
	return out
}

// ArchivedSections names the backup sections that import only archives.
func ArchivedSections(p BackupPayload) []string { return archivedSectionsOf(p) }

func validateBackupProfile(p model.Profile) error {
	if err := p.Validate(); err != nil {
		return err
	}
	for i, ip := range p.IPv4 {
		if err := model.ValidateIPv4(ip); err != nil {
			return fmt.Errorf("第 %d 个 IP 地址：%w", i+1, err)
		}
	}
	for i, mask := range p.Masks {
		if err := model.ValidateMask(mask); err != nil {
			return fmt.Errorf("第 %d 个子网掩码：%w", i+1, err)
		}
	}
	if len(p.Masks) > len(p.IPv4) {
		return fmt.Errorf("子网掩码数量 %d 多于 IP 地址数量 %d", len(p.Masks), len(p.IPv4))
	}
	for i, gw := range p.Gateways {
		if err := model.ValidateIPv4(gw.Addr); err != nil {
			return fmt.Errorf("第 %d 个网关：%w", i+1, err)
		}
		if gw.Metric < 0 || gw.Metric > 9999 {
			return fmt.Errorf("第 %d 个网关跃点数应在 0..9999 之间", i+1)
		}
	}
	for i, d := range p.DNS {
		if err := model.ValidateIPv4(d); err != nil {
			return fmt.Errorf("第 %d 个 DNS：%w", i+1, err)
		}
	}
	if p.Usage < 0 {
		return fmt.Errorf("使用次数不能为负数")
	}
	return nil
}

func validateBackupPayload(p *BackupPayload) error {
	if len(p.Profiles) > BackupMaxProfiles {
		return fmt.Errorf("备份方案数量 %d 超过上限 %d", len(p.Profiles), BackupMaxProfiles)
	}
	names := map[string]bool{}
	for i := range p.Profiles {
		profile := &p.Profiles[i].Profile
		profile.Name = strings.TrimSpace(profile.Name)
		key := strings.ToLower(profile.Name)
		if key == "" {
			return fmt.Errorf("备份第 %d 个方案缺少名称", i+1)
		}
		if names[key] {
			return fmt.Errorf("备份包含重名方案：%s", profile.Name)
		}
		names[key] = true
		if err := validateBackupProfile(*profile); err != nil {
			return fmt.Errorf("备份方案「%s」字段无效：%w", profile.Name, err)
		}
	}
	if p.ProfilePreferences != nil {
		if len(p.ProfilePreferences.Profiles) > BackupMaxPrefsItems {
			return fmt.Errorf("备份方案偏好条目超过上限 %d", BackupMaxPrefsItems)
		}
		p.ProfilePreferences.Normalize()
	}
	if p.Recommendations != nil {
		if len(p.Recommendations.Bindings) > BackupMaxPrefsItems || len(p.Recommendations.Ignored) > BackupMaxPrefsItems {
			return fmt.Errorf("备份推荐记录条目超过上限 %d", BackupMaxPrefsItems)
		}
		p.Recommendations.Normalize()
	}
	if p.QuickFill != nil {
		p.QuickFill.Normalize()
	}
	if p.SubnetTool != nil {
		if len(p.SubnetTool.Recent) > SubnetMaxRecent {
			return fmt.Errorf("备份子网记录超过上限 %d", SubnetMaxRecent)
		}
		p.SubnetTool.Normalize()
	}
	if p.DHCPHistory != nil {
		if len(p.DHCPHistory.Entries) > BackupMaxDHCP {
			return fmt.Errorf("备份 DHCP 历史 %d 条超过上限 %d", len(p.DHCPHistory.Entries), BackupMaxDHCP)
		}
		for i, entry := range p.DHCPHistory.Entries {
			if strings.TrimSpace(entry.IP) == "" {
				return fmt.Errorf("备份 DHCP 历史第 %d 条缺少 IP", i+1)
			}
			if err := model.ValidateIPv4(entry.IP); err != nil {
				return fmt.Errorf("备份 DHCP 历史第 %d 条 IP 无效：%w", i+1, err)
			}
			if strings.TrimSpace(entry.Mask) != "" {
				if err := model.ValidateMask(entry.Mask); err != nil {
					return fmt.Errorf("备份 DHCP 历史第 %d 条掩码无效：%w", i+1, err)
				}
			}
			if strings.TrimSpace(entry.Gateway) != "" {
				if err := model.ValidateIPv4(entry.Gateway); err != nil {
					return fmt.Errorf("备份 DHCP 历史第 %d 条网关无效：%w", i+1, err)
				}
			}
			for _, d := range entry.DNS {
				if err := model.ValidateIPv4(d); err != nil {
					return fmt.Errorf("备份 DHCP 历史第 %d 条 DNS 无效：%w", i+1, err)
				}
			}
		}
	}
	if len(p.Environments) > BackupMaxEnvs {
		return fmt.Errorf("备份命名环境数量 %d 超过上限 %d", len(p.Environments), BackupMaxEnvs)
	}
	envIDs := map[string]bool{}
	for i, env := range p.Environments {
		if env == nil {
			return fmt.Errorf("备份第 %d 个命名环境为空", i+1)
		}
		if err := env.Validate(); err != nil {
			return fmt.Errorf("备份命名环境「%s」无效：%w", env.Name, err)
		}
		id := strings.TrimSpace(env.ID)
		if id == "" {
			return fmt.Errorf("备份第 %d 个命名环境缺少标识", i+1)
		}
		if envIDs[id] {
			return fmt.Errorf("备份命名环境标识重复：%s", id)
		}
		envIDs[id] = true
	}
	return nil
}

// ProfileRevision 区分不存在、空文件与任意字节变化，包含注释和原始编码。
type ProfileRevision struct {
	present bool
	hash    [sha256.Size]byte
}

func revisionOf(raw []byte, exists bool) ProfileRevision {
	return ProfileRevision{present: exists, hash: sha256.Sum256(raw)}
}

// ReadImportLibrary 只读预览不走常规加载的损坏备份流程。
func (s *Store) ReadImportLibrary() ([]model.Profile, ProfileRevision, error) {
	raw, err := os.ReadFile(s.profilePath())
	if os.IsNotExist(err) {
		return nil, revisionOf(nil, false), nil
	}
	if err != nil {
		return nil, ProfileRevision{}, err
	}
	list, err := parseINI(netcfg.DecodeText(raw))
	if err != nil {
		return nil, ProfileRevision{}, err
	}
	model.SortProfiles(list)
	return list, revisionOf(raw, true), nil
}

// BackupProfilesBeforeImport makes an independently named, exclusively
// created and read-back-verified copy of the current ip.dat before import
// rewrites it. A missing ip.dat needs no backup and returns "".
func (s *Store) BackupProfilesBeforeImport(now time.Time) (string, error) {
	raw, err := os.ReadFile(s.profilePath())
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	if now.IsZero() {
		now = time.Now()
	}
	path, err := s.freePath("ip.dat.bak-import-%s", "", now)
	if err != nil {
		return "", err
	}
	if err := writeExclusiveVerified(path, raw); err != nil {
		return "", err
	}
	return path, nil
}

// Import actions for each imported profile item.
const (
	ImportActionImport    = "import"
	ImportActionOverwrite = "overwrite"
	ImportActionSkip      = "skip"
	ImportActionRename    = "rename"
)

// ImportItemOption is the per-item decision in the import preview.
type ImportItemOption struct {
	Action  string `json:"action,omitempty"`
	NewName string `json:"new_name,omitempty"`
}

// ImportOptions carries import choices: identity default off, GUID mapping
// from source adapter GUID to local adapter GUID, local adapter names, and
// per-item actions. GUID keys are compared normalized.
type ImportOptions struct {
	IncludeIdentity bool                     `json:"include_identity,omitempty"`
	GUIDMapping     map[string]string        `json:"guid_mapping,omitempty"`
	LocalAdapters   map[string]string        `json:"local_adapters,omitempty"`
	Items           map[int]ImportItemOption `json:"items,omitempty"`
}

// ImportItem is one profile row of the import preview.
type ImportItem struct {
	Index             int      `json:"index"`
	SourceName        string   `json:"source_name"`
	SourceAdapter     string   `json:"source_adapter,omitempty"`
	SourceAdapterGUID string   `json:"source_adapter_guid,omitempty"`
	Conflict          bool     `json:"conflict"`
	ExistingName      string   `json:"existing_name,omitempty"`
	Action            string   `json:"action"`
	EffectiveName     string   `json:"effective_name,omitempty"`
	RenameTo          string   `json:"rename_to,omitempty"`
	ReboundGUID       string   `json:"rebound_guid,omitempty"`
	CrossMachine      bool     `json:"cross_machine,omitempty"`
	Warnings          []string `json:"warnings,omitempty"`
}

// ImportPreview is the complete conflict/field/GUID preview. Imported and
// overwritten/renamed result profiles are only written after confirmation,
// and only through the app's commitProfiles path (ip.dat + tray refresh).
type ImportPreview struct {
	SourceChecksum     string          `json:"source_checksum"`
	LibraryFingerprint string          `json:"library_fingerprint"`
	OptionsFingerprint string          `json:"options_fingerprint"`
	Fingerprint        string          `json:"fingerprint"`
	Items              []ImportItem    `json:"items"`
	ResultProfiles     []model.Profile `json:"-"`
	Changed            bool            `json:"changed,omitempty"`
	ArchivedSections   []string        `json:"archived_sections,omitempty"`
	Warnings           []string        `json:"warnings,omitempty"`
	Imported           int             `json:"imported"`
	Overwritten        int             `json:"overwritten"`
	Renamed            int             `json:"renamed"`
	Skipped            int             `json:"skipped"`
}

func profileLibraryFingerprint(profiles []model.Profile) string {
	raw, _ := json.Marshal(profiles)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func normalizeGUIDMap(in map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		nk := model.NormalizeGUID(k)
		nv := model.NormalizeGUID(v)
		if nk == "" || nv == "" {
			continue
		}
		out[nk] = nv
	}
	return out
}

func normalizeImportOptions(opts ImportOptions) ImportOptions {
	out := ImportOptions{
		IncludeIdentity: opts.IncludeIdentity,
		GUIDMapping:     normalizeGUIDMap(opts.GUIDMapping),
		LocalAdapters:   map[string]string{},
		Items:           map[int]ImportItemOption{},
	}
	for k, v := range opts.LocalAdapters {
		nk := model.NormalizeGUID(k)
		if nk == "" {
			continue
		}
		out.LocalAdapters[nk] = strings.TrimSpace(v)
	}
	for idx, item := range opts.Items {
		out.Items[idx] = ImportItemOption{
			Action:  strings.ToLower(strings.TrimSpace(item.Action)),
			NewName: strings.TrimSpace(item.NewName),
		}
	}
	return out
}

func optionsFingerprint(opts ImportOptions) string {
	raw, _ := json.Marshal(opts)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func uniqueImportName(base string, used map[string]bool) string {
	candidate := base + " (导入)"
	for n := 2; used[strings.ToLower(candidate)]; n++ {
		candidate = fmt.Sprintf("%s (导入 %d)", base, n)
	}
	return candidate
}

func findProfileIndex(list []model.Profile, name string) int {
	key := strings.ToLower(strings.TrimSpace(name))
	for i := range list {
		if strings.ToLower(strings.TrimSpace(list[i].Name)) == key {
			return i
		}
	}
	return -1
}

// BuildImportPreview validates the payload and builds the per-item preview
// and resulting profile library. Existing profiles, options and mapping are
// fingerprinted so confirmation can detect any change since the preview.
func BuildImportPreview(existing []model.Profile, payload BackupPayload, sourceChecksum string, rawOpts ImportOptions) (ImportPreview, error) {
	payloadCopy := payload
	// Deep-copy payload enough for validation mutations.
	rawPayload, err := json.Marshal(payloadCopy)
	if err != nil {
		return ImportPreview{}, err
	}
	if err := json.Unmarshal(rawPayload, &payloadCopy); err != nil {
		return ImportPreview{}, err
	}
	if err := validateBackupPayload(&payloadCopy); err != nil {
		return ImportPreview{}, err
	}
	opts := normalizeImportOptions(rawOpts)
	existingCopy := make([]model.Profile, len(existing))
	for i := range existing {
		existingCopy[i] = existing[i].Clone()
	}
	model.SortProfiles(existingCopy)
	libraryFP := profileLibraryFingerprint(existingCopy)
	optionsFP := optionsFingerprint(opts)

	local := opts.LocalAdapters
	result := make([]model.Profile, len(existingCopy))
	copy(result, existingCopy)
	usedNames := map[string]bool{}
	for _, p := range existingCopy {
		usedNames[strings.ToLower(strings.TrimSpace(p.Name))] = true
	}
	preview := ImportPreview{
		SourceChecksum:     strings.TrimSpace(sourceChecksum),
		LibraryFingerprint: libraryFP,
		OptionsFingerprint: optionsFP,
		ArchivedSections:   archivedSectionsOf(payloadCopy),
	}
	var globalWarnings []string
	if len(payloadCopy.Profiles) == 0 {
		globalWarnings = append(globalWarnings, "备份不包含可导入的方案；其他分区仅归档，不会写入当前应用。")
	}
	if len(preview.ArchivedSections) > 0 {
		globalWarnings = append(globalWarnings, "其他备份分区仅归档，不导入：不改动当前设置/偏好/环境/DHCP 历史/子网记录。")
	}
	if !opts.IncludeIdentity {
		globalWarnings = append(globalWarnings, "已按默认排除导入主机名、工作组和 MAC；如需保留请显式勾选。")
	}
	for i, bp := range payloadCopy.Profiles {
		p := bp.Profile.Clone()
		p.Name = strings.TrimSpace(p.Name)
		sourceAdapter := strings.TrimSpace(p.Adapter)
		item := ImportItem{
			Index:             i,
			SourceName:        p.Name,
			SourceAdapter:     sourceAdapter,
			SourceAdapterGUID: strings.TrimSpace(bp.SourceAdapterGUID),
		}
		if !opts.IncludeIdentity {
			if p.Computer != "" || p.Workgroup != "" || p.MAC != "" {
				item.Warnings = append(item.Warnings, "已排除计算机名/工作组/MAC")
			}
			p.Computer, p.Workgroup, p.MAC = "", "", ""
		}
		sourceGUID := model.NormalizeGUID(bp.SourceAdapterGUID)
		if sourceGUID != "" {
			targetGUID := ""
			if mapped, ok := opts.GUIDMapping[sourceGUID]; ok && mapped != "" {
				if localName, exists := local[mapped]; exists && localName != "" {
					targetGUID = mapped
				} else {
					return ImportPreview{}, fmt.Errorf("方案「%s」的网卡 GUID 映射指向本机不存在的网卡 %s", p.Name, mapped)
				}
			} else if localName, exists := local[sourceGUID]; exists && localName != "" {
				targetGUID = sourceGUID
			}
			if targetGUID != "" {
				p.Adapter = local[targetGUID]
				item.ReboundGUID = targetGUID
				item.CrossMachine = targetGUID != sourceGUID
				if item.CrossMachine {
					item.Warnings = append(item.Warnings, "已按所选映射重绑定到本机网卡 "+p.Adapter)
				}
			} else {
				item.Warnings = append(item.Warnings, "源网卡 GUID 未在本机网卡中找到；可保持原适配器名称或在映射中选择本地网卡")
			}
		}
		if err := validateBackupProfile(p); err != nil {
			return ImportPreview{}, fmt.Errorf("第 %d 个导入方案「%s」无效：%w", i+1, p.Name, err)
		}
		conflictIdx := findProfileIndex(existingCopy, p.Name)
		if conflictIdx >= 0 {
			item.Conflict = true
			item.ExistingName = existingCopy[conflictIdx].Name
		}
		opt := opts.Items[i]
		action := strings.ToLower(strings.TrimSpace(opt.Action))
		if action == "" {
			if item.Conflict {
				action = ImportActionSkip
			} else {
				action = ImportActionImport
			}
		}
		switch action {
		case ImportActionImport, ImportActionOverwrite, ImportActionSkip, ImportActionRename:
		default:
			return ImportPreview{}, fmt.Errorf("方案「%s」的导入动作无效：%q", p.Name, action)
		}
		item.Action = action
		switch action {
		case ImportActionSkip:
			item.EffectiveName = item.ExistingName
			if item.EffectiveName == "" {
				item.EffectiveName = p.Name
			}
			preview.Skipped++
		case ImportActionOverwrite:
			if item.Conflict {
				p.Name = item.ExistingName
			} else {
				key := strings.ToLower(p.Name)
				if usedNames[key] {
					return ImportPreview{}, fmt.Errorf("方案「%s」与现有方案重名，无法覆盖", p.Name)
				}
			}
			key := strings.ToLower(p.Name)
			item.EffectiveName = p.Name
			if conflictIdx >= 0 {
				for ri := range result {
					if strings.EqualFold(result[ri].Name, item.ExistingName) {
						result[ri] = p.Clone()
						break
					}
				}
				preview.Overwritten++
			} else {
				result = append(result, p.Clone())
				usedNames[key] = true
				preview.Imported++
			}
		case ImportActionRename:
			newName := opt.NewName
			if newName == "" {
				newName = uniqueImportName(p.Name, usedNames)
				item.RenameTo = newName
			} else {
				if newName == p.Name && item.Conflict {
					return ImportPreview{}, fmt.Errorf("方案「%s」改名后仍与现有方案重名", p.Name)
				}
				if usedNames[strings.ToLower(newName)] {
					return ImportPreview{}, fmt.Errorf("方案「%s」改名目标「%s」已存在", p.Name, newName)
				}
				item.RenameTo = newName
			}
			p.Name = newName
			if err := validateBackupProfile(p); err != nil {
				return ImportPreview{}, fmt.Errorf("改名后的方案「%s」无效：%w", p.Name, err)
			}
			usedNames[strings.ToLower(newName)] = true
			item.EffectiveName = newName
			result = append(result, p.Clone())
			preview.Renamed++
		case ImportActionImport:
			if item.Conflict {
				return ImportPreview{}, fmt.Errorf("方案「%s」与现有方案重名，请选择覆盖、跳过或改名", p.Name)
			}
			key := strings.ToLower(p.Name)
			if usedNames[key] {
				return ImportPreview{}, fmt.Errorf("方案「%s」与已有导入结果重名", p.Name)
			}
			usedNames[key] = true
			item.EffectiveName = p.Name
			result = append(result, p.Clone())
			preview.Imported++
		}
		preview.Items = append(preview.Items, item)
	}
	if len(result) > BackupMaxProfiles {
		return ImportPreview{}, fmt.Errorf("导入后方案数量 %d 超过上限 %d", len(result), BackupMaxProfiles)
	}
	finalNames := map[string]bool{}
	for _, p := range result {
		key := strings.ToLower(strings.TrimSpace(p.Name))
		if finalNames[key] {
			return ImportPreview{}, fmt.Errorf("导入结果存在重名方案：%s", p.Name)
		}
		finalNames[key] = true
	}
	model.SortProfiles(result)
	preview.ResultProfiles = result
	preview.Changed = profileLibraryFingerprint(result) != libraryFP
	preview.Warnings = globalWarnings
	rawFP, _ := json.Marshal(struct {
		SourceChecksum string
		Library        string
		Options        string
		Result         string
	}{
		SourceChecksum: preview.SourceChecksum,
		Library:        libraryFP,
		Options:        optionsFP,
		Result:         profileLibraryFingerprint(result),
	})
	sum := sha256.Sum256(rawFP)
	preview.Fingerprint = hex.EncodeToString(sum[:])
	return preview, nil
}

// BackupSummarize returns counts and archived section names for a decoded
// payload, for the UI preview without importing anything.
func BackupSummarize(payload BackupPayload) BackupSummary {
	var s BackupSummary
	s.Profiles = len(payload.Profiles)
	if payload.DHCPHistory != nil {
		s.DHCPEntries = len(payload.DHCPHistory.Entries)
	}
	s.Environments = len(payload.Environments)
	s.IncludesIdentity = payload.IncludesIdentity
	s.ArchivedSections = archivedSectionsOf(payload)
	return s
}

// SortedLocalAdapters returns a stable copy of the local GUID->name map.
func SortedLocalAdapters(in map[string]string) map[string]string {
	out := map[string]string{}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		nk := model.NormalizeGUID(k)
		if nk != "" {
			out[nk] = strings.TrimSpace(in[k])
		}
	}
	return out
}
