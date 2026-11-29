package routing

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const (
	// AgencyTECO is Tampa Electric's own streetlight form.
	AgencyTECO = "teco"
	// AgencyTampa is Tampa Connect, "Street Light Out in City Limits".
	AgencyTampa = "tampa"
	// AgencyCounty is a Hillsborough County roadway.
	AgencyCounty = "county"
	// AgencyFDOT is a state road.
	AgencyFDOT = "fdot"
	// AgencyPrivate is a private road (authrty X).
	AgencyPrivate = "private"
	// AgencyUnknown means the inventories and the road owner did not decide it.
	AgencyUnknown = "unknown"

	// InventoryRadiusM is how far a photo may sit from a pole and still match.
	InventoryRadiusM = 40
	// RoadRadiusM is how far a point may sit from a roadway centerline.
	RoadRadiusM = 40
	// PrivateDeferM drops a private road when a public road is this close to it.
	// Fletcher at Maple meets a private driveway and the county road at one point.
	PrivateDeferM = 15
)

// Hit is one streetlight from the TECO layer or the City layer.
type Hit struct {
	ID           string
	LegacyGrid   string
	MaintainedBy string
	OwnedBy      string
	Location     string
	Description  string
	Lon          float64
	Lat          float64
	DistanceM    float64
	Exact        bool
}

// Road is one roadway segment.
type Road struct {
	Authority string
	Name      string
	From      string
	To        string
	DistanceM float64
}

// Evidence is everything Decide needs. Callers fill it from fixtures or live queries.
type Evidence struct {
	TECO            []Hit
	City            []Hit
	Roads           []Road
	InCity          bool
	OnFDOT          bool
	FDOTName        string
	Zip             string
	Notes           []string
	InventoryRadius float64
	RoadRadius      float64
}

// Decision is who owns the outage and which id is safe to put on a form.
type Decision struct {
	Agency        string
	PoleID        string
	Location      string
	Description   string
	MaintainedBy  string
	OwnedBy       string
	RoadName      string
	RoadAuthority string
	InCity        bool
	OnFDOT        bool
	DistanceM     float64
	Zip           string
	Reason        string
	Notes         []string
}

// Label is the name a person should see for an agency code.
func Label(agency string) string {
	switch agency {
	case AgencyTECO:
		return "Tampa Electric (TECO)"
	case AgencyTampa:
		return "City of Tampa"
	case AgencyCounty:
		return "Hillsborough County"
	case AgencyFDOT:
		return "FDOT"
	case AgencyPrivate:
		return "Private road"
	default:
		return "Unknown owner"
	}
}

// AuthorityName explains the Hillsborough authrty code.
func AuthorityName(code string) string {
	switch strings.ToUpper(code) {
	case "H":
		return "county"
	case "S":
		return "FDOT"
	case "C":
		return "city"
	case "X":
		return "private"
	default:
		return "unknown"
	}
}

// IsTECOGrid reports whether s is a 6 or 10 digit Legacy_Grid_Number.
func IsTECOGrid(s string) bool {
	if len(s) != 6 && len(s) != 10 {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// IsCityPoleID reports whether s looks like a City POLEID such as FW56.
func IsCityPoleID(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) < 2 || len(s) > 12 {
		return false
	}
	letter := false
	for _, r := range s {
		switch {
		case unicode.IsLetter(r):
			letter = true
		case unicode.IsDigit(r):
		default:
			return false
		}
	}
	return letter
}

// NormalizeTag strips spaces and dashes. Numeric grids stay numeric; other tags are uppercased.
func NormalizeTag(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, "—", "")
	if s == "" {
		return ""
	}
	digits := true
	for _, r := range s {
		if r < '0' || r > '9' {
			digits = false
			break
		}
	}
	if digits {
		return s
	}
	return strings.ToUpper(s)
}

// FormatGrid renders an ArcGIS double legacy grid as an integer string.
func FormatGrid(n float64) string {
	if n <= 0 || mathIsNaN(n) {
		return ""
	}
	return strconv.FormatFloat(n, 'f', 0, 64)
}

