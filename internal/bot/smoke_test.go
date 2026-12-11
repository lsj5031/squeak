package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tgbot "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/lsj5031/squeak/internal/audio"
	apiengine "github.com/lsj5031/squeak/internal/engine/api"
	"github.com/lsj5031/squeak/internal/settings"
)

// fakeTelegram is a tiny Bot API server. It records what the bot sends and
// serves the fixture audio for downloads.
type fakeTelegram struct {
	mu      sync.Mutex
	nextID  int
	sent    []string
	edited  []string
	deleted []int
	// markups holds the reply_markup of every sent message and edit.
	markups []string
	audio   []byte

	// editStatus and editFailures make the next edits fail.
	editStatus     int
	editFailures   int
	editRetryAfter int

	// filePath is what getFile names. An absolute path is what a local Bot
	// API server gives.
	filePath string
	// noHTTPFiles makes every download link answer 404, as a local server
	// does: its files are only on disk.
	noHTTPFiles bool
}

func (f *fakeTelegram) sentSnapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sent...)
}

func (f *fakeTelegram) editedSnapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.edited...)
}

// markupSnapshot is the keyboard of the last message, as raw JSON.
func (f *fakeTelegram) markupSnapshot() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.markups) == 0 {
		return ""
	}
	return f.markups[len(f.markups)-1]
}

func (f *fakeTelegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/getMe"):
		writeResult(w, map[string]any{"id": 1, "is_bot": true, "first_name": "squeak", "username": "squeak_bot"})

	case strings.HasSuffix(r.URL.Path, "/sendMessage"):
		text := formText(r)
		f.mu.Lock()
		f.nextID++
		id := f.nextID
		f.sent = append(f.sent, text)
		f.markups = append(f.markups, formMarkup(r))
		f.mu.Unlock()
		writeResult(w, map[string]any{"message_id": id, "date": 1, "chat": map[string]any{"id": 42, "type": "private"}, "text": text})

	case strings.HasSuffix(r.URL.Path, "/editMessageText"):
		text := formText(r)
		f.mu.Lock()
		status, retryAfter := 0, 0
		if f.editFailures > 0 {
			f.editFailures--
			status, retryAfter = f.editStatus, f.editRetryAfter
		}
		if status == 0 {
			f.edited = append(f.edited, text)
			f.markups = append(f.markups, formMarkup(r))
		}
		f.mu.Unlock()

		if status != 0 {
			body := map[string]any{
				"ok":          false,
				"error_code":  status,
				"description": "edit failed",
			}
			if status == http.StatusTooManyRequests {
				body["description"] = "Too Many Requests: retry later"
				body["parameters"] = map[string]any{"retry_after": retryAfter}
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(body)
			return
		}
		writeResult(w, map[string]any{"message_id": 1, "date": 1, "chat": map[string]any{"id": 42, "type": "private"}, "text": text})

	case strings.HasSuffix(r.URL.Path, "/deleteMessage"):
		f.mu.Lock()
		f.deleted = append(f.deleted, 1)
		f.mu.Unlock()
		writeResult(w, true)

	case strings.HasSuffix(r.URL.Path, "/getFile"):
		f.mu.Lock()
		size := len(f.audio)
		path := f.filePath
		f.mu.Unlock()
		if path == "" {
			path = "voice/voice.ogg"
		}
		writeResult(w, map[string]any{
			"file_id":        "voice-1",
			"file_unique_id": "unique-1",
			"file_size":      size,
			"file_path":      path,
		})

	case r.Method == http.MethodGet:
		// Every download link serves the same body, unless this server keeps
		// its files for the disk only.
		f.mu.Lock()
		data := f.audio
		refuse := f.noHTTPFiles
		f.mu.Unlock()
		if refuse {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(data)

	default:
		http.NotFound(w, r)
	}
}

// fakeWhisper answers like a Faster Whisper Server.
type fakeWhisper struct {
	mu    sync.Mutex
	calls int
	// status, when set, makes every transcription fail with that code.
	status int
}

func (f *fakeWhisper) setStatus(code int) {
	f.mu.Lock()
	f.status = code
	f.mu.Unlock()
}

func (f *fakeWhisper) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeWhisper) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/models"):
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{{"id": settings.DefaultModel}},
		})
	case strings.HasSuffix(r.URL.Path, "/audio/transcriptions"):
		f.mu.Lock()
		f.calls++
		n := f.calls
		status := f.status
		f.mu.Unlock()
		if status != 0 {
			http.Error(w, "cannot decode this file", status)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": fmt.Sprintf("part %d", n)})
	default:
		http.NotFound(w, r)
	}
}

