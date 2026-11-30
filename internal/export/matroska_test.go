package export

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMatroskaSpanCarriesOnePicture(t *testing.T) {
	const w, h = 640, 360
	var wire bytes.Buffer
	m := matroskaVideo{output: &wire, fps: 59}
	if err := m.writeHeader(w, h); err != nil {
		t.Fatal(err)
	}
	pixels := make([]byte, w*h*4)
	if err := m.writeSpan(0, 120, pixels); err != nil {
		t.Fatal(err)
	}
	if overhead := wire.Len() - len(pixels); overhead <= 0 || overhead > 512 {
		t.Fatalf("unexpected transport overhead for 120-frame hold: %d", overhead)
	}
}

func TestSparseFractionalFramePeriods(t *testing.T) {
	requireFFmpeg(t)
	// Green starts at 250ms, between ticks 14 and 15 at 59fps. It holds
	// through the last tick when the source ends at 1000ms.
	out := filepath.Join(t.TempDir(), "out.mp4")
	_, err := Video(t.Context(), fixture(t, false), out, VideoOptions{FPS: 59, Width: 64, Height: 48, Preset: "ultrafast"})
	if err != nil {
		t.Fatal(err)
	}
	pixels, seconds, frames := decodeVideo(t, out)
	if frames != 59 || seconds != 1 {
		t.Fatalf("got %d frames over %f seconds", frames, seconds)
	}
	for i := 0; i < frames; i++ {
		c := pixels[i*64*48*3:]
		if i < 15 && (c[0] < 220 || c[1] > 25) || i >= 15 && (c[1] < 220 || c[0] > 25) {
			t.Fatalf("wrong pixel at frame %d: %v", i, c[:3])
		}
	}
}

func TestFFmpegProgressChunkBoundaries(t *testing.T) {
	var got []time.Duration
	p := videoProgress{report: func(d time.Duration) { got = append(got, d) }}
	p.limit.Store(1200)
	for _, fragment := range []string{"out_t", "ime_us=N/A\nframe=3\nout_time_us=300", "\nout_time_us=200\n", "out_time_us=1300\n"} {
		_, _ = p.Write([]byte(fragment))
	}
	if len(got) != 2 || got[0] != 300*time.Microsecond || got[1] != 1200*time.Microsecond {
		t.Fatalf("progress=%v", got)
	}
}

// Cancel from a real progress callback while FFmpeg is still encoding one
// long hold, when the renderer has already seen the end of the recording.
func TestCancelSparseHoldDuringEncoding(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	input, output := filepath.Join(dir, "static.replay"), filepath.Join(dir, "static.mp4")
	data := instruction("size", 0, 640, 360) + instruction("sync", 0) + instruction("sync", 86_400_000)
	if err := os.WriteFile(input, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var progress time.Duration
	_, err := Video(ctx, input, output, VideoOptions{FPS: 60, Preset: "veryfast", OnProgress: func(d time.Duration) {
		if d > 0 {
			progress = d
			cancel()
		}
	}})
	if !errors.Is(err, context.Canceled) || progress <= 0 || progress >= 24*time.Hour {
		t.Fatalf("cancel during hold: progress=%s error=%v", progress, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "static.replay" {
		t.Fatalf("unexpected outputs after cancellation: %v, %v", entries, err)
	}
}
