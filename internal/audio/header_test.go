package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
	"time"
)

// makeWAVWithExtras builds a WAV whose header is longer than 44 bytes: an
// 18-byte fmt chunk and an odd-sized LIST chunk come before the data.
func makeWAVWithExtras(sampleRate, seconds int) []byte {
	const blockAlign = 2
	payload := make([]byte, sampleRate*seconds*blockAlign)

	var body bytes.Buffer
	body.WriteString("WAVE")

	var format bytes.Buffer
	format.WriteString("fmt ")
	_ = binary.Write(&format, binary.LittleEndian, uint32(18))
	_ = binary.Write(&format, binary.LittleEndian, uint16(1))
	_ = binary.Write(&format, binary.LittleEndian, uint16(1))
	_ = binary.Write(&format, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&format, binary.LittleEndian, uint32(sampleRate*blockAlign))
	_ = binary.Write(&format, binary.LittleEndian, uint16(blockAlign))
	_ = binary.Write(&format, binary.LittleEndian, uint16(16))
	_ = binary.Write(&format, binary.LittleEndian, uint16(0))
	body.Write(format.Bytes())

	var list bytes.Buffer
	list.WriteString("LIST")
	_ = binary.Write(&list, binary.LittleEndian, uint32(5))
	list.WriteString("INFOx")
	list.WriteByte(0) // padding to an even length
	body.Write(list.Bytes())

	var data bytes.Buffer
	data.WriteString("data")
	_ = binary.Write(&data, binary.LittleEndian, uint32(len(payload)))
	data.Write(payload)
	body.Write(data.Bytes())

	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}

func TestSplitWAVHandlesALongHeader(t *testing.T) {
	data := makeWAVWithExtras(8000, 2)

	chunks, err := Split(data, "note.wav", Options{Window: time.Second, Overlap: 200 * time.Millisecond})
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	if len(chunks) != 3 {
		t.Fatalf("got %d chunks, want 3", len(chunks))
	}

	first, err := parseWAV(chunks[0].Data)
	if err != nil {
		t.Fatalf("first chunk: %v", err)
	}
	if first.dataLen != 8000*2 {
		t.Fatalf("first chunk holds %d bytes, want one second", first.dataLen)
	}
	if len(chunks[0].Data) != 44+first.dataLen {
		t.Fatalf("chunk is %d bytes, header plus data is %d", len(chunks[0].Data), 44+first.dataLen)
	}
}

func TestSplitOggRejectsATruncatedFile(t *testing.T) {
	data := readFixture(t)

	_, err := Split(data[:len(data)-10], "voice.ogg", Options{Window: time.Second, Overlap: 200 * time.Millisecond})
	if err == nil {
		t.Fatal("want an error for a cut file")
	}
	if errors.Is(err, ErrUnsupported) {
		t.Fatal("a cut file must not be sent to the server whole")
	}
}

func TestNoChunkIsEmpty(t *testing.T) {
	opt := Options{Window: time.Second, Overlap: 200 * time.Millisecond}

	oggChunks, err := Split(readFixture(t), "voice.ogg", opt)
	if err != nil {
		t.Fatalf("ogg: %v", err)
	}
	for i, chunk := range oggChunks {
		if len(chunk.Data) == 0 {
			t.Fatalf("ogg chunk %d is empty", i)
		}
		pages, err := parseOggPages(chunk.Data)
		if err != nil {
			t.Fatalf("ogg chunk %d: %v", i, err)
		}
		if last := pages[len(pages)-1]; last.granule <= 0 {
			t.Fatalf("ogg chunk %d holds no audio (granule %d)", i, last.granule)
		}
	}

	wavChunks, err := Split(makeWAV(8000, 2), "note.wav", opt)
	if err != nil {
		t.Fatalf("wav: %v", err)
	}
	for i, chunk := range wavChunks {
		info, err := parseWAV(chunk.Data)
		if err != nil {
			t.Fatalf("wav chunk %d: %v", i, err)
		}
		if info.dataLen == 0 {
			t.Fatalf("wav chunk %d holds no samples", i)
		}
	}
}