func mathIsNaN(n float64) bool {
	return n != n
}

// Decide picks an agency from already-fetched evidence. It does not touch the network.
func Decide(lon, lat float64, poleTag string, ev Evidence) Decision {
	tag := NormalizeTag(poleTag)
	invRadius, _ := radii(ev)
	d := Decision{InCity: ev.InCity, OnFDOT: ev.OnFDOT, Zip: ev.Zip, Notes: append([]string{}, ev.Notes...)}

	if hit, ok := exactTECO(tag, ev.TECO); ok {
		return finishTECOInventory(d, hit)
	}
	if hit, ok := exactCity(tag, ev.City); ok {
		return finishCityInventory(d, hit)
	}

	type candidate struct {
		hit  Hit
		city bool
	}
	var best *candidate
	consider := func(hit Hit, city bool) {
		if hit.Exact || hit.DistanceM > invRadius {
			return
		}
		if best == nil || hit.DistanceM < best.hit.DistanceM {
			best = &candidate{hit: hit, city: city}
		}
	}
	for _, hit := range ev.TECO {
		consider(hit, false)
	}
	for _, hit := range ev.City {
		consider(hit, true)
	}
	if best != nil {
		if best.city {
			return finishCityInventory(d, best.hit)
		}
		return finishTECOInventory(d, best.hit)
	}

	return finishRoad(d, ev)
}

func exactTECO(tag string, hits []Hit) (Hit, bool) {
	if !IsTECOGrid(tag) {
		return Hit{}, false
	}
	for _, h := range hits {
		if h.Exact && h.ID == tag {
			return h, true
		}
	}
	return Hit{}, false
}

func exactCity(tag string, hits []Hit) (Hit, bool) {
	if tag == "" || IsTECOGrid(tag) {
		return Hit{}, false
	}
	for _, h := range hits {
		if h.Exact && strings.EqualFold(h.ID, tag) {
			return h, true
		}
	}
	return Hit{}, false
}

// finishCityInventory uses the maintainer to choose the form and the legacy
// grid only to identify the pole on that form.
func finishCityInventory(d Decision, h Hit) Decision {
	agency, pole := AgencyTampa, h.ID
	reason := fmt.Sprintf("The pole tag matches City inventory pole %s, maintained by %s.", orDash(h.ID), orDash(h.MaintainedBy))
	if !h.Exact {
		reason = fmt.Sprintf("The nearest inventory match is City pole %s, %.0f m away, maintained by %s.", orDash(h.ID), h.DistanceM, orDash(h.MaintainedBy))
	}

	if maintainedByTECO(h.MaintainedBy) {
		agency = AgencyTECO
		pole = NormalizeTag(h.LegacyGrid)
		if IsTECOGrid(pole) {
			reason += fmt.Sprintf(" The City inventory lists TECO legacy grid %s.", pole)
		} else {
			pole = ""
			reason += " The City inventory has no usable TECO legacy grid for this pole."
		}
	} else if h.Location == "" && h.ID != "" {
		h.Location = "City pole " + h.ID
	}

	return finishInventory(d, agency, pole, h, reason)
}

func maintainedByTECO(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "teco") || strings.Contains(s, "tampa electric")
}

// finishTECOInventory attributes the match to the TECO layer itself.
func finishTECOInventory(d Decision, h Hit) Decision {
	pole := h.ID
	if IsCityPoleID(pole) {
		pole = ""
	}

	loc := h.Location
	if loc == "" {
		loc = "the reported coordinates"
	}
	reason := fmt.Sprintf("The pole tag matches TECO legacy grid %s (%s).", orDash(pole), loc)
	if !h.Exact {
		reason = fmt.Sprintf("Nearest TECO streetlight is legacy grid %s, %.0f m away", orDash(pole), h.DistanceM)
		if h.Location != "" {
			reason += ", recorded at " + h.Location
		}
		reason += "."
	}
	return finishInventory(d, AgencyTECO, pole, h, reason)
}

