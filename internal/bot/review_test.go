package bot

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	tgbot "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	apiengine "github.com/lsj5031/squeak/internal/engine/api"
	"github.com/lsj5031/squeak/internal/settings"
)

func TestGuardTurnsAPanicIntoAnError(t *testing.T) {
	if err := guard(func() { panic("boom") }); err == nil {
		t.Fatal("want an error from a panicking job")
	}
	if err := guard(func() {}); err != nil {
		t.Fatalf("a normal job returned %v", err)
	}
}

// streamFor builds a stream against a fake Bot API.
func streamFor(t *testing.T, tg *fakeTelegram) *stream {
	t.Helper()
	server := httptest.NewServer(tg)
	t.Cleanup(server.Close)

	api, err := tgbot.New("123:TEST", tgbot.WithServerURL(server.URL))
	if err != nil {
		t.Fatalf("telegram client: %v", err)
	}
	return newStream(api, 42, 1, time.Now, func(time.Duration) {})
}

func TestStreamRetriesOnceAfterARateLimit(t *testing.T) {
	tg := &fakeTelegram{editStatus: http.StatusTooManyRequests, editFailures: 1, editRetryAfter: 1}
	s := streamFor(t, tg)

	s.edit(context.Background(), 1, "hello")

	if edited := tg.editedSnapshot(); len(edited) != 1 || edited[0] != "hello" {
		t.Fatalf("edited = %q, want the text after the retry", edited)
	}
	if sent := tg.sentSnapshot(); len(sent) != 0 {
		t.Fatalf("sent %q, the edit should have been retried, not replaced", sent)
	}
}

func TestStreamFallsBackToANewMessageOnce(t *testing.T) {
	tg := &fakeTelegram{editStatus: http.StatusBadRequest, editFailures: 1}
	s := streamFor(t, tg)

	// The first edit fails, so the text goes into one new message.
	s.edit(context.Background(), 1, "first")
	// Later edits must use that message, not send more.
	s.edit(context.Background(), s.msgs[len(s.msgs)-1], "second")

	sent := tg.sentSnapshot()
	if len(sent) != 1 {
		t.Fatalf("sent %d messages, want exactly one fallback", len(sent))
	}
	if !strings.Contains(sent[0], "first") {
		t.Fatalf("fallback message = %q", sent[0])
	}
	if edited := tg.editedSnapshot(); len(edited) != 1 || edited[0] != "second" {
		t.Fatalf("edited = %q, want the second text on the fallback message", edited)
	}
	if len(s.msgs) != 1 {
		t.Fatalf("stream tracks %d messages, want one", len(s.msgs))
	}
}

func TestRunStopsWhenTheContextEnds(t *testing.T) {
	store, err := settings.New(t.TempDir() + "/user_settings.json")
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	b := New(nil, apiengine.New("http://127.0.0.1:1/v1", ""), store, Options{AllowedUIDs: []int64{42}})

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		b.Run(ctx)
		close(stopped)
	}()

	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("the worker did not stop after the context ended")
	}
}

func TestEmptyDownloadIsReported(t *testing.T) {
	h := newHarness(t, Options{AllowedUIDs: []int64{42}})
	h.telegram.mu.Lock()
	h.telegram.audio = nil
	h.telegram.mu.Unlock()

	h.deliver(&models.Message{Voice: &models.Voice{FileID: "empty", Duration: 1, FileSize: 10}})
	h.waitJob(t)

	edited := h.edited()
	if len(edited) == 0 {
		t.Fatal("the bot said nothing about the empty download")
	}
	if !strings.Contains(edited[len(edited)-1], "the download was empty") {
		t.Fatalf("message = %q", edited[len(edited)-1])
	}
	if calls := h.whisper.count(); calls != 0 {
		t.Fatalf("the empty file reached the Whisper server %d times", calls)
	}
}

func TestTruncatedVoiceNoteIsNotSentToTheServer(t *testing.T) {
	h := newHarness(t, Options{AllowedUIDs: []int64{42}})

	full, err := os.ReadFile("../audio/testdata/voice.ogg")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	h.telegram.mu.Lock()
	h.telegram.audio = full[:len(full)/2]
	h.telegram.mu.Unlock()

	h.deliver(&models.Message{Voice: &models.Voice{FileID: "cut", Duration: 1, FileSize: int64(len(full) / 2)}})
	h.waitJob(t)

	edited := h.edited()
	if len(edited) == 0 || !strings.HasPrefix(edited[len(edited)-1], "Could not read the file:") {
		t.Fatalf("edited = %q, want a clear read error", edited)
	}
	if calls := h.whisper.count(); calls != 0 {
		t.Fatalf("the truncated file reached the Whisper server %d times", calls)
	}
}
