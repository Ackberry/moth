package web

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Ackberry/moth/internal/access"
	"github.com/Ackberry/moth/internal/cases"
	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/mail"
	"github.com/Ackberry/moth/internal/routing"
	"github.com/Ackberry/moth/internal/store"
)

//go:embed templates/*.html static/*
var assets embed.FS

// Server is the HTTP UI, the AgentMail webhook, and the cron tick.
type Server struct {
	Engine        *engine.Engine
	Demo          bool
	Mocks         bool
	Inbox         string
	Verify        bool
	WebhookSecret string
	WebhookInbox  string
	TickSecret    string
	PublicURL     string
	owner         access.Owner
	shares        access.Shares
	photoSlots    chan struct{}
	tmpl          *template.Template
	static        http.Handler
}

type page struct {
	Title string
	Inbox string
	Demo  bool
	Mocks bool
	Error string
}

type homePage struct {
	page
	Cases []*cases.Case
}

type casePage struct {
	page
	Case       *cases.Case
	MapURL     string
	PacketText string
	AssistTECO bool
}

// Handler builds the routes. Call it once at startup.
func (s *Server) Handler() (http.Handler, error) {
	s.owner = access.Owner{Dir: s.Engine.Store.Dir()}
	s.shares = access.Shares{Dir: filepath.Join(s.Engine.Store.Dir(), "shares")}
	s.photoSlots = make(chan struct{}, 1)
	if s.PublicURL != "" {
		u, err := url.Parse(s.PublicURL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" ||
			u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
			(u.Scheme != "https" && !(u.Scheme == "http" && localHost(u.Hostname()))) {
			return nil, errors.New("MOTH_PUBLIC_URL must be an HTTPS origin or a loopback HTTP origin")
		}
		s.PublicURL = u.Scheme + "://" + u.Host
	}
	funcMap := template.FuncMap{
		"status":   statusLabel,
		"agency":   routing.Label,
		"when":     formatTime,
		"fallback": fallback,
		"is":       func(st cases.Status, want string) bool { return string(st) == want },
		"mul":      func(a, b float64) float64 { return a * b },
	}
	tmpl, err := template.New("").Funcs(funcMap).ParseFS(assets, "templates/*.html")
	if err != nil {
		return nil, err
	}
	s.tmpl = tmpl
	sub, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, err
	}
	s.static = http.FileServer(http.FS(sub))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.Handle("GET /static/", http.StripPrefix("/static/", s.static))
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("POST /logout", s.ownerOnly(s.logout))
	mux.HandleFunc("GET /{$}", s.ownerOnly(s.home))
	mux.HandleFunc("POST /cases", s.ownerOnly(s.create))
	mux.HandleFunc("GET /cases/{id}", s.ownerOnly(s.detail))
	mux.HandleFunc("GET /cases/{id}/teco-packet", s.ownerOnly(s.downloadTECOPacket))
	mux.HandleFunc("POST /cases/{id}/submitted", s.ownerOnly(s.submitted))
	mux.HandleFunc("POST /cases/{id}/rephoto", s.ownerOnly(s.rephoto))
	mux.HandleFunc("POST /cases/{id}/demo-mail", s.ownerOnly(s.demoMail))
	mux.HandleFunc("GET /cases/{id}/photos/{which}", s.ownerOnly(s.photo))
	mux.HandleFunc("GET /cases/{id}/shares", s.ownerOnly(s.manageShares))
	mux.HandleFunc("POST /cases/{id}/shares/preview", s.ownerOnly(s.previewShare))
	mux.HandleFunc("POST /cases/{id}/shares", s.ownerOnly(s.createShare))
	mux.HandleFunc("POST /cases/{id}/shares/{share}/revoke", s.ownerOnly(s.revokeShare))
	mux.HandleFunc("GET /cases/{id}/shares/photos/{which}", s.ownerOnly(s.previewPhoto))
	mux.HandleFunc("GET /s/{token}", s.sharedPage)
	mux.HandleFunc("GET /s/{token}/photos/{which}", s.sharedPhoto)
	mux.HandleFunc("POST /webhook/agentmail", s.webhook)
	mux.HandleFunc("POST /tick", s.tick)
	return logRequests(s.styledNotFound(mux)), nil
}

