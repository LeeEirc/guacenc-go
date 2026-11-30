package player

import (
	"bytes"
	"context"
	"image/png"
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
