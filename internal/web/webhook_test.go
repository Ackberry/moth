package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ackberry/moth/internal/cases"
	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/mail"
	"github.com/Ackberry/moth/internal/store"
)

func TestAgentMailWebhook(t *testing.T) {
	const body = `{
		"type": "event",
		"event_type": "message.received",
		"event_id": "evt-closure",
		"message": {
			"message_id": "<closure=1@example.test>",
			"inbox_id": "moth@example.test",
			"thread_id": "thread-fixture",
			"timestamp": "2026-11-28T15:00:00Z",
			"from": "Streetlight Desk <desk@example.test>",
			"subject": "Status for TECO-10001",
			"extracted_text": "The repair is complete.",
			"text": "A technician has been assigned."
		},
		"thread": {
			"subject": "TECO-10001",
			"preview": "The repair is complete."
		}
	}`
	st, key, h := agentMailWebhookHandler(t)
	const id = "moth-webhook"
	if err := st.Put(&cases.Case{ID: id, Status: cases.StatusSubmitted, RequestNumber: "TECO-10001"}); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name         string
		body         string
		badSignature bool
		wantCode     int
		wantStatus   cases.Status
		wantEvents   int
	}{
		{"bad signature", body, true, http.StatusUnauthorized, cases.StatusSubmitted, 0},
		{"missing message ID", strings.Replace(body, "<closure=1@example.test>", "", 1), false, http.StatusBadRequest, cases.StatusSubmitted, 0},
		{"unrelated event type", strings.Replace(body, "message.received", "message.received.spam", 1), false, http.StatusNoContent, cases.StatusSubmitted, 0},
		{"another inbox", strings.Replace(body, "moth@example.test", "other@example.test", 1), false, http.StatusNoContent, cases.StatusSubmitted, 0},
		{"missing inbox ID", strings.Replace(body, `"inbox_id": "moth@example.test",`, "", 1), false, http.StatusNoContent, cases.StatusSubmitted, 0},
		{"unmatched message", strings.Replace(body, "Status for TECO-10001", "Status for TECO-99999", 1), false, http.StatusNoContent, cases.StatusSubmitted, 0},
		{"signed delivery", body, false, http.StatusNoContent, cases.StatusAwaitingPhoto, 1},
		{"signed retry", body, false, http.StatusNoContent, cases.StatusAwaitingPhoto, 1},
		{"same message with a different event ID", strings.Replace(body, "evt-closure", "evt-other", 1), false, http.StatusNoContent, cases.StatusAwaitingPhoto, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			deliveryID := t.Name()
			if tt.body == body {
				deliveryID = "closure-delivery"
			}
			r := signedAgentMailRequest(key, deliveryID, tt.body)
			if tt.badSignature {
				r.Header.Set("svix-signature", "v1,invalid")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tt.wantCode {
				t.Fatalf("webhook = %d, want %d", w.Code, tt.wantCode)
			}
			c, err := st.Get(id)
			if err != nil {
				t.Fatal(err)
			}
			if c.Status != tt.wantStatus || len(c.Events) != tt.wantEvents || len(c.Drafts) != tt.wantEvents {
				t.Fatalf("status = %q, events = %d, drafts = %d; want %q, %d, %d", c.Status, len(c.Events), len(c.Drafts), tt.wantStatus, tt.wantEvents, tt.wantEvents)
			}
			if tt.wantEvents > 0 && (c.Events[0].Ref != "<closure=1@example.test>" || c.Events[0].Classification != mail.KindClosed) {
				t.Fatalf("event ref = %q, classification = %q", c.Events[0].Ref, c.Events[0].Classification)
			}
		})
	}
}

func TestAgentMailWebhookUpgradesLegacyEventReference(t *testing.T) {
	st, key, h := agentMailWebhookHandler(t)
	const id = "moth-webhook"
	if err := st.Put(&cases.Case{
		ID: id, Status: cases.StatusAwaitingPhoto,
		Events: []cases.Event{{Kind: "email", Ref: "evt-closure", Summary: "Original closure"}},
		Drafts: []cases.Draft{{Kind: "rephoto"}},
	}); err != nil {
		t.Fatal(err)
	}
	const body = `{"event_type":"message.received","event_id":"evt-closure","message":{"inbox_id":"moth@example.test","message_id":"msg-closure","subject":"moth-webhook is now closed"}}`
	w := httptest.NewRecorder()
	h.ServeHTTP(w, signedAgentMailRequest(key, "legacy-retry", body))
	if w.Code != http.StatusNoContent {
		t.Fatalf("webhook = %d, want %d", w.Code, http.StatusNoContent)
	}
	c, err := st.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Events) != 1 || len(c.Drafts) != 1 {
		t.Fatalf("events = %d, drafts = %d; want one of each", len(c.Events), len(c.Drafts))
	}
	if event := c.Events[0]; event.Ref != "msg-closure" || event.Summary != "Original closure" {
		t.Fatalf("event = %+v", event)
	}
}

