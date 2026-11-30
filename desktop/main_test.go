package main

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// The worker normally pushes these updates from a subprocess. Drive its mailbox
// between display ticks to check the same asynchronous UI bindings headlessly.
type playbackStub struct {
	changes chan struct{}
	desktopState
	pixels []byte
	seq    uint64
	output string
	fps    int
	preset string
}

func (s *playbackStub) Changes() <-chan struct{} { return s.changes }
func (s *playbackStub) State() desktopState      { return s.desktopState }
func (s *playbackStub) Frame(after uint64) ([]byte, int, int, int, uint64) {
	if s.seq == after {
		return nil, 0, 0, 0, after
	}
	return s.pixels, 2, 1, 8, s.seq
}
func (s *playbackStub) Open(path string) error {
	s.desktopState = desktopState{Path: path, Playing: true, Speed: 1, Duration: 60}
	return nil
}
func (s *playbackStub) Control(action string, value float64) error {
	switch action {
	case "play":
		s.Playing = true
	case "pause":
		s.Playing = false
	case "seek":
		s.Position = value
	case "speed":
		s.Speed = value
	}
	return nil
}
func (s *playbackStub) Export(path string, fps int, preset string) error {
	s.output, s.fps, s.preset = path, fps, preset
	s.Exporting = true
	return nil
}
func (s *playbackStub) CancelExport() { s.Exporting = false; s.ExportStatus = "已取消导出" }

func TestStudioPlaybackAndExport(t *testing.T) {
	s := &playbackStub{changes: make(chan struct{}, 1), desktopState: desktopState{Duration: -1, Speed: 1}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return studio(cx, s) }, nsgotest.Size(1040, 720), nsgotest.ManualFrames())
	path := filepath.Join(t.TempDir(), "sample.replay.gz")
	app.PickFiles = func(nsgotest.FilePick) []core.File { return []core.File{{Path: path}} }
	app.Press("id:open")
	if s.Path != path {
		t.Fatalf("recording opened: %q", s.Path)
	}
	s.seq, s.pixels = 1, []byte{128, 0, 0, 128, 0, 0, 255, 255}
	s.changes <- struct{}{}
	app.WaitUntil(time.Second, func() bool { app.Advance(25 * time.Millisecond); return app.Exists("id:frame") })
	rendered := app.Find("id:frame").Image.Source.Pixels
	if rendered == nil || !bytes.Equal(rendered.Pix, s.pixels) {
		t.Fatalf("unexpected display pixels: %v", rendered)
	}
	app.Press("id:play")
	if s.Playing {
		t.Fatal("pause did not reach recording")
	}
	// Paused seeks and worker acknowledgements arrive after the button returns.
	s.seq, s.pixels = 2, []byte{0, 128, 0, 128, 0, 0, 0, 255}
	s.changes <- struct{}{}
	app.WaitUntil(time.Second, func() bool {
		app.Advance(25 * time.Millisecond)
		return bytes.Equal(app.Find("id:frame").Image.Source.Pixels.Pix, s.pixels)
	})
	if !bytes.Equal(app.Find("id:frame").Image.Source.Pixels.Pix, s.pixels) {
		t.Fatal("paused preview did not refresh")
	}
	app.Press("id:export")
	app.Advance(300 * time.Millisecond)
	app.Press("id:start-export")
	if s.output != path+".mp4" || s.fps != 30 || s.preset != "veryfast" {
		t.Fatalf("wrong export options: %+v", s)
	}
	app.Advance(300 * time.Millisecond)
	app.Press("id:cancel-export")
	if s.Exporting {
		t.Fatal("cancel did not reach exporter")
	}
}
