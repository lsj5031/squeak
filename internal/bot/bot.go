// Package bot holds the Telegram handlers and the one-at-a-time
// transcription queue.
package bot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	tgbot "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/lsj5031/squeak/internal/audio"
	"github.com/lsj5031/squeak/internal/engine"
	"github.com/lsj5031/squeak/internal/settings"
)

const (
	// Telegram stops at 4096 UTF-16 units; keep a margin.
	messageLimit = 4000
	// One edit per second looks live and stays inside the Bot API limits.
	editInterval = time.Second
	// 3 columns of 10 rows of languages per page.
	languagePageSize = 30
	// The public Bot API does not hand out bigger files.
	publicMaxFileSize = 20 << 20
	// A local Bot API server takes files up to 2 GiB.
	localMaxFileSize = 2 << 30

	tooBigText           = "That file is too big for the Bot API (20 MB). Use the local Bot API server."
	unsupportedMediaText = "I can only transcribe audio and video. Send a voice note or a file."

	// A longer wait than this is not worth blocking the queue for.
	maxRateLimitWait = 10 * time.Second
)

// popularModels are shown first in /model, in this order.
var popularModels = []string{
	"zai-org/GLM-ASR-Nano-2512",
	"Systran/faster-whisper-large-v3",
	"Systran/faster-whisper-medium",
	"Systran/faster-whisper-small",
	"Systran/faster-whisper-base",
	"Systran/faster-whisper-tiny",
	"deepdml/faster-whisper-large-v3-turbo-ct2",
	"Systran/faster-distil-whisper-large-v3",
	"Systran/faster-whisper-large-v2",
}

// Options configures the bot.
type Options struct {
	AllowedUIDs []int64
	Chunk       audio.Options
	QueueSize   int
	// MaxFileSize is the largest file to accept, in bytes. Zero means the
	// public Bot API limit.
	MaxFileSize int64
	// LocalAPI says the bot talks to a local Bot API server. That server
	// takes bigger files, so the message about the public limit is wrong.
	LocalAPI bool
	// OnJobDone runs after every job. Tests use it to wait for the worker.
	OnJobDone func()
}

// choice is what one job asks the engine for.
type choice struct {
	model    string
	display  string
	language string
	note     string
}

// job is one file waiting in the queue.
type job struct {
	chatID    int64
	messageID int
	userID    int64
	fileID    string
	filename  string
	mime      string
	fileSize  int64
	// video marks files that are not audio, so failures speak of video.
	video bool
}

// Bot answers Telegram updates and runs the queue.
type Bot struct {
	api      *tgbot.Bot
	engine   engine.Engine
	settings *settings.Store
	http     *http.Client
	allowed  map[int64]bool

	chunkOpts   audio.Options
	maxFileSize int64
	localAPI    bool
	queue       chan *job
	onJobDone   func()
	now         func() time.Time
	sleep       func(time.Duration)

	modelsMu sync.Mutex
	models   []engine.Model
}

// New builds a bot. The Bot API client can be set later with SetAPI.
func New(api *tgbot.Bot, transcribe engine.Engine, store *settings.Store, opt Options) *Bot {
	allowed := make(map[int64]bool, len(opt.AllowedUIDs))
	for _, uid := range opt.AllowedUIDs {
		allowed[uid] = true
	}
	if opt.Chunk.Window == 0 {
		opt.Chunk = audio.DefaultOptions()
	}
	if opt.QueueSize <= 0 {
		opt.QueueSize = 100
	}
	if opt.MaxFileSize <= 0 {
		opt.MaxFileSize = publicMaxFileSize
		if opt.LocalAPI {
			opt.MaxFileSize = localMaxFileSize
		}
	}

	return &Bot{
		api:         api,
		engine:      transcribe,
		settings:    store,
		http:        &http.Client{Timeout: 2 * time.Minute},
		allowed:     allowed,
		chunkOpts:   opt.Chunk,
		maxFileSize: opt.MaxFileSize,
		localAPI:    opt.LocalAPI,
		queue:       make(chan *job, opt.QueueSize),
		onJobDone:   opt.OnJobDone,
		now:         time.Now,
		sleep:       time.Sleep,
	}
}

