package udpdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"time"

	"webutils/internal/session"
)

type Driver struct{}

const maxTimeoutMs = 3_600_000

func New() *Driver             { return &Driver{} }
func (d *Driver) Name() string { return "udp" }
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
		s.emitResult("error", "请输入有效的主机和端口")
		return nil
	}
	if p.TimeoutMs > maxTimeoutMs {
		return fmt.Errorf("timeoutMs must not exceed %d", maxTimeoutMs)
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "udp", net.JoinHostPort(p.Host, strconv.Itoa(p.Port)))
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
		s.emitResult("inconclusive", "已发送 UDP 数据；目标未在等待时间内响应，无法据此判断端口是否开放")
		return nil
	}
	s.emit(session.Event{SessionID: s.id, Driver: "udp", Type: session.EventMessage, Direction: "in", Time: time.Now(), Data: mustJSON(map[string]any{"status": "response", "message": "收到 UDP 响应", "payload": string(buf[:n])})})
	return nil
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
	s.emit(session.Event{SessionID: s.id, Driver: "udp", Type: t, Direction: "in", Time: time.Now(), Data: mustJSON(map[string]string{"status": status, "message": msg})})
}
func (s *Session) Close() error      { return nil }
func mustJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
