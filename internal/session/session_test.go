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
