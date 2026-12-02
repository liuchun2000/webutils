package mqttdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"webutils/internal/session"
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
