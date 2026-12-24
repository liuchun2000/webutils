package tcpdriver

import (
	"context"
	"encoding/json"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/liuchun2000/webutils/internal/session"
)

func TestSendReportsReachableTCPPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		c, err := listener.Accept()
		if err == nil {
			_ = c.Close()
		}
	}()
	addr := listener.Addr().(*net.TCPAddr)
	var got session.Event
	d := New()
	s, err := d.Open(context.Background(), "tcp-test", nil, func(e session.Event) { got = e })
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"host": "127.0.0.1", "port": addr.Port, "timeoutMs": int((time.Second).Milliseconds())})
	if err := s.Send(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Connected bool `json:"connected"`
	}
	if err := json.Unmarshal(got.Data, &result); err != nil {
		t.Fatal(err)
	}
	if got.Type != session.EventMessage || !result.Connected {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestSendHonorsTimeoutViaProxy(t *testing.T) {
	// 静默 HTTP CONNECT 代理：收下请求但不回响应。timeoutMs 必须能约束
	// 握手等待，而不是被 netproxy 内部默认的 10s 覆盖。
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 1024)
		_, _ = c.Read(buf)
		_, _ = c.Read(buf)
	}()
	_, portText, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{
		"proxy": map[string]any{"type": "http", "host": "127.0.0.1", "port": port},
	})
	var got session.Event
	s, err := New().Open(context.Background(), "tcp-test", cfg, func(e session.Event) { got = e })
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"host": "example.com", "port": 443, "timeoutMs": 200})
	t0 := time.Now()
	if err := s.Send(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(t0)
	if elapsed > 2*time.Second {
		t.Fatalf("timeoutMs=200 not honored: took %v (would be ~10s before the fix)", elapsed)
	}
	if got.Type != session.EventError {
		t.Fatalf("expected error event after handshake timeout, got %+v", got)
	}
}

func TestSendRejectsTimeoutOverflow(t *testing.T) {
	s, err := New().Open(context.Background(), "tcp-test", nil, func(session.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	data := json.RawMessage(`{"host":"127.0.0.1","port":1,"timeoutMs":9223372036855}`)
	if err := s.Send(context.Background(), data); err == nil {
		t.Fatal("Send accepted timeoutMs above the maximum")
	}
}
