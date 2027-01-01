package session

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type earlyEventDriver struct{}

func (earlyEventDriver) Name() string { return "early" }
func (earlyEventDriver) Open(_ context.Context, id string, _ json.RawMessage, emit EventHandler) (Session, error) {
	emit(Event{SessionID: id, Driver: "early", Type: EventMessage})
	return earlyEventSession{id: id}, nil
}

type earlyEventSession struct{ id string }

func (s earlyEventSession) ID() string                                { return s.id }
func (earlyEventSession) Driver() string                              { return "early" }
func (earlyEventSession) Send(context.Context, json.RawMessage) error { return nil }
func (earlyEventSession) Close() error                                { return nil }

func TestCreatePublishesOpenBeforeEventsEmittedDuringOpen(t *testing.T) {
	registry := NewRegistry()
	registry.Register(earlyEventDriver{})
	manager := NewManager(registry)
	var types []string
	manager.SetEventHandler(func(e Event) { types = append(types, e.Type) })

	if _, err := manager.Create(context.Background(), "owner", "early", nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{EventOpen, EventMessage}; !reflect.DeepEqual(types, want) {
		t.Fatalf("event order = %v, want %v", types, want)
	}
}

func TestCloseEmitsEventBeforeRemovingOwner(t *testing.T) {
	registry := NewRegistry()
	registry.Register(earlyEventDriver{})
	manager := NewManager(registry)
	var ownerDuringClose string
	manager.SetEventHandler(func(e Event) {
		if e.Type == EventClose {
			ownerDuringClose = manager.OwnerOf(e.SessionID)
		}
	})

	id, err := manager.Create(context.Background(), "owner", "early", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Close("owner", id); err != nil {
		t.Fatal(err)
	}
	if ownerDuringClose != "owner" {
		t.Fatalf("owner during close event = %q, want %q", ownerDuringClose, "owner")
	}
	if owner := manager.OwnerOf(id); owner != "" {
		t.Fatalf("owner after close = %q, want empty", owner)
	}
}

// closeEmittingSession 允许测试在 Open 之外手动触发一次驱动 close 事件，
// 用来模拟 SSH 被动断开（远端退出）等场景。
type closeEmittingSession struct {
	id       string
	emit     EventHandler
	closeErr error
}

func (s *closeEmittingSession) ID() string                                  { return s.id }
func (s *closeEmittingSession) Driver() string                              { return "early" }
func (s *closeEmittingSession) Send(context.Context, json.RawMessage) error { return nil }
func (s *closeEmittingSession) Close() error                                { return s.closeErr }
func (s *closeEmittingSession) reportClose() {
	s.emit(Event{SessionID: s.id, Driver: "early", Type: EventClose, Time: time.Now()})
}

// closeDriver 把创建的会话暴露给测试，便于手动上报被动断开。
type closeDriver struct{ session *closeEmittingSession }

func (d *closeDriver) Name() string { return "early" }
func (d *closeDriver) Open(_ context.Context, id string, _ json.RawMessage, emit EventHandler) (Session, error) {
	d.session = &closeEmittingSession{id: id, emit: emit}
	return d.session, nil
}

func TestDriverCloseEventReapsSession(t *testing.T) {
	registry := NewRegistry()
	driver := &closeDriver{}
	registry.Register(driver)
	manager := NewManager(registry)

	var closeEvents int
	manager.SetEventHandler(func(e Event) {
		if e.Type == EventClose {
			closeEvents++
		}
	})

	id, err := manager.Create(context.Background(), "owner", "early", nil)
	if err != nil {
		t.Fatal(err)
	}
	if manager.OwnerOf(id) != "owner" {
		t.Fatalf("owner before close = %q, want owner", manager.OwnerOf(id))
	}

	// 驱动上报被动断开：应推送一次 close 事件并回收会话/owner。
	driver.session.reportClose()

	if closeEvents != 1 {
		t.Fatalf("close events = %d, want 1", closeEvents)
	}
	if owner := manager.OwnerOf(id); owner != "" {
		t.Fatalf("owner after driver close = %q, want empty", owner)
	}
	if err := manager.Send(context.Background(), "owner", id, nil); err == nil {
		t.Fatal("Send to reaped session should fail")
	}
}

func TestCloseByConnAndCloseAll(t *testing.T) {
	registry := NewRegistry()
	driver := &trackedDriver{sessions: make(map[string]*trackedSession)}
	registry.Register(driver)
	manager := NewManager(registry)

	idA, err := manager.Create(context.Background(), "conn-1", "tracked", nil)
	if err != nil {
		t.Fatal(err)
	}
	idB, err := manager.Create(context.Background(), "conn-1", "tracked", nil)
	if err != nil {
		t.Fatal(err)
	}
	idC, err := manager.Create(context.Background(), "conn-2", "tracked", nil)
	if err != nil {
		t.Fatal(err)
	}

	// 连接断开只回收其名下会话，其他连接不受影响。
	manager.CloseByConn("conn-1")
	if manager.OwnerOf(idA) != "" || manager.OwnerOf(idB) != "" {
		t.Fatalf("owners after CloseByConn = %q, %q; want empty", manager.OwnerOf(idA), manager.OwnerOf(idB))
	}
	if !driver.closed(idA) || !driver.closed(idB) {
		t.Fatal("CloseByConn did not Close its sessions")
	}
	if manager.OwnerOf(idC) != "conn-2" || driver.closed(idC) {
		t.Fatal("CloseByConn closed a session owned by another connection")
	}

	// 进程退出路径：CloseAll 关闭剩余全部会话。
	manager.CloseAll()
	if manager.OwnerOf(idC) != "" || !driver.closed(idC) {
		t.Fatal("CloseAll did not close remaining sessions")
	}
}

type trackedDriver struct {
	mu       sync.Mutex
	sessions map[string]*trackedSession
}

func (d *trackedDriver) Name() string { return "tracked" }
func (d *trackedDriver) Open(_ context.Context, id string, _ json.RawMessage, _ EventHandler) (Session, error) {
	s := &trackedSession{id: id}
	d.mu.Lock()
	d.sessions[id] = s
	d.mu.Unlock()
	return s, nil
}
func (d *trackedDriver) closed(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	s, ok := d.sessions[id]
	return ok && s.closed.Load()
}

type trackedSession struct {
	id     string
	closed atomic.Bool
}

func (s *trackedSession) ID() string                                  { return s.id }
func (s *trackedSession) Driver() string                              { return "tracked" }
func (s *trackedSession) Send(context.Context, json.RawMessage) error { return nil }
func (s *trackedSession) Close() error {
	s.closed.Store(true)
	return nil
}

func TestSendAndCloseRejectNonOwner(t *testing.T) {
	registry := NewRegistry()
	registry.Register(earlyEventDriver{})
	manager := NewManager(registry)
	id, err := manager.Create(context.Background(), "owner-a", "early", nil)
	if err != nil {
		t.Fatal(err)
	}

	if err := manager.Send(context.Background(), "owner-b", id, nil); err == nil || err.Error() != "session access denied" {
		t.Fatalf("Send by non-owner error = %v, want session access denied", err)
	}
	if err := manager.Close("owner-b", id); err == nil || err.Error() != "session access denied" {
		t.Fatalf("Close by non-owner error = %v, want session access denied", err)
	}
	if got := manager.OwnerOf(id); got != "owner-a" {
		t.Fatalf("owner after rejected access = %q, want owner-a", got)
	}
	if err := manager.Close("owner-a", id); err != nil {
		t.Fatalf("Close by owner: %v", err)
	}
	if err := manager.Close("owner-a", id); err == nil {
		t.Fatalf("Close missing session error = %v, want an error", err)
	}
}
