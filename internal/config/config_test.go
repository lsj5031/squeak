package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseUIDs(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []int64
	}{
		{"empty", "", nil},
		{"one", "42", []int64{42}},
		{"spaces", " 1 , 2 ,3 ", []int64{1, 2, 3}},
		{"empty entries", "1,,2", []int64{1, 2}},
		{"trailing comma", "1,2,", []int64{1, 2}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseUIDs(tc.raw)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestParseUIDsRejectsText(t *testing.T) {
	if _, err := ParseUIDs("1,leo"); err == nil {
		t.Fatal("want an error for a name that is not a user ID")
	}
}

func TestLoadRejectsAMalformedWhisperURL(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TELEGRAM_TOKEN", "123:abc")
	t.Setenv("ALLOWED_UIDS", "1")
	t.Setenv("TRANSCRIBE_ENGINE", "api")
	t.Setenv("WHISPER_URL", "localhost:18000")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "WHISPER_URL") {
		t.Fatalf("got %v, want a WHISPER_URL error", err)
	}
}

func TestLoadRejectsAMissingToken(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TELEGRAM_TOKEN", "")
	t.Setenv("ALLOWED_UIDS", "1")
	t.Setenv("TRANSCRIBE_ENGINE", "api")
	t.Setenv("WHISPER_URL", "http://localhost:18000/v1")

	if _, err := Load(); err == nil {
		t.Fatal("want an error when TELEGRAM_TOKEN is empty")
	}
}

func TestLoadKeepsSettingsOutOfTheWorkingDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TELEGRAM_TOKEN", "123:abc")
	t.Setenv("ALLOWED_UIDS", "1")
	t.Setenv("SETTINGS_FILE", "")
	t.Setenv("TRANSCRIBE_ENGINE", "api")
	t.Setenv("WHISPER_URL", "http://localhost:18000/v1")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if !filepath.IsAbs(cfg.SettingsFile) {
		t.Fatalf("settings path %q is not absolute", cfg.SettingsFile)
	}
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(cfg.SettingsFile, here) {
		t.Fatalf("settings path %q points into the working directory", cfg.SettingsFile)
	}
}

func TestLoadKeepsAnExplicitSettingsFile(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TELEGRAM_TOKEN", "123:abc")
	t.Setenv("ALLOWED_UIDS", "1")
	t.Setenv("SETTINGS_FILE", "data/users.json")
	t.Setenv("TRANSCRIBE_ENGINE", "api")
	t.Setenv("WHISPER_URL", "http://localhost:18000/v1")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.SettingsFile != "data/users.json" {
		t.Fatalf("settings file = %q", cfg.SettingsFile)
	}
}

func TestLoadKeepsAnEmptyAPIKeyEmpty(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TELEGRAM_TOKEN", "123:abc")
	t.Setenv("ALLOWED_UIDS", "1")
	t.Setenv("WHISPER_API_KEY", "")
	t.Setenv("TRANSCRIBE_ENGINE", "api")
	t.Setenv("WHISPER_URL", "http://localhost:18000/v1")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.WhisperAPIKey != "" {
		t.Fatalf("api key = %q, want empty so no header is sent", cfg.WhisperAPIKey)
	}
}

// hexProgram writes a small executable file and returns its path.
func hexProgram(t *testing.T, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hex")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPickEngine(t *testing.T) {
	hexBin := hexProgram(t, 0o755)
	notExecutable := hexProgram(t, 0o600)

	cases := []struct {
		name      string
		requested string
		whisper   string
		hexBin    string
		want      string
		wantBin   string
		wantErr   bool
	}{
		{"api configured", "api", "http://localhost:18000/v1", "", "api", "", false},
		{"hex configured", "hex", "", hexBin, "hex", hexBin, false},
		{"missing TRANSCRIBE_ENGINE", "", "http://localhost:18000/v1", hexBin, "", "", true},
		{"unknown value", "deepgram", "http://localhost:18000/v1", hexBin, "", "", true},
		{"hex without HEX_BIN", "hex", "", "", "", "", true},
		{"hex with a path that does not exist", "hex", "", "/no/such/hex", "", "", true},
		{"hex with a file that is not executable", "hex", "", notExecutable, "", "", true},
		{"hex with a directory", "hex", "", t.TempDir(), "", "", true},
		{"api without WHISPER_URL", "api", "", "", "", "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name, bin, err := pickEngine(tc.requested, tc.whisper, tc.hexBin)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("got %q, want an error", name)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if name != tc.want || bin != tc.wantBin {
				t.Fatalf("got %q %q, want %q %q", name, bin, tc.want, tc.wantBin)
			}
		})
	}
}

