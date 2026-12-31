package udpdriver

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/liuchun2000/webutils/internal/driverutil"
	"github.com/liuchun2000/webutils/internal/session"
)

type Driver struct{}

// dialer 声明为包级变量便于单测注入慢 DNS 解析场景；net.Dialer 可并发复用。
var dialer = &net.Dialer{}

func New() *Driver             { return &Driver{} }
func (d *Driver) Name() string { return "udp" }

func (d *Driver) Describe() session.Description {
	return session.Description{Name: "udp", Label: "UDP 探测", Config: []session.ConfigField{}}
}
func (d *Driver) Open(_ context.Context, id string, _ json.RawMessage, emit session.EventHandler) (session.Session, error) {
	return &Session{id: id, emit: emit}, nil
}

type Session struct {
	id   string
	emit session.EventHandler
}

func (s *Session) ID() string     { return s.id }
func (s *Session) Driver() string { return "udp" }
func (s *Session) Send(ctx context.Context, data json.RawMessage) error {
	var p struct {
		Host      string `json:"host"`
		Port      int    `json:"port"`
		Payload   string `json:"payload"`
		TimeoutMs int    `json:"timeoutMs"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	if p.Host == "" || p.Port < 1 || p.Port > 65535 {
		s.emitResult("error", "please enter a valid host and port")
		return nil
	}
	if err := driverutil.ValidateTimeoutMs(p.TimeoutMs); err != nil {
		return err
	}
	// UDP 拨号包含 DNS 解析；用 timeoutMs 收紧 dialCtx，避免慢解析
	// 一直挂到网关 120s ctx 上限，而响应等待仍由下面的 socket deadline 控制。
	// 与 tcpdriver 一致地脱离父 ctx 的 deadline，让 timeoutMs 超过 120s 时
	// 拨号阶段也能用满用户设置的上限。
	dialCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout(p.TimeoutMs))
	defer cancel()
	c, err := dialer.DialContext(dialCtx, "udp", net.JoinHostPort(p.Host, strconv.Itoa(p.Port)))
	if err != nil {
		s.emitResult("error", err.Error())
		return nil
	}
	defer c.Close()
	if err = c.SetDeadline(time.Now().Add(timeout(p.TimeoutMs))); err != nil {
		return err
	}
	if _, err = c.Write([]byte(p.Payload)); err != nil {
		s.emitResult("error", err.Error())
		return nil
	}
	buf := make([]byte, 64*1024)
	n, err := c.Read(buf)
	if err != nil {
		// 已连接的 UDP socket 收到 ICMP port-unreachable 时，内核会把 ECONNREFUSED
		// 透传给 Read。这是"端口明确关闭"的信号，不能和无响应的超时混为一谈。
		if isPortUnreachable(err) {
			s.emitResult("closed", "目标端口不可达（收到 ICMP port-unreachable）：端口未开放或被防火墙明确拒绝")
		} else {
			s.emitResult("inconclusive", "已发送 UDP 数据；目标未在等待时间内响应，无法据此判断端口是否开放")
		}
		return nil
	}
	s.emit(session.Event{SessionID: s.id, Driver: "udp", Type: session.EventMessage, Direction: "in", Time: time.Now(), Data: driverutil.EventJSON(map[string]any{"status": "response", "message": "收到 UDP 响应", "payload": string(buf[:n])})})
	return nil
}

// isPortUnreachable 判断错误是否由 ICMP port-unreachable 引起。
// Linux/macOS 上已连接 UDP socket 的 Read 会返回 ECONNREFUSED（可能包在 *net.OpError / *os.SyscallError 中）；
// Windows 的 Winsock 默认不透传该 ICMP 错误，因此 Read 仅会超时并归为 inconclusive。
func isPortUnreachable(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	// 兜底：个别平台透传为 "connection refused" 文本错误。
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "connection refused") {
		return true
	}
	return false
}
func timeout(ms int) time.Duration {
	if ms <= 0 {
		return 3 * time.Second
	}
	return time.Duration(ms) * time.Millisecond
}
func (s *Session) emitResult(status, msg string) {
	t := session.EventMessage
	if status == "error" {
		t = session.EventError
	}
	s.emit(session.Event{SessionID: s.id, Driver: "udp", Type: t, Direction: "in", Time: time.Now(), Data: driverutil.EventJSON(map[string]string{"status": status, "message": msg})})
}
func (s *Session) Close() error { return nil }
