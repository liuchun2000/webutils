package sshdriver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"testing"
	"testing/iotest"

	"github.com/liuchun2000/webutils/internal/session"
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
		if e.Type != session.EventMessage {
			continue // 被动断开的 close 事件 Data 为空
		}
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

// chunkReader 按给定分块返回数据，模拟 SSH 通道以小包分片送达的场景。
type chunkReader struct {
	chunks [][]byte
}

func (r *chunkReader) Read(p []byte) (int, error) {
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.chunks[0])
	r.chunks = r.chunks[1:]
	return n, nil
}

func TestReadPipeKeepsPrefixWhenCarryArrayIsReused(t *testing.T) {
	// 第一块留下 2 字节 carry；第二块补齐当前字符后还带下一个字符的首字节。
	// 此前的实现先改写 carry 再读取 data[:cut]，会覆盖已读前缀导致乱码。
	src := []byte("汉a中") // 7 字节：汉(3) + a(1) + 中(3)
	events := make(chan session.Event, 8)
	s := &Session{id: "ssh-test", emit: func(e session.Event) { events <- e }, done: make(chan struct{})}
	s.readPipe(&chunkReader{chunks: [][]byte{src[:2], src[2:5], src[5:]}})
	close(events)
	var text string
	for e := range events {
		if e.Type != session.EventMessage {
			continue
		}
		var d map[string]string
		if err := json.Unmarshal(e.Data, &d); err != nil {
			t.Fatal(err)
		}
		text += d["text"]
	}
	if text != "汉a中" {
		t.Fatalf("stitched output = %q, want %q", text, "汉a中")
	}
}

func TestReadPipeEmitsCloseOnEOF(t *testing.T) {
	// 远端关闭（EOF）属于被动断开，必须上报 close，前端才能复位连接按钮。
	events := make(chan session.Event, 8)
	s := &Session{id: "ssh-test", emit: func(e session.Event) { events <- e }, done: make(chan struct{})}
	s.readPipe(bytes.NewReader(nil)) // 立即 EOF
	close(events)
	if !hasEventType(events, session.EventClose) {
		t.Fatal("readPipe on EOF did not emit close event")
	}
}

func TestReadPipeEmitsCloseOnError(t *testing.T) {
	// 网络中断等读错误：先 error 再 close，让前端既能看到错误也能复位按钮。
	events := make(chan session.Event, 8)
	s := &Session{id: "ssh-test", emit: func(e session.Event) { events <- e }, done: make(chan struct{})}
	s.readPipe(iotest.ErrReader(io.ErrUnexpectedEOF))
	var types []string
	for len(events) > 0 {
		types = append(types, (<-events).Type)
	}
	if want := []string{session.EventError, session.EventClose}; !reflect.DeepEqual(types, want) {
		t.Fatalf("event types = %v, want %v", types, want)
	}
}

func TestReadPipeDoesNotEmitCloseAfterActiveClose(t *testing.T) {
	// 主动 Close() 已关闭 done：readPipe 不应再上报 close，
	// 否则会和 Manager.Close 发出的 close 重复。
	events := make(chan session.Event, 8)
	s := &Session{id: "ssh-test", emit: func(e session.Event) { events <- e }, done: make(chan struct{})}
	close(s.done)
	s.readPipe(bytes.NewReader(nil))
	close(events)
	if hasEventType(events, session.EventClose) {
		t.Fatal("readPipe emitted close after active Close")
	}
}

func TestEmitCloseOnlyOnce(t *testing.T) {
	// stdout/stderr 两路 readPipe 可能同时检测到断开，close 只应上报一次。
	count := 0
	s := &Session{id: "ssh-test", emit: func(e session.Event) {
		if e.Type == session.EventClose {
			count++
		}
	}, done: make(chan struct{})}
	s.emitClose()
	s.emitClose()
	if count != 1 {
		t.Fatalf("close emitted %d times, want 1", count)
	}
}

func hasEventType(events <-chan session.Event, typ string) bool {
	for e := range events {
		if e.Type == typ {
			return true
		}
	}
	return false
}
