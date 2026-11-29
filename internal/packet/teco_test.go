package packet

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ackberry/moth/internal/routing"
)

func TestTECOValuesFromNewPacket(t *testing.T) {
	const location = "FOWLER AVE AND 51ST"
	const where = location + " (28.054591, -82.398268)"
	for _, tt := range []struct {
		name      string
		pole      string
		wantPole  string
		wantWhere string
	}{
		{name: "ten-digit grid", pole: "2714845261", wantPole: "2714845261"},
		{name: "grid formatted with a dash", pole: "2714-845261", wantPole: "2714845261"},
		{name: "six-digit grid with leading zero", pole: "001234", wantPole: "001234"},
		{name: "no pole number", wantWhere: where},
		{name: "city pole", pole: "FW56", wantWhere: where},
		{name: "malformed grid", pole: "12345", wantWhere: where},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := Build(Input{
				InboxEmail:   "moth@example.com",
				ReporterName: "Ada Lovelace",
				Lat:          28.054591,
				Lon:          -82.398268,
				Decision:     routing.Decision{Agency: routing.AgencyTECO, PoleID: tt.pole, Location: location},
			})
			got, ok := p.TECOValues()
			if !ok {
				t.Fatal("TECO packet was rejected")
			}
			want := TECOFormValues{
				FirstName:           "Ada",
				LastName:            "Lovelace",
				Email:               "moth@example.com",
				VerifyEmail:         "moth@example.com",
				LightType:           "Streetlights (located on public roads)",
				PaysForLight:        "No",
				Problem:             "Light stays off",
				Explanation:         p.Wording,
				PoleID:              tt.wantPole,
				LocationWithoutPole: tt.wantWhere,
				Address:             location,
				City:                "Tampa",
				State:               "FL",
				Access:              "There are no obstructions that will prevent Tampa Electric from accessing the light",
			}
			if got != want {
				t.Errorf("TECOValues() = %+v, want %+v", got, want)
			}
		})
	}
}

func TestTECOValuesFromSavedPacket(t *testing.T) {
	const saved = `{
		"agency": "teco",
		"fields": [
			{"label": "E-mail address", "value": "original@example.com"},
			{"label": "Daytime phone number", "value": "You fill this in. The form requires a phone, and Moth does not invent one."},
			{"label": "Account number", "value": "Leave blank. This is a public streetlight, not a billed account."},
			{"label": "Problem explanation", "value": "Saved report wording."},
			{"label": "Identification number listed on the pole", "value": "No"},
			{"label": "Pole ID", "value": "(none — leave the pole number blank)"},
			{"label": "Location if there is no pole number", "value": "Saved intersection"},
			{"label": "Zip", "value": "Fill from the map if the form insists on one."}
		]
	}`
	var p Packet
	if err := json.Unmarshal([]byte(saved), &p); err != nil {
		t.Fatal(err)
	}
	got, ok := p.TECOValues()
	want := TECOFormValues{
		Email:               "original@example.com",
		Explanation:         "Saved report wording.",
		LocationWithoutPole: "Saved intersection",
	}
	if !ok || got != want {
		t.Fatalf("TECOValues() = (%+v, %t), want (%+v, true)", got, ok, want)
	}
	for _, guidance := range []string{
		"Daytime phone number: You fill this in.",
		"Account number: Leave blank.",
		"Pole ID: (none — leave the pole number blank)",
		"Zip: Fill from the map if the form insists on one.",
	} {
		if !strings.Contains(p.Text(), guidance) {
			t.Errorf("copy-paste packet lost %q", guidance)
		}
	}
}

func TestTECOValuesRejectsOtherAgencies(t *testing.T) {
	p := Build(Input{Decision: routing.Decision{Agency: routing.AgencyTampa, PoleID: "FW56"}})
	if got, ok := p.TECOValues(); ok || got != (TECOFormValues{}) {
		t.Fatalf("TECOValues() = (%+v, %t) for a Tampa packet", got, ok)
	}
}

func TestSplitName(t *testing.T) {
	for _, tt := range []struct {
		name, first, last string
	}{
		{"", "", ""},
		{"Cher", "Cher", ""},
		{"Ada Lovelace", "Ada", "Lovelace"},
		{"  Mary Ann   Evans ", "Mary Ann", "Evans"},
	} {
		if first, last := splitName(tt.name); first != tt.first || last != tt.last {
			t.Errorf("splitName(%q) = %q, %q, want %q, %q", tt.name, first, last, tt.first, tt.last)
		}
	}
}

func TestTECOZip(t *testing.T) {
	for _, tt := range []struct {
		name, zip string
	}{
		{"looked up", "33612"},
		{"lookup failed", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := Build(Input{Decision: routing.Decision{Agency: routing.AgencyTECO, Zip: tt.zip}})
			if got := p.FieldValue("Zip"); got != tt.zip {
				t.Errorf("Zip = %q, want %q", got, tt.zip)
			}
		})
	}
}

func TestTECOValuesZip(t *testing.T) {
	for _, tt := range []struct {
		name string
		zip  string
		want string
	}{
		{"five digits", "33617", "33617"},
		{"five digits with spaces", " 33617 ", "33617"},
		{"blank", "", ""},
		{"older packet guidance", "Fill from the map if the form insists on one.", ""},
		{"four digits", "3361", ""},
		{"ZIP+4", "33617-1234", ""},
		{"letters", "3361A", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := Build(Input{Decision: routing.Decision{Agency: routing.AgencyTECO, Zip: tt.zip}})
			got, ok := p.TECOValues()
			if !ok || got.Zip != tt.want {
				t.Errorf("TECOValues().Zip = %q (ok %t), want %q", got.Zip, ok, tt.want)
			}
		})
	}
}

func TestTECOValuesZipFromPacketWithoutZipField(t *testing.T) {
	var p Packet
	if err := json.Unmarshal([]byte(`{"agency": "teco", "fields": [{"label": "City", "value": "Tampa"}]}`), &p); err != nil {
		t.Fatal(err)
	}
	if got, ok := p.TECOValues(); !ok || got.Zip != "" || got.City != "Tampa" {
		t.Fatalf("TECOValues() = (%+v, %t), want City only", got, ok)
	}
}
