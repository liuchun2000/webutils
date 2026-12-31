package sshdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/liuchun2000/webutils/internal/netproxy"
	"github.com/liuchun2000/webutils/internal/session"
	"golang.org/x/crypto/ssh"
)

type Driver struct{}

func New() *Driver             { return &Driver{} }
func (d *Driver) Name() string { return "ssh" }

func (d *Driver) Describe() session.Description {
	return session.Description{
		Name: "ssh", Label: "SSH 终端", SupportsProxy: true,
		Config: []session.ConfigField{
			{Name: "host", Type: "string", Required: true},
			{Name: "port", Type: "number", Required: true, Default: 22},
			{Name: "username", Type: "string", Required: true},
			{Name: "authMethod", Type: "string", Enum: []string{"password", "privateKey", "agent"}, Default: "password"},
			{Name: "password", Type: "string"},
			{Name: "privateKey", Type: "string"},
			{Name: "privateKeyPassphrase", Type: "string"},
			{Name: "hostKeyFingerprint", Type: "string"},
			session.ProxyConfigFields(),
			{Name: "proxyType", Type: "string", Enum: []string{"", "direct", "socks5", "socks5h", "http", "https"}},
			{Name: "proxyHost", Type: "string"},
			{Name: "proxyPort", Type: "number"},
			{Name: "proxyUsername", Type: "string"},
			{Name: "proxyPassword", Type: "string"},
		},
	}
}

// dialTimeout 是 session.create 阶段代理拨号的上限（SSH 协议握手另有 10s）。
// 网关 ctx 有 120s deadline，不显式收紧会让静默 SOCKS5 代理挂到两分钟。
// 声明为变量便于单测注入更短的值；生产使用 netproxy.DefaultDialTimeout。
var dialTimeout = netproxy.DefaultDialTimeout

type Config struct {
	Host                 string          `json:"host"`
	Port                 int             `json:"port"`
	Username             string          `json:"username"`
	AuthMethod           string          `json:"authMethod"` // password（缺省）、privateKey 或 agent
	Password             string          `json:"password"`
	PrivateKey           string          `json:"privateKey"`
	PrivateKeyPassphrase string          `json:"privateKeyPassphrase"`
	HostKeyFingerprint   string          `json:"hostKeyFingerprint"`
	Proxy                netproxy.Config `json:"proxy"`
	// 扁平代理字段与嵌套 proxy 等价；proxy 字段非空时优先使用嵌套配置。
	ProxyType     string `json:"proxyType"`
	ProxyHost     string `json:"proxyHost"`
	ProxyPort     int    `json:"proxyPort"`
	ProxyUsername string `json:"proxyUsername"`
	ProxyPassword string `json:"proxyPassword"`
}

func (c Config) proxyConfig() netproxy.Config {
	if c.Proxy.Type != "" || c.Proxy.Host != "" || c.Proxy.Port != 0 {
		return c.Proxy
	}
	typ := c.ProxyType
	if typ == "" && c.ProxyHost != "" {
		typ = "socks5h" // 仅填写代理主机时默认按 SOCKS5（代理解析域名）处理
	}
	return netproxy.Config{
		Type:     typ,
		Host:     c.ProxyHost,
		Port:     c.ProxyPort,
		Username: c.ProxyUsername,
		Password: c.ProxyPassword,
	}
}

func (d *Driver) Open(ctx context.Context, id string, raw json.RawMessage, emit session.EventHandler) (session.Session, error) {
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	if cfg.Host == "" || cfg.Username == "" || cfg.Port < 1 || cfg.Port > 65535 {
		return nil, fmt.Errorf("host, port and username are required")
	}
	// 认证参数在拨号前校验，密码为空等配置错误无需等待代理/主机连接超时。
	auth, closeAuth, err := buildAuth(cfg)
	if err != nil {
		return nil, err
	}
	defer closeAuth()
	target := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	proxyCfg := cfg.proxyConfig()
	if err := proxyCfg.Validate(); err != nil {
		return nil, err
	}
	// 把网关 120s 的 session.create ctx 收紧到拨号上限；SOCKS5 的
	// greeting/认证/CONNECT reply 阶段由 DialContext 派生的 dialCtx 约束。
	proxyCfg.Timeout = dialTimeout
	conn, err := proxyCfg.DialContext(ctx, "tcp", target)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, target, &ssh.ClientConfig{User: cfg.Username, Auth: []ssh.AuthMethod{auth}, HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		return VerifyHostKey(cfg.Host, cfg.Port, cfg.HostKeyFingerprint, key)
	}, Timeout: 10 * time.Second})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	client := ssh.NewClient(sshConn, chans, reqs)
	ch, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	stdin, err := ch.StdinPipe()
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	stdout, err := ch.StdoutPipe()
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	stderr, err := ch.StderrPipe()
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	if err = ch.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}); err != nil {
		_ = client.Close()
		return nil, err
	}
	if err = ch.Shell(); err != nil {
		_ = client.Close()
		return nil, err
	}
	s := &Session{id: id, client: client, ch: ch, stdin: stdin, emit: emit, done: make(chan struct{})}
	go s.readPipe(stdout)
	go s.readPipe(stderr)
	return s, nil
}

