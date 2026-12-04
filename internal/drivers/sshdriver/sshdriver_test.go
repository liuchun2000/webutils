package sshdriver

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"testing/iotest"

	"webutils/internal/session"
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

func TestCompleteUTF8Cut(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want int
	}{
		{"ascii", []byte("abc\x1b[1;31m"), 10},
		{"完整多字节", []byte("中文ab"), 8},
		{"截断的3字节字符", append([]byte("abc"), []byte("中")[:2]...), 3},
		{"截断的4字节emoji", append([]byte("ab"), []byte("\U0001F600")[:3]...), 2},
		{"末尾全是续字节", []byte{0x80, 0x80, 0x80}, 3},
		{"空输入", nil, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := completeUTF8Cut(c.in); got != c.want {
				t.Fatalf("completeUTF8Cut(% x) = %d, want %d", c.in, got, c.want)
			}
		})
	}
}

func TestReadPipeStitchesSplitUTF8(t *testing.T) {
	// "中" 的 3 个字节被拆到多次读取里，readPipe 内部拼接后不应产生 U+FFFD
	events := make(chan session.Event, 8)
	s := &Session{id: "ssh-test", emit: func(e session.Event) { events <- e }, done: make(chan struct{})}
	data := append([]byte("a"), []byte("中")...)
	s.readPipe(iotest.OneByteReader(bytes.NewReader(data)))
	close(events)
	var text string
	for e := range events {
		var d map[string]string
		if err := json.Unmarshal(e.Data, &d); err != nil {
			t.Fatal(err)
		}
		text += d["text"]
	}
	if text != "a中" {
		t.Fatalf("stitched output = %q, want %q", text, "a中")
	}
}
