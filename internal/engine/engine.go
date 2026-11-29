package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ackberry/moth/internal/ai"
	"github.com/Ackberry/moth/internal/cases"
	"github.com/Ackberry/moth/internal/draft"
	"github.com/Ackberry/moth/internal/exif"
	"github.com/Ackberry/moth/internal/mail"
	"github.com/Ackberry/moth/internal/packet"
	"github.com/Ackberry/moth/internal/routing"
	"github.com/Ackberry/moth/internal/store"
)

const maxPhoto = 8 << 20

// Engine is the case lifecycle: open, ingest mail, nudge, and check a re-photo.
type Engine struct {
	Store                *store.Store
	Locate               func(ctx context.Context, lon, lat float64, tag string) (routing.Decision, error)
	Decider              ai.Decider
	Drafter              ai.Drafter
	Mail                 mail.Mailer
	Inbox                string
	OwnerName            string
	PublicURL            string
	StaleAfter           time.Duration
	NudgeEvery           time.Duration
	AllowVerdictOverride bool
	Now                  func() time.Time

	// Serialize read-modify-write operations so they cannot discard a saved email event.
	caseMu sync.Mutex
	pollMu sync.Mutex
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}

// OpenInput is a new outage report.
type OpenInput struct {
	Lat      float64
	Lon      float64
	HasCoord bool
	PoleTag  string
	Email    string
	Name     string
	Photo    []byte
	Format   string
}

// OpenCase routes a photo and stores the packet.
func (e *Engine) OpenCase(ctx context.Context, in OpenInput) (*cases.Case, error) {
	if len(in.Photo) == 0 {
		return nil, errors.New("choose a photo of the dark streetlight")
	}
	if len(in.Photo) > maxPhoto {
		return nil, errors.New("photo is larger than 8 MB")
	}
	ext, format, err := sniff(in.Photo)
	if err != nil {
		return nil, err
	}
	if in.Format == "" {
		in.Format = format
	}
	lat, lon := in.Lat, in.Lon
	if !in.HasCoord {
		if glat, glon, ok := exif.GPS(in.Photo); ok {
			lat, lon = glat, glon
			in.HasCoord = true
		}
	}
	if !in.HasCoord || (lat == 0 && lon == 0) {
		return nil, errors.New("need a location: allow the browser location, type latitude and longitude, or use a photo with GPS")
	}
	if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return nil, errors.New("latitude or longitude is out of range")
	}
	tag := routing.NormalizeTag(in.PoleTag)
	var notes []string
	if tag == "" && e.Decider != nil {
		read, oerr := e.Decider.ReadPoleTag(ctx, in.Photo, format)
		if oerr != nil {
			notes = append(notes, "Pole-tag read failed: "+oerr.Error())
		} else if read != "" {
			tag = routing.NormalizeTag(read)
			notes = append(notes, "Pole tag read from the photo: "+tag)
		}
	}
	if e.Locate == nil {
		return nil, errors.New("routing is not configured")
	}
	decision, err := e.Locate(ctx, lon, lat, tag)
	if err != nil {
		return nil, err
	}
	decision.Notes = append(notes, decision.Notes...)
	id, err := newID()
	if err != nil {
		return nil, err
	}
	now := e.now()
	// The person pressing submit names themself on the agency form; replies still go to the agent inbox.
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = e.OwnerName
	}
	pkt := packet.Build(packet.Input{
		CaseID:       id,
		InboxEmail:   e.Inbox,
		ReporterName: name,
		Lat:          lat,
		Lon:          lon,
		When:         now,
		Decision:     decision,
	})
	rel, err := e.Store.WritePhoto(id, "before", ext, in.Photo)
	if err != nil {
		return nil, err
	}
	c := &cases.Case{
		ID:            id,
		CreatedAt:     now,
		UpdatedAt:     now,
		Status:        cases.StatusReady,
		Lat:           lat,
		Lon:           lon,
		PoleTag:       tag,
		Agency:        decision.Agency,
		PoleID:        pkt.FieldValue("Pole ID"),
		LocationText:  decision.Location,
		Reason:        decision.Reason,
		Notes:         decision.Notes,
		ReporterEmail: strings.TrimSpace(in.Email),
		PhotoBefore:   rel,
		Packet:        pkt,
		Events: []cases.Event{{
			At:      now,
			Kind:    "opened",
			Summary: "Photo received and routed to " + routing.Label(decision.Agency) + ".",
			Detail:  decision.Reason,
		}},
	}
	if decision.PoleID != "" {
		c.PoleID = decision.PoleID
	}
	if c.PoleID == "(none — leave the pole number blank)" || strings.HasPrefix(c.PoleID, "(none") {
		c.PoleID = ""
	}
	if err := e.Store.Put(c); err != nil {
		return nil, err
	}
	return c, nil
}

