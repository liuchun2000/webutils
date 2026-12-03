// Package mqttdriver 实现 MQTT 3.1、3.1.1 与 5.0 客户端驱动。
package mqttdriver

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	paho5 "github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/packets"
	paho5msg "github.com/eclipse/paho.golang/paho"
	paho "github.com/eclipse/paho.mqtt.golang"
	"webutils/internal/netproxy"
	"webutils/internal/session"
)

// keepAlive 上限（秒），与 HTTP/TCP/UDP 的 timeoutMs 上限一致（1 小时）。
// 必须有上界：time.Duration(keepAlive)*time.Second 溢出成负数后，paho 内部
// time.NewTicker 会 panic，且发生在库自建的 goroutine 里，上层 recover 拦不住。
const maxKeepAliveSeconds = 3600

// connectTimeout 是一次 MQTT 连接（代理拨号 + TLS 握手 + CONNACK 等待）的上限。
// 必须覆盖整条链路：legacy 的 CustomOpenConnectionFn 与 v5 的 AttemptConnection
// 都跑在库自建的后台 goroutine 里，Open 返回后仍可能继续；若拨号 ctx 没有
// deadline（尤其 context.Background()），静默 SOCKS5 代理会让 goroutine 永久
// 挂起、连接不释放，每点一次连接就泄漏一条。声明为变量便于单测注入更短的值。
var connectTimeout = 10 * time.Second

type Driver struct{}

func New() *Driver             { return &Driver{} }
func (d *Driver) Name() string { return "mqtt" }

type Config struct {
	URL           string          `json:"url"`
	Version       string          `json:"version"`
	ClientID      string          `json:"clientId"`
	Username      string          `json:"username"`
	Password      string          `json:"password"`
	CleanStart    bool            `json:"cleanStart"`
	KeepAlive     int             `json:"keepAlive"`
	SkipTLSVerify bool            `json:"skipTlsVerify"`
	WillEnabled   bool            `json:"willEnabled"`
	WillTopic     string          `json:"willTopic"`
	WillPayload   string          `json:"willPayload"`
	WillQoS       byte            `json:"willQos"`
	WillRetain    bool            `json:"willRetain"`
	Proxy         netproxy.Config `json:"proxy"`
}

func (d *Driver) Open(ctx context.Context, id string, raw json.RawMessage, emit session.EventHandler) (session.Session, error) {
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	if cfg.URL == "" {
		return nil, fmt.Errorf("MQTT 地址不能为空")
	}
	if cfg.Version == "" {
		cfg.Version = "3.1.1"
	}
	if cfg.Version != "3.1" && cfg.Version != "3.1.1" && cfg.Version != "5.0" {
		return nil, fmt.Errorf("不支持的 MQTT 版本 %q", cfg.Version)
	}
	if cfg.ClientID == "" {
		cfg.ClientID = id
	}
	if cfg.KeepAlive <= 0 {
		cfg.KeepAlive = 60
	}
	if cfg.KeepAlive > maxKeepAliveSeconds {
		return nil, fmt.Errorf("keepAlive must not exceed %d", maxKeepAliveSeconds)
	}
	if cfg.WillEnabled {
		if cfg.WillTopic == "" {
			return nil, fmt.Errorf("启用遗嘱消息时主题不能为空")
		}
		if cfg.WillQoS > 2 {
			return nil, fmt.Errorf("遗嘱消息 QoS 必须为 0、1 或 2")
		}
	}
	if _, err := parseBrokerURL(cfg.URL); err != nil {
		return nil, err
	}
	if err := cfg.Proxy.Validate(); err != nil {
		return nil, err
	}
	if cfg.Version == "5.0" {
		return openV5(ctx, id, cfg, emit)
	}
	return openLegacy(ctx, id, cfg, emit)
}

type Session struct {
	id        string
	version   string
	emit      session.EventHandler
	legacy    paho.Client
	v5        *paho5.ConnectionManager
	v5Cancel  context.CancelFunc
	closeOnce sync.Once
}

func (s *Session) ID() string     { return s.id }
func (s *Session) Driver() string { return "mqtt" }

