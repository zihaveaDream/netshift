//go:build !windows

package netcfg

func readLocalDNSSuffixPlatform(key string) LocalReadResult {
	return LocalReadResult{Status: LocalReadUnsupported, Detail: "仅在 Windows 上读取本机接口 DNS 后缀"}
}

func readLocalWiFiNamePlatform(key string) LocalReadResult {
	return LocalReadResult{Status: LocalReadUnsupported, Detail: "仅在 Windows 上读取当前 Wi-Fi 连接名称"}
}
