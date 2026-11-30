// Package export writes recording frames, snapshots, and H.264 MP4 video.
package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/LeeEirc/guacenc-go/internal/renderer"
)

type FramesOptions struct {
	Format   string
	AllSyncs bool
	Force    bool
}

type frameRecord struct {
	File      string `json:"file"`
	Timestamp int64  `json:"timestamp"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Format    string `json:"format"`
	Stride    *int   `json:"stride"`
}

// Frames exports original-size PNG or packed, straight-alpha RGBA frames.
// The destination must not exist or must be an empty directory. Files created
// by this invocation are removed if rendering fails.
func Frames(ctx context.Context, path, directory string, opts FramesOptions) (stats renderer.Stats, err error) {
	if opts.Format == "" {
		opts.Format = "png"
	}
	if opts.Format != "png" && opts.Format != "rgba" {
		return stats, fmt.Errorf("unsupported frame format %q (use png or rgba)", opts.Format)
	}
	created := false
	entries, readErr := os.ReadDir(directory)
	if errors.Is(readErr, os.ErrNotExist) {
		if err = os.MkdirAll(directory, 0755); err != nil {
			return stats, err
		}
		created = true
	} else if readErr != nil {
		return stats, readErr
	} else if len(entries) != 0 {
		return stats, errors.New("frame output directory must be empty")
	}
	count := 0
	name := func(n int) string { return fmt.Sprintf("frame_%08d.%s", n, opts.Format) }
	manifestPath := filepath.Join(directory, "frames.jsonl")
	manifest, err := os.OpenFile(manifestPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		if created {
			_ = os.Remove(directory)
		}
		return stats, err
	}
	defer func() {
		if closeErr := manifest.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(manifestPath)
			for i := 0; i < count; i++ {
				_ = os.Remove(filepath.Join(directory, name(i)))
			}
			if created {
				_ = os.Remove(directory)
			}
		}
	}()
	metadata := json.NewEncoder(manifest)
	stats, err = renderer.Render(ctx, path, renderer.Options{AllSyncs: opts.AllSyncs, Force: opts.Force}, func(frame renderer.Frame) error {
		filename := name(count)
		output, err := os.OpenFile(filepath.Join(directory, filename), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
		count++
		row := frameRecord{File: filename, Timestamp: frame.Timestamp, Width: frame.Width, Height: frame.Height, Format: opts.Format}
		if opts.Format == "png" {
			err = frame.PNG(output)
		} else {
			pixels := frame.RGBA()
			_, err = output.Write(pixels.Pix)
			stride := pixels.Stride
			row.Stride = &stride
		}
		closeErr := output.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		return metadata.Encode(row)
	})
	if err == nil && stats.Frames == 0 {
		err = errors.New("recording contains no renderable frames")
	}
	return stats, err
}

var snapshotFound = errors.New("snapshot found")

// Snapshot writes the state at at, relative to the first presented frame.
// Times after the recording ends are rejected. Existing output is preserved.
func Snapshot(ctx context.Context, path, output string, at time.Duration, force bool) error {
	if at < 0 {
		return errors.New("snapshot time must not be negative")
	}
	if err := checkOutput(output, false); err != nil {
		return err
	}
	var selected renderer.Frame
	var origin int64
	seen := false
	target := at.Milliseconds()
	stats, err := renderer.Render(ctx, path, renderer.Options{Force: force}, func(frame renderer.Frame) error {
		if !seen {
			origin = frame.Timestamp
			seen = true
		}
		if frame.Timestamp-origin > target {
			return snapshotFound
		}
		selected = frame
		return nil
	})
	if err != nil && !errors.Is(err, snapshotFound) {
		return err
	}
	if !seen || selected.Data == nil {
		return errors.New("recording contains no renderable frames")
	}
	durationMS := stats.LastTimestamp - origin
	if err == nil && (target > durationMS || (target == durationMS && at%time.Millisecond != 0)) {
		return fmt.Errorf("snapshot time %s exceeds recording duration %dms", at, durationMS)
	}
	temporary, err := os.CreateTemp(filepath.Dir(output), ".guacenc-snapshot-*.png")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	err = selected.PNG(temporary)
	closeErr := temporary.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return publish(temporary.Name(), output, false)
}

func checkOutput(path string, overwrite bool) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !overwrite {
		return fmt.Errorf("output already exists: %s", path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("output is not a regular file: %s", path)
	}
	return nil
}

// A hard link atomically claims a new destination without clobbering a file
// another process created after checkOutput. Temporary files share its directory.
func publish(temporary, destination string, overwrite bool) error {
	if overwrite {
		return os.Rename(temporary, destination)
	}
	if err := os.Link(temporary, destination); err != nil {
		return fmt.Errorf("publish output: %w", err)
	}
	return os.Remove(temporary)
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
