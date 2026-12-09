package hex

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/lsj5031/squeak/internal/engine"
)

// stub records the arguments and answers with canned output.
type stub struct {
	stdout string
	stderr string
	code   int
	err    error

	args []string
	// path is the temporary file at the time hex ran.
	path string
	data []byte
}

func (s *stub) run(ctx context.Context, args ...string) (string, string, int, error) {
	s.args = args
	if len(args) > 1 {
		s.path = args[1]
		s.data, _ = os.ReadFile(s.path)
	}
	return s.stdout, s.stderr, s.code, s.err
}

func request() engine.Request {
	return engine.Request{Filename: "talk.mp3", Data: []byte("bytes"), Model: "cohere_transcribe_2", Language: "en"}
}

func TestTranscribeParsesTheJSONReply(t *testing.T) {
	s := &stub{stdout: `{"version":6,"status":"transcript","text":"hello there"}`}
	client := NewWithRunner(s.run)

	text, err := client.Transcribe(context.Background(), request())
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text != "hello there" {
		t.Fatalf("text = %q", text)
	}
}

func TestTranscribeArgumentsAndTempFile(t *testing.T) {
	s := &stub{stdout: `{"status":"transcript","text":"ok"}`}
	client := NewWithRunner(s.run)

	if _, err := client.Transcribe(context.Background(), request()); err != nil {
		t.Fatalf("transcribe: %v", err)
	}

	want := []string{"transcribe", s.path, "--model", "cohere_transcribe_2", "--language", "en", "--json"}
	if strings.Join(s.args, " ") != strings.Join(want, " ") {
		t.Fatalf("args = %q, want %q", s.args, want)
	}
	if !strings.HasSuffix(s.path, ".mp3") {
		t.Fatalf("temp file %q has no .mp3 suffix", s.path)
	}
	if string(s.data) != "bytes" {
		t.Fatalf("temp file holds %q", s.data)
	}
	if _, err := os.Stat(s.path); !os.IsNotExist(err) {
		t.Fatalf("temp file %q was not removed: %v", s.path, err)
	}
}

func TestTranscribeLeavesOutEmptySettings(t *testing.T) {
	s := &stub{stdout: `{"status":"transcript","text":"ok"}`}
	client := NewWithRunner(s.run)

	req := request()
	req.Model = ""
	req.Language = ""
	if _, err := client.Transcribe(context.Background(), req); err != nil {
		t.Fatalf("transcribe: %v", err)
	}

	joined := strings.Join(s.args, " ")
	if strings.Contains(joined, "--model") || strings.Contains(joined, "--language") {
		t.Fatalf("args = %q, want no model or language flag", s.args)
	}
}

func TestTranscribeExitCodes(t *testing.T) {
	cases := []struct {
		name string
		stub *stub
		want engine.Kind
		text string
	}{
		{
			name: "no speech",
			stub: &stub{code: 4},
			want: engine.KindNoSpeech,
			text: "No speech found in that file.",
		},
		{
			name: "hex not running",
			stub: &stub{code: 3},
			want: engine.KindNotRunning,
			text: "Hex is not running.",
		},
		{
			name: "model unavailable",
			stub: &stub{code: 1, stdout: `{"version":6,"status":"error","code":"model-unavailable","message":"nope"}`},
			want: engine.KindModelUnavailable,
			text: "hex model install cohere_transcribe_2",
		},
		{
			name: "other failure",
			stub: &stub{code: 1, stderr: "first line\nsecond line\nthird line\n"},
			want: engine.KindFailed,
			text: "second line third line",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := NewWithRunner(tc.stub.run)

			_, err := client.Transcribe(context.Background(), request())

			var failure *engine.Failure
			if err == nil {
				t.Fatal("want an error")
			}
			if !errors.As(err, &failure) {
				t.Fatalf("error %T is not an engine.Failure", err)
			}
			if failure.Kind != tc.want {
				t.Fatalf("kind = %v, want %v", failure.Kind, tc.want)
			}
			if !strings.Contains(failure.Message(), tc.text) {
				t.Fatalf("message = %q, want %q", failure.Message(), tc.text)
			}
		})
	}
}

func TestTranscribeRemovesTheTempFileOnFailure(t *testing.T) {
	s := &stub{code: 4}
	client := NewWithRunner(s.run)

	if _, err := client.Transcribe(context.Background(), request()); err == nil {
		t.Fatal("want an error")
	}
	if _, err := os.Stat(s.path); !os.IsNotExist(err) {
		t.Fatalf("temp file %q was not removed: %v", s.path, err)
	}
}

func TestModelsParsesTheList(t *testing.T) {
	s := &stub{stdout: `{"version":6,"status":"models","models":[
		{"id":"cohere_transcribe_2","name":"Cohere","languages":["en","de"],"installed":true,"selected":true},
		{"id":"parakeet_v2","name":"Parakeet","languages":["en"],"installed":false,"selected":false}
	]}`}
	client := NewWithRunner(s.run)

	models, err := client.Models(context.Background())
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("got %d models", len(models))
	}
	if models[0].ID != "cohere_transcribe_2" || !models[0].Selected || len(models[0].Languages) != 2 {
		t.Fatalf("first model = %+v", models[0])
	}
	if models[1].Installed {
		t.Fatalf("second model should not be installed")
	}
	if got := strings.Join(s.args, " "); got != "model list --json" {
		t.Fatalf("args = %q", got)
	}
}

func TestModelsReportsNotRunning(t *testing.T) {
	client := NewWithRunner(func(ctx context.Context, args ...string) (string, string, int, error) {
		return "", "", 3, nil
	})

	_, err := client.Models(context.Background())

	var failure *engine.Failure
	if !errors.As(err, &failure) || failure.Kind != engine.KindNotRunning {
		t.Fatalf("error = %v, want a not-running failure", err)
	}
}

func TestOtherKindsAreNeverRaw(t *testing.T) {
	client := NewWithRunner(func(ctx context.Context, args ...string) (string, string, int, error) {
		return "", "", 1, nil
	})

	_, err := client.Transcribe(context.Background(), request())
	if err == nil || strings.Contains(err.Error(), "%!") {
		t.Fatalf("error = %v", err)
	}
	var failure *engine.Failure
	if !errors.As(err, &failure) {
		t.Fatalf("error %T is not an engine.Failure", err)
	}
}
