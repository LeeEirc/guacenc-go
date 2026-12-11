package export

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/LeeEirc/guacenc-go/internal/renderer"
)

func instruction(parts ...any) string {
	values := make([]string, len(parts))
	for i, part := range parts {
		s := fmt.Sprint(part)
		values[i] = fmt.Sprintf("%d.%s", utf8.RuneCountInString(s), s)
	}
	return strings.Join(values, ",") + ";"
}

func fixture(t *testing.T, resize bool) string {
	t.Helper()
	data := instruction("size", 0, 4, 3) + instruction("rect", 0, 0, 0, 4, 3) +
		instruction("cfill", 12, 0, 255, 0, 0, 255) + instruction("sync", 1000)
	w, h := 4, 3
	if resize {
		w, h = 6, 2
		data += instruction("size", 0, w, h)
	}
	data += instruction("rect", 0, 0, 0, w, h) + instruction("cfill", 12, 0, 0, 255, 0, 255) +
		instruction("sync", 1250) + instruction("sync", 1500) + instruction("sync", 2000)
	path := filepath.Join(t.TempDir(), "input.guac")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFramesPixelsMetadataAndResolution(t *testing.T) {
	input := fixture(t, true)
	output := filepath.Join(t.TempDir(), "frames")
	stats, err := Frames(context.Background(), input, output, FramesOptions{Format: "rgba"})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Frames != 3 {
		t.Fatalf("frames=%d", stats.Frames)
	}
	manifest, err := os.ReadFile(filepath.Join(output, "frames.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(manifest), []byte{'\n'})
	if len(lines) != 3 {
		t.Fatalf("rows=%d", len(lines))
	}
	for i, line := range lines {
		var record frameRecord
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		wantW, wantH := 4, 3
		wantTime := []int64{1000, 1250, 2000}[i]
		wantPixel := []byte{255, 0, 0, 255}
		if i > 0 {
			wantW, wantH = 6, 2
			wantPixel = []byte{0, 255, 0, 255}
		}
		if record.Width != wantW || record.Height != wantH || record.Timestamp != wantTime || record.Stride == nil || *record.Stride != wantW*4 {
			t.Fatalf("row %d: %+v", i, record)
		}
		pixels, err := os.ReadFile(filepath.Join(output, record.File))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(pixels, bytes.Repeat(wantPixel, wantW*wantH)) {
			t.Fatalf("frame %d pixels mismatch", i)
		}
	}
	if _, err := Frames(context.Background(), input, output, FramesOptions{}); err == nil {
		t.Fatal("accepted nonempty output directory")
	}
}

func TestVideoRejectsUnclosedImageStream(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "unfinished.guac")
	output := filepath.Join(dir, "unfinished.mp4")
	data := instruction("size", 0, 8, 8) + instruction("sync", 1000) +
		instruction("img", 7, 12, 0, "image/png", 0, 0) + instruction("blob", 7, "iVBO") +
		instruction("sync", 1200)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Video(context.Background(), path, output, VideoOptions{}); err == nil || !strings.Contains(err.Error(), "image stream 7") {
		t.Fatalf("expected unfinished stream error, got %v", err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("unexpected output: %v", err)
	}
	if temps, err := filepath.Glob(filepath.Join(dir, ".guacenc-video-*")); err != nil || len(temps) != 0 {
		t.Fatalf("temporary output: %v, %v", temps, err)
	}
}

func TestFramesRollbackOnMalformedRecording(t *testing.T) {
	input := fixture(t, false)
	f, err := os.OpenFile(input, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("4.sync,4.200")
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	output := t.TempDir()
	if _, err := Frames(context.Background(), input, output, FramesOptions{}); err == nil {
		t.Fatal("malformed recording accepted")
	}
	entries, err := os.ReadDir(output)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed export left files: %v %v", entries, err)
	}
}

func TestSnapshotUsesStateAtTimeAndRejectsBeyondEnd(t *testing.T) {
	input := fixture(t, false)
	for _, tc := range []struct {
		at  time.Duration
		red bool
	}{{0, true}, {200 * time.Millisecond, true}, {250 * time.Millisecond, false}, {time.Second, false}} {
		t.Run(tc.at.String(), func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "snapshot.png")
			if err := Snapshot(context.Background(), input, output, tc.at, false); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(output)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			img, err := png.Decode(f)
			if err != nil {
				t.Fatal(err)
			}
			r, g, b, a := img.At(0, 0).RGBA()
			if b != 0 || a != 65535 || (tc.red && (r != 65535 || g != 0)) || (!tc.red && (r != 0 || g != 65535)) {
				t.Fatalf("wrong pixel: %d %d %d %d", r, g, b, a)
			}
			if err := Snapshot(context.Background(), input, output, tc.at, false); err == nil {
				t.Fatal("overwrote existing snapshot")
			}
		})
	}
	for _, at := range []time.Duration{-1, time.Second + time.Nanosecond, 2 * time.Second} {
		output := filepath.Join(t.TempDir(), "snapshot.png")
		if err := Snapshot(context.Background(), input, output, at, false); err == nil {
			t.Fatalf("accepted time %s", at)
		}
		if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected output: %v", err)
		}
	}
}

