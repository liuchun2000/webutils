package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/liuchun2000/webutils/internal/gateway"
	"github.com/liuchun2000/webutils/internal/session"
)

func newTestHandler() http.Handler {
	reg := session.NewRegistry()
	gw := gateway.New(session.NewManager(reg), gateway.ServerInfo{Version: "1.2.3"})
	dist := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html>ok</html>")}}
	return New(session.NewManager(reg), gw, dist)
}

func TestInfoEndpoint(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/info", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body struct {
		Name            string   `json:"name"`
		Version         string   `json:"version"`
		ProtocolVersion string   `json:"protocolVersion"`
		Drivers         []string `json:"drivers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Name != "webutils" || body.Version != "1.2.3" || body.ProtocolVersion != gateway.ProtocolVersion {
		t.Fatalf("unexpected /api/info body: %+v", body)
	}
}

func TestSpaFallback(t *testing.T) {
	h := newTestHandler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/some/route", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<html>ok</html>") {
		t.Fatalf("SPA fallback = %d %q", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing asset status = %d, want 404", rec.Code)
	}

	// 未知 API 路径返回 404 JSON，而不是被 SPA 兜底成 index.html 200。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/unknown", nil))
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "<html>") {
		t.Fatalf("unknown api = %d %q, want 404 without index.html", rec.Code, rec.Body.String())
	}
}

func TestCanonicalLoopbackHost(t *testing.T) {
	h := newTestHandler()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, "http://127.0.0.1:9421/some/route?tab=ssh", nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound {
			t.Fatalf("%s status = %d, want 302", method, rec.Code)
		}
		if got, want := rec.Header().Get("Location"), "http://localhost:9421/some/route?tab=ssh"; got != want {
			t.Fatalf("%s Location = %q, want %q", method, got, want)
		}
	}
}

func TestCanonicalLoopbackHostLeavesOtherRequestsUnchanged(t *testing.T) {
	tests := []struct {
		name   string
		method string
		url    string
		status int
	}{
		{name: "canonical host", method: http.MethodGet, url: "http://localhost:8421/", status: http.StatusOK},
		{name: "remote host", method: http.MethodGet, url: "http://192.0.2.10:8421/", status: http.StatusOK},
		{name: "api", method: http.MethodGet, url: "http://127.0.0.1:8421/api/info", status: http.StatusOK},
		{name: "websocket", method: http.MethodGet, url: "http://127.0.0.1:8421/ws", status: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			newTestHandler().ServeHTTP(rec, httptest.NewRequest(tt.method, tt.url, nil))
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d", rec.Code, tt.status)
			}
			if location := rec.Header().Get("Location"); location != "" {
				t.Fatalf("unexpected redirect to %q", location)
			}
		})
	}
}
