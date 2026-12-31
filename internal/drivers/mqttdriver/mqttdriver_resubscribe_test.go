package mqttdriver

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	paho5packets "github.com/eclipse/paho.golang/packets"
	legacyPackets "github.com/eclipse/paho.mqtt.golang/packets"
	"github.com/liuchun2000/webutils/internal/session"
)

type brokerSub struct {
	topic string
	qos   byte
	gen   int
	user  []UserProperty
}

type brokerPublish struct {
	topic           string
	payload         []byte
	qos             byte
	retain          bool
	contentType     string
	responseTopic   string
	correlationData string
	messageExpiry   *uint32
	payloadFormat   *byte
	user            []UserProperty
}

type brokerConnect struct {
	cleanStart bool
	keepAlive  uint16
	expiry     *uint32
	gen        int
}

// fakeBroker 是仅供单测使用的极简 MQTT broker：支持 3.1.1 / 5.0 的
// CONNECT、SUBSCRIBE、UNSUBSCRIBE、PINGREQ 与 QoS 0 PUBLISH，并可主动
// 断开客户端连接以触发自动重连。它只记录客户端发布的 PUBLISH 而不回
// PUBACK，供「重连后不 ACK 时 publish 应按 ctx 超时」的测试使用。
type fakeBroker struct {
	listener  net.Listener
	version   string
	mu        sync.Mutex
	gen       int
	latestGen int
	conns     map[int]net.Conn
	subs      []brokerSub
	publishes []brokerPublish
	connects  []brokerConnect
	subCh     chan brokerSub
	pubCh     chan brokerPublish
	connCh    chan int
}

func startFakeBroker(t *testing.T, version string) *fakeBroker {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &fakeBroker{
		listener: l, version: version,
		conns: make(map[int]net.Conn),
		subCh: make(chan brokerSub, 64), pubCh: make(chan brokerPublish, 64), connCh: make(chan int, 16),
	}
	go b.accept()
	t.Cleanup(func() { _ = l.Close() })
	return b
}

func (b *fakeBroker) url() string { return "mqtt://" + b.listener.Addr().String() }

func (b *fakeBroker) accept() {
	for {
		c, err := b.listener.Accept()
		if err != nil {
			return
		}
		b.mu.Lock()
		b.gen++
		gen := b.gen
		b.conns[gen] = c
		b.mu.Unlock()
		b.connCh <- gen
		go b.serve(c, gen)
	}
}

func (b *fakeBroker) recordSub(s brokerSub) {
	b.mu.Lock()
	b.subs = append(b.subs, s)
	b.mu.Unlock()
	b.subCh <- s
}

func (b *fakeBroker) recordPublish(p brokerPublish) {
	b.mu.Lock()
	b.publishes = append(b.publishes, p)
	b.mu.Unlock()
	b.pubCh <- p
}

func (b *fakeBroker) recordConnect(c brokerConnect) {
	b.mu.Lock()
	b.connects = append(b.connects, c)
	b.mu.Unlock()
}

func (b *fakeBroker) recordConnClose(gen int, c net.Conn) {
	b.mu.Lock()
	if b.conns[gen] == c {
		delete(b.conns, gen)
	}
	b.mu.Unlock()
	_ = c.Close()
}

// dropAll 主动断开所有现存连接；驱动若开启自动重连会重新 CONNECT。
func (b *fakeBroker) dropAll() {
	b.mu.Lock()
	conns := make([]net.Conn, 0, len(b.conns))
	for _, c := range b.conns {
		conns = append(conns, c)
	}
	b.conns = make(map[int]net.Conn)
	b.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

// waitSub 等待指定代数及之后出现的订阅。
func (b *fakeBroker) waitSub(t *testing.T, topic string, qos byte, minGen int) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case s := <-b.subCh:
			if s.gen >= minGen && s.topic == topic && s.qos == qos {
				return
			}
		case <-deadline:
			t.Fatalf("broker did not receive subscribe %s qos=%d after generation %d", topic, qos, minGen)
		}
	}
}

