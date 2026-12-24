package httpdriver

import (
	"context"
	"encoding/json"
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
