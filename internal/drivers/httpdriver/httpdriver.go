// Package httpdriver 实现 HTTP/HTTPS 协议驱动。
// 演示统一会话管线的第一个驱动：
//
//	前端 Send(JSON 请求) → 驱动发起 HTTP 请求 → 事件回推 response
//
// 会话持有独立的 http.Client（含 CookieJar），因此一次会话内
// 自动保持 Cookie，模拟浏览器式的连续调试。
package httpdriver

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/textproto"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/liuchun2000/webutils/internal/driverutil"
	"github.com/liuchun2000/webutils/internal/netproxy"
	"github.com/liuchun2000/webutils/internal/session"
)

type Driver struct{}

const (
	defaultTimeout   = 30 * time.Second
	maxResponseBytes = 4 << 20
	streamChunkSize  = 16 << 10
)

func New() *Driver { return &Driver{} }

func (d *Driver) Name() string { return "http" }

func (d *Driver) Describe() session.Description {
	return session.Description{
		Name: "http", Label: "HTTP/HTTPS", SupportsProxy: true,
		Config: []session.ConfigField{
			session.ProxyConfigFields(),
			{Name: "followRedirects", Type: "boolean", Default: false},
			{Name: "skipTlsVerify", Type: "boolean", Default: false},
		},
	}
}

func requestTimeout(timeoutMs int) (time.Duration, error) {
	return driverutil.ResolveTimeout(timeoutMs, defaultTimeout)
}

// HeaderValues 是请求头的取值列表。JSON 中既接受单个字符串（兼容既有
// RPC 客户端），也接受字符串数组（支持同名重复头，如多个 Cookie/Accept）。
type HeaderValues []string

func (h *HeaderValues) UnmarshalJSON(data []byte) error {
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		*h = HeaderValues{single}
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return err
	}
	*h = many
	return nil
}

