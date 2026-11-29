package scheduler

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"time"
)

// Scheduler makes outbound ticks for the Fly trial.
type Scheduler struct {
	endpoint    string
	secret      string
	client      *http.Client
	logger      *log.Logger
	retryDelays []time.Duration
}

// New creates a scheduler for the Sprite's HTTPS tick endpoint.
func New(endpoint, secret string, logger *log.Logger) *Scheduler {
	return &Scheduler{
		endpoint: endpoint,
		secret:   secret,
		client: &http.Client{
			Timeout: 90 * time.Second,
			// Keep credentials and retry decisions with the configured endpoint.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		logger:      logger,
		retryDelays: []time.Duration{5 * time.Second, 10 * time.Second},
	}
}

// Run triggers ticks every quarter hour until expiry or cancellation.
func (s *Scheduler) Run(ctx context.Context, expiry time.Time) {
	ctx, cancel := context.WithDeadline(ctx, expiry)
	defer cancel()
	s.run(ctx, 15*time.Minute)
}

// run waits for UTC interval boundaries so restarts do not trigger extra ticks.
func (s *Scheduler) run(ctx context.Context, interval time.Duration) {
	expiry, _ := ctx.Deadline()
	for ctx.Err() == nil {
		next := time.Now().UTC().Truncate(interval).Add(interval)
		if !next.Before(expiry) {
			<-ctx.Done()
			return
		}
		if !wait(ctx, time.Until(next)) {
			return
		}
		s.tick(ctx)
	}
}

// tick keeps all retries within the trial deadline carried by ctx.
func (s *Scheduler) tick(ctx context.Context) {
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return
		}
		if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
			return
		}
		if !s.attempt(ctx, attempt+1) || attempt == len(s.retryDelays) {
			return
		}
		if !wait(ctx, s.retryDelays[attempt]) {
			return
		}
	}
}

type tickResult struct {
	PollStatus string `json:"poll_status"`
	Polled     *int   `json:"polled"`
	Ingested   *int   `json:"ingested"`
	Nudged     *int   `json:"nudged"`
}

// attempt returns whether to retry and logs only allowlisted response fields.
func (s *Scheduler) attempt(ctx context.Context, number int) bool {
	started := time.Now().UTC().Format(time.RFC3339Nano)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, nil)
	if err != nil {
		s.logger.Printf("attempt_at=%s attempt=%d status=none poll=invalid_request", started, number)
		return false
	}
	req.Header.Set("Authorization", "Bearer "+s.secret)
	req.Header.Set("User-Agent", "moth-fly-tick")
	res, err := s.client.Do(req)
	if err != nil {
		s.logger.Printf("attempt_at=%s attempt=%d status=none poll=request_error", started, number)
		return true
	}
	defer res.Body.Close()

	switch res.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		s.logger.Printf("attempt_at=%s attempt=%d status=%d poll=authentication_failed", started, number, res.StatusCode)
		return false
	case http.StatusOK, http.StatusInternalServerError:
		return s.logResult(started, number, res)
	default:
		s.logger.Printf("attempt_at=%s attempt=%d status=%d poll=unavailable", started, number, res.StatusCode)
	}
	switch res.StatusCode {
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// logResult validates the tick contract without printing the response body or notes.
func (s *Scheduler) logResult(started string, number int, res *http.Response) bool {
	const maxResultSize = 16 << 10
	var result tickResult
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResultSize+1))
	if err != nil {
		s.logger.Printf("attempt_at=%s attempt=%d status=%d poll=response_error", started, number, res.StatusCode)
		return true
	}
	if len(body) > maxResultSize || json.Unmarshal(body, &result) != nil || !result.valid() {
		s.logger.Printf("attempt_at=%s attempt=%d status=%d poll=invalid_response", started, number, res.StatusCode)
		return res.StatusCode == http.StatusInternalServerError
	}
	success := res.StatusCode == http.StatusOK && result.PollStatus == "completed"
	s.logger.Printf("attempt_at=%s attempt=%d status=%d poll=%s polled=%d ingested=%d nudged=%d success=%t",
		started, number, res.StatusCode, result.PollStatus, *result.Polled, *result.Ingested, *result.Nudged, success)
	return res.StatusCode == http.StatusInternalServerError
}

func (r tickResult) valid() bool {
	switch r.PollStatus {
	case "completed", "skipped", "failed":
		return r.Polled != nil && *r.Polled >= 0 && r.Ingested != nil && *r.Ingested >= 0 &&
			r.Nudged != nil && *r.Nudged >= 0
	}
	return false
}

func wait(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
