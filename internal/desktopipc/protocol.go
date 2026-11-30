// Package desktopipc defines the private pipe protocol between the desktop
// window and its bundled engine. Each JSON header ends in a newline. A header
// with pixel data is followed immediately by Rows*Stride premultiplied RGBA bytes.
package desktopipc

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"io"
)

type Command struct {
	Action string
	Value  float64
}

type State struct {
	Position, Duration, Speed float64
	Playing, Loading          bool
	Error                     string
}

type Update struct {
	State
	Width, Height, Stride int
	FirstRow, Rows        int
}

// Pixels sends complete scanlines, trimming unchanged rows at both ends.
// Go's byte comparison uses the CPU's optimized implementation. The first
// unequal row stops each scan, including on full-screen updates.
func (u *Update) Pixels(previous, next *image.RGBA) []byte {
	if next == nil {
		return nil
	}
	width, height, stride := next.Rect.Dx(), next.Rect.Dy(), next.Stride
	first, last := 0, height
	if previous != nil && previous.Rect == next.Rect && previous.Stride == stride {
		for first < last && bytes.Equal(previous.Pix[first*stride:(first+1)*stride], next.Pix[first*stride:(first+1)*stride]) {
			first++
		}
		for last > first && bytes.Equal(previous.Pix[(last-1)*stride:last*stride], next.Pix[(last-1)*stride:last*stride]) {
			last--
		}
	}
	if first == last {
		return nil
	}
	u.Width, u.Height, u.Stride = width, height, stride
	u.FirstRow, u.Rows = first, last-first
	return next.Pix[first*stride : last*stride]
}

// Decoder keeps the last reconstructed image for subsequent scanline updates.
// Published buffers are immutable; a slow window can retain any prior frame.
type Decoder struct {
	previous *image.RGBA
}

func (d *Decoder) Read(r *bufio.Reader) (Update, []byte, error) {
	var u Update
	line, err := r.ReadSlice('\n')
	if err != nil {
		return u, nil, err
	}
	if err := json.Unmarshal(line, &u); err != nil {
		return u, nil, err
	}
	if u.Stride == 0 && u.Width == 0 && u.Height == 0 && u.Rows == 0 && u.FirstRow == 0 {
		return u, nil, nil
	}
	// Bound the desktop pixel allocation before trusting the pipe header.
	if u.Width <= 0 || u.Width > 16384 || u.Height <= 0 || u.Height > 16384 || u.Stride < u.Width*4 || u.Stride > (256<<20)/u.Height {
		return u, nil, errors.New("invalid desktop frame dimensions")
	}
	if u.FirstRow < 0 || u.FirstRow >= u.Height || u.Rows < 1 || u.Rows > u.Height-u.FirstRow {
		return u, nil, errors.New("invalid desktop scanlines")
	}
	rect := image.Rect(0, 0, u.Width, u.Height)
	if u.Rows != u.Height && (d.previous == nil || d.previous.Rect != rect || d.previous.Stride != u.Stride) {
		return u, nil, errors.New("missing base frame for desktop update")
	}
	pixels := make([]byte, u.Stride*u.Height)
	start, end := u.FirstRow*u.Stride, (u.FirstRow+u.Rows)*u.Stride
	if u.Rows != u.Height {
		copy(pixels[:start], d.previous.Pix[:start])
		copy(pixels[end:], d.previous.Pix[end:])
	}
	if _, err := io.ReadFull(r, pixels[start:end]); err != nil {
		return u, nil, err
	}
	d.previous = &image.RGBA{Pix: pixels, Rect: rect, Stride: u.Stride}
	return u, pixels, nil
}
