// Package mqttdriver 实现 MQTT 3.1、3.1.1 与 5.0 客户端驱动。
package mqttdriver

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	paho5 "github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/packets"
	paho5msg "github.com/eclipse/paho.golang/paho"
	paho "github.com/eclipse/paho.mqtt.golang"
	"github.com/liuchun2000/webutils/internal/netproxy"
	"github.com/liuchun2000/webutils/internal/session"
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

func (d *Driver) Describe() session.Description {
	return session.Description{
		Name: "mqtt", Label: "MQTT 客户端", SupportsProxy: true,
		Config: []session.ConfigField{
			{Name: "url", Type: "string", Required: true},
			{Name: "version", Type: "string", Default: "3.1.1", Enum: []string{"3.1", "3.1.1", "5.0"}},
			{Name: "clientId", Type: "string"},
			{Name: "username", Type: "string"},
			{Name: "password", Type: "string"},
			{Name: "cleanStart", Type: "boolean"},
			{Name: "keepAlive", Type: "number", Default: 60},
			{Name: "sessionExpiryInterval", Type: "number", Default: 0},
			{Name: "skipTlsVerify", Type: "boolean", Default: false},
			{Name: "autoReconnect", Type: "boolean"},
			{Name: "willEnabled", Type: "boolean", Default: false},
			{Name: "willTopic", Type: "string"},
			{Name: "willPayload", Type: "string"},
			{Name: "willQos", Type: "number", Default: 0},
			{Name: "willRetain", Type: "boolean", Default: false},
			session.ProxyConfigFields(),
		},
	}
}

