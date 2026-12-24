// WS RPC 端到端测试客户端（gorilla，与服务端同协议栈）。
// 运行: go run ./cmd/e2etest [-url ws://127.0.0.1:8421/ws]（服务需已启动）
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/url"
	"time"

	"github.com/gorilla/websocket"
)

type request struct {
	ID     uint64 `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

type response struct {
	ID     uint64 `json:"id"`
	OK     bool   `json:"ok"`
	Result any    `json:"result"`
	Error  string `json:"error"`
	Event  string `json:"event"`
	Data   any    `json:"data"`
}

type sessionEvent struct {
	SessionID string `json:"sessionId"`
	Driver    string `json:"driver"`
	Type      string `json:"type"`
	Direction string `json:"direction"`
	Data      struct {
		Status     int    `json:"status"`
		StatusText string `json:"statusText"`
		Body       string `json:"body"`
		DurationMs int64  `json:"durationMs"`
	} `json:"data"`
}

func main() {
	wsURL := flag.String("url", "ws://127.0.0.1:8421/ws", "gateway websocket URL")
	flag.Parse()

	ws, _, err := websocket.DefaultDialer.Dial(*wsURL, nil)
	if err != nil {
		log.Fatal("dial: ", err)
	}
	defer ws.Close()

	responses := make(chan response, 16)
	events := make(chan response, 16)
	go func() {
		for {
			var r response
			if err := ws.ReadJSON(&r); err != nil {
				return
			}
			if r.Event != "" {
				events <- r
			} else {
				responses <- r
			}
		}
	}()

	call := func(method string, params any) (response, error) {
		id := time.Now().UnixNano() % 1000000
		if err := ws.WriteJSON(request{ID: uint64(id), Method: method, Params: params}); err != nil {
			return response{}, err
		}
		deadline := time.After(10 * time.Second)
		for {
			select {
			case r := <-responses:
				if r.ID == uint64(id) {
					return r, nil
				}
				continue
			case <-deadline:
				return response{}, fmt.Errorf("timeout waiting for %s", method)
			}
		}
	}

	// 1. ping
	r, err := call("ping", nil)
	must(err)
	fmt.Printf("ping    -> %v\n", r.Result)

	// 2. info
	r, err = call("info", nil)
	must(err)
	fmt.Printf("info    -> %v\n", r.Result)

	// 3. 创建 http 会话
	r, err = call("session.create", map[string]any{"driver": "http", "config": map[string]any{}})
	must(err)
	sid := fmt.Sprintf("%v", mustResult(r)["sessionId"])
	fmt.Printf("create  -> sessionId=%s\n", sid)

	// 4. 发请求（打回本服务自身的 /api/info，形成闭环）
	_, err = call("session.send", map[string]any{
		"sessionId": sid,
		"data":      map[string]any{"method": "GET", "url": apiInfoURL(*wsURL)},
	})
	must(err)

	// 5. 等待响应事件回推（事件与 RPC 响应共用一个读 goroutine，按类型分流）
	deadline := time.After(10 * time.Second)
	for {
		select {
		case r := <-events:
			if r.Event != "session.event" {
				continue
			}
			b, _ := json.Marshal(r.Data)
			fmt.Printf("event   -> %s\n", b)
			var e sessionEvent
			_ = json.Unmarshal(b, &e)
			if e.Type == "message" {
				fmt.Printf("E2E PASS: HTTP %d %s | %dms | body=%.60s\n",
					e.Data.Status, e.Data.StatusText, e.Data.DurationMs, e.Data.Body)
				return
			}
		case <-deadline:
			log.Fatal("no response event received")
		}
	}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func mustResult(r response) map[string]any {
	if !r.OK {
		log.Fatalf("rpc error: %s", r.Error)
	}
	m, ok := r.Result.(map[string]any)
	if !ok {
		log.Fatalf("unexpected result: %v", r.Result)
	}
	return m
}

// apiInfoURL 从网关 WS 地址推导同主机的 /api/info 地址，供闭环探测使用。
func apiInfoURL(wsURL string) string {
	u, err := url.Parse(wsURL)
	if err != nil {
		return "http://127.0.0.1:8421/api/info"
	}
	scheme := "http"
	if u.Scheme == "wss" {
		scheme = "https"
	}
	return (&url.URL{Scheme: scheme, Host: u.Host, Path: "/api/info"}).String()
}