func (s *Session) Send(ctx context.Context, raw json.RawMessage) error {
	var p struct {
		Action       string `json:"action"`
		Topic        string `json:"topic"`
		Payload      string `json:"payload"`
		QoS          *byte  `json:"qos"` // 兼容旧版调用方
		SubscribeQoS *byte  `json:"subscribeQos"`
		PublishQoS   *byte  `json:"publishQos"`
		Retain       bool   `json:"retain"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if p.Topic == "" && p.Action != "disconnect" {
		return fmt.Errorf("topic 不能为空")
	}
	switch strings.ToLower(p.Action) {
	case "subscribe":
		qos := qosValue(p.SubscribeQoS, p.QoS)
		if qos > 2 {
			return fmt.Errorf("订阅 QoS 必须为 0、1 或 2")
		}
		if s.version == "5.0" {
			_, err := s.v5.Subscribe(ctx, &paho5msg.Subscribe{Subscriptions: []paho5msg.SubscribeOptions{{Topic: p.Topic, QoS: qos}}})
			if err != nil {
				return err
			}
		} else if token := s.legacy.Subscribe(p.Topic, qos, nil); token.Wait() && token.Error() != nil {
			return token.Error()
		}
		s.emitJSON(session.EventMessage, "out", map[string]any{"action": "subscribe", "topic": p.Topic, "qos": qos})
	case "unsubscribe":
		if s.version == "5.0" {
			_, err := s.v5.Unsubscribe(ctx, &paho5msg.Unsubscribe{Topics: []string{p.Topic}})
			if err != nil {
				return err
			}
		} else if token := s.legacy.Unsubscribe(p.Topic); token.Wait() && token.Error() != nil {
			return token.Error()
		}
		s.emitJSON(session.EventMessage, "out", map[string]any{"action": "unsubscribe", "topic": p.Topic})
	case "publish":
		qos := qosValue(p.PublishQoS, p.QoS)
		if qos > 2 {
			return fmt.Errorf("发布 QoS 必须为 0、1 或 2")
		}
		if s.version == "5.0" {
			_, err := s.v5.Publish(ctx, &paho5msg.Publish{Topic: p.Topic, Payload: []byte(p.Payload), QoS: qos, Retain: p.Retain})
			if err != nil {
				return err
			}
		} else if token := s.legacy.Publish(p.Topic, qos, p.Retain, p.Payload); token.Wait() && token.Error() != nil {
			return token.Error()
		}
		s.emitJSON(session.EventMessage, "out", map[string]any{"action": "publish", "topic": p.Topic, "payload": p.Payload, "qos": qos, "retain": p.Retain})
	default:
		return fmt.Errorf("不支持的 MQTT 操作 %q", p.Action)
	}
	return nil
}

func (s *Session) Close() error {
	var err error
	s.closeOnce.Do(func() {
		if s.version == "5.0" {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err = s.v5.Disconnect(ctx)
			if s.v5Cancel != nil {
				s.v5Cancel()
			}
		} else if s.legacy != nil && s.legacy.IsConnected() {
			s.legacy.Disconnect(250)
		}
	})
	return err
}

func openLegacy(ctx context.Context, id string, cfg Config, emit session.EventHandler) (session.Session, error) {
	o := paho.NewClientOptions().AddBroker(cfg.URL).SetClientID(cfg.ClientID).SetUsername(cfg.Username).SetPassword(cfg.Password)
	o.SetCleanSession(cfg.CleanStart).SetKeepAlive(time.Duration(cfg.KeepAlive) * time.Second).SetAutoReconnect(false)
	o.SetProtocolVersion(map[string]uint{"3.1": 3, "3.1.1": 4}[cfg.Version])
	// 默认 30s 的 CONNACK 等待会让失败的后台连接 goroutine 多存活 20s；
	// 与整体 connectTimeout 对齐，保证 Open 返回后 goroutine 很快退出。
	o.SetConnectTimeout(connectTimeout)
	if cfg.WillEnabled {
		o.SetWill(cfg.WillTopic, cfg.WillPayload, cfg.WillQoS, cfg.WillRetain)
	}
	if u, _ := parseBrokerURL(cfg.URL); u.Scheme == "mqtts" {
		o.SetTLSConfig(&tls.Config{InsecureSkipVerify: cfg.SkipTLSVerify, ServerName: u.Hostname()}) // #nosec G402 -- 用户显式选择跳过证书校验
	}
	if cfg.Proxy.Enabled() {
		// 自定义拨号完全替换库内建连（含库内的 env 代理逻辑）。钩子收到的是原始
		// broker URL，scheme 仍是 mqtts —— 转换在库内 openConnection 里，已被我们绕过。
		proxyCfg := cfg.Proxy
		proxyCfg.Timeout = connectTimeout
		o.SetCustomOpenConnectionFn(func(uri *url.URL, opt paho.ClientOptions) (net.Conn, error) {
			// 不能用 context.Background()：x/net 的 socks 实现在 ctx == Background
			// 时不启动 ctx.Done 监听，静默 SOCKS5 代理会让这个后台连接 goroutine
			// 永久挂起、连接不释放。改用 Open 的 RPC ctx 派生限时 dialCtx：
			// 拨号有 connectTimeout 上限，Open 返回后网关 cancel 该 ctx 还能
			// 立即中止仍在拨号的 goroutine。
			dialCtx, cancel := context.WithTimeout(ctx, connectTimeout)
			defer cancel()
			conn, err := proxyCfg.DialContext(dialCtx, "tcp", uri.Host)
			if err != nil {
				return nil, err
			}
			if isTLSScheme(uri.Scheme) {
				tc := tls.Client(conn, opt.TLSConfig)
				if err := tc.HandshakeContext(dialCtx); err != nil {
					_ = conn.Close()
					return nil, err
				}
				return tc, nil
			}
			return conn, nil // legacy 是单写者模型，无需 ThreadSafeConn 包装
		})
	}
	s := &Session{id: id, version: cfg.Version, emit: emit}
	o.SetDefaultPublishHandler(func(_ paho.Client, m paho.Message) {
		s.emitJSON(session.EventMessage, "in", map[string]any{"topic": m.Topic(), "payload": string(m.Payload()), "qos": m.Qos(), "retain": m.Retained()})
	})
	o.SetConnectionLostHandler(func(_ paho.Client, err error) {
		if err != nil {
			s.emitError(err)
		}
	})
	client := paho.NewClient(o)
	token := client.Connect()
	if !token.WaitTimeout(connectTimeout) {
		return nil, fmt.Errorf("MQTT 连接超时")
	}
	if err := token.Error(); err != nil {
		return nil, err
	}
	s.legacy = client
	s.emitJSON(session.EventMessage, "in", map[string]any{"connected": true, "version": cfg.Version})
	return s, nil
}

func openV5(ctx context.Context, id string, cfg Config, emit session.EventHandler) (session.Session, error) {
	u, _ := parseBrokerURL(cfg.URL)
	useTLS := u.Scheme == "mqtts"
	var s *Session
	cc := paho5msg.ClientConfig{ClientID: cfg.ClientID, OnPublishReceived: []func(paho5msg.PublishReceived) (bool, error){func(pr paho5msg.PublishReceived) (bool, error) {
		if s != nil {
			s.emitJSON(session.EventMessage, "in", map[string]any{"topic": pr.Packet.Topic, "payload": string(pr.Packet.Payload), "qos": pr.Packet.QoS, "retain": pr.Packet.Retain})
		}
		return true, nil
	}}, OnClientError: func(err error) {
		if s != nil {
			s.emitError(err)
		}
	}}
	if useTLS {
		u.Scheme = "tls"
	}
	ac := paho5.ClientConfig{ServerUrls: []*url.URL{u}, KeepAlive: uint16(cfg.KeepAlive), CleanStartOnInitialConnection: cfg.CleanStart, ClientConfig: cc}
	ac.SetUsernamePassword(cfg.Username, []byte(cfg.Password))
	if cfg.WillEnabled {
		ac.SetWillMessage(cfg.WillTopic, []byte(cfg.WillPayload), cfg.WillQoS, cfg.WillRetain)
	}
	if useTLS {
		ac.TlsCfg = &tls.Config{InsecureSkipVerify: cfg.SkipTLSVerify, ServerName: u.Hostname()} // #nosec G402 -- 用户显式选择跳过证书校验
	}
	if cfg.Proxy.Enabled() {
		// 自定义拨号完全替换库内建连。openV5 已把 mqtts 改写成 tls，所以这里判 tls。
		// 钩子绕过库内 TLS，必须自己握手；v5 多 goroutine 直接并发写 Conn，
		// packets.Write 靠 sync.Locker 鸭子类型加锁，故最外层必须包 NewThreadSafeConn。
		proxyCfg := cfg.Proxy
		proxyCfg.Timeout = connectTimeout
		ac.AttemptConnection = func(connCtx context.Context, acfg paho5.ClientConfig, target *url.URL) (net.Conn, error) {
			// paho5 传入的 connCtx 来自长连接生命周期 context，通常没有 deadline；
			// 静默代理会让 AttemptConnection 永久挂起。派生限时 ctx 同时覆盖
			// 代理拨号与 TLS 握手；连接建立后库只持有 net.Conn，不依赖该 ctx。
			dialCtx, cancel := context.WithTimeout(connCtx, connectTimeout)
			defer cancel()
			conn, err := proxyCfg.DialContext(dialCtx, "tcp", target.Host)
			if err != nil {
				return nil, err
			}
			var out net.Conn = conn
			if strings.EqualFold(target.Scheme, "tls") {
				tlsCfg := acfg.TlsCfg
				if tlsCfg == nil {
					tlsCfg = &tls.Config{ServerName: target.Hostname()}
				}
				tc := tls.Client(conn, tlsCfg)
				if err := tc.HandshakeContext(dialCtx); err != nil {
					_ = conn.Close()
					return nil, err
				}
				out = tc
			}
			return packets.NewThreadSafeConn(out), nil
		}
	}
	// RPC 会话创建的 ctx 会在 Open 返回后取消，MQTT 连接则应持续到 Session.Close。
	connectionCtx, cancelConnection := context.WithCancel(context.Background())
	cm, err := paho5.NewConnection(connectionCtx, ac)
	if err != nil {
		cancelConnection()
		return nil, err
	}
	s = &Session{id: id, version: cfg.Version, emit: emit, v5: cm, v5Cancel: cancelConnection}
	// 自动重连会一直尝试连接，若不加限制会等到网关 120s RPC ctx 超时。
	// 用 connectTimeout 限时；失败时下面的 cancelConnection + Disconnect 会
	// 停掉后台拨号，避免残留连接与 goroutine。
	awaitCtx, cancelAwait := context.WithTimeout(ctx, connectTimeout)
	defer cancelAwait()
	if err := cm.AwaitConnection(awaitCtx); err != nil {
		cancelConnection()
		_ = cm.Disconnect(context.Background())
		return nil, err
	}
	s.emitJSON(session.EventMessage, "in", map[string]any{"connected": true, "version": cfg.Version})
	return s, nil
}

func parseBrokerURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "mqtt" && u.Scheme != "mqtts") {
		return nil, fmt.Errorf("MQTT 地址必须是 mqtt://host:port 或 mqtts://host:port")
	}
	return u, nil
}

// isTLSScheme 判断 legacy 钩子收到的原始 broker scheme 是否需要 TLS。
func isTLSScheme(scheme string) bool {
	switch strings.ToLower(scheme) {
	case "mqtts", "tls", "ssl", "tcps", "mqtt+ssl":
		return true
	}
	return false
}

func (s *Session) emitJSON(typ, direction string, v any) {
	b, _ := json.Marshal(v)
	s.emit(session.Event{SessionID: s.id, Driver: "mqtt", Type: typ, Direction: direction, Time: time.Now(), Data: b})
}
func (s *Session) emitError(err error) {
	s.emitJSON(session.EventError, "none", map[string]string{"message": err.Error()})
}

func qosValue(preferred, legacy *byte) byte {
	if preferred != nil {
		return *preferred
	}
	if legacy != nil {
		return *legacy
	}
	return 0
}
