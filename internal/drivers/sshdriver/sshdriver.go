package sshdriver

import (
	"context"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"webutils/internal/session"
)

type Driver struct{}

func New() *Driver             { return &Driver{} }
func (d *Driver) Name() string { return "ssh" }

type Config struct {
	Host               string `json:"host"`
	Port               int    `json:"port"`
	Username           string `json:"username"`
	Password           string `json:"password"`
	HostKeyFingerprint string `json:"hostKeyFingerprint"`
	ProxyHost          string `json:"proxyHost"`
	ProxyPort          int    `json:"proxyPort"`
	ProxyUsername      string `json:"proxyUsername"`
	ProxyPassword      string `json:"proxyPassword"`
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
	var conn net.Conn
	var err error
	if cfg.ProxyHost != "" {
		if cfg.ProxyPort < 1 || cfg.ProxyPort > 65535 {
			return nil, fmt.Errorf("invalid SOCKS5 proxy port")
		}
		conn, err = dialSOCKS5(ctx, net.JoinHostPort(cfg.ProxyHost, strconv.Itoa(cfg.ProxyPort)), target, cfg.ProxyUsername, cfg.ProxyPassword)
	} else {
		conn, err = (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", target)
	}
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

func dialSOCKS5(ctx context.Context, proxy, target, user, password string) (net.Conn, error) {
	c, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", proxy)
	if err != nil {
		return nil, err
	}
	failed := true
	defer func() {
		if failed {
			_ = c.Close()
		}
	}()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	methods := []byte{0}
	if user != "" {
		methods = append(methods, 2)
	}
	if _, err = c.Write(append([]byte{5, byte(len(methods))}, methods...)); err != nil {
		return nil, err
	}
	choice := make([]byte, 2)
	if _, err = io.ReadFull(c, choice); err != nil {
		return nil, err
	}
	if choice[0] != 5 || choice[1] == 0xff {
		return nil, fmt.Errorf("SOCKS5 proxy rejected authentication methods")
	}
	if choice[1] != 0 && choice[1] != 2 {
		return nil, fmt.Errorf("SOCKS5 proxy selected unsupported authentication method %d", choice[1])
	}
	if choice[1] == 2 {
		if len(user) > 255 || len(password) > 255 {
			return nil, fmt.Errorf("SOCKS5 credentials exceed 255 bytes")
		}
		auth := append([]byte{1, byte(len(user))}, []byte(user)...)
		auth = append(auth, byte(len(password)))
		auth = append(auth, []byte(password)...)
		if _, err = c.Write(auth); err != nil {
			return nil, err
		}
		if _, err = io.ReadFull(c, choice); err != nil {
			return nil, err
		}
		if choice[1] != 0 {
			return nil, fmt.Errorf("SOCKS5 authentication failed")
		}
	}
	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return nil, err
	}
	var addr []byte
	if ip := net.ParseIP(host); ip != nil {
		if v := ip.To4(); v != nil {
			addr = append([]byte{1}, v...)
		} else {
			addr = append([]byte{4}, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return nil, fmt.Errorf("target hostname is too long")
		}
		addr = append([]byte{3, byte(len(host))}, []byte(host)...)
	}
	request := append([]byte{5, 1, 0}, addr...)
	var p [2]byte
	binary.BigEndian.PutUint16(p[:], uint16(port))
	request = append(request, p[:]...)
	if _, err = c.Write(request); err != nil {
		return nil, err
	}
	var head [4]byte
	if _, err = io.ReadFull(c, head[:]); err != nil {
		return nil, err
	}
	if head[1] != 0 {
		return nil, fmt.Errorf("SOCKS5 connect failed with code %d", head[1])
	}
	var n int
	switch head[3] {
	case 1:
		n = 4
	case 4:
		n = 16
	case 3:
		var l [1]byte
		if _, err = io.ReadFull(c, l[:]); err != nil {
			return nil, err
		}
		n = int(l[0])
	default:
		return nil, fmt.Errorf("SOCKS5 returned invalid address type")
	}
	discard := make([]byte, n+2)
	if _, err = io.ReadFull(c, discard); err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	failed = false
	return c, nil
}
