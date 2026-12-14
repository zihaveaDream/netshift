package sysnet

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ProxyScope names which Windows proxy store an operation targets: the
// current user's WinINet settings, the machine-wide WinHTTP default proxy,
// or both.
type ProxyScope string

const (
	ProxyScopeUser    ProxyScope = "user"    // per-user WinINet (HKCU Internet Settings)
	ProxyScopeWinHTTP ProxyScope = "winhttp" // machine-wide WinHTTP default proxy
	ProxyScopeBoth    ProxyScope = "both"    // both stores
)

// NormalizeProxyScope maps the legacy empty scope and aliases to a known
// scope. Unknown values are returned unchanged so validation can reject them.
func NormalizeProxyScope(s ProxyScope) ProxyScope {
	switch strings.ToLower(strings.TrimSpace(string(s))) {
	case "", "wininet", "user", "current_user":
		return ProxyScopeUser
	case "winhttp", "machine":
		return ProxyScopeWinHTTP
	case "both", "all":
		return ProxyScopeBoth
	default:
		return ProxyScope(strings.ToLower(strings.TrimSpace(string(s))))
	}
}

// Valid reports whether the scope is one of the supported values.
func (s ProxyScope) Valid() bool {
	switch NormalizeProxyScope(s) {
	case ProxyScopeUser, ProxyScopeWinHTTP, ProxyScopeBoth:
		return true
	}
	return false
}

// IncludesUser reports whether the scope touches user WinINet settings.
func (s ProxyScope) IncludesUser() bool {
	n := NormalizeProxyScope(s)
	return n == ProxyScopeUser || n == ProxyScopeBoth
}

// IncludesWinHTTP reports whether the scope touches machine WinHTTP settings.
func (s ProxyScope) IncludesWinHTTP() bool {
	n := NormalizeProxyScope(s)
	return n == ProxyScopeWinHTTP || n == ProxyScopeBoth
}

// Label is the human-readable scope name used in the UI and reports.
func (s ProxyScope) Label() string {
	switch NormalizeProxyScope(s) {
	case ProxyScopeWinHTTP:
		return "本机 WinHTTP"
	case ProxyScopeBoth:
		return "WinINet + WinHTTP"
	default:
		return "当前用户 WinINet"
	}
}

// ProxyEndpoint is the complete state of one proxy store.
type ProxyEndpoint struct {
	Enabled  bool   `json:"enabled,omitempty"`
	Server   string `json:"server,omitempty"`   // host:port or http=host:port;https=host:port; never credentials
	Override string `json:"override,omitempty"` // normalized semicolon-separated exception list
	PAC      string `json:"pac,omitempty"`      // configuration text only (WinINet AutoConfigURL); never downloaded or executed
}

// NormalizeEndpoint trims and canonicalises one endpoint. A proxy server
// containing credentials is NOT silently cleaned: validation rejects it.
func NormalizeEndpoint(ep ProxyEndpoint) ProxyEndpoint {
	ep.Server = strings.TrimSpace(ep.Server)
	ep.Override = NormalizeOverride(ep.Override)
	ep.PAC = strings.TrimSpace(ep.PAC)
	return ep
}

// normalizeWinHTTPEndpoint canonicalises a WinHTTP endpoint. When WinHTTP is
// disabled it has no last-server value to keep, so server/override/PAC are
// cleared; this keeps write and read-back equal.
func normalizeWinHTTPEndpoint(ep ProxyEndpoint) ProxyEndpoint {
	ep = NormalizeEndpoint(ep)
	if !ep.Enabled {
		ep.Server, ep.Override, ep.PAC = "", "", ""
	}
	return ep
}

// EndpointSame compares two endpoints after normalization.
func EndpointSame(a, b ProxyEndpoint) bool {
	a, b = NormalizeEndpoint(a), NormalizeEndpoint(b)
	return a.Enabled == b.Enabled && a.Server == b.Server && a.Override == b.Override && a.PAC == b.PAC
}

// ProxyConfig is the proxy state shared by the settings page and the
// environment manager. The flat fields are the user WinINet endpoint (the
// historical format, so old saved environments still read); WinHTTP is the
// machine-wide endpoint in a full snapshot or when Scope targets it; Scope
// says which store(s) an apply/restore touches.
type ProxyConfig struct {
	Enabled  bool       `json:"enabled,omitempty"`
	Server   string     `json:"server,omitempty"`
	Override string     `json:"override,omitempty"`
	PAC      string     `json:"pac,omitempty"`
	Scope    ProxyScope `json:"scope,omitempty"`
	// WinHTTP is the machine-wide WinHTTP endpoint in a full state/snapshot.
	// nil means the zero (disabled) endpoint for legacy WinINet-only data.
	WinHTTP *ProxyEndpoint `json:"winhttp,omitempty"`
	// Account records the operation account for reads/snapshots; nil for a
	// target draft. Restores refuse a different account.
	Account *ProxyAccount `json:"account,omitempty"`
	// Per-scope read errors from a boundary snapshot, not persisted.
	WinINetReadErr string `json:"-"`
	WinHTTPReadErr string `json:"-"`
}

// Endpoint returns the flat (user WinINet / target) endpoint.
func (p ProxyConfig) Endpoint() ProxyEndpoint {
	return NormalizeEndpoint(ProxyEndpoint{Enabled: p.Enabled, Server: p.Server, Override: p.Override, PAC: p.PAC})
}

// WinHTTPEndpoint returns the machine WinHTTP endpoint; nil is the zero one.
func (p ProxyConfig) WinHTTPEndpoint() ProxyEndpoint {
	if p.WinHTTP == nil {
		return ProxyEndpoint{}
	}
	return normalizeWinHTTPEndpoint(*p.WinHTTP)
}

// NormalizeConfig trims fields, canonicalises the scope and exception list
// and normalises the WinHTTP endpoint when present.
func NormalizeConfig(p ProxyConfig) ProxyConfig {
	ep := p.Endpoint()
	p.Enabled, p.Server, p.Override, p.PAC = ep.Enabled, ep.Server, ep.Override, ep.PAC
	p.Scope = NormalizeProxyScope(p.Scope)
	if p.WinHTTP != nil {
		w := normalizeWinHTTPEndpoint(*p.WinHTTP)
		p.WinHTTP = &w
	}
	if p.Account != nil {
		a := *p.Account
		p.Account = &a
	}
	return p
}

// Same reports whether two configs hold the same WinINet and WinHTTP state.
// Scope, Account and read errors are not state and are ignored.
func (p ProxyConfig) Same(o ProxyConfig) bool {
	return EndpointSame(p.Endpoint(), o.Endpoint()) && EndpointSame(p.WinHTTPEndpoint(), o.WinHTTPEndpoint())
}

// MatchesTarget reports whether current satisfies target for every scope
// target applies. It is the shared preview/readback comparison.
func MatchesTarget(current, target ProxyConfig) bool {
	scope := NormalizeProxyScope(target.Scope)
	if scope.IncludesUser() && !EndpointSame(current.Endpoint(), target.Endpoint()) {
		return false
	}
	if scope.IncludesWinHTTP() && !EndpointSame(current.WinHTTPEndpoint(), target.WinHTTPEndpoint()) {
		return false
	}
	return true
}

