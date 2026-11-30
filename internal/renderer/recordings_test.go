package renderer

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type baselineFrame struct {
	Timestamp int64  `json:"timestamp"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	SHA256    string `json:"sha256"`
}

type baselineRecording struct {
	File   string `json:"file"`
	Frames uint64 `json:"frames"`
	First  int64  `json:"first"`
	Last   int64  `json:"last"`
	Error  string `json:"error"`
}

// TestRecordingBaselines is an opt-in integration suite for private recordings.
// Set GUACENC_RECORDINGS_DIR to the input directory and GUACENC_BASELINE_DIR to
// a directory containing a completed summary.jsonl and <input-name>.jsonl files.
// Each frame row contains timestamp, width, height and the SHA256 of native
// premultiplied ARGB32 bytes, including stride padding. summary.jsonl contains
// file, frames, first and last, with optional error for known-invalid inputs.
// Baselines must be generated independently; this test never updates them.
func TestRecordingBaselines(t *testing.T) {
	recordings := os.Getenv("GUACENC_RECORDINGS_DIR")
	baselines := os.Getenv("GUACENC_BASELINE_DIR")
	if recordings == "" && baselines == "" {
		t.Skip("set GUACENC_RECORDINGS_DIR and GUACENC_BASELINE_DIR for private recording regression tests")
	}
	if recordings == "" || baselines == "" {
		t.Fatal("both GUACENC_RECORDINGS_DIR and GUACENC_BASELINE_DIR must be set")
	}
	summary, err := os.Open(filepath.Join(baselines, "summary.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer summary.Close()
	decoder := json.NewDecoder(summary)
	seen := make(map[string]bool)
	for {
		var expected baselineRecording
		if err := decoder.Decode(&expected); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if expected.File == "" || filepath.Base(expected.File) != expected.File || seen[expected.File] {
			t.Fatalf("invalid or duplicate baseline filename %q", expected.File)
		}
		seen[expected.File] = true
		t.Run(expected.File, func(t *testing.T) {
			started := time.Now()
			file, err := os.Open(filepath.Join(baselines, expected.File+".jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			scanner := bufio.NewScanner(file)
			var count uint64
			var comparisonError error
			stats, renderErr := Render(context.Background(), filepath.Join(recordings, expected.File), Options{}, func(frame Frame) error {
				count++
				if !scanner.Scan() {
					comparisonError = fmt.Errorf("unexpected frame %d (baseline exhausted): %v", count, scanner.Err())
					return comparisonError
				}
				var want baselineFrame
				if err := json.Unmarshal(scanner.Bytes(), &want); err != nil {
					comparisonError = fmt.Errorf("read frame %d baseline: %w", count, err)
					return comparisonError
				}
				got := baselineFrame{
					Timestamp: frame.Timestamp, Width: frame.Width, Height: frame.Height,
					SHA256: fmt.Sprintf("%x", sha256.Sum256(frame.Data)),
				}
				if got != want {
					comparisonError = fmt.Errorf("frame %d differs: got %+v, want %+v", count, got, want)
				}
				return comparisonError
			})
			if comparisonError != nil {
				t.Fatal(comparisonError)
			}
			if scanner.Scan() {
				t.Fatalf("baseline contains more than %d rendered frames", count)
			}
			if err := scanner.Err(); err != nil {
				t.Fatal(err)
			}
			if count != expected.Frames {
				t.Fatalf("frame count: got %d, want %d", count, expected.Frames)
			}
			if expected.Error != "" {
				if renderErr == nil || !strings.Contains(renderErr.Error(), expected.Error) {
					t.Fatalf("render error: got %v, want %q", renderErr, expected.Error)
				}
				return
			}
			if renderErr != nil {
				t.Fatal(renderErr)
			}
			if stats.Frames != expected.Frames || stats.FirstTimestamp != expected.First || stats.LastTimestamp != expected.Last {
				t.Fatalf("recording timing differs: got %+v, baseline %+v", stats, expected)
			}
			report, err := json.Marshal(map[string]any{
				"file": expected.File, "frames": count, "stats": stats,
				"seconds": time.Since(started).Seconds(), "match": true,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("baseline result: %s", report)
		})
	}
	if len(seen) == 0 {
		t.Fatal("baseline summary contains no recordings")
	}
	// A partial baseline cannot silently omit another supplied recording.
	entries, err := os.ReadDir(recordings)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".gz")
		if !entry.IsDir() && (strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".replay") || strings.HasSuffix(name, ".guac")) && !seen[entry.Name()] {
			t.Errorf("recording %q has no baseline summary", entry.Name())
		}
	}
}
