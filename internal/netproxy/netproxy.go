// Package netproxy 为各协议驱动提供统一的代理拨号入口。
//
// 支持的类型：
//   - "" / direct：直连
//   - socks5h：域名原样交给 SOCKS5 代理解析（默认推荐）
//   - socks5：本地解析域名后再交给 SOCKS5 代理
//   - http / https：HTTP CONNECT 隧道（https 表示与代理之间也走 TLS）
//
// 未配置代理时，HTTP 与 WebSocket 的构造辅助会保留各自库默认的
// ProxyFromEnvironment 行为，避免破坏依赖系统代理环境变量的既有用法。
package netproxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/net/proxy"
)

// Config 是代理配置，通常嵌在各驱动的 Config 中（JSON 字段 proxy）。
type Config struct {
	Type     string `json:"type,omitempty"`     // ""|direct|socks5|socks5h|http|https
	Host     string `json:"host,omitempty"`     // 代理主机
	Port     int    `json:"port,omitempty"`     // 代理端口
	Username string `json:"username,omitempty"` // 代理用户名（可选）
	Password string `json:"password,omitempty"` // 代理密码（可选）
}

// Enabled 报告是否配置了显式代理。
func (c Config) Enabled() bool {
	return normalizeType(c.Type) != "direct" && c.Host != ""
}

func normalizeType(t string) string {
	t = strings.ToLower(strings.TrimSpace(t))
	if t == "" {
		return "direct"
	}
	return t
}

// Validate 校验代理配置；未配置代理时返回 nil。
func (c Config) Validate() error {
	typ := normalizeType(c.Type)
	if typ == "direct" {
		return nil
	}
	switch typ {
	case "socks5", "socks5h", "http", "https":
	default:
		return fmt.Errorf("netproxy: unsupported proxy type %q", c.Type)
	}
	if strings.TrimSpace(c.Host) == "" {
		return fmt.Errorf("netproxy: proxy host is required")
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("netproxy: invalid proxy port %d", c.Port)
	}
	return nil
}

func (c Config) proxyAddr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// DialContext 通过配置的代理建立到 addr 的连接。network 当前只支持 tcp。
// 返回的 net.Conn 已完成代理握手，尚未做目标侧 TLS（由上层 http/wss/mqtts 驱动完成）。
func (c Config) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(network, "tcp") {
		return nil, fmt.Errorf("netproxy: unsupported network %q", network)
	}
	switch normalizeType(c.Type) {
	case "direct":
		return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, addr)
	case "socks5", "socks5h":
		return c.dialSOCKS5(ctx, addr, normalizeType(c.Type) == "socks5")
	case "http", "https":
		return c.dialHTTPConnect(ctx, addr, normalizeType(c.Type) == "https")
	default:
		return nil, fmt.Errorf("netproxy: unsupported proxy type %q", c.Type)
	}
}

func (c Config) dialSOCKS5(ctx context.Context, target string, localResolve bool) (net.Conn, error) {
	var auth *proxy.Auth
	if c.Username != "" {
		auth = &proxy.Auth{User: c.Username, Password: c.Password}
	}
	d, err := proxy.SOCKS5("tcp", c.proxyAddr(), auth, &net.Dialer{Timeout: 10 * time.Second})
	if err != nil {
		return nil, err
	}
	if localResolve {
		target, err = resolveLocal(target)
		if err != nil {
			return nil, err
		}
	}
	cd, ok := d.(proxy.ContextDialer)
	if !ok {
		return nil, fmt.Errorf("netproxy: socks5 dialer has no context support")
	}
	return cd.DialContext(ctx, "tcp", target)
}

// resolveLocal 把 host:port 中的域名本地解析为 IP:port；已是 IP 则原样返回。
func resolveLocal(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if net.ParseIP(host) != nil {
		return addr, nil
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return "", fmt.Errorf("netproxy: resolve %s locally: %w", host, err)
	}
	if len(ips) == 0 {
		return "", fmt.Errorf("netproxy: no address for %s", host)
	}
	return net.JoinHostPort(ips[0].String(), port), nil
}

func (c Config) dialHTTPConnect(ctx context.Context, target string, tlsToProxy bool) (net.Conn, error) {
	proxyAddr := c.proxyAddr()
	var raw net.Conn
	var err error
	if tlsToProxy {
		d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second}, Config: &tls.Config{ServerName: c.Host}}
		raw, err = d.DialContext(ctx, "tcp", proxyAddr)
	} else {
		raw, err = (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", proxyAddr)
	}
	if err != nil {
		return nil, err
	}
	failed := true
	defer func() {
		if failed {
			_ = raw.Close()
		}
	}()

	_ = raw.SetDeadline(time.Now().Add(10 * time.Second))
	var b strings.Builder
	fmt.Fprintf(&b, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n", target, target)
	if c.Username != "" {
		cred := base64.StdEncoding.EncodeToString([]byte(c.Username + ":" + c.Password))
		fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", cred)
	}
	b.WriteString("Connection: keep-alive\r\n\r\n")
	if _, err = io.WriteString(raw, b.String()); err != nil {
		return nil, err
	}
	br := bufio.NewReader(raw)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("netproxy: proxy CONNECT failed: %s", resp.Status)
	}
	_ = raw.SetDeadline(time.Time{})
	failed = false
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: raw, r: br}, nil
	}
	return raw, nil
}

// bufferedConn 保证 CONNECT 响应里被 bufio 预读的字节不会丢失。
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// HTTPTransport 返回配置了代理的 http.Transport。
// 未配置代理时保留 http.DefaultTransport 的默认行为（含环境变量代理）。
func HTTPTransport(c Config) (*http.Transport, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if !c.Enabled() {
		return tr, nil
	}
	tr.Proxy = nil
	tr.DialContext = c.DialContext
	return tr, nil
}

// WebsocketDialer 返回配置了代理的 websocket.Dialer。
// 未配置代理时保留 websocket.DefaultDialer 的默认行为（含环境变量代理）。
func WebsocketDialer(c Config) (*websocket.Dialer, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	d := *websocket.DefaultDialer
	if !c.Enabled() {
		return &d, nil
	}
	d.Proxy = nil
	d.NetDialContext = c.DialContext
	return &d, nil
}
