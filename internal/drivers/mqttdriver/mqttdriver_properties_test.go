package mqttdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	paho5packets "github.com/eclipse/paho.golang/packets"
	"github.com/liuchun2000/webutils/internal/session"
)

func openBrokerSession(t *testing.T, b *fakeBroker, extraCfg string) (*Session, chan session.Event) {
	t.Helper()
	cfg := fmt.Sprintf(`{"url":%q,"version":%q,"keepAlive":60%s}`, b.url(), b.version, extraCfg)
	events := make(chan session.Event, 32)
	s, err := New().Open(context.Background(), "mqtt-props", []byte(cfg), func(e session.Event) {
		events <- e
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	b.waitGen(t, 1)
	return s.(*Session), events
}

// waitMessageFor 等待指定主题的入站消息事件。
func waitMessageFor(t *testing.T, events chan session.Event, topic string) map[string]any {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Type != session.EventMessage || e.Direction != "in" {
				continue
			}
			var d map[string]any
			if err := json.Unmarshal(e.Data, &d); err != nil {
				t.Fatal(err)
			}
			if d["topic"] == topic {
				return d
			}
		case <-deadline:
			t.Fatalf("no inbound message for topic %s", topic)
		}
	}
}

func TestPublishMessagePropertiesV5(t *testing.T) {
	b := startFakeBroker(t, "5.0")
	s, events := openBrokerSession(t, b, "")

	body := `{"action":"publish","topic":"webutils/props","payload":"hello","publishQos":0,"retain":true,` +
		`"properties":{"contentType":"text/plain","responseTopic":"webutils/reply","correlationData":"corr-1",` +
		`"messageExpiry":30,"payloadFormat":1,"userProperties":[{"key":"trace","value":"a"},{"key":"trace","value":"b"}]}}`
	if err := s.Send(context.Background(), []byte(body)); err != nil {
		t.Fatal(err)
	}
	pub := b.waitPublish(t)
	if pub.topic != "webutils/props" || string(pub.payload) != "hello" || !pub.retain {
		t.Fatalf("broker publish = %+v", pub)
	}
	if pub.contentType != "text/plain" || pub.responseTopic != "webutils/reply" || pub.correlationData != "corr-1" {
		t.Fatalf("publish properties not delivered: %+v", pub)
	}
	if pub.messageExpiry == nil || *pub.messageExpiry != 30 || pub.payloadFormat == nil || *pub.payloadFormat != 1 {
		t.Fatalf("numeric properties not delivered: %+v", pub)
	}
	wantUsers := []UserProperty{{Key: "trace", Value: "a"}, {Key: "trace", Value: "b"}}
	if !reflect.DeepEqual(pub.user, wantUsers) {
		t.Fatalf("user properties = %+v, want %+v", pub.user, wantUsers)
	}

	// 发送成功后的 out 事件也应带 properties 与原始载荷，便于面板回显。
	deadline := time.After(2 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Type != session.EventMessage || e.Direction != "out" {
				continue
			}
			var d map[string]any
			if err := json.Unmarshal(e.Data, &d); err != nil {
				t.Fatal(err)
			}
			if d["action"] != "publish" {
				continue
			}
			if d["payload"] != "hello" {
				t.Fatalf("out payload = %v", d["payload"])
			}
			props, _ := d["properties"].(map[string]any)
			if props["contentType"] != "text/plain" || props["responseTopic"] != "webutils/reply" {
				t.Fatalf("out properties = %v", d["properties"])
			}
			return
		case <-deadline:
			t.Fatal("no out publish event")
		}
	}
}

