package tcpdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/liuchun2000/webutils/internal/driverutil"
	"github.com/liuchun2000/webutils/internal/netproxy"
	"github.com/liuchun2000/webutils/internal/session"
)

type Driver struct{}

func New() *Driver             { return &Driver{} }
func (d *Driver) Name() string { return "tcp" }

func (d *Driver) Describe() session.Description {
	return session.Description{
		Name: "tcp", Label: "TCP 探测", SupportsProxy: true,
		Config: []session.ConfigField{session.ProxyConfigFields()},
	}
}
func (d *Driver) Open(_ context.Context, id string, raw json.RawMessage, emit session.EventHandler) (session.Session, error) {
	var cfg struct {
		Proxy netproxy.Config `json:"proxy"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, err
		}
	}
	if err := cfg.Proxy.Validate(); err != nil {
		return nil, err
	}
	return &Session{id: id, emit: emit, proxy: cfg.Proxy}, nil
}

type Session struct {
	id    string
	emit  session.EventHandler
	proxy netproxy.Config
}

func (s *Session) ID() string     { return s.id }
func (s *Session) Driver() string { return "tcp" }
func (s *Session) Send(ctx context.Context, data json.RawMessage) error {
	var p struct {
		Host      string `json:"host"`
		Port      int    `json:"port"`
		TimeoutMs int    `json:"timeoutMs"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	if p.Host == "" || p.Port < 1 || p.Port > 65535 {
		s.emitResult(false, "please enter a valid host and port")
		return nil
	}
	if err := driverutil.ValidateTimeoutMs(p.TimeoutMs); err != nil {
		return err
	}
	timeout := 5 * time.Second
	if p.TimeoutMs > 0 {
		timeout = time.Duration(p.TimeoutMs) * time.Millisecond
	}
	// 把请求指定的 timeout 交给统一拨号层：直连的 net.Dialer 与代理的
	// CONNECT/SOCKS5 握手都要用它，不能沿用 netproxy 内部默认的 10s。
	proxyCfg := s.proxy
	proxyCfg.Timeout = timeout
	// 派生独立 ctx，避免网关 RPC 的 120s 超时把用户设置的更长 timeoutMs 截断。
	dialCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	c, err := proxyCfg.DialContext(dialCtx, "tcp", net.JoinHostPort(p.Host, strconv.Itoa(p.Port)))
	if err != nil {
		s.emitResult(false, err.Error())
		return nil
	}
	_ = c.Close()
	s.emitResult(true, fmt.Sprintf("TCP %s:%d 可连接", p.Host, p.Port))
	return nil
}
func (s *Session) emitResult(ok bool, msg string) {
	t := session.EventMessage
	if !ok {
		t = session.EventError
	}
	s.emit(session.Event{SessionID: s.id, Driver: "tcp", Type: t, Direction: "in", Time: time.Now(), Data: driverutil.EventJSON(map[string]any{"connected": ok, "message": msg})})
}
func (s *Session) Close() error { return nil }
