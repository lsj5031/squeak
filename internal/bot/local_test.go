package bot

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
)

// TestLocalServerFileIsReadFromDisk covers the local Bot API server: getFile
// names an absolute path and every HTTP download link answers 404, so the file
// must come from the disk.
func TestLocalServerFileIsReadFromDisk(t *testing.T) {
	h := newHarness(t, Options{AllowedUIDs: []int64{42}, LocalAPI: true})

	path := filepath.Join(t.TempDir(), "file_0.ogg")
	if err := os.WriteFile(path, h.telegram.audio, 0o600); err != nil {
		t.Fatalf("write the file: %v", err)
	}

	h.telegram.mu.Lock()
	h.telegram.filePath = path
	h.telegram.noHTTPFiles = true
	size := len(h.telegram.audio)
	h.telegram.mu.Unlock()

	h.deliver(&models.Message{Voice: &models.Voice{FileID: "voice-1", Duration: 1, FileSize: int64(size)}})
	h.waitJob(t)

	for _, text := range h.sent() {
		if strings.Contains(text, "Could not get the file") {
			t.Fatalf("the bot could not read the local file: %q", text)
		}
	}
	if got := h.telegram.editedSnapshot(); len(got) == 0 || !strings.Contains(got[len(got)-1], "part 1") {
		t.Fatalf("no transcription came back: %v", got)
	}
}

// TestLocalFileWaitsForTheServerToFinishWriting covers a file the server named
// before the download ended: the copy must not stop at a partial file.
func TestLocalFileWaitsForTheServerToFinishWriting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file_0.ogg")
	whole := bytes.Repeat([]byte("a"), 64)
	if err := os.WriteFile(path, whole[:20], 0o600); err != nil {
		t.Fatalf("write the start of the file: %v", err)
	}

	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = os.WriteFile(path, whole, 0o600)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	f, err := waitForLocalFile(ctx, path, int64(len(whole)))
	if err != nil {
		t.Fatalf("wait for the file: %v", err)
	}
	defer f.Close()

	got, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("read the file: %v", err)
	}
	if !bytes.Equal(got, whole) {
		t.Fatalf("read %d bytes, want %d", len(got), len(whole))
	}
}