func TestSubscribeUserPropertiesV5(t *testing.T) {
	b := startFakeBroker(t, "5.0")
	s, _ := openBrokerSession(t, b, "")

	body := `{"action":"subscribe","topic":"webutils/subprops","subscribeQos":1,"properties":{"userProperties":[{"key":"client","value":"webutils"}]}}`
	if err := s.Send(context.Background(), []byte(body)); err != nil {
		t.Fatal(err)
	}
	select {
	case sub := <-b.subCh:
		if sub.topic != "webutils/subprops" || sub.qos != 1 {
			t.Fatalf("subscribe = %+v", sub)
		}
		if len(sub.user) != 1 || sub.user[0].Key != "client" || sub.user[0].Value != "webutils" {
			t.Fatalf("subscribe user properties = %+v", sub.user)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("broker did not receive subscribe")
	}

	// 订阅只支持 userProperties，携带发布专属属性应明确报错。
	if err := s.Send(context.Background(), []byte(`{"action":"subscribe","topic":"t","properties":{"contentType":"text/plain"}}`)); err == nil || !strings.Contains(err.Error(), "userProperties") {
		t.Fatalf("subscribe with contentType error = %v", err)
	}
}

func TestMessagePropertiesRejectedOnLegacy(t *testing.T) {
	b := startFakeBroker(t, "3.1.1")
	s, _ := openBrokerSession(t, b, "")

	for _, body := range []string{
		`{"action":"publish","topic":"t","payload":"x","properties":{"userProperties":[{"key":"a","value":"1"}]}}`,
		`{"action":"publish","topic":"t","payload":"x","properties":{"contentType":"text/plain"}}`,
		`{"action":"subscribe","topic":"t","properties":{"userProperties":[{"key":"a","value":"1"}]}}`,
	} {
		err := s.Send(context.Background(), []byte(body))
		if err == nil || !strings.Contains(err.Error(), "MQTT 5.0") {
			t.Fatalf("legacy properties accepted or wrong error: %v", err)
		}
	}
}

func TestPublishMessagePropertiesValidation(t *testing.T) {
	b := startFakeBroker(t, "5.0")
	s, _ := openBrokerSession(t, b, "")

	for _, tc := range []struct {
		body string
		want string
	}{
		{`{"action":"publish","topic":"t","payload":"x","properties":{"payloadFormat":2}}`, "payloadFormat"},
		{`{"action":"publish","topic":"t","payload":"x","properties":{"userProperties":[{"key":" ","value":"v"}]}}`, "user property key"},
		{`{"action":"publish","topic":"t","binary":true,"base64":"!!!"}`, "invalid base64"},
	} {
		err := s.Send(context.Background(), []byte(tc.body))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("Send(%s) error = %v, want %q", tc.body, err, tc.want)
		}
	}
}

func TestBinaryPublishAndReceive(t *testing.T) {
	for _, version := range []string{"3.1.1", "5.0"} {
		t.Run(version, func(t *testing.T) {
			b := startFakeBroker(t, version)
			s, events := openBrokerSession(t, b, "")

			if err := s.Send(context.Background(), []byte(`{"action":"publish","topic":"webutils/bin","binary":true,"base64":"AP/+","publishQos":0}`)); err != nil {
				t.Fatal(err)
			}
			pub := b.waitPublish(t)
			want := []byte{0x00, 0xff, 0xfe}
			if pub.topic != "webutils/bin" || !reflect.DeepEqual(pub.payload, want) {
				t.Fatalf("broker received %+v, want raw bytes %v", pub, want)
			}

			// broker 下发含 NUL 与非 UTF-8 字节的消息，事件应以 Base64 无损回传。
			b.publishBytes(t, "webutils/bin", want, nil)
			d := waitMessageFor(t, events, "webutils/bin")
			if d["binary"] != true || d["base64"] != "AP/+" || d["bytes"] != float64(3) {
				t.Fatalf("binary receive fields = %v", d)
			}
			if _, hasPayload := d["payload"]; hasPayload {
				t.Fatalf("binary receive should not include text payload: %v", d)
			}
		})
	}
}

func TestReceiveV5MessageProperties(t *testing.T) {
	b := startFakeBroker(t, "5.0")
	_, events := openBrokerSession(t, b, "")

	expiry := uint32(45)
	format := byte(1)
	props := &paho5packets.Properties{
		ContentType:     "application/json",
		ResponseTopic:   "webutils/reply",
		CorrelationData: []byte("corr-9"),
		MessageExpiry:   &expiry,
		PayloadFormat:   &format,
		User: []paho5packets.User{
			{Key: "trace", Value: "a"},
			{Key: "trace", Value: "b"},
		},
	}
	b.publishBytes(t, "webutils/in", []byte(`{"ok":true}`), props)

	d := waitMessageFor(t, events, "webutils/in")
	if d["payload"] != `{"ok":true}` {
		t.Fatalf("payload = %v", d["payload"])
	}
	got, _ := d["properties"].(map[string]any)
	if got["contentType"] != "application/json" || got["responseTopic"] != "webutils/reply" || got["correlationData"] != "corr-9" {
		t.Fatalf("message properties = %v", got)
	}
	if got["messageExpiry"] != float64(45) || got["payloadFormat"] != float64(1) {
		t.Fatalf("numeric properties = %v", got)
	}
	users, _ := got["userProperties"].([]any)
	if len(users) != 2 {
		t.Fatalf("userProperties = %v, want 2 entries", got["userProperties"])
	}
	first, _ := users[0].(map[string]any)
	second, _ := users[1].(map[string]any)
	if first["key"] != "trace" || first["value"] != "a" || second["key"] != "trace" || second["value"] != "b" {
		t.Fatalf("userProperties = %v", users)
	}
}
