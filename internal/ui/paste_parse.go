package ui

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"netshift/internal/model"
)

// PasteState is the smart paste preview dialog's state. Parsing never writes
// to the system: the parsed result only fills the form after the user
// confirms it in the preview.
type PasteState struct {
	Open     bool
	Text     string
	Parsed   SmartPasteResult
	ParsedAt string
}

// SmartPasteResult is everything the smart paste parser found in one piece
// of text, plus validation hints and line-numbered errors. It only feeds the
// preview and, after explicit confirmation, the main form draft.
type SmartPasteResult struct {
	Format        string
	IP            string
	Mask          string
	Gateway       string
	DNS1          string
	DNS2          string
	ExtraDNS      []string
	ExtraIPs      []AddressRow
	ExtraGateways []AddressRow
	Warnings      []string
	Errors        []string
}

// Valid reports whether the preview can be confirmed: no parse errors and at
// least one field found.
func (r SmartPasteResult) Valid() bool {
	if len(r.Errors) > 0 {
		return false
	}
	return r.HasAnything()
}

// HasAnything reports whether the parser found any address, gateway, mask or
// DNS value.
func (r SmartPasteResult) HasAnything() bool {
	return r.IP != "" || r.Mask != "" || r.Gateway != "" || r.DNS1 != "" ||
		len(r.ExtraDNS) > 0 || len(r.ExtraIPs) > 0 || len(r.ExtraGateways) > 0
}

// AllDNS returns every DNS server in order, the two form slots first.
func (r SmartPasteResult) AllDNS() []string {
	var out []string
	if r.DNS1 != "" {
		out = append(out, r.DNS1)
	}
	if r.DNS2 != "" {
		out = append(out, r.DNS2)
	}
	out = append(out, r.ExtraDNS...)
	return out
}

