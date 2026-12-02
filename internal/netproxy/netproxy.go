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

// defaultTimeout 是未指定 Timeout 时的拨号 / 代理握手超时。
const defaultTimeout = 10 * time.Second

// Config 是代理配置，通常嵌在各驱动的 Config 中（JSON 字段 proxy）。
type Config struct {
	Type     string `json:"type,omitempty"`     // ""|direct|socks5|socks5h|http|https
	Host     string `json:"host,omitempty"`     // 代理主机
	Port     int    `json:"port,omitempty"`     // 代理端口
	Username string `json:"username,omitempty"` // 代理用户名（可选）
	Password string `json:"password,omitempty"` // 代理密码（可选）

	// Timeout 覆盖内部拨号与代理握手超时；<=0 时使用 defaultTimeout。
	// 不参与 JSON 序列化，由调用方（如 tcpdriver）按请求参数设置，
	// 避免所有协议都被写死成 defaultTimeout。
	Timeout time.Duration `json:"-"`
}

// effectiveTimeout 取「配置超时」与「调用方 ctx 剩余时间」中更短的一个，
// 保证调用方设了更紧的 deadline 时不会被内部超时拖长。
func (c Config) effectiveTimeout(ctx context.Context) time.Duration {
	t := defaultTimeout
	if c.Timeout > 0 {
		t = c.Timeout
	}
	if dl, ok := ctx.Deadline(); ok {
		if d := time.Until(dl); d > 0 && d < t {
			return d
		}
	}
	return t
}

// hasControlChars 报告字符串是否含 ASCII 控制字符或 DEL（含 CR/LF/NUL）。
// 凭据在 CONNECT 里会被 base64 编码、在 SOCKS5 里是长度前缀二进制，本身不会
// 注入，但仍拒绝控制字符作为防御性约束（密码里的空格等可见字符是允许的）。
func hasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if b := s[i]; b < 0x20 || b == 0x7f {
			return true
		}
	}
	return false
}

// hasUnsafeAddrChars 在控制字符之外还拒绝空格：主机/目标地址会原样进入
// CONNECT 请求行与 TLS SNI，空格会破坏请求行结构，CRLF 可注入额外 HTTP 头。
func hasUnsafeAddrChars(s string) bool {
	return hasControlChars(s) || strings.ContainsRune(s, ' ')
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
	if hasUnsafeAddrChars(c.Host) {
		return fmt.Errorf("netproxy: invalid characters in proxy host")
	}
	if hasControlChars(c.Username) {
		return fmt.Errorf("netproxy: invalid characters in proxy username")
	}
	if hasControlChars(c.Password) {
		return fmt.Errorf("netproxy: invalid characters in proxy password")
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
	// addr 会原样进入 CONNECT 请求行（或 SOCKS5 地址字段），必须在此拒绝
	// CR/LF 等控制字符，否则调用方传入的目标主机名可注入额外 HTTP 头。
	if hasUnsafeAddrChars(addr) {
		return nil, fmt.Errorf("netproxy: invalid characters in target address")
	}
	if !strings.HasPrefix(network, "tcp") {
		return nil, fmt.Errorf("netproxy: unsupported network %q", network)
	}
	timeout := c.effectiveTimeout(ctx)
	switch normalizeType(c.Type) {
	case "direct":
		return (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, addr)
	case "socks5", "socks5h":
		return c.dialSOCKS5(ctx, addr, timeout, normalizeType(c.Type) == "socks5")
	case "http", "https":
		return c.dialHTTPConnect(ctx, addr, timeout, normalizeType(c.Type) == "https")
	default:
		return nil, fmt.Errorf("netproxy: unsupported proxy type %q", c.Type)
	}
}

func (c Config) dialSOCKS5(ctx context.Context, target string, timeout time.Duration, localResolve bool) (net.Conn, error) {
	var auth *proxy.Auth
	if c.Username != "" {
		auth = &proxy.Auth{User: c.Username, Password: c.Password}
	}
	d, err := proxy.SOCKS5("tcp", c.proxyAddr(), auth, &net.Dialer{Timeout: timeout})
	if err != nil {
		return nil, err
	}
	if localResolve {
		target, err = resolveLocal(ctx, target, timeout)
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
// 解析受 ctx 与 timeout 约束，避免 DNS 挂起时整个拨号失去超时保护。
func resolveLocal(ctx context.Context, addr string, timeout time.Duration) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if net.ParseIP(host) != nil {
		return addr, nil
	}
	resolveCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(resolveCtx, host)
	if err != nil {
		return "", fmt.Errorf("netproxy: resolve %s locally: %w", host, err)
	}
	if len(addrs) == 0 {
		return "", fmt.Errorf("netproxy: no address for %s", host)
	}
	// 优先 IPv4，保持与旧 net.LookupIP 行为一致（部分 SOCKS5 服务端只认 ATYP=IPv4）。
	pick := addrs[0].IP
	for _, a := range addrs {
		if v := a.IP.To4(); v != nil {
			pick = v
			break
		}
	}
	return net.JoinHostPort(pick.String(), port), nil
}

func (c Config) dialHTTPConnect(ctx context.Context, target string, timeout time.Duration, tlsToProxy bool) (net.Conn, error) {
	proxyAddr := c.proxyAddr()
	var raw net.Conn
	var err error
	if tlsToProxy {
		d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: timeout}, Config: &tls.Config{ServerName: c.Host}}
		raw, err = d.DialContext(ctx, "tcp", proxyAddr)
	} else {
		raw, err = (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", proxyAddr)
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

	// 握手（含等待 CONNECT 响应）同样受调用方超时约束；成功后必须清掉 deadline，
	// 否则会把这个短超时带到后续的长连接上。
	_ = raw.SetDeadline(time.Now().Add(timeout))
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
