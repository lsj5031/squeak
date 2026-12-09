package whisper

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestModelsAndTranscribe(t *testing.T) {
	var gotModel, gotLanguage, gotAuth string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]string{{"id": "Systran/faster-whisper-small"}, {"id": ""}},
			})
		case "/v1/audio/transcriptions":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("parse form: %v", err)
			}
			gotModel = r.FormValue("model")
			gotLanguage = r.FormValue("language")
			gotAuth = r.Header.Get("Authorization")
			_ = json.NewEncoder(w).Encode(map[string]string{"text": " hello "})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := New(server.URL+"/v1", "secret")

	models, err := client.Models(context.Background())
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	if len(models) != 1 || models[0] != "Systran/faster-whisper-small" {
		t.Fatalf("models = %v", models)
	}

	text, err := client.Transcribe(context.Background(), "a.ogg", []byte("ogg data"), "small", "de")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text != " hello " {
		t.Fatalf("text = %q", text)
	}
	if gotModel != "small" || gotLanguage != "de" {
		t.Fatalf("server saw model %q and language %q", gotModel, gotLanguage)
	}
	if gotAuth != "Bearer secret" {
		t.Fatalf("authorization = %q", gotAuth)
	}
}

func TestTranscribeRetriesServerErrors(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "finally"})
	}))
	defer server.Close()

	client := New(server.URL, "")
	client.backoff = time.Millisecond

	text, err := client.Transcribe(context.Background(), "a.ogg", []byte("data"), "m", "")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text != "finally" || calls != 3 {
		t.Fatalf("text = %q after %d calls", text, calls)
	}
}

func TestTranscribeDoesNotRetryClientErrors(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, "bad audio", http.StatusBadRequest)
	}))
	defer server.Close()

	client := New(server.URL, "")
	client.backoff = time.Millisecond

	_, err := client.Transcribe(context.Background(), "a.ogg", []byte("data"), "m", "")
	if err == nil {
		t.Fatal("want an error")
	}
	if calls != 1 {
		t.Fatalf("made %d calls, want 1", calls)
	}
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Retryable {
		t.Fatalf("error %v should not be retryable", err)
	}
}
