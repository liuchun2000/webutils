package wsdriver

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/liuchun2000/webutils/internal/driverutil"
	"github.com/liuchun2000/webutils/internal/netproxy"
	"github.com/liuchun2000/webutils/internal/session"
)

type Driver struct{}

const maxHeartbeatMs = driverutil.MaxTimeoutMs

// writeWait 是单次 WS 帧写出的上限。gorilla 默认不设写 deadline，
// 对端不读导致发送缓冲写满时会一直阻塞并持住 writeMu（连带卡住 Close）。
// 声明为变量便于单测注入更短的值。
var writeWait = 10 * time.Second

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
			{Name: "skipTlsVerify", Type: "boolean", Default: false},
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
	SkipTLSVerify     bool              `json:"skipTlsVerify"`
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
	}
	// 未单独指定响应文本时，心跳按原样回显处理。
	if cfg.HeartbeatResponse == "" {
		cfg.HeartbeatResponse = cfg.HeartbeatMessage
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
	if cfg.SkipTLSVerify {
		// #nosec G402 -- 用户显式选择跳过证书校验（调试自签名或内网 wss 目标）
		dialer.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	conn, _, err := dialer.DialContext(ctx, cfg.URL, header)
	if err != nil {
		return nil, err
	}
	s := &Session{id: id, c: conn, emit: emit, cfg: cfg, done: make(chan struct{}), pendingResponses: make(map[string]int)}
	go s.readLoop()
	if cfg.HeartbeatMs > 0 {
		go s.heartbeatLoop()
	}
	return s, nil
}

type Session struct {
	id               string
	c                *websocket.Conn
	emit             session.EventHandler
	cfg              Config
	done             chan struct{}
	once             sync.Once
	closeEmitOnce    sync.Once
	writeMu          sync.Mutex
	pendingMu        sync.Mutex
	pendingResponses map[string]int // 已发心跳期望的响应文本 -> 待匹配数量
}

func (s *Session) ID() string     { return s.id }
func (s *Session) Driver() string { return "ws" }
func (s *Session) Send(_ context.Context, raw json.RawMessage) error {
	var p struct {
		Message string `json:"message"`
		Binary  bool   `json:"binary"`
		Base64  string `json:"base64"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	kind := websocket.TextMessage
	payload := []byte(p.Message)
	if p.Binary {
		decoded, err := base64.StdEncoding.DecodeString(p.Base64)
		if err != nil {
			return fmt.Errorf("invalid base64 payload: %w", err)
		}
		kind = websocket.BinaryMessage
		payload = decoded
	}
	if err := s.write(kind, payload); err != nil {
		return err
	}
	s.emitFrame("out", payload, kind, false)
	data := map[string]any{"message": string(payload), "binary": kind == websocket.BinaryMessage, "heartbeat": false}
	if kind == websocket.BinaryMessage {
		data["base64"] = base64.StdEncoding.EncodeToString(payload)
	}
	s.emitEvent("message", "out", data)
	return nil
}
func (s *Session) write(kind int, payload []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.c.SetWriteDeadline(time.Now().Add(writeWait))
	return s.c.WriteMessage(kind, payload)
}
func (s *Session) readLoop() {
	for {
		kind, b, err := s.c.ReadMessage()
		if err != nil {
			s.failConnection(err)
			return
		}
		heartbeat := s.consumePendingHeartbeat(kind, b)
		s.emitFrame("in", b, kind, heartbeat)
		if heartbeat && !s.cfg.ShowHeartbeat {
			continue
		}
		if s.cfg.Mode == "shell" && isShellControlMessage(kind, b) {
			continue
		}
		data := map[string]any{"message": string(b), "binary": kind == websocket.BinaryMessage, "heartbeat": false}
		if kind == websocket.BinaryMessage {
			data["base64"] = base64.StdEncoding.EncodeToString(b)
		}
		s.emitEvent("message", "in", data)
	}
}

// isShellControlMessage 只屏蔽终端控制帧；业务文本（含 ping/pong 等内容）
// 一律交给终端输出，心跳响应由 pendingResponses 单独匹配。
func isShellControlMessage(kind int, data []byte) bool {
	if kind != websocket.TextMessage {
		return false
	}
	var control struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &control); err != nil {
		return false
	}
	return strings.EqualFold(control.Type, "resize")
}

func (s *Session) heartbeatLoop() {
	t := time.NewTicker(time.Duration(s.cfg.HeartbeatMs) * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
			s.addPendingHeartbeat(s.cfg.HeartbeatResponse)
			if err := s.write(websocket.TextMessage, []byte(s.cfg.HeartbeatMessage)); err != nil {
				s.consumePendingHeartbeat(websocket.TextMessage, []byte(s.cfg.HeartbeatResponse))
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

func (s *Session) addPendingHeartbeat(response string) {
	if response == "" {
		return
	}
	s.pendingMu.Lock()
	s.pendingResponses[response]++
	s.pendingMu.Unlock()
}

// consumePendingHeartbeat 仅消费与已发心跳期望响应一致的文本帧，
// 避免按字面值一刀切吞掉业务消息。
func (s *Session) consumePendingHeartbeat(kind int, data []byte) bool {
	if kind != websocket.TextMessage || len(data) == 0 {
		return false
	}
	key := string(data)
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	if s.pendingResponses[key] <= 0 {
		return false
	}
	s.pendingResponses[key]--
	if s.pendingResponses[key] == 0 {
		delete(s.pendingResponses, key)
	}
	return true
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
		"control":   isShellControlMessage(kind, payload),
	}
	if kind == websocket.BinaryMessage {
		data["base64"] = base64.StdEncoding.EncodeToString(payload)
	}
	s.emitEvent(session.EventFrame, dir, data)
}
func (s *Session) Close() error {
	var err error
	s.once.Do(func() {
		close(s.done)
		s.writeMu.Lock()
		_ = s.c.SetWriteDeadline(time.Now().Add(writeWait))
		err = s.c.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
		s.writeMu.Unlock()
		_ = s.c.Close()
	})
	return err
}
