package wsdriver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/liuchun2000/webutils/internal/netproxy"
	"github.com/liuchun2000/webutils/internal/session"
)

type Driver struct{}

const maxHeartbeatMs = 3_600_000

// dialTimeout 是 session.create 阶段「代理拨号 + WS 协议握手」的上限。
// 网关 ctx 有 120s deadline，不显式收紧会让静默代理把连接挂到两分钟。
// 声明为变量便于单测注入更短的值；生产使用 netproxy.DefaultDialTimeout。
var dialTimeout = netproxy.DefaultDialTimeout

func New() *Driver             { return &Driver{} }
func (d *Driver) Name() string { return "ws" }

func (d *Driver) Describe() session.Description {
	return session.Description{
		Name: "ws", Label: "WebSocket", SupportsProxy: true,
		Config: []session.ConfigField{
			{Name: "url", Type: "string", Required: true},
			{Name: "mode", Type: "string", Default: "message", Enum: []string{"message", "shell"}},
			{Name: "headers", Type: "object"},
			{Name: "heartbeatMs", Type: "number", Default: 0},
			{Name: "heartbeatMessage", Type: "string"},
			{Name: "heartbeatResponse", Type: "string"},
			{Name: "showHeartbeat", Type: "boolean", Default: false},
			session.ProxyConfigFields(),
		},
	}
}

type Config struct {
	URL               string            `json:"url"`
	Mode              string            `json:"mode"`
	Headers           map[string]string `json:"headers"`
	HeartbeatMs       int               `json:"heartbeatMs"`
	HeartbeatMessage  string            `json:"heartbeatMessage"`
	HeartbeatResponse string            `json:"heartbeatResponse"`
	ShowHeartbeat     bool              `json:"showHeartbeat"`
	Proxy             netproxy.Config   `json:"proxy"`
}

func (d *Driver) Open(ctx context.Context, id string, raw json.RawMessage, emit session.EventHandler) (session.Session, error) {
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	if cfg.URL == "" {
		return nil, fmt.Errorf("url is required")
	}
	if cfg.HeartbeatMs > maxHeartbeatMs {
		return nil, fmt.Errorf("heartbeatMs must not exceed %d", maxHeartbeatMs)
	}
	if !strings.HasPrefix(cfg.URL, "ws://") && !strings.HasPrefix(cfg.URL, "wss://") {
		return nil, fmt.Errorf("URL must use ws:// or wss://")
	}
	if cfg.Mode == "" {
		cfg.Mode = "message"
	}
	if cfg.Mode != "message" && cfg.Mode != "shell" {
		return nil, fmt.Errorf("mode must be message or shell")
	}
	if cfg.Mode == "shell" {
		cfg.ShowHeartbeat = false
		if cfg.HeartbeatResponse == "" {
			cfg.HeartbeatResponse = "pong"
		}
	}
	header := http.Header{}
	for k, v := range cfg.Headers {
		header.Set(k, v)
	}
	if err := cfg.Proxy.Validate(); err != nil {
		return nil, err
	}
	// 把网关 120s 的 session.create ctx 收紧到拨号上限；WebsocketDialer
	// 会同时把它用作握手超时，避免「代理通了但目标静默」继续转圈。
	cfg.Proxy.Timeout = dialTimeout
	dialer, err := netproxy.WebsocketDialer(cfg.Proxy)
	if err != nil {
		return nil, err
	}
	conn, _, err := dialer.DialContext(ctx, cfg.URL, header)
	if err != nil {
		return nil, err
	}
	s := &Session{id: id, c: conn, emit: emit, cfg: cfg, done: make(chan struct{})}
	go s.readLoop()
	if cfg.HeartbeatMs > 0 {
		go s.heartbeatLoop()
	}
	return s, nil
}

type Session struct {
	id                string
	c                 *websocket.Conn
	emit              session.EventHandler
	cfg               Config
	done              chan struct{}
	once              sync.Once
	closeEmitOnce     sync.Once
	writeMu           sync.Mutex
	pendingHeartbeats atomic.Int64
}

func (s *Session) ID() string     { return s.id }
func (s *Session) Driver() string { return "ws" }
func (s *Session) Send(_ context.Context, raw json.RawMessage) error {
	var p struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if err := s.write(p.Message); err != nil {
		return err
	}
	s.emitFrame("out", []byte(p.Message), websocket.TextMessage, isHeartbeatMessage(s.cfg, websocket.TextMessage, []byte(p.Message)))
	s.emitEvent("message", "out", map[string]any{"message": p.Message, "heartbeat": false})
	return nil
}
func (s *Session) write(v string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.c.WriteMessage(websocket.TextMessage, []byte(v))
}
func (s *Session) readLoop() {
	for {
		kind, b, err := s.c.ReadMessage()
		if err != nil {
			s.failConnection(err)
			return
		}
		s.emitFrame("in", b, kind, isHeartbeatMessage(s.cfg, kind, b))
		if s.cfg.Mode == "shell" {
			if suppressShellControlMessage(s.cfg, kind, b) {
				continue
			}
		} else if !s.cfg.ShowHeartbeat {
			message := string(b)
			if kind == websocket.TextMessage && (s.cfg.HeartbeatMessage == message || s.cfg.HeartbeatResponse == message) && s.consumePendingHeartbeat() {
				continue
			}
		}
		s.emitEvent("message", "in", map[string]any{"message": string(b), "binary": kind == websocket.BinaryMessage})
	}
}

