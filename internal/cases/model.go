package cases

import (
	"time"

	"github.com/Ackberry/moth/internal/packet"
)

// Status is where a streetlight report sits.
type Status string

const (
	StatusReady         Status = "ready"
	StatusSubmitted     Status = "submitted"
	StatusConfirmed     Status = "confirmed"
	StatusInProgress    Status = "in_progress"
	StatusAwaitingPhoto Status = "awaiting_rephoto"
	StatusFixed         Status = "fixed"
	StatusNotFixed      Status = "not_fixed"
)

// Event is one line on the case timeline.
type Event struct {
	At             time.Time `json:"at"`
	Kind           string    `json:"kind"`
	Classification string    `json:"classification,omitempty"`
	Summary        string    `json:"summary"`
	Detail         string    `json:"detail,omitempty"`
	Ref            string    `json:"ref,omitempty"`
}

// Draft is an email Moth prepared. Sent is true only when a mailer accepted it.
type Draft struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	To      string    `json:"to,omitempty"`
	Subject string    `json:"subject"`
	Body    string    `json:"body"`
	Sent    bool      `json:"sent"`
	Error   string    `json:"error,omitempty"`
}

// Case is one reported outage, stored as a single JSON file.
type Case struct {
	ID                string        `json:"id"`
	Demo              bool          `json:"demo"`
	CreatedAt         time.Time     `json:"created_at"`
	UpdatedAt         time.Time     `json:"updated_at"`
	Status            Status        `json:"status"`
	Lat               float64       `json:"lat"`
	Lon               float64       `json:"lon"`
	PoleTag           string        `json:"pole_tag,omitempty"`
	Agency            string        `json:"agency"`
	PoleID            string        `json:"pole_id,omitempty"`
	RequestNumber     string        `json:"request_number,omitempty"`
	LocationText      string        `json:"location_text,omitempty"`
	Reason            string        `json:"reason,omitempty"`
	Notes             []string      `json:"notes,omitempty"`
	ReporterEmail     string        `json:"reporter_email,omitempty"`
	AgencyEmail       string        `json:"agency_email,omitempty"`
	PhotoBefore       string        `json:"photo_before,omitempty"`
	PhotoAfter        string        `json:"photo_after,omitempty"`
	Packet            packet.Packet `json:"packet"`
	Events            []Event       `json:"events,omitempty"`
	Drafts            []Draft       `json:"drafts,omitempty"`
	LastNudgeAt       *time.Time    `json:"last_nudge_at,omitempty"`
	Verdict           string        `json:"verdict,omitempty"`
	VerdictConfidence float64       `json:"verdict_confidence,omitempty"`
	VerdictNote       string        `json:"verdict_note,omitempty"`
}

// HasRef reports whether an inbound message was already applied.
func (c *Case) HasRef(ref string) bool {
	if ref == "" {
		return false
	}
	for _, e := range c.Events {
		if e.Ref == ref {
			return true
		}
	}
	return false
}