// BuildTarget combines a base state with a target endpoint for scope: the
// scopes not in scope keep their base value, the targeted scopes get ep.
func BuildTarget(base ProxyConfig, scope ProxyScope, ep ProxyEndpoint) ProxyConfig {
	n := NormalizeProxyScope(scope)
	ep = NormalizeEndpoint(ep)
	out := NormalizeConfig(base)
	out.Scope = n
	out.Account = nil
	out.WinINetReadErr, out.WinHTTPReadErr = "", ""
	switch n {
	case ProxyScopeUser:
		out.Enabled, out.Server, out.Override, out.PAC = ep.Enabled, ep.Server, ep.Override, ep.PAC
	case ProxyScopeWinHTTP:
		m := normalizeWinHTTPEndpoint(ep)
		out.WinHTTP = &m
	case ProxyScopeBoth:
		out.Enabled, out.Server, out.Override, out.PAC = ep.Enabled, ep.Server, ep.Override, ep.PAC
		m := normalizeWinHTTPEndpoint(ep)
		out.WinHTTP = &m
	}
	return out
}

func endpointText(ep ProxyEndpoint) string {
	ep = NormalizeEndpoint(ep)
	if ContainsProxyCredentials(ep.Server) || ContainsProxyCredentials(ep.PAC) {
		return "无效（含凭据，已拒绝显示）"
	}
	if !ep.Enabled {
		if ep.Server != "" {
			s := "关闭（上次服务器 " + ep.Server + "）"
			if ep.PAC != "" {
				s += "，PAC " + ep.PAC
			}
			return s
		}
		if ep.PAC != "" {
			return "PAC " + ep.PAC
		}
		return "关闭"
	}
	s := "启用 " + ep.Server
	if ep.Override != "" {
		s += "，例外 " + ep.Override
	}
	if ep.PAC != "" {
		s += "，PAC " + ep.PAC
	}
	return s
}

// Text is the one-line rendering the preview, report and UI use.
func (p ProxyConfig) Text() string {
	scope := NormalizeProxyScope(p.Scope)
	switch scope {
	case ProxyScopeWinHTTP:
		if p.WinHTTP != nil {
			return "WinHTTP：" + endpointText(p.WinHTTPEndpoint())
		}
		return "WinHTTP：" + endpointText(p.Endpoint())
	case ProxyScopeBoth:
		return "WinINet：" + endpointText(p.Endpoint()) + "；WinHTTP：" + endpointText(p.WinHTTPEndpoint())
	}
	s := endpointText(p.Endpoint())
	if p.WinHTTP != nil && !EndpointSame(p.WinHTTPEndpoint(), ProxyEndpoint{}) {
		s += "；WinHTTP：" + endpointText(p.WinHTTPEndpoint())
	}
	return s
}

// ParseOverrideList splits an exception text on semicolons (ASCII or
// Chinese) and newlines, trims entries, drops blanks/duplicates and control
// characters.
func ParseOverrideList(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return r == ';' || r == '；' || r == '\r' || r == '\n'
	})
	seen := map[string]bool{}
	var out []string
	for _, f := range fields {
		f = cleanOneLine(f)
		if f == "" || hasControl(f) {
			continue
		}
		key := strings.ToLower(f)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	return out
}

// FormatOverrideList joins entries into the canonical semicolon list.
func FormatOverrideList(items []string) string {
	return strings.Join(ParseOverrideList(strings.Join(items, ";")), ";")
}

// NormalizeOverride canonicalises one exception-list text.
func NormalizeOverride(text string) string {
	return FormatOverrideList(ParseOverrideList(text))
}

// SplitOverrideList returns the entries of the canonical exception list.
func SplitOverrideList(text string) []string { return ParseOverrideList(text) }

