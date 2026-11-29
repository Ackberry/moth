package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ackberry/moth/internal/ai"
	"github.com/Ackberry/moth/internal/cases"
	"github.com/Ackberry/moth/internal/draft"
	"github.com/Ackberry/moth/internal/mail"
	"github.com/Ackberry/moth/internal/routing"
	"github.com/Ackberry/moth/internal/store"
)

func TestClosedEmailMovesCaseToRephoto(t *testing.T) {
	eng := testEngine(t)
	fake := &fakeMail{}
	eng.Mail = fake
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	if err := eng.Store.Put(&cases.Case{
		ID: "demo-fowler", Status: cases.StatusSubmitted, RequestNumber: "TECO-10001",
		Agency: routing.AgencyTECO, PoleID: "2714845261", ReporterEmail: "neighbor@example.com",
		CreatedAt: now, UpdatedAt: now, LocationText: "FOWLER AVE AND 51ST",
	}); err != nil {
		t.Fatal(err)
	}
	id, err := eng.Ingest(context.Background(), Inbound{
		From:    "TECO <streetlights@agency.example>",
		Subject: "Request TECO-10001 is now closed",
		Body:    "The repair is complete for case demo-fowler.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if id != "demo-fowler" {
		t.Fatalf("matched %q", id)
	}
	got, err := eng.Store.Get("demo-fowler")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != cases.StatusAwaitingPhoto {
		t.Fatalf("status = %s", got.Status)
	}
	if got.AgencyEmail != "streetlights@agency.example" {
		t.Fatalf("agency email = %q", got.AgencyEmail)
	}
	assertUnsentDraft(t, fake, got.Drafts, "rephoto", "neighbor@example.com")
}

func TestInboundMailUpdatesIntendedCase(t *testing.T) {
	eng := testEngine(t)
	ctx := context.Background()
	target := &cases.Case{ID: "moth-target", Status: cases.StatusSubmitted, PoleID: "2714845261"}
	other := &cases.Case{ID: "moth-other", Status: cases.StatusSubmitted, PoleID: "2714845262"}
	for _, c := range []*cases.Case{target, other} {
		if err := eng.Store.Put(c); err != nil {
			t.Fatal(err)
		}
	}

	for _, tt := range []struct {
		key, subject, body, wantID string
		wantStatus                 cases.Status
		wantEvents                 int
	}{
		{"unmatched", "Request TECO-99999 is now closed", "The repair is complete.", "", cases.StatusSubmitted, 0},
		{"receipt", "We have received your report", "Case moth-target. Request number TECO-10001.", target.ID, cases.StatusConfirmed, 1},
		{"progress", "Status update for TECO-10001", "A technician has been assigned.", target.ID, cases.StatusInProgress, 2},
		{"closure", "Request TECO-10001 is now closed", "The repair is complete.", target.ID, cases.StatusAwaitingPhoto, 3},
	} {
		t.Run(tt.key, func(t *testing.T) {
			id, err := eng.Ingest(ctx, Inbound{Key: tt.key, Subject: tt.subject, Body: tt.body})
			if err != nil || id != tt.wantID {
				t.Fatalf("Ingest = %q, %v; want %q, nil", id, err, tt.wantID)
			}
			got, err := eng.Store.Get(target.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != tt.wantStatus || len(got.Events) != tt.wantEvents {
				t.Fatalf("status = %q, events = %d; want %q, %d", got.Status, len(got.Events), tt.wantStatus, tt.wantEvents)
			}
			if tt.wantEvents == 0 && !reflect.DeepEqual(got, target) {
				t.Fatal("unmatched email changed the target case")
			}
			if tt.wantEvents > 0 && got.RequestNumber != "TECO-10001" {
				t.Fatalf("request number = %q", got.RequestNumber)
			}
			untouched, err := eng.Store.Get(other.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(untouched, other) {
				t.Fatal("email changed the other case")
			}
		})
	}
}

func TestInboundMailConcurrentDelivery(t *testing.T) {
	eng := testEngine(t)
	ctx := context.Background()
	const id = "moth-target"
	if err := eng.Store.Put(&cases.Case{ID: id, Status: cases.StatusSubmitted}); err != nil {
		t.Fatal(err)
	}

	messages := []Inbound{
		{Key: "progress-1", Subject: "Status update for " + id, Body: "A technician has been assigned."},
		{Key: "progress-2", Subject: "Status update for " + id, Body: "A technician has been assigned."},
		{Key: "closure", Subject: "Case " + id + " is now closed", Body: "The repair is complete."},
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 10; i++ {
		for _, msg := range messages {
			wg.Add(1)
			go func(msg Inbound) {
				defer wg.Done()
				<-start
				if got, err := eng.Ingest(ctx, msg); err != nil || got != id {
					t.Errorf("Ingest(%q) = %q, %v; want %q, nil", msg.Key, got, err, id)
				}
			}(msg)
		}
	}
	close(start)
	wg.Wait()

	got, err := eng.Store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != cases.StatusAwaitingPhoto || len(got.Events) != len(messages) || len(got.Drafts) != 1 {
		t.Fatalf("status = %q, events = %d, drafts = %d", got.Status, len(got.Events), len(got.Drafts))
	}
	for _, msg := range messages {
		if !got.HasRef(msg.Key) {
			t.Errorf("missing event for %q", msg.Key)
		}
	}
}

func TestInboundMailRetriesFailedSave(t *testing.T) {
	eng := testEngine(t)
	ctx := context.Background()
	target := &cases.Case{ID: "moth-target", Status: cases.StatusSubmitted}
	other := &cases.Case{ID: "moth-other", Status: cases.StatusSubmitted}
	for _, c := range []*cases.Case{target, other} {
		if err := eng.Store.Put(c); err != nil {
			t.Fatal(err)
		}
	}

	// Block the atomic write while leaving the existing case readable.
	tmp := filepath.Join(eng.Store.Dir(), "cases", target.ID+".json.tmp")
	if err := os.Mkdir(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	msg := Inbound{Key: "closure", Subject: "Case " + target.ID + " is now closed"}
	if id, err := eng.Ingest(ctx, msg); id != "" || err == nil {
		t.Fatalf("Ingest = %q, %v; want a save error", id, err)
	}
	got, err := eng.Store.Get(target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, target) {
		t.Fatal("failed save changed the case")
	}
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	if id, err := eng.Ingest(ctx, msg); id != target.ID || err != nil {
		t.Fatalf("retry = %q, %v; want %q, nil", id, err, target.ID)
	}

	// Reopen the store to verify deduplication survives a restart, even if
	// the replay text would now match a different case.
	st, err := store.Open(eng.Store.Dir())
	if err != nil {
		t.Fatal(err)
	}
	restarted := &Engine{Store: st}
	msg.Subject = "Case " + other.ID + " is now closed"
	if id, err := restarted.Ingest(ctx, msg); id != target.ID || err != nil {
		t.Fatalf("replay = %q, %v; want %q, nil", id, err, target.ID)
	}
	got, err = st.Get(other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, other) {
		t.Fatal("replay changed the other case")
	}
	got, err = st.Get(target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != cases.StatusAwaitingPhoto || len(got.Events) != 1 || !got.HasRef(msg.Key) || len(got.Drafts) != 1 {
		t.Fatalf("status = %q, events = %d, drafts = %d", got.Status, len(got.Events), len(got.Drafts))
	}
}

func TestTickNudgesStaleCase(t *testing.T) {
	eng := testEngine(t)
	now := eng.now()
	firstTick := now
	eng.Now = func() time.Time { return now }
	eng.StaleAfter = time.Hour
	fake := &fakeMail{}
	eng.Mail = fake
	old := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	if err := eng.Store.Put(&cases.Case{
		ID: "demo-fowler", Status: cases.StatusSubmitted, RequestNumber: "TECO-10001",
		Agency: routing.AgencyTECO, AgencyEmail: "streetlights@agency.example",
		CreatedAt: old, UpdatedAt: old, LocationText: "FOWLER AVE AND 51ST",
	}); err != nil {
		t.Fatal(err)
	}
	res, err := eng.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Nudged != 1 {
		t.Fatalf("nudged = %d notes=%v", res.Nudged, res.Notes)
	}
	// The case is stale again, but the minimum gap still applies.
	now = firstTick.Add(eng.NudgeEvery - time.Minute)
	res, err = eng.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Nudged != 0 {
		t.Fatalf("repeat tick nudged %d cases", res.Nudged)
	}
	got, err := eng.Store.Get("demo-fowler")
	if err != nil {
		t.Fatal(err)
	}
	if got.LastNudgeAt == nil || !got.LastNudgeAt.Equal(firstTick) {
		t.Fatalf("case = %+v", got)
	}
	assertUnsentDraft(t, fake, got.Drafts, "nudge", "streetlights@agency.example")
}

func TestRephotoNotFixedDraftsReopen(t *testing.T) {
	eng := testEngine(t)
	eng.Decider = ai.Mock{Forced: ai.Verdict{Label: "not_fixed", Confidence: 0.74, Reason: "mock"}}
	eng.AllowVerdictOverride = true
	fake := &fakeMail{}
	eng.Mail = fake
	photo, err := tinyJPEG()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Store.WritePhoto("demo-fowler", "before", ".jpg", photo); err != nil {
		t.Fatal(err)
	}
	now := eng.now()
	if err := eng.Store.Put(&cases.Case{
		ID: "demo-fowler", Status: cases.StatusAwaitingPhoto, Agency: routing.AgencyTECO,
		PoleID: "2714845261", RequestNumber: "TECO-10001", AgencyEmail: "desk@agency.example",
		PhotoBefore: "photos/demo-fowler/before.jpg", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := eng.AddRephoto(context.Background(), "demo-fowler", photo, "not_fixed")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != cases.StatusNotFixed || got.Verdict != "not_fixed" {
		t.Fatalf("status=%s verdict=%s", got.Status, got.Verdict)
	}
	got, err = eng.Store.Get("demo-fowler")
	if err != nil {
		t.Fatal(err)
	}
	assertUnsentDraft(t, fake, got.Drafts, "reopen", "desk@agency.example")
}

func TestTickSavesDraftAndFallbackNotice(t *testing.T) {
	const notice = "Email drafting failed. Moth used the built-in template."
	for _, tt := range []struct {
		name       string
		drafter    ai.Drafter
		wantBody   string
		wantNotice string
	}{
		{name: "model draft", drafter: stubDrafter{body: " Model draft. "}, wantBody: "Model draft."},
		{name: "model error", drafter: stubDrafter{body: "Partial draft.", err: errors.New("model unavailable")}, wantNotice: notice},
		{name: "blank response", drafter: stubDrafter{body: " \n "}, wantNotice: notice},
		{name: "template only"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			eng := testEngine(t)
			eng.Drafter = tt.drafter
			if _, err := eng.Seed(context.Background()); err != nil {
				t.Fatal(err)
			}
			if _, err := eng.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			c, err := eng.Store.Get("demo-fowler")
			if err != nil {
				t.Fatal(err)
			}
			if len(c.Drafts) != 1 {
				t.Fatalf("drafts = %+v", c.Drafts)
			}
			wantBody := tt.wantBody
			if wantBody == "" {
				wantBody = strings.TrimSpace(draft.Compose(eng.facts(c, "nudge")))
			}
			if d := c.Drafts[0]; d.Body != wantBody || d.Error != tt.wantNotice {
				t.Fatalf("draft body = %q, notice = %q; want body = %q, notice = %q", d.Body, d.Error, wantBody, tt.wantNotice)
			}
		})
	}
}

func assertUnsentDraft(t *testing.T, mailer *fakeMail, drafts []cases.Draft, kind, to string) {
	t.Helper()
	if len(mailer.sent) != 0 {
		t.Fatalf("unexpected sends: %v", mailer.sent)
	}
	if len(drafts) != 1 {
		t.Fatalf("got %d drafts, want 1", len(drafts))
	}
	if d := drafts[0]; d.Kind != kind || d.To != to || d.Sent || d.Body == "" {
		t.Fatalf("draft = %+v, want unsent %s draft for %s with a body", d, kind, to)
	}
}

func testEngine(t *testing.T) *Engine {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	when := time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)
	return &Engine{
		Store:      st,
		Decider:    ai.Mock{},
		Drafter:    ai.Mock{},
		Inbox:      "moth@example.com",
		StaleAfter: 72 * time.Hour,
		NudgeEvery: 24 * time.Hour,
		Now:        func() time.Time { return when },
	}
}

type stubDrafter struct {
	body string
	err  error
}

func (s stubDrafter) Draft(context.Context, string) (string, error) {
	return s.body, s.err
}

type fakeMail struct {
	sent []string
}

func (f *fakeMail) Configured() bool { return true }
func (f *fakeMail) RecentMessages(context.Context, time.Time) ([]mail.Message, error) {
	return nil, nil
}
func (f *fakeMail) Send(_ context.Context, to, subject, _ string) error {
	f.sent = append(f.sent, to+" "+subject)
	return nil
}
