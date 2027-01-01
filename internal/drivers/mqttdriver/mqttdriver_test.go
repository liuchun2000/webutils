package mqttdriver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liuchun2000/webutils/internal/session"
)

func TestOpenValidatesVersionAndBrokerURL(t *testing.T) {
	d := New()
	if _, err := d.Open(context.Background(), "mqtt-test", []byte(`{"url":"tcp://127.0.0.1:1883","version":"3.1.1"}`), func(session.Event) {}); err == nil {
		t.Fatal("expected invalid scheme error")
	}
	if _, err := d.Open(context.Background(), "mqtt-test", []byte(`{"url":"mqtt://127.0.0.1:1883","version":"3.0"}`), func(session.Event) {}); err == nil {
		t.Fatal("expected unsupported version error")
	}
	if _, err := d.Open(context.Background(), "mqtt-test", []byte(`{"url":"mqtt://127.0.0.1:1883","version":"3.1.1","willEnabled":true}`), func(session.Event) {}); err == nil {
		t.Fatal("expected missing will topic error")
	}
	if _, err := d.Open(context.Background(), "mqtt-test", []byte(`{"url":"mqtt://127.0.0.1:1883","version":"3.1.1","willEnabled":true,"willTopic":"status","willQos":3}`), func(session.Event) {}); err == nil {
		t.Fatal("expected invalid will qos error")
	}
}

