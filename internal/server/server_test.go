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
}
