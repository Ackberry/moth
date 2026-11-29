package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Ackberry/moth/internal/cases"
	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/packet"
	"github.com/Ackberry/moth/internal/routing"
	"github.com/Ackberry/moth/internal/store"
)

func TestTECOFilingPacketDownload(t *testing.T) {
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

	for _, tt := range []struct {
		id           string
		agency       string
		packetAgency string
		status       cases.Status
		available    bool
	}{
		{"ready-teco", routing.AgencyTECO, routing.AgencyTECO, cases.StatusReady, true},
		{"submitted-teco", routing.AgencyTECO, routing.AgencyTECO, cases.StatusSubmitted, false},
		{"ready-tampa", routing.AgencyTampa, routing.AgencyTampa, cases.StatusReady, false},
		{"mismatched-packet", routing.AgencyTECO, routing.AgencyTampa, cases.StatusReady, false},
	} {
		t.Run(tt.id, func(t *testing.T) {
			c := &cases.Case{
				ID: tt.id, Agency: tt.agency, Status: tt.status,
				ReporterEmail: "private-reporter@example.test",
				PhotoBefore:   "private-photo.jpg",
				Packet: packet.Build(packet.Input{
					InboxEmail: "agent@example.test",
					Decision:   routing.Decision{Agency: tt.packetAgency, Location: "Fowler and 51st"},
				}),
			}
			if err := st.Put(c); err != nil {
				t.Fatal(err)
			}
			casePath := "/cases/" + c.ID
			packetPath := casePath + "/teco-packet"
			page := get(t, owner, casePath)
			if strings.Contains(page, packetPath) != tt.available {
				t.Errorf("unexpected visibility for download link on %s", casePath)
			}
			if !strings.Contains(page, `id="packet-text"`) {
				t.Errorf("copy-paste packet is missing on %s", casePath)
			}

			signedOut := httptest.NewRecorder()
			h.ServeHTTP(signedOut, httptest.NewRequest(http.MethodGet, packetPath, nil))
			if signedOut.Code != http.StatusNotFound || strings.Contains(signedOut.Body.String(), "agent@example.test") {
				t.Fatalf("signed-out download returned %d", signedOut.Code)
			}

			w := httptest.NewRecorder()
			owner.ServeHTTP(w, httptest.NewRequest(http.MethodGet, packetPath, nil))
			if !tt.available {
				if w.Code != http.StatusNotFound {
					t.Errorf("unavailable owner download returned %d, want 404", w.Code)
				}
				return
			}
			if w.Code != http.StatusOK {
				t.Fatalf("owner download returned %d, want 200", w.Code)
			}
			for name, want := range map[string]string{
				"Cache-Control":       "no-store",
				"Content-Type":        "application/json",
				"Content-Disposition": `attachment; filename="moth-teco-ready-teco.json"`,
			} {
				if got := w.Header().Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			if body := w.Body.String(); strings.Contains(body, c.ReporterEmail) || strings.Contains(body, c.PhotoBefore) {
				t.Fatal("filing packet included private case fields")
			}
			var report packet.Packet
			if err := json.NewDecoder(w.Body).Decode(&report); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(report, c.Packet) {
				t.Errorf("downloaded packet differs from the saved packet")
			}
		})
	}
}
