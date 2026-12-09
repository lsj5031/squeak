// Package settings keeps per-user preferences in a JSON file.
package settings

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
)

// DefaultModel is used when the user has not picked a model yet.
const DefaultModel = "zai-org/GLM-ASR-Nano-2512"

// Prefs is what one user chose. An empty Language means auto-detect.
type Prefs struct {
	Model    string `json:"model"`
	Language string `json:"language,omitempty"`
}

// Store holds the settings of every user, keyed by Telegram user ID.
type Store struct {
	path  string
	mu    sync.Mutex
	users map[string]Prefs
}

// New loads the settings file. A missing file is not an error.
func New(path string) (*Store, error) {
	s := &Store{path: path, users: map[string]Prefs{}}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, fmt.Errorf("read settings: %w", err)
	}
	if len(data) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(data, &s.users); err != nil {
		// A broken file must not stop the bot.
		slog.Warn("settings file is not readable JSON, starting empty", "path", path, "error", err)
		s.users = map[string]Prefs{}
	}
	if s.users == nil {
		s.users = map[string]Prefs{}
	}
	return s, nil
}

// Get returns the preferences of one user, with the default model filled in.
func (s *Store) Get(uid int64) Prefs {
	s.mu.Lock()
	defer s.mu.Unlock()

	prefs := s.users[key(uid)]
	if prefs.Model == "" {
		prefs.Model = DefaultModel
	}
	return prefs
}

// SetModel saves the model of one user and writes the file.
func (s *Store) SetModel(uid int64, model string) error {
	return s.update(uid, func(p *Prefs) { p.Model = model })
}

// SetLanguage saves the language of one user. An empty code means auto.
func (s *Store) SetLanguage(uid int64, code string) error {
	return s.update(uid, func(p *Prefs) { p.Language = code })
}

func (s *Store) update(uid int64, change func(*Prefs)) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	k := key(uid)
	prefs := s.users[k]
	if prefs.Model == "" {
		prefs.Model = DefaultModel
	}
	change(&prefs)
	s.users[k] = prefs

	return s.save()
}

// save writes the file. Callers hold the lock.
func (s *Store) save() error {
	data, err := json.MarshalIndent(s.users, "", "  ")
	if err != nil {
		return fmt.Errorf("encode settings: %w", err)
	}
	data = append(data, '\n')

	if dir := filepath.Dir(s.path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create settings directory: %w", err)
		}
	}

	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".settings-*")
	if err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write settings: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	if err := os.Rename(name, s.path); err != nil {
		return fmt.Errorf("replace settings: %w", err)
	}
	return nil
}

func key(uid int64) string {
	return fmt.Sprintf("%d", uid)
}
