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

// DefaultDialTimeout 是 session.create 阶段各驱动为代理拨号设置的默认上限。
// 网关给 session.create 的 ctx 带 120s deadline，而 effectiveTimeout 会优先采用
// 更长的 ctx 剩余时间；若驱动不显式收紧，静默代理会让用户转圈两分钟。
// 各驱动在 Open 时把它写入 Config.Timeout，把 120s 收紧到 10s。
const DefaultDialTimeout = 10 * time.Second

// defaultTimeout 是未指定 Timeout 且调用方 ctx 无 deadline 时的拨号 / 握手超时。
const defaultTimeout = DefaultDialTimeout

// Config 是代理配置，通常嵌在各驱动的 Config 中（JSON 字段 proxy）。
type Config struct {
	Type     string `json:"type,omitempty"`     // ""|direct|socks5|socks5h|http|https
	Host     string `json:"host,omitempty"`     // 代理主机
	Port     int    `json:"port,omitempty"`     // 代理端口
	Username string `json:"username,omitempty"` // 代理用户名（可选）
	Password string `json:"password,omitempty"` // 代理密码（可选）

	// Timeout 覆盖内部拨号与代理握手超时；<=0 时回落到调用方 ctx 的 deadline
	// 或 defaultTimeout。不参与 JSON 序列化，由调用方（tcpdriver 的 timeoutMs、
	// ws/ssh/mqtt 的拨号上限）按请求设置，避免所有协议都被写死成 defaultTimeout。
	Timeout time.Duration `json:"-"`
}

// dialTimeoutKey 用于在 http.Transport 的 DialContext 里传递每次请求的超时。
// Go 1.21+ 的 Transport 用 context.WithoutCancel(req.Context()) 派生拨号 ctx，
// 它保留 value 但丢弃 deadline 与取消：netproxy 无法从 ctx.Deadline() 读到
// timeoutMs，必须由驱动通过 WithDialTimeout 显式写入，否则会回落到 10s 默认值，
// 把用户设置的大 timeoutMs 截断。
type dialTimeoutKey struct{}

// WithDialTimeout 把本次请求的拨号 / 代理握手超时写入 ctx，供 HTTPTransport
// 的 DialContext 读取。d<=0 时不设置（沿用 Config.Timeout 或默认上限）。
func WithDialTimeout(ctx context.Context, d time.Duration) context.Context {
	if d <= 0 {
		return ctx
	}
	return context.WithValue(ctx, dialTimeoutKey{}, d)
}

func dialTimeoutFromContext(ctx context.Context) time.Duration {
	d, _ := ctx.Value(dialTimeoutKey{}).(time.Duration)
	return d
}

// effectiveTimeout 决定本次拨号与代理握手允许的最长时间。
//
// 优先级：调用方 ctx 的剩余时间（httpdriver 把 timeoutMs 放进 request ctx，
// 可达 1 小时）> Config.Timeout（驱动显式设置的拨号上限）> defaultTimeout。
// 早期实现先以 defaultTimeout 为基准再取较小值，会把 ctx 里更长的 deadline
// 砍成 10s，导致 HTTP 的大 timeoutMs 失效；这里改成「谁更紧谁生效」，但只在
// 更紧的一方确实存在时才收紧。
func (c Config) effectiveTimeout(ctx context.Context) time.Duration {
	if dl, ok := ctx.Deadline(); ok {
		if d := time.Until(dl); d > 0 {
			if c.Timeout > 0 && c.Timeout < d {
				return c.Timeout
			}
			return d
		}
		return time.Millisecond // deadline 已过，交给下游立即报 ctx 错误
	}
	if c.Timeout > 0 {
		return c.Timeout
	}
	return defaultTimeout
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
	// 统一派生带 deadline 的 ctx 贯穿三条路径。x/net 的 SOCKS5 实现只在
	// ctx.Deadline() 存在时才给握手 conn 设 deadline，且 ctx == Background 时
	// 连 ctx.Done 监听 goroutine 都不启动——静默代理会让 greeting/认证/CONNECT
	// reply 永久挂起并泄漏连接。派生后既保证握手有 deadline，也让取消能打断读写。
	// connect 成功后库会清掉 deadline 并结束监听 goroutine，故 defer cancel 不会
	// 影响已建立的长连接。
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	switch normalizeType(c.Type) {
	case "direct":
		return (&net.Dialer{Timeout: timeout}).DialContext(dialCtx, network, addr)
	case "socks5", "socks5h":
		return c.dialSOCKS5(dialCtx, addr, timeout, normalizeType(c.Type) == "socks5")
	case "http", "https":
		return c.dialHTTPConnect(dialCtx, addr, timeout, normalizeType(c.Type) == "https")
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
	// ctx 必须是 DialContext 派生的 dialCtx（带 Deadline 且 != Background）：
	// socks 库据此给握手 conn 设 deadline，并启动 ctx.Done 监听 goroutine 在
	// 取消时强制打断读写；成功后库会清 deadline 并结束监听，长连接不受影响。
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
	// http.ReadResponse 不响应 ctx 取消，把 ctx 取消/超时桥接到关闭连接。
	// defer stop 保证握手成功返回后 DialContext 里的 cancel 不会关掉长连接。
	stopCancel := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stopCancel()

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
	// deadline 与 ctx deadline 可能同时到期：确认 ctx 仍有效，避免把一条已被
	// 取消桥接关闭的连接当成成功返回。
	if err := ctx.Err(); err != nil {
		return nil, err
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
	// Transport 传给 DialContext 的 ctx 由 WithoutCancel 派生，没有 deadline；
	// 从 ctx value 读取 httpdriver 写入的 timeoutMs 覆盖 Config.Timeout。
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		cfg := c
		if d := dialTimeoutFromContext(ctx); d > 0 {
			cfg.Timeout = d
		}
		return cfg.DialContext(ctx, network, addr)
	}
	// DefaultTransport 的 TLSHandshakeTimeout 是 10s，会把用户设置的更大
	// timeoutMs 截断：经 CONNECT 隧道连 https 目标时，TLS 握手发生在
	// DialContext 返回之后，不受代理拨号超时控制。置 0 让每次请求的 ctx
	// （httpdriver 已把 timeoutMs 放进 request ctx）统一约束整条链路。
	tr.TLSHandshakeTimeout = 0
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
	// 拨号之外还有 WS 协议握手（等待 101 响应），默认 45s 会让「代理通了但目标
	// 静默」继续转圈；与拨号共用同一个上限，未显式配置时保持库默认值。
	if c.Timeout > 0 {
		d.HandshakeTimeout = c.Timeout
	}
	return &d, nil
}
