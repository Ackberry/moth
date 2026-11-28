package mail

import (
	"regexp"
	"strings"
)

const (
	KindConfirmation = "confirmation"
	KindUpdate       = "update"
	KindClosed       = "closed"
	KindOther        = "other"
)

var (
	closedPhrases = []string{
		"has been closed",
		"is now closed",
		"now closed",
		"ticket closed",
		"request closed",
		"case closed",
		"work is complete",
		"work has been completed",
		"repair is complete",
		"repairs are complete",
		"completed the repair",
		"has been repaired",
		"has been restored",
		"light has been fixed",
		"we have resolved",
		"issue has been resolved",
	}
	updatePhrases = []string{
		"scheduled",
		"in progress",
		"has been assigned",
		"been assigned",
		"technician",
		"crew",
		"on the way",
		"status update",
		"investigating",
		"working on",
	}
	confirmPhrases = []string{
		"we have received",
		"has been received",
		"we've received",
		"request number",
		"reference number",
		"confirmation number",
		"service request",
		"has been submitted",
		"ticket number",
		"was created",
	}
	requestRE = regexp.MustCompile(`(?i)\b(?:request|reference|confirmation|ticket|tracking|sr|case)\s*(?:number|no\.?|#)?\s*(?:is|was|:|#)?\s*([A-Z0-9][A-Z0-9-]{3,24})\b`)
)

// ClassifyKeywords maps an email to confirmation, update, closed, or other.
// Closed wins over a receipt line in the same message.
func ClassifyKeywords(subject, body string) string {
	blob := strings.ToLower(subject + "\n" + body)
	if containsAny(blob, closedPhrases) {
		return KindClosed
	}
	if containsAny(blob, updatePhrases) {
		return KindUpdate
	}
	if containsAny(blob, confirmPhrases) {
		return KindConfirmation
	}
	return KindOther
}

func containsAny(blob string, phrases []string) bool {
	for _, p := range phrases {
		if strings.Contains(blob, p) {
			return true
		}
	}
	return false
}

// ExtractRequestNumber pulls a request id out of a confirmation email.
// It skips Moth's own case ids.
func ExtractRequestNumber(subject, body, caseID string) string {
	blob := subject + "\n" + body
	for _, m := range requestRE.FindAllStringSubmatch(blob, -1) {
		if len(m) < 2 {
			continue
		}
		id := strings.Trim(m[1], "-")
		if !containsDigit(id) {
			continue
		}
		if caseID != "" && strings.EqualFold(id, caseID) {
			continue
		}
		if strings.HasPrefix(strings.ToLower(id), "moth-") {
			continue
		}
		return id
	}
	return ""
}

func containsDigit(s string) bool {
	for _, r := range s {
		if r >= '0' && r <= '9' {
			return true
		}
	}
	return false
}

// ContainsID reports a whole-token match, so short pole tags do not hit inside other words.
func ContainsID(blob, id string) bool {
	id = strings.TrimSpace(id)
	if len(id) < 4 {
		return false
	}
	return regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9])` + regexp.QuoteMeta(id) + `(?:[^A-Za-z0-9]|$)`).MatchString(blob)
}

// EmailAddress pulls the addr-spec out of "Name <addr>" or a bare address.
func EmailAddress(from string) string {
	from = strings.TrimSpace(from)
	if i := strings.LastIndex(from, "<"); i >= 0 {
		if j := strings.Index(from[i:], ">"); j > 1 {
			return strings.TrimSpace(from[i+1 : i+j])
		}
	}
	if strings.Contains(from, "@") && !strings.ContainsAny(from, " <>") {
		return from
	}
	return ""
}
