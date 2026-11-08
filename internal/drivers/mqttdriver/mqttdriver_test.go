package mqttdriver

import (
	"context"
	"encoding/json"
	"os"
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
