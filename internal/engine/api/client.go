// Package api transcribes through an OpenAI-compatible Whisper server.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/lsj5031/squeak/internal/engine"
)

// Error is a failed call. Retryable marks 429, 5xx and network problems.
type Error struct {
	Status    int
	Message   string
	Retryable bool
}

func (e *Error) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("whisper: %d %s", e.Status, e.Message)
	}
	return "whisper: " + e.Message
}

// Client calls the Whisper server.
type Client struct {
	baseURL  string
	apiKey   string
	http     *http.Client
	attempts int
	backoff  time.Duration
}

// New builds a client for baseURL, for example http://localhost:18000/v1.
// A URL with or without the trailing /v1 works.
func New(baseURL, apiKey string) *Client {
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 4 * time.Minute,
		ExpectContinueTimeout: time.Second,
		MaxIdleConnsPerHost:   4,
	}

	return &Client{
		baseURL:  baseURLFor(baseURL),
		apiKey:   apiKey,
		http:     &http.Client{Timeout: 5 * time.Minute, Transport: transport},
		attempts: 3,
		backoff:  time.Second,
	}
}

// Name implements engine.Engine.
func (c *Client) Name() string {
	return "api"
}

// baseURLFor always returns the .../v1 form of a server URL.
func baseURLFor(raw string) string {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	if strings.HasSuffix(base, "/v1") {
		return base
	}
	return base + "/v1"
}

// Models lists the models the server offers. Every one is ready to use.
func (c *Client) Models(ctx context.Context) ([]engine.Model, error) {
	ids, err := c.modelIDs(ctx)
	if err != nil {
		return nil, failure(err)
	}

	models := make([]engine.Model, 0, len(ids))
	for _, id := range ids {
		models = append(models, engine.Model{ID: id, Installed: true})
	}
	return models, nil
}

// Transcribe sends one file and returns its text.
func (c *Client) Transcribe(ctx context.Context, req engine.Request) (string, error) {
	text, err := c.transcribe(ctx, req.Filename, req.Data, req.Model, req.Language)
	if err != nil {
		return "", failure(err)
	}
	return text, nil
}

func (c *Client) modelIDs(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	c.authorize(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &Error{Message: err.Error(), Retryable: true}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp)
	}

	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, &Error{Message: "decode models: " + err.Error(), Retryable: true}
	}

	models := make([]string, 0, len(payload.Data))
	for _, m := range payload.Data {
		if m.ID != "" {
			models = append(models, m.ID)
		}
	}
	return models, nil
}

// transcribe sends one audio file and returns its text.
// It retries a few times when the server is busy or down.
func (c *Client) transcribe(ctx context.Context, filename string, data []byte, model, language string) (string, error) {
	var last error
	for attempt := 1; attempt <= c.attempts; attempt++ {
		text, err := c.transcribeOnce(ctx, filename, data, model, language)
		if err == nil {
			return text, nil
		}
		last = err

		var apiErr *Error
		if !errors.As(err, &apiErr) || !apiErr.Retryable {
			return "", err
		}
		if attempt == c.attempts {
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(c.backoff * time.Duration(attempt)):
		}
	}
	return "", last
}

func (c *Client) transcribeOnce(ctx context.Context, filename string, data []byte, model, language string) (string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)

	if err := form.WriteField("model", model); err != nil {
		return "", err
	}
	if language != "" {
		if err := form.WriteField("language", language); err != nil {
			return "", err
		}
	}
	part, err := form.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := form.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/audio/transcriptions", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	c.authorize(req)

	resp, err := c.http.Do(req)
	if err != nil {
		return "", &Error{Message: err.Error(), Retryable: true}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", statusError(resp)
	}

	var payload struct {
		Text *string `json:"text"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", &Error{Message: "decode transcription: " + err.Error(), Retryable: true}
	}
	if payload.Text == nil {
		// A 200 without the field is not an empty transcription.
		return "", &Error{Message: "the response has no text field", Retryable: true}
	}
	return *payload.Text, nil
}

func (c *Client) authorize(req *http.Request) {
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
}

// failure turns any error into the message the bot shows.
func failure(err error) error {
	var already *engine.Failure
	if errors.As(err, &already) {
		return already
	}
	return &engine.Failure{Kind: engine.KindFailed, Detail: err.Error()}
}

func statusError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = resp.Status
	}
	return &Error{
		Status:    resp.StatusCode,
		Message:   msg,
		Retryable: resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500,
	}
}
