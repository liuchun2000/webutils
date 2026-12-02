package netproxy

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

)

func TestValidate(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		ok   bool
	}{
		{"empty is direct", Config{}, true},
		{"explicit direct", Config{Type: "direct"}, true},
		{"socks5h needs host", Config{Type: "socks5h"}, false},
		{"socks5h needs valid port", Config{Type: "socks5h", Host: "127.0.0.1", Port: 0}, false},
		{"socks5h ok", Config{Type: "socks5h", Host: "127.0.0.1", Port: 1080}, true},
		{"https proxy ok", Config{Type: "https", Host: "p", Port: 443}, true},
		{"unknown type", Config{Type: "ftp", Host: "p", Port: 21}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.ok && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

// socks5Server 是一个最小 SOCKS5 服务端，记录 CONNECT 请求的目标地址，
// 并按 expectUser/expectPass 校验用户名密码认证。
type socks5Server struct {
	listener   net.Listener
	targetChan chan string
	errChan    chan error
	expectUser string
	expectPass string
}

func startSocks5Server(t *testing.T, expectUser, expectPass string) *socks5Server {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &socks5Server{
		listener:   l,
		targetChan: make(chan string, 1),
		errChan:    make(chan error, 1),
		expectUser: expectUser,
		expectPass: expectPass,
	}
	go s.serve()
	return s
}

func (s *socks5Server) addr() string { return s.listener.Addr().String() }

func (s *socks5Server) serve() {
	c, err := s.listener.Accept()
	if err != nil {
		s.errChan <- err
		return
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))

	// greeting: VER, NMETHODS, METHODS...
	head := make([]byte, 2)
	if _, err = io.ReadFull(c, head); err != nil {
		s.errChan <- err
		return
	}
	methods := make([]byte, int(head[1]))
	if _, err = io.ReadFull(c, methods); err != nil {
		s.errChan <- err
		return
	}
	chosen := byte(0)
	if s.expectUser != "" {
		chosen = 2
	}
	if _, err = c.Write([]byte{5, chosen}); err != nil {
		s.errChan <- err
		return
	}
	if chosen == 2 {
		buf := make([]byte, 2)
		if _, err = io.ReadFull(c, buf); err != nil {
			s.errChan <- err
			return
		}
		u := make([]byte, int(buf[1]))
		if _, err = io.ReadFull(c, u); err != nil {
			s.errChan <- err
			return
		}
		if _, err = io.ReadFull(c, buf[:1]); err != nil {
			s.errChan <- err
			return
		}
		p := make([]byte, int(buf[0]))
		if _, err = io.ReadFull(c, p); err != nil {
			s.errChan <- err
			return
		}
		if string(u) != s.expectUser || string(p) != s.expectPass {
			s.errChan <- fmt.Errorf("auth mismatch")
			_, _ = c.Write([]byte{1, 1})
			return
		}
		if _, err = c.Write([]byte{1, 0}); err != nil {
			s.errChan <- err
			return
		}
	}

	// CONNECT request: VER CMD RSV ATYP ...
	req := make([]byte, 4)
	if _, err = io.ReadFull(c, req); err != nil {
		s.errChan <- err
		return
	}
	var host string
	switch req[3] {
	case 1:
		b := make([]byte, 4)
		if _, err = io.ReadFull(c, b); err != nil {
			s.errChan <- err
			return
		}
		host = net.IP(b).String()
	case 3:
		b := make([]byte, 1)
		if _, err = io.ReadFull(c, b); err != nil {
			s.errChan <- err
			return
		}
		name := make([]byte, int(b[0]))
		if _, err = io.ReadFull(c, name); err != nil {
			s.errChan <- err
			return
		}
		host = string(name)
	default:
		s.errChan <- fmt.Errorf("unexpected ATYP %d", req[3])
		return
	}
	port := make([]byte, 2)
	if _, err = io.ReadFull(c, port); err != nil {
		s.errChan <- err
		return
	}
	s.targetChan <- net.JoinHostPort(host, fmt.Sprintf("%d", int(port[0])<<8|int(port[1])))
	if _, err = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		s.errChan <- err
		return
	}
	s.errChan <- nil
}

func (s *socks5Server) close() { _ = s.listener.Close() }

