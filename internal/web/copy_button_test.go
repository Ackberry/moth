package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/store"
)

// copyFixture loads the real app.js next to a packet value. The query string picks
// which clipboard paths the browser offers.
const copyFixture = `<!doctype html><html><body>
<span id="value">33617</span> <button type="button" id="copy" data-copy="#value">Copy</button>
<script>
const mode = new URLSearchParams(location.search).get("mode");
Object.defineProperty(navigator, "platform", {value: "Win32"});
const clipboard = mode === "write" ? {writeText: () => Promise.resolve()} :
	mode.startsWith("reject") ? {writeText: () => Promise.reject(new Error("denied"))} : undefined;
Object.defineProperty(navigator, "clipboard", {value: clipboard});
document.execCommand = mode.endsWith("exec") ? () => true :
	mode.endsWith("throw") ? () => { throw new Error("blocked"); } : () => false;
</script>
<script src="/static/app.js"></script>
</body></html>`

func TestCopyButtonReportsOnlyConfirmedWrites(t *testing.T) {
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
		if r.URL.Path == "/fixture" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, copyFixture)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()

	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("headless", mode == "headless"))
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	for _, tt := range []struct {
		mode         string
		wantLabel    string
		wantSelected string
	}{
		{"write", "Copied", ""},
		{"reject-exec", "Copied", "33617"},
		{"none-exec", "Copied", "33617"},
		{"none-noop", "Press Ctrl+C to copy", "33617"},
		{"reject-throw", "Press Ctrl+C to copy", "33617"},
	} {
		t.Run(tt.mode, func(t *testing.T) {
			ctx, cancel := chromedp.NewContext(allocCtx)
			defer cancel()
			ctx, cancelTimeout := context.WithTimeout(ctx, 20*time.Second)
			defer cancelTimeout()
			var label, selected string
			if err := chromedp.Run(ctx,
				chromedp.Navigate(srv.URL+"/fixture?mode="+tt.mode),
				chromedp.Click("#copy", chromedp.ByQuery),
				chromedp.Poll(`document.querySelector("#copy").textContent !== "Copy"`, nil),
				chromedp.Text("#copy", &label, chromedp.ByQuery),
				chromedp.Evaluate(`window.getSelection().toString()`, &selected),
			); err != nil {
				t.Fatal(err)
			}
			if label != tt.wantLabel || selected != tt.wantSelected {
				t.Errorf("label %q, selection %q; want %q, %q", label, selected, tt.wantLabel, tt.wantSelected)
			}
		})
	}
}
