package httpdriver

import (
	"bytes"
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

func TestResponseTruncationFlag(t *testing.T) {
	tests := []struct {
		name      string
		size      int
		truncated bool
	}{
		{name: "exact limit", size: maxResponseBytes, truncated: false},
		{name: "over limit", size: maxResponseBytes + 1024, truncated: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload := bytes.Repeat([]byte("x"), tt.size)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(payload)
			}))
			defer srv.Close()

			events := make(chan session.Event, 4)
			s, err := New().Open(context.Background(), "http-trunc", json.RawMessage(`{}`), func(e session.Event) {
				events <- e
			})
			if err != nil {
				t.Fatal(err)
			}
			body, _ := json.Marshal(Request{URL: srv.URL})
			if err := s.Send(context.Background(), body); err != nil {
				t.Fatal(err)
			}
			select {
			case e := <-events:
				var resp Response
				if err := json.Unmarshal(e.Data, &resp); err != nil {
					t.Fatal(err)
				}
				if resp.Truncated != tt.truncated {
					t.Fatalf("truncated = %v, want %v", resp.Truncated, tt.truncated)
				}
				if len(resp.Body) != maxResponseBytes {
					t.Fatalf("body length = %d, want %d", len(resp.Body), maxResponseBytes)
				}
				if resp.FinalURL != srv.URL {
					t.Fatalf("finalUrl = %q, want %q", resp.FinalURL, srv.URL)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no response event")
			}
		})
	}
}

func TestCustomHostHeader(t *testing.T) {
	gotHost := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost <- r.Host
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	events := make(chan session.Event, 4)
	s, err := New().Open(context.Background(), "http-host", json.RawMessage(`{}`), func(e session.Event) {
		events <- e
	})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(Request{
		URL:     srv.URL,
		Headers: map[string]string{"Host": "example.test:8443", "X-Trace": "1"},
	})
	if err := s.Send(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-events:
		if e.Type != session.EventMessage {
			t.Fatalf("got %s event, want message", e.Type)
		}
		var resp Response
		if err := json.Unmarshal(e.Data, &resp); err != nil {
			t.Fatal(err)
		}
		if _, leaked := resp.Headers["Host"]; leaked {
			t.Fatalf("Host must not be sent as a regular header: %v", resp.Headers)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no response event")
	}
	select {
	case host := <-gotHost:
		if host != "example.test:8443" {
			t.Fatalf("server Host = %q, want %q", host, "example.test:8443")
		}
	case <-time.After(time.Second):
		t.Fatal("server did not receive request")
	}
}
