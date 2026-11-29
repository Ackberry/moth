// Package access persists the owner's invitations and browser sessions.
package access

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// SessionLifetime is the maximum age of an owner session.
const SessionLifetime = 30 * 24 * time.Hour

// ErrInvalid means the credential is unknown, expired, or revoked.
var ErrInvalid = errors.New("invalid or expired credential")

// Owner manages credentials for Moth's single owner.
type Owner struct {
	Dir string
}

type ownerState struct {
	Invites  map[string]time.Time
	Sessions map[string]time.Time
}

// Invite issues a single-use code valid for seven days.
func (a Owner) Invite(now time.Time) (string, error) {
	token, err := newToken()
	if err != nil {
		return "", err
	}
	err = a.update(func(s *ownerState) error {
		prune(s.Invites, now)
		s.Invites[digest(token)] = now.Add(7 * 24 * time.Hour)
		return nil
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// Redeem consumes an invite and creates its session in the same atomic write.
func (a Owner) Redeem(code string, now time.Time) (string, error) {
	token, err := newToken()
	if err != nil {
		return "", err
	}
	err = a.update(func(s *ownerState) error {
		key := digest(code)
		if !now.Before(s.Invites[key]) {
			return ErrInvalid
		}
		delete(s.Invites, key)
		prune(s.Sessions, now)
		s.Sessions[digest(token)] = now.Add(SessionLifetime)
		return nil
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// Valid checks that a session still exists and has not expired.
func (a Owner) Valid(token string, now time.Time) bool {
	s, err := a.load()
	return err == nil && now.Before(s.Sessions[digest(token)])
}

// SignOut revokes a browser session.
func (a Owner) SignOut(token string) error {
	return a.update(func(s *ownerState) error {
		delete(s.Sessions, digest(token))
		return nil
	})
}

// RevokeAll invalidates every issued code and session.
func (a Owner) RevokeAll() error {
	return a.update(func(s *ownerState) error {
		clear(s.Invites)
		clear(s.Sessions)
		return nil
	})
}

// update locks across the server and CLI and replaces the state atomically.
func (a Owner) update(change func(*ownerState) error) error {
	lock, err := os.OpenFile(filepath.Join(a.Dir, "owner.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	state, err := a.load()
	if err != nil {
		return err
	}
	if err := change(&state); err != nil {
		return err
	}
	return saveJSON(a.Dir, "owner.json", state)
}

func (a Owner) load() (ownerState, error) {
	s := ownerState{Invites: make(map[string]time.Time), Sessions: make(map[string]time.Time)}
	raw, err := os.ReadFile(filepath.Join(a.Dir, "owner.json"))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(raw, &s)
	return s, err
}

func prune(entries map[string]time.Time, now time.Time) {
	for key, expiry := range entries {
		if !now.Before(expiry) {
			delete(entries, key)
		}
	}
}

func newToken() (string, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(secret[:]), nil
}

func digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// saveJSON replaces a state file without making credentials readable to other users.
func saveJSON(dir, name string, v any) error {
	f, err := os.CreateTemp(dir, ".access-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(v); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}
