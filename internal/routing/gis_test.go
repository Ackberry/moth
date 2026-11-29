package routing

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLocateUsesFixturesAndNeverSendsCityPoleToTECO(t *testing.T) {
	fw56 := readFixture(t, "testdata/fw56_city.json")
	fowler := readFixture(t, "testdata/fowler_teco.json")
	roads := readFixture(t, "testdata/fletcher_roads.json")
	limits := readFixture(t, "testdata/fletcher_city_limits.json")

	var (
		seen []string
		mu   sync.Mutex
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.String())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		switch {
		case strings.HasPrefix(r.URL.Path, "/teco"):
			if strings.Contains(strings.ToUpper(r.URL.RawQuery), "FW56") {
				t.Errorf("TECO query contained a city pole id: %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"features":[]}`)
		case strings.HasPrefix(r.URL.Path, "/city"):
			if strings.Contains(q.Get("where"), "FW56") || strings.Contains(q.Get("geometry"), "-82.409") {
				_, _ = w.Write(fw56)
				return
			}
			_, _ = io.WriteString(w, `{"features":[]}`)
		case strings.HasPrefix(r.URL.Path, "/roads"):
			if strings.Contains(q.Get("geometry"), "-82.40776") {
				_, _ = w.Write(roads)
				return
			}
			_, _ = io.WriteString(w, `{"features":[]}`)
		case strings.HasPrefix(r.URL.Path, "/limits"):
			_, _ = w.Write(limits)
		case strings.HasPrefix(r.URL.Path, "/fdot"):
			if r.Header.Get("User-Agent") == "" {
				t.Error("FDOT request missing a user agent")
			}
			_, _ = io.WriteString(w, `{"features":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{
		HTTP:            srv.Client(),
		TECO:            srv.URL + "/teco/query",
		City:            srv.URL + "/city/query",
		Roads:           srv.URL + "/roads/query",
		Limits:          srv.URL + "/limits/query",
		FDOT:            srv.URL + "/fdot/query",
		InventoryRadius: 40,
		RoadRadius:      40,
		UserAgent:       browserUA,
	}

	fw, err := c.Locate(context.Background(), -82.409000, 28.054706, "FW56")
	if err != nil {
		t.Fatal(err)
	}
	if fw.Agency != AgencyTampa || fw.PoleID != "FW56" {
		t.Fatalf("FW56 locate = %+v", fw)
	}
	mu.Lock()
	got := append([]string(nil), seen...)
	mu.Unlock()
	for _, raw := range got {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(u.Path, "/teco") && strings.Contains(strings.ToUpper(u.RawQuery), "FW56") {
			t.Fatalf("city pole id reached TECO: %s", raw)
		}
	}

	seen = nil
	fowlerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/teco"):
			_, _ = w.Write(fowler)
		case strings.HasPrefix(r.URL.Path, "/limits"):
			_, _ = w.Write(limits)
		default:
			_, _ = io.WriteString(w, `{"features":[]}`)
		}
	}))
	defer fowlerSrv.Close()
	c.TECO = fowlerSrv.URL + "/teco/query"
	c.City = fowlerSrv.URL + "/city/query"
	c.Roads = fowlerSrv.URL + "/roads/query"
	c.Limits = fowlerSrv.URL + "/limits/query"
	c.FDOT = fowlerSrv.URL + "/fdot/query"
	c.HTTP = fowlerSrv.Client()

	fow, err := c.Locate(context.Background(), -82.398268, 28.054591, "")
	if err != nil {
		t.Fatal(err)
	}
	if fow.Agency != AgencyTECO || fow.PoleID != "2714845261" {
		t.Fatalf("fowler locate = %+v", fow)
	}

	c.TECO = srv.URL + "/teco/query"
	c.City = srv.URL + "/city/query"
	c.Roads = srv.URL + "/roads/query"
	c.Limits = srv.URL + "/limits/query"
	c.FDOT = srv.URL + "/fdot/query"
	c.HTTP = srv.Client()
	fl, err := c.Locate(context.Background(), -82.40776, 28.06911, "")
	if err != nil {
		t.Fatal(err)
	}
	if fl.Agency != AgencyCounty || fl.RoadAuthority != "H" {
		t.Fatalf("fletcher locate = %+v", fl)
	}
	if !strings.Contains(strings.ToUpper(fl.RoadName), "FLETCHER") {
		t.Fatalf("fletcher road = %q", fl.RoadName)
	}
}

func TestLocateFillsZipOrLeavesItBlank(t *testing.T) {
	for _, tt := range []struct {
		name    string
		zipBody string
		zipCode int
		want    string
	}{
		{"ZCTA found", `{"features":[{"attributes":{"ZCTA5":"33612"}}]}`, 200, "33612"},
		{"no ZCTA", `{"features":[]}`, 200, ""},
		{"lookup error", `{"error":{"message":"down"}}`, 500, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.HasPrefix(r.URL.Path, "/zip") {
					w.WriteHeader(tt.zipCode)
					_, _ = io.WriteString(w, tt.zipBody)
					return
				}
				_, _ = io.WriteString(w, `{"features":[]}`)
			}))
			defer srv.Close()
			c := &Client{
				HTTP: srv.Client(), TECO: srv.URL + "/teco", City: srv.URL + "/city", Roads: srv.URL + "/roads",
				Limits: srv.URL + "/limits", FDOT: srv.URL + "/fdot", ZIP: srv.URL + "/zip",
			}
			d, err := c.Locate(context.Background(), -82.4, 28.05, "")
			if err != nil {
				t.Fatal(err)
			}
			if d.Zip != tt.want {
				t.Errorf("Zip = %q, want %q", d.Zip, tt.want)
			}
			for _, n := range d.Notes {
				if strings.Contains(n, "zip") || strings.Contains(n, "ZIP") {
					t.Errorf("ZIP failure leaked into routing notes: %q", n)
				}
			}
		})
	}
}

func TestLocateDoesNotWaitForAStalledZip(t *testing.T) {
	fowler := readFixture(t, "testdata/fowler_teco.json")
	old := layerTimeout
	layerTimeout = 25 * time.Millisecond
	defer func() { layerTimeout = old }()
	for _, tt := range []struct {
		name  string
		stall func(w http.ResponseWriter, r *http.Request, release <-chan struct{})
	}{
		{"no response", func(_ http.ResponseWriter, r *http.Request, release <-chan struct{}) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}},
		{"headers then a stalled body", func(w http.ResponseWriter, r *http.Request, release <-chan struct{}) {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"features":[`)
			w.(http.Flusher).Flush()
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasPrefix(r.URL.Path, "/zip"):
					tt.stall(w, r, release)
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
				Limits: srv.URL + "/limits", FDOT: srv.URL + "/fdot", ZIP: srv.URL + "/zip",
			}
			start := time.Now()
			d, err := c.Locate(context.Background(), -82.398268, 28.054591, "")
			elapsed := time.Since(start)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("Locate returned in %s with a stalled ZIP", elapsed)
			if elapsed > 200*time.Millisecond {
				t.Errorf("Locate waited %s for a stalled ZIP; layer deadline is %s", elapsed, layerTimeout)
			}
			if d.Zip != "" {
				t.Errorf("Zip = %q, want blank after a timeout", d.Zip)
			}
			if d.Agency != AgencyTECO {
				t.Errorf("Agency = %q, want TECO", d.Agency)
			}
		})
	}
}
