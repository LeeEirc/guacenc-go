package renderer

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
)

// A checkpoint must retain the inputs to future drawing instructions, even
// when that state is invisible in its own flattened frame.
func TestSeekMatchesSequentialPixels(t *testing.T) {
	op := instruction
	fill := func(layer, width, height, red, green, blue int) string {
		return op("rect", layer, 0, 0, width, height) + op("cfill", 12, layer, red, green, blue, 255)
	}
	data := op("mouse", 2, 3, 0, 1000) + op("size", 0, 10, 8) + fill(0, 10, 8, 90, 20, 10) + op("sync", 10000) +
		fill(-7, 3, 3, 20, 170, 30) + op("size", 2, 4, 3) + fill(2, 4, 3, 0, 0, 230) +
		op("move", 2, 0, 2, 2, 1) + op("shade", 2, 160) + op("cursor", 1, 1, -7, 0, 0, 2, 2) +
		op("rect", 0, 5, 4, 3, 2) + op("sync", 15000)
	checkpointEnd := len(data)
	var encoded bytes.Buffer
	patch := image.NewRGBA(image.Rect(0, 0, 2, 2))
	patch.SetRGBA(0, 0, color.RGBA{R: 220, B: 135, A: 255})
	if err := png.Encode(&encoded, patch); err != nil {
		t.Fatal(err)
	}
	payload := base64.StdEncoding.EncodeToString(encoded.Bytes())
	split := len(payload) / 8 * 4
	data += op("cfill", 12, 0, 255, 255, 50, 255) + op("copy", -7, 0, 0, 2, 3, 12, 0, 7, 0) +
		op("mouse", 3, 2, 0, 15500) + op("move", 2, 0, 4, 1, 1) + op("sync", 15500) +
		op("img", 1, 12, 0, "image/png", 3, 7) + op("blob", 1, payload[:split]) + op("sync", 20000)
	streamCheckpointEnd := len(data)
	data += op("blob", 1, payload[split:]) + op("end", 1) + op("sync", 20200) +
		op("img", 1, 12, 0, "image/jpeg", 0, 0) + "4.blob,1.1,14.AA;" + op("end", 1) +
		fill(0, 2, 2, 200, 30, 10) + op("sync", 21000) +
		op("dispose", 0) + op("sync", 26000) + op("size", 0, 9, 7) +
		fill(0, 9, 7, 50, 120, 190) + op("sync", 28500) + op("sync", 28000) + op("sync", 30000)
	opts := Options{AllSyncs: true, SkipDamagedImages: true}
	reference, _ := frames(t, data, opts)
	path := writeRecording(t, data)
	playback := NewPlayback(context.Background(), path, opts)
	defer playback.Close()
	stop := errors.New("passed target")
	seek := func(ms int64, expectedOffset int) {
		t.Helper()
		var want, got Frame
		for _, f := range reference {
			if f.Timestamp <= 10000+ms {
				want = f
			}
		}
		_, err := playback.RenderFrom(context.Background(), ms, func(f Frame, origin int64) error {
			if origin != 10000 {
				t.Fatalf("timeline starts at %d", origin)
			}
			if f.Timestamp > origin+ms {
				return stop
			}
			got = f
			got.Data = bytes.Clone(f.Data)
			return nil
		})
		if err != nil && !errors.Is(err, stop) {
			t.Fatal(err)
		}
		if got.Timestamp != want.Timestamp || got.Width != want.Width || got.Height != want.Height || got.Stride != want.Stride || !bytes.Equal(got.Data, want.Data) {
			t.Fatalf("seek %d: got %d at %dx%d, want %d at %dx%d, pixels equal: %t", ms, got.Timestamp, got.Width, got.Height, want.Timestamp, want.Width, want.Height, bytes.Equal(got.Data, want.Data))
		}
		if expectedOffset > 0 && got.InputOffset != uint64(expectedOffset) {
			t.Fatalf("checkpoint starts after byte %d, got read-ahead offset %d", expectedOffset, got.InputOffset)
		}
	}
	offsets := map[int64]int{5000: checkpointEnd, 10000: streamCheckpointEnd}
	for _, ms := range []int64{0, 18000, 5000, 5750, 10500, 10000, 16000, 11000, 18500, 20000, 0} {
		seek(ms, offsets[ms])
	}
}

func TestSeekInvalidatesReplacedRecording(t *testing.T) {
	ctx := context.Background()
	path := writeRecording(t, recording(255, 0, 0, 255)+instruction("sync", 8000))
	playback := NewPlayback(ctx, path, Options{})
	defer playback.Close()
	if _, err := playback.RenderFrom(ctx, 0, func(Frame, int64) error { return nil }); err != nil {
		t.Fatal(err)
	}
	replacement := writeRecording(t, instruction("size", 0, 3, 2)+instruction("sync", 13000)+instruction("sync", 20000))
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	var count int
	_, err := playback.RenderFrom(ctx, 7000, func(f Frame, origin int64) error {
		count++
		if origin != 13000 || f.Width != 3 || f.Height != 2 {
			t.Fatalf("stale display after replacement: origin %d size %dx%d", origin, f.Width, f.Height)
		}
		return nil
	})
	if err != nil || count == 0 {
		t.Fatalf("replacement rendered %d frames: %v", count, err)
	}
}
