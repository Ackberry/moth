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