type Config struct {
	URL        string `json:"url"`
	Version    string `json:"version"`
	ClientID   string `json:"clientId"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	CleanStart bool   `json:"cleanStart"`
	KeepAlive  int    `json:"keepAlive"`
	// SessionExpiryInterval 仅用于 5.0，单位秒；0xFFFFFFFF 表示会话永不过期。
	// 3.1/3.1.1 的会话保留由 CleanStart（CleanSession）单独控制。
	SessionExpiryInterval uint32 `json:"sessionExpiryInterval"`
	SkipTLSVerify         bool   `json:"skipTlsVerify"`
	// AutoReconnect 是否在断线后由客户端持续自动重连。true 时会话保持、前端
	// 按钮不复位；false 时断线即终结，驱动上报 close 让按钮复位、Manager 回收会话。
	// 用指针区分「未配置」：缺省值 3.1/3.1.1 为 false，5.0 为 true
	// （autopaho 本身就会持续重连）。注意 autopaho 没有关闭重连的开关，5.0 的
	// false 是用 close 语义等效实现的：上报 close 后会话被回收、Close 取消连接
	// ctx，后台重连随之停止。
	AutoReconnect *bool           `json:"autoReconnect"`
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
		return nil, fmt.Errorf("MQTT URL is required")
	}
	if cfg.Version == "" {
		cfg.Version = "3.1.1"
	}
	if cfg.Version != "3.1" && cfg.Version != "3.1.1" && cfg.Version != "5.0" {
		return nil, fmt.Errorf("unsupported MQTT version %q", cfg.Version)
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
			return nil, fmt.Errorf("will topic is required when the will message is enabled")
		}
		if cfg.WillQoS > 2 {
			return nil, fmt.Errorf("will QoS must be 0, 1 or 2")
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
	id       string
	version  string
	emit     session.EventHandler
	legacy   paho.Client
	v5       *paho5.ConnectionManager
	v5Cancel context.CancelFunc
	// legacyDialCancel 仅 AutoReconnect=true 时非空：此时拨号 ctx 由独立生命周期
	// 承载，Close 时取消以中止可能仍在进行的后台重连。
	legacyDialCancel context.CancelFunc
	closeOnce        sync.Once // Close 幂等
	// linkDown 记录「会话仍存活但底层连接已断、库正在后台重连」这一中间状态，
	// 用于去重：只在状态翻转时上报一次链路事件，避免重连期间刷屏。
	linkDown atomic.Bool
	// closeEmitOnce 保证被动断开的 close 事件只上报一次。只有「关闭自动重连」
	// 的会话才会上报 close（legacy 通过 ConnectionLostHandler，v5 通过 onDisconnect）；
	// 开启自动重连时库会自行恢复连接，视为「连接未终结」，不上报 close。
	closeEmitOnce sync.Once
	// subscriptions 记录客户端主动订阅的主题及 QoS，供自动重连成功后重新下发。
	// autopaho 与未开启 ResumeSubs 的 legacy 客户端都不维护订阅表，服务端在
	// CleanStart 或会话过期后不会保留订阅；Send 与重连回调并发访问，须加锁。
	subMu         sync.Mutex
	subscriptions map[string]byte
}

func (s *Session) ID() string     { return s.id }
func (s *Session) Driver() string { return "mqtt" }

func (s *Session) Send(ctx context.Context, raw json.RawMessage) error {
	var p struct {
		Action       string `json:"action"`
		Topic        string `json:"topic"`
		Payload      string `json:"payload"`
		QoS          *byte  `json:"qos"` // 统一 QoS 字段，优先由 subscribeQos / publishQos 覆盖
		SubscribeQoS *byte  `json:"subscribeQos"`
		PublishQoS   *byte  `json:"publishQos"`
		Retain       bool   `json:"retain"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if p.Topic == "" {
		return fmt.Errorf("topic is required")
	}
	switch strings.ToLower(p.Action) {
	case "subscribe":
		qos := qosValue(p.SubscribeQoS, p.QoS)
		if qos > 2 {
			return fmt.Errorf("subscribe QoS must be 0, 1 or 2")
		}
		if s.version == "5.0" {
			_, err := s.v5.Subscribe(ctx, &paho5msg.Subscribe{Subscriptions: []paho5msg.SubscribeOptions{{Topic: p.Topic, QoS: qos}}})
			if err != nil {
				return err
			}
		} else if err := waitToken(ctx, s.legacy.Subscribe(p.Topic, qos, nil)); err != nil {
			return err
		}
		s.addSubscription(p.Topic, qos)
		s.emitJSON(session.EventMessage, "out", map[string]any{"action": "subscribe", "topic": p.Topic, "qos": qos})
	case "unsubscribe":
		if s.version == "5.0" {
			_, err := s.v5.Unsubscribe(ctx, &paho5msg.Unsubscribe{Topics: []string{p.Topic}})
			if err != nil {
				return err
			}
		} else if err := waitToken(ctx, s.legacy.Unsubscribe(p.Topic)); err != nil {
			return err
		}
		s.removeSubscription(p.Topic)
		s.emitJSON(session.EventMessage, "out", map[string]any{"action": "unsubscribe", "topic": p.Topic})
	case "publish":
		qos := qosValue(p.PublishQoS, p.QoS)
		if qos > 2 {
			return fmt.Errorf("publish QoS must be 0, 1 or 2")
		}
		if s.version == "5.0" {
			_, err := s.v5.Publish(ctx, &paho5msg.Publish{Topic: p.Topic, Payload: []byte(p.Payload), QoS: qos, Retain: p.Retain})
			if err != nil {
				return err
			}
		} else if err := waitToken(ctx, s.legacy.Publish(p.Topic, qos, p.Retain, p.Payload)); err != nil {
			return err
		}
		s.emitJSON(session.EventMessage, "out", map[string]any{"action": "publish", "topic": p.Topic, "payload": p.Payload, "qos": qos, "retain": p.Retain})
	default:
		return fmt.Errorf("unsupported MQTT action %q", p.Action)
	}
	return nil
}

// waitToken 等待 legacy paho 操作完成，同时尊重调用方 ctx：库的 token.Wait()
// 在没有 WriteTimeout 或 broker 不 ACK 时会无限阻塞，不能让 RPC 一起挂死。
func waitToken(ctx context.Context, token paho.Token) error {
	select {
	case <-token.Done():
		return token.Error()
	case <-ctx.Done():
		return ctx.Err()
	}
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
		} else if s.legacy != nil {
			// 即使当前未连通也要调用：AutoReconnect=true 时它会中止后台重连循环。
			s.legacy.Disconnect(250)
		}
		if s.legacyDialCancel != nil {
			s.legacyDialCancel()
		}
	})
	return err
}

