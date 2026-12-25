package gateway

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/liuchun2000/webutils/internal/session"
)

type echoDriver struct{}

func (echoDriver) Name() string { return "echo" }
func (echoDriver) Describe() session.Description {
	return session.Description{
		Name: "echo", Label: "Echo",
		Config: []session.ConfigField{{Name: "url", Type: "string", Required: true}},
	}
}
func (echoDriver) Open(_ context.Context, id string, _ json.RawMessage, emit session.EventHandler) (session.Session, error) {
	return &echoSession{id: id, emit: emit}, nil
}

type echoSession struct {
	id   string
	emit session.EventHandler
}

func (s *echoSession) ID() string     { return s.id }
func (s *echoSession) Driver() string { return "echo" }
func (s *echoSession) Send(_ context.Context, data json.RawMessage) error {
	s.emit(session.Event{SessionID: s.id, Driver: "echo", Type: session.EventMessage, Direction: "in", Data: data})
	return nil
}
func (s *echoSession) Close() error { return nil }

func newTestGateway() *Gateway {
	reg := session.NewRegistry()
	reg.Register(echoDriver{})
	return New(session.NewManager(reg), ServerInfo{Version: "1.2.3", Drivers: reg.Names()})
}

func TestHandleInfoAndPing(t *testing.T) {
	g := newTestGateway()
	ctx := context.Background()

	res, err := g.handle(ctx, "c1", &request{Method: "ping"})
	if err != nil || string(res) != `{"pong":true}` {
		t.Fatalf("ping = %s, %v", res, err)
	}

	res, err = g.handle(ctx, "c1", &request{Method: "info"})
	if err != nil {
		t.Fatal(err)
	}
	var info ServerInfo
	if err := json.Unmarshal(res, &info); err != nil {
		t.Fatal(err)
	}
	if info.Version != "1.2.3" || info.ProtocolVersion != ProtocolVersion || len(info.Drivers) != 1 || info.Drivers[0] != "echo" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestHandleDriversDescribe(t *testing.T) {
	g := newTestGateway()
	res, err := g.handle(context.Background(), "c1", &request{Method: "drivers.describe"})
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Drivers []session.Description `json:"drivers"`
	}
	if err := json.Unmarshal(res, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Drivers) != 1 || body.Drivers[0].Name != "echo" || body.Drivers[0].Label != "Echo" || len(body.Drivers[0].Config) != 1 {
		t.Fatalf("unexpected describe result: %+v", body)
	}
}

func TestHandleUnknownMethod(t *testing.T) {
	g := newTestGateway()
	_, err := g.handle(context.Background(), "c1", &request{Method: "nope"})
	if err == nil || !strings.Contains(err.Error(), "unknown method: nope") {
		t.Fatalf("expected unknown method error, got %v", err)
	}
}

func TestHandleSessionLifecycle(t *testing.T) {
	g := newTestGateway()
	ctx := context.Background()

	res, err := g.handle(ctx, "c1", &request{
		Method: "session.create",
		Params: json.RawMessage(`{"driver":"echo","config":{}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	var created struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &created); err != nil || created.SessionID != "echo-1" {
		t.Fatalf("create = %s, %v", res, err)
	}
	if got := g.manager.OwnerOf(created.SessionID); got != "c1" {
		t.Fatalf("owner = %q, want c1", got)
	}

	res, err = g.handle(ctx, "c1", &request{
		Method: "session.send",
		Params: json.RawMessage(`{"sessionId":"echo-1","data":{"ping":1}}`),
	})
	if err != nil || string(res) != `{"sent":true}` {
		t.Fatalf("send = %s, %v", res, err)
	}

	res, err = g.handle(ctx, "c2", &request{
		Method: "session.close",
		Params: json.RawMessage(`{"sessionId":"echo-1"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "session access denied") {
		t.Fatalf("expected access denied for other connection, got %s, %v", res, err)
	}

	res, err = g.handle(ctx, "c1", &request{
		Method: "session.close",
		Params: json.RawMessage(`{"sessionId":"echo-1"}`),
	})
	if err != nil || string(res) != `{"closed":true}` {
		t.Fatalf("close = %s, %v", res, err)
	}
	if got := g.manager.OwnerOf(created.SessionID); got != "" {
		t.Fatalf("owner after close = %q, want empty", got)
	}
}

type knownHostsDriver struct{ echoDriver }

func (knownHostsDriver) Name() string { return "ssh" }
func (knownHostsDriver) KnownHosts() map[string]string {
	return map[string]string{"example.com:22": "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}
}

func TestHandleSshKnownHosts(t *testing.T) {
	reg := session.NewRegistry()
	reg.Register(knownHostsDriver{})
	g := New(session.NewManager(reg), ServerInfo{})
	res, err := g.handle(context.Background(), "c1", &request{Method: "ssh.knownHosts"})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Keys map[string]string `json:"keys"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		t.Fatal(err)
	}
	if out.Keys["example.com:22"] != "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("unexpected keys: %v", out.Keys)
	}

	res, err = newTestGateway().handle(context.Background(), "c1", &request{Method: "ssh.knownHosts"})
	if err != nil || string(res) != `{"keys":{}}` {
		t.Fatalf("ssh.knownHosts without ssh driver = %s, %v", res, err)
	}
}