// MarkSubmitted records that a person filed the packet and, if they have it, the agency's request number.
func (e *Engine) MarkSubmitted(_ context.Context, id, requestNumber string) (*cases.Case, error) {
	e.caseMu.Lock()
	defer e.caseMu.Unlock()

	c, err := e.Store.Get(id)
	if err != nil {
		return nil, err
	}
	switch c.Status {
	case cases.StatusReady, cases.StatusSubmitted, cases.StatusConfirmed:
	default:
		return nil, errors.New("this case is already past the submit step")
	}
	requestNumber = strings.TrimSpace(requestNumber)
	now := e.now()
	c.Status = cases.StatusSubmitted
	if requestNumber != "" {
		c.RequestNumber = requestNumber
	}
	c.UpdatedAt = now
	detail := "Waiting on the agency."
	if c.RequestNumber != "" {
		detail = "Request number " + c.RequestNumber + "."
	}
	c.Events = append(c.Events, cases.Event{At: now, Kind: "submitted", Summary: "Marked as submitted by a person.", Detail: detail})
	if err := e.Store.Put(c); err != nil {
		return nil, err
	}
	return c, nil
}

// AddRephoto stores a follow-up photo and records a fixed or not-fixed verdict.
func (e *Engine) AddRephoto(ctx context.Context, id string, photo []byte, override string) (*cases.Case, error) {
	e.caseMu.Lock()
	defer e.caseMu.Unlock()

	c, err := e.Store.Get(id)
	if err != nil {
		return nil, err
	}
	if c.Status != cases.StatusAwaitingPhoto && c.Status != cases.StatusNotFixed {
		return nil, errors.New("a new photo is asked for after the agency says the job is closed")
	}
	if len(photo) == 0 || len(photo) > maxPhoto {
		return nil, errors.New("choose a JPEG, PNG, or WebP under 8 MB")
	}
	ext, format, err := sniff(photo)
	if err != nil {
		return nil, err
	}
	before, _, err := e.Store.ReadPhoto(id, "before")
	if err != nil {
		return nil, err
	}
	_, beforeFmt, _ := sniff(before)
	var verdict ai.Verdict
	switch override {
	case "fixed", "not_fixed":
		if !e.AllowVerdictOverride {
			return nil, errors.New("verdict override is only available with mocks")
		}
		verdict = ai.Verdict{Label: override, Confidence: 1, Reason: "demo override"}
	default:
		if e.Decider == nil {
			return nil, errors.New("no vision decider is configured")
		}
		verdict, err = e.Decider.ComparePhotos(ctx, before, photo, beforeFmt, format)
		if err != nil {
			return nil, err
		}
	}
	if verdict.Label != "fixed" && verdict.Label != "not_fixed" {
		return nil, errors.New("vision model did not return fixed or not_fixed")
	}
	rel, err := e.Store.WritePhoto(id, "after", ext, photo)
	if err != nil {
		return nil, err
	}
	now := e.now()
	c.PhotoAfter = rel
	c.Verdict = verdict.Label
	c.VerdictConfidence = verdict.Confidence
	c.VerdictNote = verdict.Reason
	c.UpdatedAt = now
	if verdict.Label == "fixed" {
		c.Status = cases.StatusFixed
		c.Events = append(c.Events, cases.Event{
			At: now, Kind: "verdict",
			Summary: fmt.Sprintf("Re-photo looks fixed (confidence %.0f%%).", verdict.Confidence*100),
			Detail:  verdict.Reason,
		})
	} else {
		c.Status = cases.StatusNotFixed
		c.Events = append(c.Events, cases.Event{
			At: now, Kind: "verdict",
			Summary: fmt.Sprintf("Re-photo still looks dark (confidence %.0f%%).", verdict.Confidence*100),
			Detail:  verdict.Reason,
		})
		facts := e.facts(c, "reopen")
		facts.Extra = verdict.Reason
		e.prepareDraft(ctx, c, "reopen", c.AgencyEmail, "Please reopen streetlight "+refOf(c), facts)
	}
	if err := e.Store.Put(c); err != nil {
		return nil, err
	}
	return c, nil
}

