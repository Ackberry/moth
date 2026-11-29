package web

import (
	"bytes"
	"context"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Ackberry/moth/internal/access"
	"github.com/Ackberry/moth/internal/cases"
	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/mail"
	"github.com/Ackberry/moth/internal/routing"
	"github.com/Ackberry/moth/internal/store"
)

func TestSharedPhotoWaitsForDecodeSlot(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const id = "private-case"
	if _, err := st.WritePhoto(id, "after", ".jpg", jpegBytes(t)); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name   string
		cancel bool
	}{
		{name: "serves queued photo"},
		{name: "drops canceled request", cancel: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &Server{Engine: &engine.Engine{Store: st}, photoSlots: make(chan struct{}, 1)}
			s.photoSlots <- struct{}{} // The first photo holds the decode slot.
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			awaiting := make(chan struct{}, 1)
			r := httptest.NewRequest(http.MethodGet, "/photos/after", nil)
			r.SetPathValue("which", "after")
			r = r.WithContext(photoWaitContext{Context: ctx, awaiting: awaiting})
			w := httptest.NewRecorder()
			done := make(chan struct{})
			go func() {
				defer close(done)
				s.serveSharedPhoto(w, r, id)
			}()

			select {
			case <-awaiting:
			case <-done:
				t.Fatalf("request returned while the slot was full: status %d", w.Code)
			case <-time.After(5 * time.Second):
				t.Fatal("request did not reach the slot wait")
			}
			if tt.cancel {
				cancel()
			} else {
				<-s.photoSlots
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("request did not finish")
			}
			if tt.cancel {
				if w.Body.Len() != 0 || w.Header().Get("Content-Type") != "" || len(s.photoSlots) != 1 {
					t.Fatal("canceled request wrote a response or released the occupied slot")
				}
				return
			}
			if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" || len(s.photoSlots) != 0 {
				t.Fatalf("queued photo returned status %d, content type %q, %d occupied slots",
					w.Code, w.Header().Get("Content-Type"), len(s.photoSlots))
			}
			if _, err := jpeg.Decode(w.Body); err != nil {
				t.Fatalf("queued photo was not a valid JPEG: %v", err)
			}
		})
	}
}

// photoWaitContext lets the test release the slot only after the handler reaches the wait.
type photoWaitContext struct {
	context.Context
	awaiting chan<- struct{}
}

func (ctx photoWaitContext) Done() <-chan struct{} {
	select {
	case ctx.awaiting <- struct{}{}:
	default:
	}
	return ctx.Context.Done()
}

