// Command squeak is a Telegram bot that transcribes voice messages and audio
// files with a Faster Whisper Server.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	tgbot "github.com/go-telegram/bot"

	"github.com/lsj5031/squeak/internal/audio"
	"github.com/lsj5031/squeak/internal/bot"
	"github.com/lsj5031/squeak/internal/config"
	"github.com/lsj5031/squeak/internal/engine"
	"github.com/lsj5031/squeak/internal/engine/api"
	hexengine "github.com/lsj5031/squeak/internal/engine/hex"
	"github.com/lsj5031/squeak/internal/settings"
)

// version is replaced at build time: -ldflags "-X main.version=v0.1.0".
var version = "0.1.0"

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("squeak stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	store, err := settings.New(cfg.SettingsFile)
	if err != nil {
		return err
	}

	var transcribe engine.Engine
	if cfg.Engine == config.EngineHex {
		transcribe = hexengine.New(cfg.HexBin)
	} else {
		transcribe = api.New(cfg.WhisperURL, cfg.WhisperAPIKey)
	}
	slog.Info("transcription engine",
		"engine", cfg.Engine,
		"from", "TRANSCRIBE_ENGINE",
		"hex_bin", cfg.HexBin,
	)

	handler := bot.New(nil, transcribe, store, bot.Options{
		AllowedUIDs: cfg.AllowedUIDs,
		Chunk:       audio.DefaultOptions(),
		MaxFileSize: cfg.MaxFileSize,
		LocalAPI:    cfg.TelegramAPIURL != "",
	})

	options := []tgbot.Option{tgbot.WithDefaultHandler(handler.HandleUpdate)}
	if cfg.TelegramAPIURL != "" {
		options = append(options, tgbot.WithServerURL(cfg.TelegramAPIURL))
	}

	api, err := tgbot.New(cfg.TelegramToken, options...)
	if err != nil {
		return fmt.Errorf("telegram: %w", err)
	}
	handler.SetAPI(api)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.Info("squeak starting",
		"version", version,
		"engine", cfg.Engine,
		"settings_file", cfg.SettingsFile,
		"allowed_users", len(cfg.AllowedUIDs),
		"telegram_api", cfg.TelegramAPIURL,
		"max_file_bytes", cfg.MaxFileSize,
	)

	go handler.Run(ctx)
	handler.PrefetchModels(ctx)

	api.Start(ctx)
	slog.Info("squeak stopped")
	return nil
}
