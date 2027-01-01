// Package server 组装 HTTP 服务：API 路由 + WS 网关 + 内嵌前端静态资源。
package server

import (
	"encoding/json"
	"io/fs"
	"log"
	"net"
	"net/http"
	"strings"

	"github.com/liuchun2000/webutils/internal/gateway"
	"github.com/liuchun2000/webutils/internal/session"
)

// New 组装并返回 http.Handler。
//
// distFS 是前端构建产物（web/dist），由根目录 assets 包 embed 后传入。
func New(mgr *session.Manager, gw *gateway.Gateway, distFS fs.FS) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"name":            "webutils",
			"version":         gw.Info().Version,
			"protocolVersion": gw.Info().ProtocolVersion,
			"drivers":         mgr.Drivers(),
		})
	})

	mux.Handle("GET /ws", gw.Handler())

	// SPA 静态资源：index.html 兜底，支持前端路由
	static := http.FileServerFS(distFS)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			// 未知 API 路径返回 404，避免被 SPA 兜底成 index.html 200 误导脚本调用方
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		if r.URL.Path != "/" && !strings.Contains(r.URL.Path, ".") {
			// 无扩展名的路径交给 SPA 的 index.html
			serveIndex(w, distFS)
			return
		}
		static.ServeHTTP(w, r)
	})

	return logRequest(canonicalLoopbackHost(mux))
}

// canonicalLoopbackHost 将 127.0.0.1 的页面请求统一到 localhost。
// 两者指向同一服务，但浏览器会按不同源隔离 localStorage；统一后 SSH 连接历史等
// 浏览器数据不会因为使用哪个回环地址而出现两份。仅处理页面与静态资源，API 和
// WebSocket 保留原始 Host，避免影响非浏览器客户端与连接升级。
func canonicalLoopbackHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, port, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && host == "127.0.0.1" && r.URL.Path != "/ws" && !strings.HasPrefix(r.URL.Path, "/api/") {
			target := "http://localhost"
			if port != "" {
				target += ":" + port
			}
			target += r.URL.RequestURI()
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func serveIndex(w http.ResponseWriter, distFS fs.FS) {
	b, err := fs.ReadFile(distFS, "index.html")
	if err != nil {
		http.Error(w, "frontend not built: run `make web` first", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(b)
}

func logRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws" { // ws 连接已有日志，避免重复
			log.Printf("%s %s", r.Method, r.URL.Path)
		}
		next.ServeHTTP(w, r)
	})
}
