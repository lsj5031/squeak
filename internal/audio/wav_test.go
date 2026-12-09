package audio

import (
	"encoding/binary"
	"testing"
	"time"
)

// makeWAV builds a mono 16-bit PCM file of the given length.
func makeWAV(sampleRate, seconds int) []byte {
	samples := sampleRate * seconds
	payload := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		binary.LittleEndian.PutUint16(payload[i*2:], uint16(i))
	}

	info := wavInfo{format: 1, channels: 1, sampleRate: uint32(sampleRate), blockAlign: 2, bitsPerSample: 16}
	out := make([]byte, 44+len(payload))
	writeWAVHeader(out[:44], info, int64(len(payload)))
	copy(out[44:], payload)
	return out
}

func TestSplitWAVSlicesPCM(t *testing.T) {
	data := makeWAV(8000, 2)

	chunks, err := Split(data, "note.wav", Options{Window: time.Second, Overlap: 200 * time.Millisecond})
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	if len(chunks) != 3 {
		t.Fatalf("got %d chunks, want 3", len(chunks))
	}

	for i, chunk := range chunks {
		info, err := parseWAV(chunk.Data)
		if err != nil {
			t.Fatalf("chunk %d: %v", i, err)
		}
		if info.format != 1 || info.channels != 1 || info.sampleRate != 8000 {
			t.Fatalf("chunk %d has header %+v", i, info)
		}
		if info.dataLen != len(chunk.Data)-44 {
			t.Fatalf("chunk %d: data length %d, payload %d", i, info.dataLen, len(chunk.Data)-44)
		}
	}

	first, err := parseWAV(chunks[0].Data)
	if err != nil {
		t.Fatal(err)
	}
	if want := 8000 * 2; first.dataLen != want {
		t.Fatalf("first chunk holds %d bytes, want %d (one second)", first.dataLen, want)
	}

	last, err := parseWAV(chunks[len(chunks)-1].Data)
	if err != nil {
		t.Fatal(err)
	}
	if want := 16000 - 12800; last.dataLen != want*2 {
		t.Fatalf("last chunk holds %d bytes, want %d", last.dataLen, want*2)
	}
}

func TestSplitWAVRejectsFloat(t *testing.T) {
	data := makeWAV(8000, 1)
	binary.LittleEndian.PutUint16(data[20:], 3) // IEEE float
	if _, err := Split(data, "note.wav", DefaultOptions()); err == nil {
		t.Fatal("want an error for a non-PCM WAV file")
	}
}