func cfgFor(addr, typ, user, pass string) Config {
	// 允许传入 "host:port" 或完整 URL（httptest.Server.URL）。
	if strings.Contains(addr, "://") {
		if u, err := url.Parse(addr); err == nil {
			addr = u.Host
		}
	}
	h, p, _ := net.SplitHostPort(addr)
	var port int
	fmt.Sscanf(p, "%d", &port)
	return Config{Type: typ, Host: h, Port: port, Username: user, Password: pass}
}

func TestDialSOCKS5hSendsDomain(t *testing.T) {
	s := startSocks5Server(t, "", "")
	defer s.close()
	cfg := cfgFor(s.addr(), "socks5h", "", "")
	conn, err := cfg.DialContext(context.Background(), "tcp", "example.com:8080")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := <-s.errChan; err != nil {
		t.Fatal(err)
	}
	if got := <-s.targetChan; got != "example.com:8080" {
		t.Fatalf("target = %q, want example.com:8080", got)
	}
}

func TestDialSOCKS5WithAuth(t *testing.T) {
	s := startSocks5Server(t, "foo", "pass")
	defer s.close()
	cfg := cfgFor(s.addr(), "socks5h", "foo", "pass")
	conn, err := cfg.DialContext(context.Background(), "tcp", "10.0.0.1:22")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := <-s.errChan; err != nil {
		t.Fatal(err)
	}
	if got := <-s.targetChan; got != "10.0.0.1:22" {
		t.Fatalf("target = %q", got)
	}
}

func TestDialSOCKS5AuthFailure(t *testing.T) {
	s := startSocks5Server(t, "foo", "pass")
	defer s.close()
	cfg := cfgFor(s.addr(), "socks5h", "foo", "wrong")
	_, err := cfg.DialContext(context.Background(), "tcp", "10.0.0.1:22")
	if err == nil {
		t.Fatal("expected auth failure")
	}
}

func TestDialSOCKS5LocalResolve(t *testing.T) {
	s := startSocks5Server(t, "", "")
	defer s.close()
	cfg := cfgFor(s.addr(), "socks5", "", "")
	conn, err := cfg.DialContext(context.Background(), "tcp", "localhost:4321")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := <-s.errChan; err != nil {
		t.Fatal(err)
	}
	got := <-s.targetChan
	host, _, err := net.SplitHostPort(got)
	if err != nil {
		t.Fatal(err)
	}
	if net.ParseIP(host) == nil {
		t.Fatalf("target host = %q, want an IP", host)
	}
	if !strings.HasSuffix(got, ":4321") {
		t.Fatalf("target = %q, want port 4321", got)
	}
}

func TestDialHTTPConnect(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			t.Errorf("method = %s, want CONNECT", r.Method)
		}
		if r.Host != "example.com:443" {
			t.Errorf("CONNECT host = %s", r.Host)
		}
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte("u:p"))
		if got := r.Header.Get("Proxy-Authorization"); got != want {
			t.Errorf("auth = %q, want %q", got, want)
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("no hijacker")
			return
		}
		c, brw, err := hj.Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		_, _ = brw.WriteString("HTTP/1.1 200 Connection established\r\n\r\n")
		// 预写一个字节，验证 bufferedConn 不会丢失 CONNECT 响应后的预读数据。
		_, _ = brw.WriteString("X")
		_ = brw.Flush()
		buf := make([]byte, 1)
		if _, err := c.Read(buf); err != nil {
			return
		}
		_, _ = c.Write(buf)
	}))
	defer proxy.Close()
	cfg := cfgFor(proxy.URL, "http", "u", "p")
	conn, err := cfg.DialContext(context.Background(), "tcp", "example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	buf := make([]byte, 1)
	if _, err = io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "X" {
		t.Fatalf("pre-read byte lost: %q", string(buf))
	}
}

func TestDialHTTPConnectRejected(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	cfg := cfgFor(proxy.URL, "http", "", "")
	_, err := cfg.DialContext(context.Background(), "tcp", "example.com:443")
	if err == nil || !strings.Contains(err.Error(), "407") {
		t.Fatalf("want 407 error, got %v", err)
	}
}

func TestDialDirect(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err == nil {
			defer c.Close()
			_, _ = c.Write([]byte("ok"))
		}
	}()
	cfg := Config{}
	conn, err := cfg.DialContext(context.Background(), "tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	buf := make([]byte, 2)
	if _, err = io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "ok" {
		t.Fatalf("got %q", string(buf))
	}
}