// waitGen 等待新连接建立并返回其代数。
func (b *fakeBroker) waitGen(t *testing.T, minGen int) int {
	t.Helper()
	for {
		select {
		case gen := <-b.connCh:
			if gen >= minGen {
				return gen
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("broker did not see a new connection after generation %d", minGen)
		}
	}
}

// hasSubAfter 检查指定代数及之后是否收到过某个主题的订阅。
func (b *fakeBroker) hasSubAfter(topic string, minGen int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range b.subs {
		if s.gen >= minGen && s.topic == topic {
			return true
		}
	}
	return false
}

func (b *fakeBroker) serve(c net.Conn, gen int) {
	defer b.recordConnClose(gen, c)
	if b.version == "5.0" {
		b.serveV5(c, gen)
	} else {
		b.serveLegacy(c, gen)
	}
}

func (b *fakeBroker) serveLegacy(c net.Conn, gen int) {
	for {
		pkt, err := legacyPackets.ReadPacket(c)
		if err != nil {
			return
		}
		switch p := pkt.(type) {
		case *legacyPackets.ConnectPacket:
			b.recordConnect(brokerConnect{cleanStart: p.CleanSession, keepAlive: p.Keepalive, gen: gen})
			if _, err := c.Write([]byte{0x20, 0x02, 0x00, 0x00}); err != nil {
				return
			}
		case *legacyPackets.SubscribePacket:
			reasons := make([]byte, len(p.Qoss))
			copy(reasons, p.Qoss)
			body := make([]byte, 2+len(reasons))
			binary.BigEndian.PutUint16(body[:2], p.MessageID)
			copy(body[2:], reasons)
			frame := append([]byte{0x90, byte(len(body))}, body...)
			if _, err := c.Write(frame); err != nil {
				return
			}
			for i, topic := range p.Topics {
				b.recordSub(brokerSub{topic: topic, qos: reasons[i], gen: gen})
			}
		case *legacyPackets.UnsubscribePacket:
			frame := []byte{0xB0, 0x02, 0, 0}
			binary.BigEndian.PutUint16(frame[2:], p.MessageID)
			if _, err := c.Write(frame); err != nil {
				return
			}
		case *legacyPackets.PingreqPacket:
			if _, err := c.Write([]byte{0xD0, 0x00}); err != nil {
				return
			}
		case *legacyPackets.PublishPacket:
			b.recordPublish(brokerPublish{
				topic: p.TopicName, payload: append([]byte(nil), p.Payload...), qos: p.Qos, retain: p.Retain,
			})
		case *legacyPackets.DisconnectPacket:
			return
		}
	}
}

func (b *fakeBroker) serveV5(c net.Conn, gen int) {
	for {
		pkt, err := paho5packets.ReadPacket(c)
		if err != nil {
			return
		}
		switch p := pkt.Content.(type) {
		case *paho5packets.Connect:
			var expiry *uint32
			if p.Properties != nil {
				expiry = p.Properties.SessionExpiryInterval
			}
			b.recordConnect(brokerConnect{cleanStart: p.CleanStart, keepAlive: p.KeepAlive, expiry: expiry, gen: gen})
			ack := &paho5packets.Connack{ReasonCode: paho5packets.ConnackSuccess, Properties: &paho5packets.Properties{}}
			if _, err := ack.WriteTo(c); err != nil {
				return
			}
		case *paho5packets.Subscribe:
			reasons := make([]byte, len(p.Subscriptions))
			for i, sub := range p.Subscriptions {
				reasons[i] = sub.QoS
			}
			ack := &paho5packets.Suback{PacketID: p.PacketID, Properties: &paho5packets.Properties{}, Reasons: reasons}
			if _, err := ack.WriteTo(c); err != nil {
				return
			}
			var user []UserProperty
			if p.Properties != nil {
				for _, u := range p.Properties.User {
					user = append(user, UserProperty{Key: u.Key, Value: u.Value})
				}
			}
			for i, sub := range p.Subscriptions {
				b.recordSub(brokerSub{topic: sub.Topic, qos: reasons[i], gen: gen, user: user})
			}
		case *paho5packets.Publish:
			bp := brokerPublish{topic: p.Topic, payload: append([]byte(nil), p.Payload...), qos: p.QoS, retain: p.Retain}
			if p.Properties != nil {
				bp.contentType = p.Properties.ContentType
				bp.responseTopic = p.Properties.ResponseTopic
				bp.correlationData = string(p.Properties.CorrelationData)
				bp.messageExpiry = p.Properties.MessageExpiry
				bp.payloadFormat = p.Properties.PayloadFormat
				for _, u := range p.Properties.User {
					bp.user = append(bp.user, UserProperty{Key: u.Key, Value: u.Value})
				}
			}
			b.recordPublish(bp)
		case *paho5packets.Unsubscribe:
			ack := &paho5packets.Unsuback{PacketID: p.PacketID, Properties: &paho5packets.Properties{}, Reasons: make([]byte, len(p.Topics))}
			if _, err := ack.WriteTo(c); err != nil {
				return
			}
		case *paho5packets.Pingreq:
			if _, err := c.Write([]byte{0xD0, 0x00}); err != nil {
				return
			}
		case *paho5packets.Disconnect:
			return
		}
	}
}

// publish 在最新连接上发一条 QoS 0 文本消息，用于验证重连后确实能继续收消息。
func (b *fakeBroker) publish(t *testing.T, topic, payload string) {
	t.Helper()
	b.publishBytes(t, topic, []byte(payload), nil)
}

// publishBytes 在最新连接上向客户端发一条 QoS 0 消息；v5 可携带属性。
func (b *fakeBroker) publishBytes(t *testing.T, topic string, payload []byte, props *paho5packets.Properties) {
	t.Helper()
	b.mu.Lock()
	var conn net.Conn
	for gen, c := range b.conns {
		if conn == nil || gen > b.latestGen {
			conn, b.latestGen = c, gen
		}
	}
	b.mu.Unlock()
	if conn == nil {
		t.Fatal("no live broker connection to publish on")
	}
	if b.version == "5.0" {
		if props == nil {
			props = &paho5packets.Properties{}
		}
		pub := &paho5packets.Publish{Topic: topic, Payload: payload, Properties: props}
		if _, err := pub.WriteTo(conn); err != nil {
			t.Fatal(err)
		}
		return
	}
	body := make([]byte, 2+len(topic)+len(payload))
	binary.BigEndian.PutUint16(body[:2], uint16(len(topic)))
	copy(body[2:], topic)
	copy(body[2+len(topic):], payload)
	frame := append([]byte{0x30, byte(len(body))}, body...)
	if _, err := conn.Write(frame); err != nil {
		t.Fatal(err)
	}
}

func (b *fakeBroker) waitPublish(t *testing.T) brokerPublish {
	t.Helper()
	select {
	case p := <-b.pubCh:
		return p
	case <-time.After(3 * time.Second):
		t.Fatal("broker did not receive a publish")
		return brokerPublish{}
	}
}

func TestAutoReconnectRestoresSubscriptions(t *testing.T) {
	old := connectTimeout
	connectTimeout = 3 * time.Second
	t.Cleanup(func() { connectTimeout = old })

	for _, version := range []string{"3.1.1", "5.0"} {
		t.Run(version, func(t *testing.T) {
			b := startFakeBroker(t, version)
			cfg := fmt.Sprintf(`{"url":%q,"version":%q,"autoReconnect":true,"keepAlive":60}`, b.url(), version)
			incoming := make(chan string, 8)
			s, err := New().Open(context.Background(), "resub-test", []byte(cfg), func(e session.Event) {
				if e.Type != session.EventMessage {
					return
				}
				var msg map[string]any
				if json.Unmarshal(e.Data, &msg) == nil {
					if p, ok := msg["payload"].(string); ok && msg["topic"] == "webutils/resub" {
						incoming <- p
					}
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()

			sendCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := s.Send(sendCtx, []byte(`{"action":"subscribe","topic":"webutils/resub","subscribeQos":1}`)); err != nil {
				t.Fatalf("subscribe: %v", err)
			}
			b.waitSub(t, "webutils/resub", 1, 0)

			// 主动断开底层连接，等待驱动自动重连。
			firstGen := b.waitGen(t, 1)
			b.dropAll()
			reconnectedGen := b.waitGen(t, firstGen+1)
			b.waitSub(t, "webutils/resub", 1, reconnectedGen)

			// 重连后恢复订阅应能继续收到消息。
			b.publish(t, "webutils/resub", "after-reconnect")
			select {
			case got := <-incoming:
				if got != "after-reconnect" {
					t.Fatalf("payload = %q, want after-reconnect", got)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("no message received after reconnect")
			}

			// 退订后再次断线重连，不应恢复已退订的主题。
			if err := s.Send(sendCtx, []byte(`{"action":"unsubscribe","topic":"webutils/resub"}`)); err != nil {
				t.Fatalf("unsubscribe: %v", err)
			}
			b.dropAll()
			lastGen := b.waitGen(t, reconnectedGen+1)
			// 等待重连后订阅恢复窗口过去（legacy 的 OnConnect 与 v5 的 OnConnectionUp
			// 均在重连回调里同步下发，给一点余量即可）。
			time.Sleep(300 * time.Millisecond)
			if b.hasSubAfter("webutils/resub", lastGen) {
				t.Fatal("unsubscribed topic was restored after reconnect")
			}
		})
	}
}

// 重连完成后，broker 不返回 PUBACK 时 QoS 1 publish 必须在调用方 ctx 到期时返回，
// 不能因为重连后的残留状态或库内等待而卡住 RPC。
func TestPublishAfterReconnectRespectsContextTimeout(t *testing.T) {
	old := connectTimeout
	connectTimeout = 3 * time.Second
	t.Cleanup(func() { connectTimeout = old })

	for _, version := range []string{"3.1.1", "5.0"} {
		t.Run(version, func(t *testing.T) {
			b := startFakeBroker(t, version)
			cfg := fmt.Sprintf(`{"url":%q,"version":%q,"autoReconnect":true,"keepAlive":60}`, b.url(), version)
			s, err := New().Open(context.Background(), "publish-timeout", []byte(cfg), func(session.Event) {})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()

			firstGen := b.waitGen(t, 1)
			subCtx, subCancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer subCancel()
			if err := s.Send(subCtx, []byte(`{"action":"subscribe","topic":"webutils/pubtimeout","subscribeQos":1}`)); err != nil {
				t.Fatalf("subscribe: %v", err)
			}
			b.waitSub(t, "webutils/pubtimeout", 1, firstGen)

			// 断开后等待自动重连并恢复订阅，确保 publish 发生在重连完成之后。
			b.dropAll()
			reconnectedGen := b.waitGen(t, firstGen+1)
			b.waitSub(t, "webutils/pubtimeout", 1, reconnectedGen)

			sendCtx, sendCancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
			defer sendCancel()
			start := time.Now()
			err = s.Send(sendCtx, []byte(`{"action":"publish","topic":"webutils/pubtimeout","payload":"no-ack","publishQos":1}`))
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("publish after reconnect error = %v, want context deadline exceeded", err)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("publish blocked for %v after reconnect", elapsed)
			}
		})
	}
}

func TestConnectSessionParameters(t *testing.T) {
	cases := []struct {
		name           string
		version        string
		cfg            string
		wantCleanStart bool
		wantKeepAlive  uint16
		wantExpiry     *uint32
	}{
		{"legacy cleanSession false", "3.1.1", `"cleanStart":false,"keepAlive":15,"sessionExpiryInterval":120`, false, 15, nil},
		{"legacy cleanSession true", "3.1.1", `"cleanStart":true,"keepAlive":15`, true, 15, nil},
		{"v5 session expiry", "5.0", `"cleanStart":false,"keepAlive":25,"sessionExpiryInterval":120`, false, 25, ptrUint32(120)},
		{"v5 never expire", "5.0", `"cleanStart":true,"keepAlive":60,"sessionExpiryInterval":4294967295`, true, 60, ptrUint32(4294967295)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := startFakeBroker(t, tc.version)
			cfg := fmt.Sprintf(`{"url":%q,"version":%q,%s}`, b.url(), tc.version, tc.cfg)
			s, err := New().Open(context.Background(), "connect-params", []byte(cfg), func(session.Event) {})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			b.waitGen(t, 1)
			b.mu.Lock()
			got := b.connects[0]
			b.mu.Unlock()
			if got.cleanStart != tc.wantCleanStart || got.keepAlive != tc.wantKeepAlive {
				t.Fatalf("CONNECT = %+v, want cleanStart=%v keepAlive=%d", got, tc.wantCleanStart, tc.wantKeepAlive)
			}
			if tc.wantExpiry == nil && got.expiry != nil || tc.wantExpiry != nil && (got.expiry == nil || *got.expiry != *tc.wantExpiry) {
				t.Fatalf("sessionExpiryInterval = %v, want %v", got.expiry, tc.wantExpiry)
			}
		})
	}
}

func ptrUint32(v uint32) *uint32 { return &v }