func TestSharedCaseAccess(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	c := &cases.Case{
		ID: "private-case", Status: cases.StatusFixed, Agency: routing.AgencyTECO, PoleID: "12345",
		LocationText: "Sample Ave", ReporterEmail: "private-owner@example.test",
		AgencyEmail: "private-agency@example.test", Reason: "private-routing-note",
		RequestNumber: "private-request-number",
		Events: []cases.Event{
			{At: now, Kind: "submitted", Detail: "private-submission-detail"},
			{At: now, Kind: "email", Classification: mail.KindClosed, Detail: "private-email-excerpt"},
			{At: now, Kind: "verdict", Summary: "Re-photo looks fixed (confidence 100%).", Detail: "private-model-note"},
		},
	}
	img := jpegBytes(t)
	marker := []byte("private-photo-metadata")
	// Inject an APP1 marker to make sure the shared image is re-encoded.
	withMetadata := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0x00, byte(len(marker) + 2)}, marker...)
	withMetadata = append(withMetadata, img[2:]...)
	c.PhotoBefore, err = st.WritePhoto(c.ID, "before", ".jpg", withMetadata)
	if err != nil {
		t.Fatal(err)
	}
	c.PhotoAfter, err = st.WritePhoto(c.ID, "after", ".jpg", img)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Put(c); err != nil {
		t.Fatal(err)
	}
	if err := st.Put(&cases.Case{ID: "other-case", LocationText: "other-case-location"}); err != nil {
		t.Fatal(err)
	}

	s := &Server{Engine: &engine.Engine{Store: st}}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	owner := signIn(t, s, h)
	base := "/cases/" + c.ID + "/shares"
	form := url.Values{"label": {"Judges"}}
	post := func(h http.Handler, path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	read := func(h http.Handler, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Fatalf("GET %s -> %d, want %d", path, w.Code, want)
		}
		return w
	}

	read(h, base, 404)
	if w := post(h, base, form); w.Code != 404 {
		t.Fatalf("anonymous share creation -> %d", w.Code)
	}
	if w := post(owner, base+"/preview", form); w.Code != 200 || !strings.Contains(w.Body.String(), "Agency reported closure") ||
		strings.Contains(w.Body.String(), c.ReporterEmail) {
		t.Fatalf("default preview failed with status %d", w.Code)
	}
	created := post(owner, base, form)
	path := regexp.MustCompile(`/s/[a-zA-Z0-9_-]{43}`).FindString(created.Body.String())
	if created.Code != 200 || path == "" {
		t.Fatalf("share link missing from creation response, status %d", created.Code)
	}

	w := read(h, path, 200)
	for _, name := range []string{"Cache-Control", "X-Robots-Tag", "Referrer-Policy"} {
		if w.Header().Get(name) == "" {
			t.Errorf("missing %s", name)
		}
	}
	for _, want := range []string{"Sample Ave", "12345", "Report filed", "Agency reported closure", "Verified fixed",
		path + "/photos/before", path + "/photos/after"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("shared case missing %q", want)
		}
	}
	for _, hidden := range []string{c.ReporterEmail, c.AgencyEmail, c.Reason, c.RequestNumber, "other-case-location",
		"private-submission-detail", "private-email-excerpt", "private-model-note", "<form", "/cases/"} {
		if strings.Contains(w.Body.String(), hidden) {
			t.Errorf("shared case exposes %q", hidden)
		}
	}
	for _, slot := range []string{"before", "after"} {
		photo := read(h, path+"/photos/"+slot, 200)
		if _, err := jpeg.Decode(bytes.NewReader(photo.Body.Bytes())); err != nil ||
			bytes.Contains(photo.Body.Bytes(), marker) || photo.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("shared %s image is invalid or exposes metadata", slot)
		}
	}
	read(h, "/cases/"+c.ID+"/photos/before", 404)
	read(h, "/cases/other-case", 404)
	for _, route := range []string{path, path + "/photos/before"} {
		if w := post(h, route, form); w.Code != 405 {
			t.Errorf("share route accepted POST, status %d", w.Code)
		}
	}
	read(h, path+"/photos/other-case", 404)
	read(h, "/demo", 404)

	share, err := s.shares.Resolve(strings.TrimPrefix(path, "/s/"), now)
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := os.ReadFile(filepath.Join(s.shares.Dir, share.ID+".json"))
	if err != nil || bytes.Contains(metadata, []byte(strings.TrimPrefix(path, "/s/"))) {
		t.Fatalf("share metadata stores the raw credential or could not be read: %v", err)
	}
	views, err := os.ReadFile(filepath.Join(s.shares.Dir, share.ID+".views"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(views))); err != nil {
		t.Fatalf("expected one timestamp for the page view: %v", err)
	}
	if w := post(owner, "/cases/other-case/shares/"+share.ID+"/revoke", nil); w.Code != 404 {
		t.Fatalf("revocation through the wrong case -> %d", w.Code)
	}
	read(h, path, 200)
	if w := post(owner, base+"/"+share.ID+"/revoke", nil); w.Code != 303 {
		t.Fatalf("revocation -> %d", w.Code)
	}
	read(h, path, 404)
	read(h, path+"/photos/before", 404)

	for _, tt := range []struct {
		options access.ShareOptions
		contact bool
		excerpt bool
	}{
		{options: access.ShareOptions{ReporterEmail: true}, contact: true},
		{options: access.ShareOptions{EmailExcerpts: true}, excerpt: true},
	} {
		_, token, err := s.shares.Create(c.ID, "", tt.options, now)
		if err != nil {
			t.Fatal(err)
		}
		body := read(h, "/s/"+token, 200).Body.String()
		if strings.Contains(body, c.ReporterEmail) != tt.contact ||
			strings.Contains(body, "private-email-excerpt") != tt.excerpt ||
			strings.Contains(body, c.AgencyEmail) {
			t.Errorf("unexpected disclosures for %+v", tt.options)
		}
	}

	_, expired, err := s.shares.Create(c.ID, "", access.ShareOptions{}, now.Add(-14*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	read(h, "/s/"+expired, 404)
	read(h, "/s/"+expired+"/photos/before", 404)
}
