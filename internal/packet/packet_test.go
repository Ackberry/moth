package packet

import (
	"strings"
	"testing"
	"time"

	"github.com/Ackberry/moth/internal/routing"
)

func TestTECOPacketKeepsTheGrid(t *testing.T) {
	ok := Build(Input{
		CaseID:     "moth-fowler",
		InboxEmail: "moth@example.com",
		Lat:        28.054591,
		Lon:        -82.398268,
		When:       time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC),
		Decision: routing.Decision{
			Agency:   routing.AgencyTECO,
			PoleID:   "2714-845261",
			Location: "FOWLER AVE AND 51ST",
		},
	})
	if ok.FormURL != "https://www.tampaelectric.com/forms/residential/streetlightout/" {
		t.Fatalf("url = %s", ok.FormURL)
	}
	if ok.FieldValue("Pole ID") != "2714845261" {
		t.Fatalf("pole field = %q", ok.FieldValue("Pole ID"))
	}
	if ok.FieldValue("E-mail address") != "moth@example.com" {
		t.Fatalf("email = %q", ok.FieldValue("E-mail address"))
	}
	if !strings.Contains(ok.Text(), "2714845261") || !strings.Contains(ok.Wording, "moth-fowler") {
		t.Fatalf("wording missing ids:\n%s", ok.Text())
	}
	if ok.FieldValue("Identification number listed on the pole") != "Yes" {
		t.Fatalf("has-id = %q", ok.FieldValue("Identification number listed on the pole"))
	}
}

func TestTECOPacketWithoutValidGridUsesLocation(t *testing.T) {
	const lat, lon = 28.05, -82.40
	cityMatch := routing.Decide(lon, lat, "CT92", routing.Evidence{
		City: []routing.Hit{{ID: "CT92", Exact: true, MaintainedBy: "TECO– Tampa Electric Company"}},
	})
	tests := []struct {
		name         string
		decision     routing.Decision
		wantLocation string
	}{
		{
			name:         "City inventory without a grid",
			decision:     cityMatch,
			wantLocation: "the pinned coordinates (28.050000, -82.400000)",
		},
		{
			name:         "City pole ID",
			decision:     routing.Decision{Agency: routing.AgencyTECO, PoleID: "FW56", Location: "Fowler Ave and 51st"},
			wantLocation: "Fowler Ave and 51st (28.050000, -82.400000)",
		},
		{
			name:         "wrong length numeric ID",
			decision:     routing.Decision{Agency: routing.AgencyTECO, PoleID: "12345"},
			wantLocation: "the pinned coordinates (28.050000, -82.400000)",
		},
		{
			name:         "malformed ID",
			decision:     routing.Decision{Agency: routing.AgencyTECO, PoleID: "FW_56"},
			wantLocation: "the pinned coordinates (28.050000, -82.400000)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := Build(Input{InboxEmail: "moth@example.com", Lat: lat, Lon: lon, Decision: tt.decision})
			if p.Agency != routing.AgencyTECO || p.FormURL != tecoForm {
				t.Fatalf("agency = %q, form URL = %q", p.Agency, p.FormURL)
			}
			if got := p.FieldValue("Identification number listed on the pole"); got != "No" {
				t.Errorf("has-id = %q, want No", got)
			}
			if got := p.FieldValue("Pole ID"); got != "" {
				t.Errorf("pole field = %q, want empty", got)
			}
			if got := p.FieldValue("Location if there is no pole number"); got != tt.wantLocation {
				t.Errorf("location field = %q, want %q", got, tt.wantLocation)
			}
			if !strings.Contains(p.Text(), "\nPole ID: \n") ||
				!strings.Contains(p.Caution, "Leave the TECO pole-number box empty.") {
				t.Errorf("copy-paste packet should show an empty pole field and leave-blank guidance:\n%s", p.Text())
			}
		})
	}
}

func TestTampaPacketUsesTheCityPole(t *testing.T) {
	p := Build(Input{
		CaseID:     "moth-fw56",
		InboxEmail: "moth@example.com",
		Lat:        28.054706,
		Lon:        -82.409000,
		Decision: routing.Decision{
			Agency:       routing.AgencyTampa,
			PoleID:       "FW56",
			MaintainedBy: "Tampa - Transportation",
		},
	})
	if p.FormURL != "https://www.tampa.gov/service/street-light-out-city-limits" {
		t.Fatalf("url = %s", p.FormURL)
	}
	if p.FieldValue("Pole ID") != "FW56" {
		t.Fatalf("pole = %q", p.FieldValue("Pole ID"))
	}
	if p.FieldValue("Service") != "Street Light Out in City Limits" {
		t.Fatalf("service = %q", p.FieldValue("Service"))
	}
}
