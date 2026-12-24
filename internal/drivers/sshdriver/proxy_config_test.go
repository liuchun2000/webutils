package sshdriver

import (
	"testing"

	"github.com/liuchun2000/webutils/internal/netproxy"
)

func TestProxyConfig(t *testing.T) {
	nested := netproxy.Config{Type: "http", Host: "proxy.local", Port: 8080, Username: "u", Password: "p"}
	legacy := Config{ProxyType: "socks5h", ProxyHost: "old.local", ProxyPort: 1080, ProxyUsername: "ou", ProxyPassword: "op"}

	tests := []struct {
		name string
		cfg  Config
		want netproxy.Config
	}{
		{name: "nested takes precedence", cfg: Config{Proxy: nested, ProxyType: "socks5", ProxyHost: "ignored"}, want: nested},
		{name: "legacy flat fields", cfg: legacy, want: netproxy.Config{Type: "socks5h", Host: "old.local", Port: 1080, Username: "ou", Password: "op"}},
		{name: "legacy defaults to socks5h", cfg: Config{ProxyHost: "old.local", ProxyPort: 1080}, want: netproxy.Config{Type: "socks5h", Host: "old.local", Port: 1080}},
		{name: "empty", cfg: Config{}, want: netproxy.Config{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.cfg.proxyConfig()
			if got != tt.want {
				t.Fatalf("proxyConfig() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
