package web

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"strings"
	"time"

	_ "golang.org/x/image/webp"

	"github.com/Ackberry/moth/internal/access"
	"github.com/Ackberry/moth/internal/cases"
	"github.com/Ackberry/moth/internal/mail"
	"github.com/Ackberry/moth/internal/store"
)

type shareEvent struct {
	At      time.Time
	Label   string
	Excerpt string
}

type sharedCase struct {
	Title         string
	Agency        string
	Pole          string
	Location      string
	Status        cases.Status
	Before, After string
	ReporterEmail string
	Events        []shareEvent
}

type shareManagement struct {
	Title   string
	CaseID  string
	Links   []access.Share
	NewLink string
	Now     time.Time
}

type sharePreview struct {
	Title   string
	CaseID  string
	Label   string
	Options access.ShareOptions
	View    sharedCase
}

func (s *Server) manageShares(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w, r)
	if ok {
		s.renderShares(w, c.ID, "")
	}
}

func (s *Server) renderShares(w http.ResponseWriter, id, link string) {
	links, err := s.shares.List(id)
	if err != nil {
		http.Error(w, "could not read share links", http.StatusInternalServerError)
		return
	}
	s.render(w, "shares", shareManagement{
		Title: "Share case · Moth", CaseID: id, Links: links, NewLink: link, Now: time.Now(),
	})
}

func (s *Server) previewShare(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w, r)
	if !ok {
		return
	}
	label, options, ok := shareForm(w, r)
	if !ok {
		return
	}
	view := projectSharedCase(c, options, "/cases/"+c.ID+"/shares/photos")
	s.render(w, "sharePreview", sharePreview{
		Title: "Preview share · Moth", CaseID: c.ID, Label: label, Options: options, View: view,
	})
}

func (s *Server) createShare(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w, r)
	if !ok {
		return
	}
	label, options, ok := shareForm(w, r)
	if !ok {
		return
	}
	_, token, err := s.shares.Create(c.ID, label, options, time.Now())
	if err != nil {
		http.Error(w, "could not create share link", http.StatusInternalServerError)
		return
	}
	s.renderShares(w, c.ID, s.origin(r)+"/s/"+token)
}

func shareForm(w http.ResponseWriter, r *http.Request) (string, access.ShareOptions, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil || len(r.PostForm.Get("label")) > 120 {
		http.Error(w, "invalid share options", http.StatusBadRequest)
		return "", access.ShareOptions{}, false
	}
	return strings.TrimSpace(r.PostForm.Get("label")), access.ShareOptions{
		ReporterEmail: r.PostForm.Get("reporter_email") == "yes",
		EmailExcerpts: r.PostForm.Get("email_excerpts") == "yes",
	}, true
}

func (s *Server) revokeShare(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.shares.Revoke(id, r.PathValue("share")); err != nil {
		if errors.Is(err, access.ErrInvalid) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "could not revoke share link", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/cases/"+id+"/shares", http.StatusSeeOther)
}

func (s *Server) sharedPage(w http.ResponseWriter, r *http.Request) {
	share, c, ok := s.resolveShare(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		if err := s.shares.RecordView(share, time.Now()); err != nil {
			http.Error(w, "could not record access", http.StatusInternalServerError)
			return
		}
	}
	s.render(w, "shared", projectSharedCase(c, share.Options, "/s/"+r.PathValue("token")+"/photos"))
}

func (s *Server) sharedPhoto(w http.ResponseWriter, r *http.Request) {
	_, c, ok := s.resolveShare(w, r)
	if ok {
		s.serveSharedPhoto(w, r, c.ID)
	}
}

func (s *Server) previewPhoto(w http.ResponseWriter, r *http.Request) {
	s.serveSharedPhoto(w, r, r.PathValue("id"))
}

func (s *Server) resolveShare(w http.ResponseWriter, r *http.Request) (access.Share, *cases.Case, bool) {
	privateHeaders(w)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'self'; base-uri 'none'; frame-ancestors 'none'")
	share, err := s.shares.Resolve(r.PathValue("token"), time.Now())
	if errors.Is(err, access.ErrInvalid) {
		http.NotFound(w, r)
		return share, nil, false
	}
	if err != nil {
		http.Error(w, "could not read share link", http.StatusInternalServerError)
		return share, nil, false
	}
	c, err := s.Engine.Store.Get(share.CaseID)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return share, nil, false
	}
	if err != nil {
		http.Error(w, "could not read shared case", http.StatusInternalServerError)
		return share, nil, false
	}
	return share, c, true
}

// serveSharedPhoto decodes and re-encodes the image so embedded camera metadata is never served.
func (s *Server) serveSharedPhoto(w http.ResponseWriter, r *http.Request, id string) {
	ctx := r.Context()
	select {
	case s.photoSlots <- struct{}{}:
		defer func() { <-s.photoSlots }()
	case <-ctx.Done():
		return
	}
	// Both cases can be ready if the browser disconnects as the slot opens.
	if ctx.Err() != nil {
		return
	}
	raw, _, err := s.Engine.Store.ReadPhoto(id, r.PathValue("which"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	conf, _, err := image.DecodeConfig(bytes.NewReader(raw))
	const maxPixels = 50_000_000
	if err != nil || conf.Height <= 0 || conf.Width <= 0 || conf.Width > maxPixels/conf.Height {
		http.Error(w, "photo cannot be shared", http.StatusUnprocessableEntity)
		return
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		http.Error(w, "photo cannot be shared", http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "image/jpeg")
	if r.Method == http.MethodHead {
		return
	}
	_ = jpeg.Encode(w, img, nil)
}

// projectSharedCase selects fields explicitly so private case additions stay private.
func projectSharedCase(c *cases.Case, options access.ShareOptions, photoBase string) sharedCase {
	view := sharedCase{
		Title: "Shared streetlight case · Moth", Agency: c.Agency,
		Pole: c.PoleID, Location: c.LocationText, Status: c.Status,
	}
	if c.PhotoBefore != "" {
		view.Before = photoBase + "/before"
	}
	if c.PhotoAfter != "" {
		view.After = photoBase + "/after"
	}
	if options.ReporterEmail {
		view.ReporterEmail = c.ReporterEmail
	}
	for _, e := range c.Events {
		event := shareEvent{At: e.At}
		switch e.Kind {
		case "opened":
			event.Label = "Case opened"
		case "submitted":
			event.Label = "Report filed"
		case "email":
			event.Label = agencyEventLabel(e)
			if options.EmailExcerpts {
				event.Excerpt = e.Detail
			}
		case "verdict":
			event.Label = "Follow-up photo reviewed"
			if strings.HasPrefix(e.Summary, "Re-photo looks fixed") {
				event.Label = "Verified fixed from follow-up photo"
			}
		}
		if event.Label != "" {
			view.Events = append(view.Events, event)
		}
	}
	return view
}

func agencyEventLabel(e cases.Event) string {
	switch {
	case e.Classification == mail.KindClosed, e.Summary == "Agency says the job is closed. Waiting on a new photo.",
		e.Summary == "Email classified as closed.":
		return "Agency reported closure"
	case e.Classification == mail.KindConfirmation, strings.HasPrefix(e.Summary, "Agency confirmed the report"):
		return "Agency confirmed the report"
	default:
		return "Agency email received"
	}
}
