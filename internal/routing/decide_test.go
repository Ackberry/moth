package routing

import (
	"os"
	"strings"
	"testing"
)

// Sample points from the hackathon dry run, recorded 2026-11-28 from the live layers.
// Tests read those fixtures and do not call the network.

func TestFowlerRoutesToTECO(t *testing.T) {
	const lon, lat = -82.398268, 28.054591
	hits := lightsFrom(t, "testdata/fowler_teco.json", lon, lat, true)
	if len(hits) != 1 || hits[0].ID != "2714845261" {
		t.Fatalf("fixture grid = %+v", hits)
	}
	d := Decide(lon, lat, "", Evidence{TECO: hits})
	if d.Agency != AgencyTECO {
		t.Fatalf("agency = %s (%s)", d.Agency, d.Reason)
	}
	if d.PoleID != "2714845261" {
		t.Fatalf("pole = %q", d.PoleID)
	}
	if !strings.Contains(d.Location, "FOWLER") {
		t.Fatalf("location = %q", d.Location)
	}
}

func TestFW56RoutesToTampaConnect(t *testing.T) {
	const lon, lat = -82.409000, 28.054706
	hits := lightsFrom(t, "testdata/fw56_city.json", lon, lat, false)
	if len(hits) != 1 || hits[0].ID != "FW56" {
		t.Fatalf("fixture pole = %+v", hits)
	}
	d := Decide(lon, lat, "", Evidence{City: hits})
	if d.Agency != AgencyTampa {
		t.Fatalf("agency = %s (%s)", d.Agency, d.Reason)
	}
	if d.PoleID != "FW56" {
		t.Fatalf("pole = %q", d.PoleID)
	}
	if IsTECOGrid(d.PoleID) {
		t.Fatal("city pole was treated as a TECO grid")
	}

	// A supplied City tag is an attribute match and still must not become a TECO id.
	exact := hits
	exact[0].Exact = true
	tagged := Decide(lon, lat, "FW56", Evidence{City: exact})
	if tagged.Agency != AgencyTampa || tagged.PoleID != "FW56" {
		t.Fatalf("tagged = %+v", tagged)
	}
}

func TestFletcherIsCountyRoad(t *testing.T) {
	const lon, lat = -82.40776, 28.06911
	body := readFixture(t, "testdata/fletcher_roads.json")
	feats, err := parseFeatures(body)
	if err != nil {
		t.Fatal(err)
	}
	var roads []Road
	for _, f := range feats {
		paths, ok := f.paths()
		if !ok {
			t.Fatal("road fixture missing paths")
		}
		roads = append(roads, Road{
			Authority: strings.ToUpper(attrString(f.Attributes, "authrty")),
			Name:      attrString(f.Attributes, "street"),
			From:      attrString(f.Attributes, "frstnm"),
			To:        attrString(f.Attributes, "tostnm"),
			DistanceM: PolylineDistanceMeters(lon, lat, paths),
		})
	}
	limits, err := parseFeatures(readFixture(t, "testdata/fletcher_city_limits.json"))
	if err != nil {
		t.Fatal(err)
	}
	d := Decide(lon, lat, "", Evidence{Roads: roads, InCity: len(limits) > 0})
	if d.RoadAuthority != "H" {
		t.Fatalf("authority = %s reason = %s", d.RoadAuthority, d.Reason)
	}
	if d.Agency != AgencyCounty {
		t.Fatalf("agency = %s (%s)", d.Agency, d.Reason)
	}
	if !strings.Contains(strings.ToUpper(d.RoadName), "FLETCHER") {
		t.Fatalf("road = %q", d.RoadName)
	}
	if !d.InCity {
		t.Fatal("expected the fixture to show the point inside Tampa")
	}
}

func TestCityPoleIsNotATECOWhereClause(t *testing.T) {
	if _, err := TECOWhere("FW56"); err == nil {
		t.Fatal("FW56 was accepted as a TECO grid")
	}
	got, err := TECOWhere("2714-845261")
	if err != nil {
		t.Fatal(err)
	}
	if got != "Legacy_Grid_Number = 2714845261" {
		t.Fatalf("where = %s", got)
	}
	if IsCityPoleID("2714845261") || !IsCityPoleID("FW56") {
		t.Fatal("pole id classification")
	}
}

func TestTECOMaintainedCityPole(t *testing.T) {
	// Use a synthetic City pole. The recorded FW56 pole is maintained by Tampa.
	const (
		cityID     = "CT92"
		maintainer = "TECO– Tampa Electric Company"
	)
	matches := []struct {
		name       string
		tag        string
		exact      bool
		distance   float64
		wantReason string
	}{
		{"exact", cityID, true, 0, "The pole tag matches City inventory pole CT92, maintained by " + maintainer + "."},
		{"nearby", "", false, 12, "The nearest inventory match is City pole CT92, 12 m away, maintained by " + maintainer + "."},
	}
	grids := []struct {
		name       string
		grid       string
		wantPole   string
		wantReason string
	}{
		{"valid", "2714-845261", "2714845261", " The City inventory lists TECO legacy grid 2714845261."},
		{"missing", "", "", " The City inventory has no usable TECO legacy grid for this pole."},
		{"invalid", cityID, "", " The City inventory has no usable TECO legacy grid for this pole."},
	}
	for _, match := range matches {
		for _, grid := range grids {
			t.Run(match.name+"/"+grid.name, func(t *testing.T) {
				hit := Hit{
					ID:           cityID,
					LegacyGrid:   grid.grid,
					MaintainedBy: maintainer,
					OwnedBy:      "Tampa",
					Exact:        match.exact,
					DistanceM:    match.distance,
				}
				d := Decide(0, 0, match.tag, Evidence{
					City:  []Hit{hit},
					TECO:  []Hit{{ID: "2714845000", DistanceM: 20}},
					Roads: []Road{{Authority: "H", DistanceM: 5}},
				})
				if d.Agency != AgencyTECO || d.PoleID != grid.wantPole {
					t.Fatalf("decision = %+v, want agency %q and pole %q", d, AgencyTECO, grid.wantPole)
				}
				if want := match.wantReason + grid.wantReason; d.Reason != want {
					t.Errorf("reason = %q, want %q", d.Reason, want)
				}
			})
		}
	}
}

func lightsFrom(t *testing.T, path string, lon, lat float64, teco bool) []Hit {
	t.Helper()
	feats, err := parseFeatures(readFixture(t, path))
	if err != nil {
		t.Fatal(err)
	}
	out := make([]Hit, 0, len(feats))
	for _, f := range feats {
		h := Hit{
			Location:     attrString(f.Attributes, "Location"),
			Description:  attrString(f.Attributes, "Description", "LIGHTTYPE"),
			MaintainedBy: attrString(f.Attributes, "MAINTAINEDBY"),
			OwnedBy:      attrString(f.Attributes, "OWNEDBY"),
			LegacyGrid:   attrString(f.Attributes, "LEGACYGRID"),
		}
		if teco {
			h.ID = attrString(f.Attributes, "Legacy_Grid_Number")
		} else {
			h.ID = attrString(f.Attributes, "POLEID")
		}
		plon, plat, ok := f.point()
		if !ok {
			t.Fatalf("no point in %s", path)
		}
		h.Lon, h.Lat = plon, plat
		h.DistanceM = DistanceMeters(lon, lat, plon, plat)
		out = append(out, h)
	}
	return out
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
