package player

import (
	"bytes"
	"context"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPausedSeekConsumesAllFramesAtTimestamp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recording.guac")
	data := instruction("size", 0, 4, 2) +
		instruction("rect", 0, 0, 0, 4, 2) + instruction("cfill", 12, 0, 255, 0, 0, 255) + instruction("sync", 1000) +
		instruction("rect", 0, 0, 0, 4, 2) + instruction("cfill", 12, 0, 0, 255, 0, 255) + instruction("sync", 2000) +
		instruction("rect", 0, 0, 0, 4, 2) + instruction("cfill", 12, 0, 0, 0, 255, 255) + instruction("sync", 2000) + instruction("sync", 4000)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	p := New(context.Background(), path, false)
	defer p.Close()
	await(t, p, func(s State) bool { return s.Sequence > 0 })
	p.Pause()
	before := p.State().Sequence
	if err := p.Seek(1); err != nil {
		t.Fatal(err)
	}
	await(t, p, func(s State) bool { return !s.Loading && s.Sequence > before })
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		img, err := png.Decode(bytes.NewReader(p.Image()))
		if err != nil {
			t.Fatal(err)
		}
		r, g, b, _ := img.At(0, 0).RGBA()
		if r == 0 && g == 0 && b == 65535 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("paused seek stopped before final frame at target: pixel=%d,%d,%d", r, g, b)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if state := p.State(); state.Playing || state.Position != 1 {
		t.Fatalf("seek advanced while paused: %+v", state)
	}
}

func TestRapidSeeksFinishOnFrameBeforeFractionalTarget(t *testing.T) {
	rect := instruction("rect", 0, 0, 0, 4, 2)
	data := instruction("size", 0, 4, 2) + rect + instruction("cfill", 12, 0, 255, 0, 0, 255) + instruction("sync", 1000) +
		rect + instruction("cfill", 12, 0, 0, 255, 0, 255) + instruction("sync", 1117) + instruction("sync", 7000) + instruction("sync", 13000)
	path := filepath.Join(t.TempDir(), "seek.guac")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	p := NewNative(context.Background(), path)
	defer p.Close()
	await(t, p, func(s State) bool { return s.Sequence > 0 && s.Duration == 12 })
	p.Pause()
	before := p.State().Sequence
	if err := p.Seek(12); err != nil {
		t.Fatal(err)
	}
	await(t, p, func(s State) bool { return !s.Loading && s.Sequence > before })
	target := math.Nextafter(0.117, 0)
	for _, pos := range []float64{6, 1, 8, 2, 7, target} {
		if err := p.Seek(pos); err != nil {
			t.Fatal(err)
		}
	}
	await(t, p, func(s State) bool { return !s.Loading && s.Position == target })
	red := bytes.Repeat([]byte{255, 0, 0, 255}, 8)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, frame := p.TakeSnapshot(nil)
		if frame != nil && bytes.Equal(frame.Pix, red) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("last paused seek did not display the red frame immediately before 117 ms")
}
