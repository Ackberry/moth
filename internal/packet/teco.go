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
