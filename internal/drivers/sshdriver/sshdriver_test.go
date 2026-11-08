package sshdriver

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
)

func TestSendForwardsTerminalInputUnchanged(t *testing.T) {
	var stdin bytes.Buffer
	s := &Session{id: "ssh-test", stdin: nopWriteCloser{&stdin}}
	input := "ls\x1b[A\x03"
	data, err := json.Marshal(map[string]string{"input": input})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	if got := stdin.String(); got != input {
		t.Fatalf("input changed: got %q, want %q", got, input)
	}
}

type nopWriteCloser struct{ *bytes.Buffer }

func (nopWriteCloser) Close() error { return nil }
