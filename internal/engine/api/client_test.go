package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/lsj5031/squeak/internal/engine"
)

// fakeServer answers like a Faster Whisper Server.
type fakeServer struct {
	mu       sync.Mutex
	attempts int
	status   int
	noText   bool
	auth     []string
	model    string
	language string
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/models"):
		f.mu.Lock()
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{{"id": "Systran/faster-whisper-base"}, {"id": "zai-org/GLM-ASR-Nano-2512"}},
		})

	case strings.HasSuffix(r.URL.Path, "/audio/transcriptions"):
		_ = r.ParseMultipartForm(4 << 20)
		f.mu.Lock()
		f.attempts++
		status, noText := f.status, f.noText
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		f.model = r.FormValue("model")
		f.language = r.FormValue("language")
		f.mu.Unlock()

		if status != 0 {
			http.Error(w, "server is busy", status)
			return
		}
		if noText {
			_ = json.NewEncoder(w).Encode(map[string]string{})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "hello "})

	default:
		http.NotFound(w, r)
	}
}

func newTestClient(t *testing.T, handler http.Handler) (*Client, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	client := New(server.URL, "secret")
	client.backoff = 0
	return client, server
}

func TestModelsAndTranscribe(t *testing.T) {
	fake := &fakeServer{}
	client, _ := newTestClient(t, fake)

	models, err := client.Models(context.Background())
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	if len(models) != 2 || models[0].ID != "Systran/faster-whisper-base" || !models[0].Installed {
		t.Fatalf("models = %+v", models)
	}

	text, err := client.Transcribe(context.Background(), engine.Request{
		Filename: "a.ogg",
		Data:     []byte("x"),
		Model:    "Systran/faster-whisper-base",
		Language: "en",
	})
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text != "hello " {
		t.Fatalf("text = %q", text)
	}
	if fake.model != "Systran/faster-whisper-base" || fake.language != "en" {
		t.Fatalf("sent model %q language %q", fake.model, fake.language)
	}

	for _, got := range fake.auth {
		if got != "Bearer secret" {
			t.Fatalf("auth header = %q", got)
		}
	}
}

func TestEmptyLanguageIsNotSent(t *testing.T) {
	fake := &fakeServer{}
	client, _ := newTestClient(t, fake)

	if _, err := client.Transcribe(context.Background(), engine.Request{Filename: "a.ogg", Data: []byte("x"), Model: "m"}); err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if fake.language != "" {
		t.Fatalf("language field = %q, want none", fake.language)
	}
}

func TestBaseURLWithAndWithoutV1(t *testing.T) {
	cases := map[string]string{
		"http://host:8000":       "http://host:8000/v1",
		"http://host:8000/":      "http://host:8000/v1",
		"http://host:8000/v1":    "http://host:8000/v1",
		"http://host:8000/v1/":   "http://host:8000/v1",
		"  http://host:8000/v1 ": "http://host:8000/v1",
	}
	for raw, want := range cases {
		if got := baseURLFor(raw); got != want {
			t.Fatalf("baseURLFor(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestTranscriptionWithoutATextFieldIsAnError(t *testing.T) {
	fake := &fakeServer{noText: true}
	client, _ := newTestClient(t, fake)

	_, err := client.Transcribe(context.Background(), engine.Request{Filename: "a.ogg", Data: []byte("x"), Model: "m"})
	if err == nil {
		t.Fatal("want an error when the reply has no text")
	}
	if fake.attempts != 3 {
		t.Fatalf("attempts = %d, want 3 retries", fake.attempts)
	}
}

func TestTranscribeRetriesServerErrors(t *testing.T) {
	fake := &fakeServer{status: http.StatusServiceUnavailable}
	client, _ := newTestClient(t, fake)

	_, err := client.Transcribe(context.Background(), engine.Request{Filename: "a.ogg", Data: []byte("x"), Model: "m"})
	if err == nil {
		t.Fatal("want an error after every attempt failed")
	}
	if fake.attempts != 3 {
		t.Fatalf("attempts = %d, want 3", fake.attempts)
	}
}

func TestTranscribeDoesNotRetryClientErrors(t *testing.T) {
	fake := &fakeServer{status: http.StatusBadRequest}
	client, _ := newTestClient(t, fake)

	_, err := client.Transcribe(context.Background(), engine.Request{Filename: "a.ogg", Data: []byte("x"), Model: "m"})
	if err == nil {
		t.Fatal("want an error")
	}
	if fake.attempts != 1 {
		t.Fatalf("attempts = %d, want 1", fake.attempts)
	}
}

func TestFailuresCarryAUserMessage(t *testing.T) {
	fake := &fakeServer{status: http.StatusBadRequest}
	client, _ := newTestClient(t, fake)

	_, err := client.Transcribe(context.Background(), engine.Request{Filename: "a.ogg", Data: []byte("x"), Model: "m"})

	var failure *engine.Failure
	if !errors.As(err, &failure) {
		t.Fatalf("error %T is not an engine.Failure", err)
	}
	if !strings.Contains(failure.Message(), "400") {
		t.Fatalf("message = %q, want the server status", failure.Message())
	}
}

func TestNoAuthorizationHeaderWithoutAKey(t *testing.T) {
	fake := &fakeServer{}
	client, _ := newTestClient(t, fake)
	client.apiKey = ""

	if _, err := client.Models(context.Background()); err != nil {
		t.Fatalf("models: %v", err)
	}
	if len(fake.auth) != 1 || fake.auth[0] != "" {
		t.Fatalf("auth header = %q, want none", fake.auth)
	}
}

func TestModelListFailureIsAnEngineFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, io.ErrUnexpectedEOF.Error(), http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)

	client := New(server.URL, "")
	if _, err := client.Models(context.Background()); err == nil {
		t.Fatal("want an error for a failing model list")
	} else {
		var failure *engine.Failure
		if !errors.As(err, &failure) {
			t.Fatalf("error %T is not an engine.Failure", err)
		}
	}
}
