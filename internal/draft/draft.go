package draft

import (
	"strings"
)

// Facts are the lines a drafter is given. The mock fills a template from them;
// Ollama receives the same block and writes its own wording.
type Facts struct {
	Kind     string
	Agency   string
	Location string
	Pole     string
	Request  string
	CaseID   string
	Inbox    string
	When     string
	Link     string
	Extra    string
}

// Prompt is the text handed to a drafter.
func (f Facts) Prompt() string {
	var b strings.Builder
	b.WriteString("Write only the email body, plain text, short and polite, from Moth. No subject line.\n")
	b.WriteString("KIND: " + f.Kind + "\n")
	write := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			b.WriteString(k + ": " + v + "\n")
		}
	}
	write("AGENCY", f.Agency)
	write("LOCATION", f.Location)
	write("POLE", f.Pole)
	write("REQUEST", f.Request)
	write("CASE", f.CaseID)
	write("INBOX", f.Inbox)
	write("WHEN", f.When)
	write("LINK", f.Link)
	write("EXTRA", f.Extra)
	return b.String()
}

// Parse reads a Prompt back into Facts. Unknown lines are ignored.
func Parse(prompt string) Facts {
	var f Facts
	for _, line := range strings.Split(prompt, "\n") {
		k, v, ok := strings.Cut(line, ": ")
		if !ok {
			continue
		}
		switch k {
		case "KIND":
			f.Kind = v
		case "AGENCY":
			f.Agency = v
		case "LOCATION":
			f.Location = v
		case "POLE":
			f.Pole = v
		case "REQUEST":
			f.Request = v
		case "CASE":
			f.CaseID = v
		case "INBOX":
			f.Inbox = v
		case "WHEN":
			f.When = v
		case "LINK":
			f.Link = v
		case "EXTRA":
			f.Extra = v
		}
	}
	return f
}

// Compose is the fallback email, also what the mock drafter returns.
func Compose(f Facts) string {
	ref := f.Request
	if ref == "" {
		ref = f.CaseID
	}
	var b strings.Builder
	b.WriteString("Hello,\n\n")
	switch f.Kind {
	case "nudge":
		b.WriteString("I'm following up on the streetlight outage")
		if ref != "" {
			b.WriteString(" (" + ref + ")")
		}
		if f.Location != "" {
			b.WriteString(" at " + f.Location)
		}
		b.WriteString(".")
		if f.When != "" {
			b.WriteString(" It was reported on " + f.When + ".")
		}
		b.WriteString(" We have not seen a closure. Please reply with the current status, or confirm that a repair is scheduled.\n")
	case "reopen":
		b.WriteString("A new photo of the streetlight")
		if f.Location != "" {
			b.WriteString(" at " + f.Location)
		}
		b.WriteString(" still shows the lamp out.")
		if f.Pole != "" {
			b.WriteString(" Pole " + f.Pole + ".")
		}
		if f.Request != "" {
			b.WriteString(" Please reopen request " + f.Request + ".")
		} else {
			b.WriteString(" Please reopen the report.")
		}
		b.WriteString("\n")
	default:
		b.WriteString("The agency marked this streetlight report closed")
		if f.Location != "" {
			b.WriteString(" (" + f.Location + ")")
		}
		b.WriteString(". Please reply with a new photo of the same pole, taken at night if you can, so Moth can check that the lamp is actually on.")
		if f.Link != "" {
			b.WriteString(" The case page is " + f.Link + ".")
		}
		b.WriteString("\n")
	}
	if f.CaseID != "" {
		b.WriteString("\nMoth case " + f.CaseID + ".\n")
	}
	b.WriteString("\nThank you,\nMoth\n")
	if f.Inbox != "" {
		b.WriteString(f.Inbox + "\n")
	}
	return b.String()
}
