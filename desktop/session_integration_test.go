package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func waitState(t *testing.T, s *session, condition func(desktopState) bool) desktopState {
	t.Helper()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	for {
		state := s.State()
		if state.Error != "" {
			t.Fatal(state.Error)
		}
		if condition(state) {
			return state
		}
		select {
		case <-s.Changes():
		case <-deadline.C:
			t.Fatalf("timed out: %+v", state)
		}
	}
}

func TestEnginePlaybackAndExport(t *testing.T) {
	engine := os.Getenv("GUACENC_TEST_ENGINE")
	if engine == "" {
		t.Skip("set GUACENC_TEST_ENGINE to the target's built engine")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "recording.part.gz")
	var data strings.Builder
	instruction := func(fields ...any) {
		for i, field := range fields {
			if i != 0 {
				data.WriteByte(',')
			}
			v := fmt.Sprint(field)
			fmt.Fprintf(&data, "%d.%s", len(v), v)
		}
		data.WriteByte(';')
	}
	instruction("size", 0, 64, 32)
	fill := func(red, blue, timestamp int) {
		instruction("rect", 0, 0, 0, 64, 32)
		instruction("cfill", 12, 0, red, 0, blue, 255)
		instruction("sync", timestamp)
	}
	fill(255, 0, 1000)
	fill(0, 255, 3000)
	instruction("sync", 6000)
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write([]byte(data.String())); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, compressed.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	s := newSession()
	s.engine = engine
	t.Cleanup(s.Close)
	if err := s.Open(path); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, func(st desktopState) bool { return !st.Loading && st.Duration == 5 })
	if err := s.Control("pause", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Control("seek", 0); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, func(st desktopState) bool {
		pix, _, _, _, _ := s.Frame(0)
		return !st.Playing && !st.Loading && st.Position == 0 && len(pix) > 0 && pix[0] == 255
	})
	pix, w, h, _, seq := s.Frame(0)
	if w != 64 || h != 32 || pix[0] != 255 || pix[2] != 0 || pix[3] != 255 {
		t.Fatalf("first frame %dx%d: %v", w, h, pix[:min(len(pix), 4)])
	}
	if err := s.Control("seek", 2.5); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, func(st desktopState) bool {
		pix, _, _, _, _ := s.Frame(seq)
		return !st.Loading && !st.Playing && st.Position == 2.5 && len(pix) > 0 && pix[2] == 255 && pix[0] == 0
	})
	if err := s.Control("speed", 2); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, func(st desktopState) bool { return st.Speed == 2 })
	if _, err := os.Stat(filepath.Join(filepath.Dir(engine), programName("ffmpeg"))); err != nil {
		if _, err := exec.LookPath("ffmpeg"); err != nil {
			t.Skip("ffmpeg unavailable")
		}
	}
	output := filepath.Join(dir, "output.mp4")
	if err := s.Export(output, 24, "veryfast"); err != nil {
		t.Fatal(err)
	}
	st := waitState(t, s, func(st desktopState) bool { return !st.Exporting })
	if st.ExportPosition != 5 {
		t.Fatalf("export progress: %+v", st)
	}
	mp4, err := os.ReadFile(output)
	if err != nil || len(mp4) < 8 || string(mp4[4:8]) != "ftyp" {
		t.Fatalf("missing MP4: %v, %s", err, st.ExportStatus)
	}
	if _, err := exec.LookPath("ffprobe"); err == nil {
		probe, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=codec_name,width,height,nb_frames", "-of", "json", output).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %s", st.ExportStatus, err, probe)
		}
		var result struct {
			Streams []struct {
				Codec         string `json:"codec_name"`
				Width, Height int
				Frames        string `json:"nb_frames"`
			}
		}
		if err := json.Unmarshal(probe, &result); err != nil || len(result.Streams) != 1 {
			t.Fatalf("ffprobe: %s", probe)
		}
		stream := result.Streams[0]
		if stream.Codec != "h264" || stream.Frames != "120" || stream.Width != 64 || stream.Height != 32 {
			t.Fatal(stream)
		}
	}
	if err := s.Export(output, 24, "veryfast"); err == nil {
		t.Fatal("existing video replaced")
	}
	cancelPath := filepath.Join(dir, "cancelled.mp4")
	if err := s.Export(cancelPath, 120, "slow"); err != nil {
		t.Fatal(err)
	}
	s.CancelExport()
	waitState(t, s, func(st desktopState) bool { return !st.Exporting })
	if _, err := os.Stat(cancelPath); !os.IsNotExist(err) {
		t.Fatalf("cancelled output: %v", err)
	}
	if temps, _ := filepath.Glob(filepath.Join(dir, ".guacenc-video-*")); len(temps) != 0 {
		t.Fatal(temps)
	}
}
