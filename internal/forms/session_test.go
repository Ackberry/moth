package forms

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

// openFixtureSession is opt-in so regular tests can run without Chrome.
func openFixtureSession(t *testing.T, url string) (*Session, context.Context) {
	t.Helper()
	mode := os.Getenv("MOTH_TEST_BROWSER")
	if mode == "" {
		t.Skip("set MOTH_TEST_BROWSER=headed or headless to exercise Chrome")
	}
	if mode != "headed" && mode != "headless" {
		t.Fatalf("unknown MOTH_TEST_BROWSER mode %q", mode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	openSession := Open
	if mode == "headless" {
		openSession = func(ctx context.Context, url string) (*Session, error) {
			return open(ctx, url, true)
		}
	}
	s, err := openSession(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, ctx
}

func TestBrowserHandoff(t *testing.T) {
	var submissions atomic.Int32
	report := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/submit" {
			submissions.Add(1)
			select {
			case report <- r.PostFormValue("location") + "|" + r.PostFormValue("phone"):
			default:
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.ServeFile(w, r, "testdata/handoff.html")
	}))
	t.Cleanup(server.Close)

	s, ctx := openFixtureSession(t, server.URL)

	const location = "Fowler & 51st"
	const phone = "813-555-0100"
	if err := s.Fill("#location", location); err != nil {
		t.Fatal(err)
	}
	if err := s.Advance("#next"); err == nil {
		t.Fatal("advanced with a required phone number missing")
	}
	// Raw browser actions simulate the reporter only in this local fixture.
	if err := s.Pause(func(ctx context.Context) error {
		return chromedp.Run(ctx,
			chromedp.SetValue("#phone", phone, chromedp.ByQuery),
			chromedp.Evaluate(`document.querySelector("#phone").dispatchEvent(new Event("input"))`, nil),
		)
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Fill("#phone", "should preserve the reporter's entry"); err != nil {
		t.Fatal(err)
	}
	if err := s.Advance("#next"); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Run(s.ctx, chromedp.WaitVisible("#complete", chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	if err := s.Advance("#review"); err == nil {
		t.Fatal("advanced before the simulated challenge was completed")
	}
	if err := s.Pause(func(ctx context.Context) error {
		return chromedp.Run(ctx, chromedp.Evaluate(`document.querySelector("#complete").click()`, nil))
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Advance("#review"); err != nil {
		t.Fatal(err)
	}

	var gotLocation, gotPhone string
	if err := chromedp.Run(s.ctx,
		chromedp.WaitVisible("#filing", chromedp.ByQuery),
		chromedp.Value("#review-location", &gotLocation, chromedp.ByQuery),
		chromedp.Value("#review-phone", &gotPhone, chromedp.ByQuery),
	); err != nil {
		t.Fatal(err)
	}
	if gotLocation != location || gotPhone != phone {
		t.Fatalf("review values = (%q, %q), want (%q, %q)", gotLocation, gotPhone, location, phone)
	}
	if err := s.Advance("#submit"); err == nil {
		t.Fatal("assistance accepted the form's implicit submit button")
	}
	done := s.HandOff()
	if err := s.Fill("#review-location", "another location"); !errors.Is(err, errHandoff) {
		t.Fatalf("fill after handoff returned %v", err)
	}
	if err := s.Advance("#submit"); !errors.Is(err, errHandoff) {
		t.Fatalf("advance after handoff returned %v", err)
	}
	if got := submissions.Load(); got != 0 {
		t.Fatalf("assistance submitted %d report(s)", got)
	}

	const correctedLocation = location + " and service road"
	if err := chromedp.Run(s.ctx,
		chromedp.SetValue("#review-location", correctedLocation, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector("#submit").click()`, nil),
	); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-report:
		if want := correctedLocation + "|" + phone; got != want {
			t.Fatalf("submitted report = %q, want %q", got, want)
		}
	case <-ctx.Done():
		t.Fatal("reporter submission did not reach the fixture")
	}

	browser := chromedp.FromContext(s.ctx)
	// Leave another tab open to exercise closure of the form tab by itself.
	executor := cdp.WithExecutor(ctx, browser.Browser)
	if _, err := target.CreateTarget("about:blank").Do(executor); err != nil {
		t.Fatal(err)
	}
	if err := target.CloseTarget(browser.Target.TargetID).Do(executor); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("handoff did not end when the reporter closed the form tab")
	}
}

func TestBrowserSessionStopsAfterCrossOriginRedirect(t *testing.T) {
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<input id="location" type="text">`))
	}))
	t.Cleanup(destination.Close)
	start := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusFound)
	}))
	t.Cleanup(start.Close)

	s, _ := openFixtureSession(t, start.URL)
	if err := s.Fill("#location", "Fowler & 51st"); err == nil || !strings.Contains(err.Error(), "left the expected form site") {
		t.Fatalf("fill after redirect returned %v", err)
	}
	var location string
	if err := chromedp.Run(s.ctx, chromedp.Value("#location", &location, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	if location != "" {
		t.Errorf("field on the other site was filled with %q", location)
	}
}