// styledNotFound swaps the mux's plain-text 404 for the HTML page. A catch-all
// route would also catch wrong-method requests, so known routes keep the mux's
// 405 with its Allow header.
func (s *Server) styledNotFound(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		probe := &notFoundProbe{ResponseWriter: w}
		mux.ServeHTTP(probe, r)
		if probe.notFound {
			s.notFound(w, r)
		}
	})
}

// notFoundProbe drops a 404 so the caller can write its own page; any other
// status, such as 405 or a redirect, passes through unchanged.
type notFoundProbe struct {
	http.ResponseWriter
	notFound bool
}

func (p *notFoundProbe) WriteHeader(code int) {
	if code == http.StatusNotFound {
		p.notFound = true
		return
	}
	p.ResponseWriter.WriteHeader(code)
}

func (p *notFoundProbe) Write(b []byte) (int, error) {
	if p.notFound {
		return len(b), nil
	}
	return p.ResponseWriter.Write(b)
}

// Mode names the running configuration for logs and /healthz.
func Mode(demo bool) string {
	if demo {
		return "demo"
	}
	return "production"
}

// healthz reports only flags, never paths or secrets, so the endpoint can stay public.
func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Status string `json:"status"`
		Mode   string `json:"mode"`
		Mock   bool   `json:"mock"`
	}{"ok", Mode(s.Demo), s.Mocks})
}

// notFound is the one 404 for unknown routes and private resources, so the page
// never hints whether a case or share exists.
func (s *Server) notFound(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusNotFound)
	s.render(w, "not-found", page{Title: "Not found · Moth"})
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	list, err := s.Engine.Store.List()
	if err != nil {
		http.Error(w, "could not read cases", http.StatusInternalServerError)
		return
	}
	s.render(w, "home", homePage{
		page:  page{Title: "Streetlight dashboard · Moth", Inbox: s.Inbox, Demo: s.Demo, Mocks: s.Mocks},
		Cases: list,
	})
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		s.failHome(w, r, "That upload could not be read.")
		return
	}
	file, _, err := r.FormFile("photo")
	if err != nil {
		s.failHome(w, r, "Choose a photo of the dark streetlight.")
		return
	}
	defer file.Close()
	photo, err := io.ReadAll(io.LimitReader(file, 8<<20+1))
	if err != nil {
		s.failHome(w, r, "Could not read the photo.")
		return
	}
	lat, lon, has := parseCoord(r.FormValue("lat"), r.FormValue("lon"))
	c, err := s.Engine.OpenCase(r.Context(), engine.OpenInput{
		Lat: lat, Lon: lon, HasCoord: has,
		PoleTag: r.FormValue("pole_tag"),
		Email:   r.FormValue("email"),
		Name:    r.FormValue("reporter_name"),
		Photo:   photo,
	})
	if err != nil {
		s.failHome(w, r, err.Error())
		return
	}
	http.Redirect(w, r, "/cases/"+c.ID, http.StatusSeeOther)
}

func (s *Server) failHome(w http.ResponseWriter, r *http.Request, msg string) {
	list, _ := s.Engine.Store.List()
	w.WriteHeader(http.StatusBadRequest)
	s.render(w, "home", homePage{
		page:  page{Title: "Streetlight dashboard · Moth", Inbox: s.Inbox, Demo: s.Demo, Mocks: s.Mocks, Error: msg},
		Cases: list,
	})
}

func (s *Server) detail(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w, r)
	if !ok {
		return
	}
	s.renderCase(w, c, "")
}