// SetAPI connects the Telegram client.
func (b *Bot) SetAPI(api *tgbot.Bot) {
	b.api = api
}

// Run works through the queue one file at a time until ctx ends.
func (b *Bot) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			slog.Info("queue worker stopped", "waiting", len(b.queue))
			return
		case j := <-b.queue:
			if err := guard(func() { b.process(ctx, j) }); err != nil {
				// One broken job must not stop the queue.
				slog.Error("job stopped with a panic", "error", err, "file", j.filename)
			}
			if b.onJobDone != nil {
				b.onJobDone()
			}
		}
	}
}

// guard runs fn and turns a panic into an error.
func guard(fn func()) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("panic: %v", recovered)
		}
	}()
	fn()
	return nil
}

// PrefetchModels warms the model cache at startup.
func (b *Bot) PrefetchModels(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	models := b.availableModels(ctx, true)
	if len(models) == 0 {
		slog.Warn("could not list models; /model will try again later")
		return
	}
	slog.Info("transcription models", "engine", b.engine.Name(), "count", len(models))
}

func (b *Bot) isHex() bool {
	return b.engine.Name() == "hex"
}

// engineLabel names the engine for /start and /help without config values.
func (b *Bot) engineLabel() string {
	if b.isHex() {
		return "Hex on this machine"
	}
	return "a Whisper server"
}

// HandleUpdate is the handler for every update.
func (b *Bot) HandleUpdate(ctx context.Context, _ *tgbot.Bot, update *models.Update) {
	if update.CallbackQuery != nil {
		b.handleCallback(ctx, update.CallbackQuery)
		return
	}

	msg := update.Message
	if msg == nil || msg.From == nil {
		return
	}

	allowed := b.allowed[msg.From.ID]
	if strings.HasPrefix(msg.Text, "/") {
		b.handleCommand(ctx, msg, allowed)
		return
	}
	if !allowed {
		// Strangers are ignored, as before.
		return
	}
	if j := newJob(msg); j != nil {
		b.enqueue(ctx, j)
		return
	}
	if hasUnusableMedia(msg) {
		b.sendText(ctx, msg.Chat.ID, 0, unsupportedMediaText, nil)
	}
}

func newJob(msg *models.Message) *job {
	j := &job{
		chatID:    msg.Chat.ID,
		messageID: msg.ID,
		userID:    msg.From.ID,
	}

	switch {
	case msg.Voice != nil:
		j.fileID = msg.Voice.FileID
		j.filename = msg.Voice.FileID + ".ogg"
		j.mime = "audio/ogg"
		j.fileSize = msg.Voice.FileSize
	case msg.Audio != nil:
		j.fileID = msg.Audio.FileID
		j.filename = msg.Audio.FileName
		if j.filename == "" {
			j.filename = msg.Audio.FileID + ".mp3"
		}
		j.mime = msg.Audio.MimeType
		j.fileSize = msg.Audio.FileSize
	case msg.Video != nil:
		j.fileID = msg.Video.FileID
		j.filename = msg.Video.FileName
		if j.filename == "" {
			j.filename = msg.Video.FileID + ".mp4"
		}
		j.mime = msg.Video.MimeType
		j.fileSize = msg.Video.FileSize
		j.video = true
	case msg.VideoNote != nil:
		j.fileID = msg.VideoNote.FileID
		j.filename = msg.VideoNote.FileID + ".mp4"
		j.mime = "video/mp4"
		j.fileSize = int64(msg.VideoNote.FileSize)
		j.video = true
	case msg.Document != nil && isAudioDocument(msg.Document):
		j.fileID = msg.Document.FileID
		j.filename = msg.Document.FileName
		if j.filename == "" {
			j.filename = msg.Document.FileID + ".audio"
		}
		j.mime = msg.Document.MimeType
		j.fileSize = msg.Document.FileSize
		j.video = isVideoFile(j.mime, j.filename)
	default:
		return nil
	}

	return j
}

