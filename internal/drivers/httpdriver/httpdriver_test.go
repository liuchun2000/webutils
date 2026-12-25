package httpdriver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/liuchun2000/webutils/internal/driverutil"
	"github.com/liuchun2000/webutils/internal/session"
)

func TestRequestTimeout(t *testing.T) {
	tests := []struct {
		name      string
		timeoutMs int
		want      time.Duration
	}{
		{name: "default", want: 30 * time.Second},
		{name: "zero uses default", timeoutMs: 0, want: 30 * time.Second},
		{name: "custom timeout may exceed default", timeoutMs: 45_000, want: 45 * time.Second},
		{name: "maximum timeout", timeoutMs: driverutil.MaxTimeoutMs, want: time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := requestTimeout(tt.timeoutMs)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("requestTimeout(%d) = %s, want %s", tt.timeoutMs, got, tt.want)
			}
		})
	}
}

func TestRequestTimeoutRejectsOverflow(t *testing.T) {
	if _, err := requestTimeout(driverutil.MaxTimeoutMs + 1); err == nil {
		t.Fatal("requestTimeout accepted a value above the maximum")
	}
	if _, err := requestTimeout(int(^uint(0) >> 1)); err == nil {
		t.Fatal("requestTimeout accepted the maximum int")
	}
}

func TestOpenDoesNotSetClientWideTimeout(t *testing.T) {
	s, err := New().Open(context.Background(), "http-test", json.RawMessage(`{}`), func(session.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if timeout := s.(*Session).client.Timeout; timeout != 0 {
		t.Fatalf("client timeout = %s, want no client-wide timeout", timeout)
	}
}

func TestSendRequestTimeoutIgnoresParentDeadline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	events := make(chan session.Event, 4)
	s, err := New().Open(context.Background(), "http-timeout", json.RawMessage(`{}`), func(e session.Event) {
		events <- e
	})
	if err != nil {
		t.Fatal(err)
	}

	// 模拟网关 dispatch 的短 ctx：timeoutMs 指定的更长超时不应被父 ctx 截断。
	parent, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	body, _ := json.Marshal(Request{URL: srv.URL, Timeout: 300_000})
	if err := s.Send(parent, body); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-events:
		if e.Type != session.EventMessage {
			var m map[string]string
			_ = json.Unmarshal(e.Data, &m)
			t.Fatalf("got %s event: %v", e.Type, m["message"])
		}
		var resp Response
		if err := json.Unmarshal(e.Data, &resp); err != nil || resp.Status != http.StatusOK {
			t.Fatalf("want 200 response, got %s (%v)", e.Data, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no response event")
	}

	// timeoutMs 自身仍须约束请求，且从请求发起时开始计时。
	events = make(chan session.Event, 4)
	parent2, cancel2 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel2()
	body, _ = json.Marshal(Request{URL: srv.URL, Timeout: 100})
	start := time.Now()
	if err := s.Send(parent2, body); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-events:
		if e.Type != session.EventError {
			t.Fatalf("want error event, got %s", e.Type)
		}
		var m map[string]string
		_ = json.Unmarshal(e.Data, &m)
		if !strings.Contains(m["message"], "context deadline exceeded") {
			t.Fatalf("unexpected error message: %q", m["message"])
		}
		if elapsed := time.Since(start); elapsed < 80*time.Millisecond {
			t.Fatalf("request cancelled too early (%v), parent deadline leaked", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no error event")
	}
}
