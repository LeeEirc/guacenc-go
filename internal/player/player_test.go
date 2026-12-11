package player

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func instruction(parts ...any) string {
	var b strings.Builder
	for i, p := range parts {
		s := fmt.Sprint(p)
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%d.%s", len([]rune(s)), s)
	}
	b.WriteByte(';')
	return b.String()
}
func recording(t *testing.T) string {
	t.Helper()
	data := instruction("size", 0, 4, 2) + instruction("rect", 0, 0, 0, 4, 2) + instruction("cfill", 12, 0, 255, 0, 0, 255) + instruction("sync", 1000) + instruction("rect", 0, 0, 0, 4, 2) + instruction("cfill", 12, 0, 0, 255, 0, 255) + instruction("sync", 2000) + instruction("sync", 4000)
	path := filepath.Join(t.TempDir(), "recording")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func await(t *testing.T, p *Player, predicate func(State) bool) State {
	t.Helper()
	limit := time.Now().Add(5 * time.Second)
	for time.Now().Before(limit) {
		s := p.State()
		if s.Error != "" {
			t.Fatal(s.Error)
		}
		if predicate(s) {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out: %+v", p.State())
	return State{}
}

func TestPlaybackPauseSeekAndCompletion(t *testing.T) {
	p := New(context.Background(), recording(t), false)
	defer p.Close()
	await(t, p, func(s State) bool { return s.Sequence > 0 && s.Duration == 3 })
	p.Pause()
	position := p.State().Position
	time.Sleep(25 * time.Millisecond)
	if p.State().Position != position {
		t.Fatal("paused playback advanced")
	}
	old := p.State().Sequence
	if err := p.Seek(1.5); err != nil {
		t.Fatal(err)
	}
	s := await(t, p, func(s State) bool { return !s.Loading && s.Sequence > old })
	if s.Playing || s.Position != 1.5 {
		t.Fatalf("seek state: %+v", s)
	}
	img, err := png.Decode(bytes.NewReader(p.Image()))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := img.At(0, 0).RGBA()
	if r != 0 || g != 65535 || b != 0 {
		t.Fatal("seek did not restore green frame")
	}
	if err := p.SetSpeed(16); err != nil {
		t.Fatal(err)
	}
	p.Resume()
	await(t, p, func(s State) bool { return !s.Playing && s.Position == 3 })
	p.Resume()
	await(t, p, func(s State) bool { return s.Playing && s.Position < 3 })
}

func TestSeekExactTimestampWhilePaused(t *testing.T) {
	p := New(context.Background(), recording(t), false)
	defer p.Close()
	await(t, p, func(s State) bool { return s.Sequence > 0 })
	p.Pause()
	old := p.State().Sequence
	if err := p.Seek(1); err != nil {
		t.Fatal(err)
	}
	await(t, p, func(s State) bool { return s.Sequence > old && !s.Loading })
	if p.State().Position != 1 {
		t.Fatal(p.State())
	}
}

func TestNativePlaybackSeeksPastDamagedBlob(t *testing.T) {
	rect := instruction("rect", 0, 0, 0, 4, 2)
	afterBlob := instruction("end", 0) + rect
	// The wrong length lands exactly on the rectangle's final semicolon.
	// Losing that rectangle leaves every pixel red when the green fill runs.
	blob := fmt.Sprintf("4.blob,1.0,%d./9j/;", len("/9j/")+len(afterBlob))
	data := instruction("size", 0, 4, 2) + rect + instruction("cfill", 12, 0, 255, 0, 0, 255) + instruction("sync", 1000) +
		instruction("img", 0, 12, 0, "image/jpeg", 0, 0) + blob + afterBlob +
		instruction("cfill", 12, 0, 0, 255, 0, 255) +
		instruction("sync", 2000) + instruction("sync", 4000) + "4.blob,1.0,8.AA"
	path := filepath.Join(t.TempDir(), "partial.replay")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	p := NewNative(context.Background(), path)
	defer p.Close()
	if err := p.SetSpeed(16); err != nil {
		t.Fatal(err)
	}
	await(t, p, func(s State) bool { return !s.Playing && s.Position == 3 })
	green := bytes.Repeat([]byte{0, 255, 0, 255}, 8)
	_, final := p.TakeSnapshot(nil)
	if final == nil || !bytes.Equal(final.Pix, green) {
		t.Fatalf("final picture after damaged blob: %v", final)
	}
	previous := p.State().Sequence
	if err := p.Seek(1.5); err != nil {
		t.Fatal(err)
	}
	await(t, p, func(s State) bool { return !s.Loading && s.Sequence > previous })
	state, frame := p.TakeSnapshot(nil)
	if state.Position != 1.5 || state.Playing || frame == nil || !bytes.Equal(frame.Pix, green) {
		t.Fatalf("seek after damaged image: %+v, frame %v", state, frame)
	}
}

func TestHTTPAuthorizationAndControls(t *testing.T) {
	p := New(context.Background(), recording(t), false)
	defer p.Close()
	handler, token, err := p.Handler()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	response, err := http.Get(server.URL + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatal(response.StatusCode)
	}
	response, err = http.Post(server.URL+"/api/control?token="+token, "application/json", strings.NewReader(`{"action":"pause"}`))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 204 || p.State().Playing {
		t.Fatal("pause failed")
	}
	for _, body := range []string{`{"action":"speed","value":0}`, `{"action":"seek","value":-1}`, `{"action":"unknown"}`} {
		response, err = http.Post(server.URL+"/api/control?token="+token, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode != 400 {
			t.Fatal(body, response.StatusCode)
		}
	}
}

func TestCloseCancelsPausedRender(t *testing.T) {
	p := New(context.Background(), recording(t), false)
	await(t, p, func(s State) bool { return s.Sequence > 0 })
	p.Pause()
	done := make(chan struct{})
	go func() { p.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("close blocked on paused renderer")
	}
}
