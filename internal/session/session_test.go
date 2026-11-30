package session

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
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
