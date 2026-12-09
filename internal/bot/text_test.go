package bot

import (
	"strings"
	"testing"
)

func TestUnits(t *testing.T) {
	cases := map[string]int{
		"":      0,
		"hello": 5,
		"héllo": 5,
		"🙂":     2,
		"a🙂b":   4,
	}
	for text, want := range cases {
		if got := units(text); got != want {
			t.Fatalf("units(%q) = %d, want %d", text, got, want)
		}
	}
}

func TestFirstChunkCutsAtASpace(t *testing.T) {
	text := strings.Repeat("word ", 10)
	got := firstChunk(text, 12)
	if got != "word word " {
		t.Fatalf("got %q, want %q", got, "word word ")
	}
	if units(got) > 12 {
		t.Fatalf("%q is longer than 12 units", got)
	}
}

func TestFirstChunkKeepsSurrogatePairsWhole(t *testing.T) {
	if got := firstChunk("🙂🙂🙂", 3); got != "🙂" {
		t.Fatalf("got %q, want one emoji", got)
	}
}

func TestFirstChunkShortTextIsUnchanged(t *testing.T) {
	if got := firstChunk("short", 100); got != "short" {
		t.Fatalf("got %q", got)
	}
}
