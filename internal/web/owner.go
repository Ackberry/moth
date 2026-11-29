package web

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Ackberry/moth/internal/access"
)

const ownerCookie = "moth_owner"

// ownerOnly applies the same gate to every private case route.
func (s *Server) ownerOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		privateHeaders(w)
		session, err := r.Cookie(ownerCookie)
		if err != nil || !s.owner.Valid(session.Value, time.Now()) {
			if r.URL.Path == "/" {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
				return
			}
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost && !s.sameOrigin(r) {
			http.Error(w, "origin rejected", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func (s *Server) loginPage(w http.ResponseWriter, _ *http.Request) {
	ownerHeaders(w)
	s.render(w, "login", page{Title: "Owner sign-in · Moth"})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	ownerHeaders(w)
	w.Header().Add("Vary", "Accept")
	if !s.sameOrigin(r) {
		http.Error(w, "origin rejected", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	code := strings.TrimSpace(r.PostForm.Get("invite"))
	inPlace := r.Header.Get("Accept") == "text/plain"
	token, err := s.owner.Redeem(code, time.Now())
	if errors.Is(err, access.ErrInvalid) {
		const message = "This invitation is invalid or expired."
		if inPlace {
			http.Error(w, message, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		s.render(w, "login", page{Title: "Owner sign-in · Moth", Error: message})
		return
	}
	if err != nil {
		http.Error(w, "could not sign in", http.StatusInternalServerError)
		return
	}
	s.setOwnerCookie(w, r, token, int(access.SessionLifetime.Seconds()))
	if inPlace {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	session, _ := r.Cookie(ownerCookie)
	if err := s.owner.SignOut(session.Value); err != nil {
		http.Error(w, "could not sign out", http.StatusInternalServerError)
		return
	}
	s.setOwnerCookie(w, r, "", -1)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) setOwnerCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: ownerCookie, Value: value, Path: "/", MaxAge: maxAge,
		Secure: strings.HasPrefix(s.origin(r), "https://"), HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

// origin lets local development use HTTP only on an explicit loopback host.
func (s *Server) origin(r *http.Request) string {
	if s.PublicURL != "" {
		return s.PublicURL
	}
	scheme := "https"
	host := (&url.URL{Host: r.Host}).Hostname()
	if r.TLS == nil && localHost(host) {
		scheme = "http"
	}
	return scheme + "://" + r.Host
}

func localHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func (s *Server) sameOrigin(r *http.Request) bool {
	return r.Header.Get("Origin") == s.origin(r)
}

// ownerHeaders keeps the Origin on same-origin form posts and suppresses referrers to other sites.
func ownerHeaders(w http.ResponseWriter) {
	privateHeaders(w)
	w.Header().Set("Referrer-Policy", "same-origin")
}

func privateHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
}
