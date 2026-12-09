package audio

import (
	"encoding/binary"
	"errors"
)

var errNotWAV = errors.New("audio: not a plain WAV file")

type wavInfo struct {
	format        uint16
	channels      uint16
	sampleRate    uint32
	blockAlign    uint16
	bitsPerSample uint16
	dataOffset    int
	dataLen       int
}

// splitWAV cuts a PCM WAV file by frames and writes a fresh header for each
// piece. This is sample exact and needs no decoder.
func splitWAV(data []byte, filename string, opt Options) ([]Chunk, error) {
	info, err := parseWAV(data)
	if err != nil {
		// Not a plain WAV: the server can still try it whole.
		return nil, ErrUnsupported
	}
	if info.format != 1 || info.blockAlign == 0 || info.sampleRate == 0 {
		return nil, ErrUnsupported
	}

	frames := int64(info.dataLen / int(info.blockAlign))
	if frames <= 0 {
		return nil, ErrUnsupported
	}

	window := samples(opt.Window, int64(info.sampleRate))
	step := samples(opt.Window-opt.Overlap, int64(info.sampleRate))
	segs := segments(frames, window, step)
	if len(segs) == 0 || window <= 0 {
		return nil, ErrUnsupported
	}

	chunks := make([]Chunk, 0, len(segs))
	for i, seg := range segs {
		start := info.dataOffset + int(seg.start)*int(info.blockAlign)
		end := info.dataOffset + int(seg.end)*int(info.blockAlign)
		if start < 0 || end > len(data) || start >= end {
			continue
		}
		payload := end - start
		out := make([]byte, 44+payload)
		writeWAVHeader(out[:44], info, int64(payload))
		copy(out[44:], data[start:end])
		chunks = append(chunks, Chunk{Name: chunkName(filename, i, ".wav"), Data: out})
	}
	if len(chunks) == 0 {
		return nil, ErrUnsupported
	}
	return chunks, nil
}

func parseWAV(data []byte) (wavInfo, error) {
	var info wavInfo
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return info, errNotWAV
	}

	haveFmt, haveData := false, false
	for off := 12; off+8 <= len(data); {
		id := string(data[off : off+4])
		size := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		body := off + 8
		remaining := len(data) - body
		if size > remaining {
			size = remaining
		}

		switch id {
		case "fmt ":
			if size < 16 {
				return info, errNotWAV
			}
			info.format = binary.LittleEndian.Uint16(data[body:])
			info.channels = binary.LittleEndian.Uint16(data[body+2:])
			info.sampleRate = binary.LittleEndian.Uint32(data[body+4:])
			info.blockAlign = binary.LittleEndian.Uint16(data[body+12:])
			info.bitsPerSample = binary.LittleEndian.Uint16(data[body+14:])
			haveFmt = true
		case "data":
			info.dataOffset = body
			info.dataLen = size
			haveData = true
		}

		next := body + size
		if size%2 == 1 {
			next++
		}
		if next <= off {
			break
		}
		off = next
	}

	if !haveFmt || !haveData {
		return info, errNotWAV
	}
	return info, nil
}

func writeWAVHeader(dst []byte, info wavInfo, dataLen int64) {
	copy(dst[0:4], "RIFF")
	binary.LittleEndian.PutUint32(dst[4:], uint32(36+dataLen))
	copy(dst[8:12], "WAVE")
	copy(dst[12:16], "fmt ")
	binary.LittleEndian.PutUint32(dst[16:], 16)
	binary.LittleEndian.PutUint16(dst[20:], info.format)
	binary.LittleEndian.PutUint16(dst[22:], info.channels)
	binary.LittleEndian.PutUint32(dst[24:], info.sampleRate)
	binary.LittleEndian.PutUint32(dst[28:], info.sampleRate*uint32(info.blockAlign))
	binary.LittleEndian.PutUint16(dst[32:], info.blockAlign)
	binary.LittleEndian.PutUint16(dst[34:], info.bitsPerSample)
	copy(dst[36:40], "data")
	binary.LittleEndian.PutUint32(dst[40:], uint32(dataLen))
}
