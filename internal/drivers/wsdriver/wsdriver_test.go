package wsdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/liuchun2000/webutils/internal/session"
)

func TestOpenRejectsHeartbeatOverflow(t *testing.T) {
	config := json.RawMessage(`{"url":"ws://127.0.0.1:1","heartbeatMs":9223372036855}`)
	if _, err := New().Open(context.Background(), "ws-test", config, func(session.Event) {}); err == nil {
		t.Fatal("Open accepted heartbeatMs above the maximum")
	}
}

func TestSkipTLSVerify(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_, _, _ = c.ReadMessage()
	}))
	defer server.Close()
	url := "wss" + strings.TrimPrefix(server.URL, "https")

	// 默认严格校验自签名证书应失败
	cfg, _ := json.Marshal(Config{URL: url})
	if _, err := New().Open(context.Background(), "ws-tls", cfg, func(session.Event) {}); err == nil {
		t.Fatal("Open accepted a self-signed certificate without skipTlsVerify")
	}

	cfg, _ = json.Marshal(Config{URL: url, SkipTLSVerify: true})
	s, err := New().Open(context.Background(), "ws-tls", cfg, func(session.Event) {})
	if err != nil {
		t.Fatalf("skipTlsVerify should allow self-signed wss: %v", err)
	}
	_ = s.Close()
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
	events := make(chan session.Event, 64)
	config, _ := json.Marshal(Config{URL: "ws" + strings.TrimPrefix(server.URL, "http"), Mode: "shell", HeartbeatMs: 10, HeartbeatMessage: "ping", HeartbeatResponse: "pong", ShowHeartbeat: true})
	s, err := New().Open(context.Background(), "ws-test", config, func(e session.Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// 等待一次完整的心跳往返帧，不依赖固定等待时间。
	var outFrame, inFrame bool
	deadline := time.After(2 * time.Second)
	for !outFrame || !inFrame {
		select {
		case e := <-events:
			if e.Type != session.EventFrame {
				t.Fatalf("heartbeat traffic leaked into terminal output: %+v", e)
			}
			if e.Direction == "out" {
				outFrame = true
			} else if e.Direction == "in" {
				var d map[string]any
				if err := json.Unmarshal(e.Data, &d); err != nil {
					t.Fatal(err)
				}
				if d["heartbeat"] != true {
					t.Fatalf("heartbeat response frame not marked as heartbeat: %v", d)
				}
				inFrame = true
			}
		case <-deadline:
			t.Fatalf("heartbeat round-trip frames not recorded (out=%v, in=%v)", outFrame, inFrame)
		}
	}
	// 入站心跳帧已处理完毕；若有业务消息泄漏，此时已在通道中。
	for {
		select {
		case e := <-events:
			if e.Type != session.EventFrame {
				t.Fatalf("heartbeat traffic leaked into terminal output: %+v", e)
			}
		default:
			return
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
	if !isShellControlMessage(websocket.TextMessage, []byte(`{"type":"resize","cols":90,"rows":24}`)) {
		t.Error("resize control frame was not suppressed")
	}
	for _, message := range []string{"ping", "pong", `{"type":"ping"}`, `{"type":"pong"}`, `{"type":"heartbeat"}`} {
		if isShellControlMessage(websocket.TextMessage, []byte(message)) {
			t.Errorf("terminal output was suppressed: %q", message)
		}
	}
	terminalOutput := "\x1b]0;root@host: ~\aroot@host:~# "
	if isShellControlMessage(websocket.TextMessage, []byte(terminalOutput)) {
		t.Fatal("terminal output was suppressed")
	}
	if isShellControlMessage(websocket.BinaryMessage, []byte(`{"type":"resize"}`)) {
		t.Fatal("binary frame was treated as control message")
	}
}

func TestPendingHeartbeatMatchesExpectedResponseOnly(t *testing.T) {
	s := &Session{pendingResponses: make(map[string]int)}
	if s.consumePendingHeartbeat(websocket.TextMessage, []byte("pong")) {
		t.Fatal("consumed response with no pending heartbeat")
	}
	s.addPendingHeartbeat("")
	if s.consumePendingHeartbeat(websocket.TextMessage, []byte("")) {
		t.Fatal("empty response text was recorded")
	}
	s.addPendingHeartbeat("pong")
	s.addPendingHeartbeat("pong")
	if s.consumePendingHeartbeat(websocket.TextMessage, []byte("ping")) {
		t.Fatal("consumed a different text as heartbeat response")
	}
	if s.consumePendingHeartbeat(websocket.BinaryMessage, []byte("pong")) {
		t.Fatal("consumed a binary frame as heartbeat response")
	}
	if !s.consumePendingHeartbeat(websocket.TextMessage, []byte("pong")) {
		t.Fatal("expected response was not consumed")
	}
	if !s.consumePendingHeartbeat(websocket.TextMessage, []byte("pong")) {
		t.Fatal("second pending response was not consumed")
	}
	if s.consumePendingHeartbeat(websocket.TextMessage, []byte("pong")) {
		t.Fatal("pending response was not cleared")
	}
}

func TestManualSendPingIsNotMarkedHeartbeat(t *testing.T) {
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
	config, _ := json.Marshal(Config{URL: "ws" + strings.TrimPrefix(server.URL, "http")})
	s, err := New().Open(context.Background(), "ws-test", config, func(e session.Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Send(context.Background(), json.RawMessage(`{"message":"ping"}`)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		select {
		case e := <-events:
			var d map[string]any
			if err := json.Unmarshal(e.Data, &d); err != nil {
				t.Fatal(err)
			}
			if d["heartbeat"] != false {
				t.Fatalf("manual send or echoed business message marked as heartbeat: %s %v", e.Type, d)
			}
		case <-time.After(time.Second):
			t.Fatal("expected out frame, out message and in events")
		}
	}
}

func TestHeartbeatSuppressesOnlyMatchingResponse(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		// 心跳发出前服务端主动推一条同内容的业务消息，不应被屏蔽。
		if err := c.WriteMessage(websocket.TextMessage, []byte("pong")); err != nil {
			return
		}
		for {
			kind, data, err := c.ReadMessage()
			if err != nil {
				return
			}
			if string(data) == "ping" {
				if err := c.WriteMessage(kind, []byte("pong")); err != nil {
					return
				}
			}
		}
	}))
	defer server.Close()
	events := make(chan session.Event, 64)
	config, _ := json.Marshal(Config{
		URL:               "ws" + strings.TrimPrefix(server.URL, "http"),
		HeartbeatMs:       200,
		HeartbeatMessage:  "ping",
		HeartbeatResponse: "pong",
		ShowHeartbeat:     false,
	})
	s, err := New().Open(context.Background(), "ws-test", config, func(e session.Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var messageIndexes []int
	firstHeartbeatFrame := -1
	heartbeatInFrames := 0
	idx := 0
	timeout := time.After(700 * time.Millisecond)
loop:
	for {
		select {
		case e := <-events:
			if e.Type == session.EventMessage {
				messageIndexes = append(messageIndexes, idx)
			} else if e.Type == session.EventFrame && e.Direction == "in" {
				var d map[string]any
				if err := json.Unmarshal(e.Data, &d); err != nil {
					t.Fatal(err)
				}
				if d["heartbeat"] == true {
					heartbeatInFrames++
					if firstHeartbeatFrame < 0 {
						firstHeartbeatFrame = idx
					}
				}
			}
			idx++
		case <-timeout:
			break loop
		}
	}
	if heartbeatInFrames == 0 {
		t.Fatal("heartbeat response was not recorded as a frame")
	}
	if len(messageIndexes) != 1 {
		t.Fatalf("got %d message events, want only the business pong", len(messageIndexes))
	}
	if messageIndexes[0] >= firstHeartbeatFrame {
		t.Fatal("business pong was not delivered before the heartbeat response")
	}
}

func TestSendBinaryFrame(t *testing.T) {
	type receivedFrame struct {
		kind int
		data []byte
	}
	got := make(chan receivedFrame, 4)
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
			got <- receivedFrame{kind: kind, data: data}
			if err := c.WriteMessage(kind, data); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	events := make(chan session.Event, 16)
	config, _ := json.Marshal(Config{URL: "ws" + strings.TrimPrefix(server.URL, "http")})
	s, err := New().Open(context.Background(), "ws-test", config, func(e session.Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	const encoded = "AAEC/w=="
	if err := s.Send(context.Background(), json.RawMessage(`{"binary":true,"base64":"`+encoded+`"}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case f := <-got:
		if f.kind != websocket.BinaryMessage || !reflect.DeepEqual(f.data, []byte{0x00, 0x01, 0x02, 0xff}) {
			t.Fatalf("unexpected binary frame on server: kind=%d data=%v", f.kind, f.data)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not receive binary frame")
	}
	for i := 0; i < 4; i++ {
		select {
		case e := <-events:
			if e.Type != session.EventFrame && e.Type != session.EventMessage {
				t.Fatalf("unexpected event: %+v", e)
			}
			var d map[string]any
			if err := json.Unmarshal(e.Data, &d); err != nil {
				t.Fatal(err)
			}
			if d["binary"] != true || d["base64"] != encoded || d["heartbeat"] != false {
				t.Fatalf("binary event missing base64 or wrong flags: %s %v", e.Type, d)
			}
			if e.Type == session.EventFrame && d["bytes"] != float64(4) {
				t.Fatalf("frame bytes = %v, want 4: %v", d["bytes"], d)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing binary events, got %d of 4", i)
		}
	}

	// 文本模式保持原行为：不携带 base64 字段，frames 中 binary 为 false。
	if err := s.Send(context.Background(), json.RawMessage(`{"message":"hi"}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case f := <-got:
		if f.kind != websocket.TextMessage || string(f.data) != "hi" {
			t.Fatalf("unexpected text frame on server: kind=%d data=%q", f.kind, f.data)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not receive text frame")
	}
	for i := 0; i < 2; i++ {
		select {
		case e := <-events:
			var d map[string]any
			if err := json.Unmarshal(e.Data, &d); err != nil {
				t.Fatal(err)
			}
			if d["binary"] != false || d["message"] != "hi" || d["base64"] != nil {
				t.Fatalf("text event payload changed: %s %v", e.Type, d)
			}
		case <-time.After(time.Second):
			t.Fatal("missing text events")
		}
	}
}

func TestSendRejectsInvalidBase64(t *testing.T) {
	upgrader := websocket.Upgrader{}
	received := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
			received <- struct{}{}
		}
	}))
	defer server.Close()
	events := make(chan session.Event, 8)
	config, _ := json.Marshal(Config{URL: "ws" + strings.TrimPrefix(server.URL, "http")})
	s, err := New().Open(context.Background(), "ws-test", config, func(e session.Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if err := s.Send(context.Background(), json.RawMessage(`{"binary":true,"base64":"!!!"}`)); err == nil {
		t.Fatal("invalid base64 was accepted")
	}
	select {
	case <-received:
		t.Fatal("invalid base64 produced a frame")
	case <-time.After(50 * time.Millisecond):
	}
	select {
	case e := <-events:
		t.Fatalf("invalid base64 emitted an event: %+v", e)
	default:
	}
}

// 对端断开（远端关闭、网络中断）时必须上报 error + close：
// 前端连接按钮只跟随 close 事件复位，缺了它按钮会一直停在「断开」，
// 必须手动点一次才能重新连接。
func TestPassiveDisconnectEmitsClose(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_ = c.Close() // 模拟对端被动断开
	}))
	defer server.Close()

	events := make(chan session.Event, 8)
	config, _ := json.Marshal(Config{URL: "ws" + strings.TrimPrefix(server.URL, "http")})
	s, err := New().Open(context.Background(), "ws-test", config, func(e session.Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var types []string
	timeout := time.After(2 * time.Second)
	for len(types) < 2 {
		select {
		case e := <-events:
			types = append(types, e.Type)
		case <-timeout:
			t.Fatalf("passive disconnect not reported, events = %v", types)
		}
	}
	if want := []string{"error", "close"}; !reflect.DeepEqual(types, want) {
		t.Fatalf("events = %v, want %v", types, want)
	}
}

// 主动 Close 不能被当成被动断开上报，否则前端会收到重复的「连接已关闭」。
func TestActiveCloseDoesNotReportPassiveClose(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer server.Close()

	var mu sync.Mutex
	var types []string
	config, _ := json.Marshal(Config{URL: "ws" + strings.TrimPrefix(server.URL, "http")})
	s, err := New().Open(context.Background(), "ws-test", config, func(e session.Event) {
		mu.Lock()
		types = append(types, e.Type)
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// 读循环会因 done 关闭而静默退出；给它一点时间完成。
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	for _, typ := range types {
		if typ == "close" {
			t.Fatalf("active close reported as passive disconnect: %v", types)
		}
	}
}

// 对端不读导致发送缓冲写满时，Send 不能无限阻塞；写 deadline 到期后应返回错误，
// 且释放 writeMu，让随后的 Close 也能及时返回。
func TestWriteBlocksUntilDeadlineWhenPeerStopsReading(t *testing.T) {
	old := writeWait
	writeWait = 150 * time.Millisecond
	t.Cleanup(func() { writeWait = old })

	done := make(chan struct{})
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		<-done // 不读取任何帧，制造客户端发送缓冲写满
	}))
	defer server.Close()
	defer close(done)

	config, _ := json.Marshal(Config{URL: "ws" + strings.TrimPrefix(server.URL, "http")})
	s, err := New().Open(context.Background(), "ws-write-block", config, func(session.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	payload, _ := json.Marshal(map[string]string{"message": strings.Repeat("x", 1<<20)})
	start := time.Now()
	var sendErr error
	for i := 0; i < 64; i++ {
		if sendErr = s.Send(context.Background(), payload); sendErr != nil {
			break
		}
	}
	if sendErr == nil {
		t.Fatal("Send never failed while peer stopped reading")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("blocked Send took %v, write deadline not enforced", elapsed)
	}
	closeStart := time.Now()
	_ = s.Close()
	if elapsed := time.Since(closeStart); elapsed > time.Second {
		t.Fatalf("Close took %v after failed write, writeMu may still be held", elapsed)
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
