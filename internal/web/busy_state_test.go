package web

import (
	"context"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/store"
)

// busyState is what a reporter sees on New report while Find the owner runs.
type busyState struct {
	Disabled, UseDisabled bool
	AriaBusy              string
	Label, Status         string
	Cursor, Opacity       string
}

// TestFindOwnerShowsBusyState stops POST /cases from navigating so
// the busy state can be observed on the real dashboard. Real routing usually
// answers too quickly to see it; the interception lives only in the test server.
func TestFindOwnerShowsBusyState(t *testing.T) {
	mode := os.Getenv("MOTH_TEST_BROWSER")
	if mode == "" {
		t.Skip("set MOTH_TEST_BROWSER=headed or headless to exercise Chrome")
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Engine: &engine.Engine{Store: st}}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	owner := signIn(t, s, h)
	photo := filepath.Join(t.TempDir(), "streetlight.jpg")
	writeTestJPEG(t, photo)

	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/cases" {
			// 204 cancels the form navigation, so the page stays exactly as the
			// reporter sees it while the lookup runs. Chrome stops answering
			// script calls on a page whose navigation is still pending.
			posts.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		owner.ServeHTTP(w, r)
	}))
	defer srv.Close()

	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("headless", mode == "headless"))
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	ctx, cancelTimeout := context.WithTimeout(ctx, 30*time.Second)
	defer cancelTimeout()

	const readState = `(() => {
		const form = document.querySelector("#report-form");
		const submit = document.querySelector("#submit-report");
		const style = getComputedStyle(submit);
		return {
			Disabled: submit.disabled,
			UseDisabled: document.querySelector("#use-location").disabled,
			AriaBusy: form.getAttribute("aria-busy") || "",
			Label: document.querySelector("#submit-label").textContent,
			Status: document.querySelector("#geo-status").textContent,
			Cursor: style.cursor,
			Opacity: style.opacity,
		};
	})()`
	const idle = `document.querySelector("#submit-label").textContent === "Find the owner" &&
		!document.querySelector("#report-form").hasAttribute("aria-busy")`

	var busy busyState
	if err := chromedp.Run(ctx,
		chromedp.Navigate(srv.URL+"/"),
		chromedp.SetUploadFiles("#report-photo", []string{photo}, chromedp.ByQuery),
		chromedp.SetValue("#lat", "28.054591", chromedp.ByQuery),
		chromedp.SetValue("#lon", "-82.398268", chromedp.ByQuery),
		chromedp.Click("#submit-report", chromedp.ByQuery),
		chromedp.Poll(`document.querySelector("#submit-label").textContent.startsWith("Checking")`, nil),
		// A second submit while the lookup runs must not send another report. The
		// disabled button ignores clicks, so submit the form directly.
		chromedp.Evaluate(`document.querySelector("#report-form").requestSubmit()`, nil),
		chromedp.Evaluate(readState, &busy),
	); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		name      string
		got, want any
	}{
		{"button disabled", busy.Disabled, true},
		{"location button disabled", busy.UseDisabled, true},
		{"form aria-busy", busy.AriaBusy, "true"},
		{"button label", busy.Label, "Checking inventories…"},
		{"status", busy.Status, "Checking the streetlight and road inventories. This can take a few seconds."},
		{"cursor", busy.Cursor, "wait"},
		{"opacity", busy.Opacity, "0.7"},
	} {
		if check.got != check.want {
			t.Errorf("while checking, %s = %v, want %v", check.name, check.got, check.want)
		}
	}

	var after busyState
	if err := chromedp.Run(ctx,
		// Back can restore the busy page from the back/forward cache, which fires
		// pageshow with persisted set. Real Back navigation is not used here: in
		// automated Chrome the cache is often off and restore fires no load event.
		chromedp.Evaluate(`window.dispatchEvent(new PageTransitionEvent("pageshow", {persisted: true}))`, nil),
		chromedp.Poll(idle, nil),
		chromedp.Evaluate(readState, &after),
	); err != nil {
		t.Fatal(err)
	}
	if after.Disabled || after.UseDisabled || after.AriaBusy != "" || after.Status != "" {
		t.Errorf("after pageshow the form stayed busy: %+v", after)
	}
	// The POST can reach the test server after the page already shows the busy
	// state, so wait for it, then allow time for a duplicate to arrive.
	for deadline := time.Now().Add(5 * time.Second); posts.Load() == 0 && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if got := posts.Load(); got != 1 {
		t.Errorf("Find the owner sent %d reports, want 1", got)
	}
}

func writeTestJPEG(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
}
