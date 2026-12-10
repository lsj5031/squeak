package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testToken has the shape of a real bot token.
var testToken = "123456789:" + strings.Repeat("A", 35)

// setAPIEnv sets every variable a run needs, with the api engine, so a test
// starts from a known state.
func setAPIEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TELEGRAM_TOKEN", testToken)
	t.Setenv("ALLOWED_UIDS", "42")
	t.Setenv("TRANSCRIBE_ENGINE", "api")
	t.Setenv("WHISPER_URL", "http://localhost:18000/v1")
	t.Setenv("HEX_BIN", "")
	t.Setenv("TELEGRAM_API_URL", "")
	t.Setenv("SETTINGS_FILE", "")
	t.Setenv("MAX_FILE_SIZE", "")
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

func TestParseUIDs(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []int64
	}{
		{"one", "42", []int64{42}},
		{"spaces", " 1 , 2 ,3 ", []int64{1, 2, 3}},
		{"two", "1,2", []int64{1, 2}},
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

func TestParseUIDsRejectsBadEntries(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"empty value", ""},
		{"empty entry", "1,,2"},
		{"trailing comma", "1,2,"},
		{"text", "1,leo"},
		{"zero", "0"},
		{"negative", "-5"},
		{"spaces only", "  "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseUIDs(tc.raw); err == nil {
				t.Fatalf("ParseUIDs(%q) gave no error", tc.raw)
			}
		})
	}
}

func TestLoadAcceptsTheAPIEngine(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if cfg.Engine != EngineAPI || cfg.HexBin != "" {
		t.Fatalf("engine = %q, hex bin = %q", cfg.Engine, cfg.HexBin)
	}
	if cfg.WhisperURL != "http://localhost:18000/v1" {
		t.Fatalf("whisper url = %q", cfg.WhisperURL)
	}
	if len(cfg.AllowedUIDs) != 1 || cfg.AllowedUIDs[0] != 42 {
		t.Fatalf("uids = %v", cfg.AllowedUIDs)
	}
}

func TestLoadAcceptsTheHexEngineInAnyCase(t *testing.T) {
	hexBin := hexProgram(t, 0o755)
	t.Chdir(t.TempDir())
	setAPIEnv(t)
	t.Setenv("TRANSCRIBE_ENGINE", " HeX ")
	t.Setenv("WHISPER_URL", "")
	t.Setenv("HEX_BIN", hexBin)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Engine != EngineHex || cfg.HexBin != hexBin {
		t.Fatalf("engine = %q, hex bin = %q", cfg.Engine, cfg.HexBin)
	}
	if cfg.WhisperURL != "" {
		t.Fatalf("whisper url = %q, want no default", cfg.WhisperURL)
	}
}

func TestLoadReportsEveryMissingSetting(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, key := range []string{
		"TELEGRAM_TOKEN", "ALLOWED_UIDS", "TRANSCRIBE_ENGINE", "WHISPER_URL",
		"HEX_BIN", "TELEGRAM_API_URL", "SETTINGS_FILE",
	} {
		t.Setenv(key, "")
	}

	_, err := Load()
	if err == nil {
		t.Fatal("want an error")
	}

	want := `fix these settings before starting: TELEGRAM_TOKEN is required; ` +
		`ALLOWED_UIDS is required (comma-separated user IDs); ` +
		`TRANSCRIBE_ENGINE is required: set it to "api" or "hex"`
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
}

func TestLoadReportsEveryBadSettingAtOnce(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TELEGRAM_TOKEN", "123:abc")
	t.Setenv("ALLOWED_UIDS", "1,leo")
	t.Setenv("TRANSCRIBE_ENGINE", "deepgram")
	t.Setenv("WHISPER_URL", "localhost:18000")
	t.Setenv("HEX_BIN", "")
	t.Setenv("TELEGRAM_API_URL", "localhost:8081")
	t.Setenv("SETTINGS_FILE", "data/users.json")

	_, err := Load()
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{
		"TELEGRAM_TOKEN", "ALLOWED_UIDS", "TRANSCRIBE_ENGINE",
		"WHISPER_URL", "TELEGRAM_API_URL", "SETTINGS_FILE",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to name %s", err, want)
		}
	}
}

func TestLoadRejectsAMalformedToken(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)
	t.Setenv("TELEGRAM_TOKEN", "123:abc")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "TELEGRAM_TOKEN") {
		t.Fatalf("got %v, want a TELEGRAM_TOKEN error", err)
	}
}

func TestLoadRejectsAMissingToken(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)
	t.Setenv("TELEGRAM_TOKEN", "   ")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "TELEGRAM_TOKEN is required") {
		t.Fatalf("got %v, want a TELEGRAM_TOKEN error", err)
	}
}

