package settings

import (
	"os"
	"path/filepath"
	"sync"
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

func TestStoreStartsWithAnEmptyMapWhenTheFileIsCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "user_settings.json")
	if err := os.WriteFile(path, []byte(`{"7": {"model": `), 0o644); err != nil {
		t.Fatal(err)
	}

	store, err := New(path)
	if err != nil {
		t.Fatalf("a corrupt file must not stop the bot: %v", err)
	}
	if got := store.Get(7).Model; got != DefaultModel {
		t.Fatalf("model = %q, want the default", got)
	}

	if err := store.SetModel(7, "Systran/faster-whisper-tiny"); err != nil {
		t.Fatalf("set model: %v", err)
	}
	reopened, err := New(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got := reopened.Get(7).Model; got != "Systran/faster-whisper-tiny" {
		t.Fatalf("model = %q after the repair", got)
	}
}

func TestStoreKeepsEveryUpdateUnderConcurrentWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "user_settings.json")
	store, err := New(path)
	if err != nil {
		t.Fatalf("new: %v", err)
	}

	const users = 20
	var wg sync.WaitGroup
	for i := 0; i < users; i++ {
		wg.Add(1)
		go func(uid int64) {
			defer wg.Done()
			if err := store.SetModel(uid, "model"); err != nil {
				t.Errorf("set model: %v", err)
			}
		}(int64(i + 1))
	}
	wg.Wait()

	reopened, err := New(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	for i := 1; i <= users; i++ {
		if got := reopened.Get(int64(i)).Model; got != "model" {
			t.Fatalf("user %d lost the update: model = %q", i, got)
		}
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
