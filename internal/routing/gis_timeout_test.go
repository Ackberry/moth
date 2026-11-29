package routing

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLocateNotesASlowLayerInsteadOfWaiting(t *testing.T) {
	fowler := readFixture(t, "testdata/fowler_teco.json")
	old := layerTimeout
	layerTimeout = 100 * time.Millisecond
	defer func() { layerTimeout = old }()
	for _, slow := range []string{"/fdot", "/roads", "/city"} {
		t.Run(slow, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasPrefix(r.URL.Path, slow):
					select {
					case <-release:
					case <-r.Context().Done():
					}
				case strings.HasPrefix(r.URL.Path, "/teco"):
					_, _ = w.Write(fowler)
				default:
					_, _ = io.WriteString(w, `{"features":[]}`)
				}
			}))
			defer srv.Close()
			defer close(release)
			c := &Client{
				HTTP: srv.Client(), TECO: srv.URL + "/teco", City: srv.URL + "/city", Roads: srv.URL + "/roads",
				Limits: srv.URL + "/limits", FDOT: srv.URL + "/fdot",
			}
			start := time.Now()
			d, err := c.Locate(context.Background(), -82.398268, 28.054591, "")
			if err != nil {
				t.Fatal(err)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Errorf("Locate waited %s on a slow layer", elapsed)
			}
			if d.Agency != AgencyTECO {
				t.Errorf("Agency = %q, want TECO from the layers that answered", d.Agency)
			}
			if !strings.Contains(strings.Join(d.Notes, " "), "deadline exceeded") {
				t.Errorf("notes %q do not record the slow layer", d.Notes)
			}
		})
	}
}
