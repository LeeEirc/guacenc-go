package export

import (
	"bytes"
	"encoding/binary"
	"io"
	"math/bits"
)

// FFmpeg accepts raw, top-down DIB pictures in Matroska. Each block carries
// one sampled image and how long to hold it. This lets FFmpeg convert colors
// once per changed picture and duplicate references to YUV frames internally.
type matroskaVideo struct {
	output             io.Writer
	fps                int64
	littleEndianPixels []byte
}

// EBML element IDs include their marker bit. Element sizes use variable-length
// integers whose leading marker encodes the width; all payload bits set means
// "unknown size" and is reserved even at a width boundary.
func appendUnsigned(dst []byte, value uint64) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], value)
	width := max(1, (bits.Len64(value)+7)/8)
	return append(dst, b[8-width:]...)
}

func appendHeader(dst []byte, id uint32, size int) []byte {
	dst = appendUnsigned(dst, uint64(id))
	width := max(1, (bits.Len64(uint64(size)+1)+6)/7)
	return appendUnsigned(dst, uint64(size)|(uint64(1)<<(7*width)))
}

func element(id uint32, data []byte) []byte {
	return append(appendHeader(nil, id, len(data)), data...)
}

func uintElement(id uint32, value uint64) []byte {
	return element(id, appendUnsigned(nil, value))
}

func master(id uint32, elements ...[]byte) []byte {
	return element(id, bytes.Join(elements, nil))
}

func (m *matroskaVideo) writeHeader(w, h int) error {
	ebml := master(0x1A45DFA3,
		uintElement(0x4286, 1), uintElement(0x42F7, 1), // EBML write/read version
		uintElement(0x42F2, 4), uintElement(0x42F3, 8), // max ID and size widths
		element(0x4282, []byte("matroska")), uintElement(0x4287, 4), uintElement(0x4285, 2))
	info := master(0x1549A966, uintElement(0x2AD7B1, 1000), // 1 microsecond per tick
		element(0x4D80, []byte("guacenc")), element(0x5741, []byte("guacenc")))

	var dib [40]byte // BITMAPINFOHEADER; negative height places the first row on top.
	binary.LittleEndian.PutUint32(dib[:], 40)
	binary.LittleEndian.PutUint32(dib[4:], uint32(w))
	binary.LittleEndian.PutUint32(dib[8:], uint32(-int32(h)))
	binary.LittleEndian.PutUint16(dib[12:], 1)
	binary.LittleEndian.PutUint16(dib[14:], 32)
	binary.LittleEndian.PutUint32(dib[20:], uint32(w*h*4))
	video := master(0xE0, uintElement(0xB0, uint64(w)), uintElement(0xBA, uint64(h)))
	track := master(0xAE, uintElement(0xD7, 1), uintElement(0x73C5, 1), uintElement(0x83, 1),
		uintElement(0x23E383, uint64((1_000_000_000+m.fps/2)/m.fps)), // DefaultDuration in ns
		element(0x86, []byte("V_MS/VFW/FOURCC")), element(0x63A2, dib[:]), video)
	header := bytes.Join([][]byte{ebml, {0x18, 0x53, 0x80, 0x67, 0xFF}, info, master(0x1654AE6B, track)}, nil)
	return writeAll(m.output, header)
}

// Tick conversion uses the absolute CFR indices so fractional frame periods
// accumulate no rounding error. Split off whole seconds to avoid overflow.
func (m *matroskaVideo) micros(frame int64) uint64 {
	return uint64(frame/m.fps)*1_000_000 + uint64(((frame%m.fps)*1_000_000+m.fps/2)/m.fps)
}

func (m *matroskaVideo) writeSpan(first, end int64, pixels []byte) error {
	start := m.micros(first)
	timestamp := uintElement(0xE7, start)
	duration := uintElement(0x9B, m.micros(end)-start)
	// A fresh cluster makes the block timestamp relative to its own start.
	// Block payload = track 1, signed 16-bit relative timestamp 0, flags 0, pixels.
	block := append(appendHeader(nil, 0xA1, 4+len(pixels)), 0x81, 0, 0, 0)
	group := appendHeader(nil, 0xA0, len(duration)+len(block)+len(pixels))
	var prefix [64]byte
	header := appendHeader(prefix[:0], 0x1F43B675, len(timestamp)+len(group)+len(duration)+len(block)+len(pixels))
	header = append(header, timestamp...)
	header = append(header, group...)
	header = append(header, duration...)
	header = append(header, block...)
	if err := writeAll(m.output, header); err != nil {
		return err
	}
	// DIB uses little-endian BGR0; all six desktop targets already produce it.
	if binary.NativeEndian.Uint16([]byte{1, 0}) != 1 {
		if len(m.littleEndianPixels) != len(pixels) {
			m.littleEndianPixels = make([]byte, len(pixels))
		}
		for i := 0; i < len(pixels); i += 4 {
			binary.LittleEndian.PutUint32(m.littleEndianPixels[i:], binary.NativeEndian.Uint32(pixels[i:]))
		}
		pixels = m.littleEndianPixels
	}
	return writeAll(m.output, pixels)
}
