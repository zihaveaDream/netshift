//go:build windows

package sysnet

import (
	"fmt"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procWideCharToMultiByte = windows.NewLazySystemDLL("kernel32.dll").NewProc("WideCharToMultiByte")
	procMultiByteToWideChar = windows.NewLazySystemDLL("kernel32.dll").NewProc("MultiByteToWideChar")
)

// encodeANSIText encodes an edited/new hosts line to GBK/CP936, the ANSI code
// page of the Chinese Windows hosts files this app supports. It round-trips
// through the same code page and refuses characters that would be replaced,
// so an edited line never silently corrupts a legacy hosts file.
func encodeANSIText(s string) ([]byte, error) {
	if s == "" {
		return nil, nil
	}
	ascii := true
	for _, r := range s {
		if r > 0x7F {
			ascii = false
			break
		}
	}
	if ascii {
		return []byte(s), nil
	}
	units := utf16.Encode([]rune(s))
	if len(units) == 0 {
		return nil, nil
	}
	n, _, _ := procWideCharToMultiByte.Call(936, 0,
		uintptr(unsafe.Pointer(&units[0])), uintptr(len(units)), 0, 0, 0, 0)
	if n == 0 {
		return nil, fmt.Errorf("无法按原 ANSI/GBK 编码保存 hosts 修改")
	}
	buf := make([]byte, n)
	ret, _, _ := procWideCharToMultiByte.Call(936, 0,
		uintptr(unsafe.Pointer(&units[0])), uintptr(len(units)),
		uintptr(unsafe.Pointer(&buf[0])), n, 0, 0)
	if ret == 0 {
		return nil, fmt.Errorf("无法按原 ANSI/GBK 编码保存 hosts 修改")
	}
	// Round-trip through CP936 to ensure no character was turned into '?' or
	// another substitution.
	wn, _, _ := procMultiByteToWideChar.Call(936, 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
	if wn == 0 {
		return nil, fmt.Errorf("无法核对原 ANSI/GBK 编码的 hosts 修改")
	}
	wide := make([]uint16, wn)
	ret, _, _ = procMultiByteToWideChar.Call(936, 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)),
		uintptr(unsafe.Pointer(&wide[0])), wn)
	if ret == 0 || string(utf16.Decode(wide)) != s {
		return nil, fmt.Errorf("当前修改包含原 ANSI/GBK 编码无法表示的字符，未保存")
	}
	return buf, nil
}
