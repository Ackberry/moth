package packet

import (
	"fmt"
	"strings"
	"time"

	"github.com/Ackberry/moth/internal/routing"
)

const (
	// TECOFormURL is the official TECO streetlight outage form.
	TECOFormURL = tecoForm
	tecoForm    = "https://www.tampaelectric.com/forms/residential/streetlightout/"
	tampaForm   = "https://www.tampa.gov/service/street-light-out-city-limits"
	countyURL   = "https://hcfl.gov/departments/public-works"
	fdotURL     = "https://www.fdot.gov/maintenance"
)

// Field is one value a person copies into a form.
type Field struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Packet is a ready-to-submit report. Moth never posts it.
type Packet struct {
	Agency      string  `json:"agency"`
	AgencyLabel string  `json:"agency_label"`
	FormName    string  `json:"form_name"`
	FormURL     string  `json:"form_url"`
	Fields      []Field `json:"fields"`
	Wording     string  `json:"wording"`
	Caution     string  `json:"caution"`
}

// Input is the case context the packet is written from.
type Input struct {
	CaseID       string
	InboxEmail   string
	ReporterName string
	Lat          float64
	Lon          float64
	When         time.Time
	Decision     routing.Decision
}

// Build writes the form fields and the wording. A City POLEID is never placed in the TECO pole field.
func Build(in Input) Packet {
	d := in.Decision
	if d.Agency == routing.AgencyTECO {
		d.PoleID = routing.NormalizeTag(d.PoleID)
		if !routing.IsTECOGrid(d.PoleID) {
			d.PoleID = ""
		}
	}
	p := Packet{
		Agency:      d.Agency,
		AgencyLabel: routing.Label(d.Agency),
		Caution:     "Review the form and complete any CAPTCHA before you submit. Use the agent inbox as the contact email so replies come back to Moth.",
	}
	where := locationLine(d, in.Lat, in.Lon)
	pole := strings.TrimSpace(d.PoleID)

	switch d.Agency {
	case routing.AgencyTECO:
		p.FormName = "TECO streetlight outage"
		p.FormURL = tecoForm
		yesNo := "No"
		if pole != "" {
			yesNo = "Yes"
			p.Caution += " Answer Yes to the pole question, then enter the Pole ID in TECO's pole-number box."
		} else {
			p.Caution += " Leave the TECO pole-number box empty. Use the location field to identify the light."
		}
		first, last := splitName(in.ReporterName)
		p.Fields = []Field{
			{tecoFirstName, first},
			{tecoLastName, last},
			{tecoEmail, in.InboxEmail},
			{tecoVerifyEmail, in.InboxEmail},
			{"Daytime phone number", "You fill this in. The form requires a phone, and Moth does not invent one."},
			{tecoLightType, "Streetlights (located on public roads)"},
			{tecoPaysForLight, "No"},
			{"Account number", "Leave blank. This is a public streetlight, not a billed account."},
			{tecoProblem, "Light stays off"},
			{tecoExplanation, buildTECOExplanation(pole, strings.TrimSpace(d.Location), where, in.InboxEmail)},
			{"Identification number listed on the pole", yesNo},
			{"Pole ID", pole},
			{"Location if there is no pole number", where},
			{"Address", d.Location},
			{"City", "Tampa"},
			{"State", "FL"},
			{"Zip", d.Zip},
			{"Access", "There are no obstructions that will prevent Tampa Electric from accessing the light"},
		}
	case routing.AgencyTampa:
		p.FormName = "Street Light Out in City Limits"
		p.FormURL = tampaForm
		p.Fields = []Field{
			{"Service", "Street Light Out in City Limits"},
			{"Contact email", in.InboxEmail},
			{"Pole ID", poleOrBlank(pole)},
			{"Maintained by", blankDash(d.MaintainedBy)},
			{"Location", where},
			{"Description", wording(in, d, where)},
		}
	case routing.AgencyCounty:
		p.FormName = "Hillsborough County public works"
		p.FormURL = countyURL
		p.Fields = countyOrStateFields(in, d, where, "County roadway (authrty H). Report the outage to Hillsborough County Public Works.")
	case routing.AgencyFDOT:
		p.FormName = "FDOT maintenance"
		p.FormURL = fdotURL
		p.Fields = countyOrStateFields(in, d, where, "State road (authrty S, or an FDOT RCI hit). Report it to FDOT District 7.")
	case routing.AgencyPrivate:
		p.FormName = "No public streetlight form"
		p.FormURL = ""
		p.Fields = []Field{
			{"Road", where},
			{"Authority", "X (private)"},
			{"Contact email", in.InboxEmail},
			{"What to do", "This roadway is private. There is no City or TECO form to file unless a numeric TECO grid is on the pole."},
		}
		p.Caution += " Do not send a City pole tag to TECO."
	default:
		p.FormName = "Hold — owner not identified"
		p.Fields = []Field{
			{"Coordinates", fmt.Sprintf("%.6f, %.6f", in.Lat, in.Lon)},
			{"Contact email", in.InboxEmail},
			{"Notes", strings.Join(d.Notes, " ")},
		}
		p.Caution += " Do not file until the owner is clear."
	}
	p.Wording = wording(in, d, where)
	if len(d.Notes) > 0 && d.Agency != routing.AgencyUnknown {
		p.Fields = append(p.Fields, Field{"Routing notes", strings.Join(d.Notes, " ")})
	}
	return p
}