func (s *Session) addSubscription(topic string, qos byte) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	if s.subscriptions == nil {
		s.subscriptions = make(map[string]byte)
	}
	s.subscriptions[topic] = qos
}

func (s *Session) removeSubscription(topic string) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	delete(s.subscriptions, topic)
}

// snapshotSubscriptions 按主题排序返回订阅快照，避免持锁进行网络 I/O。
func (s *Session) snapshotSubscriptions() []paho5msg.SubscribeOptions {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	subs := make([]paho5msg.SubscribeOptions, 0, len(s.subscriptions))
	for topic, qos := range s.subscriptions {
		subs = append(subs, paho5msg.SubscribeOptions{Topic: topic, QoS: qos})
	}
	sort.Slice(subs, func(i, j int) bool { return subs[i].Topic < subs[j].Topic })
	return subs
}

// resubscribeV5 在重连成功后重新下发客户端订阅。autopaho 不保存订阅表，
// 重连若使用 CleanStart 或新会话，服务端订阅会丢失。
func (s *Session) resubscribeV5(ctx context.Context, cm *paho5.ConnectionManager) {
	subs := s.snapshotSubscriptions()
	if len(subs) == 0 {
		return
	}
	if _, err := cm.Subscribe(ctx, &paho5msg.Subscribe{Subscriptions: subs}); err != nil {
		s.emitError(fmt.Errorf("failed to restore subscriptions after reconnect: %w", err))
	}
}

// resubscribeLegacy 在重连成功后逐条重新下发客户端订阅。
func (s *Session) resubscribeLegacy(client paho.Client) {
	for _, sub := range s.snapshotSubscriptions() {
		if token := client.Subscribe(sub.Topic, sub.QoS, nil); token.Wait() && token.Error() != nil {
			s.emitError(fmt.Errorf("failed to restore subscription %s after reconnect: %w", sub.Topic, token.Error()))
		}
	}
}

// autoReconnect 返回生效值。未显式配置时：3.1/3.1.1 关闭（断线即终结会话），
// 5.0 开启（autopaho 的固有行为）。
func (c Config) autoReconnect() bool {
	if c.AutoReconnect != nil {
		return *c.AutoReconnect
	}
	return c.Version == "5.0"
}