func suppressShellControlMessage(cfg Config, kind int, data []byte) bool {
	if kind != websocket.TextMessage {
		return false
	}
	return isShellControlMessage(cfg, string(data))
}

func isHeartbeatMessage(cfg Config, kind int, data []byte) bool {
	if kind != websocket.TextMessage {
		return false
	}
	message := string(data)
	return message == cfg.HeartbeatMessage || message == cfg.HeartbeatResponse || message == "ping" || message == "pong"
}

func isShellControlMessage(cfg Config, message string) bool {
	if message == cfg.HeartbeatMessage || message == cfg.HeartbeatResponse || message == "ping" || message == "pong" {
		return true
	}
	var control struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal([]byte(message), &control); err != nil {
		return false
	}
	switch strings.ToLower(control.Type) {
	case "resize", "ping", "pong", "heartbeat", "heartbeat_response", "heartbeat-response":
		return true
	default:
		return false
	}
}
func (s *Session) heartbeatLoop() {
	t := time.NewTicker(time.Duration(s.cfg.HeartbeatMs) * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			if !s.cfg.ShowHeartbeat {
				s.pendingHeartbeats.Add(1)
			}
			if err := s.write(s.cfg.HeartbeatMessage); err != nil {
				if !s.cfg.ShowHeartbeat {
					s.pendingHeartbeats.Add(-1)
				}
				// 写失败说明连接已经不可用：与读端断开同样处理，否则只剩读端
				// 静默卡死时（半开连接）前端永远等不到 close。
				s.failConnection(err)
				return
			}
			if s.cfg.ShowHeartbeat {
				s.emitEvent("message", "out", map[string]any{"message": s.cfg.HeartbeatMessage, "heartbeat": true})
			}
			s.emitFrame("out", []byte(s.cfg.HeartbeatMessage), websocket.TextMessage, true)
		}
	}
}

func (s *Session) consumePendingHeartbeat() bool {
	for pending := s.pendingHeartbeats.Load(); pending > 0; pending = s.pendingHeartbeats.Load() {
		if s.pendingHeartbeats.CompareAndSwap(pending, pending-1) {
			return true
		}
	}
	return false
}

// failConnection 处理「连接已不可用」：主动 Close 时静默退出；被动断开
// （服务端关闭、网络中断、心跳写失败）时上报一次 error 再上报 close，
// 让前端连接按钮复位为可重连、Manager 回收会话。
// 缺少 close 会让前端一直停在「断开」状态，必须手动点一次才能重新连接。
func (s *Session) failConnection(err error) {
	select {
	case <-s.done:
		return
	default:
	}
	if err != nil {
		s.emitEvent("error", "none", map[string]string{"message": err.Error()})
	}
	s.emitClose()
}

// emitClose 只上报一次 close：读循环与心跳循环可能同时判定连接失效。
func (s *Session) emitClose() {
	s.closeEmitOnce.Do(func() {
		s.emit(session.Event{SessionID: s.id, Driver: "ws", Type: session.EventClose, Time: time.Now()})
	})
}

func (s *Session) emitEvent(typ, dir string, data any) {
	b, _ := json.Marshal(data)
	s.emit(session.Event{SessionID: s.id, Driver: "ws", Type: typ, Direction: dir, Time: time.Now(), Data: b})
}

func (s *Session) emitFrame(dir string, payload []byte, kind int, heartbeat bool) {
	message := string(payload)
	data := map[string]any{
		"message":   message,
		"bytes":     len(payload),
		"binary":    kind == websocket.BinaryMessage,
		"heartbeat": heartbeat,
		"control":   kind == websocket.TextMessage && isShellControlMessage(s.cfg, message),
	}
	if kind == websocket.BinaryMessage {
		data["base64"] = base64.StdEncoding.EncodeToString(payload)
	}
	s.emitEvent("frame", dir, data)
}
func (s *Session) Close() error {
	var err error
	s.once.Do(func() {
		close(s.done)
		s.writeMu.Lock()
		err = s.c.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
		s.writeMu.Unlock()
		_ = s.c.Close()
	})
	return err
}
