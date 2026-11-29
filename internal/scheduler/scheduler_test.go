package scheduler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTickResults(t *testing.T) {
	const completed = `{"poll_status":"completed","polled":1,"ingested":1,"nudged":0,"notes":["private inbox text"]}`
	const failed = `{"poll_status":"failed","polled":0,"ingested":0,"nudged":1}`
	const skipped = `{"poll_status":"skipped","polled":0,"ingested":0,"nudged":0}`
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		calls     int
		logResult string
	}{
		{"completed", 200, completed, 1, "poll=completed polled=1 ingested=1 nudged=0 success=true"},
		{"skipped", 200, skipped, 1, "poll=skipped polled=0 ingested=0 nudged=0 success=false"},
		{"missing count", 200, `{"poll_status":"completed","polled":0,"nudged":0}`, 1, "poll=invalid_response"},
		{"invalid poll status", 200, `{"poll_status":"private inbox text","polled":0,"ingested":0,"nudged":0}`, 1, "poll=invalid_response"},
		{"poll failed", 500, failed, 3, "poll=failed polled=0 ingested=0 nudged=1 success=false"},
		{"bad status with completed poll", 500, completed, 3, "poll=completed polled=1 ingested=1 nudged=0 success=false"},
		{"unavailable", 503, "private inbox text", 3, "status=503 poll=unavailable"},
		{"rate limited", 429, "", 3, "status=429 poll=unavailable"},
		{"unauthorized", 401, "", 1, "status=401 poll=authentication_failed"},
		{"forbidden", 403, "", 1, "status=403 poll=authentication_failed"},
		{"not found", 404, "", 1, "status=404 poll=unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/tick" ||
					r.Header.Get("Authorization") != "Bearer fake-secret" {
					t.Error("expected an authenticated POST to /tick")
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			var logs bytes.Buffer
			s := Scheduler{
				endpoint:    server.URL + "/tick",
				secret:      "fake-secret",
				client:      server.Client(),
				logger:      log.New(&logs, "", 0),
				retryDelays: []time.Duration{0, 0},
			}
			s.tick(context.Background())
			if got := calls.Load(); got != int32(tc.calls) {
				t.Errorf("got %d attempts, want %d", got, tc.calls)
			}
			if got := logs.String(); !strings.Contains(got, tc.logResult) ||
				strings.Contains(got, "private inbox text") || strings.Contains(got, "fake-secret") {
				t.Errorf("unexpected logs %q", got)
			}
		})
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTickRetriesNetworkError(t *testing.T) {
	var calls int
	s := Scheduler{
		endpoint: "https://moth.example/tick",
		client: &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("connection failed")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
				`{"poll_status":"completed","polled":0,"ingested":0,"nudged":0}`,
			))}, nil
		})},
		logger:      log.New(io.Discard, "", 0),
		retryDelays: []time.Duration{0, 0},
	}
	s.tick(context.Background())
	if calls != 2 {
		t.Errorf("got %d attempts, want 2", calls)
	}
}

func TestExpiryStopsAttempts(t *testing.T) {
	expiry := time.Now().Add(-time.Minute)
	ctx, cancel := context.WithDeadline(context.Background(), expiry)
	defer cancel()
	s := Scheduler{client: &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("attempted to poll after expiry")
		return nil, nil
	})}}
	s.Run(context.Background(), expiry)
	s.tick(ctx)
}

func TestExpiryStopsRetry(t *testing.T) {
	expiry := time.Now().Add(100 * time.Millisecond)
	ctx, cancel := context.WithDeadline(context.Background(), expiry)
	defer cancel()
	var calls int
	s := Scheduler{
		endpoint: "https://moth.example/tick",
		client: &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
			calls++
			return nil, errors.New("connection failed")
		})},
		logger:      log.New(io.Discard, "", 0),
		retryDelays: []time.Duration{time.Minute},
	}
	s.tick(ctx)
	if calls != 1 {
		t.Errorf("got %d attempts, want only the one before expiry", calls)
	}
}
