package engine

import (
	"context"
	"testing"

	"github.com/Ackberry/moth/internal/routing"
	"github.com/Ackberry/moth/internal/store"
)

func TestOpenCaseNamesTheReporterOnTheTECOPacket(t *testing.T) {
	photo, err := tinyJPEG()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, reporter, owner string
		wantFirst, wantLast   string
	}{
		{"reporter name wins", "Ada Lovelace", "Grace Hopper", "Ada", "Lovelace"},
		{"owner name fallback", "  ", "Grace Hopper", "Grace", "Hopper"},
		{"no name configured", "", "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st, err := store.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			eng := &Engine{
				Store:     st,
				Inbox:     "agent@example.test",
				OwnerName: tt.owner,
				Locate: func(context.Context, float64, float64, string) (routing.Decision, error) {
					return routing.Decision{Agency: routing.AgencyTECO, PoleID: "2714845261", Location: "TEST ST", Zip: "33612"}, nil
				},
			}
			c, err := eng.OpenCase(context.Background(), OpenInput{Lat: 28.05, Lon: -82.4, HasCoord: true, PoleTag: "2714845261", Name: tt.reporter, Photo: photo})
			if err != nil {
				t.Fatal(err)
			}
			got, _ := c.Packet.TECOValues()
			if got.FirstName != tt.wantFirst || got.LastName != tt.wantLast {
				t.Errorf("packet name = %q %q, want %q %q", got.FirstName, got.LastName, tt.wantFirst, tt.wantLast)
			}
			if got.Email != "agent@example.test" || got.VerifyEmail != "agent@example.test" {
				t.Errorf("packet emails = %q, %q, want the agent inbox", got.Email, got.VerifyEmail)
			}
			if zip := c.Packet.FieldValue("Zip"); zip != "33612" {
				t.Errorf("packet zip = %q, want 33612", zip)
			}
		})
	}
}