// Inbound is one email, from a webhook or from a poll.
type Inbound struct {
	Key           string
	LegacyEventID string // Older webhooks saved the event ID as the message reference.
	From          string
	Subject       string
	Body          string
	When          time.Time
}

// Ingest matches a message to a case and moves the status. The case id is returned when something matched.
func (e *Engine) Ingest(ctx context.Context, msg Inbound) (string, error) {
	id, _, err := e.ingest(ctx, msg)
	return id, err
}

// ingest reports whether it added a new email event, for the poll's counts.
func (e *Engine) ingest(ctx context.Context, msg Inbound) (string, bool, error) {
	hasText := strings.TrimSpace(msg.Subject+msg.Body) != ""
	if !hasText && msg.LegacyEventID == "" {
		return "", false, nil
	}
	if msg.Key == "" {
		sum := sha256.Sum256([]byte(msg.Subject + "\n" + msg.Body))
		msg.Key = hex.EncodeToString(sum[:8])
	}
	e.caseMu.Lock()
	defer e.caseMu.Unlock()

	list, err := e.Store.List()
	if err != nil {
		return "", false, fmt.Errorf("load cases for inbound mail: %w", err)
	}
	// A replay can have different text, or case identifiers may have changed since delivery.
	for _, c := range list {
		if c.HasRef(msg.Key) {
			return c.ID, false, nil
		}
	}
	// A redelivery can upgrade an older event in place so polling can recognize it too.
	if msg.LegacyEventID != "" {
		for _, c := range list {
			for i := range c.Events {
				event := &c.Events[i]
				if event.Kind == "email" && event.Ref == msg.LegacyEventID {
					event.Ref = msg.Key
					if err := e.Store.Put(c); err != nil {
						return "", false, fmt.Errorf("save inbound message reference: %w", err)
					}
					return c.ID, false, nil
				}
			}
		}
	}
	if !hasText {
		return "", false, nil
	}
	c := matchCase(list, msg.Subject, msg.Body)
	if c == nil {
		return "", false, nil
	}
	kind := mail.ClassifyKeywords(msg.Subject, msg.Body)
	if kind == mail.KindOther && e.Decider != nil {
		got, err := e.Decider.Classify(ctx, msg.Subject, msg.Body)
		if err != nil {
			return "", false, errors.New("could not classify inbound mail")
		}
		if got != "" {
			kind = got
		}
	}
	now := e.now()
	if msg.When.IsZero() {
		msg.When = now
	}
	from := mail.EmailAddress(msg.From)
	if from == "" {
		from = strings.TrimSpace(msg.From)
	}
	if from != "" && !strings.EqualFold(from, c.ReporterEmail) && !strings.EqualFold(from, e.Inbox) {
		c.AgencyEmail = from
	}
	if c.RequestNumber == "" {
		if n := mail.ExtractRequestNumber(msg.Subject, msg.Body, c.ID); n != "" {
			c.RequestNumber = n
		}
	}
	summary := "Email classified as " + kind + "."
	switch kind {
	case mail.KindClosed:
		if c.Status != cases.StatusFixed && c.Status != cases.StatusNotFixed {
			c.Status = cases.StatusAwaitingPhoto
			summary = "Agency says the job is closed. Waiting on a new photo."
			facts := e.facts(c, "rephoto")
			e.prepareDraft(ctx, c, "rephoto", c.ReporterEmail, "Is the streetlight on? "+c.ID, facts)
		}
	case mail.KindUpdate:
		if openStatus(c.Status) {
			c.Status = cases.StatusInProgress
			summary = "Agency sent an update."
		}
	case mail.KindConfirmation:
		if c.Status == cases.StatusReady || c.Status == cases.StatusSubmitted {
			c.Status = cases.StatusConfirmed
			summary = "Agency confirmed the report."
			if c.RequestNumber != "" {
				summary = "Agency confirmed the report as " + c.RequestNumber + "."
			}
		}
	}
	c.UpdatedAt = now
	detail := strings.TrimSpace(msg.Subject)
	if msg.Body != "" {
		if detail != "" {
			detail += " — "
		}
		detail += clip(msg.Body, 500)
	}
	c.Events = append(c.Events, cases.Event{At: now, Kind: "email", Classification: kind, Summary: summary, Detail: detail, Ref: msg.Key})
	if err := e.Store.Put(c); err != nil {
		return "", false, fmt.Errorf("save inbound case update: %w", err)
	}
	return c.ID, true, nil
}

