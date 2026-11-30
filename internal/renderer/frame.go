package renderer

import (
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"io"
)

// Frame owns native-endian premultiplied ARGB32 pixels. On little-endian
// machines each pixel's byte order is BGRA. Stride may include row padding.
type Frame struct {
	Data        []byte
	Width       int
	Height      int
	Stride      int
	Timestamp   int64
	InputOffset uint64
}

func (f Frame) Validate() error {
	const maxInt = int(^uint(0) >> 1)
	if f.Width <= 0 || f.Height <= 0 || f.Width > maxInt/4 || f.Stride < f.Width*4 || f.Height > maxInt/f.Stride || len(f.Data) < f.Height*f.Stride {
		return errors.New("invalid frame dimensions, stride, or pixel buffer")
	}
	return nil
}

// RGBA returns newly allocated, tightly packed, straight-alpha RGBA pixels.
// It returns nil for an invalid Frame; frames emitted by Render are valid.
func (f Frame) RGBA() *image.NRGBA {
	if f.Validate() != nil {
		return nil
	}
	out := image.NewNRGBA(image.Rect(0, 0, f.Width, f.Height))
	for y := 0; y < f.Height; y++ {
		for x := 0; x < f.Width; x++ {
			i := y*f.Stride + x*4
			pixel := binary.NativeEndian.Uint32(f.Data[i : i+4])
			a := pixel >> 24
			r, g, b := (pixel>>16)&255, (pixel>>8)&255, pixel&255
			if a > 0 && a < 255 {
				r = min(255, (r*255+a/2)/a)
				g = min(255, (g*255+a/2)/a)
				b = min(255, (b*255+a/2)/a)
			}
			j := y*out.Stride + x*4
			out.Pix[j], out.Pix[j+1], out.Pix[j+2], out.Pix[j+3] = byte(r), byte(g), byte(b), byte(a)
		}
	}
	return out
}

func (f Frame) PNG(w io.Writer) error {
	if err := f.Validate(); err != nil {
		return err
	}
	return png.Encode(w, f.RGBA())
}
