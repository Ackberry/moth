package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/Ackberry/moth/internal/cases"
)

// ErrNotFound is returned when a case id does not exist.
var ErrNotFound = errors.New("case not found")

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{2,48}$`)

// Store keeps one JSON file per case under dir/cases, and photos under dir/photos.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open creates the data directory layout.
func Open(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("data dir is empty")
	}
	for _, sub := range []string{dir, filepath.Join(dir, "cases"), filepath.Join(dir, "photos")} {
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return nil, err
		}
	}
	return &Store{dir: dir}, nil
}

// Dir is the root data directory.
func (s *Store) Dir() string { return s.dir }

func (s *Store) path(id string) (string, error) {
	if !idPattern.MatchString(id) {
		return "", errors.New("invalid case id")
	}
	return filepath.Join(s.dir, "cases", id+".json"), nil
}

// Put creates or replaces a case.
func (s *Store) Put(c *cases.Case) error {
	if c == nil {
		return errors.New("nil case")
	}
	p, err := s.path(c.ID)
	if err != nil {
		return err
	}
	return s.writeJSON(p, c)
}

// writeJSON keeps the last readable version if a write fails or the service restarts.
func (s *Store) writeJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Get loads one case.
func (s *Store) Get(id string) (*cases.Case, error) {
	p, err := s.path(id)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var c cases.Case
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// List returns every case, newest first.
func (s *Store) List() ([]*cases.Case, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(filepath.Join(s.dir, "cases"))
	if err != nil {
		return nil, err
	}
	out := make([]*cases.Case, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.dir, "cases", e.Name()))
		if err != nil {
			return nil, err
		}
		var c cases.Case
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, err
		}
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

// WritePhoto stores bytes for "before" or "after" and returns the path relative to the data dir.
func (s *Store) WritePhoto(id, which, ext string, data []byte) (string, error) {
	if which != "before" && which != "after" {
		return "", errors.New("photo slot must be before or after")
	}
	if _, err := s.path(id); err != nil {
		return "", err
	}
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp":
	default:
		return "", errors.New("unsupported photo type")
	}
	dir := filepath.Join(s.dir, "photos", id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for _, old := range []string{".jpg", ".jpeg", ".png", ".webp"} {
		_ = os.Remove(filepath.Join(dir, which+old))
	}
	name := which + ext
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		return "", err
	}
	return filepath.ToSlash(filepath.Join("photos", id, name)), nil
}

// ReadPhoto returns the photo bytes and a content type.
func (s *Store) ReadPhoto(id, which string) ([]byte, string, error) {
	if which != "before" && which != "after" {
		return nil, "", errors.New("photo slot must be before or after")
	}
	if _, err := s.path(id); err != nil {
		return nil, "", err
	}
	dir := filepath.Join(s.dir, "photos", id)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
		raw, err := os.ReadFile(filepath.Join(dir, which+ext))
		if err == nil {
			return raw, contentType(ext), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, "", err
		}
	}
	return nil, "", ErrNotFound
}

func contentType(ext string) string {
	switch ext {
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return "image/jpeg"
	}
}

// LoadState reads a small JSON blob such as the tick cursor.
func (s *Store) LoadState(name string, dest any) error {
	if strings.Contains(name, "/") || strings.Contains(name, "..") {
		return errors.New("invalid state name")
	}
	raw, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dest)
}

// SaveState writes a small JSON blob.
func (s *Store) SaveState(name string, v any) error {
	if strings.Contains(name, "/") || strings.Contains(name, "..") {
		return errors.New("invalid state name")
	}
	return s.writeJSON(filepath.Join(s.dir, name), v)
}