func TestOpenValidatesProxyConfig(t *testing.T) {
	d := New()
	cases := []struct {
		name string
		cfg  string
	}{
		{"unsupported type", `{"url":"mqtt://127.0.0.1:1883","proxy":{"type":"socks4","host":"127.0.0.1","port":1080}}`},
		{"missing host", `{"url":"mqtt://127.0.0.1:1883","proxy":{"type":"socks5h","port":1080}}`},
		{"invalid port", `{"url":"mqtt://127.0.0.1:1883","proxy":{"type":"http","host":"127.0.0.1","port":0}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := d.Open(context.Background(), "mqtt-proxy-test", []byte(tc.cfg), func(session.Event) {}); err == nil {
				t.Fatalf("expected proxy validation error for %s", tc.name)
			}
		})
	}
	// 无代理配置必须继续通过校验（会走到实际连接，用不可达地址触发连接错误而非校验错误）。
	if _, err := d.Open(context.Background(), "mqtt-proxy-test", []byte(`{"url":"mqtt://127.0.0.1:1"}`), func(session.Event) {}); err == nil {
		t.Fatal("expected connection error for unreachable broker")
	}
}

func TestOpenRejectsKeepAliveOverflow(t *testing.T) {
	d := New()
	// 这些值会让 time.Duration(keepAlive)*time.Second 溢出为负，paho 的
	// keepalive goroutine 里 time.NewTicker 收到非正间隔会 panic 并终止整个进程。
	overflow := []int{9223372038, 9223372036855, maxKeepAliveSeconds + 1, 1 << 40}
	for _, v := range overflow {
		cfg := fmt.Sprintf(`{"url":"mqtt://127.0.0.1:1","version":"3.1.1","keepAlive":%d}`, v)
		_, err := d.Open(context.Background(), "mqtt-test", []byte(cfg), func(session.Event) {})
		if err == nil || !strings.Contains(err.Error(), "keepAlive must not exceed") {
			t.Fatalf("keepAlive=%d: want upper-bound error, got %v", v, err)
		}
	}
	// 上界内（含边界与缺省值）不应被误拒；用不可达 broker 让它走到连接阶段而非校验阶段。
	for _, v := range []int{0, -1, 60, maxKeepAliveSeconds} {
		cfg := fmt.Sprintf(`{"url":"mqtt://127.0.0.1:1","version":"3.1.1","keepAlive":%d}`, v)
		_, err := d.Open(context.Background(), "mqtt-test", []byte(cfg), func(session.Event) {})
		if err != nil && strings.Contains(err.Error(), "keepAlive must not exceed") {
			t.Fatalf("keepAlive=%d wrongly rejected by upper bound: %v", v, err)
		}
	}
	// v5 路径同样受保护：uint16(keepAlive) 会静默截断，也必须先在上界处拦住。
	cfg := `{"url":"mqtt://127.0.0.1:1","version":"5.0","keepAlive":9223372038}`
	if _, err := d.Open(context.Background(), "mqtt-test", []byte(cfg), func(session.Event) {}); err == nil ||
		!strings.Contains(err.Error(), "keepAlive must not exceed") {
		t.Fatalf("v5 keepAlive overflow not rejected: %v", err)
	}
}

func TestAutoReconnectDefaults(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		version string
		set     *bool
		want    bool
	}{
		{"3.1", nil, false},   // 缺省断线即终结会话
		{"3.1.1", nil, false}, // 同上
		{"5.0", nil, true},    // autopaho 本身就会持续重连
		{"3.1.1", &yes, true},
		{"5.0", &no, false},
	}
	for _, tc := range cases {
		cfg := Config{Version: tc.version, AutoReconnect: tc.set}
		if got := cfg.autoReconnect(); got != tc.want {
			t.Errorf("version=%s set=%v: autoReconnect()=%v, want %v", tc.version, tc.set, got, tc.want)
		}
	}
}

func TestEmitLinkStateOnlyOnChange(t *testing.T) {
	// 自动重连期间库会反复回调断连/重连，链路事件只在状态翻转时上报，
	// 否则界面会被「连接已中断 / 已恢复」刷屏。
	var states []string
	s := &Session{id: "mqtt-test", emit: func(e session.Event) {
		var d map[string]string
		if err := json.Unmarshal(e.Data, &d); err != nil {
			t.Fatalf("unmarshal link state: %v", err)
		}
		if st, ok := d["linkState"]; ok {
			states = append(states, st)
		}
	}}
	s.emitLinkState(true)
	s.emitLinkState(true) // 重复的 down 不应重复上报
	s.emitLinkState(false)
	s.emitLinkState(false)
	if want := []string{"down", "up"}; !reflect.DeepEqual(states, want) {
		t.Fatalf("link states = %v, want %v", states, want)
	}
}

type fakeToken struct {
	done chan struct{}
	err  error
}

func (t *fakeToken) Wait() bool                     { <-t.done; return true }
func (t *fakeToken) WaitTimeout(time.Duration) bool { <-t.done; return true }
func (t *fakeToken) Done() <-chan struct{}          { return t.done }
func (t *fakeToken) Error() error                   { return t.err }

func TestWaitTokenRespectsContextAndError(t *testing.T) {
	ok := &fakeToken{done: make(chan struct{})}
	close(ok.done)
	if err := waitToken(context.Background(), ok); err != nil {
		t.Fatalf("completed token error = %v", err)
	}
	failed := &fakeToken{done: make(chan struct{}), err: errors.New("broker error")}
	close(failed.done)
	if err := waitToken(context.Background(), failed); err == nil || err.Error() != "broker error" {
		t.Fatalf("failed token error = %v, want broker error", err)
	}
	blocked := &fakeToken{done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := waitToken(ctx, blocked); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked token error = %v, want deadline exceeded", err)
	}
}

func TestEmitCloseOnlyOnce(t *testing.T) {
	// legacy 被动断连时 ConnectionLostHandler 可能被库多次回调，close 只应上报一次。
	var closes int
	s := &Session{id: "mqtt-test", emit: func(e session.Event) {
		if e.Type == session.EventClose {
			closes++
		}
	}}
	s.emitClose()
	s.emitClose()
	if closes != 1 {
		t.Fatalf("close emitted %d times, want 1", closes)
	}
}

func TestEmitCloseHasDriverAndSessionID(t *testing.T) {
	events := make(chan session.Event, 1)
	s := &Session{id: "mqtt-test", emit: func(e session.Event) { events <- e }}
	s.emitClose()
	select {
	case e := <-events:
		if e.Type != session.EventClose {
			t.Fatalf("event type = %q, want close", e.Type)
		}
		if e.Driver != "mqtt" || e.SessionID != "mqtt-test" {
			t.Fatalf("event = %+v, want driver=mqtt sessionId=mqtt-test", e)
		}
	default:
		t.Fatal("no close event emitted")
	}
}

func TestConnectV5FromEnv(t *testing.T) {
	broker := os.Getenv("MQTT_V5_TEST_URL")
	if broker == "" {
		t.Skip("set MQTT_V5_TEST_URL to run the MQTT 5 broker integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	clientID := os.Getenv("MQTT_V5_TEST_CLIENT_ID")
	if clientID == "" {
		clientID = "webutils-v5-test"
	}
	config, _ := json.Marshal(Config{URL: broker, Version: "5.0", ClientID: clientID})
	s, err := New().Open(ctx, "mqtt-v5-integration", config, func(e session.Event) { t.Logf("MQTT event %s: %s", e.Type, e.Data) })
	if err != nil {
		t.Fatal(err)
	}
	// 模拟网关在 session.create 响应后取消请求上下文。
	cancel()
	sendCtx, sendCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer sendCancel()
	if err := s.Send(sendCtx, []byte(`{"action":"subscribe","topic":"webutils/v5/test","subscribeQos":0}`)); err != nil {
		t.Fatalf("subscribe immediately after connect: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// silentSOCKS5Proxy 起一个 accept 后不回 greeting 的假 SOCKS5 服务端，
// 并统计当前活跃连接数，用于验证连接失败后底层 conn 会被释放。
func silentSOCKS5Proxy(t *testing.T) (host string, port int, active *atomic.Int64) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	active = &atomic.Int64{}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			active.Add(1)
			go func() {
				defer active.Add(-1)
				defer c.Close()
				_, _ = io.Copy(io.Discard, c) // 静默：不回 SOCKS5 greeting
			}()
		}
	}()
	h, p, _ := net.SplitHostPort(l.Addr().String())
	fmt.Sscanf(p, "%d", &port)
	return h, port, active
}

func TestProxyConnectDoesNotLeakConnections(t *testing.T) {
	old := connectTimeout
	connectTimeout = 200 * time.Millisecond
	t.Cleanup(func() { connectTimeout = old })

	host, port, active := silentSOCKS5Proxy(t)
	// Open 用 context.Background()：拨号 ctx 必须自带 deadline，否则静默 socks
	// 代理会让后台 goroutine 永久挂起、连接不释放。
	for _, version := range []string{"3.1.1", "5.0"} {
		for i := 0; i < 3; i++ {
			cfg := fmt.Sprintf(`{"url":"mqtt://127.0.0.1:1883","version":%q,"proxy":{"type":"socks5h","host":%q,"port":%d}}`, version, host, port)
			t0 := time.Now()
			_, err := New().Open(context.Background(), fmt.Sprintf("leak-%s-%d", version, i), []byte(cfg), func(session.Event) {})
			if err == nil {
				t.Fatalf("version %s #%d: expected connect failure against silent proxy", version, i)
			}
			if elapsed := time.Since(t0); elapsed > 3*time.Second {
				t.Fatalf("version %s #%d: connect took %v (dial ctx has no deadline?)", version, i, elapsed)
			}
		}
	}
	// paho 的后台连接 goroutine 可能比 RPC 返回稍晚收尾，等连接全部关闭。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if active.Load() == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("silent proxy still holds %d live connections (leak)", active.Load())
}
