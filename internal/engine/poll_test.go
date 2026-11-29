package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ackberry/moth/internal/ai"
	"github.com/Ackberry/moth/internal/cases"
	"github.com/Ackberry/moth/internal/mail"
)

func TestTickRetriesFailedFirstPollFromOriginalLookback(t *testing.T) {
	eng := testEngine(t)
	ctx := context.Background()
	now := eng.now()
	eng.Now = func() time.Time { return now }
	wantAfter := now.Add(-7*24*time.Hour - time.Minute)
	pollErr := errors.New("inbox temporarily unavailable")
	eng.Mail = &pollMail{recent: func(_ context.Context, after time.Time) ([]mail.Message, error) {
		if !after.Equal(wantAfter) {
			t.Errorf("poll after = %v, want %v", after, wantAfter)
		}
		if pollErr == nil {
			now = now.Add(2 * time.Minute)
		}
		return nil, pollErr
	}}
	if _, err := eng.Tick(ctx); !errors.Is(err, pollErr) {
		t.Fatalf("first tick error = %v, want %v", err, pollErr)
	}
	assertPollCursor(t, eng, wantAfter.Add(time.Minute))

	now = now.Add(24 * time.Hour)
	started := now
	pollErr = nil
	if _, err := eng.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	assertPollCursor(t, eng, started)
}

func TestTickRetriesPartialProcessingWithoutDuplicatingEvents(t *testing.T) {
	eng := testEngine(t)
	ctx := context.Background()
	const id = "moth-target"
	now := eng.now()
	if err := eng.Store.Put(&cases.Case{ID: id, Status: cases.StatusSubmitted, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	previous := now.Add(-time.Hour)
	if err := eng.Store.SaveState(tickStateFile, tickState{LastPoll: previous}); err != nil {
		t.Fatal(err)
	}
	eng.Mail = &pollMail{recent: func(_ context.Context, after time.Time) ([]mail.Message, error) {
		if want := previous.Add(-time.Minute); !after.Equal(want) {
			t.Errorf("poll after = %v, want %v", after, want)
		}
		return []mail.Message{
			{ID: "closure", Timestamp: now.Add(-time.Minute), Subject: "TECO-10001", Text: "Resolved."},
			{ID: "receipt", Timestamp: now.Add(-2 * time.Minute), Subject: id, Text: "We have received your report. Request number TECO-10001."},
		}, nil
	}}
	decider := &pollDecider{err: errors.New("model unavailable")}
	eng.Decider = decider
	first, err := eng.Tick(ctx)
	if err == nil || first.Ingested != 1 {
		t.Fatalf("first tick ingested %d, err = %v; want 1 and an error", first.Ingested, err)
	}
	assertPollCursor(t, eng, previous)

	decider.err = nil
	retry, err := eng.Tick(ctx)
	if err != nil || retry.Polled != 2 || retry.Ingested != 1 {
		t.Fatalf("retry polled %d, ingested %d, err = %v; want 2, 1, nil", retry.Polled, retry.Ingested, err)
	}
	assertPollCursor(t, eng, now)
	c, err := eng.Store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != cases.StatusAwaitingPhoto || len(c.Events) != 2 || c.Events[0].Ref != "receipt" || c.Events[1].Ref != "closure" || len(c.Drafts) != 1 {
		t.Fatalf("status = %q, events = %v, drafts = %d", c.Status, c.Events, len(c.Drafts))
	}
}

func TestTickRevisitsUnmatchedMailAfterConfirmation(t *testing.T) {
	eng := testEngine(t)
	ctx := context.Background()
	now := eng.now()
	const id = "moth-target"
	if err := eng.Store.Put(&cases.Case{ID: id, Status: cases.StatusSubmitted, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	messages := []mail.Message{
		{ID: "receipt", Timestamp: now.Add(-time.Minute), Subject: id, Text: "We received your report. Request number TECO-10001."},
		{ID: "progress", Timestamp: now.Add(-2 * time.Minute), Subject: "Status update for TECO-10001", Text: "A technician has been assigned."},
		{ID: "unrelated", Timestamp: now.Add(-3 * time.Minute), Subject: "Status update for TECO-99999"},
	}
	eng.Mail = &pollMail{recent: func(context.Context, time.Time) ([]mail.Message, error) {
		return append([]mail.Message(nil), messages...), nil
	}}

	for _, want := range []int{2, 0} {
		res, err := eng.Tick(ctx)
		if err != nil || res.Polled != 3 || res.Ingested != want {
			t.Fatalf("tick polled %d, ingested %d, err = %v; want 3, %d, nil", res.Polled, res.Ingested, err, want)
		}
		assertPollCursor(t, eng, now)
		c, err := eng.Store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if c.Status != cases.StatusInProgress || c.RequestNumber != "TECO-10001" || len(c.Events) != 2 ||
			c.Events[0].Ref != "receipt" || c.Events[1].Ref != "progress" || len(c.Drafts) != 0 {
			t.Fatalf("status = %q, request = %q, events = %v, drafts = %d", c.Status, c.RequestNumber, c.Events, len(c.Drafts))
		}
	}
}

func TestTickKeepsCursorWhenCheckpointWriteFails(t *testing.T) {
	eng := testEngine(t)
	started := eng.now()
	previous := started.Add(-time.Hour)
	if err := eng.Store.SaveState(tickStateFile, tickState{LastPoll: previous}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(eng.Store.Dir(), tickStateFile+".tmp")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	eng.Mail = &fakeMail{}
	if _, err := eng.Tick(context.Background()); err == nil {
		t.Fatal("tick succeeded with an unwritable checkpoint")
	}
	assertPollCursor(t, eng, previous)
}

func assertPollCursor(t *testing.T, eng *Engine, want time.Time) {
	t.Helper()
	var state tickState
	if err := eng.Store.LoadState(tickStateFile, &state); err != nil {
		t.Fatal(err)
	}
	if !state.LastPoll.Equal(want) {
		t.Fatalf("poll cursor = %v, want %v", state.LastPoll, want)
	}
}

type pollMail struct {
	fakeMail
	recent func(context.Context, time.Time) ([]mail.Message, error)
}

func (m *pollMail) RecentMessages(ctx context.Context, after time.Time) ([]mail.Message, error) {
	return m.recent(ctx, after)
}

type pollDecider struct {
	ai.Mock
	err error
}

func (d *pollDecider) Classify(context.Context, string, string) (string, error) {
	return mail.KindClosed, d.err
}
