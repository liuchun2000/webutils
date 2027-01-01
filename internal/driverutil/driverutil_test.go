package driverutil

import (
	"context"
	"testing"
	"time"
)

func TestResolveTimeout(t *testing.T) {
	fallback := 3 * time.Second
	tests := []struct {
		name      string
		timeoutMs int
		want      time.Duration
		wantErr   bool
	}{
		{name: "zero uses fallback", timeoutMs: 0, want: fallback},
		{name: "negative uses fallback", timeoutMs: -1, want: fallback},
		{name: "custom value", timeoutMs: 1500, want: 1500 * time.Millisecond},
		{name: "maximum", timeoutMs: MaxTimeoutMs, want: time.Hour},
		{name: "over maximum", timeoutMs: MaxTimeoutMs + 1, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveTimeout(tc.timeoutMs, fallback)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ResolveTimeout(%d) accepted value above maximum", tc.timeoutMs)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("ResolveTimeout(%d) = %s, want %s", tc.timeoutMs, got, tc.want)
			}
		})
	}
}

func TestDetachedTimeoutIgnoresParentCancelAndDeadline(t *testing.T) {
	parent, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	<-parent.Done()

	ctx, stop := DetachedTimeout(parent, time.Second)
	defer stop()
	if err := ctx.Err(); err != nil {
		t.Fatalf("detached ctx inherited parent state: %v", err)
	}
	if dl, ok := ctx.Deadline(); !ok || time.Until(dl) < 500*time.Millisecond {
		t.Fatalf("detached ctx deadline = %v (ok=%v), want about 1s ahead", dl, ok)
	}
}