func TestLoadRejectsJunkUIDs(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)
	t.Setenv("ALLOWED_UIDS", "1,leo")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "ALLOWED_UIDS") {
		t.Fatalf("got %v, want an ALLOWED_UIDS error", err)
	}
}

func TestLoadRejectsAnUnknownEngine(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)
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

func TestLoadRejectsHexWithoutHEXBin(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)
	t.Setenv("TRANSCRIBE_ENGINE", "hex")
	t.Setenv("WHISPER_URL", "")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "HEX_BIN") {
		t.Fatalf("got %v, want a HEX_BIN error", err)
	}
}

func TestLoadRejectsAMissingHexProgram(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)
	t.Setenv("TRANSCRIBE_ENGINE", "hex")
	t.Setenv("WHISPER_URL", "")
	t.Setenv("HEX_BIN", filepath.Join(t.TempDir(), "no-hex"))

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("got %v, want a HEX_BIN error", err)
	}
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

func TestLoadRejectsAMalformedWhisperURL(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)
	t.Setenv("WHISPER_URL", "localhost:18000")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "WHISPER_URL") {
		t.Fatalf("got %v, want a WHISPER_URL error", err)
	}
}

func TestLoadRejectsANonHTTPURL(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)
	t.Setenv("WHISPER_URL", "ftp://example.com/v1")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "WHISPER_URL") {
		t.Fatalf("got %v, want a WHISPER_URL error", err)
	}
}

func TestLoadRejectsAMalformedTelegramAPIURL(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)
	t.Setenv("TELEGRAM_API_URL", "localhost:8081")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "TELEGRAM_API_URL") {
		t.Fatalf("got %v, want a TELEGRAM_API_URL error", err)
	}
}

func TestLoadRejectsARelativeSettingsFile(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)
	t.Setenv("SETTINGS_FILE", "data/users.json")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("got %v, want an absolute path error", err)
	}
}

func TestLoadKeepsAnExplicitSettingsFile(t *testing.T) {
	want := filepath.Join(t.TempDir(), "users.json")
	t.Chdir(t.TempDir())
	setAPIEnv(t)
	t.Setenv("SETTINGS_FILE", want)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.SettingsFile != want {
		t.Fatalf("settings file = %q, want %q", cfg.SettingsFile, want)
	}
}

func TestLoadKeepsSettingsOutOfTheWorkingDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)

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

func TestParseSize(t *testing.T) {
	cases := map[string]int64{
		"4096":    4096,
		"20MB":    20 << 20,
		" 20 mb ": 20 << 20,
		"1.5GiB":  3 << 29,
		"500KB":   500 << 10,
		"2GB":     2 << 30,
		"12B":     12,
	}
	for raw, want := range cases {
		got, err := parseSize(raw)
		if err != nil {
			t.Fatalf("parseSize(%q): %v", raw, err)
		}
		if got != want {
			t.Fatalf("parseSize(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestParseSizeRejectsJunk(t *testing.T) {
	for _, raw := range []string{"twelve", "0", "-5MB", "MB", "1e400", ""} {
		if _, err := parseSize(raw); err == nil {
			t.Fatalf("parseSize(%q) gave no error", raw)
		}
	}
}

func TestLoadPicksTheCapPerAPI(t *testing.T) {
	cases := []struct {
		name   string
		apiURL string
		size   string
		want   int64
	}{
		{name: "public", want: PublicMaxFileSize},
		{name: "local server", apiURL: "http://localhost:8081", want: LocalMaxFileSize},
		{name: "explicit", size: "100MB", want: 100 << 20},
		{name: "explicit with a local server", apiURL: "http://localhost:8081", size: "1.5GiB", want: 3 << 29},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			setAPIEnv(t)
			t.Setenv("TELEGRAM_API_URL", tc.apiURL)
			t.Setenv("MAX_FILE_SIZE", tc.size)

			cfg, err := Load()
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if cfg.MaxFileSize != tc.want {
				t.Fatalf("cap = %d, want %d", cfg.MaxFileSize, tc.want)
			}
		})
	}
}

func TestLoadRejectsABadCap(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)
	t.Setenv("MAX_FILE_SIZE", "twenty")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "MAX_FILE_SIZE") {
		t.Fatalf("got %v, want a MAX_FILE_SIZE error", err)
	}
}

func TestLoadKeepsAnEmptyAPIKeyEmpty(t *testing.T) {
	t.Chdir(t.TempDir())
	setAPIEnv(t)
	t.Setenv("WHISPER_API_KEY", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.WhisperAPIKey != "" {
		t.Fatalf("api key = %q, want empty so no header is sent", cfg.WhisperAPIKey)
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
