package renderer

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestDisplayImagePreservesPremultiplicationAndIgnoresPadding(t *testing.T) {
	frame := Frame{Width: 1, Height: 2, Stride: 8, Data: make([]byte, 16)}
	binary.NativeEndian.PutUint32(frame.Data, 0x80642010)
	binary.NativeEndian.PutUint32(frame.Data[8:], 0xff112233)
	want := []byte{100, 32, 16, 128, 17, 34, 51, 255}
	got := frame.DisplayImage(nil)
	clear(frame.Data)
	if !bytes.Equal(got.Pix, want) || got.Stride != 4 {
		t.Fatalf("display image %x, stride %d", got.Pix, got.Stride)
	}
}

func BenchmarkDisplayImage1080p(b *testing.B) {
	f := Frame{Width: 1920, Height: 1080, Stride: 1920 * 4, Data: make([]byte, 1920*1080*4)}
	for i := range f.Data {
		f.Data[i] = byte(i)
	}
	b.SetBytes(int64(len(f.Data)))
	b.ReportAllocs()
	dest := f.DisplayImage(nil)
	for b.Loop() {
		_ = f.DisplayImage(dest)
	}
}
