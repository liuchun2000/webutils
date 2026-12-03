package sshdriver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"webutils/internal/netproxy"
	"webutils/internal/session"
)

type Driver struct{}

func New() *Driver             { return &Driver{} }
func (d *Driver) Name() string { return "ssh" }

// dialTimeout 是 session.create 阶段代理拨号的上限（SSH 协议握手另有 10s）。
// 网关 ctx 有 120s deadline，不显式收紧会让静默 SOCKS5 代理挂到两分钟。
// 声明为变量便于单测注入更短的值；生产使用 netproxy.DefaultDialTimeout。
var dialTimeout = netproxy.DefaultDialTimeout

type Config struct {
	Host               string `json:"host"`
	Port               int    `json:"port"`
	Username           string `json:"username"`
	Password           string `json:"password"`
	HostKeyFingerprint string `json:"hostKeyFingerprint"`
	// 代理配置保留旧的扁平字段以兼容既有前端；ProxyType 缺省时按 socks5h 处理，
	// 与旧版「域名交给代理解析」的行为一致。
	ProxyType     string `json:"proxyType"`
	ProxyHost     string `json:"proxyHost"`
	ProxyPort     int    `json:"proxyPort"`
	ProxyUsername string `json:"proxyUsername"`
	ProxyPassword string `json:"proxyPassword"`
}

func (c Config) proxyConfig() netproxy.Config {
	typ := c.ProxyType
	if typ == "" && c.ProxyHost != "" {
		typ = "socks5h" // 兼容旧配置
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
	if cfg.Host == "" || cfg.Username == "" || cfg.Password == "" || cfg.Port < 1 || cfg.Port > 65535 {
		return nil, fmt.Errorf("host, port, username and password are required")
	}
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
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, target, &ssh.ClientConfig{User: cfg.Username, Auth: []ssh.AuthMethod{ssh.Password(cfg.Password)}, HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fingerprint := ssh.FingerprintSHA256(key)
		if cfg.HostKeyFingerprint == "" {
			return fmt.Errorf("首次连接请核对并填写 SSH 主机指纹：%s", fingerprint)
		}
		if subtle.ConstantTimeCompare([]byte(cfg.HostKeyFingerprint), []byte(fingerprint)) != 1 {
			return fmt.Errorf("SSH 主机指纹不匹配；当前指纹：%s", fingerprint)
		}
		return nil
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
	if err = ch.RequestPty("xterm", 24, 80, ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}); err != nil {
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
	id      string
	client  *ssh.Client
	ch      *ssh.Session
	stdin   io.WriteCloser
	emit    session.EventHandler
	done    chan struct{}
	once    sync.Once
	writeMu sync.Mutex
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
	for {
		n, err := r.Read(buf)
		if n > 0 {
			b, _ := json.Marshal(map[string]string{"text": string(buf[:n])})
			s.emit(session.Event{SessionID: s.id, Driver: "ssh", Type: session.EventMessage, Direction: "in", Time: time.Now(), Data: b})
		}
		if err != nil {
			if err != io.EOF {
				select {
				case <-s.done:
					return
				default:
					s.emitError(err.Error())
				}
			}
			return
		}
	}
}
func (s *Session) emitError(msg string) {
	b, _ := json.Marshal(map[string]string{"message": msg})
	s.emit(session.Event{SessionID: s.id, Driver: "ssh", Type: session.EventError, Time: time.Now(), Data: b})
}
func (s *Session) Close() error {
	var err error
	s.once.Do(func() { close(s.done); _ = s.ch.Close(); err = s.client.Close() })
	return err
}
