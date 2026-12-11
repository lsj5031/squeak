package bot

import (
	"fmt"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
)

// TestLongTranscriptIsSplitIntoMessages sends a 12,000 character result through
// the reply path. Telegram takes 4096 units in one message, so the text must
// arrive in several messages, in order, with nothing lost.
func TestLongTranscriptIsSplitIntoMessages(t *testing.T) {
	var b strings.Builder
	for i := 1; b.Len() < 12000; i++ {
		fmt.Fprintf(&b, "Sentence %d of the transcript is here. ", i)
	}
	long := b.String()

	h := newHarnessWith(t, Options{AllowedUIDs: []int64{42}}, &stubEngine{models: hexModels(), text: long})
	h.deliver(&models.Message{Voice: &models.Voice{FileID: "voice-1", FileSize: 1024, MimeType: "audio/ogg"}})
	h.waitJob(t)

	parts := h.edited()
	if len(parts) < 3 {
		t.Fatalf("%d messages for %d characters, want at least 3", len(parts), len(long))
	}

	var bodies []string
	for i, part := range parts {
		if units(part) > 4096 {
			t.Fatalf("message %d is %d units, over the 4096 limit", i+1, units(part))
		}
		bodies = append(bodies, part)
	}

	// Trimming at a part boundary drops the space there, so compare words.
	got := strings.Join(strings.Fields(strings.Join(bodies, " ")), " ")
	want := strings.Join(strings.Fields(long), " ")
	if !strings.HasPrefix(got, want) {
		t.Fatalf("the transcript is not complete in order: got %d words, want %d", len(strings.Fields(got)), len(strings.Fields(want)))
	}
	if !strings.HasSuffix(strings.TrimSpace(parts[len(parts)-1]), "File size: 15.8 KB") {
		t.Fatalf("the last message ends with %q, want the file size", parts[len(parts)-1])
	}
	if strings.Contains(parts[len(parts)-1], "⏳") {
		t.Fatal("the last message still shows the running indicator")
	}
}
