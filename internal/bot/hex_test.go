package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/lsj5031/squeak/internal/engine"
	apiengine "github.com/lsj5031/squeak/internal/engine/api"
	"github.com/lsj5031/squeak/internal/settings"
)

// stubEngine is an engine that answers from memory.
type stubEngine struct {
	models []engine.Model
	text   string
	err    error

	requests []engine.Request
}

func (s *stubEngine) Name() string { return "hex" }

func (s *stubEngine) Models(ctx context.Context) ([]engine.Model, error) {
	return s.models, nil
}

func (s *stubEngine) Transcribe(ctx context.Context, req engine.Request) (string, error) {
	s.requests = append(s.requests, req)
	return s.text, s.err
}

func hexModels() []engine.Model {
	return []engine.Model{
		{ID: "cohere_transcribe_2", Name: "Cohere", Languages: []string{"en", "de", "auto"}, Installed: true, Selected: true},
		{ID: "parakeet_unified_en", Name: "Parakeet", Languages: []string{"en"}, Installed: true},
		{ID: "parakeet_v2", Name: "Parakeet v2", Languages: []string{"en"}},
	}
}

func TestHexModeSendsOneMessageAndEditsOnce(t *testing.T) {
	eng := &stubEngine{models: hexModels(), text: "hello from hex"}
	h := newHarnessWith(t, Options{AllowedUIDs: []int64{42}}, eng)

	h.deliver(&models.Message{Voice: &models.Voice{FileID: "voice-1", FileSize: 1024, MimeType: "audio/ogg"}})
	h.waitJob(t)

	if sent := h.sent(); len(sent) != 1 || sent[0] != "Transcribing…" {
		t.Fatalf("sent = %q, want one Transcribing… message", sent)
	}
	edited := h.edited()
	if len(edited) != 1 || !strings.HasPrefix(edited[0], "hello from hex") {
		t.Fatalf("edited = %q, want one final edit", edited)
	}
	if !strings.Contains(edited[0], "File size: ") {
		t.Fatalf("edited = %q, want the file size", edited[0])
	}
	if len(eng.requests) != 1 {
		t.Fatalf("hex was called %d times, want one file", len(eng.requests))
	}
}

func TestHexModePassesTheWholeFileOnce(t *testing.T) {
	eng := &stubEngine{models: hexModels(), text: "ok"}
	h := newHarnessWith(t, Options{AllowedUIDs: []int64{42}}, eng)

	h.deliver(&models.Message{Voice: &models.Voice{FileID: "voice-1", FileSize: 1024, MimeType: "audio/ogg"}})
	h.waitJob(t)

	if len(eng.requests) != 1 {
		t.Fatalf("%d requests, want one", len(eng.requests))
	}
	req := eng.requests[0]
	// No model is chosen, so Hex uses its own selected model.
	if req.Model != "" || req.Language != "" {
		t.Fatalf("request = %+v, want no model and no language", req)
	}
	if !strings.HasSuffix(req.Filename, ".ogg") {
		t.Fatalf("filename = %q, want the .ogg suffix", req.Filename)
	}
}

func TestHexModelListShowsInstalledModels(t *testing.T) {
	h := newHarnessWith(t, Options{AllowedUIDs: []int64{42}}, &stubEngine{models: hexModels()})

	h.deliver(&models.Message{Text: "/model"})

	markup := h.telegram.markupSnapshot()
	if !strings.Contains(markup, "Cohere") || !strings.Contains(markup, "Parakeet") {
		t.Fatalf("keyboard = %q, want the installed models", markup)
	}
	if strings.Contains(markup, "Parakeet v2") {
		t.Fatalf("keyboard = %q, the model that is not installed is shown", markup)
	}
	if !strings.Contains(markup, "✓ Cohere") {
		t.Fatalf("keyboard = %q, want the selected model marked", markup)
	}
}

func TestHexLanguagesComeFromTheModel(t *testing.T) {
	h := newHarnessWith(t, Options{AllowedUIDs: []int64{42}}, &stubEngine{models: hexModels()})

	h.deliver(&models.Message{Text: "/language"})

	markup := h.telegram.markupSnapshot()
	if !strings.Contains(markup, "English") || !strings.Contains(markup, "German") {
		t.Fatalf("keyboard = %q, want the model languages", markup)
	}
	if strings.Contains(markup, "Afrikaans") {
		t.Fatalf("keyboard = %q, want only the model languages", markup)
	}
}

func TestHexChoiceFallsBackToTheSelectedModel(t *testing.T) {
	store, err := settings.New(t.TempDir() + "/user_settings.json")
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	if err := store.SetModel(42, "parakeet_v2"); err != nil {
		t.Fatalf("save model: %v", err)
	}

	b := New(nil, &stubEngine{models: hexModels()}, store, Options{})
	picked := b.choice(context.Background(), store.Get(42))

	if picked.model != "" {
		t.Fatalf("model = %q, want Hex's selected model", picked.model)
	}
	if !strings.Contains(picked.note, "parakeet_v2") || !strings.Contains(picked.note, "Cohere") {
		t.Fatalf("note = %q, want the saved and the used model", picked.note)
	}
}

