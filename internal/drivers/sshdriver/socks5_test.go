package sshdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/liuchun2000/webutils/internal/session"
)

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

func TestOpenTightensLongCreateContextWithDialTimeout(t *testing.T) {
	old := dialTimeout
	dialTimeout = 150 * time.Millisecond
	t.Cleanup(func() { dialTimeout = old })

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(io.Discard, c) // 静默 SOCKS5 代理
			}()
		}
	}()
	h, p, _ := net.SplitHostPort(l.Addr().String())
	var port int
	fmt.Sscanf(p, "%d", &port)

	// 模拟网关 session.create 的长 ctx（实际 120s）。若驱动没有把
	// dialTimeout 写进 Config.Timeout，effectiveTimeout 会采用这个 3s
	// deadline，拨号不会被收紧。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cfg := fmt.Sprintf(`{"host":"example.com","port":22,"username":"u","password":"p","hostKeyFingerprint":"SHA256:dummy","proxyHost":%q,"proxyPort":%d}`, h, port)
	t0 := time.Now()
	_, openErr := New().Open(ctx, "ssh-timeout-test", json.RawMessage(cfg), func(session.Event) {})
	if openErr == nil {
		t.Fatal("expected dial failure against silent proxy")
	}
	if elapsed := time.Since(t0); elapsed > time.Second {
		t.Fatalf("dialTimeout not applied: took %v (would follow the 3s ctx)", elapsed)
	}
}