type Session struct {
	id        string
	client    *ssh.Client
	ch        *ssh.Session
	stdin     io.WriteCloser
	emit      session.EventHandler
	done      chan struct{}
	once      sync.Once // Close 幂等
	closeOnce sync.Once // 被动断开的 close 事件只上报一次
	writeMu   sync.Mutex
}

func (s *Session) ID() string     { return s.id }
func (s *Session) Driver() string { return "ssh" }
func (s *Session) Send(_ context.Context, raw json.RawMessage) error {
	var p struct {
		Type  string `json:"type"`
		Input string `json:"input"`
		Cols  int    `json:"cols"`
		Rows  int    `json:"rows"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if p.Type == "resize" {
		if p.Cols < 1 || p.Cols > 500 || p.Rows < 1 || p.Rows > 300 {
			return fmt.Errorf("invalid terminal size %dx%d", p.Cols, p.Rows)
		}
		return s.ch.WindowChange(p.Rows, p.Cols)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := io.WriteString(s.stdin, p.Input)
	return err
}
func (s *Session) readPipe(r io.Reader) {
	buf := make([]byte, 4096)
	var carry []byte // 上一次读取中不完整的 UTF-8 尾巴，等下一块拼接
	for {
		n, err := r.Read(buf)
		if n > 0 {
			data := append(carry, buf[:n]...)
			cut := completeUTF8Cut(data)
			// 先序列化完整前缀再改写 carry：data 可能复用 carry 的底层数组
			// （单次读取不超过 carry 剩余容量时），先写 carry 会覆盖 data[:cut]。
			if cut > 0 {
				b, _ := json.Marshal(map[string]string{"text": string(data[:cut])})
				s.emit(session.Event{SessionID: s.id, Driver: "ssh", Type: session.EventMessage, Direction: "in", Time: time.Now(), Data: b})
			}
			carry = append(carry[:0], data[cut:]...)
		}
		if err != nil {
			select {
			case <-s.done:
				// 主动 Close()：Manager.Close 会发出 close 事件，这里不再重复上报，
				// 否则前端会收到两次 close。
				return
			default:
				if err != io.EOF {
					s.emitError(err.Error())
				}
				// 被动断开（EOF 或读错误）：上报 close，让前端把连接按钮复位、
				// 让 Manager 回收会话。用 once 保证 stdout/stderr 两路只上报一次。
				s.emitClose()
			}
			return
		}
	}
}

// emitClose 上报一次被动断开事件。主动 Close 时 done 已关闭，不会走到这里；
// 即便两路 readPipe 同时检测到断开，once 也只放行一次。
func (s *Session) emitClose() {
	s.closeOnce.Do(func() {
		s.emit(session.Event{SessionID: s.id, Driver: "ssh", Type: session.EventClose, Time: time.Now()})
	})
}
func (s *Session) emitError(msg string) {
	b, _ := json.Marshal(map[string]string{"message": msg})
	s.emit(session.Event{SessionID: s.id, Driver: "ssh", Type: session.EventError, Time: time.Now(), Data: b})
}

// completeUTF8Cut 返回 data 前缀中完整 UTF-8 序列的长度；末尾被读取边界
// 截断的多字节字符留在尾部等下一块拼接。若不做此处理，json.Marshal 会把
// 非法字节替换成 U+FFFD，vi/kubectl edit 的线框字符和中文会花屏。
func completeUTF8Cut(data []byte) int {
	n := len(data)
	if n == 0 {
		return 0
	}
	limit := n - utf8.UTFMax
	if limit < 0 {
		limit = 0
	}
	for i := n - 1; i >= limit; i-- {
		b := data[i]
		if b < 0x80 {
			return n // ASCII 结尾，整块完整
		}
		if b&0xC0 != 0x80 { // 多字节序列的起始字节
			if i+utf8SeqLen(b) <= n {
				return n // 末尾序列完整
			}
			return i // 序列被截断，从这里切出去
		}
	}
	return n // 末尾全是续字节（异常数据），交给 json 兜底替换
}

func utf8SeqLen(b byte) int {
	switch {
	case b&0xE0 == 0xC0:
		return 2
	case b&0xF0 == 0xE0:
		return 3
	case b&0xF8 == 0xF0:
		return 4
	}
	return 1
}
func (s *Session) Close() error {
	var err error
	s.once.Do(func() { close(s.done); _ = s.ch.Close(); err = s.client.Close() })
	return err
}