func TestPickEngineRejectsAMissingEngineAndNamesBothValues(t *testing.T) {
	_, _, err := pickEngine("", "http://localhost:18000/v1", "")
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"TRANSCRIBE_ENGINE", `"api"`, `"hex"`} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to name %s", err, want)
		}
	}
}

func TestLoadRejectsAMissingEngine(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TELEGRAM_TOKEN", "123:abc")
	t.Setenv("ALLOWED_UIDS", "1")
	t.Setenv("TRANSCRIBE_ENGINE", "")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "TRANSCRIBE_ENGINE") {
		t.Fatalf("got %v, want a TRANSCRIBE_ENGINE error", err)
	}
}

func TestLoadRejectsAnUnknownEngine(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TELEGRAM_TOKEN", "123:abc")
	t.Setenv("ALLOWED_UIDS", "1")
	t.Setenv("TRANSCRIBE_ENGINE", "deepgram")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "TRANSCRIBE_ENGINE") {
		t.Fatalf("got %v, want a TRANSCRIBE_ENGINE error", err)
	}
	for _, want := range []string{"api", "hex"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to name %s", err, want)
		}
	}
}

func TestLoadAcceptsHexInAnyCase(t *testing.T) {
	hexBin := hexProgram(t, 0o755)
	t.Chdir(t.TempDir())
	t.Setenv("TELEGRAM_TOKEN", "123:abc")
	t.Setenv("ALLOWED_UIDS", "1")
	t.Setenv("TRANSCRIBE_ENGINE", " HeX ")
	t.Setenv("HEX_BIN", hexBin)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Engine != EngineHex || cfg.HexBin != hexBin {
		t.Fatalf("engine = %q, hex bin = %q", cfg.Engine, cfg.HexBin)
	}
}

func TestLoadRejectsHexWithoutHEXBin(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TELEGRAM_TOKEN", "123:abc")
	t.Setenv("ALLOWED_UIDS", "1")
	t.Setenv("TRANSCRIBE_ENGINE", "hex")
	t.Setenv("HEX_BIN", "")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "HEX_BIN") {
		t.Fatalf("got %v, want a HEX_BIN error", err)
	}
}

func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, ".env")
	content := strings.Join([]string{
		"# a comment",
		`SQUEAK_TEST_QUOTED="a value  with spaces"`,
		`SQUEAK_TEST_HASH=pass#word # trailing comment`,
		`SQUEAK_TEST_SINGLE='x # y'`,
		`SQUEAK_TEST_PLAIN=plain`,
		``,
	}, "\n")
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{
		"SQUEAK_TEST_QUOTED", "SQUEAK_TEST_HASH", "SQUEAK_TEST_SINGLE", "SQUEAK_TEST_PLAIN",
	} {
		if _, exists := os.LookupEnv(key); exists {
			t.Fatalf("%s is already set in this shell", key)
		}
		defer os.Unsetenv(key)
	}

	loadDotEnv(file)

	cases := map[string]string{
		"SQUEAK_TEST_QUOTED": "a value  with spaces",
		"SQUEAK_TEST_HASH":   "pass#word",
		"SQUEAK_TEST_SINGLE": "x # y",
		"SQUEAK_TEST_PLAIN":  "plain",
	}
	for key, want := range cases {
		if got := os.Getenv(key); got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
}
