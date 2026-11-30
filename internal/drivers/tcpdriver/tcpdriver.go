package tcpdriver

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
func (d *Driver) Name() string { return "tcp" }
func (d *Driver) Open(_ context.Context, id string, _ json.RawMessage, emit session.EventHandler) (session.Session, error) {
	return &Session{id: id, emit: emit}, nil
}

type Session struct {
	id   string
	emit session.EventHandler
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
		s.emitResult(false, "请输入有效的主机和端口")
		return nil
	}
	if p.TimeoutMs > maxTimeoutMs {
		return fmt.Errorf("timeoutMs must not exceed %d", maxTimeoutMs)
	}
	timeout := 5 * time.Second
	if p.TimeoutMs > 0 {
		timeout = time.Duration(p.TimeoutMs) * time.Millisecond
	}
	c, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", net.JoinHostPort(p.Host, strconv.Itoa(p.Port)))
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
	s.emit(session.Event{SessionID: s.id, Driver: "tcp", Type: t, Direction: "in", Time: time.Now(), Data: mustJSON(map[string]any{"connected": ok, "message": msg})})
}
func (s *Session) Close() error      { return nil }
func mustJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
