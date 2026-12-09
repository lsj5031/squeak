package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
)

const (
	oggMagic = "OggS"
	// Opus granule positions always count 48 kHz samples.
	opusRate = 48000

	flagContinued = 0x01
	flagBOS       = 0x02
	flagEOS       = 0x04
)

var errOggCorrupt = errors.New("audio: not a valid Ogg stream")

type oggPage struct {
	headerType byte
	granule    int64
	serial     uint32
	seq        uint32
	lacing     []byte
	body       []byte
}

// splitOgg cuts an Ogg stream at page boundaries. Nothing is decoded: the
// Opus packets are copied as they are into one Ogg stream per chunk.
func splitOgg(data []byte, filename string, opt Options) ([]Chunk, error) {
	pages, err := parseOggPages(data)
	if err != nil {
		return nil, err
	}

	packets, lastPageOfPacket := oggPackets(pages)
	if len(packets) < 2 ||
		!bytes.HasPrefix(packets[0], []byte("OpusHead")) ||
		!bytes.HasPrefix(packets[1], []byte("OpusTags")) {
		// Ogg Vorbis and other codecs are fine whole; the server decodes them.
		return nil, ErrUnsupported
	}

	total := int64(0)
	for _, p := range pages {
		if p.granule > total {
			total = p.granule
		}
	}
	if total <= 0 {
		return nil, errOggCorrupt
	}

	window := samples(opt.Window, opusRate)
	step := samples(opt.Window-opt.Overlap, opusRate)
	segs := segments(total, window, step)
	if len(segs) <= 1 || window <= 0 {
		return []Chunk{{Name: filename, Data: data}}, nil
	}

	audioStart := lastPageOfPacket[1] + 1
	if audioStart >= len(pages) {
		return []Chunk{{Name: filename, Data: data}}, nil
	}
	serial := pages[0].serial

	chunks := make([]Chunk, 0, len(segs))
	for i, seg := range segs {
		var selected []oggPage
		var pending []oggPage
		prev := int64(0)

		for _, p := range pages[audioStart:] {
			if p.granule < 0 {
				// The page completes no packet; it belongs with the next one.
				pending = append(pending, p)
				continue
			}
			if p.granule > seg.start && prev < seg.end {
				selected = append(selected, pending...)
				selected = append(selected, p)
			}
			pending = nil
			prev = p.granule
		}
		if len(selected) == 0 {
			continue
		}

		head := bytes.Clone(packets[0])
		if i > 0 && len(head) >= 12 {
			// A fresh stream must not discard samples twice.
			head[10], head[11] = 0, 0
		}

		var out bytes.Buffer
		headPage := oggPage{headerType: flagBOS, serial: serial, lacing: lacingFor(len(head)), body: head}
		out.Write(headPage.encode())

		tags := packets[1]
		tagsPage := oggPage{serial: serial, seq: 1, lacing: lacingFor(len(tags)), body: tags}
		out.Write(tagsPage.encode())

		seq := uint32(2)
		for j, p := range selected {
			page := oggPage{
				granule: p.granule - seg.start,
				serial:  serial,
				seq:     seq,
				lacing:  p.lacing,
				body:    p.body,
			}
			if page.granule < 0 {
				page.granule = 0
			}
			if j == len(selected)-1 {
				page.headerType |= flagEOS
			}
			out.Write(page.encode())
			seq++
		}

		chunks = append(chunks, Chunk{Name: chunkName(filename, i, ".ogg"), Data: out.Bytes()})
	}

	if len(chunks) == 0 {
		return []Chunk{{Name: filename, Data: data}}, nil
	}
	return chunks, nil
}

func parseOggPages(data []byte) ([]oggPage, error) {
	var pages []oggPage
	for off := 0; off < len(data); {
		if off+27 > len(data) || string(data[off:off+4]) != oggMagic || data[off+4] != 0 {
			return nil, errOggCorrupt
		}
		page := oggPage{
			headerType: data[off+5],
			granule:    int64(binary.LittleEndian.Uint64(data[off+6 : off+14])),
			serial:     binary.LittleEndian.Uint32(data[off+14 : off+18]),
			seq:        binary.LittleEndian.Uint32(data[off+18 : off+22]),
		}
		segments := int(data[off+26])
		if off+27+segments > len(data) {
			return nil, errOggCorrupt
		}
		page.lacing = data[off+27 : off+27+segments]

		bodyLen := 0
		for _, l := range page.lacing {
			bodyLen += int(l)
		}
		start := off + 27 + segments
		if start+bodyLen > len(data) {
			return nil, errOggCorrupt
		}
		page.body = data[start : start+bodyLen]

		pages = append(pages, page)
		off = start + bodyLen
	}
	if len(pages) == 0 {
		return nil, errOggCorrupt
	}
	return pages, nil
}

// oggPackets returns every packet and the index of the page where it ends.
func oggPackets(pages []oggPage) ([][]byte, []int) {
	var packets [][]byte
	var lastPage []int
	var current []byte

	for i, page := range pages {
		offset := 0
		for _, l := range page.lacing {
			current = append(current, page.body[offset:offset+int(l)]...)
			offset += int(l)
			if l < 255 {
				packets = append(packets, current)
				lastPage = append(lastPage, i)
				current = nil
			}
		}
	}
	if len(current) > 0 {
		packets = append(packets, current)
		lastPage = append(lastPage, len(pages)-1)
	}
	return packets, lastPage
}

func (p oggPage) encode() []byte {
	buf := make([]byte, 27+len(p.lacing)+len(p.body))
	copy(buf, oggMagic)
	buf[5] = p.headerType
	binary.LittleEndian.PutUint64(buf[6:], uint64(p.granule))
	binary.LittleEndian.PutUint32(buf[14:], p.serial)
	binary.LittleEndian.PutUint32(buf[18:], p.seq)
	buf[26] = byte(len(p.lacing))
	copy(buf[27:], p.lacing)
	copy(buf[27+len(p.lacing):], p.body)
	binary.LittleEndian.PutUint32(buf[22:], oggCRC(buf))
	return buf
}

// lacingFor builds the segment table of one packet.
func lacingFor(n int) []byte {
	var out []byte
	for n >= 255 {
		out = append(out, 255)
		n -= 255
	}
	return append(out, byte(n))
}

var oggCRCTable = makeOggCRCTable()

func makeOggCRCTable() [256]uint32 {
	var table [256]uint32
	for i := range table {
		r := uint32(i) << 24
		for j := 0; j < 8; j++ {
			if r&0x80000000 != 0 {
				r = (r << 1) ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		table[i] = r
	}
	return table
}

func oggCRC(data []byte) uint32 {
	var crc uint32
	for _, b := range data {
		crc = (crc << 8) ^ oggCRCTable[byte(crc>>24)^b]
	}
	return crc
}