func requireFFmpeg(t *testing.T) {
	t.Helper()
	for _, program := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(program); err != nil {
			t.Skipf("%s unavailable", program)
		}
	}
}

func decodeVideo(t *testing.T, path string) ([]byte, float64, int) {
	t.Helper()
	metadata, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=width,height,codec_name,nb_frames,duration", "-of", "json", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	var info struct {
		Streams []struct {
			Width, Height int
			Codec         string `json:"codec_name"`
			Frames        string `json:"nb_frames"`
			Duration      string `json:"duration"`
		}
	}
	if err := json.Unmarshal(metadata, &info); err != nil {
		t.Fatal(err)
	}
	if len(info.Streams) != 1 {
		t.Fatalf("streams: %s", metadata)
	}
	s := info.Streams[0]
	if s.Width != 64 || s.Height != 48 || s.Codec != "h264" {
		t.Fatalf("unexpected stream: %s", metadata)
	}
	duration, err := strconv.ParseFloat(s.Duration, 64)
	if err != nil {
		t.Fatal(err)
	}
	frames, err := strconv.Atoi(s.Frames)
	if err != nil {
		t.Fatal(err)
	}
	pixels, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-f", "rawvideo", "-pix_fmt", "rgb24", "pipe:1").Output()
	if err != nil {
		t.Fatal(err)
	}
	if len(pixels) != 64*48*3*frames {
		t.Fatalf("decoded size=%d frames=%d", len(pixels), frames)
	}
	return pixels, duration, frames
}

func TestVideoTimingPixelsAndResize(t *testing.T) {
	requireFFmpeg(t)
	input := fixture(t, true)
	output := filepath.Join(t.TempDir(), "output.mp4")
	stats, err := Video(context.Background(), input, output, VideoOptions{Width: 64, Height: 48, FPS: 30})
	if err != nil {
		t.Fatal(err)
	}
	if stats.LastTimestamp-stats.FirstTimestamp != 1000 {
		t.Fatalf("stats: %+v", stats)
	}
	pixels, duration, frames := decodeVideo(t, output)
	if duration < 1 || duration > 1.0+1.0/30 || frames != 30 {
		t.Fatalf("duration=%f frames=%d", duration, frames)
	}
	for frame := 0; frame < frames; frame++ {
		offset := (frame*64*48 + 24*64 + 32) * 3
		r, g, b := pixels[offset], pixels[offset+1], pixels[offset+2]
		if frame < 8 {
			if r < 220 || g > 25 || b > 25 {
				t.Fatalf("frame %d should be red: %d %d %d", frame, r, g, b)
			}
		} else if g < 220 || r > 25 || b > 25 {
			t.Fatalf("frame %d should be green: %d %d %d", frame, r, g, b)
		}
	}
	// The later 3:1 image has black letterboxing within the fixed 4:3 canvas.
	offset := (15*64*48 + 2*64 + 32) * 3
	if pixels[offset] > 20 || pixels[offset+1] > 20 || pixels[offset+2] > 20 {
		t.Fatal("resized frame was stretched instead of letterboxed")
	}
}

