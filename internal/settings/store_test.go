package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStorePersistsPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "user_settings.json")

	store, err := New(path)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if got := store.Get(42).Model; got != DefaultModel {
		t.Fatalf("default model = %q, want %q", got, DefaultModel)
	}
	if got := store.Get(42).Language; got != "" {
		t.Fatalf("default language = %q, want auto", got)
	}

	if err := store.SetModel(42, "Systran/faster-whisper-small"); err != nil {
		t.Fatalf("set model: %v", err)
	}
	if err := store.SetLanguage(42, "de"); err != nil {
		t.Fatalf("set language: %v", err)
	}

	reopened, err := New(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	prefs := reopened.Get(42)
	if prefs.Model != "Systran/faster-whisper-small" {
		t.Fatalf("model = %q", prefs.Model)
	}
	if prefs.Language != "de" {
		t.Fatalf("language = %q", prefs.Language)
	}
	if other := reopened.Get(7); other.Model != DefaultModel || other.Language != "" {
		t.Fatalf("user 7 picked up user 42 settings: %+v", other)
	}
}

func TestStoreReadsFileFromThePythonBot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "user_settings.json")
	old := `{"7": {"model": "Systran/faster-whisper-tiny"}}`
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}

	store, err := New(path)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	prefs := store.Get(7)
	if prefs.Model != "Systran/faster-whisper-tiny" {
		t.Fatalf("model = %q", prefs.Model)
	}
	if prefs.Language != "" {
		t.Fatalf("language = %q, want auto", prefs.Language)
	}
}

func TestStoreStartsWithoutFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "user_settings.json")
	store, err := New(path)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if err := store.SetModel(1, "m"); err != nil {
		t.Fatalf("set model: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("settings file was not created: %v", err)
	}
}
