package bot

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tgbot "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"

	"github.com/lsj5031/squeak/internal/engine"
	apiengine "github.com/lsj5031/squeak/internal/engine/api"
	"github.com/lsj5031/squeak/internal/settings"
)

func TestNewJob(t *testing.T) {
	base := func() *models.Message {
		return &models.Message{
			ID:   7,
			From: &models.User{ID: 42},
			Chat: models.Chat{ID: 42, Type: "private"},
		}
	}

	cases := []struct {
		name string
		msg  *models.Message
		want *job
	}{
		{
			name: "voice note",
			msg: func() *models.Message {
				m := base()
				m.Voice = &models.Voice{FileID: "v1", FileSize: 100, MimeType: "audio/ogg"}
				return m
			}(),
			want: &job{chatID: 42, messageID: 7, userID: 42, fileID: "v1", filename: "v1.ogg", mime: "audio/ogg", fileSize: 100},
		},
		{
			name: "audio file",
			msg: func() *models.Message {
				m := base()
				m.Audio = &models.Audio{FileID: "a1", FileName: "talk.mp3", FileSize: 200, MimeType: "audio/mpeg"}
				return m
			}(),
			want: &job{chatID: 42, messageID: 7, userID: 42, fileID: "a1", filename: "talk.mp3", mime: "audio/mpeg", fileSize: 200},
		},
		{
			name: "audio without a file name",
			msg: func() *models.Message {
				m := base()
				m.Audio = &models.Audio{FileID: "a2", FileSize: 300, MimeType: "audio/mpeg"}
				return m
			}(),
			want: &job{chatID: 42, messageID: 7, userID: 42, fileID: "a2", filename: "a2.mp3", mime: "audio/mpeg", fileSize: 300},
		},
		{
			name: "audio document",
			msg: func() *models.Message {
				m := base()
				m.Document = &models.Document{FileID: "d1", FileName: "note.m4a", FileSize: 400, MimeType: "audio/x-m4a"}
				return m
			}(),
			want: &job{chatID: 42, messageID: 7, userID: 42, fileID: "d1", filename: "note.m4a", mime: "audio/x-m4a", fileSize: 400},
		},
		{
			name: "video document",
			msg: func() *models.Message {
				m := base()
				m.Document = &models.Document{FileID: "d2", FileName: "clip.mov", FileSize: 500, MimeType: "video/quicktime"}
				return m
			}(),
			want: &job{chatID: 42, messageID: 7, userID: 42, fileID: "d2", filename: "clip.mov", mime: "video/quicktime", fileSize: 500, video: true},
		},
		{
			name: "video document with a generic mime type",
			msg: func() *models.Message {
				m := base()
				m.Document = &models.Document{FileID: "d3", FileName: "show.mkv", FileSize: 600, MimeType: "application/octet-stream"}
				return m
			}(),
			want: &job{chatID: 42, messageID: 7, userID: 42, fileID: "d3", filename: "show.mkv", mime: "application/octet-stream", fileSize: 600, video: true},
		},
		{
			name: "video message",
			msg: func() *models.Message {
				m := base()
				m.Video = &models.Video{FileID: "v2", FileSize: 700, MimeType: "video/mp4"}
				return m
			}(),
			want: &job{chatID: 42, messageID: 7, userID: 42, fileID: "v2", filename: "v2.mp4", mime: "video/mp4", fileSize: 700, video: true},
		},
		{
			name: "video message with a file name",
			msg: func() *models.Message {
				m := base()
				m.Video = &models.Video{FileID: "v3", FileName: "holiday.mp4", FileSize: 800, MimeType: "video/mp4"}
				return m
			}(),
			want: &job{chatID: 42, messageID: 7, userID: 42, fileID: "v3", filename: "holiday.mp4", mime: "video/mp4", fileSize: 800, video: true},
		},
		{
			name: "round video note",
			msg: func() *models.Message {
				m := base()
				m.VideoNote = &models.VideoNote{FileID: "vn1", FileSize: 900}
				return m
			}(),
			want: &job{chatID: 42, messageID: 7, userID: 42, fileID: "vn1", filename: "vn1.mp4", mime: "video/mp4", fileSize: 900, video: true},
		},
		{
			name: "photo has no job",
			msg: func() *models.Message {
				m := base()
				m.Photo = []models.PhotoSize{{FileID: "p1"}}
				return m
			}(),
		},
		{
			name: "pdf document has no job",
			msg: func() *models.Message {
				m := base()
				m.Document = &models.Document{FileID: "d4", FileName: "invoice.pdf", MimeType: "application/pdf"}
				return m
			}(),
		},
		{
			name: "text has no job",
			msg: func() *models.Message {
				m := base()
				m.Text = "hello"
				return m
			}(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := newJob(tc.msg)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("got %+v, want no job", got)
				}
				return
			}
			if got == nil {
				t.Fatal("got no job, want one")
			}
			if *got != *tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// harness runs a bot against fake Telegram and Whisper servers.
type harness struct {
	telegram *fakeTelegram
	whisper  *fakeWhisper
	bot      *Bot
	api      *tgbot.Bot
	done     chan struct{}
	ctx      context.Context
	cancel   context.CancelFunc
	tgServer *httptest.Server
	whServer *httptest.Server
}

func newHarness(t *testing.T, opt Options) *harness {
	t.Helper()
	return newHarnessWith(t, opt, nil)
}

// newHarnessWith runs the bot against fake Telegram and a given engine.
func newHarnessWith(t *testing.T, opt Options, transcribe engine.Engine) *harness {
	t.Helper()

	fixture, err := os.ReadFile("../audio/testdata/voice.ogg")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	h := &harness{
		telegram: &fakeTelegram{audio: fixture},
		whisper:  &fakeWhisper{},
		done:     make(chan struct{}, 4),
	}
	h.tgServer = httptest.NewServer(h.telegram)
	h.whServer = httptest.NewServer(h.whisper)

	store, err := settings.New(filepath.Join(t.TempDir(), "user_settings.json"))
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	api, err := tgbot.New("123:TEST", tgbot.WithServerURL(h.tgServer.URL))
	if err != nil {
		t.Fatalf("telegram client: %v", err)
	}
	h.api = api

	opt.OnJobDone = func() { h.done <- struct{}{} }
	if transcribe == nil {
		transcribe = apiengine.New(h.whServer.URL+"/v1", "dummy")
	}
	h.bot = New(api, transcribe, store, opt)

	h.ctx, h.cancel = context.WithCancel(context.Background())
	go h.bot.Run(h.ctx)

	t.Cleanup(func() {
		h.cancel()
		h.tgServer.Close()
		h.whServer.Close()
	})
	return h
}

// deliver hands one message to the bot, as Telegram would.
func (h *harness) deliver(msg *models.Message) {
	if msg.ID == 0 {
		msg.ID = 7
	}
	if msg.From == nil {
		msg.From = &models.User{ID: 42}
	}
	if msg.Chat.ID == 0 {
		msg.Chat = models.Chat{ID: 42, Type: "private"}
	}
	h.bot.HandleUpdate(h.ctx, h.api, &models.Update{Message: msg})
}

func (h *harness) waitJob(t *testing.T) {
	t.Helper()
	select {
	case <-h.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the job did not finish")
	}
}

func (h *harness) sent() []string {
	return h.telegram.sentSnapshot()
}

func (h *harness) edited() []string {
	return h.telegram.editedSnapshot()
}

func TestUnsupportedMediaGetsOneShortReply(t *testing.T) {
	h := newHarness(t, Options{AllowedUIDs: []int64{42}})

	h.deliver(&models.Message{Photo: []models.PhotoSize{{FileID: "p1"}}})
	if got := h.sent(); len(got) != 1 || got[0] != unsupportedMediaText {
		t.Fatalf("photo: sent %q, want one short reply", got)
	}

	h.deliver(&models.Message{Document: &models.Document{FileID: "d1", FileName: "invoice.pdf", MimeType: "application/pdf"}})
	if got := h.sent(); len(got) != 2 || got[1] != unsupportedMediaText {
		t.Fatalf("pdf: sent %q, want one more short reply", got)
	}

	h.deliver(&models.Message{Sticker: &models.Sticker{FileID: "s1"}})
	if got := h.sent(); len(got) != 3 || got[2] != unsupportedMediaText {
		t.Fatalf("sticker: sent %q, want one more short reply", got)
	}

	h.deliver(&models.Message{Text: "just talking"})
	if got := h.sent(); len(got) != 3 {
		t.Fatalf("plain text got a reply: %q", got)
	}
}

func TestUnsupportedMediaIsSilentForStrangers(t *testing.T) {
	h := newHarness(t, Options{AllowedUIDs: []int64{42}})

	msg := &models.Message{
		ID:       9,
		From:     &models.User{ID: 999},
		Chat:     models.Chat{ID: 999, Type: "private"},
		Document: &models.Document{FileID: "d1", FileName: "invoice.pdf", MimeType: "application/pdf"},
	}
	h.bot.HandleUpdate(h.ctx, h.api, &models.Update{Message: msg})

	if got := h.sent(); len(got) != 0 {
		t.Fatalf("the bot answered a stranger: %q", got)
	}
}

func TestTooBigFileIsRefusedBeforeDownload(t *testing.T) {
	h := newHarness(t, Options{AllowedUIDs: []int64{42}})

	h.deliver(&models.Message{Voice: &models.Voice{FileID: "big", Duration: 3600, FileSize: 21 << 20}})
	h.waitJob(t)

	if got := h.sent(); len(got) != 1 || got[0] != tooBigText {
		t.Fatalf("sent %q, want the 20 MB message", got)
	}
	if calls := h.whisper.count(); calls != 0 {
		t.Fatalf("the Whisper server was called %d times, want 0", calls)
	}
}

func TestVideoFailureSaysVideo(t *testing.T) {
	h := newHarness(t, Options{AllowedUIDs: []int64{42}})
	h.whisper.setStatus(http.StatusBadRequest)

	h.deliver(&models.Message{Video: &models.Video{FileID: "vid", MimeType: "video/mp4", FileSize: 1024}})
	h.waitJob(t)

	edited := h.edited()
	if len(edited) == 0 {
		t.Fatal("no message was edited")
	}
	last := edited[len(edited)-1]
	if !strings.HasPrefix(last, "The Whisper server could not read this video file.") {
		t.Fatalf("message = %q, want it to name the video", last)
	}
}
