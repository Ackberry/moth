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
	d := Decision{InCity: ev.InCity, OnFDOT: ev.OnFDOT, Notes: append([]string{}, ev.Notes...)}

	if hit, ok := exactTECO(tag, ev.TECO); ok {
		return finishInventory(d, AgencyTECO, safePole(AgencyTECO, hit), hit, "The pole tag matches TECO legacy grid %s (%s).")
	}
	if hit, ok := exactCity(tag, ev.City); ok {
		agency, pole := classifyCity(hit)
		return finishInventory(d, agency, pole, hit, "The pole tag matches City pole %s, maintained by %s.")
	}

	type cand struct {
		dist   float64
		agency string
		pole   string
		hit    Hit
	}
	var best *cand
	consider := func(c cand) {
		if c.dist > invRadius {
			return
		}
		if best == nil || c.dist < best.dist {
			best = &c
		}
	}
	for _, hit := range ev.TECO {
		if hit.Exact {
			continue
		}
		consider(cand{hit.DistanceM, AgencyTECO, safePole(AgencyTECO, hit), hit})
	}
	for _, hit := range ev.City {
		if hit.Exact {
			continue
		}
		agency, pole := classifyCity(hit)
		consider(cand{hit.DistanceM, agency, pole, hit})
	}
	if best != nil {
		msg := "Nearest inventory match is %s at %.0f m."
		if best.agency == AgencyTampa {
			msg = "Nearest inventory match is City pole %s, %.0f m away, maintained by " + orDash(best.hit.MaintainedBy) + "."
			d = finishInventory(d, best.agency, best.pole, best.hit, msg)
			return d
		}
		d = finishInventory(d, best.agency, best.pole, best.hit, "Nearest TECO streetlight is legacy grid %s, %.0f m away.")
		return d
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

func classifyCity(h Hit) (agency, pole string) {
	if maintainedByTECO(h.MaintainedBy) {
		grid := NormalizeTag(h.LegacyGrid)
		if IsTECOGrid(grid) {
			return AgencyTECO, grid
		}
		// A City POLEID is never a TECO grid number, even if TECO maintains the lamp.
		return AgencyTECO, ""
	}
	return AgencyTampa, h.ID
}

func maintainedByTECO(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "teco") || strings.Contains(s, "tampa electric")
}

func safePole(agency string, h Hit) string {
	if agency == AgencyTECO {
		if IsCityPoleID(h.ID) {
			return ""
		}
		return h.ID
	}
	return h.ID
}

func finishInventory(d Decision, agency, pole string, h Hit, reasonFmt string) Decision {
	if h.Location == "" && h.ID != "" && agency == AgencyTampa {
		h.Location = "City pole " + h.ID
	}
	d.Agency = agency
	d.PoleID = pole
	d.Location = h.Location
	d.Description = h.Description
	d.MaintainedBy = h.MaintainedBy
	d.OwnedBy = h.OwnedBy
	d.DistanceM = h.DistanceM
	loc := h.Location
	if loc == "" {
		loc = "the reported coordinates"
	}
	if agency == AgencyTampa {
		d.Reason = fmt.Sprintf(reasonFmt, orDash(h.ID), h.DistanceM)
		if !strings.Contains(reasonFmt, "%.0f") {
			d.Reason = fmt.Sprintf("The pole tag matches City pole %s, maintained by %s.", orDash(h.ID), orDash(h.MaintainedBy))
		}
	} else if strings.Contains(reasonFmt, "%.0f") {
		d.Reason = fmt.Sprintf(reasonFmt, orDash(pole), h.DistanceM)
		if h.Location != "" {
			d.Reason = strings.TrimRight(d.Reason, ".") + fmt.Sprintf(", recorded at %s.", h.Location)
		}
	} else {
		d.Reason = fmt.Sprintf("The pole tag matches TECO legacy grid %s (%s).", orDash(pole), loc)
	}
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