// Poll status values distinguish an empty inbox from a skipped or failed poll.
const (
	PollCompleted = "completed"
	PollSkipped   = "skipped"
	PollFailed    = "failed"
)

// TickResult reports the polling outcome and work completed during a tick.
type TickResult struct {
	PollStatus string   `json:"poll_status"`
	Polled     int      `json:"polled"`
	Ingested   int      `json:"ingested"`
	Nudged     int      `json:"nudged"`
	Notes      []string `json:"notes,omitempty"`
}

// Tick polls the inbox and drafts nudges for stale cases.
func (e *Engine) Tick(ctx context.Context) (TickResult, error) {
	res := TickResult{PollStatus: PollSkipped}
	var pollErr error
	if e.Mail != nil && e.Mail.Configured() {
		res.PollStatus = PollCompleted
		pollErr = e.pollInbox(ctx, &res)
		if pollErr != nil {
			res.PollStatus = PollFailed
		}
	} else {
		res.Notes = append(res.Notes, "AgentMail is not configured; inbox poll skipped.")
	}

	e.caseMu.Lock()
	defer e.caseMu.Unlock()

	list, err := e.Store.List()
	if err != nil {
		return res, err
	}
	staleAfter := e.StaleAfter
	if staleAfter <= 0 {
		staleAfter = 72 * time.Hour
	}
	every := e.NudgeEvery
	if every <= 0 {
		every = 24 * time.Hour
	}
	now := e.now()
	for _, c := range list {
		if !staleStatus(c.Status) {
			continue
		}
		if now.Sub(c.UpdatedAt) < staleAfter {
			continue
		}
		if c.LastNudgeAt != nil && now.Sub(*c.LastNudgeAt) < every {
			continue
		}
		facts := e.facts(c, "nudge")
		e.prepareDraft(ctx, c, "nudge", c.AgencyEmail, "Following up on streetlight "+refOf(c), facts)
		t := now
		c.LastNudgeAt = &t
		c.UpdatedAt = now
		c.Events = append(c.Events, cases.Event{At: now, Kind: "nudge", Summary: "Follow-up drafted for a stale case.", Detail: c.Drafts[len(c.Drafts)-1].Body})
		if err := e.Store.Put(c); err != nil {
			res.Notes = append(res.Notes, "Could not save a follow-up draft.")
			continue
		}
		res.Nudged++
	}
	return res, pollErr
}

const tickStateFile = "tick.json"

type tickState struct {
	LastPoll time.Time `json:"last_poll"`
}

// pollInbox serializes cursor updates and only advances past a complete poll.
func (e *Engine) pollInbox(ctx context.Context, res *TickResult) error {
	e.pollMu.Lock()
	defer e.pollMu.Unlock()

	started := e.now()
	var state tickState
	err := e.Store.LoadState(tickStateFile, &state)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("could not read inbox poll cursor")
	}
	if state.LastPoll.IsZero() {
		// Persist the first lookback so a retry cannot lose mail at its old edge.
		state.LastPoll = started.Add(-7 * 24 * time.Hour)
		if err := e.Store.SaveState(tickStateFile, state); err != nil {
			return errors.New("could not initialize inbox poll cursor")
		}
	}
	messages, err := e.Mail.RecentMessages(ctx, state.LastPoll.Add(-time.Minute))
	if err != nil {
		return fmt.Errorf("poll inbox: %w", err)
	}
	res.Polled = len(messages)
	// A confirmation can establish the request number used by later replies.
	slices.SortStableFunc(messages, func(a, b mail.Message) int {
		return a.Timestamp.Compare(b.Timestamp)
	})
	ingest := func(msg mail.Message) (string, error) {
		if strings.TrimSpace(msg.ID) == "" {
			return "", errors.New("inbox poll returned a message without an ID")
		}
		id, applied, err := e.ingest(ctx, Inbound{
			Key: msg.ID, From: msg.From, Subject: msg.Subject, Body: msg.Body(), When: msg.Timestamp,
		})
		if err != nil {
			return "", fmt.Errorf("process polled message: %w", err)
		}
		if applied {
			res.Ingested++
		}
		return id, nil
	}
	var unmatched []mail.Message
	for _, msg := range messages {
		id, err := ingest(msg)
		if err != nil {
			return err
		}
		if id == "" {
			unmatched = append(unmatched, msg)
		}
	}
	// A later message may have supplied the request number for an earlier reply.
	if res.Ingested > 0 {
		for _, msg := range unmatched {
			if _, err := ingest(msg); err != nil {
				return err
			}
		}
	}
	if started.After(state.LastPoll) {
		// Messages arriving during the scan may only be visible on the next poll.
		state.LastPoll = started
		if err := e.Store.SaveState(tickStateFile, state); err != nil {
			return errors.New("could not advance inbox poll cursor")
		}
	}
	return nil
}