func openLegacy(ctx context.Context, id string, cfg Config, emit session.EventHandler) (session.Session, error) {
	autoReconnect := cfg.autoReconnect()
	o := paho.NewClientOptions().AddBroker(cfg.URL).SetClientID(cfg.ClientID).SetUsername(cfg.Username).SetPassword(cfg.Password)
	o.SetCleanSession(cfg.CleanStart).SetKeepAlive(time.Duration(cfg.KeepAlive) * time.Second).SetAutoReconnect(autoReconnect)
	o.SetProtocolVersion(map[string]uint{"3.1": 3, "3.1.1": 4}[cfg.Version])
	// 默认 30s 的 CONNACK 等待会让失败的后台连接 goroutine 多存活 20s；
	// 与整体 connectTimeout 对齐，保证 Open 返回后 goroutine 很快退出。
	o.SetConnectTimeout(connectTimeout)
	// paho 默认 WriteTimeout=0（永不超时），网络写阻塞会让后台 goroutine 挂死；
	// 与连接阶段共用 connectTimeout，给阻塞写一个上界。
	o.SetWriteTimeout(connectTimeout)
	if cfg.WillEnabled {
		o.SetWill(cfg.WillTopic, cfg.WillPayload, cfg.WillQoS, cfg.WillRetain)
	}
	if u, _ := parseBrokerURL(cfg.URL); u.Scheme == "mqtts" {
		o.SetTLSConfig(&tls.Config{InsecureSkipVerify: cfg.SkipTLSVerify, ServerName: u.Hostname()}) // #nosec G402 -- 用户显式选择跳过证书校验
	}
	s := &Session{id: id, version: cfg.Version, emit: emit}
	// 拨号 ctx 的基准。AutoReconnect=false 时连接生命周期止于本次 Open，直接用
	// RPC ctx 即可：网关在 Open 返回后 cancel 它，仍在拨号的 goroutine 会立即中止。
	// AutoReconnect=true 时连接要活到 Session.Close，期间库会在后台反复重连，而
	// 那时 RPC ctx 早已被 cancel —— 必须换成独立生命周期的 ctx，否则每次重连都会
	// 立刻失败（表现为「开了自动重连却永远连不回来」）。
	dialBaseCtx := ctx
	if autoReconnect {
		dialBaseCtx, s.legacyDialCancel = context.WithCancel(context.Background())
	}
	if cfg.Proxy.Enabled() {
		// 自定义拨号完全替换库内建连（含库内的 env 代理逻辑）。钩子收到的是原始
		// broker URL，scheme 仍是 mqtts —— 转换在库内 openConnection 里，已被我们绕过。
		proxyCfg := cfg.Proxy
		proxyCfg.Timeout = connectTimeout
		o.SetCustomOpenConnectionFn(func(uri *url.URL, opt paho.ClientOptions) (net.Conn, error) {
			// 不能用 context.Background()：x/net 的 socks 实现在 ctx == Background
			// 时不启动 ctx.Done 监听，静默 SOCKS5 代理会让这个后台连接 goroutine
			// 永久挂起、连接不释放。dialBaseCtx 是限时/可取消的：首次连接受 RPC
			// ctx 约束，自动重连时受独立的生命周期 ctx 约束，Close 可立即中止。
			dialCtx, cancel := context.WithTimeout(dialBaseCtx, connectTimeout)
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
	o.SetDefaultPublishHandler(func(_ paho.Client, m paho.Message) {
		s.emitJSON(session.EventMessage, "in", map[string]any{"topic": m.Topic(), "payload": string(m.Payload()), "qos": m.Qos(), "retain": m.Retained()})
	})
	// 连接丢失回调（只会在被动断开时触发：主动 Disconnect 走 Disconnecting 状态，
	// 库内部会直接跳过该回调）。
	//   - AutoReconnect=false：连接即终结、无法自行恢复，上报 close 让前端复位按钮、
	//     Manager 回收会话。
	//   - AutoReconnect=true：库会持续重连（与 v5 autopaho 一致），不上报 close，
	//     避免把「重连中」误判为「已断开」；上报链路状态，让界面能提示
	//     「连接已中断，正在自动重连」。
	o.SetConnectionLostHandler(func(_ paho.Client, err error) {
		if err != nil {
			s.emitError(err)
		}
		if autoReconnect {
			// 库会自行重连：会话与按钮保持，只把「链路已断」告知界面。
			s.emitLinkState(true)
			return
		}
		s.emitClose()
	})
	// 每次（重）连成功都会触发，包括首次连接。首次时链路状态本来就是 up，
	// emitLinkState 会因状态未翻转而跳过；重连成功时它负责把状态复位并恢复订阅。
	// 首次连接时订阅表为空，不会重复下发。
	o.SetOnConnectHandler(func(c paho.Client) {
		s.emitLinkState(false)
		s.resubscribeLegacy(c)
	})
	client := paho.NewClient(o)
	token := client.Connect()
	if !token.WaitTimeout(connectTimeout) {
		if s.legacyDialCancel != nil {
			s.legacyDialCancel()
		}
		return nil, fmt.Errorf("MQTT connect timed out")
	}
	if err := token.Error(); err != nil {
		if s.legacyDialCancel != nil {
			s.legacyDialCancel()
		}
		return nil, err
	}
	s.legacy = client
	s.emitJSON(session.EventMessage, "in", map[string]any{"connected": true, "version": cfg.Version})
	return s, nil
}

func openV5(ctx context.Context, id string, cfg Config, emit session.EventHandler) (session.Session, error) {
	u, _ := parseBrokerURL(cfg.URL)
	useTLS := u.Scheme == "mqtts"
	autoReconnect := cfg.autoReconnect()
	var s *Session
	// autopaho 的 ConnectionManager 在连接丢失后必定重连，库本身没有「关闭自动
	// 重连」的开关。AutoReconnect=true（5.0 缺省）时只提示 error，不上报 close，
	// 按钮保持已连接、重连成功后自动恢复；false 时用 close 语义等效实现：上报
	// close 后 Manager 回收会话并调用 Close，取消连接 ctx 即彻底停止后台重连。
	onDisconnect := func(err error) {
		if s == nil {
			return
		}
		if err != nil {
			s.emitError(err)
		}
		if autoReconnect {
			// autopaho 必定重连：会话与按钮保持，只把「链路已断」告知界面。
			s.emitLinkState(true)
			return
		}
		s.emitClose()
	}
	cc := paho5msg.ClientConfig{ClientID: cfg.ClientID, OnPublishReceived: []func(paho5msg.PublishReceived) (bool, error){func(pr paho5msg.PublishReceived) (bool, error) {
		if s != nil {
			s.emitJSON(session.EventMessage, "in", map[string]any{"topic": pr.Packet.Topic, "payload": string(pr.Packet.Payload), "qos": pr.Packet.QoS, "retain": pr.Packet.Retain})
		}
		return true, nil
	}}, OnClientError: onDisconnect,
		// 服务端主动 DISCONNECT 时 autopaho 不会回调 OnClientError，只走这里，
		// 必须一并处理，否则「关闭自动重连」会漏掉这类断连。
		OnServerDisconnect: func(d *paho5msg.Disconnect) {
			reason := byte(0)
			if d != nil {
				reason = d.ReasonCode
			}
			onDisconnect(fmt.Errorf("server requested disconnect (reason: %d)", reason))
		}}
	if useTLS {
		u.Scheme = "tls"
	}
	ac := paho5.ClientConfig{
		ServerUrls:                    []*url.URL{u},
		KeepAlive:                     uint16(cfg.KeepAlive),
		CleanStartOnInitialConnection: cfg.CleanStart,
		SessionExpiryInterval:         cfg.SessionExpiryInterval,
		ClientConfig:                  cc,
	}
	// 重连成功（含首次连接）时复位链路状态并恢复订阅。首次连接时 s 可能尚未
	// 赋值且订阅表为空，回调会安全跳过；AwaitConnection 可能先于本回调返回。
	ac.OnConnectionUp = func(cm *paho5.ConnectionManager, _ *paho5msg.Connack) {
		if s == nil {
			return
		}
		s.emitLinkState(false)
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		defer cancel()
		s.resubscribeV5(ctx, cm)
	}
	ac.SetUsernamePassword(cfg.Username, []byte(cfg.Password))
	if cfg.WillEnabled {
		ac.SetWillMessage(cfg.WillTopic, []byte(cfg.WillPayload), cfg.WillQoS, cfg.WillRetain)
	}
	if useTLS {
		ac.TlsCfg = &tls.Config{InsecureSkipVerify: cfg.SkipTLSVerify, ServerName: u.Hostname()} // #nosec G402 -- 用户显式选择跳过证书校验
	}
	if cfg.Proxy.Enabled() {
		// 自定义拨号完全替换库内建连。openV5 会将 mqtts 改写成 tls，所以这里判 tls。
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
		return nil, fmt.Errorf("MQTT URL must be mqtt://host:port or mqtts://host:port")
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

// emitClose 上报一次被动断开的 close 事件（仅当关闭了自动重连）。
// 主动 Close() 走 Disconnect 路径，库不会回调断连处理，故不会重复；
// once 保证即便回调被多次调用（如 v5 的 error + serverDisconnect）也只上报一次。
func (s *Session) emitClose() {
	s.closeEmitOnce.Do(func() {
		s.emit(session.Event{SessionID: s.id, Driver: "mqtt", Type: session.EventClose, Time: time.Now()})
	})
}

// emitLinkState 上报「底层连接断开 / 已恢复」的链路状态（不带 close 语义）。
// 开启自动重连时会话一直存活、按钮保持「已连接」，用户无法从界面上看出中途断过；
// 该事件让状态条能提示「连接已中断，正在自动重连」。仅在状态真正翻转时发送。
func (s *Session) emitLinkState(down bool) {
	if s.linkDown.Swap(down) == down {
		return
	}
	state := "up"
	if down {
		state = "down"
	}
	s.emitJSON(session.EventMessage, "none", map[string]any{"linkState": state})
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
