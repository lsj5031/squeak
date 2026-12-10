// Package hex transcribes with the local `hex` command line tool.
package hex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/lsj5031/squeak/internal/engine"
)

// DefaultTimeout is generous because a long video can take minutes.
const DefaultTimeout = 30 * time.Minute

// Runner runs the hex program and returns what it printed.
// It is a function so tests can answer without the real tool.
type Runner func(ctx context.Context, args ...string) (stdout, stderr string, code int, err error)

// Client runs transcribe and model list through the hex program.
type Client struct {
	bin     string
	runner  Runner
	timeout time.Duration
}

// New builds a client for the hex program at bin.
func New(bin string) *Client {
	return &Client{bin: bin, runner: execRunner(bin), timeout: DefaultTimeout}
}

// NewWithRunner builds a client that uses runner instead of running hex.
func NewWithRunner(runner Runner) *Client {
	return &Client{runner: runner, timeout: DefaultTimeout}
}

// Name implements engine.Engine.
func (c *Client) Name() string {
	return "hex"
}

// Models lists every model Hex knows, installed or not.
func (c *Client) Models(ctx context.Context) ([]engine.Model, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	stdout, stderr, code, err := c.runner(ctx, "model", "list", "--json")
	if err != nil {
		return nil, runFailure(ctx, err)
	}
	if code != 0 {
		return nil, failureFrom(stdout, stderr, code, "")
	}

	var reply struct {
		Status string `json:"status"`
		Models []struct {
			ID        string   `json:"id"`
			Name      string   `json:"name"`
			Languages []string `json:"languages"`
			Installed bool     `json:"installed"`
			Selected  bool     `json:"selected"`
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte(stdout), &reply); err != nil {
		return nil, &engine.Failure{Detail: "hex model list did not return JSON"}
	}

	models := make([]engine.Model, 0, len(reply.Models))
	for _, m := range reply.Models {
		models = append(models, engine.Model{
			ID:        m.ID,
			Name:      m.Name,
			Languages: m.Languages,
			Installed: m.Installed,
			Selected:  m.Selected,
		})
	}
	return models, nil
}

// Transcribe asks hex for the text of one file. Hex splits long files itself,
// so the whole file is passed once. A file on disk is passed by its path, so
// it is not copied.
func (c *Client) Transcribe(ctx context.Context, req engine.Request) (string, error) {
	name := req.Path
	if name == "" {
		if len(req.Data) == 0 {
			return "", &engine.Failure{Detail: "the file is empty"}
		}

		ext := filepath.Ext(req.Filename)
		if ext == "" {
			ext = ".wav"
		}
		temp, err := writeTemp(req.Data, ext)
		if err != nil {
			return "", &engine.Failure{Detail: "could not write a temporary file"}
		}
		defer os.Remove(temp)
		name = temp
	}

	args := []string{"transcribe", name}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.Language != "" {
		args = append(args, "--language", req.Language)
	}
	args = append(args, "--json")

	runCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	stdout, stderr, code, err := c.runner(runCtx, args...)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if runCtx.Err() != nil {
			return "", &engine.Failure{Detail: "hex took too long and was stopped"}
		}
		return "", &engine.Failure{Detail: "could not run hex"}
	}

	switch code {
	case 0:
	case 3:
		return "", &engine.Failure{Kind: engine.KindNotRunning}
	case 4:
		return "", &engine.Failure{Kind: engine.KindNoSpeech}
	case 130:
		return "", &engine.Failure{Detail: "hex stopped before it finished"}
	default:
		return "", failureFrom(stdout, stderr, code, req.Model)
	}

	var reply struct {
		Status string  `json:"status"`
		Text   *string `json:"text"`
	}
	if err := json.Unmarshal([]byte(stdout), &reply); err != nil || reply.Text == nil {
		return "", failureFrom(stdout, stderr, code, req.Model)
	}
	return *reply.Text, nil
}

func writeTemp(data []byte, ext string) (string, error) {
	file, err := os.CreateTemp("", "squeak-*"+ext)
	if err != nil {
		return "", err
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		os.Remove(file.Name())
		return "", err
	}
	if err := file.Close(); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

// failureFrom reads the JSON error reply, or falls back to the last lines of
// stderr. It never includes a Go error.
func failureFrom(stdout, stderr string, code int, model string) *engine.Failure {
	switch code {
	case 3:
		return &engine.Failure{Kind: engine.KindNotRunning}
	case 4:
		return &engine.Failure{Kind: engine.KindNoSpeech}
	}

	var reply struct {
		Status  string `json:"status"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(stdout), &reply); err == nil && reply.Status == "error" {
		switch reply.Code {
		case "model-unavailable":
			return &engine.Failure{Kind: engine.KindModelUnavailable, Model: model, Detail: reply.Message}
		case "no-speech":
			return &engine.Failure{Kind: engine.KindNoSpeech}
		case "not-running":
			return &engine.Failure{Kind: engine.KindNotRunning}
		}
		if reply.Message != "" {
			return &engine.Failure{Detail: reply.Message}
		}
	}

	detail := lastLines(stderr, 2)
	if detail == "" {
		detail = fmt.Sprintf("hex failed with exit code %d", code)
	}
	return &engine.Failure{Detail: detail}
}

func runFailure(ctx context.Context, err error) *engine.Failure {
	if ctx.Err() != nil {
		return &engine.Failure{Detail: "hex took too long and was stopped"}
	}
	return &engine.Failure{Detail: "could not run hex"}
}

// lastLines returns the last n lines of text, joined with a space.
func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return ""
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.TrimSpace(strings.Join(lines, " "))
}

func execRunner(bin string) Runner {
	return func(ctx context.Context, args ...string) (string, string, int, error) {
		cmd := exec.CommandContext(ctx, bin, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		err := cmd.Run()
		if ctx.Err() != nil {
			return stdout.String(), stderr.String(), -1, ctx.Err()
		}

		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return stdout.String(), stderr.String(), exitErr.ExitCode(), nil
		}
		if err != nil {
			return stdout.String(), stderr.String(), -1, err
		}
		return stdout.String(), stderr.String(), 0, nil
	}
}