func TestValidateRejectsUnsafeChars(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
	}{
		{"host CRLF injection", Config{Type: "http", Host: "127.0.0.1\r\nX-Injected: 1", Port: 8080}},
		{"host NUL", Config{Type: "http", Host: "127.0.0.1\x00x", Port: 8080}},
		{"host space breaks request line", Config{Type: "http", Host: "my proxy", Port: 8080}},
		{"username CRLF", Config{Type: "socks5h", Host: "127.0.0.1", Port: 1080, Username: "u\r\nX: 1"}},
		{"password NUL", Config{Type: "socks5h", Host: "127.0.0.1", Port: 1080, Password: "p\x00x"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.cfg.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	// 密码里的空格等可见字符是合法的（CONNECT 里会 base64 编码）。
	ok := Config{Type: "http", Host: "proxy.example.com", Port: 8080, Username: "u", Password: "p@ss w0rd!"}
	if err := ok.Validate(); err != nil {
		t.Fatalf("legitimate credentials rejected: %v", err)
	}
}

func TestDialContextRejectsUnsafeTarget(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	received := make(chan struct{}, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		buf := make([]byte, 1)
		if _, err := c.Read(buf); err == nil {
			received <- struct{}{}
		}
	}()
	cfg := cfgFor(l.Addr().String(), "http", "", "")
	_, err = cfg.DialContext(context.Background(), "tcp", "example.com\r\nX-Injected: PWNED:443")
	if err == nil || !strings.Contains(err.Error(), "invalid characters in target address") {
		t.Fatalf("want unsafe-target error, got %v", err)
	}
	select {
	case <-received:
		t.Fatal("proxy received a CONNECT request despite unsafe target")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestHTTPConnectHonorsTimeout(t *testing.T) {
	// 静默代理：收下 CONNECT 请求但不回响应，握手必须被 timeout 打断。
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 1024)
		_, _ = c.Read(buf)
		_, _ = c.Read(buf) // 保持沉默，直到对端关闭
	}()
	cfg := cfgFor(l.Addr().String(), "http", "", "")
	cfg.Timeout = 150 * time.Millisecond
	t0 := time.Now()
	_, err = cfg.DialContext(context.Background(), "tcp", "example.com:443")
	elapsed := time.Since(t0)
	if err == nil {
		t.Fatal("expected CONNECT handshake timeout")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("timeout not honored: took %v (would be ~10s before the fix)", elapsed)
	}
}

func TestEffectiveTimeout(t *testing.T) {
	ctx := context.Background()
	if got := (Config{}).effectiveTimeout(ctx); got != defaultTimeout {
		t.Fatalf("default = %v, want %v", got, defaultTimeout)
	}
	if got := (Config{Timeout: 2 * time.Second}).effectiveTimeout(ctx); got != 2*time.Second {
		t.Fatalf("explicit timeout = %v, want 2s", got)
	}
	short, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	if got := (Config{Timeout: 5 * time.Second}).effectiveTimeout(short); got <= 0 || got > 400*time.Millisecond {
		t.Fatalf("ctx deadline should shorten timeout, got %v", got)
	}
	if got := (Config{}).effectiveTimeout(short); got <= 0 || got > 400*time.Millisecond {
		t.Fatalf("ctx deadline should shorten default timeout, got %v", got)
	}
}

func TestHTTPTransportAndWebsocketDialer(t *testing.T) {
	proxy := "127.0.0.1:1080"
	h, p, _ := net.SplitHostPort(proxy)
	var port int
	fmt.Sscanf(p, "%d", &port)
	cfg := Config{Type: "socks5h", Host: h, Port: port}

	tr, err := HTTPTransport(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Proxy != nil || tr.DialContext == nil {
		t.Fatal("explicit proxy not applied to transport")
	}
	trDefault, err := HTTPTransport(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if trDefault.Proxy == nil {
		t.Fatal("default transport lost ProxyFromEnvironment")
	}

	d, err := WebsocketDialer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if d.Proxy != nil || d.NetDialContext == nil {
		t.Fatal("explicit proxy not applied to websocket dialer")
	}
	dDefault, err := WebsocketDialer(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if dDefault.Proxy == nil {
		t.Fatal("default websocket dialer lost ProxyFromEnvironment")
	}
}
