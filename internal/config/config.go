// Package config reads the bot configuration from the environment.
package config

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config is every setting the bot needs to run.
type Config struct {
	TelegramToken  string
	AllowedUIDs    []int64
	WhisperURL     string
	WhisperAPIKey  string
	SettingsFile   string
	TelegramAPIURL string
}

// Load reads .env from the working directory, then the environment.
// Real environment variables win over the file, so an existing .env keeps
// working unchanged.
func Load() (Config, error) {
	loadDotEnv(".env")

	whisperURL := strings.TrimRight(strings.TrimSpace(envOr("WHISPER_URL", "http://localhost:18000/v1")), "/")
	if err := validateURL("WHISPER_URL", whisperURL); err != nil {
		return Config{}, err
	}

	telegramAPIURL := strings.TrimRight(strings.TrimSpace(os.Getenv("TELEGRAM_API_URL")), "/")
	if telegramAPIURL != "" {
		if err := validateURL("TELEGRAM_API_URL", telegramAPIURL); err != nil {
			return Config{}, err
		}
	}

	settingsFile := strings.TrimSpace(os.Getenv("SETTINGS_FILE"))
	if settingsFile == "" {
		settingsFile = defaultSettingsFile()
	}

	uids, err := ParseUIDs(os.Getenv("ALLOWED_UIDS"))
	if err != nil {
		return Config{}, err
	}

	// An empty WHISPER_API_KEY means "send no Authorization header".
	apiKey := "dummy"
	if value, ok := os.LookupEnv("WHISPER_API_KEY"); ok {
		apiKey = value
	}

	cfg := Config{
		TelegramToken:  strings.TrimSpace(os.Getenv("TELEGRAM_TOKEN")),
		AllowedUIDs:    uids,
		WhisperURL:     whisperURL,
		WhisperAPIKey:  apiKey,
		SettingsFile:   settingsFile,
		TelegramAPIURL: telegramAPIURL,
	}

	if cfg.TelegramToken == "" {
		return Config{}, fmt.Errorf("TELEGRAM_TOKEN is required")
	}
	if len(cfg.AllowedUIDs) == 0 {
		return Config{}, fmt.Errorf("ALLOWED_UIDS is required (comma-separated user IDs)")
	}
	return cfg, nil
}

// ParseUIDs turns "1, 2,3," into a list of Telegram user IDs. Spaces and
// empty entries are skipped.
func ParseUIDs(raw string) ([]int64, error) {
	var uids []int64
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		uid, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("ALLOWED_UIDS: %q is not a user ID", part)
		}
		uids = append(uids, uid)
	}
	return uids, nil
}

// defaultSettingsFile keeps the settings out of the working directory, which
// may be read only.
func defaultSettingsFile() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "squeak", "user_settings.json")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".squeak", "user_settings.json")
	}
	return "user_settings.json"
}

func validateURL(name, raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s is not a URL: %w", name, err)
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("%s must look like http://host:port/v1, got %q", name, raw)
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// loadDotEnv reads a simple KEY=VALUE file. It never overrides a variable
// that is already set.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		_ = os.Setenv(key, parseDotEnvValue(value))
	}
}

// parseDotEnvValue keeps a quoted value as it is, and drops a comment that
// follows a space. A hash inside a value stays.
func parseDotEnvValue(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}

	if quote := raw[0]; quote == '"' || quote == '\'' {
		if end := strings.IndexByte(raw[1:], quote); end >= 0 {
			return raw[1 : 1+end]
		}
	}

	for _, marker := range []string{" #", "\t#"} {
		if i := strings.Index(raw, marker); i >= 0 {
			raw = strings.TrimSpace(raw[:i])
		}
	}
	return raw
}
