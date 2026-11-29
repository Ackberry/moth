package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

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

func TestInviteInPlaceSubmission(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Engine: &engine.Engine{Store: st}}
	handler, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	invite, err := s.owner.Invite(time.Now())
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name   string
		invite string
		origin string
		status int
	}{
		{"cross-origin", invite, "https://other.example", http.StatusForbidden},
		{"invalid", "invalid", "http://localhost", http.StatusUnauthorized},
		{"valid", invite, "http://localhost", http.StatusNoContent},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := url.Values{"invite": {tt.invite}}.Encode()
			r := httptest.NewRequest(http.MethodPost, "http://localhost/login", strings.NewReader(body))
			r.Header.Set("Origin", tt.origin)
			r.Header.Set("Accept", "text/plain")
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tt.status {
				t.Fatalf("POST /login returned %d, want %d", w.Code, tt.status)
			}
			switch tt.status {
			case http.StatusUnauthorized:
				if w.Header().Get("Content-Type") != "text/plain; charset=utf-8" ||
					strings.TrimSpace(w.Body.String()) != "This invitation is invalid or expired." {
					t.Error("invalid invitation did not return an inline error")
				}
			case http.StatusNoContent:
				cookies := w.Result().Cookies()
				if len(cookies) != 1 || cookies[0].Name != ownerCookie ||
					!s.owner.Valid(cookies[0].Value, time.Now()) {
					t.Error("successful sign-in did not set a valid owner session")
				}
			}
		})
	}
}
