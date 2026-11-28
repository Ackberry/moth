package packet

import (
	"strings"
	"testing"
	"time"

	"github.com/Ackberry/moth/internal/routing"
)

func TestTECOPacketKeepsTheGridAndDropsACityTag(t *testing.T) {
	ok := Build(Input{
		CaseID:     "moth-fowler",
		InboxEmail: "moth@example.com",
		Lat:        28.054591,
		Lon:        -82.398268,
		When:       time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC),
		Decision: routing.Decision{
			Agency:   routing.AgencyTECO,
			PoleID:   "2714845261",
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

	leaked := Build(Input{
		InboxEmail: "moth@example.com",
		Lat:        28.05,
		Lon:        -82.40,
		Decision:   routing.Decision{Agency: routing.AgencyTECO, PoleID: "FW56", Location: "somewhere"},
	})
	if strings.Contains(leaked.FieldValue("Pole ID"), "FW56") {
		t.Fatalf("city pole id landed in the TECO pole field: %q", leaked.FieldValue("Pole ID"))
	}
	if leaked.FieldValue("Identification number listed on the pole") != "No" {
		t.Fatalf("has-id = %q", leaked.FieldValue("Identification number listed on the pole"))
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