func TestHexChoiceKeepsAnInstalledModel(t *testing.T) {
	store, err := settings.New(t.TempDir() + "/user_settings.json")
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	if err := store.SetModel(42, "parakeet_unified_en"); err != nil {
		t.Fatalf("save model: %v", err)
	}

	b := New(nil, &stubEngine{models: hexModels()}, store, Options{})
	picked := b.choice(context.Background(), store.Get(42))

	if picked.model != "parakeet_unified_en" {
		t.Fatalf("model = %q, want the saved model", picked.model)
	}
	if picked.note != "" {
		t.Fatalf("note = %q, want none", picked.note)
	}
}

func TestHexChoiceDropsALanguageTheModelDoesNotHave(t *testing.T) {
	store, err := settings.New(t.TempDir() + "/user_settings.json")
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	if err := store.SetModel(42, "parakeet_unified_en"); err != nil {
		t.Fatalf("save model: %v", err)
	}
	if err := store.SetLanguage(42, "de"); err != nil {
		t.Fatalf("save language: %v", err)
	}

	b := New(nil, &stubEngine{models: hexModels()}, store, Options{})
	if picked := b.choice(context.Background(), store.Get(42)); picked.language != "" {
		t.Fatalf("language = %q, want auto", picked.language)
	}

	if err := store.SetModel(42, "cohere_transcribe_2"); err != nil {
		t.Fatalf("save model: %v", err)
	}
	if picked := b.choice(context.Background(), store.Get(42)); picked.language != "de" {
		t.Fatalf("language = %q, want de", picked.language)
	}
}

func TestModelOrderListsInstalledOnly(t *testing.T) {
	all := hexModels()
	installed := []int{0, 1}

	order := modelOrder(all, installed)
	if len(order) != 2 || order[0] != 0 || order[1] != 1 {
		t.Fatalf("order = %v, want only the installed models", order)
	}
}

func TestHelpAndStartNameTheEngine(t *testing.T) {
	h := newHarnessWith(t, Options{AllowedUIDs: []int64{42}}, &stubEngine{models: hexModels()})
	h.deliver(&models.Message{Text: "/help"})
	h.deliver(&models.Message{Text: "/start"})

	sent := h.sent()
	if len(sent) != 2 {
		t.Fatalf("sent %q, want two replies", sent)
	}
	for _, text := range sent {
		if !strings.Contains(text, "Engine: Hex on this machine") {
			t.Fatalf("reply = %q, want the engine named", text)
		}
		if strings.Contains(text, "WHISPER_URL") || strings.Contains(text, "/opt/homebrew") {
			t.Fatalf("reply = %q, want no config values", text)
		}
	}
}

// TestModelListSaysWhatToCheckPerEngine checks the reply when no model can be
// listed. Each engine names its own setting, and never the other one.
func TestModelListSaysWhatToCheckPerEngine(t *testing.T) {
	whisper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
	}))
	defer whisper.Close()

	apiHarness := newHarnessWith(t, Options{AllowedUIDs: []int64{42}}, apiengine.New(whisper.URL+"/v1", "dummy"))
	apiHarness.deliver(&models.Message{Text: "/model"})

	hexHarness := newHarnessWith(t, Options{AllowedUIDs: []int64{42}}, &stubEngine{})
	hexHarness.deliver(&models.Message{Text: "/model"})

	cases := []struct {
		name    string
		edited  []string
		want    string
		notWant string
	}{
		{
			name:    "api",
			edited:  apiHarness.edited(),
			want:    "No models available. Check the WHISPER_URL setting.",
			notWant: "HEX_BIN",
		},
		{
			name:    "hex",
			edited:  hexHarness.edited(),
			want:    "No models available. Check that HEX_BIN points at a working hex program and that it lists models.",
			notWant: "WHISPER_URL",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.edited) != 1 {
				t.Fatalf("edited = %q, want one reply", tc.edited)
			}
			if tc.edited[0] != tc.want {
				t.Fatalf("reply = %q, want %q", tc.edited[0], tc.want)
			}
			if strings.Contains(tc.edited[0], tc.notWant) {
				t.Fatalf("reply = %q, want no %s", tc.edited[0], tc.notWant)
			}
		})
	}
}

func TestAPIModeHelpStillNamesTheWhisperServer(t *testing.T) {
	h := newHarness(t, Options{AllowedUIDs: []int64{42}})
	h.deliver(&models.Message{Text: "/help"})

	sent := h.sent()
	if len(sent) != 1 || !strings.Contains(sent[0], "Engine: a Whisper server") {
		t.Fatalf("sent = %q", sent)
	}
	if !strings.Contains(sent[0], "one-minute parts") {
		t.Fatalf("sent = %q, want the chunking note", sent)
	}
}
