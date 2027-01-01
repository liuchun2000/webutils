package httpdriver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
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
		Headers: map[string]HeaderValues{"Host": {"example.test:8443"}, "X-Trace": {"1"}},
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

func openTestHTTPSession(t *testing.T, cfg string) (*Session, chan session.Event) {
	t.Helper()
	events := make(chan session.Event, 8)
	s, err := New().Open(context.Background(), "http-test", json.RawMessage(cfg), func(e session.Event) {
		events <- e
	})
	if err != nil {
		t.Fatal(err)
	}
	return s.(*Session), events
}

func TestHeaderValuesAcceptStringAndArray(t *testing.T) {
	var req Request
	if err := json.Unmarshal([]byte(`{"url":"http://example.com","headers":{"X-One":"1","Cookie":["a=1","b=2"]}}`), &req); err != nil {
		t.Fatal(err)
	}
	if got := req.Headers["X-One"]; len(got) != 1 || got[0] != "1" {
		t.Fatalf("string header decoded as %v", got)
	}
	if got := req.Headers["Cookie"]; len(got) != 2 || got[0] != "a=1" || got[1] != "b=2" {
		t.Fatalf("array header decoded as %v", got)
	}
}

func TestDuplicateRequestAndResponseHeaders(t *testing.T) {
	type received struct{ cookies, accepts []string }
	gotReq := make(chan received, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReq <- received{cookies: r.Header.Values("Cookie"), accepts: r.Header.Values("Accept")}
		w.Header().Add("Set-Cookie", "a=1; Path=/")
		w.Header().Add("Set-Cookie", "b=2; Expires=Wed, 21 Oct 2015 07:28:00 GMT")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s, events := openTestHTTPSession(t, `{}`)
	body := `{"url":"` + srv.URL + `","headers":{"Cookie":["a=1","b=2"],"Accept":["text/html","application/json"]}}`
	if err := s.Send(context.Background(), json.RawMessage(body)); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-events:
		var resp Response
		if err := json.Unmarshal(e.Data, &resp); err != nil {
			t.Fatal(err)
		}
		if got := resp.Headers["Set-Cookie"]; len(got) != 2 {
			t.Fatalf("Set-Cookie headers = %v, want 2 separate values", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no response event")
	}
	select {
	case r := <-gotReq:
		if len(r.cookies) != 2 || len(r.accepts) != 2 {
			t.Fatalf("server got Cookie=%v Accept=%v, want duplicate headers preserved", r.cookies, r.accepts)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not receive request")
	}
}

func TestIsBinaryBody(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        []byte
		want        bool
	}{
		{name: "utf8 text", contentType: "text/plain; charset=utf-8", body: []byte("中文"), want: false},
		{name: "json", contentType: "application/json", body: []byte(`{"a":1}`), want: false},
		{name: "svg", contentType: "image/svg+xml", body: []byte("<svg/>"), want: false},
		{name: "unknown type utf8", contentType: "application/vnd.custom", body: []byte("hello"), want: false},
		{name: "gbk text is invalid utf8", contentType: "text/plain; charset=gbk", body: []byte{0xc4, 0xe3, 0xba, 0xc3}, want: true},
		{name: "nul byte", contentType: "text/plain", body: []byte("abc\x00def"), want: true},
		{name: "png ascii bytes", contentType: "image/png", body: []byte("PNG"), want: true},
		{name: "octet-stream ascii bytes", contentType: "application/octet-stream", body: []byte("abc"), want: true},
		{name: "empty body", contentType: "image/png", body: nil, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isBinaryBody(tt.contentType, tt.body); got != tt.want {
				t.Fatalf("isBinaryBody(%q, %q) = %v, want %v", tt.contentType, tt.body, got, tt.want)
			}
		})
	}
}

func TestBinaryResponseIsBase64Encoded(t *testing.T) {
	payload := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0xff, 0xfe}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	s, events := openTestHTTPSession(t, `{}`)
	body, _ := json.Marshal(Request{URL: srv.URL})
	if err := s.Send(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-events:
		if e.Type != session.EventMessage {
			t.Fatalf("event type = %s, want message; data=%s", e.Type, e.Data)
		}
		var resp Response
		if err := json.Unmarshal(e.Data, &resp); err != nil {
			t.Fatal(err)
		}
		if !resp.Binary || resp.Body != "" || resp.SizeBytes != len(payload) {
			t.Fatalf("binary response = %+v, want binary with empty body and size %d", resp, len(payload))
		}
		decoded, err := base64.StdEncoding.DecodeString(resp.BodyBase64)
		if err != nil || !bytes.Equal(decoded, payload) {
			t.Fatalf("bodyBase64 decoded = %x (err=%v), want %x", decoded, err, payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no response event")
	}
}

func TestTextResponseKeepsUTF8Body(t *testing.T) {
	want := `{"msg":"你好，世界"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(want))
	}))
	defer srv.Close()

	s, events := openTestHTTPSession(t, `{}`)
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
		if resp.Binary || resp.BodyBase64 != "" || resp.Body != want || resp.SizeBytes != len(want) {
			t.Fatalf("text response = %+v, want plain body %q", resp, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no response event")
	}
}

func TestResponseReadErrorIsReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
	}))
	defer srv.Close()

	s, events := openTestHTTPSession(t, `{}`)
	body, _ := json.Marshal(Request{URL: srv.URL})
	if err := s.Send(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-events:
		if e.Type != session.EventMessage {
			t.Fatalf("event type = %s, want message; data=%s", e.Type, e.Data)
		}
		var resp Response
		if err := json.Unmarshal(e.Data, &resp); err != nil {
			t.Fatal(err)
		}
		if resp.ReadError == "" {
			t.Fatalf("readError empty for truncated transport body: %+v", resp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no response event")
	}
}

func TestCloseDuringBodyStreamCancelsPromptly(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1048576")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.Repeat([]byte("a"), 32*1024))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()

	s, events := openTestHTTPSession(t, `{}`)
	body, _ := json.Marshal(Request{URL: srv.URL, Timeout: 30_000})
	done := make(chan error, 1)
	go func() { done <- s.Send(context.Background(), body) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("response body never started")
	}
	// 等客户端进入响应体读取阶段，再关闭会话模拟取消进行中的大响应读取。
	time.Sleep(50 * time.Millisecond)
	closeStart := time.Now()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(closeStart); elapsed > time.Second {
			t.Fatalf("Send took %v to return after Close during body read", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not cancel body read")
	}
	select {
	case e := <-events:
		switch e.Type {
		case session.EventMessage:
			var resp Response
			if err := json.Unmarshal(e.Data, &resp); err != nil {
				t.Fatal(err)
			}
			if resp.ReadError == "" {
				t.Fatalf("partial body read was reported as complete: %+v", resp)
			}
		case session.EventError:
			// 若取消发生在响应头到达前也属于可接受结果，只要及时返回。
		default:
			t.Fatalf("unexpected event type %s", e.Type)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event after cancelling body read")
	}
}

func TestFollowRedirectsConfig(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("done"))
	}))
	defer srv.Close()

	// 默认不跟随重定向：原样返回 302
	s, events := openTestHTTPSession(t, `{}`)
	body, _ := json.Marshal(Request{URL: srv.URL + "/start"})
	if err := s.Send(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	var resp Response
	if err := json.Unmarshal((<-events).Data, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Status != http.StatusFound {
		t.Fatalf("default status = %d, want 302", resp.Status)
	}

	// followRedirects=true 时跟随到最终地址
	s2, events2 := openTestHTTPSession(t, `{"followRedirects":true}`)
	if err := s2.Send(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	var resp2 Response
	if err := json.Unmarshal((<-events2).Data, &resp2); err != nil {
		t.Fatal(err)
	}
	if resp2.Status != http.StatusOK || resp2.Body != "done" || resp2.FinalURL != srv.URL+"/final" {
		t.Fatalf("redirected response = %+v", resp2)
	}
}

func TestSkipTLSVerifyConfig(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	body, _ := json.Marshal(Request{URL: srv.URL})

	// 默认严格校验：自签名证书应失败
	s, events := openTestHTTPSession(t, `{}`)
	if err := s.Send(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	if e := <-events; e.Type != session.EventError {
		t.Fatalf("default TLS event = %s, want error", e.Type)
	}

	// skipTlsVerify=true 时应能完成请求
	s2, events2 := openTestHTTPSession(t, `{"skipTlsVerify":true}`)
	if err := s2.Send(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	if e := <-events2; e.Type != session.EventMessage {
		t.Fatalf("skipTlsVerify event = %s, want message; data=%s", e.Type, e.Data)
	}
}

func TestCloseCancelsInFlightRequest(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()

	s, events := openTestHTTPSession(t, `{}`)
	body, _ := json.Marshal(Request{URL: srv.URL, Timeout: 30_000})
	done := make(chan error, 1)
	go func() { done <- s.Send(context.Background(), body) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request never reached server")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not cancel in-flight request")
	}
	select {
	case e := <-events:
		if e.Type != session.EventError {
			t.Fatalf("cancelled request event = %s, want error", e.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("no error event for cancelled request")
	}
}

func TestMultipartFormBody(t *testing.T) {
	type uploaded struct {
		contentType string
		fileName    string
		data        []byte
	}
	got := make(chan uploaded, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		file, header, err := r.FormFile("avatar")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer file.Close()
		data, _ := io.ReadAll(file)
		got <- uploaded{contentType: header.Header.Get("Content-Type"), fileName: header.Filename, data: data}
		_, _ = w.Write([]byte(r.FormValue("title")))
	}))
	defer srv.Close()

	raw := []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0xff}
	encoded := base64.StdEncoding.EncodeToString(raw)
	reqBody := `{"method":"POST","url":"` + srv.URL + `","headers":{"Content-Type":"text/plain"},` +
		`"body":"ignored","multipart":[` +
		`{"name":"title","value":"hello"},` +
		`{"name":"avatar","fileName":"pic.png","contentType":"image/png","base64":"` + encoded + `"}]}`

	s, events := openTestHTTPSession(t, `{}`)
	if err := s.Send(context.Background(), json.RawMessage(reqBody)); err != nil {
		t.Fatal(err)
	}
	select {
	case u := <-got:
		if u.fileName != "pic.png" || u.contentType != "image/png" || !bytes.Equal(u.data, raw) {
			t.Fatalf("uploaded part = %+v, want pic.png image/png raw bytes", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not receive multipart upload")
	}
	select {
	case e := <-events:
		var resp Response
		if err := json.Unmarshal(e.Data, &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Status != http.StatusOK || resp.Body != "hello" {
			t.Fatalf("multipart response = %+v, want 200 hello", resp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no response event")
	}
}

func TestMultipartValidationAndContentTypeOverride(t *testing.T) {
	// 无效 Base64 或缺少字段名时必须走 error 事件，且不发请求。
	called := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called <- struct{}{}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s, events := openTestHTTPSession(t, `{}`)
	for _, payload := range []string{
		`{"url":"` + srv.URL + `","multipart":[{"name":"f","fileName":"a.bin","base64":"!!!"}]}`,
		`{"url":"` + srv.URL + `","multipart":[{"value":"no name"}]}`,
	} {
		if err := s.Send(context.Background(), json.RawMessage(payload)); err != nil {
			t.Fatal(err)
		}
		select {
		case e := <-events:
			if e.Type != session.EventError || !strings.Contains(string(e.Data), "build multipart body") {
				t.Fatalf("multipart validation event = %s %s, want build error", e.Type, e.Data)
			}
		case <-time.After(time.Second):
			t.Fatal("no error event for invalid multipart payload")
		}
	}
	select {
	case <-called:
		t.Fatal("invalid multipart payload reached the server")
	default:
	}

	// 文件字段未提供 base64 时按 Value 的 UTF-8 字节上传，Content-Type 缺省 octet-stream。
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data; boundary=") {
			http.Error(w, "bad content type: "+r.Header.Get("Content-Type"), http.StatusBadRequest)
			return
		}
		file, header, err := r.FormFile("note")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer file.Close()
		data, _ := io.ReadAll(file)
		_, _ = w.Write([]byte(header.Header.Get("Content-Type") + ":" + string(data)))
	}))
	defer srv2.Close()
	s2, events2 := openTestHTTPSession(t, `{}`)
	body := `{"method":"POST","url":"` + srv2.URL + `","multipart":[{"name":"note","fileName":"note.txt","value":"plain"}]}`
	if err := s2.Send(context.Background(), json.RawMessage(body)); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-events2:
		var resp Response
		if err := json.Unmarshal(e.Data, &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Status != http.StatusOK || resp.Body != "application/octet-stream:plain" {
			t.Fatalf("file field response = %+v", resp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no response event for file field")
	}
}

func TestStreamingResponseEmitsStartChunksAndFinal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Stream", "yes")
		w.WriteHeader(http.StatusCreated)
		flusher, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, "hello ")
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = io.WriteString(w, "wörld")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()

	events := make(chan session.Event, 32)
	s, err := New().Open(context.Background(), "http-stream", json.RawMessage(`{}`), func(e session.Event) {
		events <- e
	})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(Request{URL: srv.URL, Stream: true})
	if err := s.Send(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	close(events)

	var (
		starts   []StreamStart
		chunks   []StreamChunk
		final    *Response
		chunked  []byte
		lastKind string
	)
	for e := range events {
		if e.Type != session.EventMessage || e.Direction != "in" {
			t.Fatalf("unexpected event %s/%s: %s", e.Type, e.Direction, e.Data)
		}
		var probe struct {
			Stream string `json:"stream"`
		}
		if err := json.Unmarshal(e.Data, &probe); err != nil {
			t.Fatal(err)
		}
		lastKind = probe.Stream
		switch probe.Stream {
		case "start":
			var payload StreamStart
			if err := json.Unmarshal(e.Data, &payload); err != nil {
				t.Fatal(err)
			}
			starts = append(starts, payload)
		case "chunk":
			var payload StreamChunk
			if err := json.Unmarshal(e.Data, &payload); err != nil {
				t.Fatal(err)
			}
			chunks = append(chunks, payload)
			decoded, err := base64.StdEncoding.DecodeString(payload.Base64)
			if err != nil {
				t.Fatal(err)
			}
			if len(decoded) != payload.Bytes {
				t.Fatalf("chunk bytes = %d, want %d", len(decoded), payload.Bytes)
			}
			chunked = append(chunked, decoded...)
		case "":
			var payload Response
			if err := json.Unmarshal(e.Data, &payload); err != nil {
				t.Fatal(err)
			}
			final = &payload
		default:
			t.Fatalf("unexpected stream marker %q", probe.Stream)
		}
	}
	if len(starts) != 1 {
		t.Fatalf("start events = %d, want 1", len(starts))
	}
	if starts[0].Status != http.StatusCreated || starts[0].Headers["X-Stream"][0] != "yes" || starts[0].FinalURL != srv.URL {
		t.Fatalf("unexpected start payload: %+v", starts[0])
	}
	if len(chunks) == 0 {
		t.Fatal("expected at least one chunk event")
	}
	if string(chunked) != "hello wörld" {
		t.Fatalf("chunk data = %q, want %q", chunked, "hello wörld")
	}
	if final == nil {
		t.Fatal("missing final response event")
	}
	if lastKind != "" {
		t.Fatalf("last event marker = %q, want final response", lastKind)
	}
	if final.Body != "hello wörld" || final.Status != http.StatusCreated || final.Truncated || final.ReadError != "" {
		t.Fatalf("unexpected final response: %+v", final)
	}
}

func TestStreamingTruncationLimitsChunksAndFinalBody(t *testing.T) {
	payload := bytes.Repeat([]byte("y"), maxResponseBytes+1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	// 4MB 响应按 16KB 分块约 256 条事件，缓冲需大于事件总数避免发送方阻塞。
	events := make(chan session.Event, 1024)
	s, err := New().Open(context.Background(), "http-stream-trunc", json.RawMessage(`{}`), func(e session.Event) {
		events <- e
	})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(Request{URL: srv.URL, Stream: true})
	if err := s.Send(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	close(events)

	var (
		chunkedBytes int
		final        *Response
	)
	for e := range events {
		var probe struct {
			Stream string `json:"stream"`
		}
		if err := json.Unmarshal(e.Data, &probe); err != nil {
			t.Fatal(err)
		}
		switch probe.Stream {
		case "start":
		case "chunk":
			var payload StreamChunk
			if err := json.Unmarshal(e.Data, &payload); err != nil {
				t.Fatal(err)
			}
			chunkedBytes += payload.Bytes
		case "":
			var payload Response
			if err := json.Unmarshal(e.Data, &payload); err != nil {
				t.Fatal(err)
			}
			final = &payload
		default:
			t.Fatalf("unexpected stream marker %q", probe.Stream)
		}
	}
	if final == nil {
		t.Fatal("missing final response event")
	}
	if !final.Truncated || len(final.Body) != maxResponseBytes {
		t.Fatalf("final truncated = %v, body length = %d, want true/%d", final.Truncated, len(final.Body), maxResponseBytes)
	}
	if chunkedBytes != maxResponseBytes {
		t.Fatalf("chunk bytes = %d, want %d", chunkedBytes, maxResponseBytes)
	}
}
