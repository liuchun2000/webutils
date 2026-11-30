package tcpdriver

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"webutils/internal/session"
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
