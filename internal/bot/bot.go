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
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	tgbot "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/lsj5031/squeak/internal/audio"
	"github.com/lsj5031/squeak/internal/settings"
	"github.com/lsj5031/squeak/internal/whisper"
)

const (
	// Telegram stops at 4096 UTF-16 units; keep a margin.
	messageLimit = 4000
	// One edit per second looks live and stays inside the Bot API limits.
	editInterval = time.Second
	// 3 columns of 10 rows of languages per page.
	languagePageSize = 30
	// The Bot API does not hand out bigger files.
	maxFileSize = 20 << 20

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
	// OnJobDone runs after every job. Tests use it to wait for the worker.
	OnJobDone func()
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
	whisper  *whisper.Client
	settings *settings.Store
	http     *http.Client
	allowed  map[int64]bool

	chunkOpts audio.Options
	queue     chan *job
	onJobDone func()
	now       func() time.Time
	sleep     func(time.Duration)

	modelsMu sync.Mutex
	models   []string
}

// New builds a bot. The Bot API client can be set later with SetAPI.
func New(api *tgbot.Bot, client *whisper.Client, store *settings.Store, opt Options) *Bot {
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

	return &Bot{
		api:       api,
		whisper:   client,
		settings:  store,
		http:      &http.Client{Timeout: 2 * time.Minute},
		allowed:   allowed,
		chunkOpts: opt.Chunk,
		queue:     make(chan *job, opt.QueueSize),
		onJobDone: opt.OnJobDone,
		now:       time.Now,
		sleep:     time.Sleep,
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
	slog.Info("whisper server models", "count", len(models), "models", models)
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
			"Hi! I'm WhisperSqueak\n\n"+
				"Send a voice message, an audio file or a video to transcribe.\n\n"+
				"Commands:\n"+
				"/model - Select transcription model\n"+
				"/language - Select input language\n"+
				"/help - Show help", nil)

	case "/help":
		b.sendText(ctx, msg.Chat.ID, 0,
			"WhisperSqueak - Voice Transcription Bot\n\n"+
				"How to use:\n"+
				"1. Select a model with /model\n"+
				"2. Select a language with /language, or keep auto-detect\n"+
				"3. Send a voice message, an audio file or a video\n\n"+
				"Supported formats: MP3, WAV, OGG, M4A, FLAC, AMR, AIFF, and video MP4, MOV, M4V, WEBM, MKV, AVI, 3GP.\n"+
				"Long audio is transcribed in one-minute parts, and the text grows as each part finishes.", nil)

	case "/model":
		b.showModels(ctx, msg)

	case "/language":
		rows, _ := languageKeyboard(b.settings.Get(msg.From.ID).Language, 0)
		b.sendText(ctx, msg.Chat.ID, 0, "Choose a language:",
			&models.InlineKeyboardMarkup{InlineKeyboard: rows})
	}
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
	if len(available) == 0 {
		b.editText(ctx, msg.Chat.ID, status.ID, "No models available. Check the WHISPER_URL setting.", nil)
		return
	}

	current := b.settings.Get(msg.From.ID).Model
	rows := make([][]models.InlineKeyboardButton, 0, len(available))
	for _, idx := range modelOrder(available) {
		label := modelShort(available[idx])
		if available[idx] == current {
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
		model := available[value]
		if err := b.settings.SetModel(q.From.ID, model); err != nil {
			slog.Warn("save model", "error", err)
		}
		b.editText(ctx, msg.Chat.ID, msg.ID,
			fmt.Sprintf("Model set to: %s\n\nSend a voice or audio file to transcribe!", modelShort(model)), nil)

	case "l":
		code := ""
		if value >= 0 {
			if value >= len(Languages) {
				return
			}
			code = Languages[value].Code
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
		rows, _ := languageKeyboard(b.settings.Get(q.From.ID).Language, value)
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

func languageKeyboard(current string, page int) ([][]models.InlineKeyboardButton, int) {
	type entry struct {
		label string
		data  string
	}

	entries := make([]entry, 0, len(Languages)+1)
	entries = append(entries, entry{label: "Auto-detect", data: "l:-1"})
	for i, l := range Languages {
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
			chosen = Languages[start+offset-1].Code == current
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

func modelOrder(available []string) []int {
	taken := make(map[int]bool, len(available))
	order := make([]int, 0, len(available))

	for _, want := range popularModels {
		for i, model := range available {
			if model == want && !taken[i] {
				order = append(order, i)
				taken[i] = true
				break
			}
		}
	}
	for i := range available {
		if !taken[i] {
			order = append(order, i)
		}
	}
	return order
}

func modelShort(model string) string {
	if i := strings.LastIndex(model, "/"); i >= 0 {
		return model[i+1:]
	}
	return model
}

func (b *Bot) availableModels(ctx context.Context, refresh bool) []string {
	b.modelsMu.Lock()
	cached := b.models
	b.modelsMu.Unlock()

	if len(cached) > 0 && !refresh {
		return cached
	}

	fresh, err := b.whisper.Models(ctx)
	if err != nil {
		slog.Warn("list models", "error", err)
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

func (b *Bot) resolveModel(ctx context.Context, want string) string {
	available := b.availableModels(ctx, false)
	if len(available) == 0 {
		return want
	}
	for _, model := range available {
		if model == want {
			return want
		}
	}
	slog.Warn("model is not on the server, using the first one", "wanted", want, "using", available[0])
	return available[0]
}

func (b *Bot) process(ctx context.Context, j *job) {
	started := time.Now()

	if j.fileSize > maxFileSize {
		b.sendText(ctx, j.chatID, j.messageID, tooBigText, nil)
		return
	}

	prefs := b.settings.Get(j.userID)
	model := b.resolveModel(ctx, prefs.Model)

	status, err := b.sendText(ctx, j.chatID, j.messageID,
		fmt.Sprintf("Processing: %s\nModel: %s", j.filename, modelShort(model)), nil)
	if err != nil {
		slog.Warn("send status message", "error", err)
		return
	}

	data, err := b.download(ctx, j)
	if err != nil {
		if ctx.Err() != nil {
			slog.Info("job cancelled during the download", "file", j.filename)
			return
		}
		slog.Warn("download media", "error", err, "file", j.filename)
		b.editText(ctx, j.chatID, status.ID, "Could not get the file: "+err.Error(), nil)
		return
	}

	chunks, err := audio.Split(data, j.filename, b.chunkOpts)
	if err != nil {
		if !errors.Is(err, audio.ErrUnsupported) {
			// The file claims a format we can cut, and the cut failed.
			slog.Warn("read media", "error", err, "file", j.filename)
			b.editText(ctx, j.chatID, status.ID, "Could not read the file: "+err.Error(), nil)
			return
		}
		chunks = []audio.Chunk{{Name: j.filename, Data: data}}
	}

	s := newStream(b.api, j.chatID, status.ID, b.now, b.sleep)
	parts := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		text, err := b.whisper.Transcribe(ctx, chunk.Name, chunk.Data, model, prefs.Language)
		if err != nil {
			if ctx.Err() != nil {
				slog.Info("job cancelled during transcription", "file", j.filename)
				return
			}
			slog.Warn("transcribe", "error", err, "file", j.filename, "video", j.video)
			b.editText(ctx, j.chatID, status.ID, failureText(j, err), nil)
			return
		}
		if trimmed := strings.TrimSpace(text); trimmed != "" {
			parts = append(parts, trimmed)
		}
		s.update(ctx, strings.Join(parts, " "))
	}

	full := strings.Join(parts, " ")
	s.finish(ctx, full)
	slog.Info("transcribed", "user", j.userID, "file", j.filename,
		"chunks", len(chunks), "chars", len(full), "took", time.Since(started).Round(time.Millisecond))
}

func failureText(j *job, err error) string {
	if j.video {
		return "The Whisper server could not read this video file.\n" + err.Error()
	}
	return "Transcription failed: " + err.Error()
}

func (b *Bot) download(ctx context.Context, j *job) ([]byte, error) {
	if j.fileSize > maxFileSize {
		return nil, fmt.Errorf("the file is larger than 20 MB; see the README for the local Bot API server")
	}

	file, err := b.api.GetFile(ctx, &tgbot.GetFileParams{FileID: j.fileID})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.api.FileDownloadLink(file), nil)
	if err != nil {
		return nil, err
	}
	resp, err := b.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed: %s", resp.Status)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileSize {
		return nil, fmt.Errorf("the file is larger than 20 MB; see the README for the local Bot API server")
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("the download was empty")
	}
	return data, nil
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
