// Package engine defines the transcription backend the bot talks to.
package engine

import (
	"context"
	"fmt"
)

// Model is one transcription model an engine offers.
type Model struct {
	ID        string
	Name      string
	Languages []string
	Installed bool
	Selected  bool
}

// Request is one file to transcribe.
type Request struct {
	Filename string
	// Data holds a small file in memory.
	Data []byte
	// Path points at the same file on disk. When it is set, the engine reads
	// the file instead of Data, so a large file never sits in memory. The
	// owner of the file deletes it; the engine must leave it alone.
	Path string
	// Model is empty when the engine should use its own choice.
	Model string
	// Language is empty for auto-detect.
	Language string
}

// Engine turns audio into text.
type Engine interface {
	// Name is "api" or "hex".
	Name() string
	// Models lists the models a user can pick.
	Models(ctx context.Context) ([]Model, error)
	// Transcribe returns the text of one file.
	Transcribe(ctx context.Context, req Request) (string, error)
}

// Kind says how a failure should be shown.
type Kind int

const (
	// KindFailed is any other failure.
	KindFailed Kind = iota
	// KindNoSpeech means the file had nothing to transcribe.
	KindNoSpeech
	// KindNotRunning means the helper program is not running.
	KindNotRunning
	// KindModelUnavailable means the model is not installed.
	KindModelUnavailable
)

// Failure is an error with a message that is safe to send to the user.
// It never carries a raw Go error.
type Failure struct {
	Kind   Kind
	Model  string
	Detail string
}

func (f *Failure) Error() string {
	return f.Message()
}

// Message is the text the bot sends to the user.
func (f *Failure) Message() string {
	switch f.Kind {
	case KindNoSpeech:
		return "No speech found in that file."
	case KindNotRunning:
		return "Hex is not running."
	case KindModelUnavailable:
		if f.Model != "" {
			return fmt.Sprintf("The model %s is not installed. Run `hex model install %s` and try again.", f.Model, f.Model)
		}
		return "That model is not installed. Run `hex model install <id>` and try again."
	}
	if f.Detail != "" {
		return "Transcription failed: " + f.Detail
	}
	return "Transcription failed."
}
