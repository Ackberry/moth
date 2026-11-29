package web

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Ackberry/moth/internal/ai"
	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/routing"
	"github.com/Ackberry/moth/internal/store"
)

func TestUploadFowlerThenClosedThenRephoto(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &engine.Engine{
		Store: st,
		Locate: func(_ context.Context, lon, lat float64, _ string) (routing.Decision, error) {
			if lat > 28 && lat < 28.1 && lon < -82.3 && lon > -82.5 {
				return routing.Decision{
					Agency:   routing.AgencyTECO,
					PoleID:   "2714845261",
					Location: "FOWLER AVE AND 51ST",
					Reason:   "Nearest TECO streetlight is legacy grid 2714845261.",
				}, nil
			}
			return routing.Decision{Agency: routing.AgencyUnknown, Reason: "no match"}, nil
		},
		Decider:              ai.Mock{},
		Drafter:              ai.Mock{},
		Inbox:                "moth@example.com",
		AllowVerdictOverride: true,
		Now:                  func() time.Time { return time.Date(2026, 11, 28, 16, 0, 0, 0, time.UTC) },
	}
	s := &Server{Engine: eng, Demo: true, Mocks: true, Inbox: "moth@example.com"}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}

	h = signIn(t, s, h)
	dashboard := get(t, h, "/")
	if !strings.Contains(dashboard, "No reports yet") || !strings.Contains(dashboard, "0 reports") {
		t.Fatal("expected the empty dashboard")
	}
	rec := postPhoto(t, h, "/cases", map[string]string{
		"lat": "28.054591", "lon": "-82.398268", "reporter_name": "Ada Lovelace",
	}, jpegBytes(t))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create status %d body %s", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	dashboard = get(t, h, "/")
	for _, want := range []string{`href="` + loc + `"`, "1 report", "FOWLER AVE AND 51ST", "Packet ready"} {
		if !strings.Contains(dashboard, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	page := get(t, h, loc)
	if !strings.Contains(page, "2714845261") || !strings.Contains(page, "tampaelectric.com/forms/residential/streetlightout/") {
		t.Fatalf("packet missing TECO fields:\n%s", page)
	}
	for _, want := range []string{`aria-label="Copy First name"`, ">Ada</span>", ">Lovelace</span>"} {
		if !strings.Contains(page, want) {
			t.Errorf("case page missing %q", want)
		}
	}

	id := strings.TrimPrefix(loc, "/cases/")
	closed := httptest.NewRequest(http.MethodPost, "/cases/"+id+"/demo-mail", nil)
	crec := httptest.NewRecorder()
	h.ServeHTTP(crec, closed)
	if crec.Code != http.StatusSeeOther {
		t.Fatalf("demo mail %d %s", crec.Code, crec.Body.String())
	}
	page = get(t, h, "/cases/"+id)
	if !strings.Contains(page, "Awaiting re-photo") {
		t.Fatalf("expected awaiting re-photo:\n%s", page)
	}

	rec = postPhoto(t, h, "/cases/"+id+"/rephoto", map[string]string{"verdict": "not_fixed"}, jpegBytes(t))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("rephoto %d %s", rec.Code, rec.Body.String())
	}
	page = get(t, h, "/cases/"+id)
	if !strings.Contains(page, "Not fixed") || !strings.Contains(page, "reopen") {
		t.Fatalf("expected a not-fixed verdict and a reopen draft:\n%s", page)
	}
}

func jpegBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 8, 8))
	img.SetGray(0, 0, color.Gray{Y: 10})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 30}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func postPhoto(t *testing.T, h http.Handler, path string, fields map[string]string, photo []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	part, err := w.CreateFormFile("photo", "light.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(photo); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func get(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	b, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s -> %d\n%s", path, rec.Code, b)
	}
	return string(b)
}

// signIn exercises the browser login before testing owner actions.
func signIn(t *testing.T, s *Server, h http.Handler) http.Handler {
	t.Helper()
	invite, err := s.owner.Invite(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"invite": {invite}}.Encode()
	r := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form))
	r.Header.Set("Origin", s.origin(r))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	cookies := w.Result().Cookies()
	if w.Code != http.StatusSeeOther || len(cookies) != 1 ||
		!cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("owner sign-in failed with status %d", w.Code)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(cookies[0])
		if r.Method == http.MethodPost && r.Header.Get("Origin") == "" {
			r.Header.Set("Origin", s.origin(r))
		}
		h.ServeHTTP(w, r)
	})
}
