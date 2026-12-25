// Package httpdriver 实现 HTTP/HTTPS 协议驱动。
// 演示统一会话管线的第一个驱动：
//
//	前端 Send(JSON 请求) → 驱动发起 HTTP 请求 → 事件回推 response
//
// 会话持有独立的 http.Client（含 CookieJar），因此一次会话内
// 自动保持 Cookie，模拟浏览器式的连续调试。
package httpdriver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"time"

	"github.com/liuchun2000/webutils/internal/driverutil"
	"github.com/liuchun2000/webutils/internal/netproxy"
	"github.com/liuchun2000/webutils/internal/session"
)

type Driver struct{}

const (
	defaultTimeout   = 30 * time.Second
	maxResponseBytes = 4 << 20
)

func New() *Driver { return &Driver{} }

func (d *Driver) Name() string { return "http" }

func (d *Driver) Describe() session.Description {
	return session.Description{
		Name: "http", Label: "HTTP/HTTPS", SupportsProxy: true,
		Config: []session.ConfigField{session.ProxyConfigFields()},
	}
}

func requestTimeout(timeoutMs int) (time.Duration, error) {
	if timeoutMs <= 0 {
		return defaultTimeout, nil
	}
	if err := driverutil.ValidateTimeoutMs(timeoutMs); err != nil {
		return 0, err
	}
	return time.Duration(timeoutMs) * time.Millisecond, nil
}

// Request 是前端提交的请求结构。
type Request struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
	Timeout int               `json:"timeoutMs,omitempty"` // 默认 30s
}

// Response 是回推给前端的响应事件数据。
type Response struct {
	Status     int               `json:"status"`
	StatusText string            `json:"statusText"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
	DurationMs int64             `json:"durationMs"`
	FinalURL   string            `json:"finalUrl"`
	Truncated  bool              `json:"truncated"`
}

func (d *Driver) Open(_ context.Context, id string, raw json.RawMessage, emit session.EventHandler) (session.Session, error) {
	var cfg struct {
		Proxy netproxy.Config `json:"proxy"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, err
		}
	}
	if err := cfg.Proxy.Validate(); err != nil {
		return nil, err
	}
	transport, err := netproxy.HTTPTransport(cfg.Proxy)
	if err != nil {
		return nil, err
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar:       jar,
		Transport: transport,
		// 调试工具：不跟随重定向，把 3xx 原样呈现给用户
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	s := &Session{id: id, client: client, emit: emit}
	return s, nil
}

type Session struct {
	id     string
	client *http.Client
	emit   session.EventHandler
}

func (s *Session) ID() string     { return s.id }
func (s *Session) Driver() string { return "http" }

func (s *Session) Send(ctx context.Context, data json.RawMessage) error {
	var req Request
	if err := json.Unmarshal(data, &req); err != nil {
		s.emitError("invalid request payload: " + err.Error())
		return nil // 业务错误走事件通道，不作为 RPC 错误
	}
	if req.Method == "" {
		req.Method = http.MethodGet
	}
	timeout, err := requestTimeout(req.Timeout)
	if err != nil {
		return err
	}
	// 派生独立 ctx：网关 dispatch 的 120s deadline 不能截断用户指定的更长
	// timeoutMs（最大 1 小时），与 tcpdriver 的拨号 ctx 处理一致。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	// Go 1.21+ 的 http.Transport 用 WithoutCancel 派生拨号 ctx，会丢掉
	// deadline；把 timeoutMs 放进 ctx value，让 netproxy 的 DialContext
	// 仍能拿到真实的请求超时，而不是回落到内部 10s 默认值。
	ctx = netproxy.WithDialTimeout(ctx, timeout)

	httpReq, err := http.NewRequestWithContext(ctx, strings.ToUpper(req.Method), req.URL, strings.NewReader(req.Body))
	if err != nil {
		s.emitError("build request: " + err.Error())
		return nil
	}
	for k, v := range req.Headers {
		// Go 的 http.Request 将 Host 单独存放，Header.Set("Host") 会被忽略。
		if strings.EqualFold(k, "Host") {
			httpReq.Host = v
			continue
		}
		httpReq.Header.Set(k, v)
	}
	if httpReq.Header.Get("User-Agent") == "" {
		httpReq.Header.Set("User-Agent", "webutils/0.1")
	}

	start := time.Now()
	resp, err := s.client.Do(httpReq)
	if err != nil {
		s.emit(session.Event{
			SessionID: s.id, Driver: "http", Type: session.EventError,
			Direction: "in", Time: time.Now(),
			Data: driverutil.EventJSON(map[string]string{"message": err.Error()}),
		})
		return nil
	}
	defer resp.Body.Close()
	// 多读 1 字节用于判断是否存在超出上限的内容，避免静默截断被误认为完整响应。
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	truncated := len(body) > maxResponseBytes
	if truncated {
		body = body[:maxResponseBytes]
	}
	duration := time.Since(start).Milliseconds()

	headers := make(map[string]string, len(resp.Header))
	for k := range resp.Header {
		headers[k] = strings.Join(resp.Header.Values(k), ", ")
	}

	s.emit(session.Event{
		SessionID: s.id, Driver: "http", Type: session.EventMessage,
		Direction: "in", Time: time.Now(),
		Data: driverutil.EventJSON(Response{
			Status:     resp.StatusCode,
			StatusText: resp.Status,
			Headers:    headers,
			Body:       string(body),
			DurationMs: duration,
			FinalURL:   resp.Request.URL.String(),
			Truncated:  truncated,
		}),
	})
	return nil
}

func (s *Session) Close() error {
	s.client.CloseIdleConnections()
	return nil
}

func (s *Session) emitError(msg string) {
	s.emit(session.Event{
		SessionID: s.id, Driver: "http", Type: session.EventError,
		Time: time.Now(), Data: driverutil.EventJSON(map[string]string{"message": msg}),
	})
}