func TestVideoRoundingAndZeroDuration(t *testing.T) {
	requireFFmpeg(t)
	for _, duration := range []int{0, 1, 1001} {
		t.Run(strconv.Itoa(duration), func(t *testing.T) {
			input := filepath.Join(t.TempDir(), "input.guac")
			data := instruction("size", 0, 4, 3) + instruction("rect", 0, 0, 0, 4, 3) + instruction("cfill", 12, 0, 255, 0, 0, 255) + instruction("sync", 1000)
			if duration > 0 {
				data += instruction("sync", 1000+duration)
			}
			if err := os.WriteFile(input, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			output := filepath.Join(t.TempDir(), "video.mp4")
			if _, err := Video(context.Background(), input, output, VideoOptions{Width: 64, Height: 48, FPS: 30}); err != nil {
				t.Fatal(err)
			}
			_, seconds, frames := decodeVideo(t, output)
			want := max(1, (duration*30+999)/1000)
			if frames != want || seconds < float64(duration)/1000 || seconds > float64(duration)/1000+1.0/30+0.000001 {
				t.Fatalf("duration=%d result=%f frames=%d want=%d", duration, seconds, frames, want)
			}
		})
	}
}

func TestVideoFailurePreservesExistingOutputAndCancellation(t *testing.T) {
	requireFFmpeg(t)
	input := fixture(t, false)
	if _, err := Video(context.Background(), input, input, VideoOptions{Overwrite: true}); err == nil {
		t.Fatal("accepted overwriting the source recording")
	}
	output := filepath.Join(t.TempDir(), "video.mp4")
	if err := os.WriteFile(output, []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Video(context.Background(), input, output, VideoOptions{}); err == nil {
		t.Fatal("overwrote existing output")
	}
	bad := filepath.Join(t.TempDir(), "bad.guac")
	if err := os.WriteFile(bad, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Video(context.Background(), bad, output, VideoOptions{Overwrite: true}); err == nil {
		t.Fatal("invalid recording accepted")
	}
	kept, err := os.ReadFile(output)
	if err != nil || string(kept) != "keep me" {
		t.Fatalf("output damaged: %q %v", kept, err)
	}
	long := filepath.Join(t.TempDir(), "long.guac")
	data := instruction("size", 0, 4, 3) + instruction("sync", 1000) + instruction("sync", 100000000)
	if err := os.WriteFile(long, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Video(ctx, long, output, VideoOptions{Overwrite: true, Width: 64, Height: 48}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancel error: %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("cancellation took too long")
	}
	kept, err = os.ReadFile(output)
	if err != nil || string(kept) != "keep me" {
		t.Fatalf("cancel damaged output: %q %v", kept, err)
	}
	entries, err := os.ReadDir(filepath.Dir(output))
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary outputs leaked: %v %v", entries, err)
	}
}

func TestVideoCanvasRespectsPremultiplicationAndStride(t *testing.T) {
	frame := renderer.Frame{Width: 1, Height: 1, Stride: 8, Data: make([]byte, 8)}
	binary.NativeEndian.PutUint32(frame.Data, 0x80800000)
	binary.NativeEndian.PutUint32(frame.Data[4:], 0xffffffff) // padding is not an image pixel
	canvas := videoCanvas{width: 2, height: 4}
	pixels, err := canvas.prepare(frame)
	if err != nil {
		t.Fatal(err)
	}
	for y := 0; y < 4; y++ {
		for x := 0; x < 2; x++ {
			want := byte(0)
			if y == 1 || y == 2 {
				want = 128
			}
			i := (y*2 + x) * 4
			if rgb := binary.NativeEndian.Uint32(pixels[i:]) & 0xffffff; rgb != uint32(want)<<16 {
				t.Fatalf("pixel (%d,%d): %x", x, y, rgb)
			}
		}
	}
}

func TestVideoReportsEncoderFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test encoder is a POSIX shell script")
	}
	input := fixture(t, false)
	dir := t.TempDir()
	encoder := filepath.Join(dir, "encoder")
	if err := os.WriteFile(encoder, []byte("#!/bin/sh\nprintf 'encoder failed deliberately\\n' >&2\nexit 7\n"), 0700); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "video.mp4")
	_, err := Video(context.Background(), input, output, VideoOptions{FFmpeg: encoder})
	if err == nil || !strings.Contains(err.Error(), "encoder failed deliberately") {
		t.Fatalf("missing encoder diagnostics: %v", err)
	}
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed encoder produced output: %v", err)
	}
}

func TestVideoNativeCanvasSkipsCopyAndRemovesPadding(t *testing.T) {
	canvas := videoCanvas{width: 2, height: 2}
	f := renderer.Frame{Width: 2, Height: 2, Stride: 8, Data: make([]byte, 16)}
	out, err := canvas.prepare(f)
	if err != nil || &out[0] != &f.Data[0] || canvas.pixels != nil {
		t.Fatalf("native frame reused=%v err=%v", len(out) > 0 && &out[0] == &f.Data[0], err)
	}
	f.Stride = 12
	f.Data = []byte("abcdefgh####ijklmnop####")
	out, err = canvas.prepare(f)
	if err != nil || string(out) != "abcdefghijklmnop" {
		t.Fatalf("padded frame %q: %v", out, err)
	}
}

func TestVideoPresetAndProgress(t *testing.T) {
	requireFFmpeg(t)
	input := fixture(t, true)
	path := filepath.Join(t.TempDir(), "out.mp4")
	if _, err := Video(t.Context(), input, path, VideoOptions{Preset: "unknown"}); err == nil {
		t.Fatal("accepted unknown preset")
	}
	var progress []time.Duration
	_, err := Video(t.Context(), input, path, VideoOptions{Preset: "ultrafast", OnProgress: func(d time.Duration) {
		progress = append(progress, d)
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(progress) == 0 || progress[len(progress)-1] != time.Second {
		t.Fatalf("progress %v", progress)
	}
	for i, d := range progress {
		if d < 0 || (i > 0 && d < progress[i-1]) {
			t.Fatalf("progress %v", progress)
		}
	}
}

func BenchmarkPrepareVideo1080p(b *testing.B) {
	canvas := videoCanvas{width: 1920, height: 1080}
	f := renderer.Frame{Width: 1920, Height: 1080, Stride: 1920 * 4, Data: make([]byte, 1920*1080*4)}
	b.ReportAllocs()
	for b.Loop() {
		_, err := canvas.prepare(f)
		if err != nil {
			b.Fatal(err)
		}
	}
}
