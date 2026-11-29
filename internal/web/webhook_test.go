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

func TestAgentMailCaseLifecycleAcrossWebhookAndPoll(t *testing.T) {
	const id = "moth-overlap"
	const inboxID = "moth@example.test"
	const reporter = "reporter@example.test"
	const threadPath = "/v0/inboxes/" + inboxID + "/threads"
	const receipt = `{"inbox_id":"moth@example.test","message_id":"<receipt=1@example.test>","timestamp":"2026-11-28T14:55:00Z","subject":"We have received your report for moth-overlap. Request number TEST-10001."}`
	const progress = `{"inbox_id":"moth@example.test","message_id":"<progress=1@example.test>","timestamp":"2026-11-28T14:57:00Z","subject":"Status update for TEST-10001","extracted_text":"A technician has been assigned."}`
	const closure = `{"inbox_id":"moth@example.test","message_id":"<closure=1@example.test>","timestamp":"2026-11-28T15:00:00Z","subject":"Request TEST-10001","extracted_text":"The repair is complete."}`
	const unmatched = `{"inbox_id":"moth@example.test","message_id":"<unmatched=1@example.test>","timestamp":"2026-11-28T15:01:00Z","subject":"Status update for TEST-99999"}`
	var failPoll, includeClosure atomic.Bool
	failPoll.Store(true)
	inbox := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected AgentMail request method %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case threadPath:
			fmt.Fprint(w, `{"threads":[{"thread_id":"overlap"}]}`)
		case threadPath + "/overlap":
			if failPoll.Load() {
				http.Error(w, "private inbox response", http.StatusBadGateway)
				return
			}
			if includeClosure.Load() {
				fmt.Fprintf(w, `{"messages":[%s,%s,%s,%s]}`, receipt, progress, closure, unmatched)
				return
			}
			fmt.Fprintf(w, `{"messages":[%s,%s]}`, receipt, progress)
		default:
			http.NotFound(w, r)
		}
	}))
	defer inbox.Close()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Put(&cases.Case{ID: id, Status: cases.StatusSubmitted, ReporterEmail: reporter}); err != nil {
		t.Fatal(err)
	}
	const otherID = "moth-unrelated"
	now := time.Date(2026, 11, 28, 14, 57, 30, 0, time.UTC)
	if err := st.Put(&cases.Case{ID: otherID, Status: cases.StatusSubmitted, RequestNumber: "TEST-10002", UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.Put(&cases.Case{ID: "moth-stale", Status: cases.StatusSubmitted, UpdatedAt: now.Add(-7 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	key := []byte("test webhook signing secret")
	s := &Server{
		Engine: &engine.Engine{
			Store: st,
			Mail:  &mail.Client{Base: inbox.URL, InboxID: inboxID, HTTP: inbox.Client()},
			Now:   func() time.Time { return now },
		},
		TickSecret:    "test-tick-secret",
		Verify:        true,
		WebhookSecret: "whsec_" + base64.StdEncoding.EncodeToString(key),
		WebhookInbox:  inboxID,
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
	wantEvents := []struct {
		ref, classification string
	}{
		{"<receipt=1@example.test>", mail.KindConfirmation},
		{"<progress=1@example.test>", mail.KindUpdate},
		{"<closure=1@example.test>", mail.KindClosed},
	}
	assertCase := func(status cases.Status, eventCount int) *cases.Case {
		t.Helper()
		c, err := st.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if c.Status != status || c.RequestNumber != "TEST-10001" || len(c.Events) != eventCount {
			t.Fatalf("status = %q, request = %q, events = %d; want %q, TEST-10001, %d", c.Status, c.RequestNumber, len(c.Events), status, eventCount)
		}
		for i, want := range wantEvents[:eventCount] {
			event := c.Events[i]
			if event.Kind != "email" || event.Ref != want.ref || event.Classification != want.classification {
				t.Fatalf("event %d = (%q, %q, %q), want (%q, %q, %q)", i,
					event.Kind, event.Ref, event.Classification, "email", want.ref, want.classification)
			}
		}
		return c
	}

	deliver("receipt-webhook", receipt)
	assertCase(cases.StatusConfirmed, 1)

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
	var failedResult engine.TickResult
	if err := json.Unmarshal(failed.Body.Bytes(), &failedResult); err != nil {
		t.Fatal(err)
	}
	if failedResult.PollStatus != engine.PollFailed || failedResult.Nudged != 1 {
		t.Fatalf("failed tick result = %+v, want failed poll and one saved nudge", failedResult)
	}
	assertCase(cases.StatusConfirmed, 1)
	failPoll.Store(false)

	assertTick := func(wantPolled, wantIngested int) {
		t.Helper()
		w := tick()
		if w.Code != http.StatusOK {
			t.Fatalf("tick = %d, want %d", w.Code, http.StatusOK)
		}
		var res engine.TickResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.PollStatus != engine.PollCompleted || res.Polled != wantPolled || res.Ingested != wantIngested || res.Nudged != 0 {
			t.Fatalf("tick result = %+v, want completed poll, %d polled, %d ingested, zero nudged", res, wantPolled, wantIngested)
		}
	}
	assertTick(2, 1)
	assertCase(cases.StatusInProgress, 2)

	now = now.Add(5 * time.Minute)
	deliver("closure-webhook", closure)
	assertCase(cases.StatusAwaitingPhoto, 3)
	deliver("closure-webhook", closure)
	deliver("unmatched-webhook", unmatched)
	includeClosure.Store(true)
	assertTick(3, 0)

	c := assertCase(cases.StatusAwaitingPhoto, 3)
	if len(c.Drafts) != 1 || c.Drafts[0].Kind != "rephoto" || c.Drafts[0].To != reporter || c.Drafts[0].Sent {
		t.Fatal("expected exactly one unsent re-photo draft addressed to the reporter")
	}
	other, err := st.Get(otherID)
	if err != nil {
		t.Fatal(err)
	}
	if other.Status != cases.StatusSubmitted || len(other.Events) != 0 || len(other.Drafts) != 0 {
		t.Fatal("the other case changed")
	}
}
