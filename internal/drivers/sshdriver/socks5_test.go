package sshdriver

import "testing"

func TestProxyConfigMapping(t *testing.T) {
	cases := []struct {
		name     string
		cfg      Config
		wantType string
		wantHost string
		wantPort int
	}{
		{
			name:     "legacy fields default to socks5h",
			cfg:      Config{ProxyHost: "127.0.0.1", ProxyPort: 1080},
			wantType: "socks5h",
			wantHost: "127.0.0.1",
			wantPort: 1080,
		},
		{
			name:     "explicit type wins",
			cfg:      Config{ProxyType: "http", ProxyHost: "proxy", ProxyPort: 8080},
			wantType: "http",
			wantHost: "proxy",
			wantPort: 8080,
		},
		{
			name:     "no proxy stays empty type",
			cfg:      Config{},
			wantType: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.cfg.proxyConfig()
			if got.Type != tc.wantType || got.Host != tc.wantHost || got.Port != tc.wantPort {
				t.Fatalf("proxyConfig() = %+v, want type=%q host=%q port=%d", got, tc.wantType, tc.wantHost, tc.wantPort)
			}
		})
	}
}
