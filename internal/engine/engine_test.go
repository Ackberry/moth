package engine

import (
	"context"
	"testing"
	"time"

	"github.com/Ackberry/moth/internal/ai"
	"github.com/Ackberry/moth/internal/cases"
	"github.com/Ackberry/moth/internal/mail"
	"github.com/Ackberry/moth/internal/routing"
	"github.com/Ackberry/moth/internal/store"
)

func TestClosedEmailMovesCaseToRephoto(t *testing.T) {
	eng := testEngine(t)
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
	if len(got.Drafts) != 1 || got.Drafts[0].Kind != "rephoto" {
		t.Fatalf("drafts = %+v", got.Drafts)
	}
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
	if len(fake.sent) != 1 {
		t.Fatalf("sent = %+v", fake.sent)
	}
	got, _ := eng.Store.Get("demo-fowler")
	if got.LastNudgeAt == nil || len(got.Drafts) != 1 || got.Drafts[0].Kind != "nudge" {
		t.Fatalf("case = %+v", got)
	}
}

func TestRephotoNotFixedDraftsReopen(t *testing.T) {
	eng := testEngine(t)
	eng.Decider = ai.Mock{Forced: ai.Verdict{Label: "not_fixed", Confidence: 0.74, Reason: "mock"}}
	eng.AllowVerdictOverride = true
	eng.Mail = &fakeMail{}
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
	if len(got.Drafts) != 1 || got.Drafts[0].Kind != "reopen" || !got.Drafts[0].Sent {
		t.Fatalf("drafts = %+v", got.Drafts)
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
