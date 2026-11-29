package web

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ackberry/moth/internal/cases"
	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/store"
)

func TestPrivateRoutesAndIntegrations(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Put(&cases.Case{ID: "private-case", ReporterEmail: "private@example.test"}); err != nil {
		t.Fatal(err)
	}
	key := []byte("test webhook signing secret")
	s := &Server{
		Engine: &engine.Engine{Store: st}, Demo: true, TickSecret: "test-tick-secret",
		Verify: true, WebhookSecret: "whsec_" + base64.StdEncoding.EncodeToString(key),
	}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		method string
		path   string
		want   int
	}{
		{"GET", "/", 303},
		{"GET", "/cases/private-case", 404},
		{"HEAD", "/cases/private-case/photos/before", 404},
		{"GET", "/cases/private-case/photos/before", 404},
		{"POST", "/cases", 404},
		{"POST", "/cases/private-case/submitted", 404},
		{"POST", "/cases/private-case/rephoto", 404},
		{"POST", "/cases/private-case/demo-mail", 404},
		{"POST", "/tick", 401},
		{"POST", "/webhook/agentmail", 401},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, nil))
		if w.Code != tt.want || strings.Contains(w.Body.String(), "private@example.test") {
			t.Errorf("%s %s -> %d, want %d", tt.method, tt.path, w.Code, tt.want)
		}
	}
	owner := signIn(t, s, h)
	r := httptest.NewRequest(http.MethodPost, "/cases/private-case/submitted", nil)
	r.Header.Set("Origin", "https://other.example")
	w := httptest.NewRecorder()
	owner.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("cross-origin owner write -> %d", w.Code)
	}
	w = httptest.NewRecorder()
	owner.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/logout", nil))
	if w.Code != 303 {
		t.Fatalf("logout -> %d", w.Code)
	}
	w = httptest.NewRecorder()
	owner.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/cases/private-case", nil))
	if w.Code != 404 {
		t.Fatalf("signed-out owner read -> %d", w.Code)
	}

	r = httptest.NewRequest(http.MethodPost, "/tick", nil)
	r.Header.Set("Authorization", "Bearer wrong-secret")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("tick with wrong bearer secret -> %d", w.Code)
	}

	r = httptest.NewRequest(http.MethodPost, "/tick", nil)
	r.Header.Set("Authorization", "Bearer "+s.TickSecret)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("authorized tick -> %d: %s", w.Code, w.Body)
	}
	var tick engine.TickResult
	if err := json.Unmarshal(w.Body.Bytes(), &tick); err != nil {
		t.Fatal(err)
	}
	if tick.PollStatus != engine.PollSkipped {
		t.Fatalf("poll status = %q, want %q", tick.PollStatus, engine.PollSkipped)
	}

	const body = `{"event_type":"message.received","event_id":"integration-test","message":{"message_id":"integration-message","subject":"private-case","text":"Your streetlight repair is now closed."}}`
	r = signedAgentMailRequest(key, "integration-delivery", body)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatalf("signed webhook -> %d: %s", w.Code, w.Body)
	}
	c, err := st.Get("private-case")
	if err != nil || c.Status != cases.StatusAwaitingPhoto {
		t.Fatalf("signed webhook did not update the case: case=%+v err=%v", c, err)
	}

	s.TickSecret, s.Verify = "", false
	for _, path := range []string{"/tick", "/webhook/agentmail"} {
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, nil))
		if w.Code != 503 {
			t.Errorf("%s without credentials -> %d", path, w.Code)
		}
	}
}
