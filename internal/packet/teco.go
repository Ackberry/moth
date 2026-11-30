package packet

import (
	"regexp"
	"strings"

	"github.com/Ackberry/moth/internal/routing"
)

// These labels are the keys stored in existing packets.
const (
	tecoFirstName           = "First name"
	tecoLastName            = "Last name"
	tecoEmail               = "E-mail address"
	tecoVerifyEmail         = "Verify e-mail address"
	tecoLightType           = "Please check one"
	tecoPaysForLight        = "Do you pay for this light"
	tecoProblem             = "Problem"
	tecoExplanation         = "Problem explanation"
	tecoPoleID              = "Pole ID"
	tecoLocationWithoutPole = "Location if there is no pole number"
	tecoAddress             = "Address"
	tecoCity                = "City"
	tecoState               = "State"
	tecoAccess              = "Access"
	tecoZip                 = "Zip"
)

// tecoExplanationMax is the maxlength TECO sets on its problem explanation box.
const tecoExplanationMax = 100

// zipPattern accepts only a bare five-digit ZIP. Older packets hold guidance text
// in this field, which must never be typed into the form.
var zipPattern = regexp.MustCompile(`^\d{5}$`)

// TECOFormValues contains the packet values available for assisted filing.
// Phone comes from the reporter. ZIP does too unless the packet holds a valid one. The account number stays
// blank for a public streetlight.
type TECOFormValues struct {
	FirstName           string
	LastName            string
	Email               string
	VerifyEmail         string
	LightType           string
	PaysForLight        string
	Problem             string
	Explanation         string
	PoleID              string
	LocationWithoutPole string
	Address             string
	City                string
	State               string
	Zip                 string
	Access              string
}

// TECOValues reads form values from a TECO packet, including packets saved
// before assisted filing was available. The second result identifies TECO packets.
func (p Packet) TECOValues() (TECOFormValues, bool) {
	if p.Agency != routing.AgencyTECO {
		return TECOFormValues{}, false
	}

	values := TECOFormValues{
		FirstName:    p.FieldValue(tecoFirstName),
		LastName:     p.FieldValue(tecoLastName),
		Email:        p.FieldValue(tecoEmail),
		VerifyEmail:  p.FieldValue(tecoVerifyEmail),
		LightType:    p.FieldValue(tecoLightType),
		PaysForLight: p.FieldValue(tecoPaysForLight),
		Problem:      p.FieldValue(tecoProblem),
		Explanation:  p.FieldValue(tecoExplanation),
		Address:      p.FieldValue(tecoAddress),
		City:         p.FieldValue(tecoCity),
		State:        p.FieldValue(tecoState),
		Access:       p.FieldValue(tecoAccess),
	}
	if zip := strings.TrimSpace(p.FieldValue(tecoZip)); zipPattern.MatchString(zip) {
		values.Zip = zip
	}
	// Older packets can contain a formatted grid or a display placeholder.
	pole := routing.NormalizeTag(p.FieldValue(tecoPoleID))
	if routing.IsTECOGrid(pole) {
		values.PoleID = pole
	} else {
		values.LocationWithoutPole = p.FieldValue(tecoLocationWithoutPole)
	}
	return values, true
}

// tecoPolePrefix starts the explanation whenever the packet has a TECO grid, so
// staff reading the free text see the pole first in the same form every time.
const tecoPolePrefix = "Pole ID (TECO legacy grid): "

// buildTECOExplanation writes the text for TECO's explanation box. The pole ID
// leads and is never shortened. The details after it are kept in order of use to
// TECO staff: a long place name is cut at a word, and later sentences are dropped
// whole, so the value stays within the box's maxlength.
func buildTECOExplanation(pole, place, where, inbox string) string {
	var lead string
	var details []string
	if pole != "" {
		lead = tecoPolePrefix + pole
		if place != "" {
			details = append(details, " — near "+place+".", " Light stays off.")
		} else {
			details = append(details, ". Light stays off.")
		}
	} else {
		details = append(details, "Light stays off at "+where+".")
	}
	if inbox != "" {
		details = append(details, " Reply to "+inbox+".")
	}
	room := tecoExplanationMax - formLen(lead)
	text := lead
	for i, detail := range details {
		if formLen(detail) > room {
			if i == 0 {
				text += truncateForm(detail, room)
			}
			break
		}
		text += detail
		room -= formLen(detail)
	}
	return text
}

// formLen counts UTF-16 code units, which is what a browser's maxlength counts.
func formLen(s string) int {
	n := 0
	for _, r := range s {
		n += unitLen(r)
	}
	return n
}

// truncateForm shortens s to max code units at a word boundary and marks the cut
// with an ellipsis.
func truncateForm(s string, max int) string {
	if formLen(s) <= max {
		return s
	}
	if max <= 1 {
		return ""
	}
	var b strings.Builder
	n := 0
	atWord := false
	for _, r := range s {
		size := unitLen(r)
		if n+size > max-1 {
			atWord = r == ' '
			break
		}
		b.WriteRune(r)
		n += size
	}
	cut := b.String()
	// Back up to the last space unless the cut already falls between words.
	if i := strings.LastIndex(cut, " "); i > 0 && !atWord {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:—-") + "…"
}

// unitLen is the number of UTF-16 code units a rune takes in a browser string.
func unitLen(r rune) int {
	if r > 0xFFFF {
		return 2
	}
	return 1
}
