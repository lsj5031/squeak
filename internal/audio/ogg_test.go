package audio

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
	"time"
)

func readFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/voice.ogg")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

func TestSplitOggRepackagesPages(t *testing.T) {
	data := readFixture(t)
	chunks, err := Split(data, "voice.ogg", Options{Window: time.Second, Overlap: 200 * time.Millisecond})
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	if len(chunks) < 3 {
		t.Fatalf("got %d chunks, want at least 3", len(chunks))
	}

	for i, chunk := range chunks {
		checkPageCRCs(t, chunk.Data)

		pages, err := parseOggPages(chunk.Data)
		if err != nil {
			t.Fatalf("chunk %d: %v", i, err)
		}
		if pages[0].headerType&flagBOS == 0 {
			t.Errorf("chunk %d: first page is not BOS", i)
		}
		if !bytes.HasPrefix(pages[0].body, []byte("OpusHead")) {
			t.Errorf("chunk %d: first page does not start with OpusHead", i)
		}
		if !bytes.HasPrefix(pages[1].body, []byte("OpusTags")) {
			t.Errorf("chunk %d: second page does not start with OpusTags", i)
		}
		if pages[0].seq != 0 || pages[1].seq != 1 {
			t.Errorf("chunk %d: header pages have sequence %d and %d", i, pages[0].seq, pages[1].seq)
		}
		for j := 2; j < len(pages); j++ {
			if pages[j].seq != pages[j-1].seq+1 {
				t.Errorf("chunk %d: page %d has sequence %d after %d", i, j, pages[j].seq, pages[j-1].seq)
			}
		}

		last := pages[len(pages)-1]
		if last.headerType&flagEOS == 0 {
			t.Errorf("chunk %d: last page is not EOS", i)
		}
		if last.granule <= 0 {
			t.Errorf("chunk %d: last granule is %d", i, last.granule)
		}

		preSkip := int64(binary.LittleEndian.Uint16(pages[0].body[10:12]))
		if i == 0 && preSkip == 0 {
			t.Errorf("first chunk lost the original pre-skip")
		}
		if i > 0 && preSkip != 0 {
			t.Errorf("chunk %d has pre-skip %d, want 0", i, preSkip)
		}
	}
}

func TestSplitOggKeepsShortFileWhole(t *testing.T) {
	data := readFixture(t)
	chunks, err := Split(data, "voice.ogg", DefaultOptions())
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	if len(chunks) != 1 {
		t.Fatalf("got %d chunks, want 1", len(chunks))
	}
	if !bytes.Equal(chunks[0].Data, data) {
		t.Fatal("a file shorter than one window must be sent unchanged")
	}
}

func TestSplitOggRejectsGarbage(t *testing.T) {
	if _, err := Split([]byte("not an ogg file at all, just text....."), "voice.ogg", DefaultOptions()); err == nil {
		t.Fatal("want an error for a file that is not Ogg")
	}
}

// checkPageCRCs verifies every Ogg page checksum in data.
func checkPageCRCs(t *testing.T, data []byte) {
	t.Helper()
	for off := 0; off < len(data); {
		if off+27 > len(data) || string(data[off:off+4]) != oggMagic {
			t.Fatalf("bad page header at %d", off)
		}
		segments := int(data[off+26])
		if off+27+segments > len(data) {
			t.Fatalf("bad segment table at %d", off)
		}
		body := 0
		for _, l := range data[off+27 : off+27+segments] {
			body += int(l)
		}
		size := 27 + segments + body
		if off+size > len(data) {
			t.Fatalf("page at %d runs past the end", off)
		}

		page := bytes.Clone(data[off : off+size])
		stored := binary.LittleEndian.Uint32(page[22:26])
		for i := 22; i < 26; i++ {
			page[i] = 0
		}
		if got := oggCRC(page); got != stored {
			t.Fatalf("page at %d has checksum %08x, want %08x", off, stored, got)
		}
		off += size
	}
}