// ContainsProxyCredentials reports whether text looks like it carries
// userinfo credentials (user:pass@host or a URL with an @ authority). The
// caller never includes the offending text in an error message.
func ContainsProxyCredentials(text string) bool {
	s := strings.TrimSpace(text)
	if s == "" {
		return false
	}
	if strings.Contains(s, "@") {
		return true
	}
	lower := strings.ToLower(s)
	if strings.Contains(lower, "password=") || strings.Contains(lower, "passwd=") ||
		strings.Contains(lower, "pwd=") || strings.Contains(lower, "authorization:") {
		return true
	}
	return false
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func cleanOneLine(s string) string {
	s = strings.TrimSpace(s)
	return strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' || r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

// ValidateProxyEndpoint validates one target endpoint for the given scope.
// Errors never echo a credential-bearing value.
func ValidateProxyEndpoint(ep ProxyEndpoint, scope ProxyScope) error {
	n := NormalizeProxyScope(scope)
	if !n.Valid() {
		return fmt.Errorf("代理作用范围无效：%q", string(scope))
	}
	if hasControl(ep.Server) || strings.ContainsAny(ep.Server, " \t\r\n") {
		return fmt.Errorf("代理服务器地址不能包含空白或控制字符")
	}
	if ContainsProxyCredentials(ep.Server) {
		return fmt.Errorf("代理服务器地址不能包含用户名口令或带凭据 URL")
	}
	if ep.Server != "" && strings.Contains(ep.Server, "://") {
		return fmt.Errorf("代理服务器地址应填写 host:port 或 http=host:port;https=host:port，不要填写带协议的 URL")
	}
	if hasControl(ep.Override) {
		return fmt.Errorf("例外列表不能包含控制字符")
	}
	if strings.TrimSpace(ep.PAC) != "" {
		if hasControl(ep.PAC) {
			return fmt.Errorf("PAC 配置文本不能包含换行或控制字符")
		}
		if ContainsProxyCredentials(ep.PAC) {
			return fmt.Errorf("PAC 配置文本不能包含用户名口令或带凭据 URL")
		}
		if n.IncludesWinHTTP() {
			return fmt.Errorf("WinHTTP 不支持 PAC 配置；请将作用范围设为仅当前用户 WinINet 或清空 PAC")
		}
	}
	if ep.Enabled && strings.TrimSpace(ep.Server) == "" && strings.TrimSpace(ep.PAC) == "" {
		return fmt.Errorf("启用代理时必须填写代理服务器地址（或仅用 PAC 配置）")
	}
	if ep.Enabled && strings.TrimSpace(ep.Server) == "" && strings.TrimSpace(ep.PAC) != "" && n.IncludesWinHTTP() {
		return fmt.Errorf("WinHTTP 启用代理时需要代理服务器地址")
	}
	return nil
}

// ValidateProxyConfig validates a target config for its scope and (when
// present) its WinHTTP endpoint. It is the shared validation used by the
// proxy page and the environment manager.
func ValidateProxyConfig(cfg ProxyConfig) error {
	n := NormalizeProxyScope(cfg.Scope)
	if !n.Valid() {
		return fmt.Errorf("代理作用范围无效：%q", string(cfg.Scope))
	}
	if err := ValidateProxyEndpoint(cfg.Endpoint(), n); err != nil {
		return err
	}
	if cfg.WinHTTP != nil && n.IncludesWinHTTP() {
		if err := ValidateProxyEndpoint(*cfg.WinHTTP, ProxyScopeWinHTTP); err != nil {
			return err
		}
	}
	return nil
}

// ProxyAccount is the operation account context: the process token user and
// the interactive logon session that owns the desktop. WinINet is per-user,
// so an elevated process running as a different account must not write the
// wrong hive or restore another account's snapshot.
type ProxyAccount struct {
	User             string `json:"user,omitempty"`
	SID              string `json:"sid,omitempty"`
	Elevated         bool   `json:"elevated,omitempty"`
	InteractiveUser  string `json:"interactive_user,omitempty"`
	InteractiveSID   string `json:"interactive_sid,omitempty"`
	InteractiveKnown bool   `json:"interactive_known,omitempty"`
	Known            bool   `json:"known,omitempty"`
}

// SameAccount reports whether two accounts identify the same user.
func (a ProxyAccount) SameAccount(o ProxyAccount) bool {
	if !a.Known || !o.Known {
		return false
	}
	if a.SID != "" && o.SID != "" {
		return strings.EqualFold(a.SID, o.SID)
	}
	return a.User != "" && strings.EqualFold(a.User, o.User)
}

// SameInteractive reports whether the process token user matches the
// interactive logon session user.
func (a ProxyAccount) SameInteractive() bool {
	if !a.Known || !a.InteractiveKnown {
		return false
	}
	if a.SID != "" && a.InteractiveSID != "" {
		return strings.EqualFold(a.SID, a.InteractiveSID)
	}
	return a.User != "" && strings.EqualFold(a.User, a.InteractiveUser)
}

// Display names the operation account and session for the UI.
func (a ProxyAccount) Display() string {
	if !a.Known {
		if strings.TrimSpace(a.User) != "" {
			return a.User + "（账户信息不完整）"
		}
		return "未知账户"
	}
	user := a.User
	if user == "" {
		user = a.SID
	}
	s := user
	if a.Elevated {
		s += "（管理员权限）"
	} else {
		s += "（标准权限）"
	}
	if a.InteractiveKnown {
		s += "；登录会话 " + a.InteractiveUser
		if !a.SameInteractive() {
			s += "（与操作账户不一致）"
		}
	} else {
		s += "；登录会话账户未知"
	}
	return s
}

// CheckWrite reports whether this account may write the given scopes.
func (a ProxyAccount) CheckWrite(scope ProxyScope) error {
	n := NormalizeProxyScope(scope)
	if !n.Valid() {
		return fmt.Errorf("代理作用范围无效：%q", string(scope))
	}
	if !a.Known || (strings.TrimSpace(a.SID) == "" && strings.TrimSpace(a.User) == "") {
		return fmt.Errorf("无法确认当前操作账户，已拒绝写入代理设置")
	}
	if a.InteractiveKnown && !a.SameInteractive() {
		return fmt.Errorf("当前操作账户（%s）与登录会话账户（%s）不一致，已拒绝写入代理设置，避免多账户提权时写错账户", a.User, a.InteractiveUser)
	}
	if n.IncludesUser() && !a.InteractiveKnown {
		return fmt.Errorf("无法确认当前登录会话账户，已拒绝写入用户 WinINet 代理设置")
	}
	if n.IncludesWinHTTP() && !a.Elevated {
		return fmt.Errorf("WinHTTP 为系统级代理作用范围，需要管理员权限")
	}
	return nil
}

// ProxyScopeStatus is one store's read outcome.
type ProxyScopeStatus struct {
	Scope  ProxyScope  `json:"scope"`
	Config ProxyConfig `json:"config"`
	OK     bool        `json:"ok"`
	Err    string      `json:"err,omitempty"`
	At     time.Time   `json:"at,omitempty"`
}

// SummaryText is the one-line state (or read error) of this store, without
// repeating the store name as a prefix.
func (s ProxyScopeStatus) SummaryText() string {
	if !s.OK {
		return "读取失败：" + s.Err
	}
	return endpointText(s.Config.Endpoint())
}

// ProxySnapshot is one read of both stores and the operation account.
type ProxySnapshot struct {
	Account ProxyAccount     `json:"account"`
	WinINet ProxyScopeStatus `json:"wininet"`
	WinHTTP ProxyScopeStatus `json:"winhttp"`
	At      time.Time        `json:"at,omitempty"`
}

// StateConfig converts a snapshot into a full ProxyConfig: flat fields are
// WinINet, WinHTTP is the machine endpoint, Account is the operation account
// and read errors are carried in the non-persisted fields.
func (s ProxySnapshot) StateConfig() ProxyConfig {
	cfg := ProxyConfig{Scope: ProxyScopeUser}
	a := s.Account
	cfg.Account = &a
	if s.WinINet.OK {
		ep := s.WinINet.Config.Endpoint()
		cfg.Enabled, cfg.Server, cfg.Override, cfg.PAC = ep.Enabled, ep.Server, ep.Override, ep.PAC
	} else {
		cfg.WinINetReadErr = s.WinINet.Err
	}
	if s.WinHTTP.OK {
		ep := s.WinHTTP.Config.Endpoint()
		cfg.WinHTTP = &ep
	} else {
		cfg.WinHTTPReadErr = s.WinHTTP.Err
	}
	return cfg
}

// SavedOriginal is a persisted original-value snapshot tied to the account
// and scope it was captured for.
type SavedOriginal struct {
	Account ProxyAccount  `json:"account"`
	Scope   ProxyScope    `json:"scope,omitempty"`
	WinINet ProxyEndpoint `json:"wininet,omitempty"`
	WinHTTP ProxyEndpoint `json:"winhttp,omitempty"`
	At      time.Time     `json:"at,omitempty"`
}

// SaveOriginal captures the current snapshot for the given scope.
func SaveOriginal(snap ProxySnapshot, scope ProxyScope) SavedOriginal {
	return SavedOriginal{
		Account: snap.Account,
		Scope:   NormalizeProxyScope(scope),
		WinINet: snap.WinINet.Config.Endpoint(),
		WinHTTP: snap.WinHTTP.Config.Endpoint(),
		At:      snap.At,
	}
}

// MergeOriginalBeforeWrite updates a saved original snapshot before a write
// for the given account and scope. Already-covered scopes keep their first
// recorded values (never overwritten); an uncovered scope records its
// current pre-write value. A snapshot belonging to another account is not
// replaced and yields an error so the caller refuses to write.
func MergeOriginalBeforeWrite(existing *SavedOriginal, snap ProxySnapshot, scope ProxyScope) (*SavedOriginal, bool, error) {
	n := NormalizeProxyScope(scope)
	if !n.Valid() {
		return existing, false, fmt.Errorf("代理作用范围无效：%q", string(scope))
	}
	if !snap.Account.Known {
		return existing, false, fmt.Errorf("无法确认当前操作账户，未记录原值快照")
	}
	if n.IncludesUser() && !snap.WinINet.OK {
		return existing, false, fmt.Errorf("读取用户 WinINet 原值失败：%s", snap.WinINet.Err)
	}
	if n.IncludesWinHTTP() && !snap.WinHTTP.OK {
		return existing, false, fmt.Errorf("读取 WinHTTP 原值失败：%s", snap.WinHTTP.Err)
	}
	if existing == nil {
		o := SaveOriginal(snap, n)
		if ContainsProxyCredentials(o.WinINet.Server) || ContainsProxyCredentials(o.WinINet.PAC) ||
			ContainsProxyCredentials(o.WinHTTP.Server) || ContainsProxyCredentials(o.WinHTTP.PAC) {
			return existing, false, fmt.Errorf("代理原值包含用户名口令或带凭据 URL，拒绝保存")
		}
		return &o, true, nil
	}
	o := *existing
	o.Scope = NormalizeProxyScope(o.Scope)
	if !o.Scope.Valid() {
		o.Scope = ProxyScopeUser
	}
	if !o.Account.SameAccount(snap.Account) {
		return existing, false, fmt.Errorf("已存在账户「%s」的原值快照，不覆盖且当前操作账户「%s」不一致", o.Account.Display(), snap.Account.Display())
	}
	changed := false
	if n.IncludesUser() && !o.Scope.IncludesUser() {
		ep := snap.WinINet.Config.Endpoint()
		if ContainsProxyCredentials(ep.Server) || ContainsProxyCredentials(ep.PAC) {
			return existing, false, fmt.Errorf("代理原值包含用户名口令或带凭据 URL，拒绝保存")
		}
		o.WinINet = ep
		changed = true
	}
	if n.IncludesWinHTTP() && !o.Scope.IncludesWinHTTP() {
		ep := snap.WinHTTP.Config.Endpoint()
		if ContainsProxyCredentials(ep.Server) || ContainsProxyCredentials(ep.PAC) {
			return existing, false, fmt.Errorf("代理原值包含用户名口令或带凭据 URL，拒绝保存")
		}
		o.WinHTTP = ep
		changed = true
	}
	if !changed {
		return existing, false, nil
	}
	o.Scope = addProxyScope(o.Scope, n)
	return &o, true, nil
}

func addProxyScope(a, b ProxyScope) ProxyScope {
	au, am := NormalizeProxyScope(a).IncludesUser(), NormalizeProxyScope(a).IncludesWinHTTP()
	bu, bm := NormalizeProxyScope(b).IncludesUser(), NormalizeProxyScope(b).IncludesWinHTTP()
	switch {
	case (au || bu) && (am || bm):
		return ProxyScopeBoth
	case am || bm:
		return ProxyScopeWinHTTP
	default:
		return ProxyScopeUser
	}
}

// TargetForRestore builds a full target config that restores the saved
// endpoints for saved.Scope from the current state.
func (o SavedOriginal) TargetForRestore(current ProxyConfig) ProxyConfig {
	t := NormalizeConfig(current)
	t.Scope = NormalizeProxyScope(o.Scope)
	t.Account = nil
	t.WinINetReadErr, t.WinHTTPReadErr = "", ""
	if t.Scope.IncludesUser() {
		ep := NormalizeEndpoint(o.WinINet)
		t.Enabled, t.Server, t.Override, t.PAC = ep.Enabled, ep.Server, ep.Override, ep.PAC
	}
	if t.Scope.IncludesWinHTTP() {
		w := normalizeWinHTTPEndpoint(o.WinHTTP)
		t.WinHTTP = &w
	}
	return t
}

// ProxyChange is one store's difference between current and target.
type ProxyChange struct {
	Scope   ProxyScope
	Label   string
	Before  ProxyEndpoint
	After   ProxyEndpoint
	Changed bool
	Detail  string
}

// ProxyPreview is the read-only preview of applying a target config.
type ProxyPreview struct {
	Target   ProxyConfig
	Account  ProxyAccount
	Changes  []ProxyChange
	Blockers []string
	At       time.Time
}

// HasChanges reports whether any targeted store differs from the target.
func (p ProxyPreview) HasChanges() bool {
	for _, c := range p.Changes {
		if c.Changed {
			return true
		}
	}
	return false
}

// ProxyScopeReport is one store's write and read-back outcome.
const (
	ProxyWriteErrUnchanged = "unchanged" // write failed, read-back confirms no change
	ProxyWriteErrSafeMix   = "safe_mix"  // partial/mixed before/target values, safe to compensate
	ProxyWriteErrExternal  = "external"  // third-party values detected, must not overwrite
	ProxyWriteErrUnknown   = "unknown"   // read-back failed, state unknown
)

type ProxyScopeReport struct {
	Scope           ProxyScope
	Label           string
	Before          ProxyEndpoint
	Target          ProxyEndpoint
	NoChange        bool
	WriteAttempted  bool
	Written         bool
	WriteErr        string
	WriteErrorState string // unchanged | safe_mix | external | unknown
	ReadbackOK      bool
	ReadbackErr     string
	After           ProxyEndpoint
	Matched         bool
	RolledBack      bool
	RollbackErr     string
	NotifyErr       string
}

// ProxyApplyReport carries the preview, writes and read-backs separately.
type ProxyApplyReport struct {
	Target            ProxyConfig
	Account           ProxyAccount
	Snapshot          ProxySnapshot
	Preview           ProxyPreview
	Scopes            []ProxyScopeReport
	OK                bool
	NoChange          bool
	RolledBack        bool
	ExternalPreserved bool
	Err               string
	At                time.Time
}

// Summary is the one-line status the UI shows without secrets.
func (r ProxyApplyReport) Summary() string {
	notifyParts := func(parts []string) []string {
		for _, s := range r.Scopes {
			if s.NotifyErr != "" {
				parts = append(parts, s.Label+" 系统通知失败："+s.NotifyErr)
			}
		}
		return parts
	}
	if r.OK {
		if r.NoChange {
			return "✓ 系统代理已符合目标，无需写入"
		}
		head := "✓ 系统代理已应用并回读一致"
		for _, s := range r.Scopes {
			if s.NotifyErr != "" {
				head = "⚠ 系统代理已应用并回读一致，但系统通知失败"
				break
			}
		}
		var parts []string
		for _, s := range r.Scopes {
			if s.NoChange {
				parts = append(parts, s.Label+" 无需变更")
				continue
			}
			parts = append(parts, s.Label+" 写入成功、回读一致")
		}
		parts = notifyParts(parts)
		if len(parts) > 0 {
			head += "：" + strings.Join(parts, "；")
		}
		return head + "（操作账户 " + r.Account.Display() + "）"
	}
	if r.Err != "" {
		msg := "✗ " + r.Err
		if notif := notifyParts(nil); len(notif) > 0 {
			msg += "；" + strings.Join(notif, "；")
		}
		if r.RolledBack {
			msg += "；已回滚本次写入，原状态已恢复"
		}
		if r.ExternalPreserved {
			msg += "；外部修改已保留，未覆盖"
		}
		return msg
	}
	var parts []string
	for _, s := range r.Scopes {
		switch {
		case s.WriteErr != "":
			line := s.Label + " 写入失败：" + s.WriteErr
			switch s.WriteErrorState {
			case ProxyWriteErrUnchanged:
				line += "（回读确认未修改）"
			case ProxyWriteErrSafeMix:
				line += "（回读确认部分修改，可安全补偿）"
			case ProxyWriteErrExternal:
				line += "（回读发现外部修改，已保留）"
			case ProxyWriteErrUnknown:
				line += "（回读失败，未自动补偿）"
			}
			parts = append(parts, line)
		case s.ReadbackErr != "":
			parts = append(parts, s.Label+" 写入成功，回读失败："+s.ReadbackErr)
		case !s.NoChange && s.ReadbackOK && !s.Matched:
			line := s.Label + " 写入成功，回读不一致（当前 " + endpointText(s.After) + "）"
			switch s.WriteErrorState {
			case ProxyWriteErrExternal:
				line += "，检测到外部修改，已保留"
			case ProxyWriteErrSafeMix:
				line += "，检测到部分写入，将安全补偿"
			}
			parts = append(parts, line)
		case s.NoChange:
			parts = append(parts, s.Label+" 无需变更")
		case s.Written && s.Matched:
			parts = append(parts, s.Label+" 写入成功、回读一致")
		}
	}
	parts = notifyParts(parts)
	head := "✗ 系统代理写入/回读未全部通过"
	if len(parts) > 0 {
		head += "：" + strings.Join(parts, "；")
	}
	if r.RolledBack {
		head += "；已回滚本次可安全补偿的写入，原状态已恢复"
	}
	if r.ExternalPreserved {
		head += "；外部修改已保留，未覆盖"
	}
	if !r.RolledBack && !r.ExternalPreserved {
		head += "；回滚未完成，系统可能处于部分写入状态"
	}
	return head
}

// ProxyBackend is the injectable system boundary. Production fills it with
// registry/WinHTTP reads and writes; tests replace every function.
type ProxyBackend struct {
	Account       func() ProxyAccount
	ReadWinINet   func() (ProxyEndpoint, error)
	WriteWinINet  func(ProxyEndpoint) error
	ReadWinHTTP   func() (ProxyEndpoint, error)
	WriteWinHTTP  func(ProxyEndpoint) error
	NotifyWinINet func() error
}

// ProxyNotifyError reports that the settings were written and verified but
// the WinINet change notification failed; callers report it independently of
// the write/read-back result.
type ProxyNotifyError struct {
	Scope ProxyScope
	Err   error
}

func (e *ProxyNotifyError) Error() string {
	if e == nil || e.Err == nil {
		return "系统代理通知失败"
	}
	return "系统代理已写入，但系统通知失败：" + e.Err.Error()
}

func (e *ProxyNotifyError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ProxyService reads, validates, applies, reads back and restores proxy
// state through one injected backend. Both the settings page and the
// environment manager use the same validation/readback/account rules.
type ProxyService struct {
	backend ProxyBackend
	now     func() time.Time
}

// NewProxyService builds a service over backend; nil functions report
// unavailable instead of reaching any real system.
func NewProxyService(backend ProxyBackend) *ProxyService {
	return &ProxyService{backend: backend, now: time.Now}
}

// SetNow replaces the clock (tests).
func (s *ProxyService) SetNow(fn func() time.Time) {
	if fn != nil {
		s.now = fn
	}
}

func (s *ProxyService) timeNow() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

// Account reads the current operation account from the backend.
func (s *ProxyService) Account() ProxyAccount {
	if s == nil || s.backend.Account == nil {
		return ProxyAccount{}
	}
	return s.backend.Account()
}

func readScopeStatus(scope ProxyScope, fn func() (ProxyEndpoint, error), now time.Time) ProxyScopeStatus {
	st := ProxyScopeStatus{Scope: scope, At: now}
	if fn == nil {
		st.Err = "代理读写边界未配置"
		return st
	}
	ep, err := fn()
	if err != nil {
		st.Err = err.Error()
		return st
	}
	ep = NormalizeEndpoint(ep)
	if scope == ProxyScopeWinHTTP {
		ep = normalizeWinHTTPEndpoint(ep)
	}
	if ContainsProxyCredentials(ep.Server) || ContainsProxyCredentials(ep.PAC) {
		st.Err = "系统代理配置包含用户名口令或带凭据 URL，已拒绝读取以避免泄露"
		return st
	}
	cfg := ProxyEndpointConfig(ep, scope)
	st.Config = cfg
	st.OK = true
	return st
}

// ProxyEndpointConfig wraps one endpoint as a single-scope config in the
// flat fields, with the scope recorded.
func ProxyEndpointConfig(ep ProxyEndpoint, scope ProxyScope) ProxyConfig {
	n := NormalizeProxyScope(scope)
	if n == ProxyScopeWinHTTP {
		ep = normalizeWinHTTPEndpoint(ep)
	} else {
		ep = NormalizeEndpoint(ep)
	}
	return ProxyConfig{Enabled: ep.Enabled, Server: ep.Server, Override: ep.Override, PAC: ep.PAC, Scope: n}
}

// ReadSnapshot reads both stores independently and the operation account.
// One store failing does not hide the other's state.
func (s *ProxyService) ReadSnapshot() ProxySnapshot {
	now := s.timeNow()
	snap := ProxySnapshot{At: now}
	if s == nil {
		snap.WinINet = ProxyScopeStatus{Scope: ProxyScopeUser, Err: "代理服务未配置", At: now}
		snap.WinHTTP = ProxyScopeStatus{Scope: ProxyScopeWinHTTP, Err: "代理服务未配置", At: now}
		return snap
	}
	snap.Account = s.Account()
	snap.WinINet = readScopeStatus(ProxyScopeUser, s.backend.ReadWinINet, now)
	snap.WinHTTP = readScopeStatus(ProxyScopeWinHTTP, s.backend.ReadWinHTTP, now)
	return snap
}

// Preview compares target against snapshot and checks validation, account
// and read errors without writing anything. target may be a draft with only
// flat fields and Scope; the returned Target is the full state.
func (s *ProxyService) Preview(target ProxyConfig, snap ProxySnapshot) ProxyPreview {
	now := s.timeNow()
	preview := ProxyPreview{Account: snap.Account, At: now}
	scope := NormalizeProxyScope(target.Scope)
	draft := NormalizeConfig(target)
	draft.Scope = scope
	base := snap.StateConfig()
	full := BuildTarget(base, scope, draft.Endpoint())
	if scope.IncludesWinHTTP() && target.WinHTTP != nil {
		// A full target (restore) carries a separate WinHTTP endpoint.
		w := normalizeWinHTTPEndpoint(*target.WinHTTP)
		full.WinHTTP = &w
	}
	full.Account = nil
	full.WinINetReadErr, full.WinHTTPReadErr = "", ""
	preview.Target = full

	if err := ValidateProxyConfig(ProxyConfig{
		Enabled: draft.Enabled, Server: draft.Server, Override: draft.Override, PAC: draft.PAC,
		Scope: scope,
		WinHTTP: func() *ProxyEndpoint {
			if scope.IncludesWinHTTP() {
				w := full.WinHTTPEndpoint()
				return &w
			}
			return nil
		}(),
	}); err != nil {
		preview.Blockers = append(preview.Blockers, err.Error())
	}
	if err := snap.Account.CheckWrite(scope); err != nil {
		preview.Blockers = append(preview.Blockers, err.Error())
	}
	if scope.IncludesUser() && !snap.WinINet.OK {
		preview.Blockers = append(preview.Blockers, "读取用户 WinINet 代理失败："+snap.WinINet.Err)
	}
	if scope.IncludesWinHTTP() && !snap.WinHTTP.OK {
		preview.Blockers = append(preview.Blockers, "读取 WinHTTP 代理失败："+snap.WinHTTP.Err)
	}
	if scope.IncludesUser() {
		before := snap.WinINet.Config.Endpoint()
		after := full.Endpoint()
		preview.Changes = append(preview.Changes, ProxyChange{Scope: ProxyScopeUser, Label: "当前用户 WinINet",
			Before: before, After: after, Changed: !EndpointSame(before, after),
			Detail: "当前 " + endpointText(before) + " → 目标 " + endpointText(after)})
	}
	if scope.IncludesWinHTTP() {
		before := snap.WinHTTP.Config.Endpoint()
		after := full.WinHTTPEndpoint()
		preview.Changes = append(preview.Changes, ProxyChange{Scope: ProxyScopeWinHTTP, Label: "本机 WinHTTP",
			Before: before, After: after, Changed: !EndpointSame(before, after),
			Detail: "当前 " + endpointText(before) + " → 目标 " + endpointText(after)})
	}
	return preview
}

// ApplyDraft validates and applies a draft config (flat endpoint + scope):
// it reads both stores, previews, writes only the target scopes, reads each
// back independently and rolls back written stores on failure.
func (s *ProxyService) ApplyDraft(draft ProxyConfig) ProxyApplyReport {
	snap := s.ReadSnapshot()
	return s.applyWithSnapshot(draft, snap, false, nil)
}

// ApplyTarget applies a full target state (used by restore, where WinINet
// and WinHTTP origins may differ) against a fresh snapshot.
func (s *ProxyService) ApplyTarget(target ProxyConfig) ProxyApplyReport {
	snap := s.ReadSnapshot()
	return s.applyWithSnapshot(target, snap, true, nil)
}

// ApplyConfirmed applies a draft only when the fresh system state still
// matches the preview snapshot the user confirmed: the operation account and
// every targeted scope must be unchanged. Any drift blocks without writing
// or re-planning; the user must read and preview again. beforeWrite runs
// after all checks and before the first write so the caller can persist the
// original values; its error also blocks before any write.
func (s *ProxyService) ApplyConfirmed(draft ProxyConfig, expected ProxySnapshot, beforeWrite func(ProxySnapshot, ProxyScope) error) ProxyApplyReport {
	fresh := s.ReadSnapshot()
	preview := s.Preview(draft, expected)
	rep := ProxyApplyReport{Target: preview.Target, Account: fresh.Account, Snapshot: fresh, Preview: preview, At: s.timeNow()}
	if len(preview.Blockers) > 0 {
		rep.Err = strings.Join(preview.Blockers, "；")
		return rep
	}
	scope := NormalizeProxyScope(draft.Scope)
	drift := func(msg string) ProxyApplyReport {
		rep.Err = msg + "，未写入任何系统设置；请重新读取并预览后再确认"
		return rep
	}
	if !fresh.Account.SameAccount(expected.Account) {
		return drift("预览后操作账户已变化（原 " + expected.Account.Display() + "，当前 " + fresh.Account.Display() + "）")
	}
	if err := fresh.Account.CheckWrite(scope); err != nil {
		rep.Err = err.Error()
		return rep
	}
	for _, sc := range SortedScopes(scope) {
		expectedSt, freshSt := expected.WinINet, fresh.WinINet
		if sc == ProxyScopeWinHTTP {
			expectedSt, freshSt = expected.WinHTTP, fresh.WinHTTP
		}
		if !expectedSt.OK || !freshSt.OK {
			return drift("预览后" + sc.Label() + " 代理状态无法读取")
		}
		if !EndpointSame(expectedSt.Config.Endpoint(), freshSt.Config.Endpoint()) {
			return drift("预览后" + sc.Label() + " 代理状态已变化（当前 " + endpointText(freshSt.Config.Endpoint()) + "）")
		}
	}
	return s.applyWithSnapshot(draft, fresh, false, beforeWrite)
}

func normalizeEndpointForScope(scope ProxyScope, ep ProxyEndpoint) ProxyEndpoint {
	if scope == ProxyScopeWinHTTP {
		return normalizeWinHTTPEndpoint(ep)
	}
	return NormalizeEndpoint(ep)
}

// endpointCompatibleDelta classifies a read-back state against before and
// target: unchanged (already before), safeMix (every field is a before or
// target value, no third-party value) or external (a third value appeared,
// so compensation must not overwrite it).
func endpointCompatibleDelta(current, before, target ProxyEndpoint) (unchanged, safeMix, external bool) {
	current, before, target = NormalizeEndpoint(current), NormalizeEndpoint(before), NormalizeEndpoint(target)
	if EndpointSame(current, before) {
		return true, false, false
	}
	if EndpointSame(current, target) {
		return false, true, false
	}
	external = current.Enabled != before.Enabled && current.Enabled != target.Enabled
	if current.Server != before.Server && current.Server != target.Server {
		external = true
	}
	if current.Override != before.Override && current.Override != target.Override {
		external = true
	}
	if current.PAC != before.PAC && current.PAC != target.PAC {
		external = true
	}
	if external {
		return false, false, true
	}
	return false, true, false
}

func appendRollbackErr(r *ProxyScopeReport, msg string) {
	if r.RollbackErr == "" {
		r.RollbackErr = msg
		return
	}
	r.RollbackErr += "；" + msg
}

func (s *ProxyService) notifyWinINet() error {
	if s == nil || s.backend.NotifyWinINet == nil {
		return nil
	}
	return s.backend.NotifyWinINet()
}

func (s *ProxyService) applyWithSnapshot(target ProxyConfig, snap ProxySnapshot, fullTarget bool, beforeWrite func(ProxySnapshot, ProxyScope) error) ProxyApplyReport {
	preview := s.Preview(target, snap)
	if fullTarget && NormalizeProxyScope(target.Scope).IncludesWinHTTP() && target.WinHTTP != nil {
		w := normalizeWinHTTPEndpoint(*target.WinHTTP)
		preview.Target.WinHTTP = &w
	}
	rep := ProxyApplyReport{Target: preview.Target, Account: snap.Account, Snapshot: snap, Preview: preview, At: s.timeNow()}
	if len(preview.Blockers) > 0 {
		rep.Err = strings.Join(preview.Blockers, "；")
		return rep
	}
	scope := NormalizeProxyScope(preview.Target.Scope)
	type pendingWrite struct {
		scope  ProxyScope
		before ProxyEndpoint
		target ProxyEndpoint
		index  int
	}
	var written []pendingWrite
	fail := func(msg string) ProxyApplyReport {
		rep.Err = msg
		// Roll back every store this apply changed, in reverse order. Before
		// each write, re-read and only compensate a state still made of our
		// before/target values; an external value is preserved.
		for i := len(written) - 1; i >= 0; i-- {
			w := written[i]
			r := &rep.Scopes[w.index]
			cur, rerr := s.readEndpoint(w.scope)
			if rerr != nil {
				r.RolledBack = false
				appendRollbackErr(r, "回滚前回读失败："+rerr.Error())
				continue
			}
			cur = normalizeEndpointForScope(w.scope, cur)
			unchanged, safe, external := endpointCompatibleDelta(cur, w.before, w.target)
			if unchanged {
				r.RolledBack = true
				continue
			}
			if external || !safe {
				r.RolledBack = false
				appendRollbackErr(r, "回滚前检测到外部修改，未覆盖")
				rep.ExternalPreserved = true
				continue
			}
			if err := writeProxyEndpoint(s.backend, w.scope, w.before); err != nil {
				r.RolledBack = false
				appendRollbackErr(r, "回滚写入失败："+err.Error())
				continue
			}
			if w.scope == ProxyScopeUser {
				if nerr := s.notifyWinINet(); nerr != nil {
					appendRollbackErr(r, "回滚后系统通知失败："+nerr.Error())
				}
			}
			read, rerr := s.readEndpoint(w.scope)
			if rerr != nil {
				r.RolledBack = false
				appendRollbackErr(r, "回滚后回读失败："+rerr.Error())
				continue
			}
			read = normalizeEndpointForScope(w.scope, read)
			if !EndpointSame(read, w.before) {
				r.RolledBack = false
				appendRollbackErr(r, "回滚后回读不一致（当前 "+endpointText(read)+"）")
				if _, _, ext := endpointCompatibleDelta(read, w.before, w.target); ext {
					rep.ExternalPreserved = true
				}
				continue
			}
			r.RolledBack = true
		}
		allRolled := true
		attempted := false
		for _, sr := range rep.Scopes {
			if sr.WriteAttempted || sr.Written {
				attempted = true
				if !sr.RolledBack {
					allRolled = false
				}
			}
		}
		rep.RolledBack = attempted && allRolled
		return rep
	}

	scopes := SortedScopes(scope)
	needsWrite := false
	for _, sc := range scopes {
		before, targetEP := snap.WinINet.Config.Endpoint(), preview.Target.Endpoint()
		if sc == ProxyScopeWinHTTP {
			before, targetEP = snap.WinHTTP.Config.Endpoint(), preview.Target.WinHTTPEndpoint()
		}
		if !EndpointSame(before, targetEP) {
			needsWrite = true
		}
	}
	if needsWrite && beforeWrite != nil {
		if err := beforeWrite(snap, scope); err != nil {
			rep.Err = "保存原值快照失败，未写入系统：" + err.Error()
			return rep
		}
	}
	for _, sc := range scopes {
		before, targetEP := ProxyEndpoint{}, ProxyEndpoint{}
		readErr := ""
		if sc == ProxyScopeUser {
			before, targetEP = snap.WinINet.Config.Endpoint(), preview.Target.Endpoint()
			readErr = snap.WinINet.Err
		} else {
			before, targetEP = snap.WinHTTP.Config.Endpoint(), preview.Target.WinHTTPEndpoint()
			readErr = snap.WinHTTP.Err
		}
		sr := ProxyScopeReport{Scope: sc, Label: sc.Label(), Before: before, Target: targetEP}
		if readErr != "" {
			sr.ReadbackErr = "读取原值失败：" + readErr
			rep.Scopes = append(rep.Scopes, sr)
			return fail("读取代理原值失败：" + readErr)
		}
		if EndpointSame(before, targetEP) {
			sr.NoChange, sr.Matched, sr.ReadbackOK, sr.After = true, true, true, before
			rep.Scopes = append(rep.Scopes, sr)
			continue
		}
		sr.WriteAttempted = true
		writeErr := writeProxyEndpoint(s.backend, sc, targetEP)
		if writeErr != nil {
			sr.WriteErr = writeErr.Error()
			// Read back after a failed write: the backend may have changed
			// some fields before returning the error.
			read, rerr := s.readEndpoint(sc)
			if rerr != nil {
				sr.ReadbackErr = rerr.Error()
				sr.WriteErrorState = ProxyWriteErrUnknown
				sr.RollbackErr = "写入失败且回读失败，未自动回滚该作用域"
				sr.RolledBack = false
				rep.Scopes = append(rep.Scopes, sr)
				return fail(sc.Label() + " 写入失败：" + writeErr.Error() + "；回读失败：" + rerr.Error())
			}
			read = normalizeEndpointForScope(sc, read)
			sr.ReadbackOK = true
			sr.After = read
			sr.Matched = EndpointSame(read, targetEP)
			unchanged, _, external := endpointCompatibleDelta(read, before, targetEP)
			switch {
			case unchanged:
				sr.WriteErrorState = ProxyWriteErrUnchanged
				sr.RolledBack = true
				rep.Scopes = append(rep.Scopes, sr)
				return fail(sc.Label() + " 写入失败：" + writeErr.Error() + "（回读确认未修改）")
			case external:
				sr.WriteErrorState = ProxyWriteErrExternal
				sr.RolledBack = false
				sr.RollbackErr = "检测到外部修改，未覆盖"
				rep.ExternalPreserved = true
				rep.Scopes = append(rep.Scopes, sr)
				return fail(sc.Label() + " 写入失败：" + writeErr.Error() + "（回读发现外部修改，已保留）")
			default:
				sr.WriteErrorState = ProxyWriteErrSafeMix
				sr.Written = true
				rep.Scopes = append(rep.Scopes, sr)
				idx := len(rep.Scopes) - 1
				written = append(written, pendingWrite{scope: sc, before: before, target: targetEP, index: idx})
				return fail(sc.Label() + " 写入失败：" + writeErr.Error() + "（回读确认部分修改，可安全补偿）")
			}
		}
		sr.Written = true
		rep.Scopes = append(rep.Scopes, sr)
		idx := len(rep.Scopes) - 1
		if sc == ProxyScopeUser {
			if nerr := s.notifyWinINet(); nerr != nil {
				rep.Scopes[idx].NotifyErr = nerr.Error()
			}
		}

		// The read-back is independent of the write result and notification.
		read, rerr := s.readEndpoint(sc)
		if rerr != nil {
			rep.Scopes[idx].ReadbackErr = rerr.Error()
			rep.Scopes[idx].Matched = false
			rep.Scopes[idx].WriteErrorState = ProxyWriteErrUnknown
			rep.Scopes[idx].RollbackErr = "回读失败，未自动回滚以避免覆盖未知状态"
			return fail(sc.Label() + " 写入成功，回读失败：" + rerr.Error())
		}
		read = normalizeEndpointForScope(sc, read)
		rep.Scopes[idx].ReadbackOK = true
		rep.Scopes[idx].After = read
		if EndpointSame(read, targetEP) {
			rep.Scopes[idx].Matched = true
			written = append(written, pendingWrite{scope: sc, before: before, target: targetEP, index: idx})
			continue
		}
		rep.Scopes[idx].Matched = false
		unchanged, _, external := endpointCompatibleDelta(read, before, targetEP)
		switch {
		case unchanged:
			rep.Scopes[idx].WriteErrorState = ProxyWriteErrUnchanged
			rep.Scopes[idx].RolledBack = true
			return fail(sc.Label() + " 写入成功，回读不一致（当前 " + endpointText(read) + "，目标 " + endpointText(targetEP) + "；回读为原值）")
		case external:
			rep.Scopes[idx].WriteErrorState = ProxyWriteErrExternal
			rep.Scopes[idx].RollbackErr = "检测到外部修改，未覆盖"
			rep.ExternalPreserved = true
			return fail(sc.Label() + " 写入成功，回读不一致（当前 " + endpointText(read) + "，目标 " + endpointText(targetEP) + "；检测到外部修改，已保留）")
		default:
			rep.Scopes[idx].WriteErrorState = ProxyWriteErrSafeMix
			written = append(written, pendingWrite{scope: sc, before: before, target: targetEP, index: idx})
			return fail(sc.Label() + " 写入成功，回读不一致（当前 " + endpointText(read) + "，目标 " + endpointText(targetEP) + "；检测到部分写入，将安全补偿）")
		}
	}
	rep.OK = true
	rep.NoChange = true
	for _, sr := range rep.Scopes {
		if !sr.NoChange {
			rep.NoChange = false
			break
		}
	}
	return rep
}

// WriteTarget validates and writes a full target state's scopes without
// read-back; the environment executor uses it through its own read-back and
// compensation path, sharing validation, account and endpoint rules.
// A WinINet notification failure is returned as *ProxyNotifyError after all
// writes completed, so callers report it independently of the write result.
func (s *ProxyService) WriteTarget(target ProxyConfig) error {
	n := NormalizeProxyScope(target.Scope)
	if !n.Valid() {
		return fmt.Errorf("代理作用范围无效：%q", string(target.Scope))
	}
	if err := ValidateProxyConfig(normalizeFullTarget(target)); err != nil {
		return err
	}
	acc := s.Account()
	if err := acc.CheckWrite(n); err != nil {
		return err
	}
	var notifyErr error
	if n.IncludesUser() {
		if err := writeProxyEndpoint(s.backend, ProxyScopeUser, target.Endpoint()); err != nil {
			return fmt.Errorf("当前用户 WinINet 写入失败：%w", err)
		}
		if err := s.notifyWinINet(); err != nil {
			notifyErr = &ProxyNotifyError{Scope: ProxyScopeUser, Err: err}
		}
	}
	if n.IncludesWinHTTP() {
		ep := target.WinHTTPEndpoint()
		if target.WinHTTP == nil {
			ep = normalizeWinHTTPEndpoint(target.Endpoint())
		}
		if err := writeProxyEndpoint(s.backend, ProxyScopeWinHTTP, ep); err != nil {
			if notifyErr != nil {
				return fmt.Errorf("本机 WinHTTP 写入失败：%w；%v", err, notifyErr)
			}
			return fmt.Errorf("本机 WinHTTP 写入失败：%w", err)
		}
	}
	if notifyErr != nil {
		return notifyErr
	}
	return nil
}

// normalizeFullTarget makes sure a full target with Scope including WinHTTP
// has a WinHTTP pointer for validation.
func normalizeFullTarget(target ProxyConfig) ProxyConfig {
	t := NormalizeConfig(target)
	n := NormalizeProxyScope(t.Scope)
	if n.IncludesWinHTTP() && t.WinHTTP == nil {
		w := t.Endpoint()
		t.WinHTTP = &w
	}
	return t
}

func (s *ProxyService) readEndpoint(scope ProxyScope) (ProxyEndpoint, error) {
	if s == nil {
		return ProxyEndpoint{}, errors.New("代理服务未配置")
	}
	if scope == ProxyScopeWinHTTP {
		if s.backend.ReadWinHTTP == nil {
			return ProxyEndpoint{}, errors.New("WinHTTP 读取边界未配置")
		}
		ep, err := s.backend.ReadWinHTTP()
		if err != nil {
			return ProxyEndpoint{}, err
		}
		return normalizeWinHTTPEndpoint(ep), nil
	}
	if s.backend.ReadWinINet == nil {
		return ProxyEndpoint{}, errors.New("WinINet 读取边界未配置")
	}
	ep, err := s.backend.ReadWinINet()
	if err != nil {
		return ProxyEndpoint{}, err
	}
	return NormalizeEndpoint(ep), nil
}

func writeProxyEndpoint(backend ProxyBackend, scope ProxyScope, ep ProxyEndpoint) error {
	if scope == ProxyScopeWinHTTP {
		ep = normalizeWinHTTPEndpoint(ep)
	} else {
		ep = NormalizeEndpoint(ep)
	}
	if scope == ProxyScopeWinHTTP {
		if backend.WriteWinHTTP == nil {
			return errors.New("WinHTTP 写入边界未配置")
		}
		return backend.WriteWinHTTP(ep)
	}
	if backend.WriteWinINet == nil {
		return errors.New("WinINet 写入边界未配置")
	}
	return backend.WriteWinINet(ep)
}

// Restore applies a saved original snapshot for the same account and scope.
// It returns a report; a different account or scope read failure blocks
// without writing anything.
func (s *ProxyService) Restore(original SavedOriginal) ProxyApplyReport {
	snap := s.ReadSnapshot()
	if !original.Account.Known || !snap.Account.SameAccount(original.Account) {
		rep := ProxyApplyReport{Target: ProxyConfig{}, Account: snap.Account, At: s.timeNow()}
		rep.Err = fmt.Sprintf("原值快照属于账户「%s」，当前操作账户「%s」不一致，已拒绝恢复，避免多账户提权时写错账户",
			original.Account.Display(), snap.Account.Display())
		return rep
	}
	scope := NormalizeProxyScope(original.Scope)
	if !scope.Valid() {
		rep := ProxyApplyReport{Target: ProxyConfig{}, Account: snap.Account, At: s.timeNow()}
		rep.Err = "原值快照的作用范围无效：" + string(original.Scope)
		return rep
	}
	current := snap.StateConfig()
	target := original.TargetForRestore(current)
	target.Scope = scope
	return s.applyWithSnapshot(target, snap, true, nil)
}

// ValidateProxySpec validates the environment/UI fields without touching a
// system boundary.
func ValidateProxySpec(scope ProxyScope, enabled bool, server, override, pac string) error {
	ep := ProxyEndpoint{Enabled: enabled, Server: server, Override: override, PAC: pac}
	return ValidateProxyConfig(ProxyConfig{Enabled: ep.Enabled, Server: ep.Server, Override: ep.Override, PAC: ep.PAC, Scope: scope})
}

// UpgradeSavedProxyConfig normalizes a config read from old saved files:
// old data has no scope (user WinINet) and no WinHTTP field.
func UpgradeSavedProxyConfig(cfg ProxyConfig) ProxyConfig {
	return NormalizeConfig(cfg)
}

// SortedScopes returns the canonical write order for a scope.
func SortedScopes(scope ProxyScope) []ProxyScope {
	n := NormalizeProxyScope(scope)
	var out []ProxyScope
	if n.IncludesUser() {
		out = append(out, ProxyScopeUser)
	}
	if n.IncludesWinHTTP() {
		out = append(out, ProxyScopeWinHTTP)
	}
	return out
}
