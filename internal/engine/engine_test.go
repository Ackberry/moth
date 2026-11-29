package engine

import (
	"context"
	"errors"
	"strings"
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

func TestTickNudgesStaleCase(t *testing.T) {
	eng := testEngine(t)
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
	if got.LastNudgeAt == nil || !got.LastNudgeAt.Equal(eng.now()) {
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
func (f *fakeMail) Recent(context.Context, time.Time) ([]mail.Thread, error) {
	return nil, nil
}
func (f *fakeMail) ThreadText(context.Context, string) (string, string, string, error) {
	return "", "", "", nil
}
func (f *fakeMail) Send(_ context.Context, to, subject, _ string) error {
	f.sent = append(f.sent, to+" "+subject)
	return nil
}