func agentMailWebhookHandler(t *testing.T) (*store.Store, []byte, http.Handler) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := []byte("test webhook signing secret")
	s := &Server{
		Engine:        &engine.Engine{Store: st},
		Verify:        true,
		WebhookSecret: "whsec_" + base64.StdEncoding.EncodeToString(key),
		WebhookInbox:  "moth@example.test",
	}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	return st, key, h
}

func signedAgentMailRequest(key []byte, id, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/webhook/agentmail", strings.NewReader(body))
	stamp := fmt.Sprint(time.Now().Unix())
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "%s.%s.%s", id, stamp, body)
	r.Header.Set("svix-id", id)
	r.Header.Set("svix-timestamp", stamp)
	r.Header.Set("svix-signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return r
}

func TestAgentMailWebhookAndPollRecordOneEventPerMessage(t *testing.T) {
	const id = "moth-overlap"
	const threadPath = "/v0/inboxes/moth@example.test/threads"
	const closure = `{"message_id":"<closure=1@example.test>","timestamp":"2026-11-28T15:00:00Z","subject":"Case moth-overlap is now closed"}`
	const receipt = `{"message_id":"<receipt=1@example.test>","timestamp":"2026-11-28T14:55:00Z","subject":"We have received your report for moth-overlap"}`
	var failPoll atomic.Bool
	failPoll.Store(true)
	inbox := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case threadPath:
			fmt.Fprint(w, `{"threads":[{"thread_id":"overlap"}]}`)
		case threadPath + "/overlap":
			if failPoll.Load() {
				http.Error(w, "private inbox response", http.StatusBadGateway)
				return
			}
			fmt.Fprintf(w, `{"messages":[%s,%s]}`, receipt, closure)
		default:
			http.NotFound(w, r)
		}
	}))
	defer inbox.Close()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Put(&cases.Case{ID: id, Status: cases.StatusSubmitted}); err != nil {
		t.Fatal(err)
	}
	key := []byte("test webhook signing secret")
	s := &Server{
		Engine: &engine.Engine{
			Store: st,
			Mail:  &mail.Client{Base: inbox.URL, InboxID: "moth@example.test", HTTP: inbox.Client()},
			Now:   func() time.Time { return time.Date(2026, 11, 28, 15, 5, 0, 0, time.UTC) },
		},
		TickSecret:    "test-tick-secret",
		Verify:        true,
		WebhookSecret: "whsec_" + base64.StdEncoding.EncodeToString(key),
	}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	deliver := func(eventID, msg string) {
		t.Helper()
		r := signedAgentMailRequest(key, eventID, fmt.Sprintf(`{"event_type":"message.received","event_id":%q,"message":%s}`, eventID, msg))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			t.Fatalf("webhook = %d, want %d", w.Code, http.StatusNoContent)
		}
	}
	deliver("receipt-webhook", receipt)

	tick := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/tick", nil)
		r.Header.Set("Authorization", "Bearer "+s.TickSecret)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	failed := tick()
	if failed.Code != http.StatusInternalServerError || strings.Contains(failed.Body.String(), "private inbox response") {
		t.Fatalf("failed tick returned status %d with an unexpected response", failed.Code)
	}
	failPoll.Store(false)
	w := tick()
	if w.Code != http.StatusOK {
		t.Fatalf("tick = %d, want %d", w.Code, http.StatusOK)
	}
	var res engine.TickResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Polled != 2 || res.Ingested != 1 {
		t.Fatalf("tick polled %d and ingested %d; want 2 and 1", res.Polled, res.Ingested)
	}

	deliver("closure-webhook", closure)
	c, err := st.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != cases.StatusAwaitingPhoto || len(c.Events) != 2 || len(c.Drafts) != 1 {
		t.Fatalf("status = %q, events = %d, drafts = %d", c.Status, len(c.Events), len(c.Drafts))
	}
}