// SimulateClosed builds a local "the agency closed this" message and ingests it.
func (e *Engine) SimulateClosed(ctx context.Context, id string) (string, error) {
	c, err := e.Store.Get(id)
	if err != nil {
		return "", err
	}
	req := c.RequestNumber
	if req == "" {
		req = "REQ-DEMO"
	}
	body := fmt.Sprintf("Your request %s for case %s is now closed. The repair is complete.", req, c.ID)
	return e.Ingest(ctx, Inbound{
		Key:     "demo-closed-" + c.ID + "-" + e.now().Format("20060102T150405"),
		From:    "Streetlight Desk <streetlights@agency.example>",
		Subject: "Request " + req + " is now closed",
		Body:    body,
	})
}

// Seed writes three labeled demo cases. Existing ids are left alone.
func (e *Engine) Seed(ctx context.Context) ([]string, error) {
	e.caseMu.Lock()
	defer e.caseMu.Unlock()

	photo, err := tinyJPEG()
	if err != nil {
		return nil, err
	}
	now := e.now()
	type row struct {
		id  string
		age time.Duration
		c   cases.Case
	}
	rows := []row{
		{
			id:  "demo-fowler",
			age: 96 * time.Hour,
			c: cases.Case{
				ID: "demo-fowler", Demo: true,
				Status: cases.StatusSubmitted, Lat: 28.054591, Lon: -82.398268,
				Agency: routing.AgencyTECO, PoleID: "2714845261", RequestNumber: "TECO-10001",
				LocationText: "FOWLER AVE AND 51ST",
				Reason:       "DEMO DATA. TECO legacy grid 2714845261 at Fowler Ave and 51st.",
				Packet: packet.Build(packet.Input{
					CaseID: "demo-fowler", InboxEmail: e.Inbox, Lat: 28.054591, Lon: -82.398268, When: now.Add(-100 * time.Hour),
					Decision: routing.Decision{Agency: routing.AgencyTECO, PoleID: "2714845261", Location: "FOWLER AVE AND 51ST", Description: "182W LED Roadway, DTD-64"},
				}),
			},
		},
		{
			id:  "demo-fw56",
			age: 3 * time.Hour,
			c: cases.Case{
				ID: "demo-fw56", Demo: true,
				Status: cases.StatusConfirmed, Lat: 28.054706, Lon: -82.409000,
				Agency: routing.AgencyTampa, PoleID: "FW56", RequestNumber: "COT-55219",
				LocationText: "City pole FW56",
				Reason:       "DEMO DATA. City pole FW56, maintained by Tampa - Transportation.",
				Packet: packet.Build(packet.Input{
					CaseID: "demo-fw56", InboxEmail: e.Inbox, Lat: 28.054706, Lon: -82.409000, When: now.Add(-5 * time.Hour),
					Decision: routing.Decision{Agency: routing.AgencyTampa, PoleID: "FW56", MaintainedBy: "Tampa - Transportation", Location: "near Fowler Ave"},
				}),
			},
		},
		{
			id:  "demo-fletcher",
			age: 30 * time.Minute,
			c: cases.Case{
				ID: "demo-fletcher", Demo: true,
				Status: cases.StatusReady, Lat: 28.06911, Lon: -82.40776,
				Agency:       routing.AgencyCounty,
				LocationText: "E FLETCHER AVE between N 46TH ST and USF MAPLE DR",
				Reason:       "DEMO DATA. No inventory match. E Fletcher Ave is a county road (authrty H).",
				Packet: packet.Build(packet.Input{
					CaseID: "demo-fletcher", InboxEmail: e.Inbox, Lat: 28.06911, Lon: -82.40776, When: now.Add(-time.Hour),
					Decision: routing.Decision{Agency: routing.AgencyCounty, Location: "E FLETCHER AVE between N 46TH ST and USF MAPLE DR", RoadName: "E FLETCHER AVE", RoadAuthority: "H", InCity: true},
				}),
			},
		},
	}
	var notes []string
	for _, row := range rows {
		if _, err := e.Store.Get(row.id); err == nil {
			notes = append(notes, row.id+" already exists")
			continue
		}
		rel, err := e.Store.WritePhoto(row.id, "before", ".jpg", photo)
		if err != nil {
			return notes, err
		}
		created := now.Add(-row.age - time.Hour)
		updated := now.Add(-row.age)
		row.c.CreatedAt = created
		row.c.UpdatedAt = updated
		row.c.PhotoBefore = rel
		row.c.Notes = []string{"DEMO DATA. Not a live agency report."}
		row.c.Events = []cases.Event{{
			At: created, Kind: "opened", Summary: "Seeded as demo data.", Detail: row.c.Reason,
		}}
		if row.c.Status != cases.StatusReady {
			row.c.Events = append(row.c.Events, cases.Event{At: updated, Kind: "submitted", Summary: "Demo case pre-aged as " + string(row.c.Status) + "."})
		}
		if err := e.Store.Put(&row.c); err != nil {
			return notes, err
		}
		notes = append(notes, "created "+row.id)
	}
	_ = ctx
	return notes, nil
}

