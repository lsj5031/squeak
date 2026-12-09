package whisper

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestBaseURLWithAndWithoutV1(t *testing.T) {
	cases := map[string]string{
		"plain host":     "http://localhost:18000",
		"trailing slash": "http://localhost:18000/",
		"with v1":        "http://localhost:18000/v1",
		"with v1 slash":  "http://localhost:18000/v1/",
	}

	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			var gotPath string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "m"}}})
			}))
			defer server.Close()

			client := New(server.URL+strings.TrimPrefix(raw, "http://localhost:18000"), "")
			if _, err := client.Models(context.Background()); err != nil {
				t.Fatalf("models: %v", err)
			}
			if gotPath != "/v1/models" {
				t.Fatalf("path = %q, want /v1/models", gotPath)
			}
		})
	}
}

func TestTranscriptionWithoutATextFieldIsAnError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"result": "hello"})
	}))
	defer server.Close()

	client := New(server.URL, "")
	if _, err := client.Transcribe(context.Background(), "a.ogg", []byte("data"), "m", ""); err == nil {
		t.Fatal("want an error when the response has no text field")
	}
}

func TestNoAuthorizationHeaderWithoutAKey(t *testing.T) {
	var gotAuth string
	hadAuth := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, hadAuth = r.Header.Get("Authorization"), r.Header.Values("Authorization") != nil
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{}})
	}))
	defer server.Close()

	client := New(server.URL, "")
	if _, err := client.Models(context.Background()); err != nil {
		t.Fatalf("models: %v", err)
	}
	if hadAuth || gotAuth != "" {
		t.Fatalf("authorization header = %q, want none", gotAuth)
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