// isAudioDocument reports whether a document is audio or video we can send
// to the server.
func isAudioDocument(doc *models.Document) bool {
	mime := doc.MimeType
	if strings.HasPrefix(mime, "audio/") || strings.HasPrefix(mime, "video/") || mime == "application/octet-stream" {
		return true
	}
	switch strings.ToLower(filepath.Ext(doc.FileName)) {
	case ".mp3", ".wav", ".ogg", ".m4a", ".flac", ".aac", ".wma", ".opus", ".amr", ".aiff", ".aif",
		".mp4", ".mov", ".m4v", ".webm", ".mkv", ".avi", ".3gp":
		return true
	}
	return false
}

func isVideoFile(mime, name string) bool {
	if strings.HasPrefix(mime, "video/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".mov", ".m4v", ".webm", ".mkv", ".avi", ".3gp":
		return true
	}
	return false
}

// hasUnusableMedia reports whether a message carries media the bot cannot
// transcribe, so the sender gets one short reply.
func hasUnusableMedia(msg *models.Message) bool {
	return len(msg.Photo) > 0 ||
		msg.Sticker != nil ||
		msg.Animation != nil ||
		msg.Document != nil ||
		msg.Video != nil ||
		msg.VideoNote != nil ||
		msg.Voice != nil ||
		msg.Audio != nil
}

func (b *Bot) enqueue(ctx context.Context, j *job) {
	select {
	case b.queue <- j:
		slog.Info("queued audio", "user", j.userID, "file", j.filename, "waiting", len(b.queue))
	default:
		b.sendText(ctx, j.chatID, 0, "The queue is full. Try again in a minute.", nil)
	}
}

func (b *Bot) handleCommand(ctx context.Context, msg *models.Message, allowed bool) {
	if !allowed {
		b.sendText(ctx, msg.Chat.ID, 0, "Access denied. Contact admin.", nil)
		return
	}

	switch commandName(msg.Text) {
	case "/start":
		b.sendText(ctx, msg.Chat.ID, 0,
			"Hi! I'm Squeak\n\n"+
				"Send a voice message, an audio file or a video to transcribe.\n\n"+
				"Engine: "+b.engineLabel()+"\n\n"+
				"Commands:\n"+
				"/model - Select transcription model\n"+
				"/language - Select input language\n"+
				"/help - Show help", nil)

	case "/help":
		b.sendText(ctx, msg.Chat.ID, 0, b.helpText(), nil)

	case "/model":
		b.showModels(ctx, msg)

	case "/language":
		b.showLanguages(ctx, msg)
	}
}

func (b *Bot) helpText() string {
	help := "Squeak - Voice Transcription Bot\n\n" +
		"Engine: " + b.engineLabel() + "\n\n" +
		"How to use:\n" +
		"1. Select a model with /model\n" +
		"2. Select a language with /language, or keep auto-detect\n" +
		"3. Send a voice message, an audio file or a video\n\n" +
		"Supported formats: MP3, WAV, OGG, M4A, FLAC, AMR, AIFF, and video MP4, MOV, M4V, WEBM, MKV, AVI, 3GP.\n"

	if b.isHex() {
		return help + "Hex splits long files itself, so the text arrives once, at the end."
	}
	return help + "Long audio is transcribed in one-minute parts, and the text grows as each part finishes."
}

func commandName(text string) string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return ""
	}
	name, _, _ := strings.Cut(fields[0], "@")
	return strings.ToLower(name)
}

