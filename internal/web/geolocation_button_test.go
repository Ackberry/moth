package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/store"
)

// geoFixture has the New report controls app.js expects. The stubbed geolocation
// keeps the success callback so the test decides when the location arrives.
const geoFixture = `<!doctype html><html><body>
<form id="report-form" action="/hold" method="post">
  <input name="lat" id="lat"><input name="lon" id="lon"><input name="pole_tag">
  <button type="button" id="use-location" hidden>Use my location</button>
  <details id="report-samples" hidden></details>
  <p id="geo-status"></p>
  <button type="submit" id="submit-report"><span id="submit-label">Find the owner</span></button>
</form>
<script>
Object.defineProperty(navigator, "geolocation", {value: {
	getCurrentPosition: success => { window.locate = () => success({coords: {latitude: 28.05, longitude: -82.4}}); },
}});
</script>
<script src="/static/app.js"></script>
</body></html>`

func TestLateLocationDoesNotOverwriteSubmitStatus(t *testing.T) {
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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fixture":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, geoFixture)
		case "/hold":
			// 204 leaves the submitted page in place, like a slow Find the owner.
			// A response held open instead leaves the navigation pending, and
			// Chrome can stop answering script calls on that page.
			w.WriteHeader(http.StatusNoContent)
		default:
			h.ServeHTTP(w, r)
		}
	}))
	defer srv.Close()

	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("headless", mode == "headless"))
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	for _, tt := range []struct {
		name       string
		submit     bool
		wantStatus string
		wantLat    string
	}{
		{"location before submit", false, "Location filled in", "28.050000"},
		{"location after submit", true, "Checking the streetlight", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := chromedp.NewContext(allocCtx)
			defer cancel()
			ctx, cancelTimeout := context.WithTimeout(ctx, 20*time.Second)
			defer cancelTimeout()
			actions := []chromedp.Action{
				chromedp.Navigate(srv.URL + "/fixture"),
				chromedp.Click("#use-location", chromedp.ByQuery),
				chromedp.Poll(`typeof window.locate === "function"`, nil),
			}
			if tt.submit {
				actions = append(actions,
					chromedp.Click("#submit-report", chromedp.ByQuery),
					chromedp.Poll(`document.querySelector("#geo-status").textContent.startsWith("Checking")`, nil),
				)
			}
			var status, lat string
			actions = append(actions,
				chromedp.Evaluate(`window.locate()`, nil),
				chromedp.Evaluate(`document.querySelector("#geo-status").textContent`, &status),
				chromedp.Evaluate(`document.querySelector("#lat").value`, &lat),
			)
			if err := chromedp.Run(ctx, actions...); err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(status, tt.wantStatus) || lat != tt.wantLat {
				t.Errorf("status %q, lat %q; want prefix %q, lat %q", status, lat, tt.wantStatus, tt.wantLat)
			}
		})
	}
}
