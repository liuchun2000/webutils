package httpdriver

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"webutils/internal/session"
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := requestTimeout(tt.timeoutMs); got != tt.want {
				t.Fatalf("requestTimeout(%d) = %s, want %s", tt.timeoutMs, got, tt.want)
			}
		})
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