// MultipartField 描述 multipart/form-data 的一个字段。
// FileName 为空时是普通文本字段，内容取 Value；FileName 非空时是文件字段，
// 内容优先取 Base64（无损传二进制），未填 Base64 时取 Value 的 UTF-8 字节。
// ContentType 仅对文件字段生效，缺省 application/octet-stream。
type MultipartField struct {
	Name        string `json:"name"`
	Value       string `json:"value,omitempty"`
	FileName    string `json:"fileName,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	Base64      string `json:"base64,omitempty"`
}

// Request 是前端提交的请求结构。
// 提供 multipart 时忽略 body，由驱动生成带 boundary 的表单体并覆盖
// Content-Type（用户手填的 multipart boundary 不可靠，统一以驱动生成的为准）。
type Request struct {
	Method    string                  `json:"method"`
	URL       string                  `json:"url"`
	Headers   map[string]HeaderValues `json:"headers,omitempty"`
	Body      string                  `json:"body,omitempty"`
	Multipart []MultipartField        `json:"multipart,omitempty"`
	Timeout   int                     `json:"timeoutMs,omitempty"` // 默认 30s
	// Stream 为 true 时先推送 stream=start（状态/Headers）与若干 stream=chunk
	// 分块事件，最后仍推送一条完整的 Response 事件作为权威结果。
	Stream bool `json:"stream,omitempty"`
}

// buildMultipartBody 按字段顺序构造 multipart/form-data 请求体与 Content-Type。
func buildMultipartBody(fields []MultipartField) ([]byte, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for i, f := range fields {
		name := strings.TrimSpace(f.Name)
		if name == "" {
			return nil, "", fmt.Errorf("field %d: name is required", i+1)
		}
		if f.FileName != "" {
			var data []byte
			if f.Base64 != "" {
				decoded, err := base64.StdEncoding.DecodeString(f.Base64)
				if err != nil {
					return nil, "", fmt.Errorf("field %q: invalid base64 content: %w", name, err)
				}
				data = decoded
			} else {
				data = []byte(f.Value)
			}
			contentType := strings.TrimSpace(f.ContentType)
			if contentType == "" {
				contentType = "application/octet-stream"
			}
			// CreateFormFile 固定写 application/octet-stream，需要自定义类型时
			// 必须自己组装 MIMEHeader；name / filename 用 mime.FormatMediaType
			// 转义引号与特殊字符，避免破坏 Content-Disposition 结构。
			h := make(textproto.MIMEHeader)
			h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{
				"name": name, "filename": f.FileName,
			}))
			h.Set("Content-Type", contentType)
			part, err := w.CreatePart(h)
			if err != nil {
				return nil, "", fmt.Errorf("field %q: %w", name, err)
			}
			if _, err := part.Write(data); err != nil {
				return nil, "", fmt.Errorf("field %q: %w", name, err)
			}
			continue
		}
		part, err := w.CreateFormField(name)
		if err != nil {
			return nil, "", fmt.Errorf("field %q: %w", name, err)
		}
		if _, err := part.Write([]byte(f.Value)); err != nil {
			return nil, "", fmt.Errorf("field %q: %w", name, err)
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}

// Response 是回推给前端的响应事件数据。
// Headers 保留每个响应头的全部取值，避免 Set-Cookie 等不可逗号合并的头被误拼。
// 文本响应用 Body 传输；二进制或非 UTF-8 响应用 Binary + BodyBase64 无损传输，
// 此时 Body 为空，避免字符串编码把非法字节替换成 U+FFFD。
type Response struct {
	Status     int                 `json:"status"`
	StatusText string              `json:"statusText"`
	Headers    map[string][]string `json:"headers"`
	Body       string              `json:"body"`
	BodyBase64 string              `json:"bodyBase64,omitempty"`
	Binary     bool                `json:"binary,omitempty"`
	SizeBytes  int                 `json:"sizeBytes"`
	DurationMs int64               `json:"durationMs"`
	FinalURL   string              `json:"finalUrl"`
	Truncated  bool                `json:"truncated"`
	ReadError  string              `json:"readError,omitempty"`
}

// StreamStart 是流式响应（请求 stream: true）的首个事件：响应头已到达，
// 状态、Headers 与最终 URL 先推给前端展示，响应体随后以 StreamChunk 分块到达。
type StreamStart struct {
	Stream     string              `json:"stream"` // 固定 "start"
	Status     int                 `json:"status"`
	StatusText string              `json:"statusText"`
	Headers    map[string][]string `json:"headers"`
	FinalURL   string              `json:"finalUrl"`
}

// StreamChunk 是流式响应的响应体分块。内容始终以 Base64 传输，避免分块边界
// 切开 UTF-8 多字节字符；Bytes 为该分块的原始字节数。
type StreamChunk struct {
	Stream string `json:"stream"` // 固定 "chunk"
	Base64 string `json:"base64"`
	Bytes  int    `json:"bytes"`
}

// isBinaryBody 判断响应体是否应按二进制处理。
// 非 UTF-8 或含 NUL 字节的内容无法无损按文本展示（如 GBK 页面、图片、压缩数据），
// 一律视为二进制；字节本身是合法 UTF-8 但 Content-Type 明确为二进制媒体类型时
// 也按二进制处理，避免把恰好可解码的二进制内容展示成无意义文本。
func isBinaryBody(contentType string, body []byte) bool {
	if len(body) == 0 {
		return false
	}
	if !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
		return true
	}
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	if ct == "" {
		return false
	}
	if strings.HasPrefix(ct, "text/") || strings.HasSuffix(ct, "+json") || strings.HasSuffix(ct, "+xml") {
		return false
	}
	switch ct {
	case "application/json", "application/xml", "application/javascript", "application/x-javascript",
		"application/ecmascript", "application/x-www-form-urlencoded", "image/svg+xml":
		return false
	}
	return strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "audio/") ||
		strings.HasPrefix(ct, "video/") || strings.HasPrefix(ct, "font/") ||
		ct == "application/octet-stream" || ct == "application/pdf" || ct == "application/zip" ||
		ct == "application/gzip" || ct == "application/x-gzip" || ct == "application/x-tar" ||
		ct == "application/wasm" || ct == "application/protobuf"
}

// readResponseBody 从 r 读取响应体，最多保留 maxResponseBytes 字节；每读到一段数据
// 先回调 onChunk（可为 nil）再累积，供流式模式实时推送。truncated 表示原始响应
// 超过上限（此时不再继续读取），readErr 记录读取过程中的非 EOF 错误。
func readResponseBody(r io.Reader, onChunk func([]byte)) (body []byte, truncated bool, readErr error) {
	buf := make([]byte, streamChunkSize)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			remaining := maxResponseBytes - len(body)
			if n > remaining {
				if remaining > 0 {
					chunk := buf[:remaining]
					body = append(body, chunk...)
					if onChunk != nil {
						onChunk(chunk)
					}
				}
				return body, true, readErr
			}
			chunk := buf[:n]
			body = append(body, chunk...)
			if onChunk != nil {
				onChunk(chunk)
			}
		}
		if err != nil {
			if err != io.EOF {
				readErr = err
			}
			return body, false, readErr
		}
	}
}

func (d *Driver) Open(_ context.Context, id string, raw json.RawMessage, emit session.EventHandler) (session.Session, error) {
	var cfg struct {
		Proxy           netproxy.Config `json:"proxy"`
		FollowRedirects bool            `json:"followRedirects"`
		SkipTLSVerify   bool            `json:"skipTlsVerify"`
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
	if cfg.SkipTLSVerify {
		// #nosec G402 -- 用户显式选择跳过证书校验（调试自签名或内网 HTTPS 目标）
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar:       jar,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			if cfg.FollowRedirects {
				return nil // 交给标准库默认策略（最多 10 跳）
			}
			// 调试工具默认不跟随重定向，把 3xx 原样呈现给用户
			return http.ErrUseLastResponse
		},
	}
	// 会话级 ctx 仅用于在 Close 时取消进行中的请求；不复用 Open 的网关 ctx，
	// 因为它会在 session.create 返回后被取消。
	baseCtx, cancel := context.WithCancel(context.Background())
	s := &Session{id: id, client: client, emit: emit, ctx: baseCtx, cancel: cancel}
	return s, nil
}

type Session struct {
	id     string
	client *http.Client
	emit   session.EventHandler
	ctx    context.Context
	cancel context.CancelFunc
}

func (s *Session) ID() string     { return s.id }
func (s *Session) Driver() string { return "http" }

func (s *Session) Send(_ context.Context, data json.RawMessage) error {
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
	// 同时挂在会话级 ctx 上，session.close 能取消进行中的请求。
	ctx, cancel := context.WithTimeout(s.ctx, timeout)
	defer cancel()
	// Go 1.21+ 的 http.Transport 用 WithoutCancel 派生拨号 ctx，会丢掉
	// deadline；把 timeoutMs 放进 ctx value，让 netproxy 的 DialContext
	// 仍能拿到真实的请求超时，而不是回落到内部 10s 默认值。
	ctx = netproxy.WithDialTimeout(ctx, timeout)

	var bodyReader io.Reader = strings.NewReader(req.Body)
	contentTypeOverride := ""
	if len(req.Multipart) > 0 {
		multipartBody, contentType, err := buildMultipartBody(req.Multipart)
		if err != nil {
			s.emitError("build multipart body: " + err.Error())
			return nil
		}
		bodyReader = bytes.NewReader(multipartBody)
		contentTypeOverride = contentType
	}
	httpReq, err := http.NewRequestWithContext(ctx, strings.ToUpper(req.Method), req.URL, bodyReader)
	if err != nil {
		s.emitError("build request: " + err.Error())
		return nil
	}
	for k, values := range req.Headers {
		// Go 的 http.Request 将 Host 单独存放，Header.Set("Host") 会被忽略。
		if strings.EqualFold(k, "Host") {
			if len(values) > 0 {
				httpReq.Host = values[0]
			}
			continue
		}
		for _, v := range values {
			httpReq.Header.Add(k, v)
		}
	}
	// multipart 的 boundary 由驱动生成，手填的 Content-Type 会导致 boundary
	// 与服务端解析不匹配，因此无条件以驱动生成的值为准。
	if contentTypeOverride != "" {
		httpReq.Header.Set("Content-Type", contentTypeOverride)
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

	headers := make(map[string][]string, len(resp.Header))
	for k, values := range resp.Header {
		headers[k] = append([]string(nil), values...)
	}
	finalURL := resp.Request.URL.String()
	var onChunk func([]byte)
	if req.Stream {
		s.emitJSON(StreamStart{
			Stream:     "start",
			Status:     resp.StatusCode,
			StatusText: resp.Status,
			Headers:    headers,
			FinalURL:   finalURL,
		})
		onChunk = func(chunk []byte) {
			s.emitJSON(StreamChunk{
				Stream: "chunk",
				Base64: base64.StdEncoding.EncodeToString(chunk),
				Bytes:  len(chunk),
			})
		}
	}
	// 最多多读 1 字节用于判断是否存在超出上限的内容，避免静默截断被误认为完整响应。
	body, truncated, readErr := readResponseBody(resp.Body, onChunk)
	// 读取错误（如服务端提前断连）不能静默吞掉，否则不完整响应体看起来像完整结果。
	readError := ""
	if readErr != nil && !truncated {
		readError = readErr.Error()
	}
	duration := time.Since(start).Milliseconds()

	payload := Response{
		Status:     resp.StatusCode,
		StatusText: resp.Status,
		Headers:    headers,
		SizeBytes:  len(body),
		DurationMs: duration,
		FinalURL:   finalURL,
		Truncated:  truncated,
		ReadError:  readError,
	}
	if isBinaryBody(resp.Header.Get("Content-Type"), body) {
		payload.Binary = true
		payload.BodyBase64 = base64.StdEncoding.EncodeToString(body)
	} else {
		payload.Body = string(body)
	}

	s.emitJSON(payload)
	return nil
}

// emitJSON 推送一条 HTTP 响应类 message 事件（start / chunk / 完整响应）。
func (s *Session) emitJSON(data any) {
	s.emit(session.Event{
		SessionID: s.id, Driver: "http", Type: session.EventMessage,
		Direction: "in", Time: time.Now(),
		Data: driverutil.EventJSON(data),
	})
}

func (s *Session) Close() error {
	if s.cancel != nil {
		s.cancel()
	}
	s.client.CloseIdleConnections()
	return nil
}

func (s *Session) emitError(msg string) {
	s.emit(session.Event{
		SessionID: s.id, Driver: "http", Type: session.EventError,
		Time: time.Now(), Data: driverutil.EventJSON(map[string]string{"message": msg}),
	})
}