// splitName treats the last word as the last name so multi-word first names stay intact.
func splitName(name string) (first, last string) {
	words := strings.Fields(name)
	switch len(words) {
	case 0:
		return "", ""
	case 1:
		return words[0], ""
	default:
		return strings.Join(words[:len(words)-1], " "), words[len(words)-1]
	}
}

func countyOrStateFields(in Input, d routing.Decision, where, what string) []Field {
	return []Field{
		{"Report to", what},
		{"Contact email", in.InboxEmail},
		{"Road", where},
		{"Authority code", d.RoadAuthority + " (" + routing.AuthorityName(d.RoadAuthority) + ")"},
		{"Description", wording(in, d, where)},
	}
}

func wording(in Input, d routing.Decision, where string) string {
	var b strings.Builder
	b.WriteString("Streetlight is out (the lamp stays off) at ")
	b.WriteString(where)
	b.WriteString(".")
	if d.Agency == routing.AgencyTECO && routing.IsTECOGrid(d.PoleID) {
		b.WriteString(" TECO legacy grid number ")
		b.WriteString(d.PoleID)
		b.WriteString(".")
	}
	if d.Agency == routing.AgencyTampa && d.PoleID != "" {
		b.WriteString(" City pole ID ")
		b.WriteString(d.PoleID)
		b.WriteString(".")
	}
	if d.Description != "" {
		b.WriteString(" Inventory description: ")
		b.WriteString(d.Description)
		b.WriteString(".")
	}
	b.WriteString(" This is a public roadway light, not a customer-billed account.")
	b.WriteString(" Please reply to ")
	b.WriteString(in.InboxEmail)
	b.WriteString(" with the request number.")
	if in.CaseID != "" {
		b.WriteString(" Moth case ")
		b.WriteString(in.CaseID)
		b.WriteString(".")
	}
	return b.String()
}

func locationLine(d routing.Decision, lat, lon float64) string {
	place := strings.TrimSpace(d.Location)
	if place == "" {
		place = "the pinned coordinates"
	}
	return fmt.Sprintf("%s (%.6f, %.6f)", place, lat, lon)
}

func poleOrBlank(pole string) string {
	if pole == "" {
		return "(none — leave the pole number blank)"
	}
	return pole
}

func blankDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// Text is the block a person copies onto the form.
func (p Packet) Text() string {
	var b strings.Builder
	b.WriteString(p.AgencyLabel)
	b.WriteString("\n")
	if p.FormName != "" {
		b.WriteString(p.FormName)
		b.WriteString("\n")
	}
	if p.FormURL != "" {
		b.WriteString(p.FormURL)
		b.WriteString("\n")
	}
	b.WriteString("\n")
	if p.Caution != "" {
		b.WriteString(p.Caution)
		b.WriteString("\n\n")
	}
	for _, f := range p.Fields {
		fmt.Fprintf(&b, "%s: %s\n", f.Label, f.Value)
	}
	if p.Wording != "" {
		b.WriteString("\nWording:\n")
		b.WriteString(p.Wording)
		b.WriteString("\n")
	}
	return b.String()
}

// FieldValue returns the value for a label, or empty.
func (p Packet) FieldValue(label string) string {
	for _, f := range p.Fields {
		if f.Label == label {
			return f.Value
		}
	}
	return ""
}
