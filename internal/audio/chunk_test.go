package audio

import (
	"errors"
	"testing"
	"time"
)

func TestSegments(t *testing.T) {
	cases := []struct {
		name                string
		total, window, step int64
		want                []segment
	}{
		{"empty", 0, 100, 80, nil},
		{"shorter than a window", 50, 100, 80, []segment{{0, 50}}},
		{"exactly one window", 100, 100, 80, []segment{{0, 100}}},
		{"three windows with overlap", 130, 60, 58, []segment{{0, 60}, {58, 118}, {116, 130}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := segments(tc.total, tc.window, tc.step)
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestDefaultOptionsAreOneMinuteWithTwoSecondsOverlap(t *testing.T) {
	opt := DefaultOptions()
	if opt.Window != time.Minute {
		t.Fatalf("window = %s, want 1m", opt.Window)
	}
	if opt.Overlap != 2*time.Second {
		t.Fatalf("overlap = %s, want 2s", opt.Overlap)
	}

	window := samples(opt.Window, opusRate)
	step := samples(opt.Window-opt.Overlap, opusRate)
	if window != 60*opusRate {
		t.Fatalf("window samples = %d, want %d", window, 60*opusRate)
	}
	if step != 58*opusRate {
		t.Fatalf("step samples = %d, want %d", step, 58*opusRate)
	}

	got := segments(150*opusRate, window, step)
	want := []segment{
		{0, 60 * opusRate},
		{58 * opusRate, 118 * opusRate},
		{116 * opusRate, 150 * opusRate},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestSplitRejectsUnsupportedFormats(t *testing.T) {
	for _, name := range []string{"song.mp3", "clip.m4a", "recording.flac", "noext"} {
		if _, err := Split([]byte("data"), name, DefaultOptions()); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("%s: got %v, want ErrUnsupported", name, err)
		}
	}
}

func TestSplitRejectsBadOptions(t *testing.T) {
	if _, err := Split([]byte("data"), "a.wav", Options{Window: time.Second, Overlap: time.Second}); err == nil {
		t.Fatal("want an error when overlap equals the window")
	}
}
