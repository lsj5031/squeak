// Package config reads the bot configuration from the environment.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// Engine names as they appear in TRANSCRIBE_ENGINE.
const (
	EngineAPI = "api"
	EngineHex = "hex"
)

// The default file-size cap, in bytes. The cap follows the API in use, so it
// is never a hidden number.
const (
	// PublicMaxFileSize is the download limit of the public Bot API.
	PublicMaxFileSize = int64(20 << 20)
	// LocalMaxFileSize is the download limit of a local Bot API server.
	LocalMaxFileSize = int64(2 << 30)
)

// botTokenPattern is the shape of a Telegram bot token: an ID, a colon, and
// 35 characters of secret.
var botTokenPattern = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]{35}$`)

// LoadError lists every setting that stops startup, so a new user does not
// fix them one restart at a time.
type LoadError struct {
	Problems []string
}

func (e *LoadError) Error() string {
	if len(e.Problems) == 1 {
		return e.Problems[0]
	}
	return "fix these settings before starting: " + strings.Join(e.Problems, "; ")
}

// Config is every setting the bot needs to run.
type Config struct {
	TelegramToken  string
	AllowedUIDs    []int64
	Engine         string
	HexBin         string
	WhisperURL     string
	WhisperAPIKey  string
	SettingsFile   string
	TelegramAPIURL string
	// MaxFileSize is the largest file to accept, in bytes.
	MaxFileSize int64
}

// Load reads .env from the working directory, then the environment.
// Real environment variables win over the file, so an existing .env keeps
// working unchanged.
func Load() (Config, error) {
	loadDotEnv(".env")

	read := func(key string) string { return strings.TrimSpace(os.Getenv(key)) }

	token := read("TELEGRAM_TOKEN")
	uidsRaw := read("ALLOWED_UIDS")
	engineName := strings.ToLower(read("TRANSCRIBE_ENGINE"))
	hexBin := read("HEX_BIN")
	whisperURL := strings.TrimRight(read("WHISPER_URL"), "/")
	telegramAPIURL := strings.TrimRight(read("TELEGRAM_API_URL"), "/")
	settingsRaw := read("SETTINGS_FILE")

	var problems []string
	add := func(err error) {
		if err != nil {
			problems = append(problems, err.Error())
		}
	}

	if token == "" {
		problems = append(problems, "TELEGRAM_TOKEN is required")
	} else if !botTokenPattern.MatchString(token) {
		problems = append(problems, "TELEGRAM_TOKEN does not look like a bot token: get one from @BotFather")
	}

	var uids []int64
	if uidsRaw == "" {
		problems = append(problems, "ALLOWED_UIDS is required (comma-separated user IDs)")
	} else {
		parsed, err := ParseUIDs(uidsRaw)
		add(err)
		uids = parsed
	}

	engine, hexPath, err := pickEngine(engineName, whisperURL, hexBin)
	add(err)

	if whisperURL != "" {
		add(validateURL("WHISPER_URL", whisperURL))
	}
	if telegramAPIURL != "" {
		add(validateURL("TELEGRAM_API_URL", telegramAPIURL))
	}

	// The cap belongs to the API: the public one stops at 20 MB, a local
	// server takes 2 GiB. MAX_FILE_SIZE replaces it, and a value that does
	// not parse stops startup.
	maxFileSize := PublicMaxFileSize
	if telegramAPIURL != "" {
		maxFileSize = LocalMaxFileSize
	}
	if raw := read("MAX_FILE_SIZE"); raw != "" {
		size, err := parseSize(raw)
		add(err)
		maxFileSize = size
	}

	settingsFile := settingsRaw
	if settingsFile == "" {
		path, err := defaultSettingsFile()
		add(err)
		settingsFile = path
	} else if !filepath.IsAbs(settingsFile) {
		add(fmt.Errorf("SETTINGS_FILE must be an absolute path, got %q", settingsFile))
	}

	if len(problems) > 0 {
		return Config{}, &LoadError{Problems: problems}
	}

	// An empty WHISPER_API_KEY means "send no Authorization header".
	apiKey := "dummy"
	if value, ok := os.LookupEnv("WHISPER_API_KEY"); ok {
		apiKey = value
	}

	return Config{
		TelegramToken:  token,
		AllowedUIDs:    uids,
		Engine:         engine,
		HexBin:         hexPath,
		WhisperURL:     whisperURL,
		WhisperAPIKey:  apiKey,
		SettingsFile:   settingsFile,
		TelegramAPIURL: telegramAPIURL,
		MaxFileSize:    maxFileSize,
	}, nil
}

// parseSize reads a byte count such as "4096", "20MB" or "1.5GiB". A suffix
// counts powers of 1024, so 20MB is 20 * 1024 * 1024 bytes.
func parseSize(raw string) (int64, error) {
	value := strings.ToUpper(strings.TrimSpace(raw))
	multiplier := int64(1)
	for _, unit := range []struct {
		suffix     string
		multiplier int64
	}{
		{"KIB", 1 << 10}, {"MIB", 1 << 20}, {"GIB", 1 << 30},
		{"KB", 1 << 10}, {"MB", 1 << 20}, {"GB", 1 << 30},
		{"B", 1},
	} {
		if strings.HasSuffix(value, unit.suffix) {
			multiplier = unit.multiplier
			value = strings.TrimSpace(strings.TrimSuffix(value, unit.suffix))
			break
		}
	}

	number, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
		return 0, fmt.Errorf("MAX_FILE_SIZE must be a size such as 20MB or 2GiB, got %q", raw)
	}

	size := number * float64(multiplier)
	if size < 1 || size > math.MaxInt64 {
		return 0, fmt.Errorf("MAX_FILE_SIZE must be a size such as 20MB or 2GiB, got %q", raw)
	}
	return int64(size), nil
}

// pickEngine checks the engine setting and the setting that engine needs. It
// is separate from Load so the checks can be tested without a shell.
func pickEngine(requested, whisperURL, hexBin string) (name, bin string, err error) {
	switch requested {
	case "":
		return "", "", fmt.Errorf("TRANSCRIBE_ENGINE is required: set it to %q or %q", EngineAPI, EngineHex)

	case EngineAPI:
		if whisperURL == "" {
			return "", "", fmt.Errorf("TRANSCRIBE_ENGINE=api needs WHISPER_URL, the Faster Whisper Server base URL")
		}
		return EngineAPI, "", nil

	case EngineHex:
		if hexBin == "" {
			return "", "", fmt.Errorf("TRANSCRIBE_ENGINE=hex needs HEX_BIN, the path to the hex program")
		}
		if err := checkExecutable(hexBin); err != nil {
			return "", "", err
		}
		return EngineHex, hexBin, nil

	default:
		return "", "", fmt.Errorf("TRANSCRIBE_ENGINE must be %q or %q, got %q", EngineAPI, EngineHex, requested)
	}
}

// checkExecutable checks that the path names a file this user can run. It does
// not look along PATH: HEX_BIN must point at the program itself.
func checkExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("HEX_BIN points at %q, which does not exist", path)
		}
		return fmt.Errorf("HEX_BIN points at %q, which cannot be read: %v", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("HEX_BIN points at %q, which is not a file", path)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("HEX_BIN points at %q, which is not executable", path)
	}
	return nil
}

// ParseUIDs turns "1, 2, 3" into a list of Telegram user IDs. Spaces around
// an entry are allowed. Every entry must be a positive integer; a missing
// entry is an error, not something to skip.
func ParseUIDs(raw string) ([]int64, error) {
	var uids []int64
	for i, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("ALLOWED_UIDS: entry %d is empty", i+1)
		}
		uid, err := strconv.ParseInt(part, 10, 64)
		if err != nil || uid <= 0 {
			return nil, fmt.Errorf("ALLOWED_UIDS: %q is not a positive user ID", part)
		}
		uids = append(uids, uid)
	}
	return uids, nil
}

// defaultSettingsFile keeps the settings out of the working directory, which
// may be read only. There is no other fallback: a machine without a config
// folder must set SETTINGS_FILE.
func defaultSettingsFile() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return "", fmt.Errorf("SETTINGS_FILE is not set, and this system has no config folder: set SETTINGS_FILE to a full path")
	}
	return filepath.Join(dir, "squeak", "user_settings.json"), nil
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
