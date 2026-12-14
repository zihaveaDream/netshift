//go:build windows

package sysnet

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

type fakeWinINetKey struct {
	ints map[string]fakeRegInt
	strs map[string]fakeRegStr
}

type fakeRegInt struct {
	val uint64
	err error
}
type fakeRegStr struct {
	val string
	err error
}

func (f fakeWinINetKey) GetIntegerValue(name string) (uint64, uint32, error) {
	if v, ok := f.ints[name]; ok {
		if v.err != nil {
			return 0, 0, v.err
		}
		return v.val, 4, nil
	}
	return 0, 0, registry.ErrNotExist
}

func (f fakeWinINetKey) GetStringValue(name string) (string, uint32, error) {
	if v, ok := f.strs[name]; ok {
		if v.err != nil {
			return "", 0, v.err
		}
		return v.val, uint32(len(v.val) * 2), nil
	}
	return "", 0, registry.ErrNotExist
}

func (fakeWinINetKey) Close() error { return nil }

func withWinINetKey(t *testing.T, key winINetKeyReader, err error) {
	t.Helper()
	old := openWinINetKey
	t.Cleanup(func() { openWinINetKey = old })
	openWinINetKey = func() (winINetKeyReader, error) { return key, err }
}

func TestReadWinINetEndpointMissingFieldsAreEmptyButErrorsAreReported(t *testing.T) {
	// All four values missing: a fresh profile has disabled/no proxy, not an error.
	withWinINetKey(t, fakeWinINetKey{}, nil)
	ep, err := readWinINetEndpoint()
	if err != nil || ep != (ProxyEndpoint{}) {
		t.Fatalf("all-missing endpoint = %+v, %v", ep, err)
	}

	// Missing individual fields are okay while present fields are read.
	withWinINetKey(t, fakeWinINetKey{
		ints: map[string]fakeRegInt{"ProxyEnable": {val: 1}},
		strs: map[string]fakeRegStr{"ProxyServer": {val: "127.0.0.1:7890"}},
	}, nil)
	ep, err = readWinINetEndpoint()
	if err != nil || !ep.Enabled || ep.Server != "127.0.0.1:7890" || ep.Override != "" || ep.PAC != "" {
		t.Errorf("partial missing endpoint = %+v, %v", ep, err)
	}

	// A non-missing read error must not be interpreted as an empty value.
	accessErr := errors.New("模拟读取拒绝")
	cases := []struct {
		name string
		key  fakeWinINetKey
		bad  string
	}{
		{"ProxyEnable", fakeWinINetKey{ints: map[string]fakeRegInt{"ProxyEnable": {err: accessErr}}}, "ProxyEnable"},
		{"ProxyServer", fakeWinINetKey{strs: map[string]fakeRegStr{"ProxyServer": {err: accessErr}}}, "ProxyServer"},
		{"ProxyOverride", fakeWinINetKey{strs: map[string]fakeRegStr{"ProxyOverride": {err: accessErr}}}, "ProxyOverride"},
		{"AutoConfigURL", fakeWinINetKey{strs: map[string]fakeRegStr{"AutoConfigURL": {err: accessErr}}}, "AutoConfigURL"},
	}
	for _, tc := range cases {
		withWinINetKey(t, tc.key, nil)
		ep, err := readWinINetEndpoint()
		if err == nil || !strings.Contains(err.Error(), tc.bad) || !strings.Contains(err.Error(), "模拟读取拒绝") {
			t.Errorf("%s error = %+v, %v", tc.name, ep, err)
		}
	}
	// Opening the key itself failing is also an error, never an empty config.
	withWinINetKey(t, nil, accessErr)
	if _, err := readWinINetEndpoint(); err == nil || !strings.Contains(err.Error(), "模拟读取拒绝") {
		t.Errorf("open-key error = %v", err)
	}
}
