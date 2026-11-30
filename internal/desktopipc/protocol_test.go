package desktopipc

import (
	"bufio"
	"bytes"
	"encoding/json"
	"image"
	"testing"
)

func TestReadFramesAndStateOnSamePipe(t *testing.T) {
	var stream bytes.Buffer
	enc := json.NewEncoder(&stream)
	pixel := []byte{0, 10, 255, 255}
	enc.Encode(Update{Width: 1, Height: 1, Stride: 4, Rows: 1})
	stream.Write(pixel)
	enc.Encode(Update{State: State{Duration: 2}})
	r := bufio.NewReader(&stream)
	var decoder Decoder
	_, got, err := decoder.Read(r)
	if err != nil || !bytes.Equal(got, pixel) {
		t.Fatalf("%v, %v", got, err)
	}
	u, got, err := decoder.Read(r)
	if err != nil || got != nil || u.Duration != 2 {
		t.Fatalf("%+v %v %v", u, got, err)
	}
}

func TestDirtyScanlinesRoundTrip(t *testing.T) {
	old := image.NewRGBA(image.Rect(0, 0, 12, 100))
	next := image.NewRGBA(old.Rect)
	next.Pix[43*next.Stride+4] = 75
	var stream bytes.Buffer
	var decoder Decoder
	reader := bufio.NewReader(&stream)
	send := func(prev, img *image.RGBA) (Update, []byte) {
		u := Update{}
		body := u.Pixels(prev, img)
		if err := json.NewEncoder(&stream).Encode(u); err != nil {
			t.Fatal(err)
		}
		stream.Write(body)
		got, frame, err := decoder.Read(reader)
		if err != nil {
			t.Fatal(err)
		}
		return got, frame
	}
	_, base := send(nil, old)
	u, delta := send(old, next)
	if u.FirstRow != 43 || u.Rows != 1 || !bytes.Equal(next.Pix, delta) || !bytes.Equal(old.Pix, base) {
		t.Fatal("partial update changed the wrong pixels")
	}
	if _, out := send(next, next); out != nil {
		t.Fatal("identical pixels sent twice")
	}
	resized := image.NewRGBA(image.Rect(0, 0, 13, 100))
	if u, _ := send(next, resized); u.Rows != 100 {
		t.Fatal("dimension change did not replace the full image")
	}
}
