package access

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const shareLifetime = 14 * 24 * time.Hour

// ShareOptions are the sensitive fields the owner explicitly elects to disclose.
type ShareOptions struct {
	ReporterEmail bool
	EmailExcerpts bool
}

// Share grants read-only access to one case.
type Share struct {
	ID      string
	CaseID  string
	Label   string
	Expires time.Time
	Revoked bool
	Options ShareOptions
}

// Shares persists case grants and successful page-view timestamps.
type Shares struct {
	Dir string
}

// Create returns the bearer token once and persists its digest as the grant ID.
func (s Shares) Create(caseID, label string, options ShareOptions, now time.Time) (Share, string, error) {
	token, err := newToken()
	if err != nil {
		return Share{}, "", err
	}
	share := Share{
		ID: digest(token), CaseID: caseID, Label: label,
		Expires: now.Add(shareLifetime), Options: options,
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return Share{}, "", err
	}
	if err := saveJSON(s.Dir, share.ID+".json", share); err != nil {
		return Share{}, "", err
	}
	return share, token, nil
}

// Resolve checks the token's expiry and revocation on each request.
func (s Shares) Resolve(token string, now time.Time) (Share, error) {
	share, err := s.load(digest(token))
	if err != nil {
		return Share{}, err
	}
	if share.Revoked || !now.Before(share.Expires) {
		return Share{}, ErrInvalid
	}
	return share, nil
}

// List returns grants for the owner to manage, ordered by newest first.
func (s Shares) List(caseID string) ([]Share, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var shares []Share
	for _, entry := range entries {
		name := entry.Name()
		id := name[:len(name)-len(filepath.Ext(name))]
		if filepath.Ext(name) != ".json" || !validDigest(id) {
			continue
		}
		share, err := s.load(id)
		if err != nil {
			return nil, err
		}
		if share.CaseID == caseID {
			shares = append(shares, share)
		}
	}
	sort.Slice(shares, func(i, j int) bool { return shares[i].Expires.After(shares[j].Expires) })
	return shares, nil
}

// Revoke disables the grant for both its page and its photo routes.
func (s Shares) Revoke(caseID, id string) error {
	share, err := s.load(id)
	if err != nil {
		return err
	}
	if share.CaseID != caseID {
		return ErrInvalid
	}
	share.Revoked = true
	return saveJSON(s.Dir, share.ID+".json", share)
}

// RecordView appends a UTC timestamp without recording the visitor or token.
func (s Shares) RecordView(share Share, now time.Time) error {
	f, err := os.OpenFile(filepath.Join(s.Dir, share.ID+".views"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := fmt.Fprintln(f, now.UTC().Format(time.RFC3339Nano))
	return errors.Join(writeErr, f.Close())
}

func (s Shares) load(id string) (Share, error) {
	if !validDigest(id) {
		return Share{}, ErrInvalid
	}
	raw, err := os.ReadFile(filepath.Join(s.Dir, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return Share{}, ErrInvalid
	}
	if err != nil {
		return Share{}, err
	}
	var share Share
	if err := json.Unmarshal(raw, &share); err != nil {
		return Share{}, err
	}
	if share.ID != id {
		return Share{}, ErrInvalid
	}
	return share, nil
}

func validDigest(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, ch := range id {
		if !(ch >= '0' && ch <= '9') && !(ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}
