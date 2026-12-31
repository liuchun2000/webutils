// Package gateway 实现 WebSocket RPC 网关。
// 前端与本地服务的唯一通信通道：一个 WS 连接承载所有会话的请求与事件推送。
//
// 线路协议（JSON）：
//
//	客户端 → 服务端:  {"id":1,"method":"session.create","params":{...}}
//	服务端 → 客户端:  {"id":1,"ok":true,"result":{...}}
//	                  {"id":1,"ok":false,"error":"..."}
//	服务端推送:       {"event":"session.event","data":{...Event}}
package gateway

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/liuchun2000/webutils/internal/session"
)

const (
	writeWait  = 10 * time.Second
	pongWait   = 60 * time.Second
	pingPeriod = (pongWait * 9) / 10

	// ProtocolVersion 是 WS RPC 线路协议版本，随 info 与 /api/info 暴露给客户端。
	ProtocolVersion = "1"
)

type request struct {
	ID     uint64          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type response struct {
	ID     uint64          `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type push struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
}

// connWrap 一条前端连接：串行化写出。
type connWrap struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
}

func (c *connWrap) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.conn.WriteMessage(websocket.TextMessage, b)
}

// rpcHandler 是单个 RPC 方法的处理函数，由 Gateway.handlers 按方法名索引。
type rpcHandler func(ctx context.Context, connID string, req *request) (json.RawMessage, error)

// Gateway 是 WS RPC 网关：维护连接表，并把会话事件路由回创建它的连接。
type Gateway struct {
	manager  *session.Manager
	info     ServerInfo
	handlers map[string]rpcHandler

	mu     sync.Mutex
	conns  map[string]*connWrap
	nextID atomic.Int64
}

type ServerInfo struct {
	Version         string   `json:"version"`
	ProtocolVersion string   `json:"protocolVersion"`
	Drivers         []string `json:"drivers"`
}

func New(m *session.Manager, info ServerInfo) *Gateway {
	if info.ProtocolVersion == "" {
		info.ProtocolVersion = ProtocolVersion
	}
	g := &Gateway{manager: m, info: info, conns: make(map[string]*connWrap)}
	g.handlers = map[string]rpcHandler{
		"ping":             g.handlePing,
		"info":             g.handleInfo,
		"drivers.describe": g.handleDriversDescribe,
		"ssh.knownHosts":   g.handleSshKnownHosts,
		"session.create":   g.handleSessionCreate,
		"session.send":     g.handleSessionSend,
		"session.close":    g.handleSessionClose,
	}
	// 全局只注册一次事件回调；路由依据 manager 内记录的会话归属。
	m.SetEventHandler(g.onSessionEvent)
	return g
}

// Info 返回服务端版本与驱动列表，供 HTTP /api/info 与 WS info 共用。
func (g *Gateway) Info() ServerInfo { return g.info }

// onSessionEvent 把会话事件推送给创建该会话的连接。
func (g *Gateway) onSessionEvent(e session.Event) {
	owner := g.manager.OwnerOf(e.SessionID)
	g.mu.Lock()
	c := g.conns[owner]
	g.mu.Unlock()
	if c == nil {
		return
	}
	data, err := json.Marshal(e)
	if err != nil {
		return
	}
	if err := c.send(push{Event: "session.event", Data: data}); err != nil {
		log.Printf("[gateway] push event: %v", err)
	}
}

// Shutdown 关闭全部已建立的 WS 连接，用于进程退出时触发各连接的会话清理。
// 只负责关闭底层连接；归属会话的回收沿正常断连路径由 readLoop 的 defer 完成。
func (g *Gateway) Shutdown() {
	g.mu.Lock()
	conns := make([]*connWrap, 0, len(g.conns))
	for _, c := range g.conns {
		conns = append(conns, c)
	}
	g.mu.Unlock()
	for _, c := range conns {
		c.writeMu.Lock()
		_ = c.conn.Close()
		c.writeMu.Unlock()
	}
}

// Handler 返回挂载到 /ws 的 http handler。
func (g *Gateway) Handler() http.HandlerFunc {
	upgrader := websocket.Upgrader{
		// 工具只绑定 127.0.0.1，回环接口上的 Origin 一律放行
		// （前端 dev server 端口与生产端口不同，需允许跨端口）。
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	return func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		connID := "c" + strconv.FormatInt(g.nextID.Add(1), 10) + "-" + time.Now().Format("150405.000")
		c := &connWrap{conn: ws}
		g.mu.Lock()
		g.conns[connID] = c
		g.mu.Unlock()
		log.Printf("[gateway] conn %s connected", connID)

		defer func() {
			g.mu.Lock()
			delete(g.conns, connID)
			g.mu.Unlock()
			g.manager.CloseByConn(connID)
			ws.Close()
			log.Printf("[gateway] conn %s closed", connID)
		}()

		g.readLoop(connID, c)
	}
}

func (g *Gateway) readLoop(connID string, c *connWrap) {
	c.conn.SetReadLimit(32 << 20) // 32MB，允许较大的请求体
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})
	go func() {
		ticker := time.NewTicker(pingPeriod)
		defer ticker.Stop()
		for range ticker.C {
			c.writeMu.Lock()
			err := c.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeWait))
			c.writeMu.Unlock()
			if err != nil {
				return
			}
		}
	}()

	for {
		var req request
		if err := c.conn.ReadJSON(&req); err != nil {
			return
		}
		go g.dispatch(connID, c, &req) // 并发处理请求；写出由 writeMu 串行化
	}
}

func (g *Gateway) dispatch(connID string, c *connWrap, req *request) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	result, err := g.handle(ctx, connID, req)
	resp := response{ID: req.ID}
	if err != nil {
		resp.Error = err.Error()
	} else {
		resp.OK = true
		resp.Result = result
	}
	if err := c.send(resp); err != nil {
		log.Printf("[gateway] write response: %v", err)
	}
}

// handle 按方法名分派到已注册的 RPC handler。
func (g *Gateway) handle(ctx context.Context, connID string, req *request) (json.RawMessage, error) {
	h, ok := g.handlers[req.Method]
	if !ok {
		return nil, methodError(req.Method)
	}
	return h(ctx, connID, req)
}

func (g *Gateway) handlePing(context.Context, string, *request) (json.RawMessage, error) {
	return json.RawMessage(`{"pong":true}`), nil
}

func (g *Gateway) handleInfo(context.Context, string, *request) (json.RawMessage, error) {
	b, _ := json.Marshal(g.info)
	return b, nil
}

func (g *Gateway) handleDriversDescribe(context.Context, string, *request) (json.RawMessage, error) {
	b, _ := json.Marshal(map[string]any{"drivers": g.manager.Describe()})
	return b, nil
}

func (g *Gateway) handleSshKnownHosts(context.Context, string, *request) (json.RawMessage, error) {
	keys := g.manager.KnownHosts("ssh")
	if keys == nil {
		keys = map[string]string{}
	}
	b, _ := json.Marshal(map[string]any{"keys": keys})
	return b, nil
}

func (g *Gateway) handleSessionCreate(ctx context.Context, connID string, req *request) (json.RawMessage, error) {
	var p struct {
		Driver string          `json:"driver"`
		Config json.RawMessage `json:"config"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, err
	}
	id, err := g.manager.Create(ctx, connID, p.Driver, p.Config)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(`{"sessionId":"` + id + `"}`), nil
}

func (g *Gateway) handleSessionSend(ctx context.Context, connID string, req *request) (json.RawMessage, error) {
	var p struct {
		SessionID string          `json:"sessionId"`
		Data      json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, err
	}
	if err := g.manager.Send(ctx, connID, p.SessionID, p.Data); err != nil {
		return nil, err
	}
	return json.RawMessage(`{"sent":true}`), nil
}

func (g *Gateway) handleSessionClose(_ context.Context, connID string, req *request) (json.RawMessage, error) {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, err
	}
	if err := g.manager.Close(connID, p.SessionID); err != nil {
		return nil, err
	}
	return json.RawMessage(`{"closed":true}`), nil
}

type methodError string

func (e methodError) Error() string { return "unknown method: " + string(e) }
