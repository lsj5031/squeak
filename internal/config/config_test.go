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

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.WhisperAPIKey != "" {
		t.Fatalf("api key = %q, want empty so no header is sent", cfg.WhisperAPIKey)
	}
}

func TestPickEngine(t *testing.T) {
	found := func(string) (string, error) { return "/usr/bin/hex", nil }
	missing := func(string) (string, error) { return "", os.ErrNotExist }

	cases := []struct {
		name      string
		requested string
		whisper   bool
		hexBin    string
		lookPath  func(string) (string, error)
		want      string
		wantBin   string
		wantErr   bool
	}{
		{"auto with a URL", "auto", true, "", found, "api", "", false},
		{"auto with hex", "auto", false, "", found, "hex", "/usr/bin/hex", false},
		{"auto with both", "auto", true, "", found, "api", "", false},
		{"auto with neither", "auto", false, "", missing, "", "", true},
		{"api asked for", "api", false, "", missing, "api", "", false},
		{"hex asked for", "hex", false, "", found, "hex", "/usr/bin/hex", false},
		{"hex asked for without the program", "hex", false, "", missing, "", "", true},
		{"unknown value", "deepgram", false, "", found, "", "", true},
		{"explicit HEX_BIN", "auto", false, "/opt/hex", found, "hex", "/usr/bin/hex", false},
		{"missing HEX_BIN", "hex", false, "/opt/hex", missing, "", "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name, bin, reason, err := pickEngine(tc.requested, tc.whisper, tc.hexBin, tc.lookPath)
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
			if reason == "" {
				t.Fatal("no reason was given for the choice")
			}
		})
	}
}

func TestPickEngineNamesTheOptionsWhenNothingIsAvailable(t *testing.T) {
	_, _, _, err := pickEngine("auto", false, "", func(string) (string, error) { return "", os.ErrNotExist })
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"WHISPER_URL", "hex", "HEX_BIN"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to name %s", err, want)
		}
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
