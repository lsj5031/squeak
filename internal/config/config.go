// Package config reads the bot configuration from the environment.
package config

import (
	"bufio"
	"fmt"
	"os"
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

	cfg := Config{
		TelegramToken:  os.Getenv("TELEGRAM_TOKEN"),
		WhisperURL:     strings.TrimRight(envOr("WHISPER_URL", "http://localhost:18000/v1"), "/"),
		WhisperAPIKey:  envOr("WHISPER_API_KEY", "dummy"),
		SettingsFile:   envOr("SETTINGS_FILE", "user_settings.json"),
		TelegramAPIURL: strings.TrimRight(os.Getenv("TELEGRAM_API_URL"), "/"),
	}

	uids, err := ParseUIDs(os.Getenv("ALLOWED_UIDS"))
	if err != nil {
		return Config{}, err
	}
	cfg.AllowedUIDs = uids

	if cfg.TelegramToken == "" {
		return Config{}, fmt.Errorf("TELEGRAM_TOKEN is required")
	}
	if len(cfg.AllowedUIDs) == 0 {
		return Config{}, fmt.Errorf("ALLOWED_UIDS is required (comma-separated user IDs)")
	}
	return cfg, nil
}

// ParseUIDs turns "1, 2,3" into a list of Telegram user IDs.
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
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		_ = os.Setenv(key, value)
	}
}