func formText(r *http.Request) string {
	parseForm(r)
	return r.FormValue("text")
}

func formMarkup(r *http.Request) string {
	parseForm(r)
	return r.FormValue("reply_markup")
}

func parseForm(r *http.Request) {
	if r.MultipartForm != nil {
		return
	}
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return
	}
}

func writeResult(w http.ResponseWriter, result any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

// TestVoiceFlowAgainstFakeServers runs the whole path: Telegram update, file
// download, Ogg chunking, Whisper calls, growing message.
func TestVoiceFlowAgainstFakeServers(t *testing.T) {
	fixture, err := os.ReadFile("../audio/testdata/voice.ogg")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	telegram := &fakeTelegram{audio: fixture}
	telegramServer := httptest.NewServer(telegram)
	defer telegramServer.Close()

	transcriber := &fakeWhisper{}
	whisperServer := httptest.NewServer(transcriber)
	defer whisperServer.Close()

	store, err := settings.New(filepath.Join(t.TempDir(), "user_settings.json"))
	if err != nil {
		t.Fatalf("settings: %v", err)
	}

	api, err := tgbot.New("123:TEST", tgbot.WithServerURL(telegramServer.URL))
	if err != nil {
		t.Fatalf("telegram client: %v", err)
	}

	done := make(chan struct{}, 1)
	b := New(api, apiengine.New(whisperServer.URL+"/v1", "dummy"), store, Options{
		AllowedUIDs: []int64{42},
		Chunk:       audio.Options{Window: time.Second, Overlap: 200 * time.Millisecond},
		OnJobDone:   func() { done <- struct{}{} },
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	go b.Run(ctx)

	b.HandleUpdate(ctx, api, &models.Update{
		Message: &models.Message{
			ID:    7,
			From:  &models.User{ID: 42},
			Chat:  models.Chat{ID: 42, Type: "private"},
			Voice: &models.Voice{FileID: "voice-1", Duration: 3, FileSize: int64(len(fixture)), MimeType: "audio/ogg"},
		},
	})

	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("the job did not finish")
	}

	transcriber.mu.Lock()
	calls := transcriber.calls
	transcriber.mu.Unlock()

	if calls < 3 {
		t.Fatalf("%d transcription calls, want at least 3 chunks", calls)
	}

	telegram.mu.Lock()
	defer telegram.mu.Unlock()

	if len(telegram.sent) == 0 {
		t.Fatal("no status message was sent")
	}
	if !strings.HasPrefix(telegram.sent[0], "Processing: ") {
		t.Fatalf("status message = %q", telegram.sent[0])
	}

	want := make([]string, calls)
	for i := range want {
		want[i] = fmt.Sprintf("part %d", i+1)
	}
	expected := strings.Join(want, " ") + sizeFooter(int64(len(fixture)))

	last := telegram.edited[len(telegram.edited)-1]
	if last != expected {
		t.Fatalf("final text = %q, want %q", last, expected)
	}
	if strings.Contains(last, "⏳") {
		t.Fatalf("final text still shows the running indicator: %q", last)
	}
	if len(telegram.edited) < 2 {
		t.Fatalf("only %d edits, the text never grew", len(telegram.edited))
	}
}

func TestStrangersAreIgnored(t *testing.T) {
	telegram := &fakeTelegram{audio: []byte("x")}
	telegramServer := httptest.NewServer(telegram)
	defer telegramServer.Close()

	store, err := settings.New(filepath.Join(t.TempDir(), "user_settings.json"))
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	api, err := tgbot.New("123:TEST", tgbot.WithServerURL(telegramServer.URL))
	if err != nil {
		t.Fatalf("telegram client: %v", err)
	}

	whisperServer := httptest.NewServer(&fakeWhisper{})
	defer whisperServer.Close()

	b := New(api, apiengine.New(whisperServer.URL+"/v1", "dummy"), store, Options{
		AllowedUIDs: []int64{42},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	b.HandleUpdate(ctx, api, &models.Update{
		Message: &models.Message{
			ID:    8,
			From:  &models.User{ID: 999},
			Chat:  models.Chat{ID: 999, Type: "private"},
			Voice: &models.Voice{FileID: "voice-2", Duration: 3},
		},
	})

	telegram.mu.Lock()
	defer telegram.mu.Unlock()
	if len(telegram.sent) != 0 {
		t.Fatalf("the bot answered a stranger: %v", telegram.sent)
	}
}
