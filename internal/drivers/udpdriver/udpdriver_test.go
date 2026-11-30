package udpdriver

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"webutils/internal/session"
)

func TestSendReportsUDPResponse(t *testing.T) {
	addr, err := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server, err := net.ListenUDP("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		buf := make([]byte, 128)
		n, peer, err := server.ReadFromUDP(buf)
		if err == nil {
			_, _ = server.WriteToUDP(buf[:n], peer)
		}
	}()
	var got session.Event
	s, err := New().Open(context.Background(), "udp-test", nil, func(e session.Event) { got = e })
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"host": "127.0.0.1", "port": server.LocalAddr().(*net.UDPAddr).Port, "payload": "probe", "timeoutMs": int(time.Second.Milliseconds())})
	if err := s.Send(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Payload string `json:"payload"`
	}
	if err := json.Unmarshal(got.Data, &result); err != nil {
		t.Fatal(err)
	}
	if got.Type != session.EventMessage || result.Payload != "probe" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestSendRejectsTimeoutOverflow(t *testing.T) {
	s, err := New().Open(context.Background(), "udp-test", nil, func(session.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	data := json.RawMessage(`{"host":"127.0.0.1","port":1,"payload":"probe","timeoutMs":9223372036855}`)
	if err := s.Send(context.Background(), data); err == nil {
		t.Fatal("Send accepted timeoutMs above the maximum")
	}
}