// normalizeSmartPaste folds full-width punctuation and digits to ASCII,
// unifies line endings and strips zero-width characters, so Chinese
// separators and copy-paste artifacts parse the same as plain ASCII.
func normalizeSmartPaste(s string) string {
	s = strings.TrimPrefix(s, "\ufeff")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\u3000':
			b.WriteRune(' ')
		case r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\u2060':
			// ignore zero-width characters
		case r >= 0xff01 && r <= 0xff5e:
			b.WriteRune(r - 0xfee0)
		case r == '，' || r == '、' || r == '；':
			b.WriteByte(',')
		case r == '：':
			b.WriteByte(':')
		case r == '（':
			b.WriteByte('(')
		case r == '）':
			b.WriteByte(')')
		case r == '＝':
			b.WriteByte('=')
		case r == '　':
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// canonicalLabel strips spaces, dots, tabs and punctuation from a config key
// so "IPv4 地址 . . . ." and "IPv4地址" match the same field.
func canonicalLabel(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		switch r {
		case ' ', '\t', '.', '-', '_', '(', ')', ':', '=', '/':
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

type pasteField int

const (
	fieldNone pasteField = iota
	fieldIP
	fieldMask
	fieldGateway
	fieldDNS
	fieldDNS1
	fieldDNS2
)

func fieldForLabel(key string) pasteField {
	k := canonicalLabel(key)
	switch k {
	case "ip", "ipv4", "ipaddress", "ipv4address", "ip地址", "ipv4地址", "地址", "本机地址", "静态ip", "地址1":
		return fieldIP
	case "mask", "netmask", "subnetmask", "子网掩码", "掩码", "子网掩码地址":
		return fieldMask
	case "gateway", "gateways", "defaultgateway", "默认网关", "网关", "默认网关地址":
		return fieldGateway
	case "dns", "dnsservers", "dnsserver", "dns服务器", "dns服务器地址", "域名服务器", "dns地址":
		return fieldDNS
	case "dns1", "primarydns", "preferreddns", "首选dns", "首选dns服务器", "主dns", "首选":
		return fieldDNS1
	case "dns2", "secondarydns", "alternatedns", "备用dns", "备用dns服务器", "次dns", "备用":
		return fieldDNS2
	case "autoconfigurationenabled", "自动配置已启用", "dhcp启用", "dhcpenabled", "媒体已断开连接", "mediadisconnected", "描述", "description", "物理地址", "physicaladdress", "连接特定dns后缀", "connectionspecificdnssuffix", "租约获得时间", "leaseobtained", "租约过期时间", "leaseexpires":
		return fieldNone
	}
	return fieldNone
}

// splitIPList breaks a whitespace/comma/semicolon separated list.
func splitIPList(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ',' || r == ';' || r == '|'
	})
	var out []string
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

type pasteLine struct {
	no   int // 1-based line number in the original text
	text string
}

// hasLabelKV reports whether s starts with a known config label followed by
// ':' or '='.
func hasLabelKV(s string) bool {
	idx := strings.IndexAny(s, ":=")
	if idx < 0 {
		return false
	}
	return fieldForLabel(strings.TrimSpace(s[:idx])) != fieldNone
}

// splitLabeledSegments splits a single line carrying several "label: value"
// pairs separated by commas or semicolons, while keeping a trailing comma
// list belonging to the previous label (a DNS list, for example) together.
func splitLabeledSegments(line string) []string {
	if !hasLabelKV(line) {
		return []string{line}
	}
	var chunks []string
	start := 0
	for i := 0; i < len(line); i++ {
		if line[i] == ',' || line[i] == ';' {
			chunks = append(chunks, line[start:i])
			start = i + 1
		}
	}
	chunks = append(chunks, line[start:])
	out := []string{chunks[0]}
	for _, ch := range chunks[1:] {
		if hasLabelKV(strings.TrimSpace(ch)) {
			out = append(out, ch)
			continue
		}
		out[len(out)-1] += "," + ch
	}
	if len(out) == 1 {
		return []string{line}
	}
	return out
}

// expandPasteLines turns one-line multi-pair config text into virtual lines
// that remember their original line number for error reporting.
func expandPasteLines(raw []string) []pasteLine {
	lines := make([]pasteLine, 0, len(raw))
	for i, s := range raw {
		no := i + 1
		if s != "" && !strings.Contains(s, "\t") && strings.ContainsAny(s, ",;") {
			segs := splitLabeledSegments(s)
			for _, seg := range segs {
				lines = append(lines, pasteLine{no: no, text: seg})
			}
			continue
		}
		lines = append(lines, pasteLine{no: no, text: s})
	}
	return lines
}

// parseSmartPaste parses clipboard text in several common shapes: plain
// IP/CIDR, Excel/TSV/CSV rows (with or without a header), key:value config
// lines in Chinese or English, ipconfig output, and multi-line address/DNS
// lists. It never touches the system; results are for preview.
func parseSmartPaste(text string) SmartPasteResult {
	norm := normalizeSmartPaste(text)
	lines := expandPasteLines(strings.Split(norm, "\n"))
	res := SmartPasteResult{}
	var addresses []AddressRow
	var masks []string
	var gateways []string
	var dns []string
	var parseErrs []string
	addErr := func(line int, format string, args ...any) {
		parseErrs = append(parseErrs, fmt.Sprintf("第 %d 行：%s", line, fmt.Sprintf(format, args...)))
	}
	recognizedKV := false
	ipconfigLike := false
	header := map[int]pasteField{}
	headerLine := -1

	// A line is "label: value" or "label=value" when a key matches a known
	// config field. The ipconfig output uses dotted leaders before ':'.
	splitKV := func(line string) (string, string, bool) {
		idx := strings.IndexAny(line, ":=")
		if idx < 0 {
			return "", "", false
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if key == "" {
			return "", "", false
		}
		if fieldForLabel(key) != fieldNone {
			return key, val, true
		}
		// "DNS 223.5.5.5" or "IP 地址 192.168.1.10" without a colon
		fields := strings.Fields(key)
		if len(fields) > 1 {
			if f := fieldForLabel(strings.Join(fields[:len(fields)-1], " ")); f != fieldNone {
				return strings.Join(fields[:len(fields)-1], " "), strings.TrimSpace(fields[len(fields)-1] + " " + val), true
			}
		}
		if f := fieldForLabel(key); f != fieldNone {
			return key, val, true
		}
		return "", "", false
	}
	// "label value" without separator, e.g. "首选DNS 223.5.5.5".
	splitLabelSpace := func(line string) (string, string, bool) {
		fields := strings.Fields(line)
		for n := len(fields) - 1; n >= 1; n-- {
			key := strings.Join(fields[:n], " ")
			if fieldForLabel(key) != fieldNone {
				return key, strings.Join(fields[n:], " "), true
			}
		}
		return "", "", false
	}

	// Decide if the text is a table (tab or comma/semicolon with multiple
	// cells on at least one line) — but not config lines with colon values.
	tableRows := 0
	for _, pl := range lines {
		line := strings.TrimSpace(pl.text)
		if line == "" {
			continue
		}
		if strings.Contains(line, "\t") || (strings.Count(line, ",") >= 1 && !strings.Contains(line, ":")) {
			tableRows++
		}
	}
	isTable := tableRows > 0
	// Header row: every non-empty cell is a known field or ignored label.
	if isTable {
		for idx, pl := range lines {
			line := strings.TrimSpace(pl.text)
			if line == "" {
				continue
			}
			var cells []string
			if strings.Contains(line, "\t") {
				cells = strings.Split(line, "\t")
			} else if strings.Contains(line, ";") {
				cells = strings.Split(line, ";")
			} else {
				cells = strings.Split(line, ",")
			}
			known, ignored := 0, 0
			m := map[int]pasteField{}
			for i, rawCell := range cells {
				cell := strings.TrimSpace(rawCell)
				if cell == "" {
					continue
				}
				f := fieldForLabel(cell)
				if f != fieldNone {
					m[i] = f
					known++
					continue
				}
				// Header can also be "地址/掩码"? ignore unknown text columns
				if f == fieldNone && fieldForLabel(canonicalLabel(cell)) == fieldNone {
					ignored++
				}
			}
			if len(m) > 0 && (known+ignored) == len(cells) {
				// Treat as header only when at least one cell is a known label.
				header = m
				headerLine = idx
				break
			}
		}
	}

	afterDNS := false
	for idx, pl := range lines {
		lineNo := pl.no
		line := strings.TrimSpace(pl.text)
		if line == "" {
			afterDNS = false
			continue
		}
		// Header line: skip it in the data pass.
		if isTable && idx == headerLine {
			continue
		}

		// Table row (with or without header): cells map to fields.
		if isTable && (strings.Contains(line, "\t") || strings.Contains(line, ",") || strings.Contains(line, ";")) && !strings.Contains(line, ":") {
			var cells []string
			switch {
			case strings.Contains(line, "\t"):
				cells = strings.Split(line, "\t")
			case strings.Contains(line, ";"):
				cells = strings.Split(line, ";")
			default:
				cells = strings.Split(line, ",")
			}
			if len(header) == 0 {
				header = inferTableHeader(cells)
			}
			parseTableRow(lineNo, cells, header, &res, &addresses, &gateways, &dns, addErr)
			recognizedKV = true
			continue
		}

		// key: value / label value config lines and ipconfig lines.
		if key, val, ok := splitKV(line); ok {
			recognizedKV = true
			f := fieldForLabel(key)
			if idx := strings.IndexAny(line, ":="); idx > 0 {
				keyPart := line[:idx]
				if strings.Count(keyPart, ".") >= 3 {
					ipconfigLike = true
				}
			}
			afterDNS = false
			switch f {
			case fieldIP:
				parseAddressCell(lineNo, val, "", &res, &addresses, addErr)
			case fieldMask:
				for _, tok := range splitIPList(val) {
					if err := model.ValidateMask(tok); err != nil {
						addErr(lineNo, "子网掩码无效 %q：%v", tok, err)
						continue
					}
					masks = append(masks, tok)
				}
			case fieldGateway:
				for _, tok := range splitIPList(val) {
					if looksIPv6(tok) {
						continue
					}
					if err := model.ValidateIPv4(tok); err != nil {
						addErr(lineNo, "默认网关无效 %q：%v", tok, err)
						continue
					}
					gateways = append(gateways, tok)
				}
			case fieldDNS, fieldDNS1, fieldDNS2:
				for _, tok := range splitIPList(val) {
					if looksIPv6(tok) {
						continue
					}
					if err := model.ValidateIPv4(tok); err != nil {
						addErr(lineNo, "DNS 地址无效 %q：%v", tok, err)
						continue
					}
					dns = append(dns, tok)
				}
				if f == fieldDNS {
					afterDNS = true
				}
			}
			continue
		}
		if key, val, ok := splitLabelSpace(line); ok && len(splitIPList(val)) > 0 && looksLikeAddressList(val) {
			recognizedKV = true
			f := fieldForLabel(key)
			switch f {
			case fieldIP:
				parseAddressCell(lineNo, val, "", &res, &addresses, addErr)
			case fieldMask:
				for _, tok := range splitIPList(val) {
					if err := model.ValidateMask(tok); err != nil {
						addErr(lineNo, "子网掩码无效 %q：%v", tok, err)
						continue
					}
					masks = append(masks, tok)
				}
			case fieldGateway:
				for _, tok := range splitIPList(val) {
					if looksIPv6(tok) {
						continue
					}
					if err := model.ValidateIPv4(tok); err != nil {
						addErr(lineNo, "默认网关无效 %q：%v", tok, err)
						continue
					}
					gateways = append(gateways, tok)
				}
			case fieldDNS, fieldDNS1, fieldDNS2:
				for _, tok := range splitIPList(val) {
					if looksIPv6(tok) {
						continue
					}
					if err := model.ValidateIPv4(tok); err != nil {
						addErr(lineNo, "DNS 地址无效 %q：%v", tok, err)
						continue
					}
					dns = append(dns, tok)
				}
			}
			continue
		}
		// Continuation of ipconfig DNS servers: indented lines holding only
		// server addresses after a DNS header line.
		if afterDNS && !strings.Contains(line, ":") {
			toks := splitIPList(line)
			allIP := len(toks) > 0
			for _, tok := range toks {
				if looksIPv6(tok) {
					continue
				}
				if err := model.ValidateIPv4(tok); err != nil {
					allIP = false
					break
				}
			}
			if allIP {
				for _, tok := range toks {
					if looksIPv6(tok) {
						continue
					}
					dns = append(dns, tok)
				}
				continue
			}
		}
		afterDNS = false

		// Plain address / CIDR / DNS list lines.
		toks := splitIPList(line)
		if len(toks) == 0 {
			continue
		}
		allAddr := true
		for _, tok := range toks {
			if looksIPv6(tok) {
				continue
			}
			if _, _, err := parseIPOrCIDR(tok); err != nil {
				allAddr = false
				break
			}
		}
		if allAddr {
			recognizedKV = true
			for _, tok := range toks {
				if looksIPv6(tok) {
					continue
				}
				parseAddressCell(lineNo, tok, "", &res, &addresses, addErr)
			}
			continue
		}
	}

	if len(parseErrs) > 0 {
		res.Errors = append(res.Errors, parseErrs...)
	}
	// A separate mask list pairs with the address list in order (or fills
	// the same mask for every address when only one was listed).
	if len(masks) > 0 {
		if len(masks) > 1 && len(masks) != len(addresses) {
			res.Errors = append(res.Errors, fmt.Sprintf("地址与掩码数量不一致：%d 个地址、%d 个掩码", len(addresses), len(masks)))
		}
		if res.Mask == "" {
			res.Mask = masks[0]
		}
		for i := range addresses {
			if len(masks) == 1 || i < len(masks) {
				mask := masks[min(i, len(masks)-1)]
				if addresses[i].Mask != "" && addresses[i].Mask != mask {
					res.Errors = append(res.Errors, fmt.Sprintf("第 %d 个地址的前缀与单独填写的掩码冲突", i+1))
				}
			}
			if len(masks) == 1 {
				if addresses[i].Mask == "" {
					addresses[i].Mask = masks[0]
				}
			} else if i < len(masks) && masks[i] != "" {
				addresses[i].Mask = masks[i]
			}
		}
	}
	// First address/gateway/DNS fill the form slots, the rest become extras.
	normalizePasteValues(&res, addresses, gateways, dns)
	switch {
	case ipconfigLike:
		res.Format = "ipconfig 输出"
	case isTable:
		res.Format = "表格/Excel 行"
	case recognizedKV && len(addresses) > 1:
		res.Format = "多行地址"
	case recognizedKV:
		res.Format = "中英文配置文本"
	default:
		res.Format = "无法识别"
	}
	if !res.HasAnything() && len(res.Errors) == 0 {
		res.Errors = append(res.Errors, "没有找到可用的 IP、掩码、网关或 DNS")
	}
	validatePasteResult(&res)
	return res
}

func inferTableHeader(cells []string) map[int]pasteField {
	m := map[int]pasteField{}
	if len(cells) == 0 {
		return m
	}
	// If the first cell is an address or CIDR, columns follow the common
	// order: IP[/CIDR], mask, gateway, DNS...; with a CIDR the second column
	// that is a plain IPv4 is the gateway.
	if _, _, err := parseIPOrCIDR(strings.TrimSpace(cells[0])); err == nil {
		m[0] = fieldIP
		start := 1
		if len(cells) > 1 {
			c1 := strings.TrimSpace(cells[1])
			switch {
			case strings.Contains(c1, "/"):
				// extra address row
				m[1] = fieldIP
			case model.ValidateMask(c1) == nil:
				m[1] = fieldMask
				start = 2
			case model.ValidateIPv4(c1) == nil:
				m[1] = fieldGateway
				start = 2
			default:
				m[1] = fieldMask
				start = 2
			}
		}

		needGateway := true
		if len(cells) > 1 {
			if f, ok := m[1]; ok && f == fieldGateway {
				needGateway = false
			}
		}
		dnsIdx := 0
		for i := start; i < len(cells); i++ {
			if needGateway {
				m[i] = fieldGateway
				needGateway = false
				continue
			}
			switch dnsIdx {
			case 0:
				m[i] = fieldDNS1
			case 1:
				m[i] = fieldDNS2
			default:
				m[i] = fieldDNS
			}
			dnsIdx++
		}
	}
	return m
}

func parseTableRow(lineNo int, cells []string, header map[int]pasteField, res *SmartPasteResult,
	addresses *[]AddressRow, gateways *[]string, dns *[]string, addErr func(int, string, ...any)) {
	gotAny := false
	addrStart := len(*addresses)
	maskCell := ""
	for i, raw := range cells {
		cell := strings.TrimSpace(raw)
		if cell == "" {
			continue
		}
		f, ok := header[i]
		if !ok {
			continue
		}
		gotAny = true
		switch f {
		case fieldIP:
			// A cell can hold several addresses separated by spaces.
			for _, tok := range splitIPList(cell) {
				if looksIPv6(tok) {
					continue
				}
				parseAddressCell(lineNo, tok, "", res, addresses, addErr)
			}
		case fieldMask:
			if err := model.ValidateMask(cell); err != nil {
				addErr(lineNo, "子网掩码无效 %q：%v", cell, err)
			} else {
				maskCell = cell
				if addrStart == 0 || len(*addresses) <= 1 {
					res.Mask = cell
				}
			}
		case fieldGateway:
			for _, tok := range splitIPList(cell) {
				if looksIPv6(tok) {
					continue
				}
				if err := model.ValidateIPv4(tok); err != nil {
					addErr(lineNo, "默认网关无效 %q：%v", tok, err)
					continue
				}
				*gateways = append(*gateways, tok)
			}
		case fieldDNS, fieldDNS1, fieldDNS2:
			for _, tok := range splitIPList(cell) {
				if looksIPv6(tok) {
					continue
				}
				if err := model.ValidateIPv4(tok); err != nil {
					addErr(lineNo, "DNS 地址无效 %q：%v", tok, err)
					continue
				}
				*dns = append(*dns, tok)
			}
		}
	}
	if maskCell != "" {
		for i := addrStart; i < len(*addresses); i++ {
			if (*addresses)[i].Mask == "" {
				(*addresses)[i].Mask = maskCell
			}
		}
	}
	if !gotAny && len(cells) >= 2 {
		// Unknown header names but cells look like an address row: parse the
		// common order when the first cell is an address.
		if inferred := inferTableHeader(cells); len(inferred) > 0 {
			parseTableRow(lineNo, cells, inferred, res, addresses, gateways, dns, addErr)
		}
	}
}

func looksIPv6(s string) bool {
	return strings.Contains(s, ":") && strings.Contains(s, "::") ||
		(strings.Count(s, ":") >= 2 && strings.ContainsAny(s, "abcdefABCDEF"))
}

func looksLikeAddressList(val string) bool {
	toks := splitIPList(val)
	if len(toks) == 0 {
		return false
	}
	for _, tok := range toks {
		if looksIPv6(tok) {
			continue
		}
		if _, _, err := parseIPOrCIDR(tok); err != nil {
			return false
		}
	}
	return true
}

func parseAddressCell(lineNo int, val, maskOverride string, res *SmartPasteResult,
	addresses *[]AddressRow, addErr func(int, string, ...any)) {
	val = strings.TrimSpace(val)
	if val == "" {
		return
	}
	// A cell may hold several addresses.
	for _, tok := range splitIPList(val) {
		if looksIPv6(tok) {
			continue
		}
		ip, mask, err := parseIPOrCIDR(tok)
		if err != nil {
			addErr(lineNo, "IP 地址无效 %q：%v", tok, err)
			continue
		}
		if maskOverride != "" {
			mask = maskOverride
		}
		*addresses = append(*addresses, AddressRow{Value: ip, Mask: mask})
	}
}

func parseIPOrCIDR(tok string) (string, string, error) {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return "", "", fmt.Errorf("空值")
	}
	ipPart, maskPart := tok, ""
	if i := strings.IndexByte(tok, '/'); i >= 0 {
		ipPart = strings.TrimSpace(tok[:i])
		maskPart = strings.TrimSpace(tok[i+1:])
	}
	if err := model.ValidateIPv4(ipPart); err != nil {
		return "", "", err
	}
	if maskPart == "" {
		return ipPart, "", nil
	}
	if p, err := strconv.Atoi(maskPart); err == nil {
		if p < 0 || p > 32 {
			return "", "", fmt.Errorf("前缀长度 %d 超出 0~32", p)
		}
		return ipPart, model.PrefixMask(p), nil
	}
	if err := model.ValidateMask(maskPart); err != nil {
		return "", "", fmt.Errorf("掩码 %q 无效：%v", maskPart, err)
	}
	return ipPart, maskPart, nil
}

func normalizePasteValues(res *SmartPasteResult, addresses []AddressRow, gateways []string, dns []string) {
	if len(addresses) > 0 {
		res.IP = addresses[0].Value
		if res.Mask == "" && addresses[0].Mask != "" {
			res.Mask = addresses[0].Mask
		}
		if len(addresses) > 1 {
			res.ExtraIPs = append(res.ExtraIPs, addresses[1:]...)
		}
	}
	if res.IP != "" && res.Mask == "" {
		// No mask given: leave blank rather than guessing; the form requires
		// a mask for a manual address, the preview notes it below.
		res.Warnings = append(res.Warnings, "未提供子网掩码，请在填入后补全")
	}
	if len(gateways) > 0 {
		res.Gateway = gateways[0]
		if len(gateways) > 1 {
			for _, g := range gateways[1:] {
				res.ExtraGateways = append(res.ExtraGateways, AddressRow{Value: g})
			}
		}
	}
	// De-duplicate DNS servers while remembering the duplicates for the
	// preview warning (a duplicated DNS entry is a common paste mistake).
	var uniqueDNS []string
	seenDNS := map[string]bool{}
	for _, d := range dns {
		if seenDNS[d] {
			res.Warnings = append(res.Warnings, "DNS "+d+" 重复出现")
			continue
		}
		seenDNS[d] = true
		uniqueDNS = append(uniqueDNS, d)
	}
	switch len(uniqueDNS) {
	case 0:
	case 1:
		res.DNS1 = uniqueDNS[0]
	default:
		res.DNS1 = uniqueDNS[0]
		res.DNS2 = uniqueDNS[1]
		if len(uniqueDNS) > 2 {
			res.ExtraDNS = append(res.ExtraDNS, uniqueDNS[2:]...)
		}
	}
}

func validatePasteResult(res *SmartPasteResult) {
	if res.IP != "" {
		if res.Mask != "" && model.ValidateMask(res.Mask) == nil {
			if prefix := model.MaskPrefix(res.Mask); prefix >= 0 {
				ip := net.ParseIP(res.IP)
				maskIP := net.ParseIP(res.Mask)
				if ip != nil && maskIP != nil {
					ip4, m4 := ip.To4(), maskIP.To4()
					if ip4 != nil && m4 != nil {
						network := make(net.IP, 4)
						broadcast := make(net.IP, 4)
						for i := 0; i < 4; i++ {
							network[i] = ip4[i] & m4[i]
							broadcast[i] = ip4[i] | ^m4[i]
						}
						if prefix <= 30 {
							if ip4.Equal(network) {
								res.Warnings = append(res.Warnings, fmt.Sprintf("IP %s 是该网段的网络地址（%s/%d）", res.IP, network.String(), prefix))
							}
							if ip4.Equal(broadcast) {
								res.Warnings = append(res.Warnings, fmt.Sprintf("IP %s 是该网段的广播地址（%s/%d）", res.IP, broadcast.String(), prefix))
							}
						} else if prefix >= 31 {
							res.Warnings = append(res.Warnings, fmt.Sprintf("前缀 /%d 为点对点或单主机网段，请确认掩码 %s", prefix, res.Mask))
						}
					}
				}
				if res.Gateway != "" {
					ip := net.ParseIP(res.IP).To4()
					maskIP := net.ParseIP(res.Mask).To4()
					gw := net.ParseIP(res.Gateway)
					if ip != nil && maskIP != nil && gw != nil && gw.To4() != nil {
						gw4 := gw.To4()
						same := true
						for i := 0; i < 4; i++ {
							if ip[i]&maskIP[i] != gw4[i]&maskIP[i] {
								same = false
								break
							}
						}
						if !same {
							res.Warnings = append(res.Warnings, fmt.Sprintf("默认网关 %s 不在 IP/掩码 %s/%s 所在网段", res.Gateway, res.IP, res.Mask))
						}
					}
				}
			}
		}
		// duplicate IPs
		seen := map[string]bool{res.IP: true}
		for _, extra := range res.ExtraIPs {
			if seen[extra.Value] {
				res.Warnings = append(res.Warnings, "地址 "+extra.Value+" 重复出现")
			}
			seen[extra.Value] = true
		}
	}
	for _, gw := range res.ExtraGateways {
		if gw.Value == res.Gateway {
			res.Warnings = append(res.Warnings, "网关 "+gw.Value+" 重复出现")
		}
	}
	// An explicit mask column overrides the CIDR mask when both were given:
	// table parsing already applied it when needed.
	if res.Mask != "" && model.ValidateMask(res.Mask) != nil {
		res.Errors = append(res.Errors, "子网掩码无效："+res.Mask)
	}
}