func (e *Engine) facts(c *cases.Case, kind string) draft.Facts {
	link := ""
	if e.PublicURL != "" {
		link = e.PublicURL + "/cases/" + c.ID
	}
	return draft.Facts{
		Kind:     kind,
		Agency:   routing.Label(c.Agency),
		Location: c.LocationText,
		Pole:     c.PoleID,
		Request:  c.RequestNumber,
		CaseID:   c.ID,
		Inbox:    e.Inbox,
		When:     c.CreatedAt.Format("January 2, 2006"),
		Link:     link,
	}
}

// prepareDraft saves the follow-up on the case for human review.
func (e *Engine) prepareDraft(ctx context.Context, c *cases.Case, kind, to, subject string, facts draft.Facts) {
	d := cases.Draft{Kind: kind, To: to, Subject: subject}
	if e.Drafter != nil {
		body, err := e.Drafter.Draft(ctx, facts.Prompt())
		body = strings.TrimSpace(body)
		if err != nil || body == "" {
			d.Error = "Email drafting failed. Moth used the built-in template."
		} else {
			d.Body = body
		}
	}
	if d.Body == "" {
		d.Body = strings.TrimSpace(draft.Compose(facts))
	}
	d.At = e.now()
	c.Drafts = append(c.Drafts, d)
}

func matchCase(list []*cases.Case, subject, body string) *cases.Case {
	blob := subject + "\n" + body
	var byReq, byID, byPole *cases.Case
	for _, c := range list {
		if c.RequestNumber != "" && mail.ContainsID(blob, c.RequestNumber) {
			if byReq == nil || len(c.RequestNumber) > len(byReq.RequestNumber) {
				byReq = c
			}
		}
		if mail.ContainsID(blob, c.ID) {
			byID = c
		}
		if c.PoleID != "" && mail.ContainsID(blob, c.PoleID) {
			byPole = c
		}
	}
	if byReq != nil {
		return byReq
	}
	if byID != nil {
		return byID
	}
	return byPole
}

func openStatus(s cases.Status) bool {
	switch s {
	case cases.StatusReady, cases.StatusSubmitted, cases.StatusConfirmed, cases.StatusInProgress:
		return true
	default:
		return false
	}
}

func staleStatus(s cases.Status) bool {
	switch s {
	case cases.StatusSubmitted, cases.StatusConfirmed, cases.StatusInProgress:
		return true
	default:
		return false
	}
}

func refOf(c *cases.Case) string {
	if c.RequestNumber != "" {
		return c.RequestNumber
	}
	return c.ID
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func newID() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "moth-" + hex.EncodeToString(b[:]), nil
}

func sniff(data []byte) (ext, format string, err error) {
	switch {
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return ".jpg", "jpeg", nil
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return ".png", "png", nil
	case len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return ".webp", "webp", nil
	default:
		return "", "", errors.New("upload a JPEG, PNG, or WebP photo")
	}
}

func tinyJPEG() ([]byte, error) {
	img := image.NewGray(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetGray(x, y, color.Gray{Y: 18})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 40}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
