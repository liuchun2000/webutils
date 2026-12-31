// Package session 定义统一的会话抽象。
// 所有协议驱动（http/ssh/mqtt/kafka/tcp...）都实现同一套 Session 接口，
// 事件统一以 Event 流的形式向上（网关 → 前端）传递。
package session

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// EventType 会话事件类型。
const (
	EventOpen    = "open"
	EventMessage = "message"
	EventFrame   = "frame"
	EventError   = "error"
	EventClose   = "close"
)

// Event 是驱动向上抛出的统一事件。
// Data 的具体结构由各驱动自定义（前端按 type + driver 解读）。
type Event struct {
	SessionID string          `json:"sessionId"`
	Driver    string          `json:"driver"`
	Type      string          `json:"type"`
	Direction string          `json:"direction,omitempty"` // "out" | "in" | "none"
	Data      json.RawMessage `json:"data,omitempty"`
	Time      time.Time       `json:"time"`
}

// Session 是一次协议会话的统一抽象。
type Session interface {
	ID() string
	Driver() string
	// Send 提交用户输入；驱动自行解释 payload 并通过事件回推结果。
	Send(ctx context.Context, data json.RawMessage) error
	Close() error
}

// EventHandler 由上层（网关）注册，用于接收所有会话事件。
type EventHandler func(Event)

// KnownHostsReader 是可选接口，由维护主机密钥信任库的驱动实现，供只读查询。
type KnownHostsReader interface {
	KnownHosts() map[string]string
}

// Manager 管理所有活跃会话，并把驱动事件路由给 EventHandler。
type Manager struct {
	reg *Registry

	mu       sync.RWMutex
	sessions map[string]Session
	owners   map[string]string // sessionID -> ownerConnID（网关连接 ID）
	nextID   atomic.Int64
	onEvent  EventHandler
}

func NewManager(reg *Registry) *Manager {
	return &Manager{
		reg:      reg,
		sessions: make(map[string]Session),
		owners:   make(map[string]string),
	}
}

// SetEventHandler 注册全局事件回调（网关启动前调用）。
func (m *Manager) SetEventHandler(h EventHandler) { m.onEvent = h }

// OwnerOf 返回会话所属的网关连接 ID；不存在时返回空串。
func (m *Manager) OwnerOf(sessionID string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.owners[sessionID]
}

// Drivers 返回已注册驱动的名称列表。
func (m *Manager) Drivers() []string { return m.reg.Names() }

// Describe 返回所有驱动的自描述信息。
func (m *Manager) Describe() []Description { return m.reg.Describe() }

// KnownHosts 返回指定驱动的主机密钥信任库副本；驱动未实现 KnownHostsReader 时返回 nil。
func (m *Manager) KnownHosts(driver string) map[string]string {
	d, err := m.reg.Get(driver)
	if err != nil {
		return nil
	}
	r, ok := d.(KnownHostsReader)
	if !ok {
		return nil
	}
	return r.KnownHosts()
}

// Create 新建会话，ownerConnID 标记创建者（网关连接 ID）。
func (m *Manager) Create(ctx context.Context, ownerConnID, driverName string, cfg json.RawMessage) (string, error) {
	d, err := m.reg.Get(driverName)
	if err != nil {
		return "", err
	}
	id := fmt.Sprintf("%s-%d", driverName, m.nextID.Add(1))
	var eventMu sync.Mutex
	ready := false
	var pending []Event
	emit := func(e Event) {
		eventMu.Lock()
		defer eventMu.Unlock()
		if !ready {
			pending = append(pending, e)
			return
		}
		m.emit(e)
		// 驱动上报 close 表示连接已被动断开（如 SSH 远端退出）：会话实际上已终结，
		// 回收映射并释放资源，否则会话表与 owner 表里会残留僵尸条目。
		// 必须在 m.emit 之后回收，保证 close 事件还能路由回创建它的连接。
		if e.Type == EventClose {
			m.reapSession(id)
		}
	}
	s, err := d.Open(ctx, id, cfg, emit)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.sessions[id] = s
	m.owners[id] = ownerConnID
	m.mu.Unlock()
	// 驱动可能在 Open 返回前就收到首屏数据；先登记会话并发布 open，再转发早到事件。
	eventMu.Lock()
	m.emit(Event{SessionID: id, Driver: driverName, Type: EventOpen, Time: time.Now()})
	for _, e := range pending {
		m.emit(e)
		// 早到事件里若含 close（驱动极快断开），同样要回收，避免残留。
		if e.Type == EventClose {
			m.reapSession(id)
		}
	}
	pending = nil
	ready = true
	eventMu.Unlock()
	return id, nil
}

// reapSession 回收一个已由驱动判定为断开的会话：关闭驱动资源并从
// sessions/owners 中移除。它是「驱动侧被动断开」相对于 Manager.Close
// （调用方主动断开）的对应清理路径。用 once 语义保证幂等：主动 Close
// 与被动 close 竞态时，谁先到谁清理，另一个看到会话不存在即可。
func (m *Manager) reapSession(id string) {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if !ok {
		return
	}
	_ = s.Close() // 驱动资源释放；如 SSH 的 ch/client.Close
	m.mu.Lock()
	delete(m.owners, id)
	m.mu.Unlock()
}

// Send 向指定会话提交数据。
func (m *Manager) Send(ctx context.Context, ownerConnID, id string, data json.RawMessage) error {
	m.mu.RLock()
	s, ok := m.sessions[id]
	owner := m.owners[id]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("session %q not found", id)
	}
	if owner != ownerConnID {
		return fmt.Errorf("session access denied")
	}
	return s.Send(ctx, data)
}

// Close 关闭并移除会话。
func (m *Manager) Close(ownerConnID, id string) error {
	m.mu.Lock()
	s, ok := m.sessions[id]
	owner := m.owners[id]
	if ok && owner != ownerConnID {
		m.mu.Unlock()
		return fmt.Errorf("session access denied")
	}
	delete(m.sessions, id)
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("session %q not found", id)
	}
	err := s.Close()
	m.emit(Event{SessionID: id, Driver: s.Driver(), Type: EventClose, Time: time.Now()})
	m.mu.Lock()
	delete(m.owners, id)
	m.mu.Unlock()
	return err
}

// CloseByConn 关闭某个网关连接拥有的全部会话（连接断开时清理）。
func (m *Manager) CloseByConn(ownerConnID string) {
	m.mu.Lock()
	ids := make([]string, 0)
	for id, owner := range m.owners {
		if owner == ownerConnID {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.Close(ownerConnID, id)
	}
}

// CloseAll 关闭全部活跃会话（进程收到退出信号时清理）。
// 与 CloseByConn 并发调用时，后到者看到会话已不存在会直接返回，清理幂等。
func (m *Manager) CloseAll() {
	m.mu.RLock()
	owners := make(map[string]string, len(m.sessions))
	for id := range m.sessions {
		owners[id] = m.owners[id]
	}
	m.mu.RUnlock()
	for id, owner := range owners {
		_ = m.Close(owner, id)
	}
}

func (m *Manager) emit(e Event) {
	if m.onEvent != nil {
		m.onEvent(e)
	}
}
