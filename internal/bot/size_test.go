package bot

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/lsj5031/squeak/internal/engine"
)

// pathEngine reads the file the bot hands over, and remembers what it saw.
type pathEngine struct {
	text string
	err  error

	requests []engine.Request
	// seen is the size of the file at the path, read while it still exists.
	seen int64
}

func (p *pathEngine) Name() string { return "api" }

func (p *pathEngine) Models(context.Context) ([]engine.Model, error) {
	return []engine.Model{{ID: "m", Installed: true}}, nil
}

func (p *pathEngine) Transcribe(_ context.Context, req engine.Request) (string, error) {
	p.requests = append(p.requests, req)
	if req.Path != "" {
		if info, err := os.Stat(req.Path); err == nil {
			p.seen = info.Size()
		}
	}
	return p.text, p.err
}

func TestCapFollowsTheAPI(t *testing.T) {
	cases := []struct {
		name string
		opt  Options
		want int64
	}{
		{"public API", Options{}, 20 << 20},
		{"local server", Options{LocalAPI: true}, 2 << 30},
		{"explicit cap", Options{MaxFileSize: 5 << 20}, 5 << 20},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := New(nil, &pathEngine{}, nil, tc.opt)
			if b.maxFileSize != tc.want {
				t.Fatalf("cap = %d, want %d", b.maxFileSize, tc.want)
			}
		})
	}
}

func TestLocalServerRefusesAFileAboveTwoGiBBeforeDownload(t *testing.T) {
	h := newHarnessWith(t, Options{
		AllowedUIDs: []int64{42},
		LocalAPI:    true,
		MaxFileSize: 2 << 30,
	}, &pathEngine{text: "never"})

	h.deliver(&models.Message{Video: &models.Video{FileID: "huge", FileName: "huge.mp4", FileSize: 2<<30 + 1}})
	h.waitJob(t)

	want := "That file is too big. This Bot API server takes files up to 2 GiB."
	if got := h.sent(); len(got) != 1 || got[0] != want {
		t.Fatalf("sent %q, want %q", got, want)
	}
	if calls := h.whisper.count(); calls != 0 {
		t.Fatalf("the Whisper server was called %d times, want 0", calls)
	}
}

// TestLargeFileGoesToDiskAndIsRemoved checks the whole path for a file above
// the public limit: the engine gets a path, not bytes, and the temporary file
// is gone when the job ends.
func TestLargeFileGoesToDiskAndIsRemoved(t *testing.T) {
	body := bytes.Repeat([]byte("x"), 21<<20)
	eng := &pathEngine{text: "a big video"}
	h := newHarnessWith(t, Options{
		AllowedUIDs: []int64{42},
		LocalAPI:    true,
		MaxFileSize: 2 << 30,
	}, eng)

	h.telegram.mu.Lock()
	h.telegram.audio = body
	h.telegram.mu.Unlock()

	h.deliver(&models.Message{Video: &models.Video{
		FileID:   "big",
		FileName: "holiday.mp4",
		MimeType: "video/mp4",
		FileSize: int64(len(body)),
	}})
	h.waitJob(t)

	if len(eng.requests) != 1 {
		t.Fatalf("%d requests, want one", len(eng.requests))
	}
	req := eng.requests[0]
	if req.Path == "" || len(req.Data) != 0 {
		t.Fatalf("request = path %q with %d bytes in memory, want the file on disk", req.Path, len(req.Data))
	}
	if eng.seen != int64(len(body)) {
		t.Fatalf("engine saw %d bytes, want %d", eng.seen, len(body))
	}
	if _, err := os.Stat(req.Path); !os.IsNotExist(err) {
		t.Fatalf("temporary file %q still exists", req.Path)
	}

	edited := h.edited()
	if len(edited) == 0 || !strings.Contains(edited[len(edited)-1], "File size: 21 MB") {
		t.Fatalf("edited = %q, want the file size", edited)
	}
}

func TestTempFileIsRemovedAfterAFailure(t *testing.T) {
	eng := &pathEngine{err: &engine.Failure{Detail: "the server gave up"}}
	h := newHarnessWith(t, Options{AllowedUIDs: []int64{42}}, eng)

	h.telegram.mu.Lock()
	h.telegram.audio = bytes.Repeat([]byte("y"), 2048)
	h.telegram.mu.Unlock()

	h.deliver(&models.Message{Audio: &models.Audio{FileID: "a1", FileName: "talk.mp3", MimeType: "audio/mpeg", FileSize: 2048}})
	h.waitJob(t)

	if len(eng.requests) != 1 || eng.requests[0].Path == "" {
		t.Fatalf("requests = %+v, want one path", eng.requests)
	}
	if _, err := os.Stat(eng.requests[0].Path); !os.IsNotExist(err) {
		t.Fatalf("temporary file %q still exists", eng.requests[0].Path)
	}
}
