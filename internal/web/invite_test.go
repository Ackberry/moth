package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/store"
)

func TestInvitePage(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Engine: &engine.Engine{Store: st}}
	handler, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		method string
		body   string
		status int
	}{
		{http.MethodGet, "", http.StatusOK},
		{http.MethodPost, "invite=invalid", http.StatusUnauthorized},
	} {
		r := httptest.NewRequest(tt.method, "http://localhost/login", strings.NewReader(tt.body))
		r.Header.Set("Origin", "http://localhost")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tt.status {
			t.Fatalf("%s /login: got %d, want %d", tt.method, w.Code, tt.status)
		}
		if policy := w.Header().Get("Referrer-Policy"); policy != "same-origin" {
			t.Errorf("%s /login: Referrer-Policy = %q, want same-origin for browser form posts", tt.method, policy)
		}
		body := w.Body.String()
		for _, snippet := range []string{`id="invite-background"`, `method="post" action="/login"`, `name="invite"`} {
			if !strings.Contains(body, snippet) {
				t.Errorf("%s /login is missing %q", tt.method, snippet)
			}
		}
		for _, asset := range []string{"/static/invite.css", "/static/invite.js"} {
			if !strings.Contains(body, asset) {
				t.Errorf("%s /login is missing %s", tt.method, asset)
			}
		}
		if tt.status == http.StatusUnauthorized && !strings.Contains(body, `aria-describedby="invite-error"`) {
			t.Error("invalid invitation error is not associated with the input")
		}
	}

	for _, asset := range []string{"/static/invite.css", "/static/invite.js"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, asset, nil))
		if w.Code != http.StatusOK || w.Body.Len() == 0 {
			t.Errorf("%s: got status %d and %d bytes", asset, w.Code, w.Body.Len())
		}
	}
}
