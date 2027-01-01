package main

import "testing"

func TestIsLoopbackHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{host: "127.0.0.1", want: true},
		{host: "127.0.0.2", want: true},
		{host: "::1", want: true},
		{host: "[::1]", want: true},
		{host: "localhost", want: true},
		{host: "LocalHost", want: true},
		{host: "0.0.0.0", want: false},
		{host: "::", want: false},
		{host: "192.168.1.10", want: false},
		{host: "example.test", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			if got := isLoopbackHost(tt.host); got != tt.want {
				t.Fatalf("isLoopbackHost(%q) = %v, want %v", tt.host, got, tt.want)
			}
		})
	}
}

func TestDisplayHost(t *testing.T) {
	tests := []struct {
		host string
		want string
	}{
		{host: "127.0.0.1", want: "127.0.0.1"},
		{host: "localhost", want: "localhost"},
		{host: "0.0.0.0", want: "localhost"},
		{host: "::", want: "localhost"},
		{host: "::1", want: "::1"},
		{host: "[::1]", want: "::1"},
		{host: "192.168.1.10", want: "192.168.1.10"},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			if got := displayHost(tt.host); got != tt.want {
				t.Fatalf("displayHost(%q) = %q, want %q", tt.host, got, tt.want)
			}
		})
	}
}
