package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/store"
)

func TestHealthzReportsModeWithoutPaths(t *testing.T) {
	for _, tt := range []struct {
		name       string
		demo, mock bool
		wantMode   string
	}{
		{"production", false, false, "production"},
		{"demo with mocks", true, true, "demo"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			st, err := store.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			s := &Server{Engine: &engine.Engine{Store: st}, Demo: tt.demo, Mocks: tt.mock}
			h, err := s.Handler()
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
			var got struct {
				Status string `json:"status"`
				Mode   string `json:"mode"`
				Mock   bool   `json:"mock"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
				t.Fatalf("GET /healthz -> %d %q: %v", w.Code, w.Body, err)
			}
			if got.Status != "ok" || got.Mode != tt.wantMode || got.Mock != tt.mock {
				t.Errorf("healthz = %+v, want ok/%s/mock=%t", got, tt.wantMode, tt.mock)
			}
			if strings.Contains(w.Body.String(), dir) {
				t.Error("healthz exposed the data directory")
			}
		})
	}
}

func TestUnknownRouteGetsStyledNotFound(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Engine: &engine.Engine{Store: st}, Inbox: "agent@example.test"}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/no-such-page", "/cases/missing", "/cases/missing/photos/before"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		body := w.Body.String()
		if w.Code != http.StatusNotFound || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") ||
			!strings.Contains(body, "Page not found") || !strings.Contains(body, `href="/"`) {
			t.Errorf("GET %s -> %d %q", path, w.Code, body)
		}
		if strings.Contains(body, "agent@example.test") || strings.Contains(body, "missing") {
			t.Errorf("GET %s 404 page leaked request details", path)
		}
	}
}

func TestRouteMethodAndNotFoundResponses(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Engine: &engine.Engine{Store: st}}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		method, path string
		wantCode     int
		wantAllow    string
	}{
		{http.MethodGet, "/tick", http.StatusMethodNotAllowed, "POST"},
		{http.MethodGet, "/webhook/agentmail", http.StatusMethodNotAllowed, "POST"},
		{http.MethodGet, "/cases", http.StatusMethodNotAllowed, "POST"},
		{http.MethodPut, "/tick", http.StatusMethodNotAllowed, "POST"},
		{http.MethodGet, "/no-such-page", http.StatusNotFound, ""},
		{http.MethodPost, "/no-such-page", http.StatusNotFound, ""},
	} {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, nil))
			if w.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", w.Code, tt.wantCode)
			}
			if allow := w.Header().Get("Allow"); !strings.Contains(allow, tt.wantAllow) || (tt.wantAllow == "" && allow != "") {
				t.Errorf("Allow = %q, want %q", allow, tt.wantAllow)
			}
			if tt.wantCode == http.StatusNotFound &&
				(!strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Body.String(), "Page not found")) {
				t.Errorf("404 is not the styled page: %q", w.Body)
			}
		})
	}
}
