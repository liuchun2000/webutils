package udpdriver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/liuchun2000/webutils/internal/session"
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

func TestSendReportsClosedPort(t *testing.T) {
	// 选一个确定没有服务监听的本地 UDP 端口：先监听拿到端口再立即关闭。
	ln, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	port := ln.LocalAddr().(*net.UDPAddr).Port
	_ = ln.Close()

	var got session.Event
	s, err := New().Open(context.Background(), "udp-test", nil, func(e session.Event) { got = e })
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"host": "127.0.0.1", "port": port, "payload": "probe", "timeoutMs": 1000})
	if err := s.Send(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(got.Data, &result); err != nil {
		t.Fatal(err)
	}
	// Winsock 不向已连接 UDP socket 透传 ICMP port-unreachable（Go 标准库未开启
	// SIO_UDP_CONNRESET），因此 Windows 上只能判定为 inconclusive；其余平台内核
	// 会透传 ECONNREFUSED，得到 closed。
	want := "closed"
	if runtime.GOOS == "windows" {
		want = "inconclusive"
	}
	if result.Status != want {
		t.Fatalf("expected status=%s for unreachable port, got status=%q message=%q", want, result.Status, result.Message)
	}
}

func TestIsPortUnreachable(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"wrapped ECONNREFUSED", fmt.Errorf("read udp: %w", syscall.ECONNREFUSED), true},
		{"plain ECONNREFUSED", syscall.ECONNREFUSED, true},
		{"text fallback", errors.New("read udp 127.0.0.1:9: connection refused"), true},
		{"timeout is not unreachable", errors.New("i/o timeout"), false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPortUnreachable(tc.err); got != tc.want {
				t.Fatalf("isPortUnreachable(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestSendDialRespectsTimeoutMsWithSlowDNS(t *testing.T) {
	old := dialer
	dialer = &net.Dialer{Resolver: &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}}
	t.Cleanup(func() { dialer = old })

	events := make(chan session.Event, 1)
	s, err := New().Open(context.Background(), "udp-test", nil, func(e session.Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	data := json.RawMessage(`{"host":"slow.invalid","port":9,"payload":"probe","timeoutMs":80}`)
	start := time.Now()
	if err := s.Send(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("dial did not respect timeoutMs: took %v", elapsed)
	}
	select {
	case e := <-events:
		if e.Type != session.EventError {
			t.Fatalf("expected error event on dial timeout, got %s", e.Type)
		}
		var result struct {
			Status  string `json:"status"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(e.Data, &result); err != nil {
			t.Fatal(err)
		}
		if result.Status != "error" || (!strings.Contains(result.Message, "deadline exceeded") && !strings.Contains(result.Message, "timeout")) {
			t.Fatalf("unexpected dial timeout result: %+v", result)
		}
	default:
		t.Fatal("dial timeout emitted no event")
	}
}

func TestSendDialIgnoresCanceledParentContext(t *testing.T) {
	// 网关 dispatch 的 ctx 带 120s deadline 且 RPC 结束即取消；拨号应只受
	// timeoutMs 约束，与 tcpdriver 一致，不能被已取消的父 ctx 立即打断。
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
	events := make(chan session.Event, 1)
	s, err := New().Open(context.Background(), "udp-test", nil, func(e session.Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	parent, cancel := context.WithCancel(context.Background())
	cancel()
	data, _ := json.Marshal(map[string]any{"host": "127.0.0.1", "port": server.LocalAddr().(*net.UDPAddr).Port, "payload": "probe", "timeoutMs": 1000})
	if err := s.Send(parent, data); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-events:
		if e.Type != session.EventMessage {
			t.Fatalf("event = %s data=%s, want UDP response message", e.Type, e.Data)
		}
	case <-time.After(time.Second):
		t.Fatal("no UDP response event")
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