// downloadTECOPacket gives the local helper the filing packet without exporting the case.
func (s *Server) downloadTECOPacket(w http.ResponseWriter, r *http.Request) {
	c, ok := s.load(w, r)
	if !ok {
		return
	}
	if !canAssistTECO(c) {
		s.notFound(w, r)
		return
	}
	body, err := json.MarshalIndent(c.Packet, "", "  ")
	if err != nil {
		http.Error(w, "could not prepare the filing packet", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="moth-teco-%s.json"`, r.PathValue("id")))
	_, _ = w.Write(append(body, '\n'))
}

// canAssistTECO offers assisted filing for cases awaiting their initial report.
func canAssistTECO(c *cases.Case) bool {
	return c.Status == cases.StatusReady && c.Agency == routing.AgencyTECO && c.Packet.Agency == routing.AgencyTECO
}

func (s *Server) submitted(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	c, err := s.Engine.MarkSubmitted(r.Context(), r.PathValue("id"), r.FormValue("request_number"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		cur, gerr := s.Engine.Store.Get(r.PathValue("id"))
		if gerr != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		s.renderCase(w, cur, err.Error())
		return
	}
	http.Redirect(w, r, "/cases/"+c.ID, http.StatusSeeOther)
}

func (s *Server) rephoto(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		http.Error(w, "bad upload", http.StatusBadRequest)
		return
	}
	file, _, err := r.FormFile("photo")
	if err != nil {
		s.rephotoError(w, r, "Choose a follow-up photo.")
		return
	}
	defer file.Close()
	photo, err := io.ReadAll(io.LimitReader(file, 8<<20+1))
	if err != nil {
		s.rephotoError(w, r, "Could not read the photo.")
		return
	}
	c, err := s.Engine.AddRephoto(r.Context(), r.PathValue("id"), photo, r.FormValue("verdict"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		s.rephotoError(w, r, err.Error())
		return
	}
	http.Redirect(w, r, "/cases/"+c.ID, http.StatusSeeOther)
}

func (s *Server) rephotoError(w http.ResponseWriter, r *http.Request, msg string) {
	c, err := s.Engine.Store.Get(r.PathValue("id"))
	if err != nil {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusBadRequest)
	s.renderCase(w, c, msg)
}

func (s *Server) demoMail(w http.ResponseWriter, r *http.Request) {
	if !s.Demo {
		s.notFound(w, r)
		return
	}
	id, err := s.Engine.SimulateClosed(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if id == "" {
		id = r.PathValue("id")
	}
	http.Redirect(w, r, "/cases/"+id, http.StatusSeeOther)
}

func (s *Server) photo(w http.ResponseWriter, r *http.Request) {
	which := r.PathValue("which")
	raw, ctype, err := s.Engine.Store.ReadPhoto(r.PathValue("id"), which)
	if err != nil {
		s.notFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ctype)
	_, _ = w.Write(raw)
}

func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if !s.Verify || s.WebhookSecret == "" {
		http.Error(w, "webhook unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := mail.VerifySvix(
		s.WebhookSecret,
		r.Header.Get("svix-id"),
		r.Header.Get("svix-timestamp"),
		r.Header.Get("svix-signature"),
		body,
		time.Now(),
		5*time.Minute,
	); err != nil {
		http.Error(w, "signature rejected", http.StatusUnauthorized)
		return
	}
	var env struct {
		EventType string       `json:"event_type"`
		EventID   string       `json:"event_id"`
		Message   mail.Message `json:"message"`
	}
	if err := json.Unmarshal(body, &env); err != nil || env.EventType == "" {
		http.Error(w, "invalid webhook event", http.StatusBadRequest)
		return
	}
	if env.EventType != "message.received" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	msg := env.Message
	// A signed event can still belong to a different inbox if the webhook was scoped too broadly.
	if s.WebhookInbox != "" && msg.InboxID != s.WebhookInbox {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if strings.TrimSpace(msg.ID) == "" {
		http.Error(w, "missing message ID", http.StatusBadRequest)
		return
	}
	if _, err := s.Engine.Ingest(r.Context(), engine.Inbound{
		Key:           msg.ID,
		LegacyEventID: env.EventID,
		From:          msg.From,
		Subject:       msg.Subject,
		Body:          msg.Body(),
		When:          msg.Timestamp,
	}); err != nil {
		log.Printf("webhook ingest: %v", err)
		http.Error(w, "could not store the message", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) tick(w http.ResponseWriter, r *http.Request) {
	if s.TickSecret == "" {
		http.Error(w, "tick unavailable", http.StatusServiceUnavailable)
		return
	}
	if !bearerOK(r, s.TickSecret) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	res, err := s.Engine.Tick(r.Context())
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		// Keep provider and store errors out of the response consumed by Actions.
		w.WriteHeader(http.StatusInternalServerError)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(res)
}

func (s *Server) load(w http.ResponseWriter, r *http.Request) (*cases.Case, bool) {
	c, err := s.Engine.Store.Get(r.PathValue("id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.notFound(w, r)
			return nil, false
		}
		http.Error(w, "could not read the case", http.StatusInternalServerError)
		return nil, false
	}
	return c, true
}

func (s *Server) renderCase(w http.ResponseWriter, c *cases.Case, msg string) {
	s.render(w, "case", casePage{
		page:       page{Title: c.ID + " · Moth", Inbox: s.Inbox, Demo: s.Demo, Mocks: s.Mocks, Error: msg},
		Case:       c,
		MapURL:     fmt.Sprintf("https://www.openstreetmap.org/?mlat=%f&mlon=%f#map=18/%f/%f", c.Lat, c.Lon, c.Lat, c.Lon),
		PacketText: c.Packet.Text(),
		AssistTECO: canAssistTECO(c),
	})
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("template %s: %v", name, err)
	}
}

func parseCoord(latS, lonS string) (lat, lon float64, ok bool) {
	latS, lonS = strings.TrimSpace(latS), strings.TrimSpace(lonS)
	if latS == "" || lonS == "" {
		return 0, 0, false
	}
	var err error
	lat, err = strconv.ParseFloat(latS, 64)
	if err != nil {
		return 0, 0, false
	}
	lon, err = strconv.ParseFloat(lonS, 64)
	if err != nil {
		return 0, 0, false
	}
	return lat, lon, true
}

func bearerOK(r *http.Request, secret string) bool {
	got := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if strings.HasPrefix(got, prefix) && subtleConstant(got[len(prefix):], secret) {
		return true
	}
	return subtleConstant(r.Header.Get("X-Moth-Tick-Secret"), secret)
}

func subtleConstant(got, want string) bool {
	if len(got) != len(want) {
		return false
	}
	var v byte
	for i := 0; i < len(got); i++ {
		v |= got[i] ^ want[i]
	}
	return v == 0
}

func statusLabel(s cases.Status) string {
	switch s {
	case cases.StatusReady:
		return "Packet ready"
	case cases.StatusSubmitted:
		return "Submitted"
	case cases.StatusConfirmed:
		return "Confirmed"
	case cases.StatusInProgress:
		return "In progress"
	case cases.StatusAwaitingPhoto:
		return "Awaiting re-photo"
	case cases.StatusFixed:
		return "Fixed"
	case cases.StatusNotFixed:
		return "Not fixed"
	default:
		return string(s)
	}
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(eastern).Format("Jan 2, 3:04 PM MST")
}

func fallback(value, empty string) string {
	if strings.TrimSpace(value) == "" {
		return empty
	}
	return value
}

var eastern = func() *time.Location {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		return time.FixedZone("ET", -5*3600)
	}
	return loc
}()

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ww := &codeWriter{ResponseWriter: w, code: 200}
		next.ServeHTTP(ww, r)
		// Request paths can carry share credentials, including in paths normalized by the mux.
		log.Printf("%s %d", r.Method, ww.code)
	})
}

type codeWriter struct {
	http.ResponseWriter
	code int
}

func (c *codeWriter) WriteHeader(status int) {
	c.code = status
	c.ResponseWriter.WriteHeader(status)
}
