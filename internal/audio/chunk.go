// Package audio cuts long recordings into pieces the Whisper server can take
// one at a time. It never decodes or re-encodes audio.
package audio

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Options controls the chunk windows.
type Options struct {
	Window  time.Duration
	Overlap time.Duration
}

// DefaultOptions splits into one-minute pieces that overlap by two seconds.
func DefaultOptions() Options {
	return Options{Window: time.Minute, Overlap: 2 * time.Second}
}

// ErrUnsupported means the format cannot be cut without a decoder. The
// caller then sends the file whole.
var ErrUnsupported = errors.New("audio: format is not chunked")

// Chunk is one piece ready to upload.
type Chunk struct {
	Name string
	Data []byte
}

// Supports reports whether Split can cut this file name without a decoder.
// Every other format is sent whole.
func Supports(filename string) bool {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".ogg", ".oga", ".opus", ".wav":
		return true
	}
	return false
}

// Split cuts data into chunks. It returns ErrUnsupported for formats that
// need a real decoder.
func Split(data []byte, filename string, opt Options) ([]Chunk, error) {
	if opt.Window <= 0 {
		return nil, fmt.Errorf("audio: window must be positive")
	}
	if opt.Overlap < 0 || opt.Overlap >= opt.Window {
		return nil, fmt.Errorf("audio: overlap must be smaller than the window")
	}

	switch strings.ToLower(filepath.Ext(filename)) {
	case ".ogg", ".oga", ".opus":
		return splitOgg(data, filename, opt)
	case ".wav":
		return splitWAV(data, filename, opt)
	}
	return nil, ErrUnsupported
}

// segment is one window, counted in samples or frames.
type segment struct {
	start, end int64
}

func segments(total, window, step int64) []segment {
	if total <= 0 || window <= 0 || step <= 0 {
		return nil
	}
	var out []segment
	for start := int64(0); ; start += step {
		end := start + window
		if end > total {
			end = total
		}
		out = append(out, segment{start: start, end: end})
		if end >= total {
			break
		}
	}
	return out
}

// samples converts a duration to a count at rate.
func samples(d time.Duration, rate int64) int64 {
	return int64(d) * rate / int64(time.Second)
}

// chunkName makes a file name the server can use, for example
// "voice-p2.ogg".
func chunkName(filename string, index int, ext string) string {
	base := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	if base == "" {
		base = "audio"
	}
	return fmt.Sprintf("%s-p%d%s", base, index+1, ext)
}
