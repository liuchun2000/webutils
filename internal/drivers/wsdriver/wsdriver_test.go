package wsdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"webutils/internal/session"
)

func TestOpenRejectsHeartbeatOverflow(t *testing.T) {
	config := json.RawMessage(`{"url":"ws://127.0.0.1:1","heartbeatMs":9223372036855}`)
	if _, err := New().Open(context.Background(), "ws-test", config, func(session.Event) {}); err == nil {
		t.Fatal("Open accepted heartbeatMs above the maximum")
	}
}

func TestHeartbeatEchoIsHiddenWhenDisabled(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			_, _, err := c.ReadMessage()
			if err != nil {
				return
			}
			if err = c.WriteMessage(websocket.TextMessage, []byte("pong")); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	var events []session.Event
	var mu sync.Mutex
	config, _ := json.Marshal(Config{URL: "ws" + strings.TrimPrefix(server.URL, "http"), Mode: "shell", HeartbeatMs: 10, HeartbeatMessage: "ping", HeartbeatResponse: "pong", ShowHeartbeat: true})
	s, err := New().Open(context.Background(), "ws-test", config, func(e session.Event) { mu.Lock(); events = append(events, e); mu.Unlock() })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(events) == 0 {
		t.Fatal("heartbeat frames were not recorded")
	}
	for _, event := range events {
		if event.Type != "frame" {
			t.Fatalf("heartbeat traffic leaked into terminal output: %+v", event)
		}
	}
}

func TestHeartbeatIsVisibleWhenEnabled(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			kind, data, err := c.ReadMessage()
			if err != nil {
				return
			}
			if err = c.WriteMessage(kind, data); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	events := make(chan session.Event, 8)
	config, _ := json.Marshal(Config{URL: "ws" + strings.TrimPrefix(server.URL, "http"), HeartbeatMs: 10, HeartbeatMessage: "ping", ShowHeartbeat: true})
	s, err := New().Open(context.Background(), "ws-test", config, func(e session.Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	seenFrame, seenMessage := false, false
	deadline := time.After(time.Second)
	for !seenFrame || !seenMessage {
		select {
		case e := <-events:
			if e.Type == "frame" {
				seenFrame = true
			} else if e.Type == "message" {
				seenMessage = true
			} else {
				t.Fatalf("unexpected event: %+v", e)
			}
		case <-deadline:
			t.Fatalf("heartbeat events missing (frame=%v, message=%v)", seenFrame, seenMessage)
		}
	}
}

func TestConfiguredResponseIsNotHiddenWithoutHeartbeat(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.WriteMessage(websocket.TextMessage, []byte("pong"))
		_, _, _ = c.ReadMessage()
	}))
	defer server.Close()
	events := make(chan session.Event, 1)
	config, _ := json.Marshal(Config{URL: "ws" + strings.TrimPrefix(server.URL, "http"), HeartbeatResponse: "pong", ShowHeartbeat: false})
	s, err := New().Open(context.Background(), "ws-test", config, func(e session.Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	select {
	case e := <-events:
		var data map[string]any
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatal(err)
		}
		if data["message"] != "pong" {
			t.Fatalf("unexpected message: %v", data)
		}
	case <-time.After(time.Second):
		t.Fatal("non-heartbeat pong message was hidden")
	}
}

func TestShellSuppressesControlFramesButKeepsTerminalOutput(t *testing.T) {
	cfg := Config{Mode: "shell", HeartbeatMessage: "ping", HeartbeatResponse: "pong"}
	for _, message := range []string{"ping", "pong", `{"type":"resize","cols":90,"rows":24}`, `{"type":"ping"}`} {
		if !suppressShellControlMessage(cfg, websocket.TextMessage, []byte(message)) {
			t.Errorf("control message was not suppressed: %q", message)
		}
	}
	terminalOutput := "\x1b]0;root@host: ~\aroot@host:~# "
	if suppressShellControlMessage(cfg, websocket.TextMessage, []byte(terminalOutput)) {
		t.Fatal("terminal output was suppressed")
	}
}

func TestOpenTightensLongCreateContextWithDialTimeout(t *testing.T) {
	old := dialTimeout
	dialTimeout = 150 * time.Millisecond
	t.Cleanup(func() { dialTimeout = old })

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(io.Discard, c) // 静默 SOCKS5 代理
			}()
		}
	}()
	h, p, _ := net.SplitHostPort(l.Addr().String())
	var port int
	fmt.Sscanf(p, "%d", &port)

	// 模拟网关 session.create 的长 ctx（实际 120s）。若驱动没有把
	// dialTimeout 写进 Config.Timeout，effectiveTimeout 会采用这个 3s
	// deadline，拨号不会被收紧。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cfg := fmt.Sprintf(`{"url":"ws://example.com:80/s","proxy":{"type":"socks5h","host":%q,"port":%d}}`, h, port)
	t0 := time.Now()
	_, openErr := New().Open(ctx, "ws-timeout-test", json.RawMessage(cfg), func(session.Event) {})
	if openErr == nil {
		t.Fatal("expected dial failure against silent proxy")
	}
	if elapsed := time.Since(t0); elapsed > time.Second {
		t.Fatalf("dialTimeout not applied: took %v (would follow the 3s ctx)", elapsed)
	}
}