func finishInventory(d Decision, agency, pole string, h Hit, reason string) Decision {
	d.Agency = agency
	d.PoleID = pole
	d.Location = h.Location
	d.Description = h.Description
	d.MaintainedBy = h.MaintainedBy
	d.OwnedBy = h.OwnedBy
	d.DistanceM = h.DistanceM
	d.Reason = reason
	if agency == AgencyTECO && pole == "" && IsCityPoleID(h.ID) {
		d.Notes = append(d.Notes, "City pole tag "+h.ID+" was not copied onto the TECO form.")
	}
	if h.OwnedBy != "" {
		d.Notes = append(d.Notes, "Inventory owner: "+h.OwnedBy+".")
	}
	return d
}

func finishRoad(d Decision, ev Evidence) Decision {
	invRadius, roadRadius := radii(ev)
	road := pickRoad(ev.Roads, roadRadius)
	if road != nil {
		d.RoadName = road.Name
		d.RoadAuthority = road.Authority
		d.DistanceM = road.DistanceM
		d.Location = roadLabel(*road)
		switch road.Authority {
		case "H":
			d.Agency = AgencyCounty
		case "S":
			d.Agency = AgencyFDOT
		case "C":
			d.Agency = AgencyTampa
		case "X":
			d.Agency = AgencyPrivate
		default:
			d.Agency = fallbackArea(ev)
		}
		d.Reason = fmt.Sprintf("No streetlight inventory within %.0f m. Nearest road is %s, authority %s (%s), %.0f m from the point.",
			invRadius, orDash(road.Name), road.Authority, AuthorityName(road.Authority), road.DistanceM)
	} else if ev.OnFDOT {
		d.Agency = AgencyFDOT
		d.Location = ev.FDOTName
		d.Reason = "No streetlight inventory within range. FDOT RCI shows a state road here" + nameBit(ev.FDOTName) + "."
	} else if ev.InCity {
		d.Agency = AgencyTampa
		d.Reason = "No streetlight inventory or roadway match. The point is inside the Tampa city limits, so the fallback is Tampa Connect."
	} else {
		d.Agency = AgencyUnknown
		d.Reason = "No streetlight inventory, roadway, city-limit, or FDOT match."
	}
	if ev.InCity && d.Agency != AgencyTampa {
		d.Notes = append(d.Notes, "The point is inside the Tampa city limits. The roadway authority still decides the fallback.")
	}
	if ev.OnFDOT && d.Agency != AgencyFDOT {
		d.Notes = append(d.Notes, "FDOT RCI also returned a state road within the search radius"+nameBit(ev.FDOTName)+".")
	}
	return d
}

func radii(ev Evidence) (inventory, road float64) {
	inventory, road = ev.InventoryRadius, ev.RoadRadius
	if inventory <= 0 {
		inventory = InventoryRadiusM
	}
	if road <= 0 {
		road = RoadRadiusM
	}
	return inventory, road
}

func nameBit(name string) string {
	if name == "" {
		return ""
	}
	return " (" + name + ")"
}

func fallbackArea(ev Evidence) string {
	if ev.OnFDOT {
		return AgencyFDOT
	}
	if ev.InCity {
		return AgencyTampa
	}
	return AgencyUnknown
}

func pickRoad(roads []Road, radius float64) *Road {
	var near []Road
	for _, r := range roads {
		if r.DistanceM <= radius {
			near = append(near, r)
		}
	}
	if len(near) == 0 {
		return nil
	}
	sort.Slice(near, func(i, j int) bool { return near[i].DistanceM < near[j].DistanceM })
	nearest := near[0].DistanceM
	var public []Road
	for _, r := range near {
		if r.Authority != "X" && r.DistanceM <= nearest+PrivateDeferM {
			public = append(public, r)
		}
	}
	if len(public) > 0 {
		sort.Slice(public, func(i, j int) bool { return public[i].DistanceM < public[j].DistanceM })
		return &public[0]
	}
	return &near[0]
}

func roadLabel(r Road) string {
	name := r.Name
	if name == "" {
		name = "unnamed road"
	}
	if r.From != "" && r.To != "" {
		return name + " between " + r.From + " and " + r.To
	}
	return name
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "unknown"
	}
	return s
}