func (b *Bot) showModels(ctx context.Context, msg *models.Message) {
	status, err := b.sendText(ctx, msg.Chat.ID, 0, "Fetching available models...", nil)
	if err != nil {
		slog.Warn("send model list", "error", err)
		return
	}

	available := b.availableModels(ctx, true)
	installed := make([]int, 0, len(available))
	for idx, model := range available {
		if model.Installed {
			installed = append(installed, idx)
		}
	}

	if len(installed) == 0 {
		text := "No models available. Check the WHISPER_URL setting."
		if b.isHex() {
			text = "No models available. Check that HEX_BIN points at a working hex program and that it lists models."
		}
		b.editText(ctx, msg.Chat.ID, status.ID, text, nil)
		return
	}

	current := b.wantedModel(b.settings.Get(msg.From.ID))
	rows := make([][]models.InlineKeyboardButton, 0, len(installed))
	for _, idx := range modelOrder(available, installed) {
		label := displayModel(available[idx])
		if available[idx].Selected || available[idx].ID == current {
			label = "✓ " + label
		}
		rows = append(rows, []models.InlineKeyboardButton{{
			Text:         label,
			CallbackData: fmt.Sprintf("m:%d", idx),
		}})
	}

	b.editText(ctx, msg.Chat.ID, status.ID, "Choose a model:",
		&models.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (b *Bot) showLanguages(ctx context.Context, msg *models.Message) {
	prefs := b.settings.Get(msg.From.ID)
	langs := b.languages(ctx, b.wantedModel(prefs))

	if b.isHex() && len(langs) == 0 {
		b.sendText(ctx, msg.Chat.ID, 0,
			"Could not read the language list from Hex. Check that Hex is running, then try again.", nil)
		return
	}

	rows, _ := languageKeyboard(prefs.Language, 0, langs)
	b.sendText(ctx, msg.Chat.ID, 0, "Choose a language:",
		&models.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (b *Bot) handleCallback(ctx context.Context, q *models.CallbackQuery) {
	if _, err := b.api.AnswerCallbackQuery(ctx, &tgbot.AnswerCallbackQueryParams{CallbackQueryID: q.ID}); err != nil {
		slog.Debug("answer callback", "error", err)
	}

	msg := callbackMessage(q)
	if msg == nil || !b.allowed[q.From.ID] {
		return
	}

	kind, raw, ok := strings.Cut(q.Data, ":")
	if !ok {
		return
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return
	}

	switch kind {
	case "m":
		available := b.availableModels(ctx, false)
		if value < 0 || value >= len(available) {
			return
		}
		chosen := available[value]
		if err := b.settings.SetModel(q.From.ID, chosen.ID); err != nil {
			slog.Warn("save model", "error", err)
		}
		b.editText(ctx, msg.Chat.ID, msg.ID,
			fmt.Sprintf("Model set to: %s\n\nSend a voice or audio file to transcribe!", displayModel(chosen)), nil)

	case "l":
		prefs := b.settings.Get(q.From.ID)
		langs := b.languages(ctx, b.wantedModel(prefs))
		code := ""
		if value >= 0 {
			if value >= len(langs) {
				return
			}
			code = langs[value].Code
		}
		if err := b.settings.SetLanguage(q.From.ID, code); err != nil {
			slog.Warn("save language", "error", err)
		}
		name := "Auto-detect"
		if code != "" {
			name = LanguageName(code)
		}
		b.editText(ctx, msg.Chat.ID, msg.ID,
			fmt.Sprintf("Language set to: %s\n\nSend a voice or audio file to transcribe!", name), nil)

	case "lg":
		prefs := b.settings.Get(q.From.ID)
		rows, _ := languageKeyboard(prefs.Language, value, b.languages(ctx, b.wantedModel(prefs)))
		b.editText(ctx, msg.Chat.ID, msg.ID, "Choose a language:",
			&models.InlineKeyboardMarkup{InlineKeyboard: rows})
	}
}

func callbackMessage(q *models.CallbackQuery) *models.Message {
	if q.Message.InaccessibleMessage != nil {
		return nil
	}
	return q.Message.Message
}

func languageKeyboard(current string, page int, langs []Language) ([][]models.InlineKeyboardButton, int) {
	type entry struct {
		label string
		data  string
	}

	entries := make([]entry, 0, len(langs)+1)
	entries = append(entries, entry{label: "Auto-detect", data: "l:-1"})
	for i, l := range langs {
		entries = append(entries, entry{label: l.Name, data: "l:" + strconv.Itoa(i)})
	}

	pages := (len(entries) + languagePageSize - 1) / languagePageSize
	if page < 0 {
		page = 0
	}
	if page >= pages {
		page = pages - 1
	}

	start := page * languagePageSize
	end := start + languagePageSize
	if end > len(entries) {
		end = len(entries)
	}

	var rows [][]models.InlineKeyboardButton
	var row []models.InlineKeyboardButton
	for offset, e := range entries[start:end] {
		label := e.label
		chosen := false
		switch {
		case e.data == "l:-1":
			chosen = current == ""
		case current != "":
			chosen = start+offset-1 < len(langs) && langs[start+offset-1].Code == current
		}
		if chosen {
			label = "✓ " + label
		}
		row = append(row, models.InlineKeyboardButton{Text: label, CallbackData: e.data})
		if len(row) == 3 {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}

	if pages > 1 {
		prev, next := page-1, page+1
		if prev < 0 {
			prev = pages - 1
		}
		if next >= pages {
			next = 0
		}
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: "◀", CallbackData: "lg:" + strconv.Itoa(prev)},
			{Text: fmt.Sprintf("Page %d/%d", page+1, pages), CallbackData: "lg:" + strconv.Itoa(page)},
			{Text: "▶", CallbackData: "lg:" + strconv.Itoa(next)},
		})
	}

	return rows, page
}

// modelOrder puts popular models first, then the rest, and only lists the
// indices in installed.
func modelOrder(all []engine.Model, installed []int) []int {
	allowed := make(map[int]bool, len(installed))
	for _, idx := range installed {
		allowed[idx] = true
	}

	taken := make(map[int]bool, len(installed))
	order := make([]int, 0, len(installed))

	for _, want := range popularModels {
		for i, model := range all {
			if allowed[i] && model.ID == want && !taken[i] {
				order = append(order, i)
				taken[i] = true
				break
			}
		}
	}
	for _, idx := range installed {
		if !taken[idx] {
			order = append(order, idx)
		}
	}
	return order
}

// displayModel is the name a user sees: Hex's name, or the short model id.
func displayModel(model engine.Model) string {
	if model.Name != "" {
		return model.Name
	}
	return modelShort(model.ID)
}

func modelShort(model string) string {
	if i := strings.LastIndex(model, "/"); i >= 0 {
		return model[i+1:]
	}
	return model
}

func (b *Bot) availableModels(ctx context.Context, refresh bool) []engine.Model {
	b.modelsMu.Lock()
	cached := b.models
	b.modelsMu.Unlock()

	if len(cached) > 0 && !refresh {
		return cached
	}

	fresh, err := b.engine.Models(ctx)
	if err != nil {
		slog.Warn("list models", "engine", b.engine.Name(), "error", err)
		return cached
	}
	if len(fresh) == 0 {
		return cached
	}

	b.modelsMu.Lock()
	b.models = fresh
	b.modelsMu.Unlock()
	return fresh
}

// wantedModel is the model the user chose. In Hex mode the API default model
// is not a choice: Hex does not have it.
func (b *Bot) wantedModel(prefs settings.Prefs) string {
	if b.isHex() && prefs.Model == settings.DefaultModel {
		return ""
	}
	return prefs.Model
}

// languages is the list /language shows: every Whisper language for the API
// engine, the model's own list for Hex.
func (b *Bot) languages(ctx context.Context, wanted string) []Language {
	if !b.isHex() {
		return Languages
	}

	model := modelInUse(b.availableModels(ctx, false), wanted)
	langs := make([]Language, 0, len(model.Languages))
	for _, code := range model.Languages {
		if code == "" || code == "auto" {
			continue
		}
		langs = append(langs, Language{Code: code, Name: LanguageName(code)})
	}
	return langs
}

// modelInUse is the installed model the bot will ask for: the wanted one, or
// Hex's selected model.
func modelInUse(models []engine.Model, wanted string) engine.Model {
	for _, model := range models {
		if model.ID == wanted && model.Installed {
			return model
		}
	}
	for _, model := range models {
		if model.Selected {
			return model
		}
	}
	return engine.Model{}
}

func (b *Bot) resolveModel(models []engine.Model, want string) string {
	if len(models) == 0 {
		return want
	}
	for _, model := range models {
		if model.ID == want {
			return want
		}
	}
	slog.Warn("model is not on the server, using the first one", "wanted", want, "using", models[0].ID)
	return models[0].ID
}

// choice is what one job asks the engine for.
func (b *Bot) choice(ctx context.Context, prefs settings.Prefs) choice {
	models := b.availableModels(ctx, false)
	wanted := b.wantedModel(prefs)

	if !b.isHex() {
		model := b.resolveModel(models, wanted)
		return choice{model: model, display: modelShort(model), language: prefs.Language}
	}

	if len(models) == 0 {
		// Hex can still transcribe while it is closed.
		return choice{model: wanted, display: modelShort(wanted), language: prefs.Language}
	}

	inUse := modelInUse(models, wanted)
	result := choice{display: displayModel(inUse), language: prefs.Language}

	switch {
	case wanted == "":
		// Let Hex use its own selected model.
	case inUse.ID == wanted:
		result.model = wanted
	default:
		result.note = fmt.Sprintf("Model %s is not installed; using %s.", modelShort(wanted), displayModel(inUse))
	}

	if result.language != "" && !supportsLanguage(inUse, result.language) {
		result.language = ""
	}
	return result
}

func supportsLanguage(model engine.Model, code string) bool {
	if code == "" {
		return true
	}
	for _, lang := range model.Languages {
		if lang == code {
			return true
		}
	}
	return false
}

func (b *Bot) process(ctx context.Context, j *job) {
	started := time.Now()

	if j.fileSize > b.maxFileSize {
		b.sendText(ctx, j.chatID, j.messageID, b.refusedText(), nil)
		return
	}

	prefs := b.settings.Get(j.userID)
	picked := b.choice(ctx, prefs)

	status, err := b.sendText(ctx, j.chatID, j.messageID, b.statusText(j, picked), nil)
	if err != nil {
		slog.Warn("send status message", "error", err)
		return
	}

	path, size, err := b.download(ctx, j)
	if err != nil {
		if ctx.Err() != nil {
			slog.Info("job cancelled during the download", "file", j.filename)
			return
		}
		if errors.Is(err, errTooBig) {
			b.editText(ctx, j.chatID, status.ID, b.refusedText(), nil)
			return
		}
		slog.Warn("download media", "error", err, "file", j.filename)
		b.editText(ctx, j.chatID, status.ID, "Could not get the file: "+err.Error(), nil)
		return
	}
	defer os.Remove(path)

	requests, err := b.requestsFor(j, path, picked)
	if err != nil {
		slog.Warn("read media", "error", err, "file", j.filename)
		b.editText(ctx, j.chatID, status.ID, "Could not read the file: "+err.Error(), nil)
		return
	}

	s := newStream(b.api, j.chatID, status.ID, b.now, b.sleep)
	parts := make([]string, 0, len(requests))
	for _, request := range requests {
		text, err := b.engine.Transcribe(ctx, request)
		if err != nil {
			if ctx.Err() != nil {
				slog.Info("job cancelled during transcription", "file", j.filename)
				return
			}
			slog.Warn("transcribe", "engine", b.engine.Name(), "error", err, "file", j.filename, "video", j.video)
			b.editText(ctx, j.chatID, status.ID, failureText(b.engine, j, err), nil)
			return
		}
		if trimmed := strings.TrimSpace(text); trimmed != "" {
			parts = append(parts, trimmed)
		}
		if !b.isHex() {
			s.update(ctx, strings.Join(parts, " "))
		}
	}

	full := strings.Join(parts, " ")
	if full == "" {
		full = "No speech detected."
	}
	s.finish(ctx, full+sizeFooter(size))
	slog.Info("transcribed", "user", j.userID, "file", j.filename,
		"chunks", len(requests), "bytes", size, "chars", len(full), "took", time.Since(started).Round(time.Millisecond))
}

// refusedText says why a file is too big. The hint about the local Bot API
// server only helps on the public API, where it is the way out.
func (b *Bot) refusedText() string {
	if b.localAPI {
		return fmt.Sprintf("That file is too big. This Bot API server takes files up to %s.", humanSize(b.maxFileSize))
	}
	return fmt.Sprintf("That file is too big for the Bot API (%s). Use the local Bot API server.", humanSize(b.maxFileSize))
}

// requestsFor prepares what the engine gets. A format the chunker understands
// is cut in memory; any other file is handed over as a path, so its size does
// not matter.
func (b *Bot) requestsFor(j *job, path string, picked choice) ([]engine.Request, error) {
	whole := engine.Request{
		Filename: j.filename,
		Path:     path,
		Model:    picked.model,
		Language: picked.language,
	}

	// Hex splits the file itself, and other formats cannot be cut.
	if b.isHex() || !audio.Supports(j.filename) {
		return []engine.Request{whole}, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cut, err := audio.Split(data, j.filename, b.chunkOpts)
	if err != nil {
		if errors.Is(err, audio.ErrUnsupported) {
			// The cutter cannot read this file; the server can still try.
			return []engine.Request{whole}, nil
		}
		return nil, err
	}

	requests := make([]engine.Request, 0, len(cut))
	for _, chunk := range cut {
		requests = append(requests, engine.Request{
			Filename: chunk.Name,
			Data:     chunk.Data,
			Model:    picked.model,
			Language: picked.language,
		})
	}
	return requests, nil
}

func (b *Bot) statusText(j *job, picked choice) string {
	text := fmt.Sprintf("Processing: %s\nModel: %s", j.filename, picked.display)
	if b.isHex() {
		// Hex has nothing to stream, so the message only says it is working.
		text = "Transcribing…"
	}
	if picked.note != "" {
		text += "\n" + picked.note
	}
	return text
}

// failureText picks the words the user sees. A raw Go error never gets here.
func failureText(eng engine.Engine, j *job, err error) string {
	var failure *engine.Failure
	if !errors.As(err, &failure) {
		return "Transcription failed."
	}
	if j.video && eng.Name() == "api" && failure.Kind == engine.KindFailed {
		if failure.Detail != "" {
			return "The Whisper server could not read this video file.\n" + failure.Detail
		}
		return "The Whisper server could not read this video file."
	}
	return failure.Message()
}

// errTooBig means the file is above the limit for this API.
var errTooBig = errors.New("the file is too big")

// download saves the file into a temporary file and returns its path and its
// real size. The file goes to disk as it arrives, so a large file never sits
// in memory. The caller removes the file.
func (b *Bot) download(ctx context.Context, j *job) (string, int64, error) {
	if j.fileSize > b.maxFileSize {
		return "", 0, errTooBig
	}

	file, err := b.api.GetFile(ctx, &tgbot.GetFileParams{FileID: j.fileID})
	if err != nil {
		return "", 0, err
	}

	body, err := b.fileBody(ctx, file)
	if err != nil {
		return "", 0, err
	}
	defer body.Close()

	tmp, err := tempFile(j.filename)
	if err != nil {
		return "", 0, fmt.Errorf("could not make a temporary file: %w", err)
	}
	path := tmp.Name()

	size, err := io.Copy(tmp, io.LimitReader(body, b.maxFileSize+1))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return "", 0, err
	}
	// Some servers do not declare a size, so check what arrived as well.
	if size > b.maxFileSize {
		os.Remove(path)
		return "", 0, errTooBig
	}
	if size == 0 {
		os.Remove(path)
		return "", 0, fmt.Errorf("the download was empty")
	}
	return path, size, nil
}

// localFileWait is how long to wait for a local Bot API server to finish
// writing a file it has already named.
const localFileWait = 10 * time.Minute

// fileBody gives the bytes of a file that getFile named. A local Bot API
// server keeps files on its own disk, hands out the absolute path, and does
// not serve that path over HTTP, so read it there. Every other server names a
// relative path, and that one is fetched over HTTP.
func (b *Bot) fileBody(ctx context.Context, f *models.File) (io.ReadCloser, error) {
	if filepath.IsAbs(f.FilePath) {
		return waitForLocalFile(ctx, f.FilePath, f.FileSize)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.api.FileDownloadLink(f), nil)
	if err != nil {
		return nil, err
	}
	resp, err := b.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("download failed: %s", resp.Status)
	}
	return resp.Body, nil
}

// waitForLocalFile opens a file the local Bot API server is still writing. The
// server gives the path before the download ends, so wait until the size it
// promised arrives, or, when it names no size, until the file stops growing.
func waitForLocalFile(ctx context.Context, path string, want int64) (io.ReadCloser, error) {
	deadline := time.Now().Add(localFileWait)
	last := int64(-1)
	for {
		if f, err := os.Open(path); err == nil {
			if info, err := f.Stat(); err == nil {
				size := info.Size()
				if want > 0 && size == want || want <= 0 && size > 0 && size == last {
					return f, nil
				}
				last = size
			}
			f.Close()
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the local Bot API server did not finish writing %s", path)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// tempFile makes a temporary file with the same extension as name, so a tool
// that reads the extension still sees the format.
func tempFile(name string) (*os.File, error) {
	ext := filepath.Ext(name)
	if len(ext) < 2 || len(ext) > 10 {
		ext = ""
	} else {
		for _, r := range ext[1:] {
			if !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9') {
				ext = ""
				break
			}
		}
	}
	return os.CreateTemp("", "squeak-*"+ext)
}

// sizeFooter says how big the transcribed file was.
func sizeFooter(size int64) string {
	return "\n\nFile size: " + humanSize(size)
}

// humanSize says a byte count the way a person reads it.
func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return trimZero(fmt.Sprintf("%.1f", float64(n)/(1<<30))) + " GiB"
	case n >= 1<<20:
		return trimZero(fmt.Sprintf("%.1f", float64(n)/(1<<20))) + " MB"
	case n >= 1<<10:
		return trimZero(fmt.Sprintf("%.1f", float64(n)/(1<<10))) + " KB"
	}
	return fmt.Sprintf("%d B", n)
}

func trimZero(text string) string {
	return strings.TrimSuffix(text, ".0")
}

func (b *Bot) sendText(ctx context.Context, chatID int64, replyTo int, text string, markup models.ReplyMarkup) (*models.Message, error) {
	params := &tgbot.SendMessageParams{
		ChatID:      chatID,
		Text:        text,
		ReplyMarkup: markup,
	}
	if replyTo != 0 {
		params.ReplyParameters = &models.ReplyParameters{MessageID: replyTo}
	}
	return b.api.SendMessage(ctx, params)
}

func (b *Bot) editText(ctx context.Context, chatID int64, messageID int, text string, markup models.ReplyMarkup) {
	_, err := b.api.EditMessageText(ctx, &tgbot.EditMessageTextParams{
		ChatID:      chatID,
		MessageID:   messageID,
		Text:        text,
		ReplyMarkup: markup,
	})
	if err != nil && !strings.Contains(err.Error(), "not modified") {
		slog.Debug("edit message", "error", err)
	}
}
