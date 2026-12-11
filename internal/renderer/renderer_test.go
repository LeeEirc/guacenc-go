package renderer

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func instruction(args ...any) string {
	parts := make([]string, len(args))
	for i, arg := range args {
		text := fmt.Sprint(arg)
		parts[i] = fmt.Sprintf("%d.%s", utf8.RuneCountInString(text), text)
	}
	return strings.Join(parts, ",") + ";"
}

func recording(red, green, blue, alpha int) string {
	return instruction("size", 0, 4, 3) + instruction("rect", 0, 0, 0, 4, 3) +
		instruction("cfill", 12, 0, red, green, blue, alpha) + instruction("sync", 1000) +
		instruction("rect", 0, 1, 1, 1, 1) + instruction("cfill", 12, 0, 0, 255, 0, 255) +
		instruction("sync", 1250) + instruction("sync", 1500) + instruction("sync", 2000)
}

func writeRecording(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "recording.guac")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func frames(t *testing.T, data string, opts Options) ([]Frame, Stats) {
	t.Helper()
	var result []Frame
	stats, err := Render(context.Background(), writeRecording(t, data), opts, func(f Frame) error {
		result = append(result, f)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result, stats
}

func timestamps(frames []Frame) []int64 {
	var result []int64
	for _, f := range frames {
		result = append(result, f.Timestamp)
	}
	return result
}

func TestOriginalPixelsDimensionsAndTiming(t *testing.T) {
	data := recording(255, 0, 0, 255)
	got, stats := frames(t, data, Options{})
	if UpstreamVersion() != "1.6.0" {
		t.Fatalf("unexpected upstream version: %s", UpstreamVersion())
	}
	if !reflect.DeepEqual(timestamps(got), []int64{1000, 1250, 2000}) {
		t.Fatalf("timestamps: %v", timestamps(got))
	}
	expected := bytes.Repeat([]byte{255, 0, 0, 255}, 12)
	if !bytes.Equal(got[0].RGBA().Pix, expected) {
		t.Fatal("first frame pixels differ")
	}
	copy(expected[20:24], []byte{0, 255, 0, 255})
	if !bytes.Equal(got[1].RGBA().Pix, expected) || !bytes.Equal(got[1].Data, got[2].Data) {
		t.Fatal("changed or final frame pixels differ")
	}
	for _, f := range got {
		if f.Width != 4 || f.Height != 3 {
			t.Fatalf("dimensions: %dx%d", f.Width, f.Height)
		}
	}
	if stats != (Stats{Frames: 3, BytesRead: uint64(len(data)), FirstTimestamp: 1000, LastTimestamp: 2000}) {
		t.Fatalf("stats: %+v", stats)
	}
	// Pixels are independently owned after all native buffers are destroyed.
	if !bytes.Equal(got[0].RGBA().Pix, bytes.Repeat([]byte{255, 0, 0, 255}, 12)) {
		t.Fatal("first frame changed after later rendering")
	}
}

func TestEverySyncAndPremultipliedAlpha(t *testing.T) {
	got, _ := frames(t, recording(255, 0, 0, 128), Options{AllSyncs: true})
	if !reflect.DeepEqual(timestamps(got), []int64{1000, 1250, 1500, 2000}) {
		t.Fatalf("timestamps: %v", timestamps(got))
	}
	if !bytes.Equal(got[0].RGBA().Pix[:4], []byte{255, 0, 0, 128}) {
		t.Fatalf("alpha conversion: %v", got[0].RGBA().Pix[:4])
	}
}

func TestLayerCompositing(t *testing.T) {
	data := instruction("size", 0, 4, 3) + instruction("rect", 0, 0, 0, 4, 3) +
		instruction("cfill", 12, 0, 255, 0, 0, 255) + instruction("size", 1, 1, 1) +
		instruction("rect", 1, 0, 0, 1, 1) + instruction("cfill", 12, 1, 0, 0, 255, 255) +
		instruction("move", 1, 0, 2, 1, 0) + instruction("sync", 1000)
	got, _ := frames(t, data, Options{})
	expected := bytes.Repeat([]byte{255, 0, 0, 255}, 12)
	copy(expected[24:28], []byte{0, 0, 255, 255})
	if !bytes.Equal(got[0].RGBA().Pix, expected) {
		t.Fatal("layer composition differs")
	}
}

func TestCursorBeforeScreenSize(t *testing.T) {
	data := instruction("size", -1, 1, 1) + instruction("rect", -1, 0, 0, 1, 1) +
		instruction("cfill", 12, -1, 0, 0, 255, 255) + instruction("cursor", 0, 0, -1, 0, 0, 1, 1) +
		instruction("mouse", 1, 1, 0, 100) + instruction("size", 0, 4, 3) +
		instruction("rect", 0, 0, 0, 4, 3) + instruction("cfill", 12, 0, 255, 0, 0, 255) + instruction("sync", 1000)
	got, _ := frames(t, data, Options{})
	if len(got) != 1 || got[0].Timestamp != 1000 || !bytes.Equal(got[0].RGBA().Pix[20:24], []byte{0, 0, 255, 255}) {
		t.Fatal("cursor presentation differs")
	}
}

func TestResolutionAndMouseTimestamps(t *testing.T) {
	data := recording(255, 0, 0, 255) + instruction("size", 0, 6, 2) + instruction("sync", 2100) + instruction("mouse", 1, 1, 0, 2300)
	got, _ := frames(t, data, Options{})
	last := got[len(got)-2:]
	for i, f := range last {
		if f.Width != 6 || f.Height != 2 || f.Timestamp != []int64{2100, 2300}[i] {
			t.Fatalf("resolution change frame: %+v", f)
		}
	}
	got, stats := frames(t, recording(255, 0, 0, 255)+instruction("mouse", 1, 1, 0, 1900)+instruction("sync", 2500), Options{})
	if !reflect.DeepEqual(timestamps(got), []int64{1000, 1250, 2500}) || stats.LastTimestamp != 2500 {
		t.Fatalf("stale mouse timestamps: %v, %+v", timestamps(got), stats)
	}
}

func TestDisposeKeepsFinalPixels(t *testing.T) {
	got, _ := frames(t, recording(255, 0, 0, 255)+instruction("dispose", 0), Options{})
	if !reflect.DeepEqual(timestamps(got), []int64{1000, 1250, 2000}) || !bytes.Equal(got[1].Data, got[2].Data) {
		t.Fatal("last frame lost after dispose")
	}
}

func TestImageCodecs(t *testing.T) {
	got, _ := frames(t, recording(255, 0, 0, 255), Options{})
	var encoded bytes.Buffer
	if err := got[0].PNG(&encoded); err != nil {
		t.Fatal(err)
	}
	image, err := png.Decode(bytes.NewReader(encoded.Bytes()))
	if err != nil || image.Bounds().Dx() != 4 || image.Bounds().Dy() != 3 {
		t.Fatalf("invalid encoded PNG: %v", err)
	}
	for _, format := range []string{"png", "jpeg", "webp"} {
		t.Run(format, func(t *testing.T) {
			data := encoded.Bytes()
			width, height := 4, 3
			if format != "png" {
				ext := format
				if ext == "jpeg" {
					ext = "jpg"
				}
				data, err = os.ReadFile(filepath.Join("..", "..", "tests", "data", "red."+ext))
				if err != nil {
					t.Fatal(err)
				}
			}
			stream := instruction("size", 0, width, height) + instruction("img", 0, 12, 0, "image/"+format, 0, 0) +
				instruction("blob", 0, base64.StdEncoding.EncodeToString(data)) + instruction("end", 0) + instruction("sync", 1000)
			decoded, _ := frames(t, stream, Options{})
			if len(decoded) != 1 || decoded[0].Width != width || decoded[0].Height != height {
				t.Fatal("decoded dimensions differ")
			}
			pixels := decoded[0].RGBA().Pix
			for i := 0; i < len(pixels); i += 4 {
				if pixels[i] < 250 || pixels[i+1] > 4 || pixels[i+2] > 4 || pixels[i+3] != 255 {
					t.Fatalf("decoded color: %v", pixels[i:i+4])
				}
			}
		})
	}
}

func TestGzipMagicAndUTF8(t *testing.T) {
	data := instruction("name", "录像😀") + recording(255, 0, 0, 255)
	var compressed bytes.Buffer
	w := gzip.NewWriter(&compressed)
	if _, err := io.WriteString(w, data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	// Detect compression even without a .gz extension.
	path := writeRecording(t, compressed.String())
	var got []Frame
	stats, err := Render(context.Background(), path, Options{}, func(f Frame) error { got = append(got, f); return nil })
	if err != nil || stats.BytesRead != uint64(len(data)) || !reflect.DeepEqual(timestamps(got), []int64{1000, 1250, 2000}) {
		t.Fatalf("gzip render: %v, %+v, %v", err, stats, timestamps(got))
	}
	if !bytes.Equal(got[0].RGBA().Pix, bytes.Repeat([]byte{255, 0, 0, 255}, 12)) {
		t.Fatal("gzip pixels differ")
	}
	// gzip CRC/truncation errors must not produce a successful partial render.
	broken := compressed.Bytes()[:compressed.Len()-5]
	if _, err := Render(context.Background(), writeRecording(t, string(broken)), Options{}, func(Frame) error { return nil }); err == nil {
		t.Fatal("truncated gzip was accepted")
	}
	opts := Options{SkipDamagedImages: true}
	if stats, err := Render(context.Background(), writeRecording(t, string(broken)), opts, func(Frame) error { return nil }); err != nil || stats.LastTimestamp != 2000 {
		t.Fatalf("playback of interrupted gzip: %+v, %v", stats, err)
	}
}

func TestPlaybackSkipsDamagedImageStreams(t *testing.T) {
	jpeg, err := os.ReadFile(filepath.Join("..", "..", "tests", "data", "red.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	red := base64.StdEncoding.EncodeToString(jpeg)
	img := func(id int, format string) string { return instruction("img", id, 12, 0, "image/"+format, 0, 0) }
	blob := func(id int, data string) string { return instruction("blob", id, data) }
	end := func(id int) string { return instruction("end", id) }
	opts := Options{SkipDamagedImages: true}
	for name, damaged := range map[string]string{
		"orphan":                  blob(0, "AAAA") + end(0),
		"short PNG":               img(0, "png") + blob(0, "iVBO") + end(0),
		"short WebP":              img(0, "webp") + blob(0, "UklG") + end(0),
		"short JPEG":              img(0, "jpeg") + blob(0, "/9j/") + end(0),
		"missing JPEG end marker": img(0, "jpeg") + blob(0, base64.StdEncoding.EncodeToString(jpeg[:len(jpeg)-2])) + end(0),
		"missing data":            img(0, "jpeg") + blob(0, red) + instruction("blob", 0) + end(0),
		"invalid base64":          img(0, "jpeg") + blob(0, red) + blob(0, "!bad") + end(0),
		"unsupported layer":       instruction("img", 0, 12, 100, "image/jpeg", 0, 0) + blob(0, red) + end(0),
		"unsupported buffer":      instruction("img", 0, 12, -4097, "image/jpeg", 0, 0) + blob(0, red) + end(0),
		"overstated size":         img(0, "jpeg") + blob(0, red) + "4.blob,1.0,4096.AA==;" + end(0),
		"understated size":        img(0, "jpeg") + blob(0, red) + "4.blob,1.0,2.AA==;" + end(0),
		"embedded instruction":    img(0, "jpeg") + blob(0, "AA==;4.sync,4.9876;") + end(0),
		"oversized blob":          img(0, "jpeg") + instruction("blob", 0, strings.Repeat("A", 40000)) + end(0),
	} {
		t.Run(name, func(t *testing.T) {
			// A second valid image spans the damage on another stream ID.
			data := instruction("size", 0, 4, 3) + instruction("rect", 0, 0, 0, 4, 3) +
				instruction("cfill", 12, 0, 0, 0, 255, 255) + instruction("sync", 1000) +
				img(1, "jpeg") + blob(1, red) + damaged + instruction("sync", 1100) +
				end(1) + instruction("sync", 1200) + instruction("rect", 0, 0, 0, 4, 3) +
				instruction("cfill", 12, 0, 0, 0, 255, 255) + img(0, "jpeg") + blob(0, red) + end(0) +
				instruction("sync", 1300) + instruction("sync", 1500) + "4.blob,1.0,16.QU"
			got, _ := frames(t, data, opts)
			if !reflect.DeepEqual(timestamps(got), []int64{1000, 1100, 1200, 1300, 1500}) {
				t.Fatalf("presentations: %v", timestamps(got))
			}
			for i, frame := range got {
				pixel := frame.RGBA().Pix[:4]
				if i < 2 && !bytes.Equal(pixel, []byte{0, 0, 255, 255}) ||
					i >= 2 && (pixel[0] < 250 || pixel[1] > 4 || pixel[2] > 4 || pixel[3] != 255) {
					t.Fatalf("frame %d: unexpected pixel %v", i, pixel)
				}
			}
			stats, err := Inspect(context.Background(), writeRecording(t, data), opts)
			if err != nil || stats.Frames != 5 || stats.LastTimestamp != 1500 {
				t.Fatalf("playback inspection: %+v, %v", stats, err)
			}
		})
	}
	// Exporters still receive a decode error without libjpeg exiting the process.
	path := writeRecording(t, img(0, "jpeg")+blob(0, "/9j/")+end(0))
	if _, err := Render(context.Background(), path, Options{}, func(Frame) error { return nil }); err == nil {
		t.Fatal("strict render accepted a damaged JPEG")
	}
}

func TestBlobOverlappingFollowingSync(t *testing.T) {
	sync := instruction("sync", 1050)
	data := instruction("size", 0, 4, 3) + instruction("sync", 1000) +
		instruction("img", 0, 12, 0, "image/png", 0, 0) +
		fmt.Sprintf("4.blob,1.0,%d.AA==;", len("AA==")+len(sync)) + sync + instruction("end", 0)
	opts := Options{SkipDamagedImages: true, AllSyncs: true}
	got, _ := frames(t, data, opts)
	if !reflect.DeepEqual(timestamps(got), []int64{1000, 1050}) {
		t.Fatalf("presentations: %v", timestamps(got))
	}
	stats, err := Inspect(context.Background(), writeRecording(t, data), opts)
	if err != nil || stats.Frames != 2 || stats.LastTimestamp != 1050 {
		t.Fatalf("inspection: %+v, %v", stats, err)
	}
}

func TestStrictRenderRequiresAnEndForEachImage(t *testing.T) {
	jpeg, err := os.ReadFile(filepath.Join("..", "..", "tests", "data", "red.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	start := instruction("img", 5, 12, 0, "image/jpeg", 0, 0)
	complete := start + instruction("blob", 5, base64.StdEncoding.EncodeToString(jpeg)) + instruction("end", 5)
	for _, tc := range []struct {
		name    string
		streams string
		wantErr bool
	}{
		{"reuse after end", complete + complete, false},
		{"reuse before end", start + complete, true},
		{"one of two still open", instruction("img", 6, 12, 0, "image/png", 0, 0) + complete, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeRecording(t, instruction("size", 0, 4, 3)+tc.streams+instruction("sync", 1000))
			_, err := Render(context.Background(), path, Options{}, func(Frame) error { return nil })
			if (err != nil) != tc.wantErr {
				t.Fatalf("strict render: %v", err)
			}
		})
	}
}

func TestUnicodePathAndBinaryRecording(t *testing.T) {
	path := filepath.Join(t.TempDir(), "录像 😀.guac")
	// These bytes must survive Windows CRT reads unchanged: text mode would
	// translate CRLF and treat control-Z as end-of-file inside the instruction.
	data := instruction("name", "录像\r\n\x1a😀") + recording(255, 0, 0, 255)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	stats, err := Render(context.Background(), path, Options{}, func(Frame) error { return nil })
	if err != nil || stats.Frames != 3 || stats.BytesRead != uint64(len(data)) {
		t.Fatalf("render Unicode path and binary bytes: %+v, %v", stats, err)
	}
	stats, err = Inspect(context.Background(), path, Options{})
	if err != nil || stats.LastTimestamp != 2000 || stats.BytesRead != uint64(len(data)) {
		t.Fatalf("inspect Unicode path and binary bytes: %+v, %v", stats, err)
	}
}

func TestCallbackErrorsPanicAndReentry(t *testing.T) {
	path := writeRecording(t, recording(255, 0, 0, 255))
	sentinel := errors.New("stop callback")
	for _, timestamp := range []int64{1000, 2000} {
		_, err := Render(context.Background(), path, Options{}, func(f Frame) error {
			if f.Timestamp == timestamp {
				return sentinel
			}
			return nil
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("callback error changed: %v", err)
		}
	}
	func() {
		defer func() {
			if got := recover(); got != sentinel {
				t.Errorf("callback panic changed: %v", got)
			}
		}()
		_, _ = Render(context.Background(), path, Options{}, func(Frame) error { panic(sentinel) })
	}()
	_, err := Render(context.Background(), path, Options{}, func(Frame) error {
		_, nested := Render(context.Background(), path, Options{}, func(Frame) error { return nil })
		return nested
	})
	if err == nil || !strings.Contains(err.Error(), "re-entered") {
		t.Fatalf("reentry result: %v", err)
	}
	if stats, err := Render(context.Background(), path, Options{}, func(Frame) error { return nil }); err != nil || stats.Frames != 3 {
		t.Fatalf("resources not released: %v, %+v", err, stats)
	}
}

func TestConcurrentRenders(t *testing.T) {
	var group sync.WaitGroup
	for _, red := range []int{20, 70, 120, 170} {
		path := writeRecording(t, recording(red, 0, 0, 255))
		group.Go(func() {
			var first *Frame
			_, err := Render(context.Background(), path, Options{}, func(f Frame) error {
				if first == nil {
					first = &f
				}
				return nil
			})
			if err != nil || first == nil || !bytes.Equal(first.RGBA().Pix[:4], []byte{byte(red), 0, 0, 255}) {
				t.Errorf("concurrent render red=%d: %v", red, err)
			}
		})
	}
	group.Wait()
}

func TestCancellationAndIndependentInspection(t *testing.T) {
	path := writeRecording(t, recording(255, 0, 0, 255))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Render(ctx, path, Options{}, func(Frame) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancel: %v", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	_, err := Render(ctx, path, Options{}, func(Frame) error { cancel(); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("callback cancel: %v", err)
	}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		once := sync.Once{}
		_, err := Render(context.Background(), path, Options{}, func(Frame) error {
			once.Do(func() { close(entered); <-release })
			return nil
		})
		done <- err
	}()
	<-entered
	defer func() { close(release); <-done }()
	ctx, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := Render(ctx, path, Options{}, func(Frame) error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancel waiting for render mutex: %v", err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	stats, err := Inspect(ctx, path, Options{})
	if err != nil || stats.Frames != 4 || stats.FirstTimestamp != 1000 || stats.LastTimestamp != 2000 {
		t.Fatalf("inspection blocked by paused render: %v, %+v", err, stats)
	}
}

func TestMalformedInputAndInvalidFrames(t *testing.T) {
	for _, suffix := range []string{"1", "0", "4.sync,4.200", "bad"} {
		path := writeRecording(t, recording(255, 0, 0, 255)+suffix)
		if _, err := Render(context.Background(), path, Options{}, func(Frame) error { return nil }); err == nil {
			t.Errorf("accepted malformed suffix %q", suffix)
		}
		if _, err := Inspect(context.Background(), path, Options{}); err == nil {
			t.Errorf("inspection accepted malformed suffix %q", suffix)
		}
	}
	if _, err := Render(context.Background(), writeRecording(t, instruction("size", 0)), Options{}, func(Frame) error { return nil }); err == nil {
		t.Fatal("accepted incomplete size instruction")
	}
	if err := (Frame{}).PNG(io.Discard); err == nil || (Frame{}).RGBA() != nil {
		t.Fatal("invalid frame accepted")
	}
	if _, err := Render(context.Background(), "\x00", Options{}, func(Frame) error { return nil }); err == nil {
		t.Fatal("NUL in path accepted")
	}
}
